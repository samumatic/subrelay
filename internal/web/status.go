package web

import (
	"fmt"
	"time"

	"github.com/samumatic/subrelay/internal/relay"
)

// Cell says whether a place has a channel.
type Cell string

const (
	cellIn   Cell = "in"   // it has it
	cellGo   Cell = "go"   // on its way, nobody has to do anything
	cellMiss Cell = "miss" // missing until a person hands over a file
	cellGone Cell = "gone" // it vanished there, and a person has to say whether that is right
	cellNo   Cell = "no"   // the place refused it
	cellIdle Cell = "idle" // it waits until the place is started or resumed
	cellOff  Cell = "off"  // the place does not take changes from here
)

// PlaceView is a place with everything the pages say about it.
type PlaceView struct {
	*relay.Place
	State   string // ok | busy | go | todo | bad | off
	Short   string // under the column name
	Long    string // one full sentence
	Action  string // label of the obvious next step, "" when there is none
	To      string // where it leads
	Post    bool   // the step is a button, not a link
	Missing int
	Refused int
	Left    int // channels a person has to take out by hand
	Holds   int
	Cells   map[string]Cell
	Reasons map[string]string
}

func glyph(kind string) string {
	switch kind {
	case "youtube":
		return "tv"
	case "tubeshelf":
		return "library"
	case "invidious":
		return "globe"
	case "newpipe", "libretube":
		return "phone"
	case "freetube":
		return "monitor"
	case "takeout":
		return "hand"
	}
	return "rss"
}

// Glyph is the icon of the place's kind.
func (v *PlaceView) Glyph() string { return glyph(v.Kind.ID) }

// Fresh means the place was connected but never started.
func (v *PlaceView) Fresh() bool { return v.Kind.Live && v.Paused && v.LastAt == 0 }

func (s *Server) view(p *relay.Place, chans []relay.Channel, reviews []*relay.Review) (*PlaceView, error) {
	v := &PlaceView{Place: p, Cells: make(map[string]Cell, len(chans)), Reasons: map[string]string{}}
	known, err := s.Store.Known(p.ID)
	if err != nil {
		return nil, err
	}
	refusals, err := s.Store.Refusals(p.ID)
	if err != nil {
		return nil, err
	}
	var hold, file *relay.Review
	for _, r := range reviews {
		if r.PlaceID == p.ID && r.Kind == "hold" {
			hold = r
		} else if r.PlaceID == p.ID {
			file = r
		}
	}
	held := map[string]bool{} // gone there, and nobody has said yet whether that is right
	if hold != nil {
		for _, it := range hold.Items {
			held[it.ID] = true
		}
	}
	for _, c := range chans {
		cell := cellIn
		switch {
		case held[c.ID]:
			cell = cellGone
		case p.Kind.ID == "reader" || known[c.ID].Present:
		case p.Kind.Live && !p.Pushes():
			cell = cellOff
		case p.Paused:
			cell = cellIdle
			v.Missing++
		case p.Kind.Live && refusals[c.ID].Tries > 0:
			cell = cellNo
			v.Reasons[c.ID] = refusals[c.ID].Reason
			v.Refused++
		case p.Kind.Live:
			cell = cellGo
			v.Missing++
		default:
			cell = cellMiss
			v.Missing++
		}
		v.Cells[c.ID] = cell
	}
	if !p.Kind.Live && p.Kind.ID != "reader" {
		left, err := s.Store.Leftovers(p)
		if err != nil {
			return nil, err
		}
		v.Left = len(left)
	}
	page := "/places/" + p.ID
	set := func(state, short, long string) { v.State, v.Short, v.Long = state, short, long }
	act := func(label, to string, post bool) { v.Action, v.To, v.Post = label, to, post }
	switch {
	case p.Kind.ID == "reader":
		set("ok", "live link", "Your feed reader reads the list from its link, so it is always up to date")
	case hold != nil:
		v.Holds = len(hold.Items)
		set("todo", "needs you", fmt.Sprintf("%s suddenly misses %s. Syncing waits until you say whether that is right", p.Name, count(v.Holds, "channel")))
		act("Decide", "/reviews/"+hold.ID, false)
	case file != nil:
		set("todo", "file waits", "A file from "+p.Name+" is waiting for you to look at it")
		act("Look at the file", "/reviews/"+file.ID, false)
	case v.Fresh():
		set("todo", "not started", p.Name+" is connected but has not started syncing")
		act("Start "+p.Name, page+"/start", false)
	case p.Paused:
		set("off", "paused", p.Name+" is paused. Changes wait until you resume it")
		act("Resume", page+"/pause", true)
	case p.NeedsAuth:
		set("bad", "sign in", p.Name+" no longer accepts the connection. Connect it again to go on")
		act("Connect again", page+"#connection", false)
	case s.Sync.Busy(p.ID):
		set("busy", "syncing", "Syncing with "+p.Name+" right now")
	case p.LastError != "" && p.Fails == 0: // it asked to wait
		set("go", fmt.Sprintf("%d left", v.Missing), sentence(p.LastError))
	case p.LastError != "":
		set("bad", "no answer", sentence(p.LastError)+" SubRelay keeps trying")
		act("Try now", page+"/sync", true)
	case p.Kind.Live && p.LastAt == 0:
		set("go", "starting", "The first sync with "+p.Name+" starts in a moment")
	case p.Kind.Live && v.Missing > 0:
		set("go", fmt.Sprintf("%d on the way", v.Missing), count(v.Missing, "channel")+" on the way to "+p.Name)
	case p.Kind.Live && v.Refused > 0:
		set("ok", fmt.Sprintf("%d refused", v.Refused), fmt.Sprintf("In step, except for %s %s does not take", count(v.Refused, "channel"), p.Name))
		act("See which", page, false)
	case !p.Kind.Live && len(known) == 0 && p.LastAt == 0:
		set("todo", "empty", p.Name+" has not had the list yet")
		act("Update "+p.Name, page, false)
	case v.Missing > 0:
		set("todo", fmt.Sprintf("%d behind", v.Missing), fmt.Sprintf("%s is missing %s", p.Name, count(v.Missing, "channel")))
		act("Update "+p.Name, page, false)
	case v.Left > 0:
		set("todo", fmt.Sprintf("%d too many", v.Left), fmt.Sprintf("%s still has %s you unfollowed", p.Name, count(v.Left, "channel")))
		act("See which", page, false)
	default:
		set("ok", "in step", "In step")
		if p.Direction == "in" {
			set("ok", "read only", "SubRelay reads "+p.Name+" and changes nothing there")
		}
	}
	return v, nil
}

