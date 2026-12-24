-- Videos a user finished, wherever that was. Kept apart from the places they
-- came from, so they outlive a place and can be passed on later.
CREATE TABLE watched (
  user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  video_id   TEXT NOT NULL,
  title      TEXT NOT NULL DEFAULT '',
  channel_id TEXT NOT NULL DEFAULT '', -- not always a channel on the list
  channel    TEXT NOT NULL DEFAULT '',
  seconds    INTEGER NOT NULL DEFAULT 0, -- length, 0 when unknown
  watched_at INTEGER NOT NULL,
  PRIMARY KEY (user_id, video_id)
) WITHOUT ROWID;
CREATE INDEX watched_recent ON watched(user_id, watched_at DESC, video_id);

-- What a place said was watched last time. A video that is here but not in
-- watched was taken out by hand, and stays out until it is played again.
CREATE TABLE place_watched (
  place_id   TEXT NOT NULL REFERENCES places(id) ON DELETE CASCADE,
  video_id   TEXT NOT NULL,
  watched_at INTEGER NOT NULL,
  PRIMARY KEY (place_id, video_id)
) WITHOUT ROWID;

ALTER TABLE places ADD COLUMN watched INTEGER NOT NULL DEFAULT 0; -- bring in watched videos
ALTER TABLE places ADD COLUMN watched_tag TEXT NOT NULL DEFAULT ''; -- fingerprint of the last answer
ALTER TABLE places ADD COLUMN watched_error TEXT NOT NULL DEFAULT '';
