package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/samumatic/subrelay/internal/relay"
	"github.com/samumatic/subrelay/internal/yt"
)

// GroupTab is one tab above the board.
type GroupTab struct {
	Name, Key string
	Count     int
	On        bool
}

func hasGroup(c relay.Channel, name string) bool {
	return slices.ContainsFunc(c.Groups, func(g string) bool { return strings.EqualFold(g, name) })
}

func (s *Server) boardPage(w http.ResponseWriter, r *http.Request) {
	u := s.user(r)
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if yt.LooksLikeLink(q) { // a link in the search field, without JavaScript
		s.render(w, r, "add", M{"Q": q})
		return
	}
	chans, err := s.Lib.Channels(u.ID)
	if err != nil {
		s.broken(w, r, err)
		return
	}
	views, err := s.views(u.ID, chans)
	if err != nil {
		s.broken(w, r, err)
		return
	}
	groups, err := s.Lib.Groups(u.ID)
	if err != nil {
		s.broken(w, r, err)
		return
	}
	behind := func(c relay.Channel) bool {
		return slices.ContainsFunc(views, func(v *PlaceView) bool {
			c := v.Cells[c.ID]
			return c == cellMiss || c == cellGone || c == cellNo || c == cellGo
		})
	}
	group, show := r.URL.Query().Get("group"), r.URL.Query().Get("show")
	tabs := []GroupTab{{"All", "/", len(chans), group == "" && show == ""}}
	loose, late := 0, 0
	type row struct {
		relay.Channel
		Cells []Cell
		Hide  bool // the search does not match it
	}
	var rows []row
	shown := 0
	for _, c := range chans {
		isLate := behind(c)
		if isLate {
			late++
		}
		if len(c.Groups) == 0 {
			loose++
		}
		if show == "none" && len(c.Groups) > 0 || show == "behind" && !isLate || group != "" && !hasGroup(c, group) {
			continue
		}
		// Hidden, not left out: app.js searches these rows when the words change.
		hide := q != "" && !strings.Contains(strings.ToLower(c.Title+" "+strings.Join(c.Groups, " ")), strings.ToLower(q))
		if !hide {
			shown++
		}
		cells := make([]Cell, len(views))
		for i, v := range views {
			cells[i] = v.Cells[c.ID]
		}
		rows = append(rows, row{c, cells, hide})
	}
	for _, g := range groups {
		tabs = append(tabs, GroupTab{g.Name, "/?group=" + url.QueryEscape(g.Name), g.Count, strings.EqualFold(g.Name, group)})
	}
	if len(groups) > 0 && loose > 0 {
		tabs = append(tabs, GroupTab{"No group", "/?show=none", loose, show == "none"})
	}
	s.render(w, r, "board", M{"Total": len(chans), "Rows": rows, "Shown": shown, "Part": group != "" || show != "", "Views": views, "Head": headline(len(chans), views), "Tabs": tabs,
		"Groups": groups, "Group": group, "Q": q, "Late": late, "Behind": show == "behind", "Kinds": offers(views)})
}

// beat changes whenever a page about the list would look different. busy
// means a sync is running or about to.
func (s *Server) beat(userID string) (v string, busy bool) {
	var events, reviews int64
	s.DB.QueryRow(`SELECT coalesce(max(id), 0) FROM events WHERE user_id = ?`, userID).Scan(&events)
	s.DB.QueryRow(`SELECT count(*) FROM reviews WHERE user_id = ?`, userID).Scan(&reviews)
	ps, err := s.Store.Places(userID)
	if err != nil {
		return "", false
	}
	b := fmt.Sprint(events, " ", reviews)
	for _, p := range ps {
		syncing := s.Sync.Busy(p.ID)
		soon := p.Kind.Live && !p.Paused && !p.NeedsAuth && p.NextAt < time.Now().Add(20*time.Second).Unix()
		busy = busy || syncing || soon
		b += fmt.Sprint(" ", p.LastAt, p.LastError != "", p.Paused, p.NeedsAuth, syncing)
	}
	return b, busy
}

// pulse tells app.js when to fetch the page again.
func (s *Server) pulse(w http.ResponseWriter, r *http.Request) {
	v, busy := s.beat(s.user(r).ID)
	writeJSON(w, http.StatusOK, M{"v": v, "busy": busy})
}

// resolve looks a channel up on YouTube, with an error a person can use.
func (s *Server) resolve(ctx context.Context, q string) (*yt.Channel, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	ch, err := s.YT.Resolve(ctx, q)
	switch {
	case errors.Is(err, yt.ErrNotFound):
		return nil, errors.New("YouTube knows no channel at that address")
	case errors.Is(err, yt.ErrNoChannel):
		return nil, errors.New("that does not lead to a channel; use the link of a channel or of one of its videos")
	case errors.Is(err, context.DeadlineExceeded):
		return nil, errors.New("YouTube did not answer in time; try again")
	case err != nil:
		return nil, fmt.Errorf("could not look that up: %w", err)
	}
	return ch, nil
}

