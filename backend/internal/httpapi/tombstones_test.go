package httpapi

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/samumatic/subrelay/backend/internal/model"
	"github.com/samumatic/subrelay/backend/internal/store"
	"github.com/samumatic/subrelay/backend/internal/store/memory"
	sqlitestore "github.com/samumatic/subrelay/backend/internal/store/sqlite"
)

const (
	chanA = "UCaaaaaaaaaaaaaaaaaaaaaa"
	chanB = "UCbbbbbbbbbbbbbbbbbbbbbb"
)

func tombstoneTestStores(t *testing.T) map[string]store.Store {
	t.Helper()
	sq, err := sqlitestore.New(filepath.Join(t.TempDir(), "subs.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	return map[string]store.Store{"memory": memory.New(), "sqlite": sq}
}

func listSubs(t *testing.T, st store.Store) map[string]model.Subscription {
	t.Helper()
	subs, err := st.ListSubscriptions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]model.Subscription{}
	for _, sub := range subs {
		out[sub.ChannelID] = sub
	}
	return out
}

func TestDeletedChannelIsNotReAddedByAdditivePull(t *testing.T) {
	useDefaultTubeShelfClient(t)
	ctx := context.Background()
	for name, st := range tombstoneTestStores(t) {
		t.Run(name, func(t *testing.T) {
			s := &Server{store: st, schedulerStatus: map[string]syncRunStatus{}}
			endpoint := tubeShelfFake(t, `[{"channelId":"`+chanA+`","title":"A"},{"channelId":"`+chanB+`","title":"B"}]`)
			if _, err := s.pullTubeShelf(ctx, endpoint, "", false); err != nil {
				t.Fatal(err)
			}
			id := listSubs(t, st)[chanA].ID

			rec := httptest.NewRecorder()
			s.deleteSubscription(rec, httptest.NewRequest(http.MethodDelete, "/api/subscriptions/"+id, nil), id)
			if rec.Code != http.StatusOK {
				t.Fatalf("delete: %d", rec.Code)
			}

			if _, err := s.pullTubeShelf(ctx, endpoint, "", false); err != nil {
				t.Fatal(err)
			}
			subs := listSubs(t, st)
			if _, back := subs[chanA]; back {
				t.Error("deleted channel was re-added by additive pull")
			}
			if _, ok := subs[chanB]; !ok {
				t.Error("other channel lost")
			}
		})
	}
}

func TestGroupRemovalIsNotUndoneByAdditivePull(t *testing.T) {
	useDefaultTubeShelfClient(t)
	ctx := context.Background()
	for name, st := range tombstoneTestStores(t) {
		t.Run(name, func(t *testing.T) {
			s := &Server{store: st, schedulerStatus: map[string]syncRunStatus{}}
			body := `{"lists":[{"id":"l1","name":"Music","subscriptions":[{"channelId":"` + chanA + `","title":"A"}]},` +
				`{"id":"l2","name":"News","subscriptions":[{"channelId":"` + chanA + `","title":"A"}]}]}`
			endpoint := tubeShelfFake(t, body)
			if _, err := s.pullTubeShelf(ctx, endpoint, "", false); err != nil {
				t.Fatal(err)
			}
			sub := listSubs(t, st)[chanA]
			if len(sub.Groups) != 2 {
				t.Fatalf("setup groups = %v", sub.Groups)
			}

			// Case-insensitive: user removes "music" while TubeShelf says "Music".
			req := httptest.NewRequest(http.MethodPost, "/api/subscriptions/groups",
				bytes.NewBufferString(`{"action":"remove","group":"music","ids":["`+sub.ID+`"]}`))
			rec := httptest.NewRecorder()
			s.applySubscriptionGroupAction(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("remove: %d %s", rec.Code, rec.Body.String())
			}

			if _, err := s.pullTubeShelf(ctx, endpoint, "", false); err != nil {
				t.Fatal(err)
			}
			groups := listSubs(t, st)[chanA].Groups
			if hasGroup(groups, "Music") || !hasGroup(groups, "News") {
				t.Errorf("groups after pull = %v, want only News", groups)
			}

			// Explicit re-add of the group clears the tombstone.
			req = httptest.NewRequest(http.MethodPost, "/api/subscriptions/groups",
				bytes.NewBufferString(`{"action":"add","group":"Music","ids":["`+sub.ID+`"]}`))
			s.applySubscriptionGroupAction(httptest.NewRecorder(), req)
			if tombs, _ := st.ListTombstones(ctx); len(tombs) != 0 {
				t.Errorf("tombstones left after group add: %v", tombs)
			}
			if _, err := s.pullTubeShelf(ctx, endpoint, "", false); err != nil {
				t.Fatal(err)
			}
			if !hasGroup(listSubs(t, st)[chanA].Groups, "Music") {
				t.Error("explicit group add did not stick")
			}
		})
	}
}

func TestManualCreateClearsTombstone(t *testing.T) {
	useDefaultTubeShelfClient(t)
	ctx := context.Background()
	for name, st := range tombstoneTestStores(t) {
		t.Run(name, func(t *testing.T) {
			s := &Server{store: st, schedulerStatus: map[string]syncRunStatus{}}
			endpoint := tubeShelfFake(t, `[{"channelId":"`+chanA+`","title":"A"}]`)
			if _, err := s.pullTubeShelf(ctx, endpoint, "", false); err != nil {
				t.Fatal(err)
			}
			id := listSubs(t, st)[chanA].ID
			s.deleteSubscription(httptest.NewRecorder(), httptest.NewRequest(http.MethodDelete, "/", nil), id)

			rec := httptest.NewRecorder()
			s.createSubscription(rec, httptest.NewRequest(http.MethodPost, "/api/subscriptions",
				bytes.NewBufferString(`{"channelId":"`+chanA+`","title":"A"}`)))
			if rec.Code != http.StatusCreated {
				t.Fatalf("create: %d", rec.Code)
			}
			if tombs, _ := st.ListTombstones(ctx); len(tombs) != 0 {
				t.Errorf("tombstones left after manual create: %v", tombs)
			}

			if _, err := s.pullTubeShelf(ctx, endpoint, "", false); err != nil {
				t.Fatal(err)
			}
			if _, ok := listSubs(t, st)[chanA]; !ok {
				t.Error("manually re-created channel disappeared")
			}
		})
	}
}

func TestReplacePullClearsTombstones(t *testing.T) {
	useDefaultTubeShelfClient(t)
	ctx := context.Background()
	for name, st := range tombstoneTestStores(t) {
		t.Run(name, func(t *testing.T) {
			s := &Server{store: st, schedulerStatus: map[string]syncRunStatus{}}
			endpoint := tubeShelfFake(t, `[{"channelId":"`+chanA+`","title":"A"},{"channelId":"`+chanB+`","title":"B"}]`)
			if _, err := s.pullTubeShelf(ctx, endpoint, "", false); err != nil {
				t.Fatal(err)
			}
			id := listSubs(t, st)[chanA].ID
			s.deleteSubscription(httptest.NewRecorder(), httptest.NewRequest(http.MethodDelete, "/", nil), id)
			if tombs, _ := st.ListTombstones(ctx); len(tombs) != 1 {
				t.Fatalf("want 1 tombstone, got %v", tombs)
			}

			if _, err := s.pullTubeShelf(ctx, endpoint, "", true); err != nil {
				t.Fatal(err)
			}
			if _, ok := listSubs(t, st)[chanA]; !ok {
				t.Error("replace pull should re-import the channel")
			}
			if tombs, _ := st.ListTombstones(ctx); len(tombs) != 0 {
				t.Errorf("replace pull left tombstones: %v", tombs)
			}
		})
	}
}

func TestRestoreTombstonesDroppedChannels(t *testing.T) {
	useDefaultTubeShelfClient(t)
	ctx := context.Background()
	st := memory.New()
	s := &Server{store: st, schedulerStatus: map[string]syncRunStatus{}}
	if err := st.SaveSubscriptions(ctx, []model.Subscription{{ID: "a", ChannelID: chanA, Title: "A"}}); err != nil {
		t.Fatal(err)
	}
	versions, _ := st.ListSubscriptionVersions(ctx, 1)
	onlyA := versions[0].ID
	if err := st.SaveSubscriptions(ctx, []model.Subscription{
		{ID: "a", ChannelID: chanA, Title: "A"},
		{ID: "b", ChannelID: chanB, Title: "B"},
	}); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	s.handleSubscriptionRestore(rec, httptest.NewRequest(http.MethodPost, "/api/subscriptions/restore",
		bytes.NewBufferString(`{"versionId":`+strconv.FormatInt(onlyA, 10)+`}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("restore: %d %s", rec.Code, rec.Body.String())
	}
	tombs, _ := st.ListTombstones(ctx)
	if len(tombs) != 1 || tombs[0].ChannelID != strings.ToLower(chanB) {
		t.Fatalf("want tombstone for B, got %v", tombs)
	}
	endpoint := tubeShelfFake(t, `[{"channelId":"`+chanB+`","title":"B"}]`)
	if _, err := s.pullTubeShelf(ctx, endpoint, "", false); err != nil {
		t.Fatal(err)
	}
	if _, ok := listSubs(t, st)[chanB]; ok {
		t.Error("channel dropped by restore came back via pull")
	}
}

func TestSyncMergePushRespectsTombstones(t *testing.T) {
	ctx := context.Background()
	for name, st := range tombstoneTestStores(t) {
		t.Run(name, func(t *testing.T) {
			s := &Server{store: st, schedulerStatus: map[string]syncRunStatus{}}
			if err := st.SaveSubscriptions(ctx, []model.Subscription{
				{ID: "a", ChannelID: chanA, Title: "A"},
				{ID: "b", ChannelID: chanB, Title: "B", Groups: []string{"Music"}},
			}); err != nil {
				t.Fatal(err)
			}
			rec := httptest.NewRecorder()
			s.deleteSubscription(rec, httptest.NewRequest(http.MethodDelete, "/api/subscriptions/a", nil), "a")
			if rec.Code != http.StatusOK {
				t.Fatalf("delete: %d", rec.Code)
			}
			if err := st.AddTombstones(ctx, []model.Tombstone{{ChannelID: strings.ToLower(chanB), Group: "news"}}); err != nil {
				t.Fatal(err)
			}

			push := func(mode string) {
				t.Helper()
				body := `{"mode":"` + mode + `","source":"tubeshelf","subscriptions":[` +
					`{"channelId":"` + chanA + `","title":"A"},` +
					`{"channelId":"` + chanB + `","title":"B","groups":["Music","News"]}]}`
				rec := httptest.NewRecorder()
				s.importSyncSubscriptions(rec, httptest.NewRequest(http.MethodPost, "/api/sync/subscriptions", bytes.NewBufferString(body)))
				if rec.Code != http.StatusOK {
					t.Fatalf("%s push: %d %s", mode, rec.Code, rec.Body.String())
				}
			}

			push("merge")
			subs := listSubs(t, st)
			if _, back := subs[chanA]; back {
				t.Error("merge push re-added a deleted channel")
			}
			if hasGroup(subs[chanB].Groups, "News") {
				t.Error("merge push re-added a removed group")
			}
			push("merge")
			if _, back := listSubs(t, st)[chanA]; back {
				t.Error("second merge push re-added a deleted channel")
			}

			push("replace")
			if _, ok := listSubs(t, st)[chanA]; !ok {
				t.Error("replace push did not restore the channel")
			}
			left, err := st.ListTombstones(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if len(left) != 0 {
				t.Errorf("replace push left tombstones: %+v", left)
			}
		})
	}
}
