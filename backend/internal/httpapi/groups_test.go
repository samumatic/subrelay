package httpapi

import (
	"context"
	"database/sql"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/samumatic/subrelay/backend/internal/model"
)

func groupsByChannel(subs []model.Subscription) map[string][]string {
	out := make(map[string][]string, len(subs))
	for _, sub := range subs {
		out[sub.ChannelID] = sub.Groups
	}
	return out
}

func TestParseFreeTubeProfilesNDJSON(t *testing.T) {
	payload := []byte(`{"name":"All Channels","bgColor":"#000000","textColor":"#FFFFFF","subscriptions":[{"id":"UCaaaaaaaaaaaaaaaaaaaaaa","name":"Alpha","thumbnail":""},{"id":"UCbbbbbbbbbbbbbbbbbbbbbb","name":"Bravo","thumbnail":""},{"id":"UCcccccccccccccccccccccc","name":"Charlie","thumbnail":""}],"_id":"allChannels"}
{"name":"Music","bgColor":"#D32F2F","textColor":"#FFFFFF","subscriptions":[{"id":"UCaaaaaaaaaaaaaaaaaaaaaa","name":"Alpha","thumbnail":""}],"_id":"x1"}
{"name":"Tech","bgColor":"#1976D2","textColor":"#FFFFFF","subscriptions":[{"id":"UCaaaaaaaaaaaaaaaaaaaaaa","name":"Alpha","thumbnail":""},{"id":"UCbbbbbbbbbbbbbbbbbbbbbb","name":"Bravo","thumbnail":""}],"_id":"x2"}
`)

	subs, ok := parseFreeTubeProfiles(payload)
	if !ok {
		t.Fatal("expected FreeTube profiles to be recognized")
	}
	if len(subs) != 3 {
		t.Fatalf("expected 3 channels, got %d", len(subs))
	}
	got := groupsByChannel(subs)
	if !reflect.DeepEqual(got["UCaaaaaaaaaaaaaaaaaaaaaa"], []string{"Music", "Tech"}) {
		t.Errorf("Alpha groups = %v", got["UCaaaaaaaaaaaaaaaaaaaaaa"])
	}
	if !reflect.DeepEqual(got["UCbbbbbbbbbbbbbbbbbbbbbb"], []string{"Tech"}) {
		t.Errorf("Bravo groups = %v", got["UCbbbbbbbbbbbbbbbbbbbbbb"])
	}
	if len(got["UCcccccccccccccccccccccc"]) != 0 {
		t.Errorf("Charlie should be ungrouped, got %v", got["UCcccccccccccccccccccccc"])
	}

	// FreeTube names this file *.db; the header sniff must not route it to
	// the NewPipe SQLite handler just because of the extension.
	if header := detectAutoImportByHeader("freetube-subscriptions-2026-09-26.db", payload); header.Handler != "" {
		t.Fatalf("header detection routed FreeTube .db to %q", header.Handler)
	}

	// Auto-import detection must accept the NDJSON file instead of rejecting it as invalid JSON.
	detection, err := detectAutoImportByPayload("freetube-subscriptions-2026-09-26.db", payload)
	if err != nil || detection.Source != "freetube" {
		t.Fatalf("detection = %+v, err = %v", detection, err)
	}
	parsed, _, source, err := parseAutoJSONSubscriptions(payload, detection.Source)
	if err != nil || source != "freetube" || len(parsed) != 3 {
		t.Fatalf("parseAutoJSONSubscriptions = %d subs, source %q, err %v", len(parsed), source, err)
	}
}

func TestParseFreeTubeProfilesRejectsOtherJSON(t *testing.T) {
	for _, payload := range []string{
		`{"subscriptions":[{"channelId":"UCaaaaaaaaaaaaaaaaaaaaaa"}]}`,
		`[{"channelId":"UCaaaaaaaaaaaaaaaaaaaaaa","title":"Alpha"}]`,
		`not json`,
	} {
		if _, ok := parseFreeTubeProfiles([]byte(payload)); ok {
			t.Errorf("unexpectedly recognized %q as FreeTube profiles", payload)
		}
	}
}

