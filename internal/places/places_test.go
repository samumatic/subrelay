package places

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

const a, b = "UCaaaaaaaaaaaaaaaaaaaaaa", "UCbbbbbbbbbbbbbbbbbbbbbb"

var bg = context.Background()

func open(t *testing.T, kind string, cfg *Config) Remote {
	r, err := Clients{OwnClient(false), http.DefaultClient}.Open(kind, cfg)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestTubeShelfAndInvidious(t *testing.T) {
	var got []string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/subscriptions/export", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `<?xml version="1.0"?><opml version="2.0"><head><title>x</title></head><body><outline text="A" xmlUrl="https://www.youtube.com/feeds/videos.xml?channel_id=%s"/>
			<outline text="Music"><outline text="A" xmlUrl="https://www.youtube.com/feeds/videos.xml?channel_id=%s"/></outline></body></opml>`, a, a)
	})
	mux.HandleFunc("GET /api/v1/auth/subscriptions", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `[{"author":"A","authorId":%q}]`, a)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && r.Header.Get("Content-Type") != "application/json" {
			w.WriteHeader(http.StatusUnsupportedMediaType)
			return
		}
		if strings.Contains(r.URL.Path, "bbb") {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"error":"no such channel"}`)
			return
		}
		var body struct{ Channel string }
		json.NewDecoder(r.Body).Decode(&body)
		got = append(got, strings.TrimSpace(r.Method+" "+r.URL.Path+" "+body.Channel))
		w.WriteHeader(http.StatusNoContent)
		if r.Method == "POST" && body.Channel != "" {
			return
		}
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("Authorization") {
		case "Bearer good":
			if r.Method == "POST" && r.URL.Path == "/api/subscriptions" {
				var body struct{ Channel string }
				json.NewDecoder(r.Body).Decode(&body)
				got = append(got, "POST "+body.Channel)
				w.WriteHeader(http.StatusCreated)
				return
			}
			mux.ServeHTTP(w, r)
		case "Bearer moved":
			http.Redirect(w, r, "https://login.example/", http.StatusFound)
		default:
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	defer srv.Close()

	for kind, groups := range map[string]int{"tubeshelf": 1, "invidious": 0} {
		got = nil
		r := open(t, kind, &Config{URL: srv.URL, Key: "good"})
		list, err := r.List(bg)
		if err != nil || len(list) != 1 || list[0].ID != a || list[0].Title != "A" || len(list[0].Groups) != groups {
			t.Errorf("%s: %+v %v", kind, list, err)
		}
		if err := errors.Join(r.Add(bg, a), r.Remove(bg, a)); err != nil || len(got) != 2 || !strings.Contains(got[0], a) || !strings.HasPrefix(got[1], "DELETE") {
			t.Errorf("%s: %v %v", kind, got, err)
		}
		if _, err := open(t, kind, &Config{URL: srv.URL, Key: "bad"}).List(bg); !errors.Is(err, ErrAuth) {
			t.Errorf("%s: bad key gives %v", kind, err)
		}
		if _, err := open(t, kind, &Config{URL: srv.URL, Key: "moved"}).List(bg); err == nil || !strings.Contains(err.Error(), "login.example") {
			t.Errorf("%s: redirect gives %v", kind, err)
		}
	}
	var no *Refused
	if err := open(t, "invidious", &Config{URL: srv.URL, Key: "good"}).Add(bg, b); !errors.As(err, &no) || no.Reason != "no such channel" {
		t.Errorf("refusal: %v", err)
	}
	srv.Close()
	if _, err := open(t, "tubeshelf", &Config{URL: srv.URL}).List(bg); err == nil || !strings.Contains(err.Error(), "not running") {
		t.Errorf("stopped server: %v", err)
	}
}

