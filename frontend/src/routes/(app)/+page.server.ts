export const load = async ({ fetch }) => {
  const safeFetch = async (url: string) => {
    try {
      return await fetch(url);
    } catch {
      return null;
    }
  };

  const [connectorsRes, previewRes] = await Promise.all([
    safeFetch('/relay/api/connectors'),
    safeFetch('/relay/api/sync/preview')
  ]);

  const connectorsPayload = connectorsRes?.ok ? await connectorsRes.json() : { connectors: [] };
  const preview = previewRes?.ok
    ? await previewRes.json()
    : { hasHistory: false, additions: 0, updates: 0, removals: 0, unchanged: 0, totalCount: 0 };

  return {
    connectors: connectorsPayload.connectors ?? [],
    preview
  };
};
