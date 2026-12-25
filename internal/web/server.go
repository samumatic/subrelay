// Package web serves the app, the small JSON API and channel pictures.
package web

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/samumatic/subrelay/internal/auth"
	"github.com/samumatic/subrelay/internal/db"
	"github.com/samumatic/subrelay/internal/places"
	"github.com/samumatic/subrelay/internal/relay"
	"github.com/samumatic/subrelay/internal/yt"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

const (
	sessionCookie = "subrelay_session"
	flashCookie   = "subrelay_flash"
)

// Server holds what the handlers need.
type Server struct {
	DB      *sql.DB
	Lib     *relay.Library
	Store   *relay.Store
	Sync    *relay.Syncer
	YT      *yt.Client
	Clients places.Clients
	Secret  auth.Secret
	DataDir string
	Version string
	// TrustProxy takes visitors' addresses from X-Forwarded-For.
	TrustProxy bool

	pages    map[string]*template.Template
	assetVer string
	logins   limiter
	devices  devices
	pictures pictures
}

type ctxKey struct{}

func (s *Server) user(r *http.Request) *auth.User {
	u, _ := r.Context().Value(ctxKey{}).(*auth.User)
	return u
}

// Handler builds the routes. Call once.
func (s *Server) Handler() (http.Handler, error) {
	if err := s.loadTemplates(); err != nil {
		return nil, err
	}
	static, err := fs.Sub(staticFS, "static")
	if err != nil {
		return nil, err
	}
	s.assetVer = hashFS(static)
	s.pictures.init(s.DataDir)

	mux := http.NewServeMux()
	health := func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) }
	mux.HandleFunc("GET /healthz", health)
	mux.HandleFunc("GET /api/health", health)
	mux.Handle("GET /static/", http.StripPrefix("/static/", cacheForever(http.FileServerFS(static))))
	mux.HandleFunc("GET /manifest.webmanifest", s.manifest)
	mux.HandleFunc("GET /login", s.loginPage)
	mux.HandleFunc("POST /login", s.login)
	mux.HandleFunc("GET /setup", s.setupPage)
	mux.HandleFunc("POST /setup", s.setup)
	mux.HandleFunc("GET /register", s.registerPage)
	mux.HandleFunc("POST /register", s.register)
	mux.HandleFunc("GET /join/{token}", s.joinPage)
	mux.HandleFunc("POST /join/{token}", s.useLink)
	mux.HandleFunc("GET /login/{provider}", s.oidcStart)
	mux.HandleFunc("GET "+auth.CallbackPath+"{provider}", s.oidcCallback)
	mux.HandleFunc("GET /list/{token}", s.readerList)
	mux.HandleFunc("GET /", s.notFound)

	page := func(pattern string, h http.HandlerFunc) { mux.Handle(pattern, s.requireUser(h)) }
	page("GET /{$}", s.boardPage)
	page("GET /pulse", s.pulse)
	page("GET /avatar/{id}", s.avatar)
	page("POST /logout", s.logout)
	page("POST /channels", s.addChannel)
	page("GET /channels", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/", http.StatusSeeOther) })
	page("POST /channels/bulk", s.bulk)
	page("GET /channels/{id}", s.channelPage)
	page("POST /channels/{id}/groups", s.saveGroups)
	page("POST /channels/{id}/remove", s.removeChannel)
	page("POST /channels/{id}/done/{place}", s.doneByHand)
	page("POST /groups", s.editGroup)

	page("GET /watched", s.watchedPage)
	page("POST /watched/{id}/remove", s.unwatch)
	page("POST /watched/restore", s.rewatch)
	page("POST /watched/clear", s.clearWatched)

	page("GET /places", s.placesPage)
	page("GET /connect/{kind}", s.newPlacePage)
	page("POST /connect/{kind}", s.newPlace)
	page("GET /connect/invidious/back", s.invidiousBack)
	page("GET /connect/youtube/code", s.youTubeCode)
	page("GET /connect/youtube/status", s.youTubeStatus)
	page("GET /places/{id}", s.placePage)
	page("POST /places/{id}", s.savePlace)
	page("GET /places/{id}/start", s.startPage)
	page("POST /places/{id}/start", s.start)
	page("POST /places/{id}/sync", s.syncNow)
	page("POST /places/{id}/retry", s.retry)
	page("POST /places/{id}/pause", s.pause)
	page("POST /places/{id}/connection", s.saveConnection)
	page("POST /places/{id}/link", s.newLink)
	page("POST /places/{id}/file", s.placeFile)
	page("POST /places/{id}/takeback", s.takeBack)
	page("POST /places/{id}/tidied", s.tidied)
	page("POST /places/{id}/delete", s.deletePlace)

	page("POST /files", s.upload)
	page("GET /files/{format}", s.download)
	page("GET /reviews/{id}", s.reviewPage)
	page("POST /reviews/{id}", s.decide)
	page("GET /activity", s.activityPage)
	page("POST /activity/{id}/undo", s.undo)

	page("GET /settings", s.settingsPage)
	page("GET /settings/profile", s.settingsForm("profile"))
	page("POST /settings/profile", s.saveProfile)
	page("POST /settings/theme", s.saveTheme)
	page("GET /settings/password", s.settingsForm("password"))
	page("POST /settings/password", s.changePassword)
	page("POST /settings/devices", s.signOutOthers)
	page("GET /settings/delete", s.settingsForm("delete"))
	page("POST /settings/delete", s.deleteAccount)
	page("GET /settings/keys", s.settingsForm("key"))
	page("POST /settings/keys", s.addKey)
	page("POST /settings/keys/{id}/delete", s.deleteKey)
	admin := func(pattern string, h http.HandlerFunc) { mux.Handle(pattern, s.requireUser(s.requireAdmin(h))) }
	admin("GET /settings/people", s.peoplePage)
	admin("GET /settings/people/new", s.invitePage)
	admin("POST /settings/people", s.invite)
	admin("GET /settings/people/{id}", s.personPage)
	admin("POST /settings/people/{id}", s.savePerson)
	admin("POST /settings/ways", s.saveWay)
	admin("GET /settings/provider", s.providerPage)
	admin("POST /settings/provider", s.saveProvider)
	admin("GET /settings/instance", s.instancePage)
	admin("POST /settings/instance", s.saveInstance)

	page("POST /share", s.share) // a phone's share sheet, see the manifest

	api := func(pattern string, h http.HandlerFunc) { mux.Handle(pattern, s.requireAPI(h)) }
	api("GET /api/subscriptions", s.apiList)
	api("POST /api/subscriptions", s.apiAdd)
	api("DELETE /api/subscriptions/{id}", s.apiRemove)
	api("GET /api/watched", s.apiWatched)
	api("GET /api/sync/capabilities", s.apiCapabilities)
	api("GET /api/sync/subscriptions", s.apiExport)
	api("POST /api/sync/subscriptions", s.apiImport)
	api("POST /api/imports/auto", s.apiUpload)
	for _, m := range []string{"GET", "POST", "PUT", "PATCH", "DELETE"} {
		mux.HandleFunc(m+" /api/", func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusNotFound, M{"error": "no such endpoint; see docs/api.md in the repository"})
		})
	}

	// Rejects cross-site POSTs (CSRF) using Sec-Fetch-Site and Origin.
	csrf := http.NewCrossOriginProtection()
	return compress(securityHeaders(csrf.Handler(limitBody(s.loadUser(mux))))), nil
}

