import { json } from '@sveltejs/kit';
import { getAuthDb } from '$lib/auth-db.server';

export const GET = async ({ locals }) => {
  if (!locals.user) {
    return json({ error: 'unauthorized' }, { status: 401 });
  }

  const db = await getAuthDb();

  const users = (db.all(
    `SELECT id, name, email, emailVerified, image, createdAt, updatedAt FROM user ORDER BY createdAt`
  ) || []) as Array<Record<string, unknown>>;

  const accounts = (db.all(
    `SELECT id, accountId, providerId, userId, createdAt, updatedAt FROM account`
  ) || []) as Array<Record<string, unknown>>;

  const sessions = (db.all(
    `SELECT id, userId, createdAt, expiresAt, ipAddress, userAgent FROM session`
  ) || []) as Array<Record<string, unknown>>;

  const payload = users.map((user) => {
    const userId = user.id as string;
    const userAccounts = accounts.filter((account) => account.userId === userId);
    const userSessions = sessions.filter((session) => session.userId === userId);

    return {
      ...user,
      accounts: userAccounts,
      sessions: userSessions
    };
  });

  return json({ users: payload });
};
