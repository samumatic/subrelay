package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/samumatic/subrelay/backend/internal/model"
	"github.com/samumatic/subrelay/backend/internal/store/memory"
)

func TestParseOPMLSingleGroupKeepsGroup(t *testing.T) {
	single := []byte(`<?xml version="1.0"?><opml version="2.0"><body>
		<outline text="Music" title="Music">
			<outline text="Alpha" xmlUrl="https://www.youtube.com/feeds/videos.xml?channel_id=UCaaaaaaaaaaaaaaaaaaaaaa"/>
		</outline></body></opml>`)
	subs, _, err := parseOPMLSubscriptions(single)
	if err != nil || len(subs) != 1 {
		t.Fatalf("%d subs, err %v", len(subs), err)
	}
	if !reflect.DeepEqual(subs[0].Groups, []string{"Music"}) {
		t.Errorf("lone non-wrapper folder must stay a group, got %v", subs[0].Groups)
	}

	wrapper := []byte(`<?xml version="1.0"?><opml version="1.1"><body>
		<outline text="youtube subscriptions" title="youtube subscriptions">
			<outline text="Alpha" xmlUrl="https://www.youtube.com/feeds/videos.xml?channel_id=UCaaaaaaaaaaaaaaaaaaaaaa"/>
		</outline></body></opml>`)
	subs, _, err = parseOPMLSubscriptions(wrapper)
	if err != nil || len(subs) != 1 || len(subs[0].Groups) != 0 {
		t.Errorf("wrapper match must be case-insensitive: %+v err %v", subs, err)
	}
}

func TestSingleGroupExportRoundTrip(t *testing.T) {
	subs := []model.Subscription{
		{ChannelID: "UCaaaaaaaaaaaaaaaaaaaaaa", Title: "Alpha", Groups: []string{"Music"}},
	}
	body, err := buildGroupedOPMLExport(subs)
	if err != nil {
		t.Fatal(err)
	}
	parsed, _, err := parseOPMLSubscriptions(body)
	if err != nil || len(parsed) != 1 {
		t.Fatalf("%d subs, err %v\n%s", len(parsed), err, body)
	}
	if !reflect.DeepEqual(parsed[0].Groups, []string{"Music"}) {
		t.Errorf("group lost on round trip: %v", parsed[0].Groups)
	}
}

func TestParseNewPipeDBSkipsOtherServices(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "newpipe.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`CREATE TABLE subscriptions (uid INTEGER PRIMARY KEY, service_id INTEGER, url TEXT, name TEXT)`,
		`INSERT INTO subscriptions VALUES (1, 0, 'https://www.youtube.com/channel/UCaaaaaaaaaaaaaaaaaaaaaa', 'Alpha')`,
		`INSERT INTO subscriptions VALUES (2, 1, 'https://soundcloud.com/someone', 'SC')`,
		`INSERT INTO subscriptions VALUES (3, 3, 'https://bandcamp.com/x', 'BC')`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	db.Close()

	subs, skipped, _, err := parseNewPipeDB(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(subs) != 1 || skipped != 2 || subs[0].ChannelID != "UCaaaaaaaaaaaaaaaaaaaaaa" {
		t.Errorf("subs=%+v skipped=%d", subs, skipped)
	}
}

func TestImportNewPipeJSONServiceFilter(t *testing.T) {
	run := func(payload string) (newPipeImportResult, error) {
		return importNewPipe(context.Background(), memory.New(), t.TempDir(), "subs.json", 0, strings.NewReader(payload), false)
	}

	res, err := run(`{"subscriptions":[
		{"service_id":0,"url":"https://www.youtube.com/channel/UCaaaaaaaaaaaaaaaaaaaaaa","name":"Alpha"},
		{"service_id":1,"url":"https://soundcloud.com/x","name":"SC"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if res.SubscriptionCount != 1 {
		t.Errorf("count = %d, want 1", res.SubscriptionCount)
	}
	found := false
	for _, w := range res.Warnings {
		if strings.Contains(w, "skipped 1 non-YouTube") {
			found = true
		}
	}
	if !found {
		t.Errorf("missing skip warning: %v", res.Warnings)
	}

	for _, empty := range []string{
		`{"subscriptions":[{"service_id":1,"url":"https://soundcloud.com/x","name":"SC"}]}`,
		`{"foo":"bar"}`,
	} {
		_, err := run(empty)
		var ce clientError
		if !errors.As(err, &ce) || !strings.Contains(err.Error(), "no YouTube subscriptions found") {
			t.Errorf("payload %s: err = %v, want client error", empty, err)
		}
	}
}
