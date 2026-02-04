import { randomUUID } from 'node:crypto';
import { hashPassword, verifyPassword } from 'better-auth/crypto';
import { getAuthDb } from '$lib/auth-db.server';

export const PASSWORD_MIN_LENGTH = 12;
export const PASSWORD_MAX_LENGTH = 128;

export type UserRole = 'admin' | 'user';

type UserMetaRow = {
  userId: string;
  role: UserRole;
  disabled: number;
  disabledReason: string | null;
  createdAt: string;
  updatedAt: string;
};

type AccountRow = {
  id: string;
  userId: string;
  providerId: string;
  accountId: string;
  password: string | null;
};

type UserRow = {
  id: string;
  name: string;
  email: string;
  emailVerified: number;
  image: string | null;
  createdAt: string;
  updatedAt: string;
};

type SessionRow = {
  id: string;
  userId: string;
  createdAt: string;
  expiresAt: string;
  ipAddress: string | null;
  userAgent: string | null;
};

export function validatePasswordStrength(password: string): string | null {
  if (password.length < PASSWORD_MIN_LENGTH) {
    return `Password must be at least ${PASSWORD_MIN_LENGTH} characters.`;
  }
  if (password.length > PASSWORD_MAX_LENGTH) {
    return `Password must be at most ${PASSWORD_MAX_LENGTH} characters.`;
  }
  if (!/[a-z]/.test(password)) {
    return 'Password must include a lowercase letter.';
  }
  if (!/[A-Z]/.test(password)) {
    return 'Password must include an uppercase letter.';
  }
  if (!/[0-9]/.test(password)) {
    return 'Password must include a number.';
  }
  if (!/[^A-Za-z0-9]/.test(password)) {
    return 'Password must include a symbol.';
  }
  return null;
}

export async function ensureUserManagementSchema() {
  const db = await getAuthDb();
  db.run(`
    CREATE TABLE IF NOT EXISTS subrelay_user_meta (
      userId TEXT PRIMARY KEY REFERENCES user(id) ON DELETE CASCADE,
      role TEXT NOT NULL DEFAULT 'user',
      disabled INTEGER NOT NULL DEFAULT 0,
      disabledReason TEXT,
      createdAt TEXT NOT NULL,
      updatedAt TEXT NOT NULL
    )
  `);
  db.run(`CREATE INDEX IF NOT EXISTS idx_subrelay_user_meta_role ON subrelay_user_meta(role)`);

  const now = new Date().toISOString();
  db.run(
    `
      INSERT OR IGNORE INTO subrelay_user_meta (userId, role, disabled, disabledReason, createdAt, updatedAt)
      SELECT
        u.id,
        CASE
          WHEN u.id = (SELECT id FROM user ORDER BY createdAt ASC LIMIT 1) THEN 'admin'
          ELSE 'user'
        END,
        0,
        NULL,
        ?,
        ?
      FROM user u
    `,
    [now, now]
  );
}

export async function isAdminUser(userId: string | null | undefined) {
  if (!userId) return false;
  await ensureUserManagementSchema();
  const db = await getAuthDb();
  const row = db.get(
    `
      SELECT role, disabled
      FROM subrelay_user_meta
      WHERE userId = ?
    `,
    [userId]
  ) as { role?: string; disabled?: number } | undefined;

  return row?.role === 'admin' && Number(row?.disabled ?? 0) === 0;
}

export async function isUserDisabled(userId: string | null | undefined) {
  if (!userId) return false;
  await ensureUserManagementSchema();
  const db = await getAuthDb();
  const row = db.get(
    `
      SELECT disabled
      FROM subrelay_user_meta
      WHERE userId = ?
    `,
    [userId]
  ) as { disabled?: number } | undefined;
  return Number(row?.disabled ?? 0) === 1;
}

export async function listUsersWithMetadata() {
  await ensureUserManagementSchema();
  const db = await getAuthDb();

  const users = (db.all(
    `SELECT id, name, email, emailVerified, image, createdAt, updatedAt FROM user ORDER BY createdAt`
  ) || []) as UserRow[];

  const accounts = (db.all(
    `SELECT id, accountId, providerId, userId, createdAt, updatedAt FROM account ORDER BY createdAt`
  ) || []) as Array<Record<string, unknown>>;

  const sessions = (db.all(
    `SELECT id, userId, createdAt, expiresAt, ipAddress, userAgent FROM session ORDER BY createdAt DESC`
  ) || []) as SessionRow[];

  const metaRows = (db.all(
    `SELECT userId, role, disabled, disabledReason, createdAt, updatedAt FROM subrelay_user_meta`
  ) || []) as UserMetaRow[];

  const metaByUserId = new Map(metaRows.map((meta) => [meta.userId, meta]));

  return users.map((user) => {
    const userId = user.id;
    const userAccounts = accounts.filter((account) => account.userId === userId);
    const userSessions = sessions.filter((session) => session.userId === userId);
    const userMeta = metaByUserId.get(userId);

    return {
      ...user,
      role: userMeta?.role || 'user',
      disabled: Number(userMeta?.disabled ?? 0) === 1,
      disabledReason: userMeta?.disabledReason || null,
      accounts: userAccounts,
      sessions: userSessions
    };
  });
}

