package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/samumatic/subrelay/backend/internal/store/memory"
	sqlitestore "github.com/samumatic/subrelay/backend/internal/store/sqlite"
)

func TestNormalizeVideoID(t *testing.T) {
	cases := map[string]string{
		"dQw4w9WgXcQ": "dQw4w9WgXcQ",
		"https://www.youtube.com/watch?v=dQw4w9WgXcQ": "dQw4w9WgXcQ",
		"youtube.com/watch?v=dQw4w9WgXcQ&t=42":        "dQw4w9WgXcQ",
		"https://youtu.be/dQw4w9WgXcQ":                "dQw4w9WgXcQ",
		"https://www.youtube.com/shorts/dQw4w9WgXcQ":  "dQw4w9WgXcQ",
		"https://www.youtube.com/embed/dQw4w9WgXcQ":   "dQw4w9WgXcQ",
		"https://www.youtube.com/live/dQw4w9WgXcQ":    "dQw4w9WgXcQ",
		"too-short": "",
		"https://www.youtube.com/channel/UCaaaaaaaaaaaaaaaaaaaaaa": "",
		"": "",
	}
	for input, want := range cases {
		if got := normalizeVideoID(input); got != want {
			t.Errorf("normalizeVideoID(%q) = %q, want %q", input, got, want)
		}
	}
}
func TestTubeShelfBaseURL(t *testing.T) {
	cases := map[string]string{
		"https://ts.example":                              "https://ts.example",
		"https://ts.example/":                             "https://ts.example",
		"https://ts.example/api/subscription-lists":       "https://ts.example",
		"https://example.com/tubeshelf/api/subscriptions": "https://example.com/tubeshelf",
		"http://tubeshelf:3000/api":                       "http://tubeshelf:3000",
	}
	for input, want := range cases {
		if got := tubeShelfBaseURL(input); got != want {
			t.Errorf("tubeShelfBaseURL(%q) = %q, want %q", input, got, want)
		}
	}
}
func TestTubeShelfSyncWatchedDefaultsOn(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	auth := &apiAuthenticator{db: db}
	for _, stmt := range []string{
		`CREATE TABLE subrelay_user_connector_settings (userId TEXT, connectorId TEXT, enabled INTEGER, config TEXT, updatedAt TEXT)`,
		`INSERT INTO subrelay_user_connector_settings VALUES ('legacy', 'tubeshelf', 1, '{"endpoint":"https://a.example"}', '')`,
		`INSERT INTO subrelay_user_connector_settings VALUES ('off', 'tubeshelf', 1, '{"endpoint":"https://b.example","syncWatched":false}', '')`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	if cfg, _ := auth.tubeShelfUserConfigFor(ctx, "legacy", "https://a.example"); !cfg.SyncWatched {
		t.Error("configs saved before watched sync existed should default to syncing")
	}
	if cfg, _ := auth.tubeShelfUserConfigFor(ctx, "off", "https://b.example"); cfg.SyncWatched {
		t.Error("syncWatched=false must be respected")
	}
	targets, _ := auth.listEnabledTubeShelfEndpoints(ctx)
	for _, target := range targets {
		if target.Endpoint == "https://b.example" && target.SyncWatched {
			t.Error("scheduler target should carry syncWatched=false")
		}
	}
}

func TestParseWatchedVideoIDs(t *testing.T) {
	payload := []byte(`{"videoIds": [
		"dQw4w9WgXcQ",
		{"videoId": "aaaaaaaaaaa", "watchedAt": "2026-09-01T10:00:00Z", "title": "ignored"},
		{"id": "https://youtu.be/bbbbbbbbbbb", "timeWatched": 1756720800000},
		"aaaaaaaaaaa",
		{"url": "https://example.com/not-a-video"},
		42
	]}`)
	ids, ignored, err := parseWatchedVideoIDs(payload)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"dQw4w9WgXcQ", "aaaaaaaaaaa", "bbbbbbbbbbb"}; !reflect.DeepEqual(ids, want) {
		t.Errorf("ids = %v, want %v", ids, want)
	}
	if ignored != 2 {
		t.Errorf("ignored = %d, want 2", ignored)
	}

	// Older shapes still parse (version skew between apps).
	for _, body := range []string{`["dQw4w9WgXcQ"]`, `{"watched": [{"videoId": "dQw4w9WgXcQ"}]}`, `{"watchedVideos": ["dQw4w9WgXcQ"]}`} {
		if ids, _, err := parseWatchedVideoIDs([]byte(body)); err != nil || len(ids) != 1 {
			t.Errorf("%s: ids=%v err=%v", body, ids, err)
		}
	}
	if _, _, err := parseWatchedVideoIDs([]byte(`{"nope": []}`)); err == nil {
		t.Error("an object without a watched list should be rejected")
	}
}

