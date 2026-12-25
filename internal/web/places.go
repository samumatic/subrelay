package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/samumatic/subrelay/internal/auth"
	"github.com/samumatic/subrelay/internal/places"
	"github.com/samumatic/subrelay/internal/relay"
)

func (s *Server) placesPage(w http.ResponseWriter, r *http.Request) {
	u := s.user(r)
	chans, err := s.Lib.Channels(u.ID)
	if err != nil {
		s.broken(w, r, err)
		return
	}
	views, err := s.views(u.ID, chans)
	if err != nil {
		s.broken(w, r, err)
		return
	}
	s.render(w, r, "places", M{"Views": views, "Total": len(chans), "Kinds": offers(views)})
}

// place loads the place a request is about; it answers the request itself when there is none.
func (s *Server) place(w http.ResponseWriter, r *http.Request) *relay.Place {
	p, err := s.Store.Place(s.user(r).ID, r.PathValue("id"))
	if errors.Is(err, relay.ErrNoPlace) {
		if r.Method == http.MethodGet {
			s.notFound(w, r)
		} else {
			s.fail(w, r, "/places", err)
		}
		return nil
	}
	if err != nil {
		s.broken(w, r, err)
		return nil
	}
	return p
}

func (s *Server) placePage(w http.ResponseWriter, r *http.Request) {
	p := s.place(w, r)
	if p == nil {
		return
	}
	u := s.user(r)
	chans, err := s.Lib.Channels(u.ID)
	if err != nil {
		s.broken(w, r, err)
		return
	}
	reviews, err := s.Sync.Reviews(u.ID)
	if err != nil {
		s.broken(w, r, err)
		return
	}
	v, err := s.view(p, chans, reviews)
	if err != nil {
		s.broken(w, r, err)
		return
	}
	var missing, refused, left []relay.Channel
	for _, c := range chans {
		switch v.Cells[c.ID] {
		case cellMiss, cellGo, cellIdle:
			missing = append(missing, c)
		case cellNo:
			refused = append(refused, c)
		}
	}
	if !p.Kind.Live {
		if left, err = s.Store.Leftovers(p); err != nil {
			s.broken(w, r, err)
			return
		}
	}
	events, err := s.Lib.Events(u.ID, p.ID, 0, 8)
	if err != nil {
		s.broken(w, r, err)
		return
	}
	g, _ := guide(p.Kind.ID)
	link := ""
	if p.Config.Link != "" {
		link = baseURL(r) + "/list/" + p.Config.Link
	}
	s.render(w, r, "place", M{"P": v, "G": g, "Missing": missing, "Refusals": refused, "Left": left, "Total": len(chans), "Link": link,
		"Days": s.days(events, zone(r), map[string]string{p.ID: glyph(p.Kind.ID)}), "Every": s.every(p.Kind.ID), "HasGroups": hasAnyGroup(chans)})
}

func hasAnyGroup(chans []relay.Channel) bool {
	for _, c := range chans {
		if len(c.Groups) > 0 {
			return true
		}
	}
	return false
}

func (s *Server) every(kind string) string {
	d := s.Sync.Every(kind)
	if d%time.Hour == 0 {
		if d == time.Hour {
			return "every hour"
		}
		return "every " + count(int(d.Hours()), "hour")
	}
	return "every " + count(int(d.Minutes()), "minute")
}

func (s *Server) newPlacePage(w http.ResponseWriter, r *http.Request) {
	g, ok := guide(r.PathValue("kind"))
	if !ok {
		s.notFound(w, r)
		return
	}
	s.connectForm(w, r, g, M{})
}

func (s *Server) connectForm(w http.ResponseWriter, r *http.Request, g Guide, data M) {
	data["G"] = g
	s.render(w, r, "connect", data)
}

// newPlace adds a place. Live ones are tried first, and start only after the
// person has seen what the first sync would do.
func (s *Server) newPlace(w http.ResponseWriter, r *http.Request) {
	u := s.user(r)
	g, ok := guide(r.PathValue("kind"))
	if !ok {
		s.notFound(w, r)
		return
	}
	p := &relay.Place{UserID: u.ID, Kind: g.Kind, Name: g.Name, Removals: true}
	switch g.ID {
	case "tubeshelf", "invidious":
		s.newServer(w, r, g, p)
	case "youtube":
		s.newYouTube(w, r, g, "")
	case "reader":
		p.Direction = "out"
		p.Config.Link = auth.NewToken()
		if err := s.Store.Add(p); err != nil {
			s.broken(w, r, err)
			return
		}
		s.DB.Exec(`INSERT INTO links (id, place_id, token_hash) VALUES (?, ?, ?)`, auth.NewID(), p.ID, auth.HashToken(p.Config.Link))
		s.done(w, r, "/places/"+p.ID, "")
	default:
		if err := s.Store.Add(p); err != nil {
			s.broken(w, r, err)
			return
		}
		s.done(w, r, "/places/"+p.ID, "")
	}
}

