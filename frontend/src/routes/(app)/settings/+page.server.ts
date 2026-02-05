import { isAdminUser } from '$lib/user-management.server';

export const load = async ({ locals }) => {
  return {
    isAdmin: await isAdminUser(locals.user?.id)
  };
};
