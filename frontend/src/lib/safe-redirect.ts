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

  // Browsers treat backslashes as slashes and strip tabs/newlines, so
  // "/\evil.example" and "/\t/evil.example" can become protocol-relative.
  if (/[\\\u0000-\u001f\u007f]/.test(raw)) return fallback;

  const origin = (options.origin || '').trim();
  if (!origin) {
    // Nothing to verify against: accept only plain same-site paths.
    return raw.startsWith('/') && !raw.startsWith('//') ? raw : fallback;
  }

  try {
    const parsed = new URL(raw, origin);
    if (!/^https?:$/i.test(parsed.protocol)) return fallback;
    if (parsed.origin !== new URL(origin).origin) return fallback;
    return `${parsed.pathname}${parsed.search}${parsed.hash}` || '/';
  } catch {
    return fallback;
  }
}
