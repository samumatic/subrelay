import { redirect } from '@sveltejs/kit';
import { isSetupRequired } from '$lib/auth';
import { isAdminUser } from '$lib/user-management.server';
import { getUserConnectorSettings } from '$lib/user-connectors.server';
import {
  applyAvailabilityToUserConnectors,
  loadIntegrationAvailability
} from '$lib/integration-availability.server';

export const load = async ({ locals, url }) => {
  if (await isSetupRequired()) {
    throw redirect(303, '/setup');
  }

  if (!locals.session) {
    const redirectTo = encodeURIComponent(url.pathname);
    throw redirect(303, `/login?redirect=${redirectTo}`);
  }

  let connectorSettings = null;
  const integrationAvailability = await loadIntegrationAvailability();
  if (locals.user?.id) {
    connectorSettings = await getUserConnectorSettings(locals.user.id)
      .then((settings) => applyAvailabilityToUserConnectors(settings, integrationAvailability))
      .catch(() => null);
  }

  return {
    user: locals.user,
    isAdmin: await isAdminUser(locals.user?.id),
    connectorSettings,
    integrationAvailability
  };
};
