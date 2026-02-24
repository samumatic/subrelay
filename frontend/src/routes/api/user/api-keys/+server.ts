import { json } from '@sveltejs/kit';
import { createUserAPIKey, listUserAPIKeys } from '$lib/api-keys.server';
import { isUserDisabled } from '$lib/user-management.server';

export const GET = async ({ locals }) => {
  if (!locals.user?.id) {
    return json({ error: 'unauthorized' }, { status: 401 });
  }
  if (await isUserDisabled(locals.user.id)) {
    return json({ error: 'account is disabled' }, { status: 403 });
  }

  const keys = await listUserAPIKeys(locals.user.id);
  return json({ keys });
};

export const POST = async ({ locals, request }) => {
  if (!locals.user?.id) {
    return json({ error: 'unauthorized' }, { status: 401 });
  }
  if (await isUserDisabled(locals.user.id)) {
    return json({ error: 'account is disabled' }, { status: 403 });
  }

  const body = (await request.json().catch(() => null)) as { name?: unknown } | null;
  const name = typeof body?.name === 'string' ? body.name : '';

  try {
    const created = await createUserAPIKey(locals.user.id, name);
    return json(created, { status: 201 });
  } catch (error) {
    return json(
      { error: error instanceof Error ? error.message : 'Failed to create API key.' },
      { status: 400 }
    );
  }
};
