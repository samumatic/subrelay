import { env as publicEnv } from '$env/dynamic/public';
import { env as privateEnv } from '$env/dynamic/private';
import { getUserConnectorSettings } from '$lib/user-connectors.server';
import {
  applyAvailabilityToUserConnectors,
  loadIntegrationAvailability
} from '$lib/integration-availability.server';

const apiBase = privateEnv.API_BASE_URL || publicEnv.PUBLIC_API_BASE_URL || 'http://localhost:8080';

export const load = async ({ fetch, locals }) => {
  let res: Response | null = null;
  try {
    res = await fetch(`${apiBase}/api/connectors`);
  } catch {
    res = null;
  }

  const payload = res?.ok ? await res.json() : { connectors: [] };

  const userConnectors =
    locals.user?.id ? await getUserConnectorSettings(locals.user.id).catch(() => null) : null;
  const availability = await loadIntegrationAvailability();

  return {
    connectors: payload.connectors ?? [],
    userConnectors: userConnectors
      ? applyAvailabilityToUserConnectors(userConnectors, availability)
      : null,
    availability
  };
};
