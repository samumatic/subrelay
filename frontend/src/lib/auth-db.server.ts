import { env as privateEnv } from '$env/dynamic/private';

type DbStatement = {
  all: (...params: unknown[]) => unknown[];
  get: (...params: unknown[]) => unknown;
  run: (...params: unknown[]) => unknown;
};

type AuthDb = {
  all: (sql: string, params?: unknown[]) => unknown[];
  get: (sql: string, params?: unknown[]) => unknown | undefined;
  run: (sql: string, params?: unknown[]) => unknown;
};

let dbPromise: Promise<AuthDb> | null = null;

export function getAuthDb(): Promise<AuthDb> {
  if (!dbPromise) {
    dbPromise = createAuthDb();
  }
  return dbPromise;
}

async function createAuthDb(): Promise<AuthDb> {
  const dbPath = privateEnv.BETTER_AUTH_DB_PATH || 'data/auth.sqlite';
  const isBun = typeof Bun !== 'undefined';

  if (isBun) {
    const { Database } = await import('bun:sqlite');
    const db = new Database(dbPath);
    return createWrapper((sql) => db.query(sql));
  }

  const { DatabaseSync } = await import('node:sqlite');
  const db = new DatabaseSync(dbPath);
  return createWrapper((sql) => db.prepare(sql));
}

function createWrapper(prepare: (sql: string) => DbStatement): AuthDb {
  return {
    all: (sql, params = []) => prepare(sql).all(...params),
    get: (sql, params = []) => prepare(sql).get(...params) as unknown,
    run: (sql, params = []) => prepare(sql).run(...params)
  };
}
