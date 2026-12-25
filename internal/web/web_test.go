package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/samumatic/subrelay/internal/auth"
	"github.com/samumatic/subrelay/internal/db"
	"github.com/samumatic/subrelay/internal/places"
	"github.com/samumatic/subrelay/internal/relay"
	"github.com/samumatic/subrelay/internal/yt"
)

func init() { auth.PasswordCost = 4 } // bcrypt's lowest: these tests sign in a lot

func id(s string) string { return "UC" + strings.Repeat(s, 22) }

type env struct {
	t   *testing.T
	s   *Server
	url string
}

// newEnv is a whole server; YouTube knows @fresh and nothing else.
func newEnv(t *testing.T) *env {
	t.Helper()
	dir := t.TempDir()
	d, err := db.Open(dir + "/relay.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	secret, err := auth.LoadSecret(dir)
	if err != nil {
		t.Fatal(err)
	}
	tube := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/@fresh" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, `<link rel="canonical" href="https://www.youtube.com/channel/%s"><meta property="og:title" content="Fresh &lt;b&gt;">`, id("f"))
	}))
	t.Cleanup(tube.Close)
	lib := &relay.Library{DB: d}
	store := &relay.Store{DB: d, Secret: secret}
	clients := places.Clients{Own: places.OwnClient(false), Google: http.DefaultClient}
	client := yt.New()
	client.BaseURL = tube.URL
	s := &Server{DB: d, Lib: lib, Store: store, Sync: relay.NewSyncer(lib, store, clients.Open), YT: client, Clients: clients, Secret: secret, DataDir: dir, Version: "test"}
	h, err := s.Handler()
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &env{t, s, srv.URL}
}

// person is a browser that is signed in, or not when email is empty.
type person struct {
	*env
	c  *http.Client
	id string
}

func (e *env) person(email string, admin bool) *person {
	e.t.Helper()
	jar, _ := cookiejar.New(nil)
	p := &person{env: e, c: &http.Client{Jar: jar}}
	if email == "" {
		return p
	}
	u, err := auth.CreateUser(e.s.DB, email, "", "long enough 1", admin)
	if err != nil {
		e.t.Fatal(err)
	}
	p.id = u.ID
	if at, body := p.post("/login", url.Values{"email": {email}, "password": {"long enough 1"}}); at != "/" {
		e.t.Fatalf("sign-in ended at %s: %s", at, body)
	}
	return p
}

func (p *person) do(req *http.Request) (at string, status int, body string) {
	p.t.Helper()
	res, err := p.c.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.Request.URL.RequestURI(), res.StatusCode, string(b)
}

func (p *person) get(path string) (string, int, string) {
	p.t.Helper()
	req, _ := http.NewRequest("GET", p.url+path, nil)
	return p.do(req)
}

func (p *person) post(path string, form url.Values) (string, string) {
	p.t.Helper()
	req, _ := http.NewRequest("POST", p.url+path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	at, _, body := p.do(req)
	return at, body
}

func (p *person) send(path, name, content string, fields ...string) (string, string) {
	p.t.Helper()
	var b bytes.Buffer
	m := multipart.NewWriter(&b)
	if name != "" {
		w, _ := m.CreateFormFile("file", name)
		io.WriteString(w, content)
	}
	for i := 0; i+1 < len(fields); i += 2 {
		m.WriteField(fields[i], fields[i+1])
	}
	m.Close()
	req, _ := http.NewRequest("POST", p.url+path, &b)
	req.Header.Set("Content-Type", m.FormDataContentType())
	at, _, body := p.do(req)
	return at, body
}

func (p *person) follow(ids ...string) {
	p.t.Helper()
	var cs []relay.Change
	for _, i := range ids {
		cs = append(cs, relay.Change{Op: relay.Add, ID: i, Title: "Channel " + i[2:4]})
	}
	if _, err := p.s.Lib.Apply(p.id, relay.You, "", cs); err != nil {
		p.t.Fatal(err)
	}
}

func (p *person) want(what string, ids ...string) {
	p.t.Helper()
	set, err := p.s.Lib.Set(p.id)
	if err != nil {
		p.t.Fatal(err)
	}
	var got []string
	for i := range set {
		got = append(got, i)
	}
	slices.Sort(got)
	slices.Sort(ids)
	if !slices.Equal(got, ids) {
		p.t.Errorf("%s: list is %v, want %v", what, got, ids)
	}
}

func has(t *testing.T, what, body string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(body, p) {
			t.Errorf("%s: %q is missing", what, p)
		}
	}
}

func newPipe(ids ...string) string {
	var subs []string
	for _, i := range ids {
		subs = append(subs, fmt.Sprintf(`{"service_id":0,"url":"https://www.youtube.com/channel/%s","name":"Channel %s"}`, i, i[2:4]))
	}
	return `{"app_version":"0.27","app_version_int":999,"subscriptions":[` + strings.Join(subs, ",") + `]}`
}

