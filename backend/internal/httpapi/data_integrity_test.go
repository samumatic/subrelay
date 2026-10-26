package httpapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"github.com/samumatic/subrelay/backend/internal/model"
	"github.com/samumatic/subrelay/backend/internal/store"
	"github.com/samumatic/subrelay/backend/internal/store/memory"
	sqlitestore "github.com/samumatic/subrelay/backend/internal/store/sqlite"
)

func TestPlanInvidiousPushKeepsIDCase(t *testing.T) {
	local := []model.Subscription{
		{ChannelID: "UCaBcDeFgHiJkLmNoPqRsTuV"},
		{ChannelID: "UCsameSameSameSameSameSa"},
		{ChannelID: "@handle"},
	}
	remote := []model.Subscription{
		{ChannelID: "UCSAMESAMESAMESAMESAMESA"},
		{ChannelID: "UCRemoteOnlyRemoteOnlyRe"},
	}
	subscribe, unsubscribe, skipped := planInvidiousPush(local, remote, true)
	if !reflect.DeepEqual(subscribe, []string{"UCaBcDeFgHiJkLmNoPqRsTuV"}) {
		t.Errorf("subscribe = %v, want original-case id", subscribe)
	}
	if !reflect.DeepEqual(unsubscribe, []string{"UCRemoteOnlyRemoteOnlyRe"}) {
		t.Errorf("unsubscribe = %v, want original-case id", unsubscribe)
	}
	if skipped != 1 {
		t.Errorf("skipped = %d, want 1", skipped)
	}
	if _, unsub, _ := planInvidiousPush(local, remote, false); len(unsub) != 0 {
		t.Errorf("no unsubscribes expected without prune, got %v", unsub)
	}
}

func TestMergeImportedSubscriptionsAvoidsIDCollisions(t *testing.T) {
	ctx := context.Background()
	db, err := sqlitestore.New(filepath.Join(t.TempDir(), "subs.sqlite"))
	if err != nil {
		t.Fatal(err)
	}

	// NewPipe ids are deterministic, so a second import reuses them.
	importFor := func(channelID string) []model.Subscription {
		return []model.Subscription{{ID: "newpipe:1:1", Title: "A", ChannelID: channelID, Source: "newpipe"}}
	}
	first, _ := mergeImportedSubscriptions(nil, importFor("UCaaaaaaaaaaaaaaaaaaaaaa"))
	if err := db.SaveSubscriptions(ctx, first); err != nil {
		t.Fatal(err)
	}
	second, skipped := mergeImportedSubscriptions(first, importFor("UCbbbbbbbbbbbbbbbbbbbbbb"))
	if skipped != 0 || len(second) != 2 {
		t.Fatalf("unexpected merge: skipped=%d len=%d", skipped, len(second))
	}
	if second[0].ID == second[1].ID {
		t.Fatalf("duplicate id %q after merge", second[0].ID)
	}
	if err := db.SaveSubscriptions(ctx, second); err != nil {
		t.Fatalf("second import must not collide on the primary key: %v", err)
	}
}

func TestUniqueSubscriptionIDs(t *testing.T) {
	subs := uniqueSubscriptionIDs([]model.Subscription{{ID: "x"}, {ID: "x"}, {ID: ""}})
	seen := map[string]bool{}
	for _, sub := range subs {
		if sub.ID == "" || seen[sub.ID] {
			t.Fatalf("ids not unique: %+v", subs)
		}
		seen[sub.ID] = true
	}
	if subs[0].ID != "x" {
		t.Errorf("first id should be kept, got %q", subs[0].ID)
	}
}

func TestConcurrentSubscriptionCreatesKeepEveryWrite(t *testing.T) {
	s := &Server{store: memory.New(), schedulerStatus: map[string]syncRunStatus{}}
	const n = 40
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			body := fmt.Sprintf(`{"channelId":"UC%022d","title":"c%d"}`, i, i)
			rec := httptest.NewRecorder()
			s.createSubscription(rec, httptest.NewRequest(http.MethodPost, "/api/subscriptions", bytes.NewBufferString(body)))
			if rec.Code != http.StatusCreated {
				t.Errorf("create %d: status %d", i, rec.Code)
			}
		}(i)
	}
	wg.Wait()

	subs, err := s.store.ListSubscriptions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(subs) != n {
		t.Fatalf("got %d subscriptions, want %d (lost writes)", len(subs), n)
	}
}

