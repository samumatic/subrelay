import { redirect } from '@sveltejs/kit';
import {
  isEmailPasswordLoginDisabled,
  isSetupRequired,
  isUserRegistrationEnabled
} from '$lib/auth';
import { getOidcDisplay } from '$lib/admin-settings.server';

export const load = async ({ locals, url }) => {
  if (await isSetupRequired()) {
    const redirectTo = encodeURIComponent(url.searchParams.get('redirect') || '/');
    throw redirect(303, `/setup?redirect=${redirectTo}`);
  }

  if (locals.session) {
    const next = url.searchParams.get('redirect') || '/';
    throw redirect(303, next);
  }

  const oidc = await getOidcDisplay();
  const registrationEnabled = await isUserRegistrationEnabled();
  const emailPasswordLoginDisabled = await isEmailPasswordLoginDisabled();

  return { oidc, registrationEnabled, emailPasswordLoginDisabled };
};