func TestSetupAndGates(t *testing.T) {
	e := newEnv(t)
	guest := e.person("", false)
	if at, _, _ := guest.get("/"); at != "/setup" {
		t.Errorf("a new server starts at %s", at)
	}
	if at, _ := guest.post("/setup", url.Values{"email": {"a@x.org"}, "password": {""}}); at != "/setup" {
		t.Errorf("setup without a password ended at %s", at)
	}
	at, body := guest.post("/setup", url.Values{"email": {"a@x.org"}, "password": {"long enough 1"}})
	if at != "/" {
		t.Fatalf("setup ended at %s", at)
	}
	has(t, "empty start", body, "Bring your channels in")

	other := e.person("", false)
	if at, _ := other.post("/setup", url.Values{"email": {"b@x.org"}, "password": {"long enough 1"}}); at != "/login" {
		t.Errorf("a second setup ended at %s", at)
	}
	if at, _ := other.post("/register", url.Values{"email": {"b@x.org"}, "password": {"long enough 1"}}); at != "/login" {
		t.Errorf("registering while it is off ended at %s", at)
	}
	if auth.UserCount(e.s.DB) != 1 {
		t.Error("an account was made that should not exist")
	}
	if at, _, _ := other.get("/places?x=1"); at != "/login?next=%2Fplaces%3Fx%3D1" {
		t.Errorf("a guest was sent to %s", at)
	}
	if _, status, _ := other.get("/api/subscriptions"); status != 401 {
		t.Errorf("the API answers a guest with %d", status)
	}
	if _, status, _ := other.get("/healthz"); status != 200 {
		t.Errorf("health answers %d", status)
	}
	b := e.person("b@x.org", false)
	if _, status, _ := b.get("/settings/people"); status != 404 {
		t.Errorf("somebody who is no admin gets %d for the people page", status)
	}
}

func TestEveryPageRenders(t *testing.T) {
	e := newEnv(t)
	a := e.person("a@x.org", true)
	a.follow(id("a"), id("b"))
	a.post("/connect/newpipe", nil)
	a.post("/connect/takeout", nil)
	a.post("/connect/reader", nil)
	pages := []string{"/", "/watched", "/?q=chan", "/?show=behind", "/?show=none", "/channels/" + id("a"), "/places", "/activity", "/settings", "/settings/profile", "/settings/password", "/settings/keys", "/settings/delete",
		"/settings/people", "/settings/people/new", "/settings/provider", "/settings/instance", "/connect/youtube", "/connect/tubeshelf", "/connect/invidious", "/connect/freetube", "/connect/libretube"}
	ps, err := e.s.Store.Places(a.id)
	if err != nil || len(ps) != 3 {
		t.Fatalf("%d places, %v", len(ps), err)
	}
	for _, p := range ps {
		pages = append(pages, "/places/"+p.ID, "/activity?place="+p.ID)
	}
	for _, p := range pages {
		_, status, body := a.get(p)
		// A template that fails half way leaves the page without its end.
		if status != 200 || !strings.HasSuffix(strings.TrimSpace(body), "</html>") {
			t.Errorf("%s: status %d, complete: %v", p, status, strings.HasSuffix(strings.TrimSpace(body), "</html>"))
		}
		if strings.Contains(body, "style=") || strings.Contains(body, "onclick=") {
			t.Errorf("%s: has inline style or script, which the security policy blocks", p)
		}
	}
	if _, status, _ := a.get("/nothing-here"); status != 404 {
		t.Errorf("an unknown page answers %d", status)
	}
}

func TestForeignSitesCannotPost(t *testing.T) {
	e := newEnv(t)
	a := e.person("a@x.org", true)
	a.follow(id("a"))
	req, _ := http.NewRequest("POST", e.url+"/channels/"+id("a")+"/remove", nil)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	if _, status, _ := a.do(req); status != 403 {
		t.Errorf("a foreign site's form got %d", status)
	}
	a.want("after a foreign post", id("a"))
}

func TestAddRemoveUndo(t *testing.T) {
	e := newEnv(t)
	a := e.person("a@x.org", true)
	a.follow(id("a"))
	_, body := a.post("/channels", url.Values{"q": {"@fresh"}})
	has(t, "after adding", body, "You follow Fresh &lt;b&gt; now", "2 channels")
	if strings.Contains(body, "Fresh <b>") {
		t.Error("a channel title reached the page unescaped")
	}
	a.want("added", id("a"), id("f"))
	_, body = a.post("/channels", url.Values{"q": {"@nobody"}})
	has(t, "unknown channel", body, "YouTube knows no channel")

	_, body = a.post("/channels/bulk", url.Values{"id": {id("a"), id("f")}, "do": {"remove"}})
	a.want("removed both")
	undo := regexp.MustCompile(`/activity/(\d+)/undo`).FindString(body)
	if undo == "" {
		t.Fatal("the message offers no undo")
	}
	b := e.person("b@x.org", false)
	b.post(undo, nil)
	a.want("somebody else's undo")
	a.post(undo, nil)
	a.want("undone", id("a"), id("f"))

	a.post("/channels/"+id("a")+"/groups", url.Values{"new": {"Music"}})
	_, _, body = a.get("/?group=music")
	has(t, "group page", body, "Channel aa")
	if strings.Contains(body, "/channels/"+id("f")) {
		t.Error("the group page shows a channel of no group")
	}
}

