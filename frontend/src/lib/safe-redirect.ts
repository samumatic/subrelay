type SafeRedirectOptions = {
  origin?: string | null;
  fallback?: string;
};

export function normalizeAppRedirect(
  input: string | null | undefined,
  options: SafeRedirectOptions = {}
) {
  const fallback = options.fallback || '/';
  const raw = (input || '').trim();
  if (!raw) return fallback;

  if (raw.startsWith('/')) {
    // Reject protocol-relative redirects (e.g. //evil.example).
    if (raw.startsWith('//')) return fallback;
    return raw;
  }

  const origin = (options.origin || '').trim();
  if (!origin) {
    return fallback;
  }

  try {
    const parsed = new URL(raw, origin);
    if (!/^https?:$/i.test(parsed.protocol)) return fallback;
    if (parsed.origin !== origin) return fallback;
    return `${parsed.pathname}${parsed.search}${parsed.hash}` || '/';
  } catch {
    return fallback;
  }
}
