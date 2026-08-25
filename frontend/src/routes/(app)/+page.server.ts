import { listUserAPIKeys } from '$lib/api-keys.server';
import { getUserConnectorSettings } from '$lib/user-connectors.server';
import {
  applyAvailabilityToUserConnectors,
  loadIntegrationAvailability
} from '$lib/integration-availability.server';

export const load = async ({ fetch, locals }) => {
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

  const availability = await loadIntegrationAvailability();
  const userConnectors = locals.user?.id
    ? await getUserConnectorSettings(locals.user.id)
        .then((settings) => applyAvailabilityToUserConnectors(settings, availability))
        .catch(() => null)
    : null;

  const apiKeys = locals.user?.id ? await listUserAPIKeys(locals.user.id).catch(() => []) : [];

  return {
    connectors: connectorsPayload.connectors ?? [],
    preview,
    tubeshelf: userConnectors?.tubeshelf ?? { enabled: false, endpoint: '' },
    tubeshelfAvailable: availability.tubeshelf,
    hasActiveApiKey: apiKeys.some((key) => key.active)
  };
};
