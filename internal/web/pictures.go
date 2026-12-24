package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/samumatic/subrelay/internal/yt"
)

// pictures keeps channel pictures on disk, so browsers never contact Google.
type pictures struct {
	dir   string
	hc    *http.Client
	slots chan struct{}
}

func (p *pictures) init(dataDir string) {
	p.dir = filepath.Join(dataDir, "pictures")
	p.hc = &http.Client{Timeout: 15 * time.Second}
	p.slots = make(chan struct{}, 4)
}

var reSize = regexp.MustCompile(`=s\d+`)

// small asks Google for a 96 pixel version. Only Google's picture hosts are allowed.
func small(address string) string {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.Host != "yt3.ggpht.com" && u.Host != "yt3.googleusercontent.com" {
		return ""
	}
	return reSize.ReplaceAllString(address, "=s96")
}

func (p *pictures) fetch(ctx context.Context, id, address string) error {
	address = small(address)
	if address == "" {
		return errors.New("not a YouTube picture")
	}
	select {
	case p.slots <- struct{}{}:
		defer func() { <-p.slots }()
	case <-ctx.Done():
		return ctx.Err()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	res, err := p.hc.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || !strings.HasPrefix(res.Header.Get("Content-Type"), "image/") {
		return errors.New("no picture: " + res.Status)
	}
	if err := os.MkdirAll(p.dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(p.dir, ".new-*")
	if err != nil {
		return err
	}
	_, err = io.Copy(f, io.LimitReader(res.Body, 512<<10))
	if err = errors.Join(err, f.Close()); err == nil {
		err = os.Rename(f.Name(), filepath.Join(p.dir, id))
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

func (s *Server) avatar(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !yt.IsChannelID(id) {
		http.NotFound(w, r)
		return
	}
	file := filepath.Join(s.pictures.dir, id)
	if _, err := os.Stat(file); err != nil {
		var address string
		s.DB.QueryRow(`SELECT avatar_url FROM channels WHERE id = ?`, id).Scan(&address)
		if err := s.pictures.fetch(r.Context(), id, address); err != nil {
			// Not cached for long: the caretaker may find a new address.
			w.Header().Set("Cache-Control", "private, max-age=600")
			http.Error(w, "no picture", http.StatusNotFound)
			return
		}
	}
	f, err := os.Open(file)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeContent(w, r, "", st.ModTime(), f)
}

const (
	refreshAfter = 30 * 24 * time.Hour
	lookPause    = 4 * time.Second
)

// Caretaker looks channels up on YouTube one by one: right away when a name or
// picture is missing, and about once a month to notice new names and channels
// that are gone.
func (s *Server) Caretaker(ctx context.Context) {
	for {
		pause := lookPause
		if !s.careForOne(ctx) {
			pause = time.Minute
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
	}
}

func (s *Server) careForOne(ctx context.Context) bool {
	now := time.Now()
	var id, avatar string
	err := s.DB.QueryRow(`SELECT id, avatar_url FROM channels WHERE retry_at < ? AND id IN (SELECT channel_id FROM subs)
		AND checked_at < ?
		ORDER BY title = id DESC, checked_at LIMIT 1`, now.Unix(), now.Add(-refreshAfter).Unix()).Scan(&id, &avatar)
	if err != nil {
		return false
	}
	ch, err := s.YT.Resolve(ctx, id)
	switch {
	case errors.Is(err, yt.ErrNotFound):
		s.DB.Exec(`UPDATE channels SET gone = 1, checked_at = ?, retry_at = ? WHERE id = ?`, now.Unix(), now.Add(7*24*time.Hour).Unix(), id)
	case ctx.Err() != nil:
		return false
	case err != nil:
		slog.Warn("looking up a channel", "id", id, "err", err)
		s.DB.Exec(`UPDATE channels SET retry_at = ? WHERE id = ?`, now.Add(6*time.Hour).Unix(), id)
		return false // probably YouTube, not the channel: take a longer break
	default:
		s.DB.Exec(`UPDATE channels SET gone = 0, checked_at = ?, title = ?, avatar_url = ? WHERE id = ?`, now.Unix(), ch.Title, ch.Thumbnail, id)
		if ch.Thumbnail != avatar {
			os.Remove(filepath.Join(s.pictures.dir, id))
		}
	}
	return true
}

// Prune deletes pictures of channels nobody follows any more.
func (s *Server) Prune() {
	entries, err := os.ReadDir(s.pictures.dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		var n int
		if s.DB.QueryRow(`SELECT count(*) FROM subs WHERE channel_id = ?`, e.Name()).Scan(&n) == nil && n == 0 {
			os.Remove(filepath.Join(s.pictures.dir, e.Name()))
		}
	}
}

func (s *Server) manifest(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "public, max-age=86400")
	icon := func(name, size, purpose string) M {
		return M{"src": "/static/" + name + "?v=" + s.assetVer, "sizes": size, "type": map[bool]string{true: "image/svg+xml", false: "image/png"}[strings.HasSuffix(name, "svg")], "purpose": purpose}
	}
	w.Header().Set("Content-Type", "application/manifest+json")
	json.NewEncoder(w).Encode(M{"name": "SubRelay", "short_name": "SubRelay", "id": "/", "start_url": "/", "display": "standalone",
		"background_color": "#121412", "theme_color": "#121412", "description": "One list of YouTube subscriptions, the same everywhere.",
		"icons": []M{icon("icon.svg", "any", "any"), icon("icon-192.png", "192x192", "any"), icon("icon-512.png", "512x512", "any"), icon("icon-mask.png", "512x512", "maskable")},
		// Android shares links from the YouTube app as text, and exported files as files.
		"share_target": M{"action": "/share", "method": "POST", "enctype": "multipart/form-data", "params": M{"title": "title", "text": "text", "url": "url",
			"files": []M{{"name": "file", "accept": []string{".json", ".db", ".csv", ".opml", ".xml", ".zip", ".txt", "application/json", "application/zip", "application/octet-stream", "text/csv", "text/xml", "text/plain"}}}}}})
}