// M is what templates and JSON answers are given.
type M = map[string]any

func (s *Server) loadTemplates() error {
	funcs := template.FuncMap{
		"icon": func(name string, class ...string) template.HTML {
			return template.HTML(`<svg class="i ` + strings.Join(class, " ") + `" aria-hidden="true"><use href="/static/icons.svg?v=` + s.assetVer + `#` + name + `"/></svg>`)
		},
		"ago": ago, "every": every, "mono": monogram, "hue": hue, "n": count,
		"iso":      func(t int64) string { return time.Unix(t, 0).UTC().Format(time.RFC3339) },
		"join":     strings.Join,
		"sentence": sentence,
		"summary":  relay.Summary,
		"dict": func(kv ...any) M {
			m := M{}
			for i := 0; i+1 < len(kv); i += 2 {
				m[kv[i].(string)] = kv[i+1]
			}
			return m
		},
		"arr": func(v ...any) []any { return v },
	}
	base, err := template.New("base").Funcs(funcs).ParseFS(templateFS, "templates/_*.html")
	if err != nil {
		return err
	}
	names, _ := fs.Glob(templateFS, "templates/[a-z]*.html")
	s.pages = map[string]*template.Template{}
	for _, n := range names {
		t, err := template.Must(base.Clone()).ParseFS(templateFS, n)
		if err != nil {
			return err
		}
		s.pages[strings.TrimSuffix(strings.TrimPrefix(n, "templates/"), ".html")] = t
	}
	return nil
}