func (s *Server) newServer(w http.ResponseWriter, r *http.Request, g Guide, p *relay.Place) {
	again := M{"URL": r.FormValue("url")}
	address, err := places.CleanURL(r.FormValue("url"))
	if err != nil {
		again["Err"] = sentence(err.Error())
		s.connectForm(w, r, g, again)
		return
	}
	p.Config = places.Config{URL: address, Key: strings.TrimSpace(r.FormValue("key"))}
	if p.Config.Key == "" {
		if g.ID == "invidious" {
			s.toInvidious(w, r, address, "")
			return
		}
		again["Err"] = "Paste the API key too."
		s.connectForm(w, r, g, again)
		return
	}
	if err := s.try(r.Context(), p); err != nil {
		again["Err"] = connectError(err)
		if !errors.Is(err, places.ErrAuth) { // the address was wrong: do not ask for the key again
			again["Key"] = p.Config.Key
		}
		s.connectForm(w, r, g, again)
		return
	}
	s.adopt(w, r, p)
}

func connectError(err error) string {
	if errors.Is(err, places.ErrAuth) {
		return "That server answers, but does not accept the key. Check that it is complete and still valid."
	}
	return sentence(err.Error())
}

func (s *Server) try(ctx context.Context, p *relay.Place) error {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	remote, err := s.Clients.Open(p.Kind.ID, &p.Config)
	if err != nil {
		return err
	}
	_, err = remote.List(ctx)
	return err
}

// adopt stores a new live place, paused until the person has seen the first look.
func (s *Server) adopt(w http.ResponseWriter, r *http.Request, p *relay.Place) {
	if err := s.Store.Add(p); err != nil {
		s.broken(w, r, err)
		return
	}
	p.Paused = true
	if err := s.Store.Save(p); err != nil {
		s.broken(w, r, err)
		return
	}
	http.Redirect(w, r, "/places/"+p.ID+"/start", http.StatusSeeOther)
}

const askCookie = "subrelay_ask"

// toInvidious sends the browser to the server's own page, where the user
// allows SubRelay to manage subscriptions. place is set when reconnecting.
func (s *Server) toInvidious(w http.ResponseWriter, r *http.Request, address, place string) {
	http.SetCookie(w, &http.Cookie{Name: askCookie, Value: s.Secret.For(askCookie).Seal(address + "\n" + place), Path: "/connect/invidious", HttpOnly: true,
		Secure: isHTTPS(r), SameSite: http.SameSiteLaxMode, MaxAge: 900})
	http.Redirect(w, r, places.InvidiousAuthorize(address, baseURL(r)+"/connect/invidious/back"), http.StatusSeeOther)
}

func (s *Server) invidiousBack(w http.ResponseWriter, r *http.Request) {
	const form = "/connect/invidious"
	c, err := r.Cookie(askCookie)
	if err != nil {
		s.fail(w, r, form, errors.New("that took too long; try again"))
		return
	}
	http.SetCookie(w, &http.Cookie{Name: askCookie, Path: form, MaxAge: -1})
	plain, err := s.Secret.For(askCookie).Open(c.Value)
	token := r.URL.Query().Get("token")
	if err != nil || token == "" {
		s.fail(w, r, form, errors.New("the server sent no token back; try again"))
		return
	}
	address, id, _ := strings.Cut(plain, "\n")
	g, _ := guide("invidious")
	p := &relay.Place{UserID: s.user(r).ID, Kind: g.Kind, Name: g.Name, Removals: true}
	if id != "" {
		if p, err = s.Store.Place(s.user(r).ID, id); err != nil {
			s.fail(w, r, "/places", err)
			return
		}
	}
	p.Config = places.Config{URL: address, Key: token}
	if err := s.try(r.Context(), p); err != nil {
		s.fail(w, r, form, errors.New(connectError(err)))
		return
	}
	if id != "" {
		s.reconnected(w, r, p)
		return
	}
	s.adopt(w, r, p)
}

