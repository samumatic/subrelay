package relay

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/samumatic/subrelay/internal/places"
	"github.com/samumatic/subrelay/internal/yt"
)

// SetWatched switches bringing in watched videos on or off. Either way the
// place's memory starts fresh; what came in so far stays.
func (s *Store) SetWatched(p *Place, on bool) error {
	on = on && p.Kind.Watched
	if on == p.Watched {
		return nil
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM place_watched WHERE place_id = ?`, p.ID); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE places SET watched = ?, watched_tag = '', watched_error = '' WHERE id = ?`, on, p.ID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	p.Watched, p.WatchedTag, p.WatchedError = on, "", ""
	return nil
}

// watched brings in what was watched at a place. Trouble with it is noted on
// its own and never stops the channels.
func (s *Syncer) watched(ctx context.Context, p *Place, remote places.Remote) {
	w, ok := remote.(places.Watcher)
	if !ok || !p.Watched {
		return
	}
	list, tag, err := w.Watched(ctx, p.WatchedTag)
	if err == nil && list != nil {
		err = s.Lib.takeWatched(p, list, tag)
	}
	if ctx.Err() != nil {
		return // shutting down
	}
	msg := ""
	if err != nil {
		msg = err.Error()
		slog.Warn("sync: watched videos", "place", p.Kind.ID, "id", p.ID, "err", err)
	}
	s.DB.Exec(`UPDATE places SET watched_error = ? WHERE id = ? AND watched = 1`, msg, p.ID)
}

// takeWatched compares what a place says was watched with what it said last
// time, and applies the difference.
func (l *Library) takeWatched(p *Place, list []places.Video, tag string) error {
	tx, err := l.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var on bool
	if err := tx.QueryRow(`SELECT watched FROM places WHERE id = ?`, p.ID).Scan(&on); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if !on { // switched off or disconnected while the answer was on its way
		return nil
	}
	known, err := times(tx, `SELECT video_id, watched_at FROM place_watched WHERE place_id = ?`, p.ID)
	if err != nil {
		return err
	}
	here, err := times(tx, `SELECT video_id, watched_at FROM watched WHERE user_id = ?`, p.UserID)
	if err != nil {
		return err
	}
	now := time.Now().Unix()
	there := make(map[string]bool, len(list))
	for _, v := range list {
		if !yt.IsVideoID(v.ID) || there[v.ID] {
			continue
		}
		there[v.ID] = true
		v.WatchedAt = min(max(v.WatchedAt, 0), now) // a wrong clock there must not pin a video to the top
		at, was := known[v.ID]
		_, have := here[v.ID]
		if !have && was && v.WatchedAt <= at { // taken out here, and not played since
			continue
		}
		if err := putWatched(tx, p.UserID, v); err != nil {
			return err
		}
		if !was || v.WatchedAt != at {
			if _, err := tx.Exec(`INSERT INTO place_watched (place_id, video_id, watched_at) VALUES (?, ?, ?)
				ON CONFLICT DO UPDATE SET watched_at = excluded.watched_at`, p.ID, v.ID, v.WatchedAt); err != nil {
				return err
			}
		}
	}
	var gone []string
	for id := range known {
		if !there[id] {
			gone = append(gone, id)
		}
	}
	// A few are marks somebody took back. Many at once are a cleared history,
	// and this copy is there to survive that.
	cleared := len(gone) > max(5, len(known)/5)
	for _, id := range gone {
		if _, err := tx.Exec(`DELETE FROM place_watched WHERE place_id = ? AND video_id = ?`, p.ID, id); err != nil {
			return err
		}
		if cleared {
			continue
		}
		if _, err := tx.Exec(`DELETE FROM watched WHERE user_id = ? AND video_id = ?`, p.UserID, id); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`UPDATE places SET watched_tag = ? WHERE id = ?`, tag, p.ID); err != nil {
		return err
	}
	return tx.Commit()
}

func times(tx *sql.Tx, query string, arg any) (map[string]int64, error) {
	rows, err := tx.Query(query, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var id string
		var at int64
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		out[id] = at
	}
	return out, rows.Err()
}

// putWatched stores a video. Details fill in when a later answer knows more,
// and are never lost to one that knows less.
func putWatched(tx execer, userID string, v places.Video) error {
	_, err := tx.Exec(`INSERT INTO watched (user_id, video_id, title, channel_id, channel, seconds, watched_at) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT DO UPDATE SET
			title = CASE WHEN excluded.title != '' THEN excluded.title ELSE title END,
			channel_id = CASE WHEN excluded.channel_id != '' THEN excluded.channel_id ELSE channel_id END,
			channel = CASE WHEN excluded.channel != '' THEN excluded.channel ELSE channel END,
			seconds = CASE WHEN excluded.seconds > 0 THEN excluded.seconds ELSE seconds END,
			watched_at = max(watched_at, excluded.watched_at)`,
		userID, v.ID, strings.TrimSpace(v.Title), v.ChannelID, strings.TrimSpace(v.Channel), max(v.Seconds, 0), v.WatchedAt)
	return err
}

// Watched lists what a user watched, newest first: at most limit videos (0:
// all) whose title or channel contains q, after the video the page before
// ended with.
func (l *Library) Watched(userID, q string, after places.Video, limit int) ([]places.Video, error) {
	if limit == 0 {
		limit = -1
	}
	like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q) + "%"
	rows, err := l.DB.Query(`SELECT video_id, title, channel_id, channel, seconds, watched_at FROM watched
		WHERE user_id = ? AND (title LIKE ? ESCAPE '\' OR channel LIKE ? ESCAPE '\')
			AND (? = '' OR watched_at < ? OR watched_at = ? AND video_id > ?)
		ORDER BY watched_at DESC, video_id LIMIT ?`,
		userID, like, like, after.ID, after.WatchedAt, after.WatchedAt, after.ID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []places.Video{}
	for rows.Next() {
		var v places.Video
		if err := rows.Scan(&v.ID, &v.Title, &v.ChannelID, &v.Channel, &v.Seconds, &v.WatchedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// WatchedCount says how many videos a user watched.
func (l *Library) WatchedCount(userID string) (n int, err error) {
	err = l.DB.QueryRow(`SELECT count(*) FROM watched WHERE user_id = ?`, userID).Scan(&n)
	return n, err
}

// HasWatched reports whether there is anything to show: videos, or a place
// that sends them.
func (l *Library) HasWatched(userID string) (yes bool) {
	l.DB.QueryRow(`SELECT EXISTS (SELECT 1 FROM watched WHERE user_id = ?) OR EXISTS (SELECT 1 FROM places WHERE user_id = ? AND watched = 1)`, userID, userID).Scan(&yes)
	return yes
}

// Unwatch takes one video out and returns it, or nil when it was not there.
func (l *Library) Unwatch(userID, videoID string) (*places.Video, error) {
	var v places.Video
	err := l.DB.QueryRow(`DELETE FROM watched WHERE user_id = ? AND video_id = ? RETURNING video_id, title, channel_id, channel, seconds, watched_at`,
		userID, videoID).Scan(&v.ID, &v.Title, &v.ChannelID, &v.Channel, &v.Seconds, &v.WatchedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &v, err
}

// Rewatch puts back what Unwatch took out.
func (l *Library) Rewatch(userID string, v places.Video) error {
	if !yt.IsVideoID(v.ID) {
		return errors.New("that is not a video")
	}
	v.WatchedAt = min(max(v.WatchedAt, 0), time.Now().Unix())
	return putWatched(l.DB, userID, v)
}

// ClearWatched empties the watched list. Places remember what they sent, so
// it does not fill up again with the same videos.
func (l *Library) ClearWatched(userID string) error {
	_, err := l.DB.Exec(`DELETE FROM watched WHERE user_id = ?`, userID)
	return err
}
