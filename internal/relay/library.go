package relay

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/samumatic/subrelay/internal/yt"
)

// Library reads and changes people's lists. Every change goes through Apply,
// so the history is complete and each step can be undone.
type Library struct {
	DB *sql.DB
	// Changed is called after a list changed, to pass the change on.
	Changed func(userID string)
}

// Channel is one followed channel.
type Channel struct {
	ID      string
	Title   string
	Avatar  bool // YouTube gave us a picture address
	Gone    bool
	Groups  []string
	AddedAt int64
	AddedBy string
}

// Op is a kind of change.
type Op string

const (
	Add       Op = "add"
	Remove    Op = "remove"
	GroupAdd  Op = "group"
	GroupDrop Op = "ungroup"
)

// Change is one step in the history. A Remove keeps the groups the channel
// was in, so undoing it puts the channel back where it was.
type Change struct {
	Op     Op       `json:"op"`
	ID     string   `json:"id"`
	Title  string   `json:"title"`
	Group  string   `json:"group,omitempty"`
	Groups []string `json:"groups,omitempty"`
	Avatar string   `json:"-"`
}

// Source says who made a change.
type Source struct {
	Kind    string // you | place | api
	PlaceID string
	Name    string
}

// You is the source of changes made in the web app.
var You = Source{Kind: "you"}

// Event is one entry of the history.
type Event struct {
	ID      int64
	At      int64
	Source  string
	PlaceID string
	Who     string
	Note    string
	Changes []Change
	Outward bool
	Undone  bool
}

// GroupName tidies a group name: single spaces, at most 60 characters.
func GroupName(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	for utf8.RuneCountInString(s) > 60 {
		_, n := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-n]
	}
	return strings.TrimSpace(s)
}

// Channels lists what a user follows, by name.
func (l *Library) Channels(userID string) ([]Channel, error) {
	rows, err := l.DB.Query(`SELECT c.id, c.title, c.avatar_url != '', c.gone, s.added_at, s.added_by
		FROM subs s JOIN channels c ON c.id = s.channel_id
		WHERE s.user_id = ? ORDER BY c.title COLLATE NOCASE, c.id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Channel
	at := map[string]int{}
	for rows.Next() {
		var c Channel
		if err := rows.Scan(&c.ID, &c.Title, &c.Avatar, &c.Gone, &c.AddedAt, &c.AddedBy); err != nil {
			return nil, err
		}
		at[c.ID] = len(out)
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	groups, err := l.DB.Query(`SELECT channel_id, name FROM sub_groups WHERE user_id = ? ORDER BY name`, userID)
	if err != nil {
		return nil, err
	}
	defer groups.Close()
	for groups.Next() {
		var id, name string
		if err := groups.Scan(&id, &name); err != nil {
			return nil, err
		}
		if i, ok := at[id]; ok {
			out[i].Groups = append(out[i].Groups, name)
		}
	}
	return out, groups.Err()
}

// Group is a name and how many channels carry it.
type Group struct {
	Name  string
	Count int
}

// Groups lists a user's groups by name.
func (l *Library) Groups(userID string) ([]Group, error) {
	rows, err := l.DB.Query(`SELECT min(name), count(*) FROM sub_groups WHERE user_id = ? GROUP BY name ORDER BY name`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Group
	for rows.Next() {
		var g Group
		if err := rows.Scan(&g.Name, &g.Count); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func asSet(chans []Channel) map[string][]string {
	out := make(map[string][]string, len(chans))
	for _, c := range chans {
		out[c.ID] = c.Groups
	}
	return out
}

// Set is the list as channel id to groups.
func (l *Library) Set(userID string) (map[string][]string, error) {
	chans, err := l.Channels(userID)
	return asSet(chans), err
}

// Apply makes changes and writes one history entry for those that had an
// effect. It returns them; none means nothing changed and nothing was written.
func (l *Library) Apply(userID string, src Source, note string, changes []Change) ([]Change, error) {
	done, err := l.apply(userID, src, note, changes, 0)
	if err == nil && len(done) > 0 && l.Changed != nil {
		l.Changed(userID)
	}
	return done, err
}

func (l *Library) apply(userID string, src Source, note string, changes []Change, undoes int64) ([]Change, error) {
	tx, err := l.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var done []Change
	for _, c := range changes {
		if !yt.IsChannelID(c.ID) {
			return nil, fmt.Errorf("not a channel id: %q", c.ID)
		}
		var steps []Change
		switch c.Op {
		case Add:
			steps, err = addChannel(tx, userID, src, c)
		case Remove:
			steps, err = removeChannel(tx, userID, c)
		case GroupAdd, GroupDrop:
			steps, err = setGroup(tx, userID, c)
		default:
			err = fmt.Errorf("unknown change %q", c.Op)
		}
		if err != nil {
			return nil, err
		}
		done = append(done, steps...)
	}
	if undoes > 0 {
		if _, err := tx.Exec(`UPDATE events SET undone = 1 WHERE id = ? AND user_id = ?`, undoes, userID); err != nil {
			return nil, err
		}
	}
	if len(done) > 0 {
		if err := record(tx, userID, src, note, done, false); err != nil {
			return nil, err
		}
	}
	return done, tx.Commit()
}

type execer interface {
	Exec(string, ...any) (sql.Result, error)
}

func record(tx execer, userID string, src Source, note string, changes []Change, outward bool) error {
	raw, err := json.Marshal(changes)
	if err != nil {
		return err
	}
	var place any
	if src.PlaceID != "" {
		place = src.PlaceID
	}
	_, err = tx.Exec(`INSERT INTO events (user_id, at, source, place_id, who, note, changes, outward) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		userID, time.Now().Unix(), src.Kind, place, src.Name, note, string(raw), outward)
	return err
}