func TestParseTubeShelfListsPayload(t *testing.T) {
	payload := []byte(`{
		"defaultListId": "default-u1",
		"lists": [
			{"id": "default-u1", "name": "Default", "subscriptions": [
				{"channelId": "UCaaaaaaaaaaaaaaaaaaaaaa", "title": "Alpha", "url": "https://www.youtube.com/channel/UCaaaaaaaaaaaaaaaaaaaaaa"}
			]},
			{"id": "171", "name": "Cooking", "subscriptions": [
				{"channelId": "UCbbbbbbbbbbbbbbbbbbbbbb", "title": "Bravo"},
				{"channelId": "UCaaaaaaaaaaaaaaaaaaaaaa", "title": "Alpha"}
			]}
		]
	}`)

	subs, _, err := parseTubeShelfSubscriptions(payload)
	if err != nil {
		t.Fatalf("parseTubeShelfSubscriptions: %v", err)
	}
	got := groupsByChannel(subs)
	if len(subs) != 2 {
		t.Fatalf("expected 2 channels, got %d", len(subs))
	}
	if !reflect.DeepEqual(got["UCaaaaaaaaaaaaaaaaaaaaaa"], []string{"Cooking"}) {
		t.Errorf("Alpha groups = %v (default list must not become a group)", got["UCaaaaaaaaaaaaaaaaaaaaaa"])
	}
	if !reflect.DeepEqual(got["UCbbbbbbbbbbbbbbbbbbbbbb"], []string{"Cooking"}) {
		t.Errorf("Bravo groups = %v", got["UCbbbbbbbbbbbbbbbbbbbbbb"])
	}

	// The auto-import/sync API path must keep the groups too.
	parsed, _, source, err := parseAutoJSONSubscriptions(payload, "json")
	if err != nil || source != "tubeshelf" || len(parsed) != 2 {
		t.Fatalf("parseAutoJSONSubscriptions = %d subs, source %q, err %v", len(parsed), source, err)
	}
}

func TestParseOPMLFolders(t *testing.T) {
	youtubeStyle := []byte(`<?xml version="1.0"?><opml version="1.1"><body>
		<outline text="YouTube Subscriptions" title="YouTube Subscriptions">
			<outline text="Alpha" type="rss" xmlUrl="https://www.youtube.com/feeds/videos.xml?channel_id=UCaaaaaaaaaaaaaaaaaaaaaa"/>
		</outline></body></opml>`)
	subs, warnings, err := parseOPMLSubscriptions(youtubeStyle)
	if err != nil || len(subs) != 1 {
		t.Fatalf("youtube opml: %d subs, err %v", len(subs), err)
	}
	if len(subs[0].Groups) != 0 {
		t.Errorf("YouTube's single wrapper folder must not become a group, got %v", subs[0].Groups)
	}
	if len(warnings) != 0 {
		t.Errorf("folder outlines should not produce warnings, got %v", warnings)
	}

	grouped := []byte(`<?xml version="1.0"?><opml version="2.0"><body>
		<outline text="Music">
			<outline text="Alpha" xmlUrl="https://www.youtube.com/feeds/videos.xml?channel_id=UCaaaaaaaaaaaaaaaaaaaaaa"/>
		</outline>
		<outline text="Tech">
			<outline text="Alpha" xmlUrl="https://www.youtube.com/feeds/videos.xml?channel_id=UCaaaaaaaaaaaaaaaaaaaaaa"/>
			<outline text="Bravo" xmlUrl="https://www.youtube.com/feeds/videos.xml?channel_id=UCbbbbbbbbbbbbbbbbbbbbbb"/>
		</outline>
		<outline text="Charlie" xmlUrl="https://www.youtube.com/feeds/videos.xml?channel_id=UCcccccccccccccccccccccc"/>
	</body></opml>`)
	subs, _, err = parseOPMLSubscriptions(grouped)
	if err != nil {
		t.Fatal(err)
	}
	deduped, _ := dedupeSubscriptions(subs)
	got := groupsByChannel(deduped)
	if len(deduped) != 3 {
		t.Fatalf("expected 3 channels after dedupe, got %d", len(deduped))
	}
	if !reflect.DeepEqual(got["UCaaaaaaaaaaaaaaaaaaaaaa"], []string{"Music", "Tech"}) {
		t.Errorf("Alpha groups = %v", got["UCaaaaaaaaaaaaaaaaaaaaaa"])
	}
	if len(got["UCcccccccccccccccccccccc"]) != 0 {
		t.Errorf("top-level Charlie should be ungrouped, got %v", got["UCcccccccccccccccccccccc"])
	}
}

