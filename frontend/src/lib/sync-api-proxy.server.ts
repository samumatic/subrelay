import type { RequestEvent } from '@sveltejs/kit';
import { env as privateEnv } from '$env/dynamic/private';

const defaultApiBase = 'http://127.0.0.1:8080';

function buildUpstreamUrl(segment: string, path: string, search: string) {
  const apiBase = (privateEnv.API_BASE_URL || defaultApiBase).replace(/\/+$/, '');
  const cleanPath = (path || '').replace(/^\/+/, '');
  const upstreamPath = cleanPath ? `/api/${segment}/${cleanPath}` : `/api/${segment}`;
  return `${apiBase}${upstreamPath}${search}`;
}

/**
 * Proxies external Sync API requests (docs/API_SYNC.md) straight through to the
 * backend on the one port the container actually publishes. The backend owns all
 * API-key auth/authorization for these routes, so this stays a dumb pipe: no
 * session is required, and the internal admin-proxy trust header is stripped so a
 * caller can't smuggle it in to bypass per-key checks.
 */
export async function proxySyncAPI(event: RequestEvent, segment: 'sync' | 'imports') {
  const { request, params, url } = event;

  // fetch() normalizes ".." away, so /api/sync/../admin/x would escape the segment.
  const rawPath = params.path || '';
  if (/(\.|%2e){2}|\\|%5c/i.test(rawPath)) {
    return Response.json({ error: 'invalid path' }, { status: 400 });
  }

  const headers = new Headers(request.headers);
  headers.delete('host');
  headers.delete('connection');
  headers.delete('cookie');
  headers.delete('x-subrelay-internal-auth');
  // Only meaningful alongside the internal secret, but never forward a caller's copy.
  headers.delete('x-subrelay-user-id');

  const init: RequestInit & { duplex?: 'half' } = {
    method: request.method,
    headers,
    redirect: 'manual'
  };

  if (request.method !== 'GET' && request.method !== 'HEAD') {
    init.body = request.body;
    init.duplex = 'half';
  }

  const upstreamUrl = buildUpstreamUrl(segment, params.path || '', url.search);

  try {
    const upstream = await fetch(upstreamUrl, init);
    const responseHeaders = new Headers(upstream.headers);
    responseHeaders.delete('connection');
    responseHeaders.delete('transfer-encoding');

    return new Response(upstream.body, {
      status: upstream.status,
      statusText: upstream.statusText,
      headers: responseHeaders
    });
  } catch (error) {
    console.error('[SubRelay][sync-api-proxy] upstream request failed', {
      method: request.method,
      upstream: upstreamUrl,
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
