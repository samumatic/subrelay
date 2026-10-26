import type { RequestHandler } from './$types';
import { env as privateEnv } from '$env/dynamic/private';
import { invalidateAuth } from '$lib/auth';
import { getInternalAPIProxyHeaders } from '$lib/api-keys.server';
import { isAdminUser } from '$lib/user-management.server';

const defaultApiBase = 'http://127.0.0.1:8080';
const relayReadOnlyAllowlist = new Set([
  '/api/connectors',
  '/api/imports/history',
  '/api/sync/capabilities',
  '/api/sync/preview',
  '/api/sync/watched'
]);

// These all act on the single shared canonical subscription list using data
// the caller supplies in the request body (endpoint/instance/token/file) -
// the same self-service actions the Connectors and Imports pages already
// expose buttons for to every signed-in user, not just admins. Without this,
// those buttons (and any other non-admin caller) silently got a 403 from the
// relay before ever reaching the backend's own per-route auth.
//
// Deliberately excluded: /api/subscriptions/* (direct edit/delete/restore).
// Restore in particular can wholesale replace the canonical list with an old
// snapshot - meaningfully more consequential than "pull" or "import", which
// can only add - so that stays admin-only.
const relayUserWriteAllowlist = new Set([
  '/api/connectors/invidious/pull',
  '/api/connectors/invidious/push',
  '/api/connectors/tubeshelf/pull',
  '/api/connectors/tubeshelf/push',
  '/api/imports/auto',
  '/api/imports/newpipe',
  '/api/imports/opml',
  '/api/sync/subscriptions',
  '/api/sync/watched'
]);

function buildUpstreamUrl(path: string, search: string) {
  const apiBase = (privateEnv.API_BASE_URL || defaultApiBase).replace(/\/+$/, '');
  const cleanPath = path.replace(/^\/+/, '');
  return `${apiBase}/${cleanPath}${search}`;
}

function normalizeRelayPath(path: string) {
  const normalized = `/${(path || '').replace(/^\/+/, '')}`;
  return normalized.replace(/\/+$/, '') || '/';
}

function isAllowedRelayRequest(method: string, path: string, isAdmin: boolean) {
  const upperMethod = method.toUpperCase();
  const isApiPath = path === '/api' || path.startsWith('/api/');

  if (isAdmin) {
    if (!isApiPath) return false;
    return ['GET', 'HEAD', 'POST', 'PUT', 'PATCH', 'DELETE', 'OPTIONS'].includes(upperMethod);
  }

  if (upperMethod === 'OPTIONS') {
    return relayReadOnlyAllowlist.has(path) || relayUserWriteAllowlist.has(path);
  }
  if (upperMethod === 'GET' || upperMethod === 'HEAD') {
    return relayReadOnlyAllowlist.has(path);
  }
  if (upperMethod === 'POST') {
    return relayUserWriteAllowlist.has(path);
  }
  return false;
}

// Non-admins may only run additive syncs. The backend skips its own admin
// checks for relayed requests, so destructive flags are refused here:
// replace/other modes on the canonical list, and replace/prune on connectors.
const additiveSyncModes = new Set(['', 'merge', 'add', 'additive', 'preview', 'dryrun', 'dry-run']);
const connectorSyncPaths = new Set([
  '/api/connectors/invidious/pull',
  '/api/connectors/invidious/push',
  '/api/connectors/tubeshelf/pull',
  '/api/connectors/tubeshelf/push'
]);

function forbiddenDestructive(message: string) {
  return Response.json({ error: 'forbidden', message }, { status: 403 });
}

