package relay

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/samumatic/subrelay/internal/auth"
	"github.com/samumatic/subrelay/internal/db"
	"github.com/samumatic/subrelay/internal/formats"
	"github.com/samumatic/subrelay/internal/places"
)

// ch makes a channel id from a letter.
func ch(s string) string { return "UC" + strings.Repeat(s, 22) }

func TestMerge(t *testing.T) {
	a, set := ch("a"), func(ids ...string) map[string][]string {
		m := map[string][]string{}
		for _, id := range ids {
			m[id] = nil
		}
		return m
	}
	all := Rules{Pull: true, Push: true, Removals: true}
	in, out := all, all
	in.Push, out.Pull = false, false
	keep := all
	keep.Removals = false
	present, absent := map[string]Known{a: {Present: true}}, map[string]Known{a: {}}
	for name, c := range map[string]struct {
		known         map[string]Known
		local, remote map[string][]string
		rules         Rules
		want          string // add remove sendadd sendremove
	}{
		"new there":                         {nil, set(), set(a), all, "add"},
		"new here":                          {nil, set(a), set(), all, "sendadd"},
		"in step":                           {present, set(a), set(a), all, ""},
		"unfollowed there":                  {present, set(a), set(), all, "remove"},
		"unfollowed here":                   {present, set(), set(a), all, "sendremove"},
		"gone on both sides":                {present, set(), set(), all, ""},
		"unfollowed there, removals off":    {present, set(a), set(), keep, ""},
		"stays gone there, removals off":    {absent, set(a), set(), keep, ""},
		"followed there again":              {absent, set(), set(a), all, "add"},
		"unfollowed here, removals off":     {present, set(), set(a), keep, ""},
		"pull only, new here":               {nil, set(a), set(), in, ""},
		"pull only, unfollowed here":        {present, set(), set(a), in, ""},
		"mirror, new there":                 {nil, set(), set(a), out, ""},
		"mirror, unfollowed there":          {present, set(a), set(), out, "sendadd"},
		"mirror, unfollowed here":           {present, set(), set(a), out, "sendremove"},
		"mirror, unfollowed here, keep all": {present, set(), set(a), Rules{Push: true}, ""},
	} {
		p := Merge(c.known, c.local, c.remote, c.rules)
		got := ""
		for what, list := range map[string][]string{"add": p.Add, "remove": p.Remove, "sendadd": p.SendAdd, "sendremove": p.SendRemove} {
			if len(list) > 0 {
				got += what
			}
		}
		if got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}

	groups := all
	groups.Groups = true
	p := Merge(map[string]Known{a: {Groups: []string{"Old", "Both"}, Present: true}},
		map[string][]string{a: {"Old", "both", "Mine"}}, map[string][]string{a: {"Both", "New"}}, groups)
	if !reflect.DeepEqual(p.GroupAdd, map[string][]string{a: {"New"}}) || !reflect.DeepEqual(p.GroupDrop, map[string][]string{a: {"Old"}}) {
		t.Errorf("groups: %+v", p)
	}
}

type fake struct {
	subs    map[string][]string
	refuse  map[string]bool
	err     error // from List
	stop    error // from Add, after limit adds
	limit   int
	adds    int
	flicker []string // left out by List although subscribed

	seen    map[string]int64 // watched videos and when
	seenTag string           // answers "nothing changed" to this one
	seenErr error
}

func (f *fake) Watched(_ context.Context, tag string) ([]places.Video, string, error) {
	if f.seenErr != nil || tag != "" && tag == f.seenTag {
		return nil, tag, f.seenErr
	}
	out := []places.Video{}
	for id, at := range f.seen {
		out = append(out, places.Video{ID: id, Title: "V" + id[:1], Channel: "C", Seconds: 60, WatchedAt: at})
	}
	return out, f.seenTag, nil
}

func (f *fake) List(context.Context) ([]places.Entry, error) {
	var out []places.Entry
	for id, g := range f.subs {
		if !slices.Contains(f.flicker, id) {
			out = append(out, places.Entry{Item: formats.Item{ID: id, Title: "T" + id[2:3], Groups: g}})
		}
	}
	return out, f.err
}

