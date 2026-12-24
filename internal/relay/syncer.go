package relay

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/samumatic/subrelay/internal/db"
	"github.com/samumatic/subrelay/internal/formats"
	"github.com/samumatic/subrelay/internal/places"
)

const (
	// A list change waits this long before it travels, so that ticking five
	// channels in a row is one sync and a mistake can still be undone.
	settle = 10 * time.Second
	// A channel a place refuses is tried this often, then once a day: the
	// place may only have had trouble reaching YouTube itself.
	maxTries = 3
	retry    = 24 * time.Hour
	parallel = 4
)

// Syncer keeps live places in step with the list.
type Syncer struct {
	DB    *sql.DB
	Lib   *Library
	Store *Store
	Open  func(kind string, cfg *places.Config) (places.Remote, error)

	mu   sync.Mutex
	busy map[string]bool
	wake chan struct{}
}

// NewSyncer connects the parts. Changes to a list wake its places.
func NewSyncer(lib *Library, store *Store, open func(string, *places.Config) (places.Remote, error)) *Syncer {
	s := &Syncer{DB: lib.DB, Lib: lib, Store: store, Open: open, busy: map[string]bool{}, wake: make(chan struct{}, 1)}
	lib.Changed = func(userID string) {
		// Not earlier than planned after a failure or when a place asked to wait.
		at := time.Now().Add(settle).Unix()
		s.DB.Exec(`UPDATE places SET next_at = ? WHERE user_id = ? AND next_at > ? AND last_error = ''`, at, userID, at)
		s.poke()
	}
	return s
}

func (s *Syncer) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Soon syncs a place at the next opportunity.
func (s *Syncer) Soon(placeID string) {
	s.DB.Exec(`UPDATE places SET next_at = 0 WHERE id = ?`, placeID)
	s.poke()
}

// Busy reports whether a place is syncing right now.
func (s *Syncer) Busy(placeID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.busy[placeID]
}

const due = `kind IN ('youtube', 'tubeshelf', 'invidious') AND paused = 0 AND needs_auth = 0
	AND NOT EXISTS (SELECT 1 FROM reviews WHERE place_id = places.id AND kind = 'hold')
	AND EXISTS (SELECT 1 FROM users WHERE id = places.user_id AND disabled = 0)`

// Run syncs places when they are due, until ctx ends.
func (s *Syncer) Run(ctx context.Context) {
	var wg sync.WaitGroup
	defer wg.Wait()
	slots := make(chan struct{}, parallel)
	for {
		ready, err := s.Store.query(due+` AND next_at <= ?`, time.Now().Unix())
		if err != nil {
			slog.Error("sync: reading places", "err", err)
		}
		for _, p := range ready {
			if !s.claim(p.ID) {
				continue
			}
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				s.release(p.ID)
				return
			}
			wg.Go(func() {
				s.sync(ctx, p)
				s.release(p.ID)
				<-slots
				s.poke()
			})
		}
		wait := time.Minute
		var next sql.NullInt64
		s.DB.QueryRow(`SELECT min(next_at) FROM places WHERE ` + due).Scan(&next)
		if next.Valid {
			wait = min(wait, max(time.Until(time.Unix(next.Int64, 0)), time.Second))
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-s.wake:
			t.Stop()
		case <-t.C:
		}
	}
}

func (s *Syncer) claim(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy[id] {
		return false
	}
	s.busy[id] = true
	return true
}

func (s *Syncer) release(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.busy, id)
}

// Every is the normal time between two syncs of a kind of place.
func (s *Syncer) Every(kind string) time.Duration {
	if kind == "youtube" {
		return time.Duration(db.SettingInt(s.DB, "youtube_hours", 1)) * time.Hour
	}
	return time.Duration(db.SettingInt(s.DB, "sync_minutes", 5)) * time.Minute
}

// sync brings one place in step and notes how it went.
func (s *Syncer) sync(ctx context.Context, p *Place) {
	started := time.Now()
	err := s.exchange(ctx, p)
	if ctx.Err() != nil {
		return // shutting down: it runs again after the start
	}
	now := time.Now()
	every := s.Every(p.Kind.ID)
	next, msg, fails, auth := now.Add(every), "", 0, false
	var later *places.Later
	switch {
	case err == nil:
	case errors.As(err, &later):
		next, msg = later.Until, later.Reason
	case errors.Is(err, places.ErrAuth):
		msg, fails, auth = err.Error(), p.Fails+1, true
	default:
		msg, fails = err.Error(), p.Fails+1
		next = now.Add(min(every<<min(fails-1, 5), max(6*time.Hour, every)))
	}
	if err != nil {
		slog.Warn("sync", "place", p.Kind.ID, "id", p.ID, "err", err)
	}
	// A list change during the sync moved next_at: keep the earlier time.
	s.DB.Exec(`UPDATE places SET next_at = CASE WHEN next_at > ? AND next_at < ? AND ? = '' THEN next_at ELSE ? END,
		last_at = CASE WHEN ? = '' THEN ? ELSE last_at END, last_error = ?, fails = ?, needs_auth = ? WHERE id = ?`,
		started.Unix(), next.Unix(), msg, next.Unix(), msg, now.Unix(), msg, fails, auth, p.ID)
}

