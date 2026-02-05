import { getUserConnectorSettings } from '$lib/user-connectors.server';
import { loadIntegrationAvailability } from '$lib/integration-availability.server';

export const load = async ({ locals }) => {
  const availability = await loadIntegrationAvailability();
  const userId = locals.user?.id;
  if (!userId) {
    return { newpipeEnabled: false, newpipeAvailable: availability.newpipe };
  }

  const settings = await getUserConnectorSettings(userId).catch(() => null);
  return {
    newpipeEnabled: availability.newpipe && Boolean(settings?.newpipe?.enabled),
    newpipeAvailable: availability.newpipe
  };
};
