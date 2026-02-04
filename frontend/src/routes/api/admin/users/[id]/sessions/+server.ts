import { json } from '@sveltejs/kit';
import { getAuthDb } from '$lib/auth-db.server';

export const DELETE = async ({ locals, params }) => {
  if (!locals.user) {
    return json({ error: 'unauthorized' }, { status: 401 });
  }

  const userId = params.id;
  if (!userId) {
    return json({ error: 'missing user id' }, { status: 400 });
  }

  const db = await getAuthDb();
  db.run(`DELETE FROM session WHERE userId = ?`, [userId]);

  return json({ status: 'revoked' });
};