func TestMergeImportedSubscriptionsAddsGroups(t *testing.T) {
	existing := []model.Subscription{
		{ID: "1", ChannelID: "UCaaaaaaaaaaaaaaaaaaaaaa", Title: "Alpha", Source: "manual", Groups: []string{"Music"}},
		{ID: "2", ChannelID: "UCbbbbbbbbbbbbbbbbbbbbbb", Title: "Bravo", Source: "manual"},
	}
	imported := []model.Subscription{
		{ID: "x", ChannelID: "UCaaaaaaaaaaaaaaaaaaaaaa", Title: "Alpha", Source: "freetube", Groups: []string{"Tech"}},
		{ID: "y", ChannelID: "UCbbbbbbbbbbbbbbbbbbbbbb", Title: "Bravo", Source: "youtube"},
	}

	merged, skipped := mergeImportedSubscriptions(existing, imported)
	if skipped != 2 || len(merged) != 2 {
		t.Fatalf("skipped=%d len=%d", skipped, len(merged))
	}
	if !reflect.DeepEqual(merged[0].Groups, []string{"Music", "Tech"}) {
		t.Errorf("Alpha groups = %v", merged[0].Groups)
	}
	if merged[0].Source != "manual" || merged[0].ID != "1" {
		t.Errorf("merge must keep the local channel record, got %+v", merged[0])
	}
	if !reflect.DeepEqual(existing[0].Groups, []string{"Music"}) {
		t.Errorf("merge must not mutate the existing slice, got %v", existing[0].Groups)
	}

	diff := computeSubscriptionDiff(existing, merged)
	if diff.Summary.Updated != 1 || diff.Summary.Unchanged != 1 {
		t.Errorf("a group change should count as an update: %+v", diff.Summary)
	}
}

func TestCarryOverGroupsOnGroupUnawareReplace(t *testing.T) {
	existing := []model.Subscription{
		{ChannelID: "UCaaaaaaaaaaaaaaaaaaaaaa", Groups: []string{"Music"}},
		{ChannelID: "UCbbbbbbbbbbbbbbbbbbbbbb", Groups: []string{"Tech"}},
	}
	next := []model.Subscription{{ChannelID: "UCaaaaaaaaaaaaaaaaaaaaaa"}, {ChannelID: "UCdddddddddddddddddddddd"}}

	out := carryOverGroups(existing, next)
	got := groupsByChannel(out)
	if !reflect.DeepEqual(got["UCaaaaaaaaaaaaaaaaaaaaaa"], []string{"Music"}) || len(got["UCdddddddddddddddddddddd"]) != 0 {
		t.Errorf("carryOverGroups = %v", got)
	}

	// A payload that carries groups of its own is authoritative.
	authoritative := []model.Subscription{{ChannelID: "UCaaaaaaaaaaaaaaaaaaaaaa", Groups: []string{"Other"}}}
	out = carryOverGroups(existing, authoritative)
	if !reflect.DeepEqual(out[0].Groups, []string{"Other"}) {
		t.Errorf("group-aware replace should win, got %v", out[0].Groups)
	}
}

func TestNormalizeGroups(t *testing.T) {
	got := normalizeGroups([]string{"  Music ", "music", "", "Tech   News", "MUSIC"})
	if !reflect.DeepEqual(got, []string{"Music", "Tech News"}) {
		t.Errorf("normalizeGroups = %v", got)
	}
	if normalizeGroups([]string{" ", ""}) != nil {
		t.Error("all-empty input should normalize to nil")
	}
}

func TestFreeTubeExportRoundTrip(t *testing.T) {
	subs := []model.Subscription{
		{ChannelID: "UCaaaaaaaaaaaaaaaaaaaaaa", Title: "Alpha", Groups: []string{"Music", "Tech"}},
		{ChannelID: "UCbbbbbbbbbbbbbbbbbbbbbb", Title: "Bravo", Groups: []string{"Tech"}},
		{ChannelID: "UCcccccccccccccccccccccc", Title: "Charlie"},
	}
	body, err := buildFreeTubeProfilesExport(subs)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(body)), "\n")
	if len(lines) != 3 || !strings.Contains(lines[0], `"_id":"allChannels"`) {
		t.Fatalf("expected All Channels + 2 group profiles, got:\n%s", body)
	}

	parsed, ok := parseFreeTubeProfiles(body)
	if !ok || len(parsed) != 3 {
		t.Fatalf("round trip parse failed: ok=%v len=%d", ok, len(parsed))
	}
	got := groupsByChannel(parsed)
	want := groupsByChannel(subs)
	for channel, groups := range want {
		if !groupsEqual(got[channel], groups) {
			t.Errorf("%s: got %v want %v", channel, got[channel], groups)
		}
	}
}