func (s *Server) views(userID string, chans []relay.Channel) ([]*PlaceView, error) {
	ps, err := s.Store.Places(userID)
	if err != nil {
		return nil, err
	}
	reviews, err := s.Sync.Reviews(userID)
	if err != nil {
		return nil, err
	}
	out := make([]*PlaceView, 0, len(ps))
	for _, p := range ps {
		v, err := s.view(p, chans, reviews)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// Next says when a live place syncs again.
func (v *PlaceView) Next() string {
	d := time.Until(time.Unix(v.NextAt, 0))
	switch {
	case d < time.Minute:
		return "in a moment"
	case d < time.Hour:
		return fmt.Sprintf("in %d min", int(d.Minutes()))
	}
	return "in " + count(int(d.Hours()+0.5), "hour")
}

// Headline sums up the whole list in one line, and the most useful next step.
type Headline struct {
	Title string
	Sub   string
	Place *PlaceView
}

func headline(n int, views []*PlaceView) Headline {
	total, same, moving := 0, 0, 0
	var first *PlaceView
	for _, v := range views {
		if v.State == "off" || v.Direction == "in" && v.State == "ok" {
			continue // not meant to hold the list
		}
		total++
		switch v.State {
		case "ok":
			same++
		case "go", "busy":
			moving++
		}
		if first == nil || v.urgency() > first.urgency() {
			first = v
		}
	}
	h := Headline{Title: count(n, "channel")}
	if n == 0 {
		for _, v := range views {
			if v.Kind.Live && v.Direction != "out" && v.LastAt == 0 && v.LastError == "" && (v.State == "go" || v.State == "busy") {
				return Headline{Title: "Getting your channels", Sub: "SubRelay is reading them from " + v.Name + "."}
			}
		}
	}
	switch {
	case len(views) == 0:
		h.Sub = "They are only kept here so far. Connect the apps you watch in, and SubRelay keeps them all the same."
		return h
	case total == 0:
		h.Sub = "No place gets this list at the moment."
		return h
	case total == 1 && same == 1:
		h.Title += ", the same in " + first.Name
	case same == total:
		h.Title += fmt.Sprintf(", the same in all %d places", total)
	case total == 1:
		h.Title += ", " + map[bool]string{true: "on the way to ", false: "not yet the same in "}[moving == 1] + first.Name
	default:
		h.Title += fmt.Sprintf(", the same in %d of %d places", same, total)
	}
	if same == total {
		h.Sub = "Nothing to do."
		return h
	}
	h.Sub, h.Place = sentence(first.Long), first
	return h
}

// urgency orders places by how much they need a person. One that does not
// answer is tried again by itself, so it comes after things only a person can do.
func (v *PlaceView) urgency() int {
	switch {
	case v.Holds > 0:
		return 5
	case v.State == "bad" && v.NeedsAuth:
		return 4
	case v.State == "todo":
		return 3
	case v.State == "bad":
		return 2
	case v.State == "ok":
		return 0
	}
	return 1
}
