package yt

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

const id = "UCaaaaaaaaaaaaaaaaaaaaaa"

func TestResolve(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oembed":
			if r.URL.Query().Get("url") != "https://www.youtube.com/watch?v=dQw4w9WgXcQ" {
				t.Errorf("oembed for %s", r.URL.Query().Get("url"))
			}
			fmt.Fprint(w, `{"title":"x","author_url":"https://www.youtube.com/@alpha"}`)
		case "/@alpha", "/channel/" + id, "/alpha", "/c/alpha":
			fmt.Fprint(w, `<link rel="canonical" href="https://www.youtube.com/channel/`+id+`"><meta property="og:title" content="Alpha &amp; co"><meta property="og:image" content="https://yt3.googleusercontent.com/x=s900">`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := New()
	c.BaseURL = srv.URL
	for _, in := range []string{id, "@alpha", "youtube.com/@alpha/videos", "https://m.youtube.com/c/alpha", "https://www.youtube.com/alpha?x=1",
		"https://youtu.be/dQw4w9WgXcQ?si=1", "https://www.youtube.com/shorts/dQw4w9WgXcQ", "https://www.youtube.com/watch?v=dQw4w9WgXcQ&t=3"} {
		ch, err := c.Resolve(context.Background(), in)
		if err != nil || ch.ID != id || ch.Title != "Alpha & co" {
			t.Errorf("%s: %+v, %v", in, ch, err)
		}
		if !LooksLikeLink(in) {
			t.Errorf("%s does not look like a link", in)
		}
	}
	if _, err := c.Resolve(context.Background(), "@nobody"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing channel: %v", err)
	}
	for _, in := range []string{"alpha", "https://example.com/@alpha", "https://www.youtube.com/playlist?list=x", "cooking for two"} {
		if LooksLikeLink(in) {
			t.Errorf("%q looks like a link", in)
		}
	}
}