func TestSQLiteWatchedIDsAndLegacyMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "subrelay.sqlite")

	// A database from the short-lived timestamped schema.
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`CREATE TABLE subrelay_watched_videos (video_id TEXT PRIMARY KEY, watched_at TEXT NOT NULL, title TEXT NOT NULL DEFAULT '', channel_id TEXT NOT NULL DEFAULT '', source TEXT NOT NULL DEFAULT '')`,
		`INSERT INTO subrelay_watched_videos VALUES ('legacylegac', '2026-01-01T00:00:00Z', 'T', 'UC', 'tubeshelf')`,
	} {
		if _, err := legacy.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	legacy.Close()

	store, err := sqlitestore.New(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	ids, err := store.ListWatchedVideoIDs(ctx)
	if err != nil || !reflect.DeepEqual(ids, []string{"legacylegac"}) {
		t.Fatalf("migrated ids = %v, err %v", ids, err)
	}

	added, err := store.AddWatchedVideoIDs(ctx, []string{"legacylegac", "bbbbbbbbbbb", "aaaaaaaaaaa", "aaaaaaaaaaa"}, "api")
	if err != nil || added != 2 {
		t.Fatalf("added=%d err=%v (duplicates and known ids must not count)", added, err)
	}
	ids, _ = store.ListWatchedVideoIDs(ctx)
	if want := []string{"aaaaaaaaaaa", "bbbbbbbbbbb", "legacylegac"}; !reflect.DeepEqual(ids, want) {
		t.Errorf("ids = %v, want sorted %v", ids, want)
	}

	// Re-opening doesn't redo the migration.
	if _, err := sqlitestore.New(path); err != nil {
		t.Fatalf("reopen: %v", err)
	}
}

// fakeTubeShelf serves /api/watched from an in-memory set. failures holds
// status codes to answer with (in order) before behaving normally.
type fakeTubeShelf struct {
	mu        sync.Mutex
	watched   map[string]struct{}
	failures  []int
	puts      [][]string
	authSeen  []string
	failPutAt int // fail the Nth PUT (1-based) once with 500; 0 = never
}

func (f *fakeTubeShelf) ids() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, 0, len(f.watched))
	for id := range f.watched {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func (f *fakeTubeShelf) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.authSeen = append(f.authSeen, r.Header.Get("Authorization"))
	if r.URL.Path != "/api/watched" {
		http.NotFound(w, r)
		return
	}
	if len(f.failures) > 0 {
		code := f.failures[0]
		f.failures = f.failures[1:]
		w.WriteHeader(code)
		return
	}
	switch r.Method {
	case http.MethodGet:
		ids := make([]string, 0, len(f.watched))
		for id := range f.watched {
			ids = append(ids, id)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"count": len(ids), "videoIds": ids})
	case http.MethodPut:
		var body struct {
			VideoIDs []string `json:"videoIds"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.puts = append(f.puts, body.VideoIDs)
		if f.failPutAt == len(f.puts) {
			f.failPutAt = 0
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		added := 0
		for _, id := range body.VideoIDs {
			if _, ok := f.watched[id]; !ok {
				f.watched[id] = struct{}{}
				added++
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"added": added})
	}
}

func newWatchedTestServer(t *testing.T, fake *fakeTubeShelf) (*Server, string) {
	t.Helper()
	previousDelay := watchedRetryBaseDelay
	watchedRetryBaseDelay = time.Millisecond
	t.Cleanup(func() { watchedRetryBaseDelay = previousDelay })

	httpServer := httptest.NewServer(fake)
	t.Cleanup(httpServer.Close)
	return &Server{store: memory.New(), schedulerStatus: map[string]syncRunStatus{}}, httpServer.URL
}

func watchedIDs(n int, prefix string) []string {
	out := make([]string, n)
	for i := range out {
		// 11 chars: prefix + zero-padded counter.
		out[i] = (prefix + "0000000000")[:11-len(itoa(i))] + itoa(i)
	}
	return out
}

func TestSyncTubeShelfWatchedTwoWay(t *testing.T) {
	fake := &fakeTubeShelf{watched: map[string]struct{}{"remoteonly1": {}, "shared00001": {}}}
	s, url := newWatchedTestServer(t, fake)
	ctx := context.Background()
	if _, err := s.store.AddWatchedVideoIDs(ctx, []string{"shared00001", "localonly01"}, "api"); err != nil {
		t.Fatal(err)
	}

	summary, err := s.syncTubeShelfWatchedIfEnabled(ctx, url, tubeShelfUserConfig{APIKey: "tsk_test", SyncWatched: true})
	if err != nil {
		t.Fatal(err)
	}
	if *summary != (tubeShelfWatchedSummary{Remote: 2, PulledNew: 1, Pushed: 1, PushedNew: 1, Total: 3}) {
		t.Errorf("summary = %+v", *summary)
	}
	want := []string{"localonly01", "remoteonly1", "shared00001"}
	if got := fake.ids(); !reflect.DeepEqual(got, want) {
		t.Errorf("tubeshelf = %v, want %v", got, want)
	}
	if got, _ := s.store.ListWatchedVideoIDs(ctx); !reflect.DeepEqual(got, want) {
		t.Errorf("subrelay = %v, want %v", got, want)
	}
	if len(fake.puts) != 1 || !reflect.DeepEqual(fake.puts[0], []string{"localonly01"}) {
		t.Errorf("should push only what TubeShelf lacks, pushed %v", fake.puts)
	}
	for _, auth := range fake.authSeen {
		if auth != "Bearer tsk_test" {
			t.Errorf("request without the API key: %q", auth)
		}
	}

	// A second run finds nothing to do.
	fake.puts = nil
	summary, err = s.syncTubeShelfWatchedIfEnabled(ctx, url, tubeShelfUserConfig{APIKey: "tsk_test", SyncWatched: true})
	if err != nil || summary.PulledNew != 0 || summary.Pushed != 0 || len(fake.puts) != 0 {
		t.Errorf("idempotent rerun: %+v, err %v, puts %v", *summary, err, fake.puts)
	}
	if status := s.lastWatchedSync.Load(); status == nil || status.Status != "ok" {
		t.Errorf("status = %+v", status)
	}
}

func TestSyncTubeShelfWatchedRetriesTransientFailures(t *testing.T) {
	fake := &fakeTubeShelf{watched: map[string]struct{}{"remoteonly1": {}}, failures: []int{503, 502}}
	s, url := newWatchedTestServer(t, fake)

	summary, err := s.syncTubeShelfWatchedIfEnabled(context.Background(), url, tubeShelfUserConfig{SyncWatched: true})
	if err != nil {
		t.Fatalf("two transient failures should be retried away: %v", err)
	}
	if summary.PulledNew != 1 {
		t.Errorf("summary = %+v", *summary)
	}
}

func TestSyncTubeShelfWatchedDoesNotRetryAuthErrors(t *testing.T) {
	fake := &fakeTubeShelf{watched: map[string]struct{}{}, failures: []int{401, 401, 401}}
	s, url := newWatchedTestServer(t, fake)

	_, err := s.syncTubeShelfWatchedIfEnabled(context.Background(), url, tubeShelfUserConfig{APIKey: "tsk_bad", SyncWatched: true})
	if err == nil {
		t.Fatal("expected an auth error")
	}
	if len(fake.authSeen) != 1 {
		t.Errorf("a 401 must not be retried, saw %d requests", len(fake.authSeen))
	}
	if status := s.lastWatchedSync.Load(); status == nil || status.Status != "error" {
		t.Errorf("status = %+v", status)
	}
}

func TestSyncTubeShelfWatchedChunksAndRetriesAFailedChunk(t *testing.T) {
	// The second chunk's first attempt fails with a 500; the retry lands it.
	fake := &fakeTubeShelf{watched: map[string]struct{}{}, failPutAt: 2}
	s, url := newWatchedTestServer(t, fake)
	ctx := context.Background()
	if _, err := s.store.AddWatchedVideoIDs(ctx, watchedIDs(2500, "vid"), "api"); err != nil {
		t.Fatal(err)
	}

	summary, err := s.syncTubeShelfWatchedIfEnabled(ctx, url, tubeShelfUserConfig{SyncWatched: true})
	if err != nil {
		t.Fatal(err)
	}
	if summary.Pushed != 2500 || summary.PushedNew != 2500 || len(fake.ids()) != 2500 {
		t.Errorf("summary=%+v tubeshelf=%d, want all 2500 sent and stored", *summary, len(fake.ids()))
	}
	if len(fake.puts) != 4 { // chunk 1, chunk 2 (500), chunk 2 retry, chunk 3
		t.Errorf("puts = %d, want 4", len(fake.puts))
	}
	for _, put := range fake.puts {
		if len(put) > watchedPushChunkSize {
			t.Errorf("chunk of %d exceeds %d", len(put), watchedPushChunkSize)
		}
	}
}

func TestSyncTubeShelfWatchedResumesAfterPartialFailure(t *testing.T) {
	fake := &fakeTubeShelf{watched: map[string]struct{}{}}
	s, url := newWatchedTestServer(t, fake)
	ctx := context.Background()
	local := watchedIDs(2500, "vid")
	if _, err := s.store.AddWatchedVideoIDs(ctx, local, "api"); err != nil {
		t.Fatal(err)
	}

	// Let the GET and first chunk through, then fail every retry of chunk 2.
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fake.mu.Lock()
		puts := len(fake.puts)
		fake.mu.Unlock()
		if r.Method == http.MethodPut && puts >= 1 {
			fake.mu.Lock()
			fake.puts = append(fake.puts, nil)
			fake.mu.Unlock()
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		fake.ServeHTTP(w, r)
	})
	broken := httptest.NewServer(handler)
	defer broken.Close()

	summary, err := s.syncTubeShelfWatchedIfEnabled(ctx, broken.URL, tubeShelfUserConfig{SyncWatched: true})
	if err == nil {
		t.Fatal("expected the persistent failure to surface")
	}
	if summary.Pushed != watchedPushChunkSize || len(fake.ids()) != watchedPushChunkSize {
		t.Errorf("first chunk should have landed: pushed=%d tubeshelf=%d", summary.Pushed, len(fake.ids()))
	}

	// Next run (TubeShelf healthy again) sends only what's still missing.
	fake.puts = nil
	summary, err = s.syncTubeShelfWatchedIfEnabled(ctx, url, tubeShelfUserConfig{SyncWatched: true})
	if err != nil {
		t.Fatal(err)
	}
	if summary.Pushed != 1500 || len(fake.ids()) != 2500 {
		t.Errorf("resume: pushed=%d tubeshelf=%d, want 1500 and 2500", summary.Pushed, len(fake.ids()))
	}
}

func TestSyncTubeShelfWatchedDisabled(t *testing.T) {
	s := &Server{store: memory.New()}
	summary, err := s.syncTubeShelfWatchedIfEnabled(context.Background(), "http://unused.invalid", tubeShelfUserConfig{SyncWatched: false})
	if summary != nil || err != nil || s.lastWatchedSync.Load() != nil {
		t.Errorf("disabled sync must do nothing: %v %v", summary, err)
	}
}
