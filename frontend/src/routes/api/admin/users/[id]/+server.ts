import { json } from '@sveltejs/kit';
import {
  adminResetUserPassword,
  deleteManagedUser,
  isAdminUser,
  setManagedUserDisabled,
  setManagedUserRole
} from '$lib/user-management.server';

type PatchBody =
  | { action: 'set-role'; role: 'admin' | 'user' }
  | { action: 'set-disabled'; disabled: boolean; reason?: string }
  | { action: 'reset-password'; password: string };

export const PATCH = async ({ locals, params, request }) => {
  if (!locals.user?.id) {
    return json({ error: 'unauthorized' }, { status: 401 });
  }
  if (!(await isAdminUser(locals.user.id))) {
    return json({ error: 'forbidden' }, { status: 403 });
  }

  const userId = params.id;
  if (!userId) {
    return json({ error: 'missing user id' }, { status: 400 });
  }

  const body = (await request.json().catch(() => null)) as PatchBody | null;
  if (!body || typeof body !== 'object' || !('action' in body)) {
    return json({ error: 'invalid request body' }, { status: 400 });
  }

  try {
    if (body.action === 'set-role') {
      await setManagedUserRole(userId, body.role);
      return json({ status: 'ok' });
    }

    if (body.action === 'set-disabled') {
      if (locals.user.id === userId && body.disabled) {
        return json({ error: 'cannot disable your own account' }, { status: 400 });
      }
      await setManagedUserDisabled(userId, body.disabled, body.reason || null);
      return json({ status: 'ok' });
    }

    if (body.action === 'reset-password') {
      await adminResetUserPassword(userId, body.password);
      return json({ status: 'ok' });
    }

    return json({ error: 'unsupported action' }, { status: 400 });
  } catch (error) {
    return json({ error: error instanceof Error ? error.message : 'Failed to update user.' }, { status: 400 });
  }
};

export const DELETE = async ({ locals, params }) => {
  if (!locals.user?.id) {
    return json({ error: 'unauthorized' }, { status: 401 });
  }
  if (!(await isAdminUser(locals.user.id))) {
    return json({ error: 'forbidden' }, { status: 403 });
  }

  const userId = params.id;
  if (!userId) {
    return json({ error: 'missing user id' }, { status: 400 });
  }
  if (locals.user.id === userId) {
    return json({ error: 'cannot delete your own account' }, { status: 400 });
  }

  try {
    await deleteManagedUser(userId);
    return json({ status: 'deleted' });
  } catch (error) {
    return json({ error: error instanceof Error ? error.message : 'Failed to delete user.' }, { status: 400 });
  }
};