func TestPeopleAreSeparate(t *testing.T) {
	e := newEnv(t)
	a, b := e.person("a@x.org", true), e.person("b@x.org", false)
	a.follow(id("a"))
	a.post("/connect/newpipe", nil)
	ps, _ := e.s.Store.Places(a.id)
	at, _ := a.send("/places/"+ps[0].ID+"/file", "np.json", newPipe(id("c")))
	if !strings.HasPrefix(at, "/reviews/") {
		t.Fatalf("the upload ended at %s", at)
	}
	for _, p := range []string{"/channels/" + id("a"), "/places/" + ps[0].ID, "/files/newpipe?place=" + ps[0].ID} {
		if _, status, _ := b.get(p); status != 404 {
			t.Errorf("somebody else gets %d for %s", status, p)
		}
	}
	b.post(at, url.Values{"do": {"apply"}, "on": {"0"}})
	b.post("/places/"+ps[0].ID+"/delete", nil)
	a.want("after somebody else's tries", id("a"))
	b.want("their own list")
	if now, _ := e.s.Store.Places(a.id); len(now) != 1 {
		t.Error("somebody else deleted a place")
	}
}

func TestFileRoundTrip(t *testing.T) {
	e := newEnv(t)
	a := e.person("a@x.org", true)

	// Dropped on an empty server: it only adds, and offers to keep the app in step.
	at, body := a.send("/files", "newpipe.json", newPipe(id("a"), id("b"), id("c")))
	has(t, "first file", body, "3 new channels from NewPipe", "Keep NewPipe in step")
	a.want("before the decision")
	a.post(at, url.Values{"do": {"apply"}, "on": {"0", "1", "2"}, "remember": {"1"}})
	a.want("after it", id("a"), id("b"), id("c"))
	ps, _ := e.s.Store.Places(a.id)
	if len(ps) != 1 || ps[0].Kind.ID != "newpipe" {
		t.Fatalf("places: %v", ps)
	}

	// The next one finds that place by itself, and knows what is gone there.
	at, body = a.send("/files", "newpipe.json", newPipe(id("a"), id("b"), id("d")))
	has(t, "second file", body, "Your NewPipe file changes 2 things", "Unfollow 1 channel")
	a.post(at, url.Values{"do": {"apply"}, "on": {"0", "1"}})
	a.want("after the second", id("a"), id("b"), id("d"))

	// A change here is missing there until the file was taken.
	a.follow(id("e"))
	_, _, body = a.get("/")
	has(t, "behind", body, "1 behind")
	_, _, file := a.get("/files/newpipe?place=" + ps[0].ID)
	has(t, "download", file, id("a"), id("e"), "service_id")
	_, _, body = a.get("/")
	has(t, "in step again", body, "the same in NewPipe")
	a.post("/places/"+ps[0].ID+"/takeback", nil)
	_, _, body = a.get("/")
	has(t, "taken back", body, "1 behind")

	at, body = a.send("/files", "x.txt", "nothing of use")
	if strings.HasPrefix(at, "/reviews/") {
		t.Error("a file without channels opened a review")
	}
	has(t, "useless file", body, `class="flash err"`)
}

func TestShareSheet(t *testing.T) {
	e := newEnv(t)
	a := e.person("a@x.org", true)
	at, _ := a.send("/share", "", "", "text", "Look at this https://youtu.be/dQw4w9WgXcQ")
	if at != "/?q=https%3A%2F%2Fyoutu.be%2FdQw4w9WgXcQ" {
		t.Errorf("a shared link ended at %s", at)
	}
	if at, _ = a.send("/share", "np.json", newPipe(id("a"))); !strings.HasPrefix(at, "/reviews/") {
		t.Errorf("a shared file ended at %s", at)
	}
}

func TestReaderLink(t *testing.T) {
	e := newEnv(t)
	a, guest := e.person("a@x.org", true), e.person("", false)
	a.follow(id("a"))
	_, body := a.post("/connect/reader", nil)
	link := regexp.MustCompile(`/list/[\w-]+`).FindString(body)
	if link == "" {
		t.Fatal("the page shows no link")
	}
	_, status, list := guest.get(link)
	if status != 200 {
		t.Fatalf("the link answers %d", status)
	}
	has(t, "list", list, "<opml", id("a"))
	ps, _ := e.s.Store.Places(a.id)
	a.post("/places/"+ps[0].ID+"/link", nil)
	if _, status, _ = guest.get(link); status != 404 {
		t.Errorf("the old link still answers %d", status)
	}
	if _, status, _ = guest.get("/list/x"); status != 404 {
		t.Errorf("a made-up link answers %d", status)
	}
}