func TestOPMLExportRoundTrip(t *testing.T) {
	subs := []model.Subscription{
		{ChannelID: "UCaaaaaaaaaaaaaaaaaaaaaa", Title: "Alpha & Co", Groups: []string{"Music", "Tech"}},
		{ChannelID: "UCcccccccccccccccccccccc", Title: "Charlie"},
	}
	body, err := buildGroupedOPMLExport(subs)
	if err != nil {
		t.Fatal(err)
	}
	parsed, _, err := parseOPMLSubscriptions(body)
	if err != nil {
		t.Fatalf("parse exported OPML: %v\n%s", err, body)
	}
	deduped, _ := dedupeSubscriptions(parsed)
	got := groupsByChannel(deduped)
	if len(deduped) != 2 || !groupsEqual(got["UCaaaaaaaaaaaaaaaaaaaaaa"], []string{"Music", "Tech"}) || len(got["UCcccccccccccccccccccccc"]) != 0 {
		t.Errorf("round trip = %v\n%s", got, body)
	}
	if !strings.Contains(string(body), "Alpha &amp; Co") {
		t.Errorf("titles must be XML-escaped:\n%s", body)
	}
}

func TestParseNewPipeDBFeedGroups(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "newpipe.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`CREATE TABLE subscriptions (uid INTEGER PRIMARY KEY, service_id INTEGER, url TEXT, name TEXT)`,
		`CREATE TABLE feed_group (uid INTEGER PRIMARY KEY, name TEXT, icon_id INTEGER, sort_order INTEGER)`,
		`CREATE TABLE feed_group_subscription_join (group_id INTEGER, subscription_id INTEGER)`,
		`INSERT INTO subscriptions VALUES (1, 0, 'https://www.youtube.com/channel/UCaaaaaaaaaaaaaaaaaaaaaa', 'Alpha')`,
		`INSERT INTO subscriptions VALUES (2, 0, 'https://www.youtube.com/channel/UCbbbbbbbbbbbbbbbbbbbbbb', 'Bravo')`,
		`INSERT INTO feed_group VALUES (10, 'Tech', 0, 1), (11, 'Music', 0, 0)`,
		`INSERT INTO feed_group_subscription_join VALUES (10, 1), (11, 1)`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	db.Close()

	subs, _, _, err := parseNewPipeDB(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	got := groupsByChannel(subs)
	if !reflect.DeepEqual(got["UCaaaaaaaaaaaaaaaaaaaaaa"], []string{"Music", "Tech"}) {
		t.Errorf("Alpha groups = %v (expected NewPipe sort order)", got["UCaaaaaaaaaaaaaaaaaaaaaa"])
	}
	if len(got["UCbbbbbbbbbbbbbbbbbbbbbb"]) != 0 {
		t.Errorf("Bravo should be ungrouped, got %v", got["UCbbbbbbbbbbbbbbbbbbbbbb"])
	}
}

func TestPerGroupExportOnlyContainsThatGroup(t *testing.T) {
	subs := []model.Subscription{
		{ChannelID: "UCaaaaaaaaaaaaaaaaaaaaaa", Title: "Alpha", Groups: []string{"Science", "Cooking"}},
		{ChannelID: "UCbbbbbbbbbbbbbbbbbbbbbb", Title: "Bravo", Groups: []string{"Tech"}},
	}
	scoped := restrictToGroup(filterSubscriptionsByGroup(subs, "science"), "science")
	if len(scoped) != 1 || !reflect.DeepEqual(scoped[0].Groups, []string{"Science"}) {
		t.Fatalf("scoped = %+v", scoped)
	}
	if !reflect.DeepEqual(subs[0].Groups, []string{"Science", "Cooking"}) {
		t.Errorf("restrictToGroup must not mutate its input, got %v", subs[0].Groups)
	}

	body, err := buildGroupedOPMLExport(scoped)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "Cooking") || strings.Count(string(body), `text="Science"`) != 1 {
		t.Errorf("per-group OPML should only have the Science folder:\n%s", body)
	}
}

