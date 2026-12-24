package relay

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/samumatic/subrelay/internal/auth"
	"github.com/samumatic/subrelay/internal/formats"
	"github.com/samumatic/subrelay/internal/places"
)

// Place is an app or account that holds a copy of the list.
type Place struct {
	ID        string
	UserID    string
	Kind      places.Kind
	Name      string
	Config    places.Config
	Direction string // both | in | out
	Removals  bool
	Paused    bool
	NextAt    int64
	LastAt    int64
	LastError string
	Fails     int
	NeedsAuth bool
	Batch     int64
	CreatedAt int64

	Watched      bool   // bring in the videos watched there
	WatchedTag   string // fingerprint of its last answer
	WatchedError string
}

// Pulls and Pushes say which way changes travel.
func (p *Place) Pulls() bool  { return p.Direction != "out" && p.Kind.ID != "reader" }
func (p *Place) Pushes() bool { return p.Direction != "in" }

func (p *Place) rules() Rules {
	return Rules{Pull: p.Pulls(), Push: p.Pushes(), Removals: p.Removals, Groups: p.Kind.Groups}
}

func (p *Place) source() Source { return Source{Kind: "place", PlaceID: p.ID, Name: p.Name} }

// Store keeps places. Their configs are sealed with the instance secret.
type Store struct {
	DB     *sql.DB
	Secret auth.Secret
}

const placeCols = `id, user_id, kind, name, config, direction, removals, paused, next_at, last_at, last_error, fails, needs_auth, batch, created_at, watched, watched_tag, watched_error`

func (s *Store) scan(row interface{ Scan(...any) error }) (*Place, error) {
	p := &Place{}
	var kind, sealed string
	if err := row.Scan(&p.ID, &p.UserID, &kind, &p.Name, &sealed, &p.Direction, &p.Removals, &p.Paused, &p.NextAt,
		&p.LastAt, &p.LastError, &p.Fails, &p.NeedsAuth, &p.Batch, &p.CreatedAt, &p.Watched, &p.WatchedTag, &p.WatchedError); err != nil {
		return nil, err
	}
	p.Kind, _ = places.KindOf(kind)
	if sealed != "" {
		plain, err := s.Secret.Open(sealed)
		if err != nil || json.Unmarshal([]byte(plain), &p.Config) != nil {
			// The instance secret changed: the place stays, its key is lost.
			p.NeedsAuth = true
		}
	}
	return p, nil
}