func (s *Server) reconnected(w http.ResponseWriter, r *http.Request, p *relay.Place) {
	p.NeedsAuth, p.Fails, p.LastError = false, 0, ""
	if err := s.Store.Save(p); err != nil {
		s.broken(w, r, err)
		return
	}
	s.Sync.Soon(p.ID)
	s.done(w, r, "/places/"+p.ID, p.Name+" is connected again")
}

// saveConnection changes the address or key of a live place.
func (s *Server) saveConnection(w http.ResponseWriter, r *http.Request) {
	p := s.place(w, r)
	if p == nil {
		return
	}
	back := "/places/" + p.ID + "#connection"
	switch p.Kind.ID {
	case "youtube":
		g, _ := guide("youtube")
		s.newYouTube(w, r, g, p.ID)
		return
	case "tubeshelf", "invidious":
	default:
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	address, err := places.CleanURL(r.FormValue("url"))
	if err != nil {
		s.fail(w, r, back, err)
		return
	}
	key := strings.TrimSpace(r.FormValue("key"))
	if key == "" && p.Kind.ID == "invidious" {
		s.toInvidious(w, r, address, p.ID)
		return
	}
	if key == "" && address != p.Config.URL { // never send a stored key to a new address
		s.fail(w, r, back, errors.New("paste the API key again when the address changes"))
		return
	}
	if key != "" {
		p.Config.Key = key
	}
	p.Config.URL = address
	if err := s.try(r.Context(), p); err != nil {
		s.fail(w, r, back, errors.New(connectError(err)))
		return
	}
	s.reconnected(w, r, p)
}

// devices are Google sign-ins waiting for a person to type the code.
type devices struct {
	mu   sync.Mutex
	open map[string]*device // by user
}

type device struct {
	code  places.DeviceCode
	cfg   places.Config
	place string // set when reconnecting
	until time.Time
	next  time.Time
}

func (d *devices) get(user string) *device {
	d.mu.Lock()
	defer d.mu.Unlock()
	if x := d.open[user]; x != nil && time.Now().Before(x.until) {
		return x
	}
	delete(d.open, user)
	return nil
}

func (d *devices) set(user string, x *device) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.open == nil {
		d.open = map[string]*device{}
	}
	if x == nil {
		delete(d.open, user)
	} else {
		d.open[user] = x
	}
}

func (s *Server) newYouTube(w http.ResponseWriter, r *http.Request, g Guide, place string) {
	cfg := places.Config{ClientID: strings.TrimSpace(r.FormValue("client")), ClientSecret: strings.TrimSpace(r.FormValue("secret"))}
	if place != "" && cfg.ClientSecret == "" {
		p, err := s.Store.Place(s.user(r).ID, place)
		if err != nil {
			s.fail(w, r, "/places", err)
			return
		}
		if cfg.ClientID == "" || cfg.ClientID == p.Config.ClientID {
			cfg = places.Config{ClientID: p.Config.ClientID, ClientSecret: p.Config.ClientSecret, QuotaDay: p.Config.QuotaDay, QuotaUsed: p.Config.QuotaUsed}
		}
	}
	var code *places.DeviceCode
	err := errors.New("paste both the client ID and the client secret")
	if cfg.ClientID != "" && cfg.ClientSecret != "" {
		code, err = places.StartDevice(r.Context(), s.Clients.Google, cfg.ClientID)
	}
	if err != nil {
		if place != "" {
			s.fail(w, r, "/places/"+place+"#connection", err)
			return
		}
		s.connectForm(w, r, g, M{"Err": sentence(err.Error()), "Client": cfg.ClientID})
		return
	}
	s.devices.set(s.user(r).ID, &device{code: *code, cfg: cfg, place: place, until: time.Now().Add(time.Duration(code.Expires) * time.Second)})
	http.Redirect(w, r, "/connect/youtube/code", http.StatusSeeOther)
}

func (s *Server) youTubeCode(w http.ResponseWriter, r *http.Request) {
	d := s.devices.get(s.user(r).ID)
	if d == nil {
		s.fail(w, r, "/connect/youtube", errors.New("the code ran out; start again to get a new one"))
		return
	}
	address := d.code.URL
	if u, err := url.Parse(address); err != nil || u.Scheme != "https" {
		address = "https://www.google.com/device"
	}
	s.render(w, r, "code", M{"Code": d.code.UserCode, "URL": address, "Wait": max(d.code.Interval, 5)})
}

