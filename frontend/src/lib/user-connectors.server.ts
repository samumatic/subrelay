import { getAuthDb } from '$lib/auth-db.server';

export type UserConnectorSettings = {
  newpipe: {
    enabled: boolean;
  };
  invidious: {
    enabled: boolean;
    instance: string;
  };
  tubeshelf: {
    enabled: boolean;
    endpoint: string;
    /** Whether a TubeShelf API key is saved. The key itself never leaves the server. */
    hasApiKey: boolean;
    /** Also sync watched videos on pull/push. Defaults to on. */
    syncWatched: boolean;
  };
};

/**
 * What a save may do with the TubeShelf API key: a non-empty `apiKey` replaces
 * it, `clearApiKey` removes it, and neither keeps the saved one.
 */
export type TubeShelfApiKeyChange = {
  apiKey?: string;
  clearApiKey?: boolean;
};

const MAX_TUBESHELF_API_KEY_LENGTH = 512;

const DEFAULT_SETTINGS: UserConnectorSettings = {
  newpipe: { enabled: false },
  invidious: { enabled: false, instance: '' },
  tubeshelf: { enabled: false, endpoint: '', hasApiKey: false, syncWatched: true }
};

type ConnectorRow = {
  connectorId: string;
  enabled: number;
  config: string;
};

function boolToInt(value: boolean) {
  return value ? 1 : 0;
}

function parseConfig(raw: string) {
  try {
    const parsed = JSON.parse(raw);
    return parsed && typeof parsed === 'object' ? (parsed as Record<string, unknown>) : {};
  } catch {
    return {};
  }
}

function normalizeInvidiousInstance(value: string) {
  const trimmed = value.trim();
  if (!trimmed) {
    return '';
  }
  const withScheme =
    trimmed.startsWith('http://') || trimmed.startsWith('https://')
      ? trimmed
      : `https://${trimmed}`;
  let parsed: URL;
  try {
    parsed = new URL(withScheme);
  } catch {
    throw new Error('Invidious instance must be a valid URL.');
  }
  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
    throw new Error('Invidious instance must use http or https.');
  }
  parsed.hash = '';
  return parsed.toString().replace(/\/$/, '');
}

function endpointOrigin(endpoint: string) {
  try {
    return endpoint ? new URL(endpoint).origin.toLowerCase() : '';
  } catch {
    return '';
  }
}

function normalizeTubeShelfApiKey(value: string) {
  const key = value.trim();
  if (key.length > MAX_TUBESHELF_API_KEY_LENGTH || /\s/.test(key)) {
    throw new Error('TubeShelf API key looks invalid. Paste it exactly as TubeShelf showed it.');
  }
  return key;
}

function readTubeShelfConfig(raw: string) {
  const config = parseConfig(raw || '{}');
  return {
    endpoint: typeof config.endpoint === 'string' ? config.endpoint : '',
    apiKey: typeof config.apiKey === 'string' ? config.apiKey.trim() : '',
    // Configs saved before watched sync existed have no field: default on.
    syncWatched: config.syncWatched !== false
  };
}

function normalizeTubeShelfEndpoint(value: string) {
  const trimmed = value.trim();
  if (!trimmed) {
    return '';
  }
  const withScheme =
    trimmed.startsWith('http://') || trimmed.startsWith('https://')
      ? trimmed
      : `https://${trimmed}`;
  let parsed: URL;
  try {
    parsed = new URL(withScheme);
  } catch {
    throw new Error('TubeShelf endpoint must be a valid URL.');
  }
  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
    throw new Error('TubeShelf endpoint must use http or https.');
  }
  parsed.hash = '';
  return parsed.toString().replace(/\/$/, '');
}

export async function ensureUserConnectorSchema() {
  const db = await getAuthDb();
  db.run(`
    CREATE TABLE IF NOT EXISTS subrelay_user_connector_settings (
      userId TEXT NOT NULL REFERENCES user(id) ON DELETE CASCADE,
      connectorId TEXT NOT NULL,
      enabled INTEGER NOT NULL DEFAULT 0,
      config TEXT NOT NULL DEFAULT '{}',
      updatedAt TEXT NOT NULL,
      PRIMARY KEY (userId, connectorId)
    )
  `);
}

