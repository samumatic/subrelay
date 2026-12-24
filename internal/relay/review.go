package relay

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/samumatic/subrelay/internal/auth"
	"github.com/samumatic/subrelay/internal/formats"
	"github.com/samumatic/subrelay/internal/places"
)

// Proposal is a change waiting for a person, ticked or not to begin with.
type Proposal struct {
	Change
	On bool `json:"on"`
	// Offered marks a removal of a channel that the place only had from a file
	// SubRelay made. Maybe nobody imported that file, so it starts unticked.
	Offered bool `json:"offered,omitempty"`
}

// byTitle sorts proposals the way the list is sorted, each kind of change apart.
func byTitle(ps []Proposal) {
	order := []Op{Add, Remove, GroupAdd, GroupDrop}
	slices.SortStableFunc(ps, func(a, b Proposal) int {
		return cmp.Or(cmp.Compare(slices.Index(order, a.Op), slices.Index(order, b.Op)),
			cmp.Compare(strings.ToLower(cmp.Or(a.Title, a.ID)), strings.ToLower(cmp.Or(b.Title, b.ID))))
	})
}

// Review is a set of changes a person decides on: what an uploaded file would
// change, or a sync that was held because it would remove a lot.
type Review struct {
	ID       string
	UserID   string
	PlaceID  string
	Kind     string // file | hold
	App      string // place kind the file looks like, "" for a plain list
	FileName string
	Items    []Proposal
	Held     []formats.Item // everything the file holds
	Missed   []string
	Doubtful bool // removes suspiciously much, so removals start unticked
	At       int64
}

type reviewBody struct {
	Items    []Proposal     `json:"items"`
	Held     []formats.Item `json:"held,omitempty"`
	Doubtful bool           `json:"doubtful,omitempty"`
}

func proposals(p Plan, local map[string]Channel, remote map[string]formats.Item, known map[string]Known, removeOn bool) []Proposal {
	var out []Proposal
	for _, id := range p.Add {
		it := remote[id]
		out = append(out, Proposal{Change: Change{Op: Add, ID: id, Title: it.Title, Groups: it.Groups}, On: true})
	}
	for _, id := range p.Remove {
		offered := known[id].Offered
		out = append(out, Proposal{Change: Change{Op: Remove, ID: id, Title: local[id].Title}, On: removeOn && !offered, Offered: offered})
	}
	for _, id := range slices.Sorted(maps.Keys(p.GroupAdd)) {
		for _, g := range p.GroupAdd[id] {
			out = append(out, Proposal{Change: Change{Op: GroupAdd, ID: id, Title: local[id].Title, Group: g}, On: true})
		}
	}
	for _, id := range slices.Sorted(maps.Keys(p.GroupDrop)) {
		for _, g := range p.GroupDrop[id] {
			out = append(out, Proposal{Change: Change{Op: GroupDrop, ID: id, Title: local[id].Title, Group: g}, On: true})
		}
	}
	byTitle(out)
	return out
}

// Upload compares a file with the list and stores the result for review. place
// may be nil for a file that belongs to no place yet: it can only add.
func (s *Syncer) Upload(userID string, place *Place, name string, f formats.File) (string, error) {
	chans, err := s.Lib.Channels(userID)
	if err != nil {
		return "", err
	}
	local := byID(chans)
	remote := map[string]formats.Item{}
	remoteSet := map[string][]string{}
	hasGroups := false
	for _, it := range f.Items {
		if it.ID != "" {
			remote[it.ID] = it
			remoteSet[it.ID] = it.Groups
			hasGroups = hasGroups || len(it.Groups) > 0
		}
	}
	known := map[string]Known{}
	rules := Rules{Pull: true, Groups: hasGroups}
	placeID := any(nil)
	if place != nil {
		if known, err = s.Store.Known(place.ID); err != nil {
			return "", err
		}
		rules.Removals = place.Removals
		placeID = place.ID
	}
	plan := Merge(known, asSet(chans), remoteSet, rules)
	sure := plan
	sure.Remove = slices.DeleteFunc(slices.Clone(plan.Remove), func(id string) bool { return known[id].Offered })
	doubtful := sure.TooMuch(known, len(remote))
	body, err := json.Marshal(reviewBody{proposals(plan, local, remote, known, !doubtful), slices.Collect(maps.Values(remote)), doubtful})
	if err != nil {
		return "", err
	}
	missed, _ := json.Marshal(append([]string{}, f.Missed...))
	id := auth.NewID()[:12]
	// One open review per place: a newer file replaces an older one.
	if place != nil {
		if _, err := s.DB.Exec(`DELETE FROM reviews WHERE place_id = ? AND kind = 'file'`, place.ID); err != nil {
			return "", err
		}
	}
	_, err = s.DB.Exec(`INSERT INTO reviews (id, user_id, place_id, kind, app, file_name, items, missed, created_at) VALUES (?, ?, ?, 'file', ?, ?, ?, ?, ?)`,
		id, userID, placeID, f.App, name, string(body), string(missed), time.Now().Unix())
	return id, err
}

const reviewCols = `id, user_id, coalesce(place_id, ''), kind, app, file_name, items, missed, created_at`

func scanReview(row interface{ Scan(...any) error }) (*Review, error) {
	r := &Review{}
	var items, missed string
	if err := row.Scan(&r.ID, &r.UserID, &r.PlaceID, &r.Kind, &r.App, &r.FileName, &items, &missed, &r.At); err != nil {
		return nil, err
	}
	var body reviewBody
	if err := json.Unmarshal([]byte(items), &body); err != nil {
		return nil, err
	}
	r.Items, r.Held, r.Doubtful = body.Items, body.Held, body.Doubtful
	json.Unmarshal([]byte(missed), &r.Missed)
	return r, nil
}

