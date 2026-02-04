import { redirect } from '@sveltejs/kit';
import { isSetupRequired } from '$lib/auth';

export const load = async ({ locals, url }) => {
  if (await isSetupRequired()) {
    const redirectTo = encodeURIComponent(url.searchParams.get('redirect') || '/');
    throw redirect(303, `/setup?redirect=${redirectTo}`);
  }

  if (locals.session) {
    const next = url.searchParams.get('redirect') || '/';
    throw redirect(303, next);
  }
};
