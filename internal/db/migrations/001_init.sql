-- All timestamps are unix seconds.

CREATE TABLE users (
  id            TEXT PRIMARY KEY,
  email         TEXT NOT NULL UNIQUE COLLATE NOCASE,
  name          TEXT NOT NULL DEFAULT '',
  password_hash TEXT,
  oidc_issuer   TEXT,
  oidc_subject  TEXT,
  is_admin      INTEGER NOT NULL DEFAULT 0,
  disabled      INTEGER NOT NULL DEFAULT 0,
  theme         TEXT NOT NULL DEFAULT 'system', -- system | dark | light
  created_at    INTEGER NOT NULL,
  last_seen_at  INTEGER
);
CREATE UNIQUE INDEX users_oidc ON users(oidc_issuer, oidc_subject) WHERE oidc_subject IS NOT NULL;

CREATE TABLE sessions (
  token_hash TEXT PRIMARY KEY,
  user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  expires_at INTEGER NOT NULL,
  created_at INTEGER NOT NULL
);
CREATE INDEX sessions_user ON sessions(user_id);

CREATE TABLE api_keys (
  id           TEXT PRIMARY KEY,
  user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name         TEXT NOT NULL,
  key_hash     TEXT NOT NULL UNIQUE,
  created_at   INTEGER NOT NULL,
  last_used_at INTEGER
);

CREATE TABLE oidc_providers (
  id             TEXT PRIMARY KEY, -- part of the redirect URI
  name           TEXT NOT NULL,
  issuer         TEXT NOT NULL,
  client_id      TEXT NOT NULL,
  client_secret  TEXT NOT NULL, -- sealed with the instance secret
  scopes         TEXT NOT NULL DEFAULT 'openid profile email',
  auto_provision INTEGER NOT NULL DEFAULT 0,
  group_claim    TEXT NOT NULL DEFAULT '',
  admin_group    TEXT NOT NULL DEFAULT '',
  enabled        INTEGER NOT NULL DEFAULT 1
);

CREATE TABLE settings (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);

-- What YouTube calls the channel. Shared by all users.
CREATE TABLE channels (
  id         TEXT PRIMARY KEY, -- UC...
  title      TEXT NOT NULL,
  avatar_url TEXT NOT NULL DEFAULT '',
  checked_at INTEGER NOT NULL DEFAULT 0, -- last time YouTube answered
  retry_at   INTEGER NOT NULL DEFAULT 0,
  gone       INTEGER NOT NULL DEFAULT 0  -- YouTube answers 404
);

-- The list: which channels a user follows.
CREATE TABLE subs (
  user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  channel_id TEXT NOT NULL REFERENCES channels(id),
  added_at   INTEGER NOT NULL,
  added_by   TEXT NOT NULL DEFAULT '', -- the place or app it came from
  PRIMARY KEY (user_id, channel_id)
) WITHOUT ROWID;

CREATE TABLE sub_groups (
  user_id    TEXT NOT NULL,
  channel_id TEXT NOT NULL,
  name       TEXT NOT NULL COLLATE NOCASE,
  PRIMARY KEY (user_id, channel_id, name),
  FOREIGN KEY (user_id, channel_id) REFERENCES subs(user_id, channel_id) ON DELETE CASCADE
) WITHOUT ROWID;
CREATE INDEX sub_groups_name ON sub_groups(user_id, name);

-- An app or account that holds a copy of the list.
CREATE TABLE places (
  id         TEXT PRIMARY KEY,
  user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  kind       TEXT NOT NULL,
  name       TEXT NOT NULL,
  config     TEXT NOT NULL DEFAULT '', -- sealed JSON: address, keys, tokens
  direction  TEXT NOT NULL DEFAULT 'both', -- both | in | out
  removals   INTEGER NOT NULL DEFAULT 1, -- unsubscribing travels too
  paused     INTEGER NOT NULL DEFAULT 0,
  next_at    INTEGER NOT NULL DEFAULT 0,
  last_at    INTEGER NOT NULL DEFAULT 0, -- last finished sync, upload or download
  last_error TEXT NOT NULL DEFAULT '',
  fails      INTEGER NOT NULL DEFAULT 0,
  needs_auth INTEGER NOT NULL DEFAULT 0,
  batch      INTEGER NOT NULL DEFAULT 0, -- last file handed out, see place_channels.batch
  created_at INTEGER NOT NULL
);
CREATE INDEX places_user ON places(user_id);

-- What we know a place holds. present = 0: it held the channel once and removed it.
CREATE TABLE place_channels (
  place_id   TEXT NOT NULL REFERENCES places(id) ON DELETE CASCADE,
  channel_id TEXT NOT NULL,
  title      TEXT NOT NULL DEFAULT '',
  groups     TEXT NOT NULL DEFAULT '[]',
  present    INTEGER NOT NULL DEFAULT 1,
  batch      INTEGER NOT NULL DEFAULT 0, -- arrived with this file, so it can be taken back
  PRIMARY KEY (place_id, channel_id)
) WITHOUT ROWID;

-- Channels a place would not take. Tried again a few times, then once a day.
CREATE TABLE place_refusals (
  place_id   TEXT NOT NULL REFERENCES places(id) ON DELETE CASCADE,
  channel_id TEXT NOT NULL,
  reason     TEXT NOT NULL,
  tries      INTEGER NOT NULL DEFAULT 1,
  tried_at   INTEGER NOT NULL,
  PRIMARY KEY (place_id, channel_id)
) WITHOUT ROWID;

-- Changes waiting for a person: an uploaded file, or a sync that would remove a lot.
CREATE TABLE reviews (
  id         TEXT PRIMARY KEY,
  user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  place_id   TEXT REFERENCES places(id) ON DELETE CASCADE,
  kind       TEXT NOT NULL, -- file | hold
  app        TEXT NOT NULL DEFAULT '', -- place kind the file looks like
  file_name  TEXT NOT NULL DEFAULT '',
  items      TEXT NOT NULL,
  missed     TEXT NOT NULL DEFAULT '[]', -- lines that named no channel
  created_at INTEGER NOT NULL
);

-- Everything that ever changed, newest last. changes is the JSON of []Change.
CREATE TABLE events (
  id       INTEGER PRIMARY KEY,
  user_id  TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  at       INTEGER NOT NULL,
  source   TEXT NOT NULL, -- you | place | api
  place_id TEXT,
  who      TEXT NOT NULL DEFAULT '',
  note     TEXT NOT NULL DEFAULT '',
  changes  TEXT NOT NULL DEFAULT '[]',
  outward  INTEGER NOT NULL DEFAULT 0, -- 1: sent to a place, the list itself did not change
  undone   INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX events_user ON events(user_id, id DESC);

-- Read-only links to the list for feed readers.
CREATE TABLE links (
  id           TEXT PRIMARY KEY,
  place_id     TEXT NOT NULL REFERENCES places(id) ON DELETE CASCADE,
  token_hash   TEXT NOT NULL UNIQUE,
  last_used_at INTEGER NOT NULL DEFAULT 0
);