// Flash is a message for the next page.
type Flash struct {
	Text  string `json:"t"`
	Bad   bool   `json:"b,omitempty"`
	Undo  int64  `json:"u,omitempty"` // history entry the message offers to take back
	Video string `json:"v,omitempty"` // watched video the message offers to put back
	Go    string `json:"g,omitempty"`
	Label string `json:"l,omitempty"`
}

func (s *Server) flash(w http.ResponseWriter, r *http.Request, f Flash) {
	raw, _ := json.Marshal(f)
	http.SetCookie(w, &http.Cookie{Name: flashCookie, Value: s.Secret.For(flashCookie).Seal(string(raw)), Path: "/", HttpOnly: true,
		Secure: isHTTPS(r), SameSite: http.SameSiteLaxMode, MaxAge: 60})
}

func (s *Server) takeFlash(w http.ResponseWriter, r *http.Request) *Flash {
	c, err := r.Cookie(flashCookie)
	if err != nil {
		return nil
	}
	http.SetCookie(w, &http.Cookie{Name: flashCookie, Path: "/", HttpOnly: true, Secure: isHTTPS(r), SameSite: http.SameSiteLaxMode, MaxAge: -1})
	raw, err := s.Secret.For(flashCookie).Open(c.Value)
	if err != nil {
		return nil
	}
	var f Flash
	if json.Unmarshal([]byte(raw), &f) != nil {
		return nil
	}
	f.Text = sentence(f.Text)
	return &f
}

// done sends the browser to the next page. app.js, which sends some forms by
// itself, gets the address in a header, so that it does not load the page twice.
func (s *Server) done(w http.ResponseWriter, r *http.Request, to, text string) {
	part := r.Header.Get("X-Part")
	if text != "" && part != "now" { // a switch shows its new state itself
		s.flash(w, r, Flash{Text: text})
	}
	if part != "" {
		w.Header().Set("X-Go", to)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, to string, err error) {
	s.flash(w, r, Flash{Text: err.Error(), Bad: true})
	if r.Header.Get("X-Part") != "" {
		w.Header().Set("X-Go", to)
		w.WriteHeader(http.StatusConflict)
		return
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// from is the page a form was sent from, or fallback.
func from(r *http.Request, fallback string) string {
	if ref, err := url.Parse(r.Referer()); err == nil && ref.Host == r.Host && ref.Path != "" {
		return ref.RequestURI()
	}
	return fallback
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, page string, data M) {
	s.renderStatus(w, r, http.StatusOK, page, data)
}

func (s *Server) renderStatus(w http.ResponseWriter, r *http.Request, status int, page string, data M) {
	if data == nil {
		data = M{}
	}
	u := s.user(r)
	data["User"], data["Page"], data["V"], data["Version"] = u, page, s.assetVer, s.Version
	data["Theme"] = "system"
	block := "layout"
	if r.Header.Get("X-Part") != "" { // app.js puts the page in a dialog, or refreshes it
		block = "main"
	} else {
		data["Flash"] = s.takeFlash(w, r)
	}
	if u != nil {
		data["Theme"] = u.Theme
		if block == "layout" {
			data["HasWatched"] = page == "watched" || s.Lib.HasWatched(u.ID)
			if page == "board" || page == "places" || page == "place" || page == "watched" {
				data["Beat"], _ = s.beat(u.ID)
			}
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	// no-cache, not no-store: the browser may keep the page for Back but asks again on a normal visit.
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("Vary", "X-Part")
	w.WriteHeader(status)
	if err := s.pages[page].ExecuteTemplate(w, block, data); err != nil {
		slog.Error("render", "page", page, "err", err)
	}
}

func (s *Server) broken(w http.ResponseWriter, r *http.Request, err error) {
	slog.Error("request", "path", r.URL.Path, "err", err)
	http.Error(w, "SubRelay could not do that. The reason is in the server log.", http.StatusInternalServerError)
}

func (s *Server) notFound(w http.ResponseWriter, r *http.Request) {
	s.renderStatus(w, r, http.StatusNotFound, "notfound", nil)
}

func hashFS(f fs.FS) string {
	h := sha256.New()
	fs.WalkDir(f, ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			b, _ := fs.ReadFile(f, p)
			h.Write([]byte(p))
			h.Write(b)
		}
		return nil
	})
	return hex.EncodeToString(h.Sum(nil))[:10]
}

func cacheForever(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Asset addresses carry ?v=<content hash>, so they can be cached for good.
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		h.ServeHTTP(w, r)
	})
}

func securityHeaders(h http.Handler) http.Handler {
	// form-action is left out: Chromium applies it to redirects too, which
	// would break the way to an Invidious server.
	const csp = "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'"
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", csp)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		h.ServeHTTP(w, r)
	})
}

