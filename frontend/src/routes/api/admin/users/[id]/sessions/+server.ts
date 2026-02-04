import { json } from '@sveltejs/kit';
import { getAuthDb } from '$lib/auth-db.server';
import { isAdminUser } from '$lib/user-management.server';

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

  const db = await getAuthDb();
  db.run(`DELETE FROM session WHERE userId = ?`, [userId]);

  return json({ status: 'revoked' });
};
