import { redirect } from '@sveltejs/kit';
import { isSetupRequired } from '$lib/auth';

export const load = async ({ locals, url }) => {
  if (locals.session) {
    throw redirect(303, '/');
  }

  if (!(await isSetupRequired())) {
    throw redirect(303, '/login');
  }

  return {
    redirectTo: url.searchParams.get('redirect') || '/'
  };
};
