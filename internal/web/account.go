package web

import (
	"errors"
	"net/http"
	"net/url"

	"github.com/samumatic/subrelay/internal/auth"
)

const flowCookie = "subrelay_oidc"

func (s *Server) signIn(w http.ResponseWriter, r *http.Request, u *auth.User, next string) {
	tok, err := auth.NewSession(s.DB, u.ID)
	if err != nil {
		s.broken(w, r, err)
		return
	}
	s.setSession(w, r, tok)
	s.done(w, r, localPath(next), "")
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
	// Counted before the check, or many guesses sent at once would all get
	// through. Only wrong ones stay counted: a household behind one address
	// signs in often.
	if !s.logins.take(s.clientIP(r)) {
		s.fail(w, r, again, errTooMany)
		return
	}
	u, err := auth.Login(s.DB, r.FormValue("email"), r.FormValue("password"))
	if err != nil {
		s.fail(w, r, again, err)
		return
	}
	s.logins.giveBack(s.clientIP(r))
	s.signIn(w, r, u, next)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		auth.EndSession(s.DB, c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Path: "/", MaxAge: -1})
	s.done(w, r, "/login", "")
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
	if !s.logins.take(s.clientIP(r)) {
		s.fail(w, r, "/register", errTooMany)
		return
	}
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
	if !admin {
		if err := auth.SetUnproven(s.DB, u.ID, true); err != nil {
			s.broken(w, r, err)
			return
		}
	}
	s.signIn(w, r, u, "/")
}

func (s *Server) oidcStart(w http.ResponseWriter, r *http.Request) {
	invite := r.URL.Query().Get("invite")
	redirect, cookie, err := auth.OIDCStart(r.Context(), s.DB, s.Secret, r.PathValue("provider"), invite, baseURL(r))
	if err != nil {
		s.fail(w, r, cameFrom(invite), err)
		return
	}
	// Lax, so the cookie comes along when the provider sends the browser back.
	http.SetCookie(w, &http.Cookie{Name: flowCookie, Value: cookie, Path: auth.CallbackPath, HttpOnly: true,
		Secure: isHTTPS(r), SameSite: http.SameSiteLaxMode, MaxAge: 600})
	http.Redirect(w, r, redirect, http.StatusFound)
}

// cameFrom is the page a sign-in through a provider began at.
func cameFrom(invite string) string {
	if invite != "" {
		return "/join/" + url.PathEscape(invite)
	}
	return "/login"
}

func (s *Server) oidcCallback(w http.ResponseWriter, r *http.Request) {
	c, err := r.Cookie(flowCookie)
	if err != nil {
		s.fail(w, r, "/login", errors.New("that took too long; try again"))
		return
	}
	http.SetCookie(w, &http.Cookie{Name: flowCookie, Path: auth.CallbackPath, MaxAge: -1})
	q := r.URL.Query()
	back := cameFrom(auth.FlowInvite(s.Secret, c.Value))
	if q.Get("error") != "" {
		s.fail(w, r, back, errors.New("the login provider refused"))
		return
	}
	u, err := auth.OIDCFinish(r.Context(), s.DB, s.Secret, c.Value, q.Get("state"), q.Get("code"), baseURL(r))
	if err != nil {
		s.fail(w, r, back, err)
		return
	}
	s.signIn(w, r, u, "/")
}

// joinPage is where an invitation or a link for a forgotten password leads.
func (s *Server) joinPage(w http.ResponseWriter, r *http.Request) {
	s.join(w, r, http.StatusOK, nil)
}

func (s *Server) join(w http.ResponseWriter, r *http.Request, status int, problem error) {
	u, err := auth.LinkUser(s.DB, r.PathValue("token"))
	if err != nil {
		s.renderStatus(w, r, http.StatusNotFound, "join", M{"Gone": true})
		return
	}
	providers, _ := auth.Providers(s.DB, true)
	s.renderStatus(w, r, status, "join", M{"For": u, "Token": r.PathValue("token"), "New": !u.HasPass, "Name": r.FormValue("name"), "Err": problem,
		"Providers": providers, "NoPassword": s.passwordOff(providers)})
}

func (s *Server) useLink(w http.ResponseWriter, r *http.Request) {
	providers, _ := auth.Providers(s.DB, true)
	if s.user(r) != nil || s.passwordOff(providers) {
		s.join(w, r, http.StatusOK, nil)
		return
	}
	u, err := auth.UseLink(s.DB, r.PathValue("token"), r.FormValue("name"), r.FormValue("password"))
	if err != nil {
		s.join(w, r, http.StatusUnprocessableEntity, err)
		return
	}
	s.signIn(w, r, u, "/")
}
