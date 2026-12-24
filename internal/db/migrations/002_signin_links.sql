-- A link that lets somebody choose a password once: an invitation, or for a
-- forgotten password. One per person; a new one replaces the old one.
CREATE TABLE signin_links (
  user_id    TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  token_hash TEXT NOT NULL UNIQUE,
  sealed     TEXT NOT NULL, -- the token, sealed with the instance secret, so an admin can copy it again
  expires_at INTEGER NOT NULL
);