// youTubeStatus asks Google once whether the code was confirmed. The page asks
// here until it was, no faster than Google allows.
func (s *Server) youTubeStatus(w http.ResponseWriter, r *http.Request) {
	u := s.user(r)
	d := s.devices.get(u.ID)
	if d == nil {
		writeJSON(w, http.StatusOK, M{"error": "The code ran out. Start again to get a new one."})
		return
	}
	if time.Now().Before(d.next) {
		writeJSON(w, http.StatusOK, M{"wait": true})
		return
	}
	d.next = time.Now().Add(time.Duration(max(d.code.Interval, 5)) * time.Second)
	err := places.FinishDevice(r.Context(), s.Clients.Google, &d.cfg, d.code.Device)
	if errors.Is(err, places.ErrPending) {
		writeJSON(w, http.StatusOK, M{"wait": true})
		return
	}
	if err != nil {
		s.devices.set(u.ID, nil)
		writeJSON(w, http.StatusOK, M{"error": sentence(err.Error())})
		return
	}
	s.devices.set(u.ID, nil)
	to, err := s.youTubeReady(u.ID, d)
	if err != nil {
		writeJSON(w, http.StatusOK, M{"error": sentence(err.Error())})
		return
	}
	writeJSON(w, http.StatusOK, M{"to": to})
}

func (s *Server) youTubeReady(user string, d *device) (string, error) {
	if d.place != "" {
		p, err := s.Store.Place(user, d.place)
		if err != nil {
			return "", err
		}
		p.Config = d.cfg
		p.NeedsAuth, p.Fails, p.LastError = false, 0, ""
		if err := s.Store.Save(p); err != nil {
			return "", err
		}
		s.Sync.Soon(p.ID)
		return "/places/" + p.ID, nil
	}
	kind, _ := places.KindOf("youtube")
	p := &relay.Place{UserID: user, Kind: kind, Name: kind.Name, Removals: true, Config: d.cfg}
	if err := s.Store.Add(p); err != nil {
		return "", err
	}
	p.Paused = true
	return "/places/" + p.ID + "/start", s.Store.Save(p)
}

