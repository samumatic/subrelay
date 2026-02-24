import { redirect } from '@sveltejs/kit';
import { isSetupRequired } from '$lib/auth';
import { normalizeAppRedirect } from '$lib/safe-redirect';

export const load = async ({ locals, url }) => {
  if (locals.session) {
    throw redirect(303, '/');
  }

  if (!(await isSetupRequired())) {
    throw redirect(303, '/login');
  }

  return {
    redirectTo: normalizeAppRedirect(url.searchParams.get('redirect'), { origin: url.origin })
  };
};
