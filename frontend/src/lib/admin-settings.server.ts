import { env as privateEnv } from '$env/dynamic/private';
import { getInternalAPIProxyHeaders } from '$lib/api-keys.server';

export type AdminSettings = {
  baseUrl?: string;
  timezone?: string;
  syncIntervalMinutes?: number;
  importRetentionDays?: number;
  autoMergeImports?: boolean;
  enableUserRegistration?: boolean;
  disableEmailPasswordLogin?: boolean;
  enableCompanionUploads?: boolean;
  enableInvidiousSync?: boolean;
  enableTubeShelfSync?: boolean;
  enableYouTubeImport?: boolean;
  tubeShelfEndpoint?: string;
  notes?: string;
  oidcEnabled?: boolean;
  oidcProviderId?: string;
  oidcProviderName?: string;
  oidcDiscoveryUrl?: string;
  oidcClientId?: string;
  oidcClientSecret?: string;
  oidcScopes?: string;
  oidcPkce?: boolean;
};

export type OidcDisplay = {
  enabled: boolean;
  providerId: string;
  providerName: string;
  scopes: string[];
};

const SETTINGS_TIMEOUT_MS = 1500;

function getApiBaseURL() {
  const raw =
    privateEnv.API_BASE_URL ||
    privateEnv.PUBLIC_API_BASE_URL ||
    'http://localhost:8080';
  return raw.replace(/\/$/, '');
}

export async function fetchBackendJSON<T>(path: string): Promise<T | null> {
  const controller = new AbortController();
  const timeout = setTimeout(() => controller.abort(), SETTINGS_TIMEOUT_MS);
  try {
    const res = await fetch(`${getApiBaseURL()}${path}`, {
      method: 'GET',
      headers: {
        Accept: 'application/json',
        ...getInternalAPIProxyHeaders()
      },
      signal: controller.signal
    });
    if (!res.ok) {
      return null;
    }
    return (await res.json()) as T;
  } catch {
    return null;
  } finally {
    clearTimeout(timeout);
  }
}

export async function fetchAdminSettings(): Promise<AdminSettings | null> {
  const controller = new AbortController();
  const timeout = setTimeout(() => controller.abort(), SETTINGS_TIMEOUT_MS);
  try {
    const res = await fetch(`${getApiBaseURL()}/api/admin/settings`, {
      method: 'GET',
      headers: {
        Accept: 'application/json',
        ...getInternalAPIProxyHeaders()
      },
      signal: controller.signal
    });
    if (!res.ok) {
      return null;
    }
    return (await res.json()) as AdminSettings;
  } catch {
    return null;
  } finally {
    clearTimeout(timeout);
  }
}

export async function getOidcDisplay(): Promise<OidcDisplay | null> {
  const settings = await fetchAdminSettings();
  if (
    !settings?.oidcEnabled ||
    !settings.oidcDiscoveryUrl ||
    !settings.oidcClientId ||
    !settings.oidcClientSecret
  ) {
    return null;
  }
  const providerId = sanitizeProviderId(settings.oidcProviderId);
  return {
    enabled: true,
    providerId,
    providerName: settings.oidcProviderName?.trim() || 'OIDC',
    scopes: parseScopes(settings.oidcScopes)
  };
}

export async function buildOidcProviderConfig(): Promise<Record<string, unknown> | null> {
  const settings = await fetchAdminSettings();
  if (!settings?.oidcEnabled) return null;
  if (!settings.oidcDiscoveryUrl || !settings.oidcClientId || !settings.oidcClientSecret) {
    return null;
  }

  return {
    providerId: sanitizeProviderId(settings.oidcProviderId),
    discoveryUrl: settings.oidcDiscoveryUrl,
    clientId: settings.oidcClientId,
    clientSecret: settings.oidcClientSecret,
    scopes: parseScopes(settings.oidcScopes),
    pkce: settings.oidcPkce ?? true
  };
}

function sanitizeProviderId(value?: string) {
  const candidate = (value || 'oidc').trim().toLowerCase();
  if (!candidate) return 'oidc';
  return candidate.replace(/[^a-z0-9-_]/g, '-');
}

function parseScopes(scopes?: string) {
  const list = (scopes || '')
    .split(/[\s,]+/)
    .map((item) => item.trim())
    .filter(Boolean);
  if (list.length === 0) {
    return ['openid', 'email', 'profile'];
  }
  return Array.from(new Set(list));
}
