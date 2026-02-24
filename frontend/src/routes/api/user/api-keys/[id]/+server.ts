import { json } from '@sveltejs/kit';
import { revokeUserAPIKey } from '$lib/api-keys.server';
import { isUserDisabled } from '$lib/user-management.server';

export const DELETE = async ({ locals, params }) => {
  if (!locals.user?.id) {
    return json({ error: 'unauthorized' }, { status: 401 });
  }
  if (await isUserDisabled(locals.user.id)) {
    return json({ error: 'account is disabled' }, { status: 403 });
  }

  const keyId = (params.id || '').trim();
  if (!keyId) {
    return json({ error: 'key id is required' }, { status: 400 });
  }

  try {
    const result = await revokeUserAPIKey(locals.user.id, keyId);
    return json(result);
  } catch (error) {
    return json(
      { error: error instanceof Error ? error.message : 'Failed to revoke API key.' },
      { status: 400 }
    );
  }
};
