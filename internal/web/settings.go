package web

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/samumatic/subrelay/internal/auth"
)

const keyCookie = "subrelay_newkey"

func (s *Server) settingsPage(w http.ResponseWriter, r *http.Request) {
	type key struct {
		ID, Name string
		Used     int64
	}
	u := s.user(r)
	var keys []key
	rows, err := s.DB.Query(`SELECT id, name, coalesce(last_used_at, 0) FROM api_keys WHERE user_id = ? ORDER BY created_at`, u.ID)
	if err != nil {
		s.broken(w, r, err)
		return
	}
	for rows.Next() {
		var k key
		if rows.Scan(&k.ID, &k.Name, &k.Used) == nil {
			keys = append(keys, k)
		}
	}
	rows.Close()
	fresh := ""
	if c, err := r.Cookie(keyCookie); err == nil && r.Header.Get("X-Part") == "" {
		fresh, _ = s.Secret.For(keyCookie).Open(c.Value)
		http.SetCookie(w, &http.Cookie{Name: keyCookie, Path: "/settings", MaxAge: -1})
	}
	s.render(w, r, "settings", M{"SSO": s.ssoName(u.ID), "Others": s.signedIn(u.ID) - 1, "Keys": keys, "Fresh": fresh, "Base": baseURL(r)})
}

// ssoName is the provider somebody signs in with, or "".
func (s *Server) ssoName(userID string) (name string) {
	s.DB.QueryRow(`SELECT coalesce((SELECT p.name FROM oidc_providers p WHERE rtrim(p.issuer, '/') = rtrim(u.oidc_issuer, '/') LIMIT 1), 'single sign-on')
		FROM users u WHERE u.id = ? AND u.oidc_subject IS NOT NULL`, userID).Scan(&name)
	return name
}

// signedIn counts the browsers somebody is signed in on.
func (s *Server) signedIn(userID string) (n int) {
	s.DB.QueryRow(`SELECT count(*) FROM sessions WHERE user_id = ? AND expires_at > ?`, userID, time.Now().Unix()).Scan(&n)
	return n
}

// settingsForm is one of the small forms that open over the settings.
func (s *Server) settingsForm(form string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u := s.user(r)
		s.showForm(w, r, form, M{"Name": u.Name, "Email": u.Email}, nil)
	}
}

// showForm shows a form, again with what was typed when there was a problem.
func (s *Server) showForm(w http.ResponseWriter, r *http.Request, form string, data M, problem error) {
	data["Form"], data["Err"], data["SSO"] = form, problem, s.ssoName(s.user(r).ID)
	status := http.StatusOK
	if problem != nil {
		status = http.StatusUnprocessableEntity
	}
	s.renderStatus(w, r, status, "settings-form", data)
}

// confirm checks the password of somebody who is signed in, as rarely as at
// the sign-in, so that a borrowed browser cannot be used to guess it.
func (s *Server) confirm(u *auth.User, pw, wrong string) error {
	key := "user " + u.ID
	if !s.logins.take(key) {
		return errTooMany
	}
	if _, err := auth.Login(s.DB, u.Email, pw); err != nil {
		return errors.New(wrong)
	}
	s.logins.giveBack(key)
	return nil
}

func (s *Server) saveProfile(w http.ResponseWriter, r *http.Request) {
	u := s.user(r)
	name, email := r.FormValue("name"), strings.TrimSpace(r.FormValue("email"))
	err := error(nil)
	if email != u.Email && u.HasPass { // the address opens the account, so a borrowed browser must not change it
		err = s.confirm(u, r.FormValue("current"), "a new address needs your current password")
	}
	if err == nil {
		err = auth.SetProfile(s.DB, u.ID, name, email, !u.IsAdmin)
	}
	if err != nil {
		s.showForm(w, r, "profile", M{"Name": name, "Email": email}, err)
		return
	}
	s.done(w, r, "/settings", "Saved")
}

func (s *Server) saveTheme(w http.ResponseWriter, r *http.Request) {
	if t := r.FormValue("theme"); t == "system" || t == "dark" || t == "light" {
		s.DB.Exec(`UPDATE users SET theme = ? WHERE id = ?`, t, s.user(r).ID)
	}
	s.done(w, r, "/settings", "")
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	u := s.user(r)
	if u.HasPass {
		if err := s.confirm(u, r.FormValue("current"), "the current password is wrong"); err != nil {
			s.showForm(w, r, "password", M{}, err)
			return
		}
	}
	if err := auth.SetPassword(s.DB, u.ID, r.FormValue("new")); err != nil {
		s.showForm(w, r, "password", M{}, err)
		return
	}
	// SetPassword ended every session, this one too.
	s.flash(w, r, Flash{Text: "Password saved. Other devices were signed out"})
	s.signIn(w, r, u, "/settings")
}

func (s *Server) signOutOthers(w http.ResponseWriter, r *http.Request) {
	c, err := r.Cookie(sessionCookie)
	if err == nil {
		err = auth.EndOtherSessions(s.DB, s.user(r).ID, c.Value)
	}
	if err != nil {
		s.broken(w, r, err)
		return
	}
	s.done(w, r, "/settings", "Signed out everywhere else")
}

func (s *Server) deleteAccount(w http.ResponseWriter, r *http.Request) {
	u := s.user(r)
	switch {
	case !strings.EqualFold(strings.TrimSpace(r.FormValue("email")), u.Email):
		s.showForm(w, r, "delete", M{}, errors.New("type your email address to confirm"))
	case u.IsAdmin && s.lastAdmin(u.ID) && auth.UserCount(s.DB) > 1:
		s.showForm(w, r, "delete", M{}, errors.New("you are the only admin who can sign in; make somebody else an admin first"))
	default:
		s.DB.Exec(`DELETE FROM users WHERE id = ?`, u.ID)
		s.logout(w, r)
	}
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
	http.SetCookie(w, &http.Cookie{Name: keyCookie, Value: s.Secret.For(keyCookie).Seal(key), Path: "/settings", HttpOnly: true,
		Secure: isHTTPS(r), SameSite: http.SameSiteStrictMode, MaxAge: 60})
	s.done(w, r, "/settings#keys", "")
}

func (s *Server) deleteKey(w http.ResponseWriter, r *http.Request) {
	s.DB.Exec(`DELETE FROM api_keys WHERE id = ? AND user_id = ?`, r.PathValue("id"), s.user(r).ID)
	s.done(w, r, "/settings", "Key deleted. Whatever used it is locked out now")
}
