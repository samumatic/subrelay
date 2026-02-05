import { env as privateEnv } from '$env/dynamic/private';
import { mkdir } from 'node:fs/promises';
import { dirname, join } from 'node:path';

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
  const dataDir = privateEnv.SUBRELAY_DATA_DIR || 'data';
  const dbPath = join(dataDir, 'subrelay.sqlite');
  await mkdir(dirname(dbPath), { recursive: true });
  const isBun = typeof Bun !== 'undefined';

  if (isBun) {
    const { Database } = await import('bun:sqlite');
    const db = new Database(dbPath);
    const wrapper = createWrapper((sql) => db.query(sql));
    wrapper.run('PRAGMA foreign_keys = ON');
    wrapper.run('PRAGMA busy_timeout = 5000');
    wrapper.run('PRAGMA journal_mode = WAL');
    return wrapper;
  }

  const { DatabaseSync } = await import('node:sqlite');
  const db = new DatabaseSync(dbPath);
  const wrapper = createWrapper((sql) => db.prepare(sql));
  wrapper.run('PRAGMA foreign_keys = ON');
  wrapper.run('PRAGMA busy_timeout = 5000');
  wrapper.run('PRAGMA journal_mode = WAL');
  return wrapper;
}

function createWrapper(prepare: (sql: string) => DbStatement): AuthDb {
  return {
    all: (sql, params = []) => prepare(sql).all(...params),
    get: (sql, params = []) => prepare(sql).get(...params) as unknown,
    run: (sql, params = []) => prepare(sql).run(...params)
  };
}
