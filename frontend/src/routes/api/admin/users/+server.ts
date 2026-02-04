import { json } from '@sveltejs/kit';
import {
  createManagedUser,
  ensureUserManagementSchema,
  isAdminUser,
  listUsersWithMetadata
} from '$lib/user-management.server';

export const GET = async ({ locals }) => {
  if (!locals.user?.id) {
    return json({ error: 'unauthorized' }, { status: 401 });
  }
  if (!(await isAdminUser(locals.user.id))) {
    return json({ error: 'forbidden' }, { status: 403 });
  }

  await ensureUserManagementSchema();
  const payload = await listUsersWithMetadata();
  return json({ users: payload });
};

export const POST = async ({ locals, request }) => {
  if (!locals.user?.id) {
    return json({ error: 'unauthorized' }, { status: 401 });
  }
  if (!(await isAdminUser(locals.user.id))) {
    return json({ error: 'forbidden' }, { status: 403 });
  }

  const body = (await request.json().catch(() => null)) as
    | { name?: string; email?: string; password?: string; role?: 'admin' | 'user' }
    | null;
  if (!body) {
    return json({ error: 'Invalid JSON payload.' }, { status: 400 });
  }

  try {
    const user = await createManagedUser({
      name: body.name || '',
      email: body.email || '',
      password: body.password || '',
      role: body.role || 'user'
    });
    return json({ user }, { status: 201 });
  } catch (error) {
    return json({ error: error instanceof Error ? error.message : 'Failed to create user.' }, { status: 400 });
  }
};
