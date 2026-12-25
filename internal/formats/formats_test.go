package formats

import (
	"archive/zip"
	"bytes"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const (
	a = "UCaaaaaaaaaaaaaaaaaaaaaa"
	b = "UCbbbbbbbbbbbbbbbbbbbbbb"
)

func read(t *testing.T, s string) File {
	t.Helper()
	f, err := Read([]byte(s), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// What SubRelay writes, it reads back with names, and groups where the format has them.
func TestRoundTrip(t *testing.T) {
	items := []Item{{ID: a, Title: "Älpha, \"quoted\" & <co>", Groups: []string{"Music", "Tech"}}, {ID: b, Title: "Beta"}}
	for format, app := range map[string]string{"newpipe": "newpipe", "freetube": "freetube", "opml": "file", "csv": "takeout", "json": "file"} {
		out, err := Write(format, items)
		if err != nil {
			t.Fatal(format, err)
		}
		f, err := Read(out.Body, t.TempDir())
		if err != nil {
			t.Fatal(format, err)
		}
		if f.App != app || len(f.Items) != 2 {
			t.Errorf("%s: read as %s with %d items", format, f.App, len(f.Items))
			continue
		}
		got := map[string]Item{}
		for _, it := range f.Items {
			got[it.ID] = it
		}
		if got[a].Title != items[0].Title || got[b].Title != "Beta" {
			t.Errorf("%s: names lost: %+v", format, f.Items)
		}
		withGroups := format != "newpipe" && format != "csv"
		if withGroups != reflect.DeepEqual(got[a].Groups, items[0].Groups) || got[b].Groups != nil {
			t.Errorf("%s: groups %v", format, got[a].Groups)
		}
	}
}

func TestReadsOtherApps(t *testing.T) {
	for name, c := range map[string]struct {
		in, app string
		items   []Item
		missed  int
	}{
		"takeout in German": {"Kanal-ID,Kanal-URL,Kanaltitel\n" + a + ",http://www.youtube.com/channel/" + a + ",\"Eins, zwei\"\n" + b + ",http://www.youtube.com/channel/" + b + ",Drei\n",
			"takeout", []Item{{ID: a, Title: "Eins, zwei"}, {ID: b, Title: "Drei"}}, 0},
		"newpipe skips other services": {`{"app_version":"0.27.6","app_version_int":1003,"subscriptions":[{"service_id":0,"url":"https://www.youtube.com/channel/` + a + `","name":"A"},{"service_id":1,"url":"https://soundcloud.com/x","name":"X"}]}`,
			"newpipe", []Item{{ID: a, Title: "A"}}, 1},
		"invidious leaves playlists out": {`{"subscriptions":["` + a + `"],"watch_history":["dQw4w9WgXcQ"],"preferences":{},"playlists":[{"title":"P","videos":["` + b + `"]}]}`,
			"invidious", []Item{{ID: a}}, 0},
		"old subrelay export": {`{"status":"ok","subscriptions":[{"id":"sub_1","title":"A","channelId":"` + a + `","groups":["Music"]}],"groups":[{"name":"Music","count":1}]}`,
			"file", []Item{{ID: a, Title: "A", Groups: []string{"Music"}}}, 0},
		"plain lines": {"# mine\n" + a + "\nhttps://www.youtube.com/@Beta\n@gamma\nnonsense\n",
			"file", []Item{{ID: a}, {Ref: "https://www.youtube.com/@Beta"}, {Ref: "@gamma"}}, 1},
	} {
		f := read(t, c.in)
		if f.App != c.app || !reflect.DeepEqual(f.Items, c.items) || len(f.Missed) != c.missed {
			t.Errorf("%s: %+v", name, f)
		}
	}
}

func TestNewPipeBackup(t *testing.T) {
	p := filepath.Join(t.TempDir(), "newpipe.db")
	d, _ := sql.Open("sqlite", p)
	if _, err := d.Exec(`CREATE TABLE subscriptions (uid INTEGER PRIMARY KEY, service_id INTEGER, url TEXT, name TEXT);
		CREATE TABLE feed_group (uid INTEGER PRIMARY KEY, name TEXT, sort_order INTEGER);
		CREATE TABLE feed_group_subscription_join (group_id INTEGER, subscription_id INTEGER);
		INSERT INTO subscriptions VALUES (1, 0, 'https://www.youtube.com/channel/` + a + `', 'A'), (2, 3, 'https://peertube.example/x', 'P');
		INSERT INTO feed_group VALUES (7, 'Music', 0); INSERT INTO feed_group_subscription_join VALUES (7, 1);`); err != nil {
		t.Fatal(err)
	}
	d.Close()
	body, _ := os.ReadFile(p)
	var z bytes.Buffer
	zw := zip.NewWriter(&z)
	w, _ := zw.Create("newpipe.db")
	w.Write(body)
	zw.Close()
	f, err := Read(z.Bytes(), t.TempDir())
	if err != nil || f.App != "newpipe" || !reflect.DeepEqual(f.Items, []Item{{ID: a, Title: "A", Groups: []string{"Music"}}}) || len(f.Missed) != 1 {
		t.Errorf("%+v, %v", f, err)
	}
}

func TestRejects(t *testing.T) {
	for _, s := range []string{"", "{}", "<html><body>x</body></html>", "PK\x03\x04broken", "SQLite format 3\x00broken", `{"subscriptions":[`, strings.Repeat("[", 5000)} {
		if f, err := Read([]byte(s), t.TempDir()); err == nil {
			t.Errorf("%.20q read as %+v", s, f)
		}
	}
}

// backup is a database made with the given SQL.
func backup(t *testing.T, schema string) []byte {
	t.Helper()
	p := filepath.Join(t.TempDir(), "x.db")
	d, _ := sql.Open("sqlite", p)
	if _, err := d.Exec(schema); err != nil {
		t.Fatal(err)
	}
	d.Close()
	body, _ := os.ReadFile(p)
	return body
}

// Small files that would keep the server busy for good, or fill its memory.
func TestHostileFiles(t *testing.T) {
	endless := `WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x + 1 FROM c) SELECT x AS uid, 0 AS service_id, 'https://www.youtube.com/channel/UC' || printf('%022d', x) AS url, 'n' AS name FROM c`
	var groups, channels strings.Builder
	for i := range 200_000 {
		fmt.Fprintf(&groups, `,"g%d"`, i)
	}
	for i := range maxItems + 1 {
		fmt.Fprintf(&channels, "UC%022d,x\n", i)
	}
	var z bytes.Buffer
	zw := zip.NewWriter(&z)
	zeros := make([]byte, 60<<20)
	for i := range 6 {
		w, _ := zw.Create(fmt.Sprint(i, ".csv"))
		w.Write(zeros)
	}
	zw.Close()
	for name, body := range map[string][]byte{
		"endless view":    backup(t, "CREATE VIEW subscriptions AS "+endless),
		"computed column": backup(t, `CREATE TABLE subscriptions (uid, service_id, url, name AS (hex(zeroblob(400000000)))); INSERT INTO subscriptions VALUES (1, 0, 'x')`),
		"many lists":      []byte("[" + strings.Repeat("{},", 5<<20) + "{}]"),
		"many tags":       []byte("<opml><body>" + strings.Repeat("<outline/>", 1<<20) + "</body></opml>"),
		"many cells":      []byte(strings.Repeat(",", 8<<20)),
		"many channels":   []byte(channels.String()),
		"zip bomb":        z.Bytes(),
	} {
		start := time.Now()
		if f, err := Read(body, t.TempDir()); err == nil {
			t.Errorf("%s: read %d channels", name, len(f.Items))
		}
		if took := time.Since(start); took > 15*time.Second {
			t.Errorf("%s: took %v", name, took)
		}
	}
	// A view for the groups only costs the groups.
	f, err := Read(backup(t, `CREATE TABLE subscriptions (uid INTEGER PRIMARY KEY, service_id, url, name);
		INSERT INTO subscriptions VALUES (1, 0, 'https://www.youtube.com/channel/`+a+`', 'A'); CREATE TABLE feed_group (uid, name, sort_order);
		CREATE VIEW feed_group_subscription_join AS SELECT uid AS group_id, uid AS subscription_id FROM (`+endless+`)`), t.TempDir())
	if err != nil || len(f.Items) != 1 || f.Items[0].Groups != nil {
		t.Errorf("view for groups: %+v, %v", f, err)
	}
	f = read(t, `[{"id":"`+a+`","groups":["g"`+groups.String()+`]}]`)
	if len(f.Items) != 1 || len(f.Items[0].Groups) != maxGroups {
		t.Error("the groups of one channel have no limit")
	}
}
