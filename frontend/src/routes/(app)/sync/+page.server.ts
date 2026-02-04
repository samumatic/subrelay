import { env as publicEnv } from '$env/dynamic/public';
import { env as privateEnv } from '$env/dynamic/private';

const apiBase = privateEnv.API_BASE_URL || publicEnv.PUBLIC_API_BASE_URL || 'http://localhost:8080';

export const load = async ({ fetch }) => {
  let res: Response | null = null;
  try {
    res = await fetch(`${apiBase}/api/sync/preview`);
  } catch {
    res = null;
  }
  const preview = res?.ok ? await res.json() : { additions: 0, updates: 0, removals: 0 };

  return { preview };
};