func (s *Server) lastEvent(userID string) int64 {
	var id int64
	s.DB.QueryRow(`SELECT coalesce(max(id), 0) FROM events WHERE user_id = ? AND outward = 0`, userID).Scan(&id)
	return id
}

func (s *Server) addChannel(w http.ResponseWriter, r *http.Request) {
	u := s.user(r)
	q := strings.TrimSpace(r.FormValue("q"))
	if q == "" {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	ch, err := s.resolve(r.Context(), q)
	if err != nil {
		s.renderStatus(w, r, http.StatusUnprocessableEntity, "add", M{"Q": q, "Err": err}) // what was typed stays in the field
		return
	}
	done, err := s.Lib.Apply(u.ID, relay.You, "", []relay.Change{{Op: relay.Add, ID: ch.ID, Title: ch.Title, Avatar: ch.Thumbnail}})
	if err != nil {
		s.broken(w, r, err)
		return
	}
	f := Flash{Text: "You already follow " + ch.Title, Go: "/channels/" + ch.ID, Label: "Open it"}
	if len(done) > 0 {
		f = Flash{Text: "You follow " + ch.Title + " now", Undo: s.lastEvent(u.ID), Go: "/channels/" + ch.ID, Label: "Put it in a group"}
	}
	s.flash(w, r, f)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) bulk(w http.ResponseWriter, r *http.Request) {
	u := s.user(r)
	r.ParseForm()
	ids := r.PostForm["id"]
	back := from(r, "/")
	if len(ids) == 0 {
		s.fail(w, r, back, errors.New("tick some channels first"))
		return
	}
	do, group := r.FormValue("do"), relay.GroupName(r.FormValue("group"))
	op := map[string]relay.Op{"remove": relay.Remove, "group": relay.GroupAdd, "ungroup": relay.GroupDrop}[do]
	if op == "" || op != relay.Remove && group == "" {
		s.fail(w, r, back, errors.New("choose a group"))
		return
	}
	var changes []relay.Change
	for _, id := range ids {
		changes = append(changes, relay.Change{Op: op, ID: id, Group: group})
	}
	done, err := s.Lib.Apply(u.ID, relay.You, "", changes)
	if err != nil {
		s.fail(w, r, back, err)
		return
	}
	if len(done) == 0 {
		s.done(w, r, back, "Nothing to change")
		return
	}
	n := count(len(done), "channel")
	text := map[relay.Op]string{relay.Remove: "You no longer follow " + n, relay.GroupAdd: "Put " + n + " in " + group, relay.GroupDrop: "Took " + n + " out of " + group}[op]
	if len(done) == 1 {
		text = relay.Summary(relay.Event{Changes: done})
	}
	s.flash(w, r, Flash{Text: text, Undo: s.lastEvent(u.ID)})
	http.Redirect(w, r, back, http.StatusSeeOther)
}

func (s *Server) channel(userID, id string) (*relay.Channel, []relay.Channel, error) {
	chans, err := s.Lib.Channels(userID)
	if err != nil {
		return nil, nil, err
	}
	for i := range chans {
		if chans[i].ID == id {
			return &chans[i], chans, nil
		}
	}
	return nil, chans, nil
}

func (s *Server) channelPage(w http.ResponseWriter, r *http.Request) {
	u := s.user(r)
	c, _, err := s.channel(u.ID, r.PathValue("id"))
	if err != nil {
		s.broken(w, r, err)
		return
	}
	if c == nil {
		s.notFound(w, r)
		return
	}
	views, err := s.views(u.ID, []relay.Channel{*c})
	if err != nil {
		s.broken(w, r, err)
		return
	}
	groups, err := s.Lib.Groups(u.ID)
	if err != nil {
		s.broken(w, r, err)
		return
	}
	type choice struct {
		Name string
		On   bool
	}
	var choices []choice
	for _, g := range groups {
		choices = append(choices, choice{g.Name, hasGroup(*c, g.Name)})
	}
	s.render(w, r, "channel", M{"C": c, "Views": views, "Choices": choices, "Added": time.Unix(c.AddedAt, 0).In(zone(r)).Format("2 January 2006")})
}

func (s *Server) saveGroups(w http.ResponseWriter, r *http.Request) {
	u := s.user(r)
	c, _, err := s.channel(u.ID, r.PathValue("id"))
	if err != nil || c == nil {
		s.fail(w, r, "/", errors.New("you do not follow that channel any more"))
		return
	}
	r.ParseForm()
	wanted := r.PostForm["group"]
	if g := relay.GroupName(r.PostForm.Get("new")); g != "" {
		wanted = append(wanted, g)
	}
	var changes []relay.Change
	for _, g := range wanted {
		if !hasGroup(*c, g) {
			changes = append(changes, relay.Change{Op: relay.GroupAdd, ID: c.ID, Group: g})
		}
	}
	for _, g := range c.Groups {
		if !slices.ContainsFunc(wanted, func(x string) bool { return strings.EqualFold(x, g) }) {
			changes = append(changes, relay.Change{Op: relay.GroupDrop, ID: c.ID, Group: g})
		}
	}
	done, err := s.Lib.Apply(u.ID, relay.You, "", changes)
	if err != nil {
		s.fail(w, r, from(r, "/"), err)
		return
	}
	if len(done) > 0 {
		s.flash(w, r, Flash{Text: "Groups of " + c.Title + " saved", Undo: s.lastEvent(u.ID)})
	}
	http.Redirect(w, r, from(r, "/"), http.StatusSeeOther)
}

func (s *Server) removeChannel(w http.ResponseWriter, r *http.Request) {
	u := s.user(r)
	done, err := s.Lib.Apply(u.ID, relay.You, "", []relay.Change{{Op: relay.Remove, ID: r.PathValue("id")}})
	if err != nil {
		s.fail(w, r, "/", err)
		return
	}
	if len(done) > 0 {
		s.flash(w, r, Flash{Text: "You no longer follow " + done[0].Title, Undo: s.lastEvent(u.ID)})
	}
	back := from(r, "/")
	if strings.HasPrefix(back, "/channels/") {
		back = "/"
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

// editGroup renames or deletes a group.
func (s *Server) editGroup(w http.ResponseWriter, r *http.Request) {
	u := s.user(r)
	name, to := r.FormValue("name"), relay.GroupName(r.FormValue("to"))
	var err error
	f := Flash{}
	target := "/"
	if r.FormValue("do") == "delete" {
		err = s.Lib.DropGroup(u.ID, name)
		f = Flash{Text: "Deleted the group " + name + ". Its channels are still here", Undo: s.lastEvent(u.ID)}
	} else if err = s.Lib.RenameGroup(u.ID, name, to); err == nil {
		f = Flash{Text: name + " is called " + to + " now"}
		target = "/?group=" + url.QueryEscape(to)
	}
	if err != nil {
		s.fail(w, r, from(r, "/"), err)
		return
	}
	s.flash(w, r, f)
	http.Redirect(w, r, target, http.StatusSeeOther)
}

// undo takes one entry of the history back.
func (s *Server) undo(w http.ResponseWriter, r *http.Request) {
	var id int64
	fmt.Sscan(r.PathValue("id"), &id)
	done, err := s.Lib.Undo(s.user(r).ID, id)
	back := from(r, "/activity")
	switch {
	case err != nil:
		s.fail(w, r, back, err)
	case len(done) == 0:
		s.done(w, r, back, "There was nothing left to undo")
	default:
		s.done(w, r, back, "Undone")
	}
}

// Day is one day of the history.
type Day struct {
	Name   string
	Events []EventView
}

// EventView is a history entry with its time in the reader's time zone.
type EventView struct {
	relay.Event
	Clock string
	Glyph string
	Long  bool // more changes than the summary names
}

// dayName is how a page calls the day of at.
func dayName(at, now time.Time) string {
	switch {
	case at.Format(time.DateOnly) == now.Format(time.DateOnly):
		return "Today"
	case at.Format(time.DateOnly) == now.AddDate(0, 0, -1).Format(time.DateOnly):
		return "Yesterday"
	case at.Year() != now.Year():
		return at.Format("2 January 2006")
	}
	return at.Format("Monday, 2 January")
}

func (s *Server) days(events []relay.Event, zone *time.Location, kinds map[string]string) []Day {
	var out []Day
	now := time.Now().In(zone)
	for _, e := range events {
		at := time.Unix(e.At, 0).In(zone)
		name := dayName(at, now)
		if len(out) == 0 || out[len(out)-1].Name != name {
			out = append(out, Day{Name: name})
		}
		g := map[string]string{"you": "user", "api": "key"}[e.Source]
		if g == "" {
			if g = kinds[e.PlaceID]; g == "" {
				g = "file"
			}
		}
		d := &out[len(out)-1]
		d.Events = append(d.Events, EventView{e, at.Format("15:04"), g, len(e.Changes) > 1 || e.Note != "" && len(e.Changes) > 0})
	}
	return out
}

const eventPage = 60

func (s *Server) activityPage(w http.ResponseWriter, r *http.Request) {
	u := s.user(r)
	var before int64
	fmt.Sscan(r.URL.Query().Get("before"), &before)
	place := r.URL.Query().Get("place")
	events, err := s.Lib.Events(u.ID, place, before, eventPage+1)
	if err != nil {
		s.broken(w, r, err)
		return
	}
	more := int64(0)
	if len(events) > eventPage {
		events = events[:eventPage]
		more = events[eventPage-1].ID
	}
	ps, err := s.Store.Places(u.ID)
	if err != nil {
		s.broken(w, r, err)
		return
	}
	kinds := map[string]string{}
	for _, p := range ps {
		kinds[p.ID] = glyph(p.Kind.ID)
	}
	s.render(w, r, "activity", M{"Days": s.days(events, zone(r), kinds), "More": more, "Places": ps, "Place": place, "Before": before})
}