func (s *Store) query(where string, args ...any) ([]*Place, error) {
	rows, err := s.DB.Query(`SELECT `+placeCols+` FROM places WHERE `+where+` ORDER BY created_at, id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Place
	for rows.Next() {
		p, err := s.scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Places lists a user's places, oldest first.
func (s *Store) Places(userID string) ([]*Place, error) { return s.query(`user_id = ?`, userID) }

// ErrNoPlace means the place does not exist or belongs to someone else.
var ErrNoPlace = errors.New("that place no longer exists")

// Place reads one of a user's places.
func (s *Store) Place(userID, id string) (*Place, error) {
	p, err := s.scan(s.DB.QueryRow(`SELECT `+placeCols+` FROM places WHERE id = ? AND user_id = ?`, id, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNoPlace
	}
	return p, err
}

func (s *Store) seal(c places.Config) string {
	raw, _ := json.Marshal(c)
	return s.Secret.Seal(string(raw))
}

// Add stores a new place; live ones sync right away.
func (s *Store) Add(p *Place) error {
	p.ID = auth.NewID()[:12]
	p.CreatedAt = time.Now().Unix()
	if p.Direction == "" {
		p.Direction = "both"
	}
	_, err := s.DB.Exec(`INSERT INTO places (id, user_id, kind, name, config, direction, removals, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		p.ID, p.UserID, p.Kind.ID, p.Name, s.seal(p.Config), p.Direction, p.Removals, p.CreatedAt)
	return err
}

// Save stores what a person can change about a place, and syncs it soon.
func (s *Store) Save(p *Place) error {
	_, err := s.DB.Exec(`UPDATE places SET name = ?, config = ?, direction = ?, removals = ?, paused = ?, needs_auth = ?, fails = ?,
		last_error = ?, next_at = 0 WHERE id = ?`,
		p.Name, s.seal(p.Config), p.Direction, p.Removals, p.Paused, p.NeedsAuth, p.Fails, p.LastError, p.ID)
	return err
}

// Delete forgets a place. The list and the place itself keep their channels.
func (s *Store) Delete(userID, id string) error {
	_, err := s.DB.Exec(`DELETE FROM places WHERE id = ? AND user_id = ?`, id, userID)
	return err
}

// Known reads what a place held after the last sync.
func (s *Store) Known(placeID string) (map[string]Known, error) {
	rows, err := s.DB.Query(`SELECT channel_id, groups, present, batch > 0 FROM place_channels WHERE place_id = ?`, placeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Known{}
	for rows.Next() {
		var id, groups string
		var k Known
		if err := rows.Scan(&id, &groups, &k.Present, &k.Offered); err != nil {
			return nil, err
		}
		json.Unmarshal([]byte(groups), &k.Groups)
		out[id] = k
	}
	return out, rows.Err()
}

// Refusal is a channel a place would not take.
type Refusal struct {
	Reason string
	Tries  int
	At     int64 // the last try
}

// Refusals reads what a place would not take, by channel.
func (s *Store) Refusals(placeID string) (map[string]Refusal, error) {
	rows, err := s.DB.Query(`SELECT channel_id, reason, tries, tried_at FROM place_refusals WHERE place_id = ?`, placeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Refusal{}
	for rows.Next() {
		var id string
		var r Refusal
		if err := rows.Scan(&id, &r.Reason, &r.Tries, &r.At); err != nil {
			return nil, err
		}
		out[id] = r
	}
	return out, rows.Err()
}

// Refuse notes that a place would not take a channel.
func (s *Store) refuse(placeID, channelID, reason string) {
	s.DB.Exec(`INSERT INTO place_refusals (place_id, channel_id, reason, tried_at) VALUES (?, ?, ?, ?)
		ON CONFLICT DO UPDATE SET reason = excluded.reason, tries = tries + 1, tried_at = excluded.tried_at`, placeID, channelID, reason, time.Now().Unix())
}

// Retry forgets refusals, so the next sync tries those channels again.
func (s *Store) Retry(placeID string) error {
	_, err := s.DB.Exec(`DELETE FROM place_refusals WHERE place_id = ?`, placeID)
	if err == nil {
		_, err = s.DB.Exec(`UPDATE places SET next_at = 0, fails = 0 WHERE id = ?`, placeID)
	}
	return err
}

// remember replaces the memory of a place with what it holds now.
func (s *Store) remember(placeID string, held map[string]formats.Item, absent []string) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM place_channels WHERE place_id = ?`, placeID); err != nil {
		return err
	}
	for id, it := range held {
		groups, _ := json.Marshal(append([]string{}, it.Groups...))
		if _, err := tx.Exec(`INSERT INTO place_channels (place_id, channel_id, title, groups) VALUES (?, ?, ?, ?)`, placeID, id, it.Title, string(groups)); err != nil {
			return err
		}
	}
	for _, id := range absent {
		if _, err := tx.Exec(`INSERT INTO place_channels (place_id, channel_id, present) VALUES (?, ?, 0) ON CONFLICT DO NOTHING`, placeID, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// HandedOut notes that a file with the whole list went to a place that takes
// files. The app imports it out of our sight, so TakeBack can revert this.
func (s *Store) HandedOut(p *Place, items []formats.Item) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := max(time.Now().Unix(), p.Batch+1)
	for _, it := range items {
		groups, _ := json.Marshal(append([]string{}, it.Groups...))
		if !p.Kind.Groups || p.Kind.Format == "newpipe" { // NewPipe's subscription file has no groups
			groups = []byte("[]")
		}
		if _, err := tx.Exec(`INSERT INTO place_channels (place_id, channel_id, title, groups, batch) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT DO UPDATE SET batch = CASE WHEN present = 0 THEN excluded.batch ELSE batch END, present = 1`,
			p.ID, it.ID, it.Title, string(groups), now); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`UPDATE places SET batch = ?, last_at = ? WHERE id = ?`, now, now, p.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// TakeBack says the last file was not imported after all.
func (s *Store) TakeBack(p *Place) error {
	_, err := s.DB.Exec(`DELETE FROM place_channels WHERE place_id = ? AND batch = ? AND batch > 0`, p.ID, p.Batch)
	if err == nil {
		_, err = s.DB.Exec(`UPDATE places SET batch = 0 WHERE id = ?`, p.ID)
	}
	return err
}

// Forget drops channels from a place's memory: after a person took them out by
// hand, or when they stay on the list although the place lost them.
func (s *Store) Forget(placeID string, ids []string) error {
	for _, id := range ids {
		if _, err := s.DB.Exec(`DELETE FROM place_channels WHERE place_id = ? AND channel_id = ?`, placeID, id); err != nil {
			return err
		}
	}
	return nil
}

// ByHand notes that a person subscribed to a channel at a place themselves.
func (s *Store) ByHand(placeID, channelID string) error {
	_, err := s.DB.Exec(`INSERT INTO place_channels (place_id, channel_id) VALUES (?, ?) ON CONFLICT DO UPDATE SET present = 1`, placeID, channelID)
	return err
}

// Leftovers are channels a file place still holds although they left the list;
// files can only add, so a person has to remove these there.
func (s *Store) Leftovers(p *Place) ([]Channel, error) {
	rows, err := s.DB.Query(`SELECT c.channel_id, coalesce(nullif(k.title, ''), nullif(c.title, ''), c.channel_id), coalesce(k.avatar_url, '') != ''
		FROM place_channels c LEFT JOIN channels k ON k.id = c.channel_id
		WHERE c.place_id = ? AND c.present = 1 AND NOT EXISTS (SELECT 1 FROM subs WHERE user_id = ? AND channel_id = c.channel_id) ORDER BY 2 COLLATE NOCASE`, p.ID, p.UserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Channel
	for rows.Next() {
		var c Channel
		if err := rows.Scan(&c.ID, &c.Title, &c.Avatar); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Items turns the list into what the file formats write.
func Items(chans []Channel) []formats.Item {
	out := make([]formats.Item, 0, len(chans))
	for _, c := range chans {
		out = append(out, formats.Item{ID: c.ID, Title: c.Title, Groups: slices.Clone(c.Groups)})
	}
	return out
}