func useDefaultTubeShelfClient(t *testing.T) {
	t.Helper()
	previous := tubeShelfHTTPClient
	tubeShelfHTTPClient = http.DefaultClient
	t.Cleanup(func() { tubeShelfHTTPClient = previous })
}

func tubeShelfFake(t *testing.T, body string) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server.URL + "/subscriptions"
}

func versionCount(t *testing.T, st store.Store) int {
	t.Helper()
	versions, err := st.ListSubscriptionVersions(context.Background(), 1000)
	if err != nil {
		t.Fatal(err)
	}
	return len(versions)
}

func TestPullTubeShelfReplaceWithEmptyRemoteIsRefused(t *testing.T) {
	useDefaultTubeShelfClient(t)
	ctx := context.Background()
	s := &Server{store: memory.New(), schedulerStatus: map[string]syncRunStatus{}}
	if err := s.store.SaveSubscriptions(ctx, []model.Subscription{{ID: "a", ChannelID: "UCaaaaaaaaaaaaaaaaaaaaaa", Title: "A"}}); err != nil {
		t.Fatal(err)
	}
	before := versionCount(t, s.store)

	_, err := s.pullTubeShelf(ctx, tubeShelfFake(t, `[]`), "", true)
	var upstream upstreamError
	if !errors.As(err, &upstream) {
		t.Fatalf("expected upstream error, got %v", err)
	}
	subs, _ := s.store.ListSubscriptions(ctx)
	if len(subs) != 1 || versionCount(t, s.store) != before {
		t.Errorf("local list must be untouched: subs=%d versions=%d->%d", len(subs), before, versionCount(t, s.store))
	}
}

func TestPullTubeShelfNoopSkipsSnapshot(t *testing.T) {
	useDefaultTubeShelfClient(t)
	ctx := context.Background()
	s := &Server{store: memory.New(), schedulerStatus: map[string]syncRunStatus{}}
	endpoint := tubeShelfFake(t, `[{"channelId":"UCaaaaaaaaaaaaaaaaaaaaaa","title":"A"}]`)

	if _, err := s.pullTubeShelf(ctx, endpoint, "", false); err != nil {
		t.Fatal(err)
	}
	after := versionCount(t, s.store)
	if _, err := s.pullTubeShelf(ctx, endpoint, "", false); err != nil {
		t.Fatal(err)
	}
	if got := versionCount(t, s.store); got != after {
		t.Errorf("no-op pull wrote a snapshot: versions %d -> %d", after, got)
	}
}

type failingListStore struct{ store.Store }

func (failingListStore) ListSubscriptions(context.Context) ([]model.Subscription, error) {
	return nil, errors.New("disk on fire")
}

func TestPullTubeShelfLocalFailureIsNotUpstream(t *testing.T) {
	useDefaultTubeShelfClient(t)
	s := &Server{store: failingListStore{memory.New()}, schedulerStatus: map[string]syncRunStatus{}}
	endpoint := tubeShelfFake(t, `[{"channelId":"UCaaaaaaaaaaaaaaaaaaaaaa","title":"A"}]`)

	_, err := s.pullTubeShelf(context.Background(), endpoint, "", false)
	if err == nil {
		t.Fatal("expected error")
	}
	var upstream upstreamError
	if errors.As(err, &upstream) {
		t.Errorf("local load failure must not be an upstream (502) error: %v", err)
	}

	// An unreachable remote is upstream.
	_, err = s.pullTubeShelf(context.Background(), "http://127.0.0.1:1/subscriptions", "", false)
	if !errors.As(err, &upstream) {
		t.Errorf("fetch failure should be upstream, got %v", err)
	}
}