func TestAPI(t *testing.T) {
	e := newEnv(t)
	a := e.person("a@x.org", true)
	a.follow(id("a"), id("b"))
	key, err := auth.NewAPIKey(e.s.DB, a.id, "test")
	if err != nil {
		t.Fatal(err)
	}
	guest := e.person("", false)
	call := func(method, path, body string, wantStatus int) map[string]any {
		t.Helper()
		req, _ := http.NewRequest(method, e.url+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+key)
		_, status, raw := guest.do(req)
		if status != wantStatus {
			t.Errorf("%s %s: status %d, want %d: %s", method, path, status, wantStatus, raw)
		}
		var out map[string]any
		json.Unmarshal([]byte(raw), &out)
		return out
	}
	call("POST", "/api/subscriptions", `{"channel":"@fresh","groups":["Tech"]}`, 201)
	call("POST", "/api/subscriptions", `{"channel":"@fresh"}`, 200)
	call("POST", "/api/subscriptions", `{"channel":"@nobody"}`, 404)
	call("POST", "/api/subscriptions", `{}`, 400)
	a.want("added", id("a"), id("b"), id("f"))
	call("DELETE", "/api/subscriptions/"+id("b"), "", 204)
	call("DELETE", "/api/subscriptions/x", "", 400)

	ids := func(s ...string) string { b, _ := json.Marshal(map[string]any{"channelIds": s}); return string(b) }
	if out := call("GET", "/api/sync/subscriptions?shape=ids", "", 200); out["count"] != 2.0 {
		t.Errorf("export: %v", out)
	}
	if out := call("POST", "/api/sync/subscriptions?mode=preview", ids(id("a"), id("b"), id("c")), 200); out["added"] != 1.0 || out["applied"] != false {
		t.Errorf("preview: %v", out)
	}
	a.want("after a preview", id("a"), id("f"))
	// A script that sends its whole list does not bring back what was unfollowed.
	if out := call("POST", "/api/sync/subscriptions", ids(id("a"), id("b"), id("c")), 200); out["added"] != 1.0 || out["skippedRemoved"] != 1.0 {
		t.Errorf("merge: %v", out)
	}
	a.want("merged", id("a"), id("c"), id("f"))
	call("POST", "/api/sync/subscriptions?mode=replace", ids(id("b")), 200)
	a.want("replaced", id("b"))
	call("POST", "/api/sync/subscriptions?mode=replace", `{"channelIds":[]}`, 400)
	a.want("replaced with nothing", id("b"))
	call("GET", "/api/sync/capabilities", "", 200)
	call("GET", "/api/nothing", "", 404)
	e.s.DB.Exec(`UPDATE users SET disabled = 1`)
	call("GET", "/api/subscriptions", "", 401)
}

func TestConnectTubeShelf(t *testing.T) {
	shelf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer good" && r.Header.Get("X-API-Key") != "good" {
			w.WriteHeader(401)
			return
		}
		fmt.Fprintf(w, `<opml version="2.0"><body><outline text="Tech" title="Tech"><outline text="One" title="One" xmlUrl="https://www.youtube.com/feeds/videos.xml?channel_id=%s"/></outline></body></opml>`, id("s"))
	}))
	defer shelf.Close()
	e := newEnv(t)
	a := e.person("a@x.org", true)
	a.follow(id("a"))
	_, body := a.post("/connect/tubeshelf", url.Values{"url": {shelf.URL}, "key": {"bad"}})
	has(t, "wrong key", body, "does not accept the key", shelf.URL)
	at, body := a.post("/connect/tubeshelf", url.Values{"url": {shelf.URL}, "key": {"good"}})
	if !strings.HasSuffix(at, "/start") {
		t.Fatalf("connecting ended at %s: %s", at, body)
	}
	a.want("nothing moves before the start", id("a"))
	ps, _ := e.s.Store.Places(a.id)
	if !ps[0].Paused {
		t.Error("a new place syncs before it was started")
	}
	_, _, body = a.get("/places/" + ps[0].ID)
	if strings.Contains(body, "good\"") {
		t.Error("the page shows the stored key")
	}
	// A stored key never goes to a new address.
	_, body = a.post("/places/"+ps[0].ID+"/connection", url.Values{"url": {"http://127.0.0.1:1"}, "key": {""}})
	has(t, "new address, no key", body, "Paste the API key again")
}