// Returns a refusal Response, or the (possibly re-read) body to forward.
async function checkNonAdminWrite(
  request: Request,
  path: string,
  url: URL
): Promise<{ response: Response } | { body: ArrayBuffer | null }> {
  const isSyncSubs = path === '/api/sync/subscriptions';
  if (request.method !== 'POST' || (!isSyncSubs && !connectorSyncPaths.has(path))) {
    return { body: null };
  }

  const queryMode = url.searchParams.get('mode');
  if (isSyncSubs && queryMode !== null && !additiveSyncModes.has(queryMode.trim().toLowerCase())) {
    return { response: forbiddenDestructive('Only an admin can change the sync mode.') };
  }

  const buffer = await request.arrayBuffer();
  const text = new TextDecoder().decode(buffer).trim();
  if (text) {
    let parsed: unknown;
    try {
      parsed = JSON.parse(text);
    } catch {
      // Not JSON: the backend will reject it as it would any malformed body.
      return { body: buffer };
    }
    if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
      const fields = parsed as Record<string, unknown>;
      if (isSyncSubs) {
        const mode = fields.mode;
        if (mode !== undefined && mode !== null) {
          if (typeof mode !== 'string' || !additiveSyncModes.has(mode.trim().toLowerCase())) {
            return { response: forbiddenDestructive('Only an admin can change the sync mode.') };
          }
        }
      } else if (fields.replace === true || fields.prune === true) {
        return { response: forbiddenDestructive('Only an admin can replace or prune.') };
      }
    }
  }
  return { body: buffer };
}

// Tells the backend which signed-in user a relayed request is for (e.g. to
// use that user's stored TubeShelf API key). The backend only trusts it
// together with the internal auth secret, and any client-supplied copy is
// dropped below so a user can't claim to be someone else.
const RELAY_USER_HEADER = 'x-subrelay-user-id';

async function proxy(
  request: Request,
  path: string,
  search: string,
  userId: string,
  bufferedBody: ArrayBuffer | null = null
) {
  const headers = new Headers(request.headers);
  headers.delete('host');
  headers.delete('connection');
  headers.delete('cookie');
  headers.delete(RELAY_USER_HEADER);
  headers.set(RELAY_USER_HEADER, userId);

  const internalHeaders = getInternalAPIProxyHeaders();
  for (const [name, value] of Object.entries(internalHeaders)) {
    headers.set(name, value);
  }

  const init: RequestInit & { duplex?: 'half' } = {
    method: request.method,
    headers,
    redirect: 'manual'
  };

  if (request.method !== 'GET' && request.method !== 'HEAD') {
    if (bufferedBody) {
      init.body = bufferedBody;
    } else {
      init.body = request.body;
      init.duplex = 'half';
    }
  }

  try {
    const upstream = await fetch(buildUpstreamUrl(path, search), init);
    if (upstream.ok && path.startsWith('/api/admin/settings') && request.method !== 'GET') {
      // OIDC settings may have changed; rebuild the auth provider on next use.
      invalidateAuth();
    }
    const responseHeaders = new Headers(upstream.headers);
    responseHeaders.delete('connection');
    responseHeaders.delete('transfer-encoding');

    return new Response(upstream.body, {
      status: upstream.status,
      statusText: upstream.statusText,
      headers: responseHeaders
    });
  } catch (error) {
    console.error('[SubRelay][proxy] upstream request failed', {
      method: request.method,
      path,
      search,
      upstream: buildUpstreamUrl(path, search),
      error
    });

    return Response.json(
      {
        error: 'upstream_unavailable',
        message: 'SubRelay API is not reachable yet. Try again in a few seconds.'
      },
      { status: 502 }
    );
  }
}

const handler: RequestHandler = async ({ request, params, url, locals }) => {
  if (!locals.user?.id) {
    return Response.json({ error: 'unauthorized' }, { status: 401 });
  }
  const path = normalizeRelayPath(params.path || '');
  const isAdmin = await isAdminUser(locals.user.id).catch(() => false);
  if (!isAllowedRelayRequest(request.method, path, isAdmin)) {
    return Response.json(
      {
        error: 'forbidden',
        message: isAdmin
          ? 'This relay route only forwards backend API paths.'
          : 'This relay route only allows a small set of read-only backend requests.'
      },
      { status: 403 }
    );
  }
  if (!isAdmin) {
    const checked = await checkNonAdminWrite(request, path, url);
    if ('response' in checked) return checked.response;
    return proxy(request, path, url.search, locals.user.id, checked.body);
  }
  return proxy(request, path, url.search, locals.user.id);
};

export const GET = handler;
export const HEAD = handler;
export const POST = handler;
export const PUT = handler;
export const PATCH = handler;
export const DELETE = handler;
export const OPTIONS = handler;
