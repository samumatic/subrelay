import { getUserConnectorSettings } from '$lib/user-connectors.server';
import {
  applyAvailabilityToUserConnectors,
  loadIntegrationAvailability
} from '$lib/integration-availability.server';

export const load = async ({ locals }) => {
  const userConnectors =
    locals.user?.id ? await getUserConnectorSettings(locals.user.id).catch(() => null) : null;
  const availability = await loadIntegrationAvailability();

  return {
    userConnectors: userConnectors
      ? applyAvailabilityToUserConnectors(userConnectors, availability)
      : null,
    availability
  };
};
