import { redirect } from '@sveltejs/kit';
import { isSetupRequired } from '$lib/auth';

export const load = async ({ locals, url }) => {
  if (await isSetupRequired()) {
    throw redirect(303, '/setup');
  }

  if (!locals.session) {
    const redirectTo = encodeURIComponent(url.pathname);
    throw redirect(303, `/login?redirect=${redirectTo}`);
  }

  return {
    user: locals.user
  };
};
