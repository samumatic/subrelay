import { env as publicEnv } from '$env/dynamic/public';
import { env as privateEnv } from '$env/dynamic/private';

const apiBase = privateEnv.API_BASE_URL || publicEnv.PUBLIC_API_BASE_URL || 'http://localhost:8080';

export const load = async ({ fetch }) => {
  let imports = [];

  try {
    const response = await fetch(`${apiBase}/api/imports/history?limit=50`);
    if (response.ok) {
      const payload = await response.json();
      imports = payload?.imports ?? [];
    }
  } catch {
    imports = [];
  }

  return { imports };
};