// startPage shows what the first sync would do before anything happens.
func (s *Server) startPage(w http.ResponseWriter, r *http.Request) {
	p := s.place(w, r)
	if p == nil {
		return
	}
	page := "/places/" + p.ID
	if !p.Kind.Live || p.LastAt > 0 {
		http.Redirect(w, r, page, http.StatusSeeOther)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	before := p.Config
	remote, err := s.Clients.Open(p.Kind.ID, &p.Config)
	var list []places.Entry
	if err == nil {
		list, err = remote.List(ctx)
	}
	if err != nil {
		s.fail(w, r, page, err)
		return
	}
	if p.Config != before {
		s.Store.Save(p)
	}
	set, err := s.Lib.Set(p.UserID)
	if err != nil {
		s.broken(w, r, err)
		return
	}
	both := 0
	var there []places.Entry
	for _, e := range list {
		if _, ok := set[e.ID]; ok {
			both++
		} else {
			there = append(there, e)
		}
	}
	s.render(w, r, "start", M{"P": p, "Glyph": glyph(p.Kind.ID), "There": there, "NThere": len(there), "Both": both, "Here": len(set) - both, "Total": len(set),
		"After": len(set) + len(there), "Quota": p.Kind.ID == "youtube" && len(set)-both > 170})
}

func direction(v string) string {
	if v == "in" || v == "out" {
		return v
	}
	return "both"
}

func (s *Server) start(w http.ResponseWriter, r *http.Request) {
	p := s.place(w, r)
	if p == nil {
		return
	}
	if err := s.Store.SetWatched(p, r.FormValue("watched") == "1"); err != nil {
		s.broken(w, r, err)
		return
	}
	p.Direction, p.Paused = direction(r.FormValue("direction")), false
	if err := s.Store.Save(p); err != nil {
		s.broken(w, r, err)
		return
	}
	s.Sync.Soon(p.ID)
	s.done(w, r, "/", p.Name+" is connected. The first sync is running")
}

func (s *Server) savePlace(w http.ResponseWriter, r *http.Request) {
	p := s.place(w, r)
	if p == nil {
		return
	}
	if name := relay.GroupName(r.FormValue("name")); name != "" {
		p.Name = name
	}
	if p.Kind.Live {
		p.Direction = direction(r.FormValue("direction"))
	}
	if p.Kind.ID != "reader" {
		p.Removals = r.FormValue("removals") == "1"
	}
	if err := s.Store.SetWatched(p, r.FormValue("watched") == "1"); err != nil {
		s.broken(w, r, err)
		return
	}
	next := p.NextAt
	if err := s.Store.Save(p); err != nil {
		s.broken(w, r, err)
		return
	}
	if p.LastError != "" { // saving does not shorten a pause the place asked for
		s.DB.Exec(`UPDATE places SET next_at = ? WHERE id = ?`, next, p.ID)
	}
	s.Lib.Changed(p.UserID)
	s.done(w, r, "/places/"+p.ID, "Saved")
}

func (s *Server) syncNow(w http.ResponseWriter, r *http.Request) {
	if p := s.place(w, r); p != nil {
		s.Sync.Soon(p.ID)
		s.done(w, r, from(r, "/places/"+p.ID), "")
	}
}

func (s *Server) retry(w http.ResponseWriter, r *http.Request) {
	if p := s.place(w, r); p != nil {
		if err := s.Store.Retry(p.ID); err != nil {
			s.broken(w, r, err)
			return
		}
		s.Sync.Soon(p.ID)
		s.done(w, r, "/places/"+p.ID, "Trying them again")
	}
}

func (s *Server) pause(w http.ResponseWriter, r *http.Request) {
	p := s.place(w, r)
	if p == nil {
		return
	}
	p.Paused = !p.Paused
	if err := s.Store.Save(p); err != nil {
		s.broken(w, r, err)
		return
	}
	msg := p.Name + " is syncing again"
	if p.Paused {
		msg = p.Name + " is paused"
	} else {
		s.Sync.Soon(p.ID)
	}
	s.done(w, r, from(r, "/places/"+p.ID), msg)
}

func (s *Server) deletePlace(w http.ResponseWriter, r *http.Request) {
	if p := s.place(w, r); p != nil {
		if err := s.Store.Delete(p.UserID, p.ID); err != nil {
			s.broken(w, r, err)
			return
		}
		s.done(w, r, "/places", p.Name+" is disconnected. Your list and "+p.Name+" both keep their channels")
	}
}

// newLink replaces the feed reader link, so the old one stops working.
func (s *Server) newLink(w http.ResponseWriter, r *http.Request) {
	p := s.place(w, r)
	if p == nil || p.Kind.ID != "reader" {
		return
	}
	p.Config.Link = auth.NewToken()
	if err := s.Store.Save(p); err != nil {
		s.broken(w, r, err)
		return
	}
	s.DB.Exec(`DELETE FROM links WHERE place_id = ?`, p.ID)
	s.DB.Exec(`INSERT INTO links (id, place_id, token_hash) VALUES (?, ?, ?)`, auth.NewID(), p.ID, auth.HashToken(p.Config.Link))
	s.done(w, r, "/places/"+p.ID, "New link made. The old one no longer works")
}

// takeBack says the last download was never imported.
func (s *Server) takeBack(w http.ResponseWriter, r *http.Request) {
	if p := s.place(w, r); p != nil {
		if err := s.Store.TakeBack(p); err != nil {
			s.broken(w, r, err)
			return
		}
		s.done(w, r, "/places/"+p.ID, "All right, those channels count as missing again")
	}
}

// tidied says a person took channels out of an app by hand.
func (s *Server) tidied(w http.ResponseWriter, r *http.Request) {
	if p := s.place(w, r); p != nil && !p.Kind.Live {
		left, err := s.Store.Leftovers(p)
		if err == nil {
			var ids []string
			for _, c := range left {
				ids = append(ids, c.ID)
			}
			err = s.Store.Forget(p.ID, ids)
		}
		if err != nil {
			s.broken(w, r, err)
			return
		}
		s.done(w, r, "/places/"+p.ID, "Noted")
	}
}

// doneByHand notes that a person subscribed to a channel at a place.
func (s *Server) doneByHand(w http.ResponseWriter, r *http.Request) {
	u := s.user(r)
	c, _, err := s.channel(u.ID, r.PathValue("id"))
	p, err2 := s.Store.Place(u.ID, r.PathValue("place"))
	if err != nil || err2 != nil || c == nil || p.Kind.Live {
		s.fail(w, r, "/places", errors.New("that place or channel no longer exists"))
		return
	}
	if err := s.Store.ByHand(p.ID, c.ID); err != nil {
		s.broken(w, r, err)
		return
	}
	s.done(w, r, from(r, "/places/"+p.ID), "")
}