func (s *Syncer) exchange(ctx context.Context, p *Place) error {
	before := p.Config
	remote, err := s.Open(p.Kind.ID, &p.Config)
	if err != nil {
		return err
	}
	defer func() {
		if p.Config != before { // a fresh token, or quota used
			s.DB.Exec(`UPDATE places SET config = ? WHERE id = ?`, s.Store.seal(p.Config), p.ID)
		}
	}()
	entries, err := remote.List(ctx)
	if err != nil {
		return err
	}
	there := make(map[string]formats.Item, len(entries))
	thereSet := make(map[string][]string, len(entries))
	avatar := map[string]string{}
	for _, e := range entries {
		there[e.ID], thereSet[e.ID], avatar[e.ID] = e.Item, e.Groups, e.Avatar
	}
	known, err := s.Store.Known(p.ID)
	if err != nil {
		return err
	}
	chans, err := s.Lib.Channels(p.UserID)
	if err != nil {
		return err
	}
	local := byID(chans)
	plan := Merge(known, asSet(chans), thereSet, p.rules())

	if c, ok := remote.(places.Confirmer); ok && len(plan.Remove) > 0 {
		still, err := c.Has(ctx, plan.Remove)
		if err != nil {
			return err
		}
		if len(still) > 0 {
			for id := range still {
				there[id], thereSet[id] = formats.Item{ID: id, Title: local[id].Title}, nil
			}
			plan = Merge(known, asSet(chans), thereSet, p.rules())
		}
	}
	if plan.TooMuch(known, len(there)) {
		return s.hold(p, plan, local)
	}

	var changes []Change
	for _, pr := range proposals(plan, local, there, known, true) {
		pr.Avatar = avatar[pr.ID]
		changes = append(changes, pr.Change)
	}
	if _, err := s.Lib.Apply(p.UserID, p.source(), "", changes); err != nil {
		return err
	}
	for id, url := range avatar { // names and pictures YouTube sent along
		if _, here := local[id]; here && url != "" {
			s.DB.Exec(`UPDATE channels SET avatar_url = ? WHERE id = ? AND avatar_url = ''`, url, id)
		}
	}

	sent, stop := s.send(ctx, p, remote, plan, local, there)
	if err := s.Lib.Sent(p.UserID, p.source(), "", sent); err != nil {
		return err
	}
	list, err := s.Lib.Set(p.UserID)
	if err != nil {
		return err
	}
	// Only channels that are, or were, in step are remembered. A channel that
	// is only at a mirror stays unknown, so it is never removed there.
	held := map[string]formats.Item{}
	for id, it := range there {
		_, here := list[id]
		_, was := local[id]
		if here || was || known[id].Present {
			held[id] = it
		}
	}
	for _, id := range plan.Add { // unfollowed again while we were sending
		held[id] = there[id]
	}
	if err := s.Store.remember(p.ID, held, gone(known, held, list)); err != nil {
		return err
	}
	s.watched(ctx, p, remote)
	return stop
}

// send passes changes on. It updates there with what worked, and returns the
// error that ended it early, if any.
func (s *Syncer) send(ctx context.Context, p *Place, remote places.Remote, plan Plan, local map[string]Channel, there map[string]formats.Item) ([]Change, error) {
	refusals, err := s.Store.Refusals(p.ID)
	if err != nil {
		return nil, err
	}
	var sent []Change
	step := func(c Change, do func(context.Context, string) error) error {
		if r := refusals[c.ID]; r.Tries >= maxTries && time.Since(time.Unix(r.At, 0)) < retry {
			return nil
		}
		err := do(ctx, c.ID)
		var no *places.Refused
		if errors.As(err, &no) {
			s.Store.refuse(p.ID, c.ID, no.Reason)
			return nil
		}
		if err != nil {
			return err
		}
		if _, was := refusals[c.ID]; was {
			s.DB.Exec(`DELETE FROM place_refusals WHERE place_id = ? AND channel_id = ?`, p.ID, c.ID)
		}
		if c.Op == Add {
			there[c.ID] = formats.Item{ID: c.ID, Title: c.Title}
		} else {
			delete(there, c.ID)
		}
		sent = append(sent, c)
		return nil
	}
	for _, id := range plan.SendRemove {
		if err := step(Change{Op: Remove, ID: id, Title: strings.TrimSpace(there[id].Title)}, remote.Remove); err != nil {
			return sent, err
		}
	}
	for _, id := range plan.SendAdd {
		if err := step(Change{Op: Add, ID: id, Title: local[id].Title}, remote.Add); err != nil {
			return sent, err
		}
	}
	return sent, nil
}