func (f *fake) Add(_ context.Context, id string) error {
	if f.refuse[id] {
		f.adds++
		return &places.Refused{Reason: "no"}
	}
	if f.stop != nil && f.adds >= f.limit {
		return f.stop
	}
	f.adds++
	f.subs[id] = nil
	return nil
}

func (f *fake) Remove(_ context.Context, id string) error { delete(f.subs, id); return nil }

func (f *fake) Has(_ context.Context, ids []string) (map[string]bool, error) {
	out := map[string]bool{}
	for _, id := range ids {
		if _, ok := f.subs[id]; ok {
			out[id] = true
		}
	}
	return out, nil
}

type env struct {
	t *testing.T
	d *sql.DB
	*Syncer
	user string
	at   map[string]*fake
}

func newEnv(t *testing.T) *env {
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	u, err := auth.CreateUser(d, "a@example.org", "A", "password1", true)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := auth.LoadSecret(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, d: d, user: u.ID, at: map[string]*fake{}}
	e.Syncer = NewSyncer(&Library{DB: d}, &Store{DB: d, Secret: secret}, func(_ string, c *places.Config) (places.Remote, error) {
		return e.at[c.URL], nil
	})
	return e
}

func (e *env) place(kind string, f *fake) *Place {
	e.t.Helper()
	k, _ := places.KindOf(kind)
	name := fmt.Sprintf("p%d", len(e.at))
	e.at[name] = f
	p := &Place{UserID: e.user, Kind: k, Name: name, Removals: true, Config: places.Config{URL: name}}
	if err := e.Store.Add(p); err != nil {
		e.t.Fatal(err)
	}
	return p
}

func (e *env) run(id string) *Place {
	e.t.Helper()
	p, err := e.Store.Place(e.user, id)
	if err != nil {
		e.t.Fatal(err)
	}
	e.sync(context.Background(), p)
	p, _ = e.Store.Place(e.user, id)
	return p
}

func (e *env) list() []string {
	set, err := e.Lib.Set(e.user)
	if err != nil {
		e.t.Fatal(err)
	}
	return slices.Sorted(maps.Keys(set))
}

func (e *env) change(op Op, ids ...string) {
	e.t.Helper()
	var c []Change
	for _, id := range ids {
		c = append(c, Change{Op: op, ID: id})
	}
	if _, err := e.Lib.Apply(e.user, You, "", c); err != nil {
		e.t.Fatal(err)
	}
}

func held(f *fake) []string { return slices.Sorted(maps.Keys(f.subs)) }

func want(t *testing.T, what string, got []string, ids ...string) {
	t.Helper()
	w := make([]string, len(ids))
	for i, s := range ids {
		w[i] = ch(s)
	}
	if !slices.Equal(got, w) {
		t.Errorf("%s: %v, want %v", what, got, w)
	}
}