func TestWatchedPage(t *testing.T) {
	e := newEnv(t)
	a, b := e.person("a@x.org", true), e.person("b@x.org", false)
	if _, _, body := a.get("/"); strings.Contains(body, `href="/watched"`) {
		t.Error("the Watched tab shows although no place sends videos")
	}
	kind, _ := places.KindOf("tubeshelf")
	p := &relay.Place{UserID: a.id, Kind: kind, Name: "Shelf", Removals: true}
	if err := e.s.Store.Add(p); err != nil {
		t.Fatal(err)
	}
	_, _, body := a.get("/watched")
	has(t, "nothing switched on", body, "Bring in watched videos", "/places/"+p.ID)
	form := url.Values{"name": {"Shelf"}, "direction": {"both"}, "removals": {"1"}, "watched": {"1"}}
	a.post("/places/"+p.ID, form)
	if p, _ = e.s.Store.Place(a.id, p.ID); !p.Watched {
		t.Fatal("the tick was not saved")
	}
	_, _, body = a.get("/")
	has(t, "tab", body, `href="/watched"`)

	for i := range 150 {
		v := places.Video{ID: fmt.Sprintf("video%06d", i), Title: fmt.Sprintf("Film <%d>", i), Channel: "100% Wool", Seconds: 3723, WatchedAt: int64(1e9 + i/2)}
		if err := e.s.Lib.Rewatch(a.id, v); err != nil {
			t.Fatal(err)
		}
	}
	_, _, body = a.get("/watched")
	has(t, "first page", body, "150 videos watched", "Film &lt;149&gt;", "1:02:03", "watch?v=video000149", "Older")
	n := strings.Count(body, "watch?v=")
	next := regexp.MustCompile(`href="(/watched\?after=[^"]+)"`).FindStringSubmatch(body)
	if next == nil {
		t.Fatal("no link to older videos")
	}
	_, _, body = a.get(next[1])
	if n += strings.Count(body, "watch?v="); n != 150 {
		t.Errorf("two pages show %d videos, want all 150 once", n)
	}
	if _, _, body = a.get("/watched?find=" + url.QueryEscape("0% w")); strings.Count(body, "watch?v=") != 100 {
		t.Error("a search with a percent sign finds the wrong videos")
	}
	_, _, body = a.get("/watched?find=nope")
	has(t, "no match", body, "No watched video matches")

	_, body = b.post("/watched/video000149/remove", nil)
	if strings.Contains(body, "Taken out") {
		t.Error("somebody else took a video out")
	}
	_, body = a.post("/watched/video000149/remove", nil)
	has(t, "taken out", body, "149 videos watched", "Taken out", `action="/watched/restore"`)
	back := regexp.MustCompile(`name="video" value="([^"]+)"`).FindStringSubmatch(body)
	_, body = a.post("/watched/restore", url.Values{"video": {html.UnescapeString(back[1])}})
	has(t, "put back", body, "150 videos watched", "Film &lt;149&gt;")
	_, body = a.post("/watched/restore", url.Values{"video": {`{"id":"x"}`}})
	has(t, "nonsense put back", body, "not a video")

	key, err := auth.NewAPIKey(e.s.DB, a.id, "k")
	if err != nil {
		t.Fatal(err)
	}
	call := func(tag string) *http.Response {
		req, _ := http.NewRequest("GET", e.url+"/api/watched", nil)
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("If-None-Match", tag)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	res := call("")
	var list []places.Video
	err = json.NewDecoder(res.Body).Decode(&list)
	res.Body.Close()
	if err != nil || len(list) != 150 || list[0].WatchedAt < list[149].WatchedAt {
		t.Errorf("API: %d videos, %v", len(list), err)
	}
	res = call(res.Header.Get("ETag"))
	res.Body.Close()
	if res.StatusCode != http.StatusNotModified {
		t.Errorf("API, unchanged: status %d", res.StatusCode)
	}

	form.Del("watched")
	a.post("/places/"+p.ID, form)
	_, _, body = a.get("/watched")
	has(t, "switched off", body, "150 videos watched", "No place sends")
	_, body = a.post("/watched/clear", nil)
	has(t, "emptied", body, "is empty now")
}

func TestPasswordChangeEndsOtherSessions(t *testing.T) {
	e := newEnv(t)
	a := e.person("a@x.org", true)
	jar, _ := cookiejar.New(nil)
	second := &person{env: e, c: &http.Client{Jar: jar}, id: a.id}
	second.post("/login", url.Values{"email": {"a@x.org"}, "password": {"long enough 1"}})
	if at, _ := a.post("/settings/password", url.Values{"current": {"wrong"}, "new": {"even longer 2"}}); at != "/settings/password" {
		t.Errorf("ended at %s", at)
	}
	if at, _, _ := second.get("/settings"); at != "/settings" {
		t.Error("a wrong password signed the other device out")
	}
	a.post("/settings/password", url.Values{"current": {"long enough 1"}, "new": {"even longer 2"}})
	if at, _, _ := a.get("/settings"); at != "/settings" {
		t.Error("the device that changed the password was signed out")
	}
	if at, _, _ := second.get("/settings"); !strings.HasPrefix(at, "/login") {
		t.Error("the other device is still signed in")
	}
}

var joinLink = regexp.MustCompile(`value="http[^"]*(/join/[^"]+)"`)

// link opens a person's panel and returns the path of the link in it, or "".
func (p *person) link(of string) string {
	p.t.Helper()
	_, _, body := p.get("/settings/people/" + of)
	if m := joinLink.FindStringSubmatch(body); m != nil {
		return m[1]
	}
	return ""
}

func (e *env) idOf(email string) (id string) {
	e.t.Helper()
	if err := e.s.DB.QueryRow(`SELECT id FROM users WHERE email = ?`, email).Scan(&id); err != nil {
		e.t.Fatal(email, err)
	}
	return id
}

func TestInvitation(t *testing.T) {
	e := newEnv(t)
	boss := e.person("boss@example.com", true)
	if _, body := boss.post("/settings/people", url.Values{"email": {"BOSS@example.com"}, "name": {"Typed"}}); !strings.Contains(body, "already registered") || !strings.Contains(body, `value="Typed"`) {
		t.Fatal("a taken address must keep the form as it was typed")
	}
	at, _ := boss.post("/settings/people", url.Values{"email": {"new@example.com"}, "name": {"New"}})
	id := e.idOf("new@example.com")
	if at != "/settings/people?show="+id {
		t.Fatal("after inviting:", at)
	}
	first := boss.link(id)
	boss.post("/settings/people/"+id, url.Values{"do": {"link"}})
	link := boss.link(id)
	if first == "" || link == "" || first == link {
		t.Fatalf("links %q, then %q", first, link)
	}

	guest := e.person("", false)
	if _, status, _ := guest.get(first); status != 404 {
		t.Error("a replaced link still opens:", status)
	}
	if _, body := boss.post(link, url.Values{"password": {"long enough 2"}}); !strings.Contains(body, "This link is for new@example.com") {
		t.Error("somebody who is signed in must not use up the link")
	}
	if _, body := guest.post(link, url.Values{"password": {"short"}}); !strings.Contains(body, "at least 8") {
		t.Error("a short password went through")
	}
	if at, _ := guest.post(link, url.Values{"name": {"Newt"}, "password": {"long enough 2"}}); at != "/" {
		t.Fatal("joining ended at", at)
	}
	if _, _, body := guest.get("/settings"); !strings.Contains(body, "Newt") || strings.Contains(body, "/settings/people") {
		t.Error("a member sees their name, and no admin pages")
	}
	if _, status, _ := e.person("", false).get(link); status != 404 {
		t.Error("the link works twice:", status)
	}
}

func TestLinkForAForgottenPassword(t *testing.T) {
	e := newEnv(t)
	boss, jo := e.person("boss@example.com", true), e.person("jo@example.com", false)
	boss.post("/settings/people/"+jo.id, url.Values{"do": {"link"}})
	link := boss.link(jo.id)
	if at, _, _ := jo.get("/settings"); at != "/settings" {
		t.Fatal("making a link must not sign them out")
	}

	// Neither a locked out person nor an old link gets in.
	boss.post("/settings/people/"+jo.id, url.Values{"do": {"pause"}})
	if _, status, _ := e.person("", false).get(link); status != 404 {
		t.Error("the link of somebody locked out works:", status)
	}
	boss.post("/settings/people/"+jo.id, url.Values{"do": {"resume"}})
	e.s.DB.Exec(`UPDATE signin_links SET expires_at = 1`)
	if _, status, _ := e.person("", false).get(link); status != 404 {
		t.Error("an old link works:", status)
	}

	boss.post("/settings/people/"+jo.id, url.Values{"do": {"link"}})
	link = boss.link(jo.id)
	if at, _ := e.person("", false).post(link, url.Values{"password": {"long enough 3"}}); at != "/" {
		t.Fatal("ended at", at)
	}
	if at, _, _ := jo.get("/settings"); !strings.HasPrefix(at, "/login") {
		t.Error("the old session survived a new password:", at)
	}
}

func TestAdminsCannotLockThemselvesOut(t *testing.T) {
	e := newEnv(t)
	boss, jo := e.person("boss@example.com", true), e.person("jo@example.com", false)
	admins := func() (n int) {
		e.s.DB.QueryRow(`SELECT count(*) FROM users WHERE is_admin = 1 AND disabled = 0`).Scan(&n)
		return n
	}
	for _, do := range []string{"pause", "delete", "save"} {
		boss.post("/settings/people/"+boss.id, url.Values{"do": {do}, "email": {"boss@example.com"}, "role": {"member"}})
	}
	// An admin who never accepted the invitation is no way back in.
	boss.post("/settings/people", url.Values{"email": {"later@example.com"}, "role": {"admin"}})
	if _, body := boss.post("/settings/delete", url.Values{"email": {"boss@example.com"}}); !strings.Contains(body, "only admin") {
		t.Error("the only admin who can sign in was deleted")
	}
	if admins() != 2 {
		t.Fatal("admins:", admins())
	}
	if _, body := boss.post("/settings/ways", url.Values{"way": {"passwords"}}); !strings.Contains(body, "before you switch passwords off") {
		t.Error("passwords went off without another way in")
	}
	if _, status, _ := jo.get("/settings/people/" + boss.id); status != 404 {
		t.Error("a member can open the panel of a person")
	}
	if jo.post("/settings/people/"+jo.id, url.Values{"do": {"save"}, "email": {"jo@example.com"}, "role": {"admin"}}); admins() != 2 {
		t.Error("a member made themselves an admin")
	}
	boss.post("/settings/people/"+jo.id, url.Values{"do": {"save"}, "name": {"Jo"}, "email": {"jo2@example.com"}, "role": {"admin"}})
	if e.idOf("jo2@example.com") != jo.id || admins() != 3 {
		t.Error("name, address and role were not saved")
	}
}

func TestOwnAddressAndDevices(t *testing.T) {
	e := newEnv(t)
	jo := e.person("jo@example.com", false)
	if _, body := jo.post("/settings/profile", url.Values{"name": {"Jo"}, "email": {"new@example.com"}}); !strings.Contains(body, "current password") {
		t.Error("a new address went through without the password")
	}
	if at, _ := jo.post("/settings/profile", url.Values{"name": {"Jo"}, "email": {"jo@example.com"}}); at != "/settings" {
		t.Error("a new name alone needs no password:", at)
	}
	jo.post("/settings/profile", url.Values{"name": {"Jo"}, "email": {"new@example.com"}, "current": {"long enough 1"}})
	if e.idOf("new@example.com") != jo.id {
		t.Error("the address was not changed")
	}
	tab := e.person("", false)
	tab.post("/login", url.Values{"email": {"new@example.com"}, "password": {"long enough 1"}})
	jo.post("/settings/devices", nil)
	if at, _, _ := tab.get("/settings"); !strings.HasPrefix(at, "/login") {
		t.Error("the other browser is still signed in")
	}
	if at, _, _ := jo.get("/settings"); at != "/settings" {
		t.Error("this browser was signed out too")
	}
}

func TestRegistrationSwitch(t *testing.T) {
	e := newEnv(t)
	boss := e.person("boss@example.com", true)
	for _, on := range []string{"1", ""} {
		boss.post("/settings/ways", url.Values{"way": {"registration"}, "on": {on}})
		at, _, _ := e.person("", false).get("/register")
		if (at == "/register") != (on == "1") {
			t.Errorf("switch %q, but /register leads to %s", on, at)
		}
	}
}

// The redirect address is shown before the first save, so it must not change.
func TestProviderAddressStays(t *testing.T) {
	e := newEnv(t)
	boss := e.person("boss@example.com", true)
	callback := regexp.MustCompile(auth.CallbackPath + `\w+`)
	_, _, body := boss.get("/settings/provider")
	before := callback.FindString(body)
	var idp *httptest.Server
	idp = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"issuer":%q,"authorization_endpoint":"%[1]s/a","token_endpoint":"%[1]s/t","jwks_uri":"%[1]s/k"}`, idp.URL)
	}))
	t.Cleanup(idp.Close)
	form := url.Values{"name": {"My ID"}, "issuer": {idp.URL + "/wrong"}, "client": {"c"}, "secret": {"s"}}
	if _, body := boss.post("/settings/provider", form); !strings.Contains(body, `value="My ID"`) {
		t.Error("a wrong issuer must keep the form as it was typed")
	}
	form.Set("issuer", idp.URL)
	if at, body := boss.post("/settings/provider", form); at != "/settings/people" || !strings.Contains(body, "My ID") {
		t.Fatal("saving ended at", at)
	}
	if _, _, body = boss.get("/settings/provider"); before == "" || callback.FindString(body) != before {
		t.Errorf("redirect address was %q, is %q", before, callback.FindString(body))
	}
}

func TestSmallHelpers(t *testing.T) {
	for in, want := range map[string]string{"/places?x=1": "/places?x=1", "//evil.example": "/", "/\\evil.example": "/", "https://evil.example": "/", "/\t/evil.example": "/", "": "/"} {
		if got := localPath(in); got != want {
			t.Errorf("localPath(%q) = %q", in, got)
		}
	}
	for in, want := range map[string]string{"Two Minute Maps": "TM", "3Blue1Brown": "3", "  ": "?", "Ärger & Öl": "ÄÖ", "It's Fine": "IF"} {
		if got := monogram(in); got != want {
			t.Errorf("monogram(%q) = %q, want %q", in, got, want)
		}
	}
	if a, b, c := count(1, "entry"), count(2, "entry"), count(2, "day"); a != "1 entry" || b != "2 entries" || c != "2 days" {
		t.Error(a, b, c)
	}
}

func TestFindAndAdd(t *testing.T) {
	e := newEnv(t)
	a := e.person("a@x.org", true)
	a.follow(id("a"), id("b"))

	// The rows a search hides are still there, for the next words typed.
	_, _, body := a.get("/?q=aa")
	has(t, "search", body, `data-t="Channel aa ">`, `data-t="Channel bb " hidden>`, `id="none" hidden>`)
	_, _, body = a.get("/?q=no+such")
	has(t, "nothing found", body, `id="none"><p>You follow no channel`, "search_query=no%20such")
	_, _, body = a.get("/?show=behind&q=aa")
	has(t, "nothing on this tab", body, "Look in the whole list")

	// A link that leads nowhere stays in the field.
	for q, why := range map[string]string{"@nobody": "YouTube knows no channel at that address.", "https://www.youtube.com/playlist?list=PL1": "That does not lead to a channel"} {
		_, body = a.post("/channels", url.Values{"q": {q}})
		has(t, q, body, "That did not work", why, `value="`+q+`" placeholder`)
	}
	if at, _, _ := a.get("/channels"); at != "/" {
		t.Errorf("reloading after adding ends at %s", at)
	}
	a.want("after bad links", id("a"), id("b"))
}

func TestFileNobodyImported(t *testing.T) {
	e := newEnv(t)
	a := e.person("a@x.org", true)
	at, _ := a.send("/files", "np.json", newPipe(id("a"), id("b")))
	a.post(at, url.Values{"do": {"apply"}, "on": {"0", "1"}, "remember": {"1"}})
	ps, _ := e.s.Store.Places(a.id)
	a.follow(id("c"))
	a.get("/files/newpipe?place=" + ps[0].ID)
	at, body := a.send("/files", "np.json", newPipe(id("a"), id("b")))
	has(t, "review", body, "NewPipe does not have 1 channel<", "If you did not import that file", `name="on" value="0"><`)
	a.post(at, url.Values{"do": {"apply"}})
	a.want("nothing ticked", id("a"), id("b"), id("c"))
	_, _, body = a.get("/")
	has(t, "missing again", body, "1 behind")
}

func TestFirstSyncHeadline(t *testing.T) {
	e := newEnv(t)
	a := e.person("a@x.org", true)
	k, _ := places.KindOf("tubeshelf")
	if err := e.s.Store.Add(&relay.Place{UserID: a.id, Kind: k, Name: "TubeShelf", Config: places.Config{URL: "http://127.0.0.1:1"}}); err != nil {
		t.Fatal(err)
	}
	_, _, body := a.get("/")
	has(t, "before the first sync", body, "Getting your channels", "reading them from TubeShelf")

	// A wrong address keeps the key that was typed; a refused key goes.
	_, body = a.post("/connect/tubeshelf", url.Values{"url": {"127.0.0.1:1"}, "key": {"typed-key"}})
	has(t, "wrong address", body, "not running at that address", `value="typed-key"`)
}

// Guesses sent at the same moment count like guesses one after another.
func TestGuessingIsSlow(t *testing.T) {
	e := newEnv(t)
	jo := e.person("jo@example.com", false)
	try := func(pw string) string {
		_, body := e.person("", false).post("/login", url.Values{"email": {"jo@example.com"}, "password": {pw}})
		return body
	}
	for range 2 * limiterMax { // signing in does not count
		if strings.Contains(try("long enough 1"), "Too many") {
			t.Fatal("right passwords were counted")
		}
	}
	var checked atomic.Int32
	var wg sync.WaitGroup
	for range 5 * limiterMax {
		wg.Go(func() {
			if strings.Contains(try("wrong one"), "Wrong email") {
				checked.Add(1)
			}
		})
	}
	wg.Wait()
	if n := checked.Load(); n != limiterMax {
		t.Errorf("%d guesses were checked, want %d", n, limiterMax)
	}
	// Nor can a borrowed browser guess the password in the settings.
	for range limiterMax {
		jo.post("/settings/password", url.Values{"current": {"wrong one"}, "new": {"another one 2"}})
	}
	if _, body := jo.post("/settings/password", url.Values{"current": {"long enough 1"}, "new": {"another one 2"}}); !strings.Contains(body, "Too many") {
		t.Error("the settings allow any number of guesses")
	}
}

func TestClientIP(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	for _, c := range []struct {
		trust              bool
		remote, xff, wants string
	}{
		{false, "192.0.2.1:99", "198.51.100.7", "192.0.2.1"},
		{true, "192.0.2.1:99", "203.0.113.5, 198.51.100.7", "198.51.100.7"},
		{true, "192.0.2.1:99", "", "192.0.2.1"},
		{false, "[2001:db8:1:2:3:4:5:6]:99", "", "2001:db8:1:2::/64"},
		{false, "[::ffff:192.0.2.1]:99", "", "::ffff:192.0.2.1"},
	} {
		r.RemoteAddr = c.remote
		r.Header.Set("X-Forwarded-For", c.xff)
		if got := (&Server{TrustProxy: c.trust}).clientIP(r); got != c.wants {
			t.Errorf("%+v: %s", c, got)
		}
	}
}

func TestFormsHaveALimit(t *testing.T) {
	e := newEnv(t)
	e.person("jo@example.com", false)
	at, _ := e.person("", false).post("/login", url.Values{"pad": {strings.Repeat("x", maxForm)}, "email": {"jo@example.com"}, "password": {"long enough 1"}})
	if !strings.HasPrefix(at, "/login") {
		t.Error("a huge form was read:", at)
	}
}

// Somebody's own word for an address is not enough for single sign-on; an
// admin can confirm it.
func TestVouchForAnAddress(t *testing.T) {
	e := newEnv(t)
	boss, jo := e.person("boss@example.com", true), e.person("jo@example.com", false)
	unproven := func(id string) (yes bool) {
		e.s.DB.QueryRow(`SELECT email_unproven FROM users WHERE id = ?`, id).Scan(&yes)
		return yes
	}
	if unproven(jo.id) {
		t.Error("an address an admin gave counts as unproven")
	}
	jo.post("/settings/profile", url.Values{"name": {""}, "email": {"new@example.com"}, "current": {"long enough 1"}})
	boss.post("/settings/ways", url.Values{"way": {"registration"}, "on": {"1"}})
	e.person("", false).post("/register", url.Values{"email": {"reg@example.com"}, "password": {"long enough 1"}})
	if !unproven(jo.id) || !unproven(e.idOf("reg@example.com")) {
		t.Error("an address somebody typed themselves counts as proven")
	}
	page, tick := "/settings/people/"+jo.id, `name="vouch"`
	if _, _, body := boss.get(page); strings.Contains(body, tick) {
		t.Error("asks about single sign-on where there is none")
	}
	if err := auth.SaveProvider(e.s.DB, e.s.Secret, auth.Provider{Name: "ID", Issuer: "https://id.example.com", ClientID: "c", Enabled: true}, "s"); err != nil {
		t.Fatal(err)
	}
	_, _, body := boss.get(page)
	has(t, "person", body, tick)
	form := url.Values{"do": {"save"}, "name": {"Jo"}, "email": {"new@example.com"}, "role": {"member"}}
	if boss.post(page, form); !unproven(jo.id) {
		t.Error("saving a name vouched for the address")
	}
	form.Set("vouch", "1")
	if boss.post(page, form); unproven(jo.id) {
		t.Error("the tick was not saved")
	}
}

func TestFilesArePrivate(t *testing.T) {
	path := t.TempDir() + "/relay.db"
	os.WriteFile(path, nil, 0o644) // as older versions made it
	d, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for _, side := range []string{"", "-wal"} {
		if st, err := os.Stat(path + side); err != nil || st.Mode().Perm() != 0o600 {
			t.Errorf("relay.db%s: %v, %v", side, st.Mode(), err)
		}
	}
}
