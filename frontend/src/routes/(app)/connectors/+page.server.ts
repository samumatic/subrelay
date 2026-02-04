import { env as publicEnv } from '$env/dynamic/public';
import { env as privateEnv } from '$env/dynamic/private';

const apiBase = privateEnv.API_BASE_URL || publicEnv.PUBLIC_API_BASE_URL || 'http://localhost:8080';

export const load = async ({ fetch }) => {
  const res = await fetch(`${apiBase}/api/connectors`);
  const payload = res.ok ? await res.json() : { connectors: [] };

  return {
    connectors: payload.connectors ?? []
  };
};
