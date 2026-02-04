import { json } from '@sveltejs/kit';
import { changeOwnPassword, isUserDisabled } from '$lib/user-management.server';

export const POST = async ({ locals, request }) => {
  if (!locals.user?.id) {
    return json({ error: 'unauthorized' }, { status: 401 });
  }

  if (await isUserDisabled(locals.user.id)) {
    return json({ error: 'account is disabled' }, { status: 403 });
  }

  const body = (await request.json().catch(() => null)) as
    | { currentPassword?: string; newPassword?: string }
    | null;
  if (!body?.currentPassword || !body?.newPassword) {
    return json({ error: 'currentPassword and newPassword are required' }, { status: 400 });
  }

  try {
    await changeOwnPassword({
      userId: locals.user.id,
      currentPassword: body.currentPassword,
      newPassword: body.newPassword,
      currentSessionId: locals.session?.session?.id || null
    });
    return json({ status: 'updated' });
  } catch (error) {
    return json({ error: error instanceof Error ? error.message : 'Failed to change password.' }, { status: 400 });
  }
};
