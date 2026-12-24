package web

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/samumatic/subrelay/internal/auth"
	"github.com/samumatic/subrelay/internal/db"
)

const (
	flowCookie = "subrelay_oidc"
	keyCookie  = "subrelay_newkey"
)

func (s *Server) signIn(w http.ResponseWriter, r *http.Request, u *auth.User, next string) {
	tok, err := auth.NewSession(s.DB, u.ID)
	if err != nil {
		s.broken(w, r, err)
		return
	}
	s.setSession(w, r, tok)
	http.Redirect(w, r, localPath(next), http.StatusSeeOther)
}

func (s *Server) passwordOff(providers []auth.Provider) bool {
	return s.setting("oidc_only") == "1" && len(providers) > 0
}

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request) {
	switch {
	case auth.UserCount(s.DB) == 0:
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	case s.user(r) != nil:
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	providers, _ := auth.Providers(s.DB, true)
	s.render(w, r, "login", M{"Providers": providers, "NoPassword": s.passwordOff(providers), "Register": s.setting("registration") == "1",
		"Next": r.URL.Query().Get("next"), "Email": r.URL.Query().Get("email")})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	next := r.FormValue("next")
	again := "/login?" + url.Values{"next": {next}, "email": {r.FormValue("email")}}.Encode()
	if providers, _ := auth.Providers(s.DB, true); s.passwordOff(providers) {
		s.fail(w, r, again, errors.New("signing in with a password is switched off here"))
		return
	}
	// Only wrong passwords count: a household behind one address signs in often.
	if s.logins.blocked(clientIP(r)) {
		s.fail(w, r, again, errTooMany)
		return
	}
	u, err := auth.Login(s.DB, r.FormValue("email"), r.FormValue("password"))
	if err != nil {
		s.logins.record(clientIP(r))
		s.fail(w, r, again, err)
		return
	}
	s.signIn(w, r, u, next)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		auth.EndSession(s.DB, c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Path: "/", MaxAge: -1})
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

// Setup creates the first admin and only works while there is no account.
func (s *Server) setupPage(w http.ResponseWriter, r *http.Request) {
	if auth.UserCount(s.DB) > 0 {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	s.render(w, r, "register", M{"Setup": true})
}

func (s *Server) setup(w http.ResponseWriter, r *http.Request) {
	if auth.UserCount(s.DB) > 0 {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	s.create(w, r, "/setup", true)
}

func (s *Server) registerPage(w http.ResponseWriter, r *http.Request) {
	if s.setting("registration") != "1" {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	s.render(w, r, "register", nil)
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	providers, _ := auth.Providers(s.DB, true)
	if s.setting("registration") != "1" || s.passwordOff(providers) {
		s.fail(w, r, "/login", errors.New("new accounts are switched off here"))
		return
	}
	if s.logins.blocked(clientIP(r)) {
		s.fail(w, r, "/register", errTooMany)
		return
	}
	s.logins.record(clientIP(r))
	s.create(w, r, "/register", false)
}

func (s *Server) create(w http.ResponseWriter, r *http.Request, form string, admin bool) {
	// An admin without a password would close setup with nobody able to sign in.
	if r.FormValue("password") == "" {
		s.fail(w, r, form, errors.New("choose a password"))
		return
	}
	u, err := auth.CreateUser(s.DB, r.FormValue("email"), r.FormValue("name"), r.FormValue("password"), admin)
	if err != nil {
		s.fail(w, r, form, err)
		return
	}
	s.signIn(w, r, u, "/")
}

func (s *Server) oidcStart(w http.ResponseWriter, r *http.Request) {
	redirect, cookie, err := auth.OIDCStart(r.Context(), s.DB, s.Secret, r.PathValue("provider"), baseURL(r))
	if err != nil {
		s.fail(w, r, "/login", err)
		return
	}
	// Lax, so the cookie comes along when the provider sends the browser back.
	http.SetCookie(w, &http.Cookie{Name: flowCookie, Value: cookie, Path: auth.CallbackPath, HttpOnly: true,
		Secure: isHTTPS(r), SameSite: http.SameSiteLaxMode, MaxAge: 600})
	http.Redirect(w, r, redirect, http.StatusFound)
}

func (s *Server) oidcCallback(w http.ResponseWriter, r *http.Request) {
	c, err := r.Cookie(flowCookie)
	if err != nil {
		s.fail(w, r, "/login", errors.New("that took too long; try again"))
		return
	}
	http.SetCookie(w, &http.Cookie{Name: flowCookie, Path: auth.CallbackPath, MaxAge: -1})
	q := r.URL.Query()
	if q.Get("error") != "" {
		s.fail(w, r, "/login", errors.New("the login provider refused"))
		return
	}
	u, err := auth.OIDCFinish(r.Context(), s.DB, s.Secret, c.Value, q.Get("state"), q.Get("code"), baseURL(r))
	if err != nil {
		s.fail(w, r, "/login", err)
		return
	}
	s.signIn(w, r, u, "/")
}

func (s *Server) settingsPage(w http.ResponseWriter, r *http.Request) {
	var sso string
	s.DB.QueryRow(`SELECT coalesce((SELECT p.name FROM oidc_providers p WHERE rtrim(p.issuer, '/') = rtrim(u.oidc_issuer, '/') LIMIT 1), 'single sign-on')
		FROM users u WHERE u.id = ? AND u.oidc_subject IS NOT NULL`, s.user(r).ID).Scan(&sso)
	s.render(w, r, "settings", M{"SSO": sso})
}

func (s *Server) saveProfile(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.FormValue("name"))
	if len(name) > 80 {
		s.fail(w, r, "/settings", errors.New("that name is too long"))
		return
	}
	s.DB.Exec(`UPDATE users SET name = ? WHERE id = ?`, name, s.user(r).ID)
	s.done(w, r, "/settings", "Saved")
}

func (s *Server) saveTheme(w http.ResponseWriter, r *http.Request) {
	if t := r.FormValue("theme"); t == "system" || t == "dark" || t == "light" {
		s.DB.Exec(`UPDATE users SET theme = ? WHERE id = ?`, t, s.user(r).ID)
	}
	http.Redirect(w, r, "/settings", http.StatusSeeOther)
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	u := s.user(r)
	if u.HasPass {
		if _, err := auth.Login(s.DB, u.Email, r.FormValue("current")); err != nil {
			s.fail(w, r, "/settings", errors.New("the current password is wrong"))
			return
		}
	}
	if err := auth.SetPassword(s.DB, u.ID, r.FormValue("new")); err != nil {
		s.fail(w, r, "/settings", err)
		return
	}
	// SetPassword ended every session, this one too.
	s.flash(w, r, Flash{Text: "Password changed. Other devices were signed out"})
	s.signIn(w, r, u, "/settings")
}

func (s *Server) lastAdmin(id string) bool {
	var others int
	s.DB.QueryRow(`SELECT count(*) FROM users WHERE is_admin = 1 AND disabled = 0 AND id != ?`, id).Scan(&others)
	return others == 0
}

func (s *Server) deleteAccount(w http.ResponseWriter, r *http.Request) {
	u := s.user(r)
	switch {
	case !strings.EqualFold(strings.TrimSpace(r.FormValue("email")), u.Email):
		s.fail(w, r, "/settings", errors.New("type your email address to confirm"))
	case u.IsAdmin && s.lastAdmin(u.ID) && auth.UserCount(s.DB) > 1:
		s.fail(w, r, "/settings", errors.New("you are the only admin; make somebody else an admin first"))
	default:
		s.DB.Exec(`DELETE FROM users WHERE id = ?`, u.ID)
		s.logout(w, r)
	}
}

func (s *Server) keysPage(w http.ResponseWriter, r *http.Request) {
	type key struct {
		ID, Name      string
		Created, Used int64
	}
	var keys []key
	rows, err := s.DB.Query(`SELECT id, name, created_at, coalesce(last_used_at, 0) FROM api_keys WHERE user_id = ? ORDER BY created_at`, s.user(r).ID)
	if err != nil {
		s.broken(w, r, err)
		return
	}
	for rows.Next() {
		var k key
		if rows.Scan(&k.ID, &k.Name, &k.Created, &k.Used) == nil {
			keys = append(keys, k)
		}
	}
	rows.Close()
	fresh := ""
	if c, err := r.Cookie(keyCookie); err == nil {
		fresh, _ = s.Secret.Open(c.Value)
		http.SetCookie(w, &http.Cookie{Name: keyCookie, Path: "/settings/keys", MaxAge: -1})
	}
	s.render(w, r, "settings-keys", M{"Keys": keys, "Fresh": fresh, "Base": baseURL(r)})
}

func (s *Server) addKey(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.FormValue("name"))
	if name == "" {
		name = "API key"
	}
	key, err := auth.NewAPIKey(s.DB, s.user(r).ID, name[:min(len(name), 80)])
	if err != nil {
		s.broken(w, r, err)
		return
	}
	// Shown once on the next page; only its hash is stored.
	http.SetCookie(w, &http.Cookie{Name: keyCookie, Value: s.Secret.Seal(key), Path: "/settings/keys", HttpOnly: true,
		Secure: isHTTPS(r), SameSite: http.SameSiteStrictMode, MaxAge: 60})
	http.Redirect(w, r, "/settings/keys", http.StatusSeeOther)
}

func (s *Server) deleteKey(w http.ResponseWriter, r *http.Request) {
	s.DB.Exec(`DELETE FROM api_keys WHERE id = ? AND user_id = ?`, r.PathValue("id"), s.user(r).ID)
	s.done(w, r, "/settings/keys", "Key deleted. Whatever used it is locked out now")
}

func (s *Server) peoplePage(w http.ResponseWriter, r *http.Request) {
	type person struct {
		ID, Name, Email string
		Admin, Off, SSO bool
		Seen            int64
		Channels        int
	}
	rows, err := s.DB.Query(`SELECT id, name, email, is_admin, disabled, oidc_subject IS NOT NULL, coalesce(last_seen_at, 0),
		(SELECT count(*) FROM subs WHERE user_id = users.id) FROM users ORDER BY created_at, id`)
	if err != nil {
		s.broken(w, r, err)
		return
	}
	defer rows.Close()
	var out []person
	for rows.Next() {
		var p person
		if err := rows.Scan(&p.ID, &p.Name, &p.Email, &p.Admin, &p.Off, &p.SSO, &p.Seen, &p.Channels); err != nil {
			s.broken(w, r, err)
			return
		}
		out = append(out, p)
	}
	s.render(w, r, "settings-people", M{"People": out})
}

func (s *Server) addPerson(w http.ResponseWriter, r *http.Request) {
	const page = "/settings/people"
	pw := r.FormValue("password")
	if providers, _ := auth.Providers(s.DB, true); pw == "" && len(providers) == 0 {
		s.fail(w, r, page, errors.New("give them a password; they can change it later"))
		return
	}
	u, err := auth.CreateUser(s.DB, r.FormValue("email"), r.FormValue("name"), pw, r.FormValue("admin") == "1")
	if err != nil {
		s.fail(w, r, page, err)
		return
	}
	s.done(w, r, page, u.Email+" can sign in now")
}

func (s *Server) savePerson(w http.ResponseWriter, r *http.Request) {
	const page = "/settings/people"
	id := r.PathValue("id")
	u, err := auth.UserByID(s.DB, id)
	if err != nil {
		s.fail(w, r, page, errors.New("that account no longer exists"))
		return
	}
	do := r.FormValue("do")
	if (do == "demote" || do == "pause" || do == "delete") && (id == s.user(r).ID || u.IsAdmin && s.lastAdmin(id)) {
		s.fail(w, r, page, errors.New("you cannot do that to your own account"))
		return
	}
	msg := ""
	switch do {
	case "promote", "demote":
		_, err = s.DB.Exec(`UPDATE users SET is_admin = ? WHERE id = ?`, do == "promote", id)
		msg = map[string]string{"promote": u.Email + " is an admin now", "demote": u.Email + " is no longer an admin"}[do]
	case "pause", "resume":
		_, err = s.DB.Exec(`UPDATE users SET disabled = ? WHERE id = ?`, do == "pause", id)
		msg = map[string]string{"pause": u.Email + " cannot sign in now, and their places stopped syncing", "resume": u.Email + " can sign in again"}[do]
	case "password":
		err = auth.SetPassword(s.DB, id, r.FormValue("password"))
		msg = "New password set for " + u.Email
	case "delete":
		_, err = s.DB.Exec(`DELETE FROM users WHERE id = ?`, id)
		msg = u.Email + " and their list are gone"
	}
	if err != nil {
		s.fail(w, r, page, err)
		return
	}
	s.done(w, r, page, msg)
}

func (s *Server) instancePage(w http.ResponseWriter, r *http.Request) {
	providers, _ := auth.Providers(s.DB, false)
	p := auth.Provider{AutoProvision: true, Enabled: true}
	if len(providers) > 0 {
		p = providers[0]
	}
	s.render(w, r, "settings-instance", M{"P": p, "Has": p.ID != "", "Callback": baseURL(r) + auth.CallbackPath,
		"Registration": s.setting("registration") == "1", "OIDCOnly": s.setting("oidc_only") == "1",
		"Minutes": db.SettingInt(s.DB, "sync_minutes", 5), "Hours": db.SettingInt(s.DB, "youtube_hours", 1)})
}

func (s *Server) saveInstance(w http.ResponseWriter, r *http.Request) {
	const page = "/settings/instance"
	set := map[string]string{"registration": "0"}
	if r.FormValue("registration") == "1" {
		set["registration"] = "1"
	}
	for key, limit := range map[string][2]int{"sync_minutes": {5, 1440}, "youtube_hours": {1, 168}} {
		n, err := strconv.Atoi(r.FormValue(key))
		if err != nil || n < limit[0] || n > limit[1] {
			s.fail(w, r, page, errors.New("that time is too short or too long"))
			return
		}
		set[key] = strconv.Itoa(n)
	}
	for k, v := range set {
		if err := db.SetSetting(s.DB, k, v); err != nil {
			s.broken(w, r, err)
			return
		}
	}
	s.done(w, r, page, "Saved")
}

func (s *Server) saveProvider(w http.ResponseWriter, r *http.Request) {
	const page = "/settings/instance"
	id := r.FormValue("id")
	if r.FormValue("do") == "delete" {
		s.DB.Exec(`DELETE FROM oidc_providers WHERE id = ?`, id)
		db.SetSetting(s.DB, "oidc_only", "0")
		s.done(w, r, page, "Single sign-on is switched off")
		return
	}
	p := auth.Provider{ID: id, Name: strings.TrimSpace(r.FormValue("name")), Issuer: strings.TrimSpace(r.FormValue("issuer")),
		ClientID: strings.TrimSpace(r.FormValue("client")), Scopes: strings.TrimSpace(r.FormValue("scopes")), AutoProvision: r.FormValue("auto") == "1",
		GroupClaim: strings.TrimSpace(r.FormValue("claim")), AdminGroup: strings.TrimSpace(r.FormValue("group")), Enabled: true}
	if p.AdminGroup != "" && p.GroupClaim == "" {
		p.GroupClaim = "groups"
	}
	if err := auth.CheckIssuer(r.Context(), p.Issuer); err != nil {
		s.fail(w, r, page, err)
		return
	}
	if err := auth.SaveProvider(s.DB, s.Secret, p, strings.TrimSpace(r.FormValue("secret"))); err != nil {
		s.fail(w, r, page, err)
		return
	}
	only := "0"
	if r.FormValue("only") == "1" {
		// Nobody may lock themselves out: an admin has to have used it once.
		var linked int
		s.DB.QueryRow(`SELECT count(*) FROM users WHERE is_admin = 1 AND disabled = 0 AND oidc_subject IS NOT NULL`).Scan(&linked)
		if linked == 0 {
			s.fail(w, r, page, errors.New("saved, but passwords still work: sign in once through "+p.Name+" as an admin before you switch them off"))
			return
		}
		only = "1"
	}
	db.SetSetting(s.DB, "oidc_only", only)
	s.done(w, r, page, "Saved")
}