const maxForm = 2 << 20

// limitBody keeps forms small, also those of people who are not signed in.
// The few addresses that take files set their own limit.
func limitBody(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch p := r.URL.Path; {
		case p == "/files", p == "/share", p == "/api/imports/auto", p == "/api/sync/subscriptions",
			strings.HasPrefix(p, "/places/") && strings.HasSuffix(p, "/file"):
		default:
			r.Body = http.MaxBytesReader(w, r.Body, maxForm)
		}
		h.ServeHTTP(w, r)
	})
}

func publicURL() string {
	for _, k := range []string{"SUBRELAY_URL", "APP_URL"} { // APP_URL: the name in SubRelay 1
		if v := strings.TrimRight(os.Getenv(k), "/"); v != "" {
			return v
		}
	}
	return ""
}

func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" || strings.HasPrefix(publicURL(), "https://")
}

// baseURL is the public origin, used for links and redirects back to SubRelay.
func baseURL(r *http.Request) string {
	if v := publicURL(); v != "" {
		return v
	}
	if isHTTPS(r) {
		return "https://" + r.Host
	}
	return "http://" + r.Host
}

func (s *Server) setSession(w http.ResponseWriter, r *http.Request, tok string) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: tok, Path: "/", HttpOnly: true,
		Secure: isHTTPS(r), SameSite: http.SameSiteLaxMode, MaxAge: int(auth.SessionTTL.Seconds())})
}

func (s *Server) loadUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie(sessionCookie); err == nil {
			if u, renew, err := auth.SessionUser(s.DB, c.Value); err == nil {
				if renew {
					s.setSession(w, r, c.Value)
				}
				r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, u))
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) requireUser(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case s.user(r) != nil:
			next(w, r)
		case r.Header.Get("X-Part") != "" || r.URL.Path == "/pulse":
			http.Error(w, "sign in first", http.StatusUnauthorized)
		case auth.UserCount(s.DB) == 0:
			http.Redirect(w, r, "/setup", http.StatusSeeOther)
		case r.Method == http.MethodGet && r.URL.Path != "/":
			http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
		default:
			http.Redirect(w, r, "/login", http.StatusSeeOther)
		}
	})
}

func (s *Server) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.user(r).IsAdmin {
			s.notFound(w, r)
			return
		}
		next(w, r)
	}
}

