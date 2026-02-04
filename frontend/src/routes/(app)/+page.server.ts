import { env as publicEnv } from '$env/dynamic/public';
import { env as privateEnv } from '$env/dynamic/private';

const apiBase = privateEnv.API_BASE_URL || publicEnv.PUBLIC_API_BASE_URL || 'http://localhost:8080';

export const load = async ({ fetch }) => {
  const safeFetch = async (url: string) => {
    try {
      return await fetch(url);
    } catch {
      return null;
    }
  };

  const [connectorsRes, previewRes] = await Promise.all([
    safeFetch(`${apiBase}/api/connectors`),
    safeFetch(`${apiBase}/api/sync/preview`)
  ]);

  const connectorsPayload = connectorsRes?.ok ? await connectorsRes.json() : { connectors: [] };
  const preview = previewRes?.ok ? await previewRes.json() : { additions: 0, updates: 0, removals: 0 };

  return {
    connectors: connectorsPayload.connectors ?? [],
    preview
  };
};