// Sent records what was passed on to a place.
func (l *Library) Sent(userID string, src Source, note string, changes []Change) error {
	if len(changes) == 0 {
		return nil
	}
	return record(l.DB, userID, src, note, changes, true)
}

func changed(res sql.Result, err error) (bool, error) {
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func titleOf(tx *sql.Tx, id string) string {
	t := id
	tx.QueryRow(`SELECT title FROM channels WHERE id = ?`, id).Scan(&t)
	return t
}

func addChannel(tx *sql.Tx, userID string, src Source, c Change) ([]Change, error) {
	title := strings.TrimSpace(c.Title)
	// A real name or picture replaces the placeholder an id-only import left.
	if _, err := tx.Exec(`INSERT INTO channels (id, title, avatar_url) VALUES (?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			title = CASE WHEN channels.title = channels.id THEN excluded.title ELSE channels.title END,
			avatar_url = CASE WHEN channels.avatar_url = '' THEN excluded.avatar_url ELSE channels.avatar_url END`,
		c.ID, cmp.Or(title, c.ID), c.Avatar); err != nil {
		return nil, err
	}
	who := src.Name
	if src.Kind == "you" {
		who = ""
	}
	fresh, err := changed(tx.Exec(`INSERT INTO subs (user_id, channel_id, added_at, added_by) VALUES (?, ?, ?, ?) ON CONFLICT DO NOTHING`,
		userID, c.ID, time.Now().Unix(), who))
	if err != nil {
		return nil, err
	}
	added := Change{Op: Add, ID: c.ID, Title: titleOf(tx, c.ID)}
	var out []Change
	for _, g := range c.Groups {
		steps, err := setGroup(tx, userID, Change{Op: GroupAdd, ID: c.ID, Group: g})
		if err != nil {
			return nil, err
		}
		if fresh {
			for _, s := range steps {
				added.Groups = append(added.Groups, s.Group)
			}
		} else {
			out = append(out, steps...)
		}
	}
	if fresh {
		out = append(out, added)
	}
	return out, nil
}

func removeChannel(tx *sql.Tx, userID string, c Change) ([]Change, error) {
	var groups []string
	rows, err := tx.Query(`SELECT name FROM sub_groups WHERE user_id = ? AND channel_id = ? ORDER BY name`, userID, c.ID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var g string
		if err := rows.Scan(&g); err != nil {
			rows.Close()
			return nil, err
		}
		groups = append(groups, g)
	}
	rows.Close()
	ok, err := changed(tx.Exec(`DELETE FROM subs WHERE user_id = ? AND channel_id = ?`, userID, c.ID))
	if err != nil || !ok {
		return nil, err
	}
	return []Change{{Op: Remove, ID: c.ID, Title: titleOf(tx, c.ID), Groups: groups}}, nil
}

func setGroup(tx *sql.Tx, userID string, c Change) ([]Change, error) {
	name := GroupName(c.Group)
	if name == "" {
		return nil, errors.New("a group needs a name")
	}
	var ok bool
	var err error
	if c.Op == GroupAdd {
		// An existing group keeps its spelling.
		tx.QueryRow(`SELECT name FROM sub_groups WHERE user_id = ? AND name = ? LIMIT 1`, userID, name).Scan(&name)
		ok, err = changed(tx.Exec(`INSERT INTO sub_groups (user_id, channel_id, name)
			SELECT user_id, channel_id, ? FROM subs WHERE user_id = ? AND channel_id = ? ON CONFLICT DO NOTHING`, name, userID, c.ID))
	} else {
		ok, err = changed(tx.Exec(`DELETE FROM sub_groups WHERE user_id = ? AND channel_id = ? AND name = ?`, userID, c.ID, name))
	}
	if err != nil || !ok {
		return nil, err
	}
	return []Change{{Op: c.Op, ID: c.ID, Title: titleOf(tx, c.ID), Group: name}}, nil
}

// RenameGroup gives a group another name; an existing name merges the two.
func (l *Library) RenameGroup(userID, from, to string) error {
	to = GroupName(to)
	if to == "" {
		return errors.New("a group needs a name")
	}
	if strings.EqualFold(from, to) { // only the spelling
		_, err := l.DB.Exec(`UPDATE sub_groups SET name = ? WHERE user_id = ? AND name = ?`, to, userID, from)
		return err
	}
	chans, err := l.Channels(userID)
	if err != nil {
		return err
	}
	var changes []Change
	for _, c := range chans {
		if has(c.Groups, from) {
			changes = append(changes, Change{Op: GroupAdd, ID: c.ID, Group: to}, Change{Op: GroupDrop, ID: c.ID, Group: from})
		}
	}
	_, err = l.Apply(userID, You, fmt.Sprintf("Renamed the group %s to %s", from, to), changes)
	return err
}

// DropGroup removes a group. Its channels stay.
func (l *Library) DropGroup(userID, name string) error {
	chans, err := l.Channels(userID)
	if err != nil {
		return err
	}
	var changes []Change
	for _, c := range chans {
		if has(c.Groups, name) {
			changes = append(changes, Change{Op: GroupDrop, ID: c.ID, Group: name})
		}
	}
	_, err = l.Apply(userID, You, "Deleted the group "+name, changes)
	return err
}

const eventCols = `id, at, source, coalesce(place_id, ''), who, note, changes, outward, undone`

func scanEvent(row interface{ Scan(...any) error }) (Event, error) {
	var e Event
	var raw string
	if err := row.Scan(&e.ID, &e.At, &e.Source, &e.PlaceID, &e.Who, &e.Note, &raw, &e.Outward, &e.Undone); err != nil {
		return e, err
	}
	return e, json.Unmarshal([]byte(raw), &e.Changes)
}

// Events lists history entries, newest first, older than before (0: from the
// top). placeID limits them to one place.
func (l *Library) Events(userID, placeID string, before int64, limit int) ([]Event, error) {
	rows, err := l.DB.Query(`SELECT `+eventCols+` FROM events
		WHERE user_id = ? AND (? = '' OR place_id = ?) AND (? = 0 OR id < ?) ORDER BY id DESC LIMIT ?`,
		userID, placeID, placeID, before, before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// ErrUndone means the change was already taken back.
var ErrUndone = errors.New("that was already undone")

// Undo takes one history entry back.
func (l *Library) Undo(userID string, eventID int64) ([]Change, error) {
	e, err := scanEvent(l.DB.QueryRow(`SELECT `+eventCols+` FROM events WHERE id = ? AND user_id = ?`, eventID, userID))
	if err != nil {
		return nil, errors.New("that entry no longer exists")
	}
	if e.Undone {
		return nil, ErrUndone
	}
	if e.Outward {
		return nil, errors.New("this was only passed on; undo the change it came from")
	}
	back := make([]Change, 0, len(e.Changes))
	for _, c := range slices.Backward(e.Changes) {
		switch c.Op {
		case Add:
			c.Op = Remove
		case Remove:
			c.Op = Add
		case GroupAdd:
			c.Op = GroupDrop
		case GroupDrop:
			c.Op = GroupAdd
		}
		back = append(back, c)
	}
	done, err := l.apply(userID, You, "Undid: "+Summary(e), back, e.ID)
	if err == nil && len(done) > 0 && l.Changed != nil {
		l.Changed(userID)
	}
	return done, err
}

// Summary says in a few words what an entry did.
func Summary(e Event) string {
	if e.Note != "" {
		return e.Note
	}
	n := map[Op]int{}
	first := map[Op]Change{}
	for _, c := range e.Changes {
		if n[c.Op] == 0 {
			first[c.Op] = c
		}
		n[c.Op]++
	}
	var parts []string
	say := func(op Op, one, many string) {
		switch {
		case n[op] == 1:
			c := first[op]
			parts = append(parts, strings.NewReplacer("%t", c.Title, "%g", c.Group).Replace(one))
		case n[op] > 1:
			parts = append(parts, fmt.Sprintf(many, n[op]))
		}
	}
	if e.Outward {
		say(Add, "sent %t", "sent %d channels")
		say(Remove, "took %t out", "took %d channels out")
	} else {
		say(Add, "added %t", "added %d channels")
		say(Remove, "removed %t", "removed %d channels")
		say(GroupAdd, "put %t in %g", "%d group changes")
		say(GroupDrop, "took %t out of %g", "%d groups taken off")
	}
	s := strings.Join(parts, ", ")
	if s == "" {
		return ""
	}
	r, size := utf8.DecodeRuneInString(s)
	return strings.ToUpper(string(r)) + s[size:]
}

// Removed lists channels whose last change in the history was leaving the list.
func (l *Library) Removed(userID string) (map[string]bool, error) {
	rows, err := l.DB.Query(`SELECT json_extract(c.value, '$.id'), json_extract(c.value, '$.op') FROM events e, json_each(e.changes) c
		WHERE e.user_id = ? AND e.outward = 0 AND json_extract(c.value, '$.op') IN ('add', 'remove') ORDER BY e.id, c.id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id, op string
		if err := rows.Scan(&id, &op); err != nil {
			return nil, err
		}
		if op == string(Remove) {
			out[id] = true
		} else {
			delete(out, id)
		}
	}
	return out, rows.Err()
}
