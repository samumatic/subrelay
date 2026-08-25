import { APIError, betterAuth } from 'better-auth';
import { createLocalAccountIssuer, createOAuthAccountIssuer } from 'better-auth/db';
import { getMigrations } from 'better-auth/db/migration';
import { genericOAuth } from 'better-auth/plugins';
import { sveltekitCookies } from 'better-auth/svelte-kit';
import { createHash } from 'node:crypto';
import { mkdir } from 'node:fs/promises';
import { dirname, join } from 'node:path';
import { building } from '$app/environment';
import { getRequestEvent } from '$app/server';
import { env as privateEnv } from '$env/dynamic/private';
import { buildOidcProviderConfig } from '$lib/admin-settings.server';
import { getAuthDb } from '$lib/auth-db.server';

const dataDir = privateEnv.SUBRELAY_DATA_DIR || 'data';
const database = await createDatabase(join(dataDir, 'subrelay.sqlite'));

async function createDatabase(path: string) {
  await mkdir(dirname(path), { recursive: true });
  const isBun = typeof Bun !== 'undefined';

  if (isBun) {
    const { Database } = await import('bun:sqlite');
    const db = new Database(path);
    db.exec('PRAGMA foreign_keys = ON');
    db.exec('PRAGMA busy_timeout = 5000');
    db.exec('PRAGMA journal_mode = WAL');
    return db;
  }

  const { DatabaseSync } = await import('node:sqlite');
  const db = new DatabaseSync(path);
  db.exec('PRAGMA foreign_keys = ON');
  db.exec('PRAGMA busy_timeout = 5000');
  db.exec('PRAGMA journal_mode = WAL');
  return db;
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

export async function isUserRegistrationEnabled() {
  try {
    const row = querySingle(
      'SELECT enable_user_registration as enabled FROM subrelay_settings WHERE id = 1'
    ) as { enabled?: number } | null;
    return Number(row?.enabled ?? 0) === 1;
  } catch {
    return false;
  }
}

export async function isEmailPasswordLoginDisabled() {
  try {
    const row = querySingle(
      'SELECT oidc_enabled as oidcEnabled, disable_email_password_login as disabled FROM subrelay_settings WHERE id = 1'
    ) as { oidcEnabled?: number; disabled?: number } | null;
    const oidcEnabled = Number(row?.oidcEnabled ?? 0) === 1;
    const disabled = Number(row?.disabled ?? 0) === 1;
    return oidcEnabled && disabled;
  } catch {
    return false;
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

const buildFallbackSecret = building
  ? createHash('sha256').update('subrelay-build-fallback-secret').digest('hex')
  : undefined;

const authSecret =
  privateEnv.BETTER_AUTH_SECRET ||
  privateEnv.AUTH_SECRET ||
  buildFallbackSecret;

const authConfig = {
  appName: 'SubRelay',
  secret: authSecret,
  baseURL: privateEnv.APP_URL,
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
          if (count === 0) {
            return { data: user };
          }

          const registrationEnabled = await isUserRegistrationEnabled();
          if (!registrationEnabled) {
            throw new APIError('FORBIDDEN', {
              message: 'User registration is disabled by the administrator.'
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

async function backfillAccountIssuer() {
  try {
    const db = await getAuthDb();
    const columns = db.all('PRAGMA table_info(account)') as Array<{ name: string }>;
    if (columns.length === 0 || columns.some((column) => column.name === 'issuer')) {
      return;
    }

    db.run('ALTER TABLE account ADD COLUMN issuer text');

    const accounts = db.all('SELECT id, providerId FROM account WHERE issuer IS NULL') as Array<{
      id: string;
      providerId: string;
    }>;

    for (const account of accounts) {
      const issuer =
        account.providerId === 'credential'
          ? createLocalAccountIssuer(account.providerId)
          : createOAuthAccountIssuer(account.providerId);
      db.run('UPDATE account SET issuer = ? WHERE id = ?', [issuer, account.id]);
    }
  } catch (error) {
    console.error('[SubRelay] Failed to backfill account.issuer column:', error);
  }
}

let migrationsPromise: Promise<void> | null = null;

async function ensureMigrations() {
  if (!migrationsPromise) {
    migrationsPromise = (async () => {
      try {
        await backfillAccountIssuer();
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