func TestAddresses(t *testing.T) {
	for ip, strict := range map[string]bool{"169.254.169.254": false, "fe80::1": false, "0.0.0.0": false, "10.0.0.1": true, "127.0.0.1": true, "fd00::1": true, "100.64.0.1": true} {
		if allowed(netip.MustParseAddr(ip), true) == nil {
			t.Errorf("strict lets %s through", ip)
		}
		if (allowed(netip.MustParseAddr(ip), false) == nil) != strict {
			t.Errorf("%s: wrong without strict", ip)
		}
	}
	for in, want := range map[string]string{"tube.example.org/": "https://tube.example.org", "http://10.0.0.5:3000": "http://10.0.0.5:3000", "https://u:p@x.org/sub/?q#f": "https://x.org/sub", "ftp://x": "", " ": "",
		"192.168.1.5:3000": "http://192.168.1.5:3000", "tubeshelf:3000/": "http://tubeshelf:3000", "10.0.0.5:8443": "https://10.0.0.5:8443", "8.8.8.8": "https://8.8.8.8"} {
		if got, _ := CleanURL(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestYouTube(t *testing.T) {
	subs := map[string]string{a: "s1"}
	fail := ""
	refreshes := 0
	pending := 1
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		switch {
		case r.URL.Path == "/device/code":
			fmt.Fprint(w, `{"device_code":"dev","user_code":"ABCD-EFGH","verification_url":"https://www.google.com/device","interval":5,"expires_in":1800}`)
		case r.URL.Path == "/token" && r.PostForm.Get("device_code") == "dev":
			if pending > 0 {
				pending--
				w.WriteHeader(428)
				fmt.Fprint(w, `{"error":"authorization_pending"}`)
				return
			}
			fmt.Fprint(w, `{"access_token":"t1","refresh_token":"r","expires_in":3599,"scope":"https://www.googleapis.com/auth/youtube"}`)
		case r.URL.Path == "/token":
			refreshes++
			if r.PostForm.Get("refresh_token") != "r" {
				w.WriteHeader(400)
				fmt.Fprint(w, `{"error":"invalid_grant","error_description":"expired"}`)
				return
			}
			fmt.Fprint(w, `{"access_token":"t2","expires_in":3599}`)
		case fail != "":
			w.WriteHeader(403)
			fmt.Fprintf(w, `{"error":{"code":403,"message":"m","errors":[{"reason":%q}]}}`, fail)
		case r.Method == "GET":
			ask := r.URL.Query().Get("forChannelId")
			if ask == "" && r.URL.Query().Get("pageToken") == "" { // two pages
				fmt.Fprint(w, `{"nextPageToken":"n","items":[]}`)
				return
			}
			var items []string
			for id, sub := range subs {
				if ask == "" || strings.Contains(ask, id) {
					items = append(items, fmt.Sprintf(`{"id":%q,"snippet":{"title":"A","resourceId":{"channelId":%q},"thumbnails":{"default":{"url":"https://yt3.ggpht.com/x"}}}}`, sub, id))
				}
			}
			fmt.Fprintf(w, `{"items":[%s]}`, strings.Join(items, ","))
		case r.Method == "POST":
			var body struct {
				Snippet struct {
					ResourceID struct{ Kind, ChannelID string }
				}
			}
			json.NewDecoder(r.Body).Decode(&body)
			subs[body.Snippet.ResourceID.ChannelID] = "s2"
			fmt.Fprint(w, `{}`)
		case r.Method == "DELETE":
			for id, sub := range subs {
				if sub == r.URL.Query().Get("id") {
					delete(subs, id)
				}
			}
			w.WriteHeader(204)
		}
	}))
	defer srv.Close()
	GoogleAPI, GoogleAuth = srv.URL, srv.URL

	cfg := &Config{ClientID: "c", ClientSecret: "s"}
	code, err := StartDevice(bg, http.DefaultClient, "c")
	if err != nil || code.UserCode != "ABCD-EFGH" {
		t.Fatal(code, err)
	}
	if err := FinishDevice(bg, http.DefaultClient, cfg, code.Device); err != ErrPending {
		t.Fatal(err)
	}
	if err := FinishDevice(bg, http.DefaultClient, cfg, code.Device); err != nil || cfg.Refresh != "r" {
		t.Fatal(cfg, err)
	}
	y := open(t, "youtube", cfg)
	list, err := y.List(bg)
	if err != nil || len(list) != 1 || list[0].ID != a || list[0].Avatar == "" || refreshes != 0 {
		t.Fatalf("%+v %v", list, err)
	}
	cfg.Expires = 0
	if err := errors.Join(y.Add(bg, b), open(t, "youtube", cfg).Remove(bg, a)); err != nil || subs[a] != "" || subs[b] == "" || refreshes != 1 {
		t.Errorf("%v %v %d", err, subs, refreshes)
	}
	if has, _ := y.(Confirmer).Has(bg, []string{a, b}); has[a] || !has[b] {
		t.Errorf("has %v", has)
	}

	var later *Later
	cfg.QuotaUsed = dailyUnits - 20
	if err := y.Add(bg, a); !errors.As(err, &later) || time.Until(later.Until) > 25*time.Hour {
		t.Errorf("own limit: %v", err)
	}
	cfg.QuotaUsed = 0
	fail = "quotaExceeded"
	if err := y.Add(bg, a); !errors.As(err, &later) {
		t.Errorf("Google's limit: %v", err)
	}
	var no *Refused
	fail = "publisherNotFound"
	if err := y.Add(bg, a); !errors.As(err, &no) {
		t.Errorf("missing channel: %v", err)
	}
	cfg.Expires, cfg.Refresh = 0, "revoked"
	if _, err := y.List(bg); !errors.Is(err, ErrAuth) {
		t.Errorf("revoked: %v", err)
	}
}

func TestTubeShelfWatched(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch key := r.Header.Get("Authorization"); {
		case r.URL.Path != "/api/watched" || key == "Bearer old":
			http.NotFound(w, r)
		case key == "Bearer page":
			fmt.Fprint(w, "<html>")
		case key == "Bearer none":
			w.Header().Set("ETag", `"0"`)
			fmt.Fprint(w, "[]")
		case r.Header.Get("If-None-Match") == `W/"1"`:
			w.WriteHeader(http.StatusNotModified)
		default:
			w.Header().Set("ETag", `W/"1"`)
			fmt.Fprint(w, `[{"id":"aaaaaaaaaaa","title":"A","channelId":"UC","channel":"C","duration":61,"watchedAt":100}]`)
		}
	}))
	defer srv.Close()
	ask := func(key, tag string) ([]Video, string, error) {
		return open(t, "tubeshelf", &Config{URL: srv.URL, Key: key}).(Watcher).Watched(bg, tag)
	}
	list, tag, err := ask("good", "")
	if err != nil || tag != `W/"1"` || len(list) != 1 || list[0] != (Video{"aaaaaaaaaaa", "A", "UC", "C", 61, 100}) {
		t.Errorf("first answer: %+v %q %v", list, tag, err)
	}
	if list, again, err := ask("good", tag); list != nil || again != tag || err != nil {
		t.Errorf("unchanged: %+v %q %v", list, again, err)
	}
	if list, _, err := ask("none", ""); list == nil || len(list) != 0 || err != nil {
		t.Errorf("nothing watched must differ from nothing changed: %#v %v", list, err)
	}
	for key, want := range map[string]string{"old": "too old", "page": "could not be read"} {
		if list, _, err := ask(key, ""); list != nil || err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v %v", key, list, err)
		}
	}
}
