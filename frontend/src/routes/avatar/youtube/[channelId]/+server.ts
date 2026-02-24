const SUCCESS_TTL_MS = 6 * 60 * 60 * 1000;
const MISS_TTL_MS = 15 * 60 * 1000;
const MAX_CACHE_ENTRIES = 1000;

type CacheEntry = {
  expiresAt: number;
  location: string | null;
};

const avatarCache = new Map<string, CacheEntry>();

const htmlEntityDecode = (value: string) =>
  value
    .replaceAll('&amp;', '&')
    .replaceAll('&quot;', '"')
    .replaceAll('&#39;', "'")
    .replaceAll('&lt;', '<')
    .replaceAll('&gt;', '>');

function cacheGet(key: string) {
  const entry = avatarCache.get(key);
  if (!entry) return null;
  if (Date.now() >= entry.expiresAt) {
    avatarCache.delete(key);
    return null;
  }
  return entry;
}

function cacheSet(key: string, location: string | null, ttlMs: number) {
  if (avatarCache.size >= MAX_CACHE_ENTRIES) {
    const firstKey = avatarCache.keys().next().value;
    if (firstKey) avatarCache.delete(firstKey);
  }
  avatarCache.set(key, { location, expiresAt: Date.now() + ttlMs });
}

function normalizeChannelPath(input: string) {
  const value = input.trim();
  if (!value) return null;
  if (value.length > 256) return null;
  if (value.startsWith('@')) return `/${value}`;

  if (/^https?:\/\//i.test(value)) {
    try {
      const url = new URL(value);
      if (!/(^|\.)youtube\.com$/i.test(url.hostname)) return null;
      const pathname = url.pathname || '/';
      return pathname;
    } catch {
      return null;
    }
  }

  return `/channel/${value}`;
}

function extractOgImage(html: string) {
  const byPropertyFirst =
    /<meta\b[^>]*\bproperty=["']og:image["'][^>]*\bcontent=["']([^"']+)["'][^>]*>/i.exec(html);
  if (byPropertyFirst?.[1]) return htmlEntityDecode(byPropertyFirst[1]);

  const byContentFirst =
    /<meta\b[^>]*\bcontent=["']([^"']+)["'][^>]*\bproperty=["']og:image["'][^>]*>/i.exec(html);
  if (byContentFirst?.[1]) return htmlEntityDecode(byContentFirst[1]);

  const jsonThumb =
    /"avatar"\s*:\s*\{\s*"thumbnails"\s*:\s*\[\s*\{\s*"url"\s*:\s*"([^"]+)"/i.exec(html);
  if (jsonThumb?.[1]) return htmlEntityDecode(jsonThumb[1].replaceAll('\\u0026', '&').replaceAll('\\/', '/'));

  return null;
}

function cacheHeaders(ttlSeconds: number) {
  return {
    'cache-control': `public, max-age=${ttlSeconds}, s-maxage=${ttlSeconds}`,
    vary: 'accept'
  };
}

export const GET = async ({ params, fetch }) => {
  const channelPath = normalizeChannelPath(params.channelId ?? '');
  if (!channelPath) {
    return new Response('invalid channel', { status: 400, headers: cacheHeaders(60) });
  }

  const cacheKey = channelPath.toLowerCase();
  const cached = cacheGet(cacheKey);
  if (cached) {
    if (!cached.location) {
      return new Response('not found', { status: 404, headers: cacheHeaders(300) });
    }
    return new Response(null, {
      status: 302,
      headers: {
        location: cached.location,
        ...cacheHeaders(Math.floor(SUCCESS_TTL_MS / 1000))
      }
    });
  }

  const target = `https://www.youtube.com${channelPath}`;
  try {
    const response = await fetch(target, {
      headers: {
        'user-agent':
          'Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/122.0 Safari/537.36',
        accept:
          'text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,*/*;q=0.8',
        'accept-language': 'en-US,en;q=0.9',
        'cache-control': 'no-cache'
      }
    });

    if (!response.ok) {
      cacheSet(cacheKey, null, MISS_TTL_MS);
      return new Response('not found', { status: 404, headers: cacheHeaders(Math.floor(MISS_TTL_MS / 1000)) });
    }

    const html = await response.text();
    const location = extractOgImage(html);
    if (!location || !/^https:\/\//i.test(location)) {
      cacheSet(cacheKey, null, MISS_TTL_MS);
      return new Response('not found', { status: 404, headers: cacheHeaders(Math.floor(MISS_TTL_MS / 1000)) });
    }

    cacheSet(cacheKey, location, SUCCESS_TTL_MS);
    return new Response(null, {
      status: 302,
      headers: {
        location,
        ...cacheHeaders(Math.floor(SUCCESS_TTL_MS / 1000))
      }
    });
  } catch {
    cacheSet(cacheKey, null, 2 * 60 * 1000);
    return new Response('not found', { status: 404, headers: cacheHeaders(120) });
  }
};