func TestSyncBetweenTwoPlaces(t *testing.T) {
	e := newEnv(t)
	one := &fake{subs: map[string][]string{ch("a"): {"Music"}, ch("b"): nil}}
	two := &fake{subs: map[string][]string{ch("b"): nil, ch("c"): nil}}
	p1, p2 := e.place("tubeshelf", one), e.place("invidious", two)
	settle := func() { e.run(p1.ID); e.run(p2.ID); e.run(p1.ID) }
	settle()
	want(t, "list", e.list(), "a", "b", "c")
	want(t, "one", held(one), "a", "b", "c")
	want(t, "two", held(two), "a", "b", "c")
	if g, _ := e.Lib.Groups(e.user); len(g) != 1 || g[0].Name != "Music" {
		t.Errorf("groups %v", g)
	}

	delete(two.subs, ch("a")) // unsubscribed in one app
	settle()
	e.run(p2.ID)
	want(t, "list after leaving at two", e.list(), "b", "c")
	want(t, "one after leaving at two", held(one), "b", "c")

	e.change(Remove, ch("b"))
	settle()
	want(t, "two after leaving here", held(two), "c")

	// Undoing it brings it back everywhere.
	ev, _ := e.Lib.Events(e.user, "", 0, 50)
	for _, x := range ev {
		if x.Source == "you" {
			if _, err := e.Lib.Undo(e.user, x.ID); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	settle()
	want(t, "one after undo", held(one), "b", "c")
	want(t, "two after undo", held(two), "b", "c")
	ev, _ = e.Lib.Events(e.user, "", 0, 50)
	n := len(ev)
	settle()
	if ev, _ = e.Lib.Events(e.user, "", 0, 50); len(ev) != n {
		t.Errorf("a sync without changes wrote history: %+v", ev[0])
	}
}

func TestMirrorNeverRemovesWhatItDidNotAdd(t *testing.T) {
	e := newEnv(t)
	f := &fake{subs: map[string][]string{ch("x"): nil}}
	p := e.place("invidious", f)
	p.Direction = "out"
	e.Store.Save(p)
	e.change(Add, ch("a"))
	e.run(p.ID)
	e.run(p.ID)
	want(t, "mirror", held(f), "a", "x")
	want(t, "list", e.list(), "a")
	e.change(Remove, ch("a"))
	e.run(p.ID)
	want(t, "mirror", held(f), "x")
}

func TestEmptyPlaceIsHeld(t *testing.T) {
	for _, follow := range []bool{false, true} {
		e := newEnv(t)
		f := &fake{subs: map[string][]string{ch("a"): nil, ch("b"): nil}}
		p := e.place("tubeshelf", f)
		e.run(p.ID)
		clear(f.subs) // somebody reset the server
		e.run(p.ID)
		want(t, "list", e.list(), "a", "b")
		rv, _ := e.Reviews(e.user)
		if len(rv) != 1 || rv[0].Kind != "hold" || len(rv[0].Items) != 2 {
			t.Fatalf("no hold: %+v", rv)
		}
		if err := e.Decide(rv[0], follow); err != nil {
			t.Fatal(err)
		}
		e.run(p.ID)
		if follow {
			want(t, "list", e.list())
		} else {
			want(t, "place", held(f), "a", "b")
		}
	}
}

func TestGapsRefusalsAndLimits(t *testing.T) {
	e := newEnv(t)
	f := &fake{subs: map[string][]string{ch("a"): nil, ch("b"): nil}}
	p := e.place("youtube", f)
	e.run(p.ID)
	f.flicker = []string{ch("a")}
	e.run(p.ID)
	want(t, "list after a gap", e.list(), "a", "b")
	f.flicker = nil

	f.refuse = map[string]bool{ch("z"): true}
	e.change(Add, ch("z"), ch("c"))
	for range 6 {
		e.run(p.ID)
	}
	if want(t, "place", held(f), "a", "b", "c"); f.adds != maxTries+1 {
		t.Errorf("%d attempts", f.adds)
	}
	if r, _ := e.Store.Refusals(p.ID); r[ch("z")].Tries != maxTries {
		t.Errorf("refusals %v", r)
	}
	// A day later it gets another chance, and this time the place takes it.
	f.refuse = nil
	e.DB.Exec(`UPDATE place_refusals SET tried_at = tried_at - 90000`)
	e.run(p.ID)
	if r, _ := e.Store.Refusals(p.ID); len(r) != 0 {
		t.Errorf("still refused after it was taken: %v", r)
	}
	want(t, "place a day later", held(f), "a", "b", "c", "z")
	delete(f.subs, ch("z"))
	e.change(Remove, ch("z"))

	until := time.Now().Add(20 * time.Hour)
	f.stop, f.limit, f.adds = &places.Later{Until: until, Reason: "tomorrow"}, 1, 0
	e.change(Add, ch("d"), ch("e"))
	got := e.run(p.ID)
	if got.NextAt != until.Unix() || got.LastError != "tomorrow" || got.Fails != 0 {
		t.Errorf("after the limit: %+v", got)
	}
	e.change(Add, ch("f")) // does not bring the sync forward
	if p, _ := e.Store.Place(e.user, p.ID); p.NextAt != until.Unix() {
		t.Error("the limit was ignored")
	}
	f.stop = nil
	if got = e.run(p.ID); got.LastError != "" {
		t.Errorf("%+v", got)
	}
	want(t, "place", held(f), "a", "b", "c", "d", "e", "f")

	f.err = errors.New("down")
	e.run(p.ID)
	if got = e.run(p.ID); got.Fails != 2 || got.LastError != "down" || got.NextAt < time.Now().Add(5*time.Hour).Unix() {
		t.Errorf("after failures: %+v", got)
	}
	f.err = fmt.Errorf("x: %w", places.ErrAuth)
	if got = e.run(p.ID); !got.NeedsAuth {
		t.Errorf("after a rejected key: %+v", got)
	}
}

func all(r *Review) map[int]bool {
	m := map[int]bool{}
	for i, p := range r.Items {
		m[i] = p.On
	}
	return m
}

func TestFiles(t *testing.T) {
	e := newEnv(t)
	upload := func(p *Place, ids ...string) *Review {
		t.Helper()
		f := formats.File{App: "newpipe"}
		for _, s := range ids {
			f.Items = append(f.Items, formats.Item{ID: ch(s), Title: s})
		}
		id, err := e.Upload(e.user, p, "f.json", f)
		if err != nil {
			t.Fatal(err)
		}
		r, err := e.Review(e.user, id)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	_, p, err := e.Accept(upload(nil, "a", "b", "c"), map[int]bool{0: true, 1: true}, true)
	if err != nil || p == nil || p.Kind.ID != "newpipe" {
		t.Fatalf("no place: %+v %v", p, err)
	}
	want(t, "first file", e.list(), "a", "b")

	// Followed here, handed out as a file, and missing in the next one: unfollowed
	// there, or never imported. SubRelay cannot know, so it asks with no tick.
	e.change(Add, ch("d"))
	chans, _ := e.Lib.Channels(e.user)
	if err := e.Store.HandedOut(p, Items(chans)); err != nil {
		t.Fatal(err)
	}
	r := upload(p, "a", "b", "e")
	if len(r.Items) != 2 || r.Items[0].Op != Add || r.Items[1].Op != Remove || r.Items[1].ID != ch("d") || r.Items[1].On || !r.Items[1].Offered {
		t.Fatalf("%+v", r.Items)
	}
	if _, _, err := e.Accept(r, map[int]bool{0: true, 1: true}, false); err != nil {
		t.Fatal(err)
	}
	want(t, "second file", e.list(), "a", "b", "e")

	// Left unticked, such a channel stays and is missing there again.
	e.change(Add, ch("d"))
	chans, _ = e.Lib.Channels(e.user)
	e.Store.HandedOut(p, Items(chans))
	r = upload(p, "a", "b", "e")
	if len(r.Items) != 1 || r.Items[0].On || r.Doubtful {
		t.Fatalf("%+v", r)
	}
	if _, _, err := e.Accept(r, nil, false); err != nil {
		t.Fatal(err)
	}
	want(t, "kept", e.list(), "a", "b", "d", "e")
	if k, _ := e.Store.Known(p.ID); k[ch("d")].Present {
		t.Error("a file nobody imported still counts")
	}
	// Once an export has shown a channel, its absence is an unfollow.
	e.Store.HandedOut(p, Items(chans))
	e.Accept(upload(p, "a", "b", "d", "e"), nil, false)
	if r = upload(p, "a", "b", "e"); len(r.Items) != 1 || !r.Items[0].On || r.Items[0].Offered {
		t.Fatalf("%+v", r.Items)
	}
	e.Accept(r, all(r), false)
	want(t, "unfollowed there", e.list(), "a", "b", "e")

	// Handed out but never imported.
	e.change(Add, ch("g"))
	chans, _ = e.Lib.Channels(e.user)
	p, _ = e.Store.Place(e.user, p.ID)
	e.Store.HandedOut(p, Items(chans))
	p, _ = e.Store.Place(e.user, p.ID)
	e.Store.TakeBack(p)
	if r = upload(p, "a", "b", "e"); len(r.Items) != 0 {
		t.Errorf("%+v", r.Items)
	}
	e.Accept(r, nil, false)

	// Files cannot unsubscribe: that is left to a person.
	e.change(Remove, ch("a"))
	if l, _ := e.Store.Leftovers(p); len(l) != 1 || l[0].ID != ch("a") {
		t.Errorf("leftovers %v", l)
	}
	if r = upload(p, "b"); r.Doubtful || len(r.Items) != 1 {
		t.Errorf("%+v", r)
	}
	if r = upload(p, "x"); r.Doubtful {
		t.Errorf("two of three removals of a short list are doubtful: %+v", r)
	}
}

func vid(s string) string { return strings.Repeat(s, 11) }

func (e *env) seen() string {
	e.t.Helper()
	list, err := e.Lib.Watched(e.user, "", places.Video{}, 0)
	if err != nil {
		e.t.Fatal(err)
	}
	out := ""
	for _, v := range list {
		out += v.ID[:1]
	}
	return out
}

func TestWatched(t *testing.T) {
	e := newEnv(t)
	f := &fake{subs: map[string][]string{ch("a"): nil}, seen: map[string]int64{}}
	for i, s := range strings.Split("abcdefghij", "") { // j is the newest
		f.seen[vid(s)] = int64(100 + i)
	}
	p := e.place("tubeshelf", f)
	check := func(what, want string) {
		t.Helper()
		e.run(p.ID)
		if got := e.seen(); got != want {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}
	check("off until switched on", "")
	if err := e.Store.SetWatched(p, true); err != nil {
		t.Fatal(err)
	}
	check("everything comes in, newest first", "jihgfedcba")

	delete(f.seen, vid("c"))
	f.seen["not a video"] = 500
	check("one mark taken back there", "jihgfedba")

	v, err := e.Lib.Unwatch(e.user, vid("a"))
	if err != nil || v == nil || v.Title != "Va" {
		t.Fatalf("taking one out: %v %v", v, err)
	}
	check("taken out here stays out", "jihgfedb")
	f.seen[vid("a")] = 900
	check("played again there", "ajihgfedb")
	f.seen[vid("b")] = time.Now().Unix() + 1e6
	check("a clock ahead of ours", "bajihgfed")
	if list, _ := e.Lib.Watched(e.user, "", places.Video{}, 1); list[0].WatchedAt > time.Now().Unix() {
		t.Error("a video was watched in the future")
	}

	f.seenErr = errors.New("too old")
	e.change(Add, ch("b"))
	q := e.run(p.ID)
	if q.WatchedError != "too old" || q.LastError != "" || len(f.subs) != 2 {
		t.Errorf("trouble with watched videos: noted %q, sync says %q, %d channels there", q.WatchedError, q.LastError, len(f.subs))
	}
	f.seenErr = nil

	f.seen = map[string]int64{vid("j"): 109}
	check("history cleared there", "bajihgfed")
	if q := e.run(p.ID); q.WatchedError != "" {
		t.Errorf("the old error stays: %q", q.WatchedError)
	}
	delete(f.seen, vid("j"))
	check("the last one taken back", "baihgfed")

	if err := e.Lib.ClearWatched(e.user); err != nil {
		t.Fatal(err)
	}
	f.seen = map[string]int64{vid("x"): 50}
	f.seenTag = "one"
	check("after emptying the list", "x")
	f.seen[vid("y")] = 60
	check("same fingerprint, nothing read", "x")
	if err := e.Lib.ClearWatched(e.user); err != nil {
		t.Fatal(err)
	}
	f.seenTag = "two"
	check("emptied videos do not come back", "y")
	p, _ = e.Store.Place(e.user, p.ID)
	if err := errors.Join(e.Store.SetWatched(p, false), e.Store.SetWatched(p, true)); err != nil {
		t.Fatal(err)
	}
	check("off and on again starts over", "yx")
	if err := e.Store.Delete(e.user, p.ID); err != nil {
		t.Fatal(err)
	}
	if got := e.seen(); got != "yx" {
		t.Errorf("after disconnecting: %q", got)
	}
}