export async function createManagedUser(input: {
  name: string;
  email: string;
  password: string;
  role?: UserRole;
}) {
  await ensureUserManagementSchema();
  const db = await getAuthDb();

  const email = input.email.trim().toLowerCase();
  const name = input.name.trim();
  const role: UserRole = input.role === 'admin' ? 'admin' : 'user';
  const passwordError = validatePasswordStrength(input.password);
  if (!name) {
    throw new Error('Name is required.');
  }
  if (!email) {
    throw new Error('Email is required.');
  }
  if (passwordError) {
    throw new Error(passwordError);
  }

  const existing = db.get(`SELECT id FROM user WHERE email = ?`, [email]) as { id?: string } | undefined;
  if (existing?.id) {
    throw new Error('A user with this email already exists.');
  }

  const now = new Date().toISOString();
  const userId = randomUUID();
  const accountId = randomUUID();
  const passwordHash = await hashPassword(input.password);

  db.run('BEGIN');
  try {
    db.run(
      `
        INSERT INTO user (id, name, email, emailVerified, image, createdAt, updatedAt)
        VALUES (?, ?, ?, ?, ?, ?, ?)
      `,
      [userId, name, email, 1, null, now, now]
    );

    db.run(
      `
        INSERT INTO account (
          id, accountId, providerId, userId, accessToken, refreshToken, idToken,
          accessTokenExpiresAt, refreshTokenExpiresAt, scope, password, createdAt, updatedAt
        )
        VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
      `,
      [accountId, userId, 'credential', userId, null, null, null, null, null, null, passwordHash, now, now]
    );

    db.run(
      `
        INSERT INTO subrelay_user_meta (userId, role, disabled, disabledReason, createdAt, updatedAt)
        VALUES (?, ?, 0, NULL, ?, ?)
      `,
      [userId, role, now, now]
    );

    db.run('COMMIT');
  } catch (error) {
    db.run('ROLLBACK');
    throw error;
  }

  return { id: userId, email, name, role };
}

export async function setManagedUserRole(userId: string, role: UserRole) {
  await ensureUserManagementSchema();
  const db = await getAuthDb();

  const meta = db.get(`SELECT role FROM subrelay_user_meta WHERE userId = ?`, [userId]) as
    | { role?: string }
    | undefined;
  if (!meta) {
    throw new Error('User not found.');
  }
  if (meta.role === 'admin' && role !== 'admin') {
    const adminCount = db.get(
      `SELECT COUNT(*) as count FROM subrelay_user_meta WHERE role = 'admin' AND disabled = 0`
    ) as { count?: number } | undefined;
    if (Number(adminCount?.count ?? 0) <= 1) {
      throw new Error('At least one active admin is required.');
    }
  }

  db.run(`UPDATE subrelay_user_meta SET role = ?, updatedAt = ? WHERE userId = ?`, [
    role,
    new Date().toISOString(),
    userId
  ]);
}

export async function setManagedUserDisabled(userId: string, disabled: boolean, reason: string | null = null) {
  await ensureUserManagementSchema();
  const db = await getAuthDb();
  const meta = db.get(`SELECT role FROM subrelay_user_meta WHERE userId = ?`, [userId]) as
    | { role?: string }
    | undefined;
  if (!meta) {
    throw new Error('User not found.');
  }
  if (disabled && meta.role === 'admin') {
    const adminCount = db.get(
      `SELECT COUNT(*) as count FROM subrelay_user_meta WHERE role = 'admin' AND disabled = 0`
    ) as { count?: number } | undefined;
    if (Number(adminCount?.count ?? 0) <= 1) {
      throw new Error('At least one active admin is required.');
    }
  }

  const now = new Date().toISOString();
  db.run(`UPDATE subrelay_user_meta SET disabled = ?, disabledReason = ?, updatedAt = ? WHERE userId = ?`, [
    disabled ? 1 : 0,
    disabled ? reason || 'Disabled by admin' : null,
    now,
    userId
  ]);
  if (disabled) {
    db.run(`DELETE FROM session WHERE userId = ?`, [userId]);
  }
}

