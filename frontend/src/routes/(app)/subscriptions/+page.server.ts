import { redirect } from '@sveltejs/kit';
import { isAdminUser } from '$lib/user-management.server';

export const load = async ({ locals }) => {
  if (!(await isAdminUser(locals.user?.id))) {
    throw redirect(303, '/');
  }
  return {};
};
