package web

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/samumatic/subrelay/internal/auth"
	"github.com/samumatic/subrelay/internal/db"
)

// member is one line on the People page.
type member struct {
	ID, Name, Email    string
	Admin, Off         bool
	HasPass, SSO       bool
	Unproven           bool  // nobody vouches for the address
	Seen, Made, Expiry int64 // Expiry: of the link they have, if any
	Channels, Places   int

	By          string // how they sign in
	Lamp, State string
}

// Title is what a person is called: their name, or the front of their address.
func (m member) Title() string {
	if m.Name != "" {
		return m.Name
	}
	front, _, _ := strings.Cut(m.Email, "@")
	return front
}

// Invited says that they never chose a way to sign in.
func (m member) Invited() bool { return !m.HasPass && !m.SSO }

// members returns everybody, or only the one with the id.
func (s *Server) members(id string) ([]member, error) {
	rows, err := s.DB.Query(`SELECT id, name, email, is_admin, disabled, password_hash IS NOT NULL, oidc_subject IS NOT NULL, email_unproven,
		coalesce((SELECT p.name FROM oidc_providers p WHERE rtrim(p.issuer, '/') = rtrim(users.oidc_issuer, '/') LIMIT 1), 'Single sign-on'),
		coalesce(last_seen_at, 0), created_at, coalesce((SELECT expires_at FROM signin_links WHERE user_id = users.id), 0),
		(SELECT count(*) FROM subs WHERE user_id = users.id), (SELECT count(*) FROM places WHERE user_id = users.id)
		FROM users WHERE ? IN ('', id) ORDER BY created_at, id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []member
	for rows.Next() {
		var m member
		var provider string
		if err := rows.Scan(&m.ID, &m.Name, &m.Email, &m.Admin, &m.Off, &m.HasPass, &m.SSO, &m.Unproven, &provider, &m.Seen, &m.Made, &m.Expiry, &m.Channels, &m.Places); err != nil {
			return nil, err
		}
		var by []string
		if m.HasPass {
			by = append(by, "Password")
		}
		if m.SSO {
			by = append(by, provider)
		}
		m.By = strings.Join(by, ", ")
		switch {
		case m.Off:
			m.Lamp, m.State = "bad", "Locked out"
		case m.Invited() && m.Expiry > time.Now().Unix():
			m.Lamp, m.State = "idle", "Invited"
		case m.Invited() && m.Expiry > 0:
			m.Lamp, m.State = "todo", "Invitation ran out"
		case m.Seen == 0:
			m.Lamp, m.State = "idle", "Never here"
		default:
			m.Lamp, m.State = "in", "Here "+ago(m.Seen)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// provider is the single sign-on that is set up; ok is false without one.
func (s *Server) provider() (p auth.Provider, ok bool) {
	all, _ := auth.Providers(s.DB, false)
	if len(all) == 0 {
		return auth.Provider{AutoProvision: true, Enabled: true}, false
	}
	return all[0], true
}

func (s *Server) peoplePage(w http.ResponseWriter, r *http.Request) {
	people, err := s.members("")
	if err != nil {
		s.broken(w, r, err)
		return
	}
	// You come first.
	me := s.user(r).ID
	slices.SortStableFunc(people, func(a, b member) int {
		switch {
		case a.ID == me:
			return -1
		case b.ID == me:
			return 1
		}
		return 0
	})
	p, has := s.provider()
	host := p.Issuer
	if u, err := url.Parse(p.Issuer); err == nil && u.Host != "" {
		host = u.Host
	}
	only := has && s.setting("oidc_only") == "1"
	s.render(w, r, "settings-people", M{"People": people, "P": p, "Has": has, "Host": host, "Only": only,
		"CanOnly": only || s.ssoAdmins() > 0, "Open": s.setting("registration") == "1" && !only, "Show": r.URL.Query().Get("show")})
}

func (s *Server) invitePage(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, "settings-invite", M{})
}

func (s *Server) invite(w http.ResponseWriter, r *http.Request) {
	u, err := auth.CreateUser(s.DB, r.FormValue("email"), r.FormValue("name"), "", r.FormValue("role") == "admin")
	if err != nil {
		s.renderStatus(w, r, http.StatusUnprocessableEntity, "settings-invite", M{"Err": err,
			"Email": r.FormValue("email"), "Name": r.FormValue("name"), "Admin": r.FormValue("role") == "admin"})
		return
	}
	if err := auth.NewLink(s.DB, s.Secret, u.ID); err != nil {
		s.broken(w, r, err)
		return
	}
	s.done(w, r, "/settings/people?show="+u.ID, "")
}

func (s *Server) personPage(w http.ResponseWriter, r *http.Request) {
	if r.PathValue("id") == s.user(r).ID {
		http.Redirect(w, r, "/settings", http.StatusSeeOther)
		return
	}
	s.person(w, r, nil)
}

func (s *Server) person(w http.ResponseWriter, r *http.Request, problem error) {
	found, err := s.members(r.PathValue("id"))
	if err != nil || len(found) == 0 {
		s.notFound(w, r)
		return
	}
	m := found[0]
	_, has := s.provider()
	data := M{"M": m, "Name": m.Name, "Email": m.Email, "Admin": m.Admin, "Devices": s.signedIn(m.ID), "NoPassword": s.setting("oidc_only") == "1", "Vouch": m.Unproven && !m.SSO && has,
		"Since": time.Unix(m.Made, 0).In(zone(r)).Format("2 January 2006")}
	if tok, until := auth.OpenLink(s.DB, s.Secret, m.ID); tok != "" && !m.Off {
		data["Link"], data["Until"] = baseURL(r)+"/join/"+tok, time.Unix(until, 0).In(zone(r)).Format("2 January, 15:04")
	}
	status := http.StatusOK
	if problem != nil {
		status = http.StatusUnprocessableEntity
		data["Err"], data["Name"], data["Email"], data["Admin"] = problem, r.FormValue("name"), r.FormValue("email"), r.FormValue("role") == "admin"
	}
	s.renderStatus(w, r, status, "settings-person", data)
}

// lastAdmin reports that nobody but this person could sign in as an admin.
func (s *Server) lastAdmin(id string) bool {
	var others int
	s.DB.QueryRow(`SELECT count(*) FROM users WHERE is_admin = 1 AND disabled = 0 AND id != ?
		AND (oidc_subject IS NOT NULL OR password_hash IS NOT NULL AND ? != '1')`, id, s.setting("oidc_only")).Scan(&others)
	return others == 0
}

func (s *Server) savePerson(w http.ResponseWriter, r *http.Request) {
	const page = "/settings/people"
	id := r.PathValue("id")
	found, err := s.members(id)
	if err != nil || len(found) == 0 {
		s.fail(w, r, page, errors.New("that account no longer exists"))
		return
	}
	m, do, admin := found[0], r.FormValue("do"), r.FormValue("role") == "admin"
	if id == s.user(r).ID {
		s.fail(w, r, "/settings", errors.New("your own account is changed here"))
		return
	}
	if (do == "pause" || do == "delete" || do == "save" && !admin) && m.Admin && !m.Off && s.lastAdmin(id) {
		s.fail(w, r, page, errors.New(m.Title()+" is the only admin who can still sign in"))
		return
	}
	to, msg := page, ""
	switch do {
	case "save":
		if err := auth.SetProfile(s.DB, id, r.FormValue("name"), r.FormValue("email"), false); err != nil {
			s.person(w, r, err)
			return
		}
		if r.FormValue("vouch") == "1" {
			if err := auth.SetUnproven(s.DB, id, false); err != nil {
				s.broken(w, r, err)
				return
			}
		}
		_, err = s.DB.Exec(`UPDATE users SET is_admin = ? WHERE id = ?`, admin, id)
		msg = "Saved"
	case "link":
		err = auth.NewLink(s.DB, s.Secret, id)
		to = page + "?show=" + id
	case "signout":
		err = auth.EndOtherSessions(s.DB, id, "")
		msg = m.Title() + " is signed out everywhere"
	case "pause":
		_, err = s.DB.Exec(`UPDATE users SET disabled = 1 WHERE id = ?`, id)
		msg = m.Title() + " is locked out, and their places stopped syncing"
	case "resume":
		_, err = s.DB.Exec(`UPDATE users SET disabled = 0 WHERE id = ?`, id)
		msg = m.Title() + " can sign in again"
	case "delete":
		_, err = s.DB.Exec(`DELETE FROM users WHERE id = ?`, id)
		msg = m.Title() + " and their list are gone"
	}
	if err != nil {
		s.broken(w, r, err)
		return
	}
	s.done(w, r, to, msg)
}

// ssoAdmins counts the admins who have signed in through the provider.
func (s *Server) ssoAdmins() (n int) {
	s.DB.QueryRow(`SELECT count(*) FROM users WHERE is_admin = 1 AND disabled = 0 AND oidc_subject IS NOT NULL`).Scan(&n)
	return n
}

// saveWay turns one of the ways in on or off.
func (s *Server) saveWay(w http.ResponseWriter, r *http.Request) {
	const page = "/settings/people"
	on := r.FormValue("on") == "1"
	key, value := "", "0"
	switch r.FormValue("way") {
	case "registration":
		key = "registration"
		if on {
			value = "1"
		}
	case "passwords":
		key = "oidc_only"
		if !on {
			p, has := s.provider()
			// Nobody may lock themselves out: an admin has to have used it once.
			if !has || s.ssoAdmins() == 0 {
				s.fail(w, r, page, errors.New("sign in once through "+p.Name+" as an admin before you switch passwords off"))
				return
			}
			value = "1"
		}
	default:
		s.notFound(w, r)
		return
	}
	if err := db.SetSetting(s.DB, key, value); err != nil {
		s.broken(w, r, err)
		return
	}
	s.done(w, r, page, "Saved")
}

func (s *Server) providerPage(w http.ResponseWriter, r *http.Request) {
	p, has := s.provider()
	if !has {
		// The provider asks for the redirect address first, so it has to exist before the first save.
		if p.ID = s.setting("oidc_id"); p.ID == "" {
			p.ID = auth.NewProviderID()
			db.SetSetting(s.DB, "oidc_id", p.ID)
		}
	}
	s.showProvider(w, r, p, has, nil)
}

func (s *Server) showProvider(w http.ResponseWriter, r *http.Request, p auth.Provider, has bool, problem error) {
	status := http.StatusOK
	if problem != nil {
		status = http.StatusUnprocessableEntity
	}
	s.renderStatus(w, r, status, "settings-provider", M{"P": p, "Has": has, "Err": problem, "Callback": baseURL(r) + auth.CallbackPath + p.ID})
}

func (s *Server) saveProvider(w http.ResponseWriter, r *http.Request) {
	const page = "/settings/people"
	old, has := s.provider()
	if r.FormValue("do") == "delete" {
		var admins int
		s.DB.QueryRow(`SELECT count(*) FROM users WHERE is_admin = 1 AND disabled = 0 AND password_hash IS NOT NULL`).Scan(&admins)
		if admins == 0 {
			s.fail(w, r, "/settings", errors.New("set a password for yourself first, or no admin can sign in any more"))
			return
		}
		s.DB.Exec(`DELETE FROM oidc_providers WHERE id = ?`, old.ID)
		db.SetSetting(s.DB, "oidc_only", "0")
		s.done(w, r, page, "Single sign-on is switched off")
		return
	}
	id := old.ID
	if !has {
		id = s.setting("oidc_id")
	}
	p := auth.Provider{ID: id, Name: strings.TrimSpace(r.FormValue("name")), Issuer: strings.TrimSpace(r.FormValue("issuer")),
		ClientID: strings.TrimSpace(r.FormValue("client")), Scopes: strings.TrimSpace(r.FormValue("scopes")), AutoProvision: r.FormValue("auto") == "1",
		GroupClaim: strings.TrimSpace(r.FormValue("claim")), AdminGroup: strings.TrimSpace(r.FormValue("group")), Enabled: true}
	if p.AdminGroup != "" && p.GroupClaim == "" {
		p.GroupClaim = "groups"
	}
	err := auth.CheckIssuer(r.Context(), p.Issuer)
	if err == nil {
		err = auth.SaveProvider(s.DB, s.Secret, p, strings.TrimSpace(r.FormValue("secret")))
	}
	if err != nil {
		s.showProvider(w, r, p, has, err)
		return
	}
	s.done(w, r, page, "Saved. Try it in a private window")
}

func (s *Server) instancePage(w http.ResponseWriter, r *http.Request) {
	// A time set in an older version may not be one of the choices.
	with := func(n int, choices ...int) []int {
		if !slices.Contains(choices, n) {
			choices = append(choices, n)
			slices.Sort(choices)
		}
		return choices
	}
	minutes, hours := db.SettingInt(s.DB, "sync_minutes", 5), db.SettingInt(s.DB, "youtube_hours", 1)
	s.render(w, r, "settings-instance", M{"Minutes": minutes, "Hours": hours, "Base": baseURL(r), "Fixed": publicURL() != "",
		"MinuteChoices": with(minutes, 5, 15, 30, 60, 180, 360, 720, 1440), "HourChoices": with(hours, 1, 3, 6, 12, 24, 72, 168)})
}

func (s *Server) saveInstance(w http.ResponseWriter, r *http.Request) {
	const page = "/settings/instance"
	for key, limit := range map[string][2]int{"sync_minutes": {5, 1440}, "youtube_hours": {1, 168}} {
		v := r.FormValue(key)
		if v == "" {
			continue
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < limit[0] || n > limit[1] {
			s.fail(w, r, page, errors.New("that time is too short or too long"))
			return
		}
		if err := db.SetSetting(s.DB, key, strconv.Itoa(n)); err != nil {
			s.broken(w, r, err)
			return
		}
	}
	s.done(w, r, page, "Saved")
}

// every names a time between two syncs.
func every(n int, unit string) string {
	switch {
	case unit == "minute" && n >= 60 && n%60 == 0:
		return every(n/60, "hour")
	case unit == "hour" && n == 168:
		return "week"
	case unit == "hour" && n >= 24 && n%24 == 0:
		return every(n/24, "day")
	case n == 1:
		return unit
	}
	return count(n, unit)
}
