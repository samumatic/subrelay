import { redirect } from '@sveltejs/kit';
import { isAdminUser } from '$lib/user-management.server';

export const load = async ({ locals }) => {
  if (!locals.user?.id) {
    throw redirect(303, '/login');
  }
  const admin = await isAdminUser(locals.user.id);
  if (!admin) {
    throw redirect(303, '/');
  }
  return {};
};