export async function getUserConnectorSettings(userId: string): Promise<UserConnectorSettings> {
  await ensureUserConnectorSchema();
  const db = await getAuthDb();
  const rows = (db.all(
    `
      SELECT connectorId, enabled, config
      FROM subrelay_user_connector_settings
      WHERE userId = ?
    `,
    [userId]
  ) || []) as ConnectorRow[];

  const out: UserConnectorSettings = {
    newpipe: { ...DEFAULT_SETTINGS.newpipe },
    invidious: { ...DEFAULT_SETTINGS.invidious },
    tubeshelf: { ...DEFAULT_SETTINGS.tubeshelf }
  };

  for (const row of rows) {
    const connectorId = String(row.connectorId || '').toLowerCase();
    const enabled = Number(row.enabled ?? 0) === 1;
    const config = parseConfig(row.config || '{}');

    if (connectorId === 'newpipe') {
      out.newpipe.enabled = enabled;
      continue;
    }

    if (connectorId === 'invidious') {
      out.invidious.enabled = enabled;
      if (typeof config.instance === 'string') {
        try {
          out.invidious.instance = normalizeInvidiousInstance(config.instance);
        } catch {
          out.invidious.instance = '';
        }
      } else {
        out.invidious.instance = '';
      }
      continue;
    }

    if (connectorId === 'tubeshelf') {
      out.tubeshelf.enabled = enabled;
      const tubeshelfConfig = readTubeShelfConfig(row.config);
      out.tubeshelf.hasApiKey = tubeshelfConfig.apiKey.length > 0;
      out.tubeshelf.syncWatched = tubeshelfConfig.syncWatched;
      if (typeof config.endpoint === 'string') {
        try {
          out.tubeshelf.endpoint = normalizeTubeShelfEndpoint(config.endpoint);
        } catch {
          out.tubeshelf.endpoint = '';
        }
      } else {
        out.tubeshelf.endpoint = '';
      }
    }
  }

  return out;
}

export async function saveUserConnectorSettings(
  userId: string,
  input: UserConnectorSettings,
  apiKeyChange: TubeShelfApiKeyChange = {}
): Promise<UserConnectorSettings> {
  await ensureUserConnectorSchema();
  const db = await getAuthDb();

  const existingRow = db.get(
    `SELECT config FROM subrelay_user_connector_settings WHERE userId = ? AND connectorId = 'tubeshelf'`,
    [userId]
  ) as { config?: string } | undefined;
  const existingTubeShelf = readTubeShelfConfig(existingRow?.config || '{}');

  const normalized: UserConnectorSettings = {
    newpipe: {
      enabled: Boolean(input.newpipe?.enabled)
    },
    invidious: {
      enabled: Boolean(input.invidious?.enabled),
      instance: normalizeInvidiousInstance(input.invidious?.instance || '')
    },
    tubeshelf: {
      enabled: Boolean(input.tubeshelf?.enabled),
      endpoint: normalizeTubeShelfEndpoint(input.tubeshelf?.endpoint || ''),
      hasApiKey: false,
      syncWatched: input.tubeshelf?.syncWatched !== false
    }
  };

  let tubeshelfApiKey = existingTubeShelf.apiKey;
  const newApiKey = normalizeTubeShelfApiKey(apiKeyChange.apiKey || '');
  if (newApiKey) {
    tubeshelfApiKey = newApiKey;
  } else if (apiKeyChange.clearApiKey) {
    tubeshelfApiKey = '';
  } else if (
    tubeshelfApiKey &&
    endpointOrigin(normalized.tubeshelf.endpoint) !== endpointOrigin(existingTubeShelf.endpoint)
  ) {
    // A key belongs to one TubeShelf instance; pointing the connector at a
    // different host must not carry the old instance's key along.
    tubeshelfApiKey = '';
  }
  normalized.tubeshelf.hasApiKey = tubeshelfApiKey.length > 0;

  const now = new Date().toISOString();

  db.run(
    `
      INSERT INTO subrelay_user_connector_settings (userId, connectorId, enabled, config, updatedAt)
      VALUES (?, 'newpipe', ?, '{}', ?)
      ON CONFLICT(userId, connectorId)
      DO UPDATE SET enabled = excluded.enabled, config = excluded.config, updatedAt = excluded.updatedAt
    `,
    [userId, boolToInt(normalized.newpipe.enabled), now]
  );

  db.run(
    `
      INSERT INTO subrelay_user_connector_settings (userId, connectorId, enabled, config, updatedAt)
      VALUES (?, 'invidious', ?, ?, ?)
      ON CONFLICT(userId, connectorId)
      DO UPDATE SET enabled = excluded.enabled, config = excluded.config, updatedAt = excluded.updatedAt
    `,
    [userId, boolToInt(normalized.invidious.enabled), JSON.stringify({ instance: normalized.invidious.instance }), now]
  );

  db.run(
    `
      INSERT INTO subrelay_user_connector_settings (userId, connectorId, enabled, config, updatedAt)
      VALUES (?, 'tubeshelf', ?, ?, ?)
      ON CONFLICT(userId, connectorId)
      DO UPDATE SET enabled = excluded.enabled, config = excluded.config, updatedAt = excluded.updatedAt
    `,
    [
      userId,
      boolToInt(normalized.tubeshelf.enabled),
      JSON.stringify(
        {
          endpoint: normalized.tubeshelf.endpoint,
          syncWatched: normalized.tubeshelf.syncWatched,
          ...(tubeshelfApiKey ? { apiKey: tubeshelfApiKey } : {})
        }
      ),
      now
    ]
  );

  return normalized;
}