func TestAdditivePushKeepsRemoteListMembership(t *testing.T) {
	local := []model.Subscription{
		{ChannelID: "UCaaaaaaaaaaaaaaaaaaaaaa", Title: "Alpha", Groups: []string{"Tech"}},
		{ChannelID: "UCbbbbbbbbbbbbbbbbbbbbbb", Title: "Bravo"},
	}
	remote := []model.Subscription{
		{ChannelID: "UCbbbbbbbbbbbbbbbbbbbbbb", Title: "Bravo", Groups: []string{"Cooking"}},
		{ChannelID: "UCcccccccccccccccccccccc", Title: "Charlie", Groups: []string{"Music"}},
	}

	got := groupsByChannel(mergeRemoteSnapshotForPush(local, remote, false))
	if !reflect.DeepEqual(got["UCbbbbbbbbbbbbbbbbbbbbbb"], []string{"Cooking"}) {
		t.Errorf("additive push dropped Bravo's TubeShelf list: %v", got["UCbbbbbbbbbbbbbbbbbbbbbb"])
	}
	if !reflect.DeepEqual(got["UCcccccccccccccccccccccc"], []string{"Music"}) || !reflect.DeepEqual(got["UCaaaaaaaaaaaaaaaaaaaaaa"], []string{"Tech"}) {
		t.Errorf("additive push = %v", got)
	}

	pruned := groupsByChannel(mergeRemoteSnapshotForPush(local, remote, true))
	if len(pruned) != 2 || len(pruned["UCbbbbbbbbbbbbbbbbbbbbbb"]) != 0 {
		t.Errorf("prune push should mirror local groups exactly, got %v", pruned)
	}
}

func TestTubeShelfEndpointCandidates(t *testing.T) {
	got := tubeShelfEndpoints("https://tubeshelf.example/")
	want := []string{
		"https://tubeshelf.example/api/subscription-lists",
		"https://tubeshelf.example",
		"https://tubeshelf.example/subscriptions",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("bare instance URL candidates = %v", got)
	}
	got = tubeShelfEndpoints("https://tubeshelf.example/api/subscription-lists")
	if got[0] != "https://tubeshelf.example/api/subscription-lists" || len(got) != 2 {
		t.Errorf("explicit endpoint candidates = %v", got)
	}
}

func TestTubeShelfAPIKeyOnlyForSavedEndpoint(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	auth := &apiAuthenticator{db: db}
	ctx := context.Background()

	// No table yet (nobody opened the connectors page): no key, no error.
	if cfg, err := auth.tubeShelfUserConfigFor(ctx, "u1", "https://ts.example"); err != nil || cfg.APIKey != "" || !cfg.SyncWatched {
		t.Fatalf("missing table: %+v err=%v", cfg, err)
	}

	for _, stmt := range []string{
		`CREATE TABLE subrelay_user_connector_settings (userId TEXT, connectorId TEXT, enabled INTEGER, config TEXT, updatedAt TEXT)`,
		`INSERT INTO subrelay_user_connector_settings VALUES ('u1', 'tubeshelf', 1, '{"endpoint":"https://ts.example/","apiKey":"tsk_one"}', '')`,
		`INSERT INTO subrelay_user_connector_settings VALUES ('u2', 'tubeshelf', 1, '{"endpoint":"https://ts.example","apiKey":"tsk_two"}', '')`,
		`INSERT INTO subrelay_user_connector_settings VALUES ('u3', 'tubeshelf', 0, '{"endpoint":"https://other.example"}', '')`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}

	cases := []struct{ user, endpoint, want string }{
		{"u1", "https://ts.example", "tsk_one"},
		{"u2", "https://ts.example", "tsk_two"},
		{"u1", "https://evil.example", ""}, // never sent to another host
		{"", "https://ts.example", ""},     // unknown caller
		{"u3", "https://other.example", ""},
	}
	for _, tc := range cases {
		if got, err := auth.tubeShelfUserConfigFor(ctx, tc.user, tc.endpoint); err != nil || got.APIKey != tc.want {
			t.Errorf("tubeShelfUserConfigFor(%q, %q).APIKey = %q, %v; want %q", tc.user, tc.endpoint, got.APIKey, err, tc.want)
		}
	}

	targets, err := auth.listEnabledTubeShelfEndpoints(ctx)
	if err != nil || len(targets) != 2 {
		t.Fatalf("scheduler targets = %+v, err %v (want both enabled users, keys kept separate)", targets, err)
	}
}
