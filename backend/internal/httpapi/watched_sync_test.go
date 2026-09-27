package httpapi

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/samumatic/subrelay/backend/internal/model"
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

func TestParseWatchedPayload(t *testing.T) {
	payload := []byte(`{"watched": [
		"dQw4w9WgXcQ",
		{"videoId": "aaaaaaaaaaa", "watchedAt": "2026-09-01T10:00:00Z", "title": "A", "channelId": "UCx"},
		{"id": "https://youtu.be/bbbbbbbbbbb", "timeWatched": 1756720800000},
		{"video_id": "aaaaaaaaaaa", "watched_at": "2026-08-01T10:00:00Z"},
		{"url": "https://example.com/not-a-video"},
		42
	]}`)
	videos, warnings, err := parseWatchedPayload(payload, "freetube")
	if err != nil {
		t.Fatal(err)
	}
	if len(videos) != 3 {
		t.Fatalf("expected 3 unique videos, got %d: %+v", len(videos), videos)
	}
	if len(warnings) != 1 {
		t.Errorf("expected a warning for the 2 ignored entries, got %v", warnings)
	}
	byID := map[string]model.WatchedVideo{}
	for _, video := range videos {
		byID[video.VideoID] = video
	}
	if got := byID["aaaaaaaaaaa"].WatchedAt; !got.Equal(time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("duplicate should keep the earliest watchedAt, got %v", got)
	}
	if byID["aaaaaaaaaaa"].Title != "A" || byID["aaaaaaaaaaa"].Source != "freetube" {
		t.Errorf("metadata lost: %+v", byID["aaaaaaaaaaa"])
	}
	if got := byID["bbbbbbbbbbb"].WatchedAt; got.Year() != 2025 {
		t.Errorf("millisecond timestamps should parse, got %v", got)
	}
	if !byID["dQw4w9WgXcQ"].WatchedAt.IsZero() {
		t.Errorf("a bare id has no time")
	}

	if _, _, err := parseWatchedPayload([]byte(`{"nope": []}`), "api"); err == nil {
		t.Error("an object without a watched list should be rejected")
	}
	if videos, _, err := parseWatchedPayload([]byte(`["dQw4w9WgXcQ"]`), "api"); err != nil || len(videos) != 1 {
		t.Errorf("a bare array should work: %v %v", videos, err)
	}
}

func TestSQLiteMergeWatchedVideos(t *testing.T) {
	store, err := sqlitestore.New(filepath.Join(t.TempDir(), "subrelay.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	early := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	late := early.Add(90 * time.Minute).Add(500 * time.Millisecond)

	added, err := store.MergeWatchedVideos(ctx, []model.WatchedVideo{
		{VideoID: "aaaaaaaaaaa", WatchedAt: late},
		{VideoID: "bbbbbbbbbbb", WatchedAt: early, Title: "B"},
	})
	if err != nil || added != 2 {
		t.Fatalf("first merge: added=%d err=%v", added, err)
	}

	// Re-sending a known video with an earlier time and a title updates it
	// without counting it as new; a new video is counted.
	added, err = store.MergeWatchedVideos(ctx, []model.WatchedVideo{
		{VideoID: "aaaaaaaaaaa", WatchedAt: early, Title: "A"},
		{VideoID: "bbbbbbbbbbb", WatchedAt: late, Title: "ignored"},
		{VideoID: "ccccccccccc"},
	})
	if err != nil || added != 1 {
		t.Fatalf("second merge: added=%d err=%v", added, err)
	}

	videos, err := store.ListWatchedVideos(ctx)
	if err != nil || len(videos) != 3 {
		t.Fatalf("list: %d videos, err %v", len(videos), err)
	}
	byID := map[string]model.WatchedVideo{}
	for _, video := range videos {
		byID[video.VideoID] = video
	}
	if !byID["aaaaaaaaaaa"].WatchedAt.Equal(early) || byID["aaaaaaaaaaa"].Title != "A" {
		t.Errorf("a: %+v (want earliest time and filled-in title)", byID["aaaaaaaaaaa"])
	}
	if !byID["bbbbbbbbbbb"].WatchedAt.Equal(early) || byID["bbbbbbbbbbb"].Title != "B" {
		t.Errorf("b: %+v (existing title must win, later time must not)", byID["bbbbbbbbbbb"])
	}
	if byID["ccccccccccc"].WatchedAt.IsZero() {
		t.Error("a video without a time gets the time it was recorded")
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
