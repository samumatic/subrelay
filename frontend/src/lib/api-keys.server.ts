import { createHash, randomBytes, randomUUID } from 'node:crypto';
import { env as privateEnv } from '$env/dynamic/private';
import { getAuthDb } from '$lib/auth-db.server';

type APIKeyRow = {
  id: string;
  userId: string;
  name: string;
  keyPrefix: string;
  createdAt: string;
  lastUsedAt: string | null;
  revokedAt: string | null;
};

export type UserAPIKeySummary = {
  id: string;
  name: string;
  keyPrefix: string;
  createdAt: string;
  lastUsedAt: string | null;
  revokedAt: string | null;
  active: boolean;
};

function hashAPIKey(token: string) {
  return createHash('sha256').update(token).digest('hex');
}

function normalizeName(value: string | null | undefined) {
  const trimmed = (value || '').trim();
  if (!trimmed) return 'API key';
  return trimmed.slice(0, 80);
}

function mapKeyRow(row: APIKeyRow): UserAPIKeySummary {
  return {
    id: row.id,
    name: row.name,
    keyPrefix: row.keyPrefix,
    createdAt: row.createdAt,
    lastUsedAt: row.lastUsedAt || null,
    revokedAt: row.revokedAt || null,
    active: !row.revokedAt
  };
}

export async function ensureUserAPIKeySchema() {
  const db = await getAuthDb();
  db.run(`
    CREATE TABLE IF NOT EXISTS subrelay_api_keys (
      id TEXT PRIMARY KEY,
      userId TEXT NOT NULL REFERENCES user(id) ON DELETE CASCADE,
      name TEXT NOT NULL,
      keyPrefix TEXT NOT NULL,
      keyHash TEXT NOT NULL UNIQUE,
      createdAt TEXT NOT NULL,
      lastUsedAt TEXT,
      revokedAt TEXT
    )
  `);
  db.run(`CREATE INDEX IF NOT EXISTS idx_subrelay_api_keys_user ON subrelay_api_keys(userId)`);
  db.run(`CREATE INDEX IF NOT EXISTS idx_subrelay_api_keys_hash ON subrelay_api_keys(keyHash)`);
}

export async function listUserAPIKeys(userId: string) {
  await ensureUserAPIKeySchema();
  const db = await getAuthDb();
  const rows = (db.all(
    `
      SELECT id, userId, name, keyPrefix, createdAt, lastUsedAt, revokedAt
      FROM subrelay_api_keys
      WHERE userId = ?
      ORDER BY createdAt DESC
    `,
    [userId]
  ) || []) as APIKeyRow[];
  return rows.map(mapKeyRow);
}

export async function createUserAPIKey(userId: string, name?: string | null) {
  await ensureUserAPIKeySchema();
  const db = await getAuthDb();

  const tokenID = randomBytes(4).toString('hex');
  const tokenSecret = randomBytes(32).toString('hex');
  const token = `srk_${tokenID}_${tokenSecret}`;
  const now = new Date().toISOString();
  const keyId = randomUUID();

  db.run(
    `
      INSERT INTO subrelay_api_keys (id, userId, name, keyPrefix, keyHash, createdAt, lastUsedAt, revokedAt)
      VALUES (?, ?, ?, ?, ?, ?, NULL, NULL)
    `,
    [keyId, userId, normalizeName(name), `srk_${tokenID}`, hashAPIKey(token), now]
  );

  return {
    apiKey: token,
    key: {
      id: keyId,
      name: normalizeName(name),
      keyPrefix: `srk_${tokenID}`,
      createdAt: now,
      lastUsedAt: null,
      revokedAt: null,
      active: true
    } satisfies UserAPIKeySummary
  };
}

export async function revokeUserAPIKey(userId: string, keyId: string) {
  await ensureUserAPIKeySchema();
  const db = await getAuthDb();

  const existing = db.get(
    `SELECT id, revokedAt FROM subrelay_api_keys WHERE id = ? AND userId = ?`,
    [keyId, userId]
  ) as { id?: string; revokedAt?: string | null } | undefined;

  if (!existing?.id) {
    throw new Error('API key not found.');
  }
  if (existing.revokedAt) {
    return { status: 'already_revoked' as const };
  }

  db.run(`UPDATE subrelay_api_keys SET revokedAt = ? WHERE id = ? AND userId = ?`, [
    new Date().toISOString(),
    keyId,
    userId
  ]);

  return { status: 'revoked' as const };
}

export function getInternalAPIProxySecret() {
  return (
    privateEnv.SUBRELAY_INTERNAL_API_SECRET ||
    privateEnv.AUTH_SECRET ||
    privateEnv.BETTER_AUTH_SECRET ||
    ''
  ).trim();
}

export function getInternalAPIProxyHeaders() {
  const secret = getInternalAPIProxySecret();
  return secret ? { 'X-SubRelay-Internal-Auth': secret } : {};
}
