import { APIError, betterAuth } from 'better-auth';
import { getMigrations } from 'better-auth/db';
import { genericOAuth } from 'better-auth/plugins';
import { sveltekitCookies } from 'better-auth/svelte-kit';
import { mkdir } from 'node:fs/promises';
import { dirname, join } from 'node:path';
import { building } from '$app/environment';
import { getRequestEvent } from '$app/server';
import { env as privateEnv } from '$env/dynamic/private';
import { buildOidcProviderConfig } from '$lib/admin-settings.server';

const dataDir = privateEnv.SUBRELAY_DATA_DIR || 'data';
const database = await createDatabase(join(dataDir, 'auth.sqlite'));

async function createDatabase(path: string) {
  await mkdir(dirname(path), { recursive: true });
  const isBun = typeof Bun !== 'undefined';

  if (isBun) {
    const { Database } = await import('bun:sqlite');
    return new Database(path);
  }

  const { DatabaseSync } = await import('node:sqlite');
  return new DatabaseSync(path);
}

function querySingle(sql: string) {
  const db = database as unknown as {
    query?: (statement: string) => { get: () => unknown };
    prepare?: (statement: string) => { get: () => unknown };
  };

  if (typeof db.query === 'function') {
    return db.query(sql).get();
  }

  if (typeof db.prepare === 'function') {
    return db.prepare(sql).get();
  }

  return null;
}

export async function getUserCount() {
  try {
    const row = querySingle('SELECT COUNT(*) as count FROM user') as { count?: number } | null;
    return Number(row?.count ?? 0);
  } catch {
    return 0;
  }
}

export async function isSetupRequired() {
  return (await getUserCount()) === 0;
}

const oidcProvider = await buildOidcProviderConfig();

const plugins = [sveltekitCookies(getRequestEvent)];
if (oidcProvider) {
  plugins.unshift(
    genericOAuth({
      config: [oidcProvider]
    })
  );
}

const authSecret =
  privateEnv.BETTER_AUTH_SECRET ||
  privateEnv.AUTH_SECRET ||
  (building ? 'subrelay-build-secret-change-me' : undefined);

const authConfig = {
  appName: 'SubRelay',
  secret: authSecret,
  baseURL: privateEnv.BETTER_AUTH_URL || privateEnv.BETTER_AUTH_BASE_URL,
  account: {
    accountLinking: {
      enabled: true
    }
  },
  database,
  databaseHooks: {
    user: {
      create: {
        async before(user) {
          const count = await getUserCount();
          if (count > 0) {
            throw new APIError('FORBIDDEN', {
              message: 'Admin account already created. Sign-ups are disabled.'
            });
          }

          return { data: user };
        }
      }
    }
  },
  emailAndPassword: {
    enabled: true,
    minPasswordLength: 12,
    maxPasswordLength: 128
  },
  plugins
};

let migrationsPromise: Promise<void> | null = null;

async function ensureMigrations() {
  if (!migrationsPromise) {
    migrationsPromise = (async () => {
      try {
        const { toBeCreated, toBeAdded, runMigrations } = await getMigrations(authConfig);
        if (toBeCreated.length === 0 && toBeAdded.length === 0) {
          return;
        }
        await runMigrations();
      } catch (error) {
        console.error('[SubRelay] Better Auth migrations failed:', error);
      }
    })();
  }

  return migrationsPromise;
}

await ensureMigrations();

export const auth = betterAuth(authConfig);