export async function deleteManagedUser(userId: string) {
  await ensureUserManagementSchema();
  const db = await getAuthDb();
  const meta = db.get(`SELECT role FROM subrelay_user_meta WHERE userId = ?`, [userId]) as
    | { role?: string }
    | undefined;
  if (!meta) {
    throw new Error('User not found.');
  }
  if (meta.role === 'admin') {
    const adminCount = db.get(
      `SELECT COUNT(*) as count FROM subrelay_user_meta WHERE role = 'admin' AND disabled = 0`
    ) as { count?: number } | undefined;
    if (Number(adminCount?.count ?? 0) <= 1) {
      throw new Error('At least one active admin is required.');
    }
  }

  db.run(`DELETE FROM user WHERE id = ?`, [userId]);
}

export async function adminResetUserPassword(userId: string, password: string) {
  await ensureUserManagementSchema();
  const db = await getAuthDb();
  const passwordError = validatePasswordStrength(password);
  if (passwordError) {
    throw new Error(passwordError);
  }

  const user = db.get(`SELECT id FROM user WHERE id = ?`, [userId]) as { id?: string } | undefined;
  if (!user?.id) {
    throw new Error('User not found.');
  }

  const now = new Date().toISOString();
  const passwordHash = await hashPassword(password);
  const credentialAccount = db.get(
    `SELECT id, userId, providerId, accountId, password FROM account WHERE userId = ? AND providerId = 'credential'`,
    [userId]
  ) as AccountRow | undefined;

  if (credentialAccount?.id) {
    db.run(`UPDATE account SET password = ?, updatedAt = ? WHERE id = ?`, [passwordHash, now, credentialAccount.id]);
  } else {
    db.run(
      `
        INSERT INTO account (
          id, accountId, providerId, userId, accessToken, refreshToken, idToken,
          accessTokenExpiresAt, refreshTokenExpiresAt, scope, password, createdAt, updatedAt
        )
        VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
      `,
      [randomUUID(), userId, 'credential', userId, null, null, null, null, null, null, passwordHash, now, now]
    );
  }

  db.run(`DELETE FROM session WHERE userId = ?`, [userId]);
}

export async function changeOwnPassword(input: {
  userId: string;
  currentPassword: string;
  newPassword: string;
  currentSessionId?: string | null;
}) {
  await ensureUserManagementSchema();
  const db = await getAuthDb();

  const passwordError = validatePasswordStrength(input.newPassword);
  if (passwordError) {
    throw new Error(passwordError);
  }

  const account = db.get(
    `SELECT id, userId, providerId, accountId, password FROM account WHERE userId = ? AND providerId = 'credential'`,
    [input.userId]
  ) as AccountRow | undefined;

  if (!account?.password) {
    throw new Error('No password account is configured for this user.');
  }

  const valid = await verifyPassword({ hash: account.password, password: input.currentPassword });
  if (!valid) {
    throw new Error('Current password is incorrect.');
  }

  if (input.currentPassword === input.newPassword) {
    throw new Error('New password must be different from your current password.');
  }

  const now = new Date().toISOString();
  const passwordHash = await hashPassword(input.newPassword);
  db.run(`UPDATE account SET password = ?, updatedAt = ? WHERE id = ?`, [passwordHash, now, account.id]);

  if (input.currentSessionId) {
    db.run(`DELETE FROM session WHERE userId = ? AND id <> ?`, [input.userId, input.currentSessionId]);
  } else {
    db.run(`DELETE FROM session WHERE userId = ?`, [input.userId]);
  }
}

export async function getUserSecurityState(userId: string) {
  await ensureUserManagementSchema();
  const db = await getAuthDb();
  const meta = db.get(
    `SELECT userId, role, disabled, disabledReason, createdAt, updatedAt FROM subrelay_user_meta WHERE userId = ?`,
    [userId]
  ) as UserMetaRow | undefined;
  return meta;
}

export async function getUsersForAdminSummary() {
  return listUsersWithMetadata();
}

export async function getLatestSessionForUser(userId: string) {
  const db = await getAuthDb();
  return db.get(
    `SELECT id, userId, createdAt, expiresAt, ipAddress, userAgent FROM session WHERE userId = ? ORDER BY createdAt DESC LIMIT 1`,
    [userId]
  ) as SessionRow | undefined;
}