// Review reads one of a user's open reviews.
func (s *Syncer) Review(userID, id string) (*Review, error) {
	r, err := scanReview(s.DB.QueryRow(`SELECT `+reviewCols+` FROM reviews WHERE id = ? AND user_id = ?`, id, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errors.New("that was already decided")
	}
	return r, err
}

// Reviews lists a user's open reviews, newest first.
func (s *Syncer) Reviews(userID string) ([]*Review, error) {
	rows, err := s.DB.Query(`SELECT `+reviewCols+` FROM reviews WHERE user_id = ? ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Review
	for rows.Next() {
		r, err := scanReview(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Discard drops a review without changing anything.
func (s *Syncer) Discard(userID, id string) error {
	_, err := s.DB.Exec(`DELETE FROM reviews WHERE id = ? AND user_id = ?`, id, userID)
	return err
}

// Accept applies the ticked proposals of a file review, by their index. With
// remember, a file that belongs to no place yet becomes a new place.
func (s *Syncer) Accept(r *Review, ticked map[int]bool, remember bool) ([]Change, *Place, error) {
	var place *Place
	var err error
	if r.PlaceID != "" {
		if place, err = s.Store.Place(r.UserID, r.PlaceID); err != nil {
			return nil, nil, err
		}
	} else if kind, ok := places.KindOf(r.App); ok && remember && !kind.Live {
		place = &Place{UserID: r.UserID, Kind: kind, Name: kind.Name, Removals: true}
		if err := s.Store.Add(place); err != nil {
			return nil, nil, err
		}
	}
	src := You
	if place != nil {
		src = place.source()
	}
	var chosen []Change
	for i, p := range r.Items {
		if ticked[i] {
			chosen = append(chosen, p.Change)
		}
	}
	done, err := s.Lib.Apply(r.UserID, src, "", chosen)
	if err != nil {
		return nil, nil, err
	}
	if place != nil {
		// What is in the file and on the list is in step now. Channels that were
		// declined are not remembered: they show up again with the next file.
		list, err := s.Lib.Set(r.UserID)
		if err != nil {
			return nil, nil, err
		}
		known, err := s.Store.Known(place.ID)
		if err != nil {
			return nil, nil, err
		}
		held := map[string]formats.Item{}
		for _, it := range r.Held {
			if _, here := list[it.ID]; here || known[it.ID].Present {
				held[it.ID] = it
			}
		}
		var absent []string
		if !place.Removals {
			absent = gone(known, held, list)
		}
		if err := s.Store.remember(place.ID, held, absent); err != nil {
			return nil, nil, err
		}
		s.DB.Exec(`UPDATE places SET last_at = ?, batch = 0 WHERE id = ?`, time.Now().Unix(), place.ID)
	}
	return done, place, s.Discard(r.UserID, r.ID)
}

// gone lists channels a place held once and lost, which stay on the list.
func gone(known map[string]Known, held map[string]formats.Item, list map[string][]string) []string {
	var out []string
	for id := range known {
		_, there := held[id]
		if _, here := list[id]; here && !there {
			out = append(out, id)
		}
	}
	return out
}

// hold stores the removals a sync wanted to make and stops there.
func (s *Syncer) hold(p *Place, plan Plan, local map[string]Channel) error {
	var items []Proposal
	for _, id := range plan.Remove {
		items = append(items, Proposal{Change: Change{Op: Remove, ID: id, Title: local[id].Title}})
	}
	byTitle(items)
	body, err := json.Marshal(reviewBody{Items: items, Doubtful: true})
	if err != nil {
		return err
	}
	if _, err := s.DB.Exec(`DELETE FROM reviews WHERE place_id = ? AND kind = 'hold'`, p.ID); err != nil {
		return err
	}
	_, err = s.DB.Exec(`INSERT INTO reviews (id, user_id, place_id, kind, app, items, created_at) VALUES (?, ?, ?, 'hold', ?, ?, ?)`,
		auth.NewID()[:12], p.UserID, p.ID, p.Kind.ID, string(body), time.Now().Unix())
	return err
}

// Decide ends a hold. With follow the list loses the channels too, otherwise
// they stay and go back to the place with the next sync.
func (s *Syncer) Decide(r *Review, follow bool) error {
	place, err := s.Store.Place(r.UserID, r.PlaceID)
	if err != nil {
		return err
	}
	var ids []string
	var changes []Change
	for _, p := range r.Items {
		ids = append(ids, p.ID)
		changes = append(changes, p.Change)
	}
	if follow {
		if _, err := s.Lib.Apply(r.UserID, place.source(), "", changes); err != nil {
			return err
		}
	}
	if err := s.Store.Forget(place.ID, ids); err != nil {
		return err
	}
	if err := s.Discard(r.UserID, r.ID); err != nil {
		return err
	}
	s.Soon(place.ID)
	return nil
}

func byID(chans []Channel) map[string]Channel {
	out := make(map[string]Channel, len(chans))
	for _, c := range chans {
		out[c.ID] = c
	}
	return out
}

// Count says how many changes there are of each sort, in words.
func Count(changes []Change) string {
	n := map[Op]int{}
	for _, c := range changes {
		n[c.Op]++
	}
	var parts []string
	if n[Add] > 0 {
		parts = append(parts, fmt.Sprintf("%d added", n[Add]))
	}
	if n[Remove] > 0 {
		parts = append(parts, fmt.Sprintf("%d removed", n[Remove]))
	}
	if g := n[GroupAdd] + n[GroupDrop]; g > 0 {
		parts = append(parts, fmt.Sprintf("%d group changes", g))
	}
	return strings.Join(parts, ", ")
}
