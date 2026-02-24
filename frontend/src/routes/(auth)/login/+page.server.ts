import { redirect } from '@sveltejs/kit';
import {
  isEmailPasswordLoginDisabled,
  isSetupRequired,
  isUserRegistrationEnabled
} from '$lib/auth';
import { getOidcDisplay } from '$lib/admin-settings.server';
import { normalizeAppRedirect } from '$lib/safe-redirect';

export const load = async ({ locals, url }) => {
  const safeRedirect = normalizeAppRedirect(url.searchParams.get('redirect'), { origin: url.origin });

  if (await isSetupRequired()) {
    const redirectTo = encodeURIComponent(safeRedirect);
    throw redirect(303, `/setup?redirect=${redirectTo}`);
  }

  if (locals.session) {
    const next = safeRedirect;
    throw redirect(303, next);
  }

  const oidc = await getOidcDisplay();
  const registrationEnabled = await isUserRegistrationEnabled();
  const emailPasswordLoginDisabled = await isEmailPasswordLoginDisabled();

  return { oidc, registrationEnabled, emailPasswordLoginDisabled };
};