// requireAPI accepts a session or an API key (Bearer or X-API-Key).
func (s *Server) requireAPI(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.user(r) == nil {
			key := strings.TrimSpace(r.Header.Get("X-API-Key"))
			if key == "" {
				key = strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
			}
			u, err := auth.APIKeyUser(s.DB, key)
			if err != nil {
				writeJSON(w, http.StatusUnauthorized, M{"error": "send an API key as a Bearer token; make one under Settings, API keys"})
				return
			}
			r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, u))
		}
		next(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// localPath returns p if it is a path on this site, else "/". Browsers drop
// tabs and newlines from addresses and read a backslash as a slash.
func localPath(p string) string {
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") ||
		strings.ContainsFunc(p, func(r rune) bool { return r == '\\' || unicode.IsControl(r) }) {
		return "/"
	}
	if u, err := url.Parse(p); err != nil || u.Scheme != "" || u.Host != "" {
		return "/"
	}
	return p
}

// clientIP is what sign-in attempts are counted by. For IPv6 it is the
// network, because one customer has a whole /64 to pick addresses from.
func (s *Server) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if f := r.Header.Get("X-Forwarded-For"); s.TrustProxy && f != "" {
		// The last entry is the one the proxy added; earlier ones come from the client.
		host = strings.TrimSpace(f[strings.LastIndex(f, ",")+1:])
	}
	if ip, err := netip.ParseAddr(host); err == nil && ip.Is6() && !ip.Is4In6() {
		if net, err := ip.WithZone("").Prefix(64); err == nil {
			return net.String()
		}
	}
	return host
}

// limiter allows a few attempts per client in a time window.
type limiter struct {
	mu   sync.Mutex
	hits map[string][]time.Time
}

const limiterMax, limiterWindow = 10, 5 * time.Minute

func expired(t time.Time) bool { return time.Since(t) >= limiterWindow }

// take counts an attempt, or reports false when there were too many.
func (l *limiter) take(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.hits) > 10000 {
		maps.DeleteFunc(l.hits, func(_ string, at []time.Time) bool { return expired(at[len(at)-1]) })
	}
	if l.hits == nil || len(l.hits) > 100000 { // memory comes first
		l.hits = map[string][]time.Time{}
	}
	at := slices.DeleteFunc(l.hits[key], expired)
	ok := len(at) < limiterMax
	if ok {
		at = append(at, time.Now())
	}
	l.hits[key] = at
	return ok
}

// giveBack forgets an attempt that turned out well.
func (l *limiter) giveBack(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if at := l.hits[key]; len(at) > 1 {
		l.hits[key] = at[:len(at)-1]
	} else {
		delete(l.hits, key)
	}
}

var errTooMany = errors.New("too many attempts; wait a few minutes")

func ago(t int64) string {
	d := time.Since(time.Unix(t, 0))
	switch {
	case t == 0:
		return "never"
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return count(int(d.Hours()), "hour") + " ago"
	case d < 60*24*time.Hour:
		return count(int(d.Hours()/24), "day") + " ago"
	}
	return count(int(d.Hours()/24/30), "month") + " ago"
}

// count is a number with its word: 1 channel, 2 channels.
func count(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	if stem, ok := strings.CutSuffix(word, "ry"); ok { // entry, entries
		word = stem + "rie"
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// zone is the browser's time zone, which app.js leaves in a cookie.
func zone(r *http.Request) *time.Location {
	if c, err := r.Cookie("tz"); err == nil {
		if name, err := url.QueryUnescape(c.Value); err == nil && len(name) < 64 && name != "" {
			if l, err := time.LoadLocation(name); err == nil {
				return l
			}
		}
	}
	return time.Local
}

// monogram stands in for a missing picture: the first letters of two words.
func monogram(title string) string {
	var out []rune
	start := true
	for _, r := range title {
		word := unicode.IsLetter(r) || unicode.IsDigit(r)
		if word && start {
			if out = append(out, unicode.ToUpper(r)); len(out) == 2 {
				break
			}
		}
		start = !word && r != '\'' && r != '’'
	}
	if len(out) == 0 {
		return "?"
	}
	return string(out)
}

// hue picks one of twelve colors for a channel's monogram.
func hue(id string) int {
	h := 0
	for _, b := range []byte(id) {
		h = (h*31 + int(b)) % 9973
	}
	return h % 12
}

// sentence gives a message a capital first letter and a full stop.
func sentence(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	r := []rune(s)
	r[0] = unicode.ToUpper(r[0])
	s = string(r)
	if !strings.ContainsAny(s[len(s)-1:], ".!?") {
		s += "."
	}
	return s
}

func (s *Server) setting(key string) string { return db.Setting(s.DB, key) }
