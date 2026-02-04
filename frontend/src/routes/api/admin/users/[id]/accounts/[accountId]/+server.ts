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
  const accountId = params.accountId;
  if (!userId || !accountId) {
    return json({ error: 'missing parameters' }, { status: 400 });
  }

  const db = await getAuthDb();
  const account = db.get(`SELECT id, userId FROM account WHERE id = ?`, [accountId]) as
    | { id: string; userId: string }
    | undefined;

  if (!account) {
    return json({ error: 'account not found' }, { status: 404 });
  }
  if (account.userId !== userId) {
    return json({ error: 'account does not belong to user' }, { status: 403 });
  }

  const count = db.get(`SELECT COUNT(*) as count FROM account WHERE userId = ?`, [userId]) as
    | { count?: number }
    | undefined;
  const remaining = Number(count?.count ?? 0);
  if (remaining <= 1) {
    return json({ error: 'cannot remove last account' }, { status: 400 });
  }

  db.run(`DELETE FROM account WHERE id = ?`, [accountId]);
  return json({ status: 'removed' });
};
