package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// idp is a minimal OpenID Connect provider: discovery, keys and a token
// endpoint that checks the client secret and PKCE before signing an id token.
type idp struct {
	srv       *httptest.Server
	signer    jose.Signer
	nonce     string // echoed into the id token
	challenge string // PKCE challenge from the authorization request
	claims    map[string]any
	userinfo  map[string]any // served at /userinfo
}

func newIDP(t *testing.T) *idp {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key},
		(&jose.SignerOptions{}).WithHeader("kid", "k1"))
	if err != nil {
		t.Fatal(err)
	}
	p := &idp{signer: signer}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"issuer": p.srv.URL, "authorization_endpoint": p.srv.URL + "/authorize",
			"token_endpoint": p.srv.URL + "/token", "jwks_uri": p.srv.URL + "/jwks", "userinfo_endpoint": p.srv.URL + "/userinfo",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}})
	})
	mux.HandleFunc("/userinfo", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(p.userinfo)
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		_, secret, _ := r.BasicAuth()
		if secret == "" {
			secret = r.Form.Get("client_secret")
		}
		sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		if r.Form.Get("code") != "good-code" || secret != "idp-secret" ||
			base64.RawURLEncoding.EncodeToString(sum[:]) != p.challenge {
			http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
			return
		}
		claims := map[string]any{"iss": p.srv.URL, "aud": "client", "nonce": p.nonce,
			"iat": time.Now().Unix(), "exp": time.Now().Add(time.Minute).Unix()}
		for k, v := range p.claims {
			claims[k] = v
		}
		tok, err := jwt.Signed(p.signer).Claims(claims).Serialize()
		if err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"access_token": "at", "token_type": "Bearer", "id_token": tok})
	})
	p.srv = httptest.NewServer(mux)
	t.Cleanup(p.srv.Close)
	return p
}

// login runs one full authorization-code flow and returns the result.
func (p *idp) login(t *testing.T, env *oidcEnv, claims map[string]any) (*User, error) {
	t.Helper()
	redirect, cookie, err := OIDCStart(context.Background(), env.db, env.secret, env.providerID, env.invite, "https://shelf.example")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	u, _ := url.Parse(redirect)
	q := u.Query()
	if !strings.HasPrefix(redirect, p.srv.URL+"/authorize") || q.Get("redirect_uri") != "https://shelf.example"+CallbackPath+env.providerID ||
		q.Get("code_challenge_method") != "S256" || q.Get("client_id") != "client" {
		t.Fatalf("unexpected authorization URL: %s", redirect)
	}
	p.nonce, p.challenge, p.claims = q.Get("nonce"), q.Get("code_challenge"), claims
	return OIDCFinish(context.Background(), env.db, env.secret, cookie, q.Get("state"), "good-code", "https://shelf.example")
}

type oidcEnv struct {
	db         *sql.DB
	secret     Secret
	providerID string
	invite     string
}

func TestOIDCLogin(t *testing.T) {
	d := testDB(t)
	p := newIDP(t)
	t.Setenv("SUBRELAY_SECRET", "s")
	secret, _ := LoadSecret(t.TempDir())
	if err := SaveProvider(d, secret, Provider{Name: "Fake", Issuer: p.srv.URL, ClientID: "client",
		AutoProvision: true, GroupClaim: "groups", AdminGroup: "admin", Enabled: true}, "idp-secret"); err != nil {
		t.Fatal(err)
	}
	providers, _ := Providers(d, true)
	if len(providers) != 1 || providers[0].ClientSecret == "idp-secret" {
		t.Fatalf("provider not stored, or its secret is stored in plain text: %+v", providers)
	}
	env := &oidcEnv{db: d, secret: secret, providerID: providers[0].ID}

	// First login creates the account; the group makes it admin.
	u, err := p.login(t, env, map[string]any{"sub": "sub-1", "email": "new@example.com", "name": "New", "groups": []string{"users", "admin"}})
	if err != nil {
		t.Fatalf("first login: %v", err)
	}
	if u.Email != "new@example.com" || u.Name != "New" || !u.IsAdmin || u.HasPass {
		t.Errorf("provisioned user: %+v", u)
	}

	// The only admin keeps admin when the group goes: nobody could manage the instance otherwise.
	again, err := p.login(t, env, map[string]any{"sub": "sub-1", "email": "changed@example.com", "groups": []string{"users"}})
	if err != nil || again.ID != u.ID || !again.IsAdmin {
		t.Errorf("last admin was demoted: %+v, %v", again, err)
	}
	// With another admin around, losing the group removes admin.
	CreateUser(d, "boss@example.com", "Boss", "correct horse", true)
	again, err = p.login(t, env, map[string]any{"sub": "sub-1", "email": "changed@example.com", "groups": []string{"users"}})
	if err != nil || again.ID != u.ID || again.IsAdmin {
		t.Errorf("second login: %+v, %v", again, err)
	}

	// An existing local account is linked by email only when the provider vouches for it.
	local, _ := CreateUser(d, "local@example.com", "Local", "correct horse", false)
	if got, err := p.login(t, env, map[string]any{"sub": "sub-2", "email": "local@example.com"}); err == nil {
		t.Errorf("linked without email_verified: %+v", got)
	}
	// Linked, it keeps its password.
	linked, err := p.login(t, env, map[string]any{"sub": "sub-2", "email": "local@example.com", "email_verified": true})
	if err != nil || linked.ID != local.ID || !linked.HasPass {
		t.Errorf("linking: %+v, %v", linked, err)
	}
	// An address the provider marks unverified opens no local account.
	victim, _ := CreateUser(d, "victim@example.com", "Victim", "correct horse", false)
	if got, err := p.login(t, env, map[string]any{"sub": "sub-4", "email": "victim@example.com", "email_verified": false}); err == nil && got.ID == victim.ID {
		t.Error("an unverified email address was linked to an existing account")
	}
	// An address somebody typed themselves opens nothing until an admin vouches for it.
	squatter, _ := CreateUser(d, "mallory@example.com", "", "correct horse", false)
	if err := SetProfile(d, squatter.ID, "", "real@example.com", true); err != nil {
		t.Fatal(err)
	}
	real := map[string]any{"sub": "sub-real", "email": "real@example.com", "email_verified": true}
	if got, err := p.login(t, env, real); err == nil {
		t.Errorf("signed in to an account somebody else prepared: %+v", got)
	}
	SetProfile(d, squatter.ID, "New name", "REAL@example.com", true) // the same address
	if _, err := p.login(t, env, real); err == nil {
		t.Error("saving the same address again made it trusted")
	}
	SetUnproven(d, squatter.ID, false)
	if got, err := p.login(t, env, real); err != nil || got.ID != squatter.ID {
		t.Errorf("after an admin vouched: %+v, %v", got, err)
	}
	// A different subject must not take over an already linked account.
	if other, err := p.login(t, env, map[string]any{"sub": "sub-3", "email": "local@example.com"}); err == nil && other.ID == local.ID {
		t.Error("a second OIDC subject took over a linked account")
	}

	// Userinfo fills a missing email only when it describes the same subject.
	p.userinfo = map[string]any{"sub": "someone-else", "email": "mixed@example.com"}
	if got, err := p.login(t, env, map[string]any{"sub": "sub-5"}); err == nil {
		t.Errorf("userinfo of another subject was used: %+v", got)
	}
	p.userinfo = map[string]any{"sub": "sub-6", "email": "info@example.com"}
	if got, err := p.login(t, env, map[string]any{"sub": "sub-6"}); err != nil || got.Email != "info@example.com" {
		t.Errorf("userinfo email: %+v, %v", got, err)
	}
	// A provider's overlong display name is shortened instead of blocking the login.
	if got, err := p.login(t, env, map[string]any{"sub": "sub-7", "email": "long@example.com", "name": strings.Repeat("ü", 50)}); err != nil || got.Name != strings.Repeat("ü", 40) {
		t.Errorf("long name: %+v, %v", got, err)
	}

	// Without auto-provisioning, unknown people are turned away.
	d.Exec(`UPDATE oidc_providers SET auto_provision = 0`)
	if _, err := p.login(t, env, map[string]any{"sub": "sub-9", "email": "stranger@example.com"}); err == nil {
		t.Error("unknown user was let in although auto-provisioning is off")
	}
}

func TestOIDCRejectsForgedCallbacks(t *testing.T) {
	d := testDB(t)
	p := newIDP(t)
	secret, _ := LoadSecret(t.TempDir())
	SaveProvider(d, secret, Provider{Name: "Fake", Issuer: p.srv.URL, ClientID: "client", AutoProvision: true, Enabled: true}, "idp-secret")
	providers, _ := Providers(d, true)
	base := "https://shelf.example"
	start := func() (cookie, state string) {
		redirect, cookie, err := OIDCStart(context.Background(), d, secret, providers[0].ID, "", base)
		if err != nil {
			t.Fatal(err)
		}
		u, _ := url.Parse(redirect)
		p.nonce, p.challenge = u.Query().Get("nonce"), u.Query().Get("code_challenge")
		p.claims = map[string]any{"sub": "s", "email": "a@example.com"}
		return cookie, u.Query().Get("state")
	}
	ctx := context.Background()

	cookie, state := start()
	if _, err := OIDCFinish(ctx, d, secret, cookie, state+"x", "good-code", base); err == nil {
		t.Error("wrong state accepted")
	}
	if _, err := OIDCFinish(ctx, d, secret, "forged", state, "good-code", base); err == nil {
		t.Error("forged flow cookie accepted")
	}
	if _, err := OIDCFinish(ctx, d, secret, cookie, state, "bad-code", base); err == nil {
		t.Error("bad authorization code accepted")
	}
	// An id token minted for another login attempt (other nonce) is refused.
	cookie, state = start()
	p.nonce = "someone-elses-nonce"
	if _, err := OIDCFinish(ctx, d, secret, cookie, state, "good-code", base); err == nil {
		t.Error("id token with a foreign nonce accepted")
	}
	if n := UserCount(d); n != 0 {
		t.Errorf("%d users created by rejected logins", n)
	}
	if _, _, err := OIDCStart(ctx, d, secret, "no-such-provider", "", base); err == nil {
		t.Error("unknown provider accepted")
	}
}

func TestOIDCInvitation(t *testing.T) {
	d := testDB(t)
	p := newIDP(t)
	secret, _ := LoadSecret(t.TempDir())
	SaveProvider(d, secret, Provider{Name: "Fake", Issuer: p.srv.URL, ClientID: "client", Enabled: true}, "idp-secret")
	providers, _ := Providers(d, true)
	env := &oidcEnv{db: d, secret: secret, providerID: providers[0].ID}
	invite := func(email, name string) (*User, string) {
		u, err := CreateUser(d, email, name, "", false)
		if err != nil {
			t.Fatal(err)
		}
		if err := NewLink(d, secret, u.ID); err != nil {
			t.Fatal(err)
		}
		tok, _ := OpenLink(d, secret, u.ID)
		return u, tok
	}

	// The link is enough: the provider need not vouch for the address, or know the same one.
	kim, tok := invite("kim@example.com", "")
	env.invite = tok
	got, err := p.login(t, env, map[string]any{"sub": "k", "email": "other@example.com", "email_verified": false, "name": "Kim"})
	if err != nil || got.ID != kim.ID || got.Email != "kim@example.com" || got.Name != "Kim" {
		t.Fatalf("joining: %+v, %v", got, err)
	}
	// It works once: a second person gets nowhere with it.
	if got, err := p.login(t, env, map[string]any{"sub": "thief", "email": "thief@example.com", "email_verified": true}); err == nil {
		t.Errorf("a used invitation let somebody in: %+v", got)
	}
	// Later sign-ins need no invitation.
	env.invite = ""
	if got, err := p.login(t, env, map[string]any{"sub": "k", "email_verified": false}); err != nil || got.ID != kim.ID {
		t.Errorf("coming back: %+v, %v", got, err)
	}

	// Without the link, an unverified address still opens nothing.
	lee, tok := invite("lee@example.com", "Lee")
	if got, err := p.login(t, env, map[string]any{"sub": "l", "email": "lee@example.com", "email_verified": false}); err == nil {
		t.Errorf("an unverified address opened an invited account: %+v", got)
	}
	// An invitation that ran out does not count.
	d.Exec(`UPDATE signin_links SET expires_at = 1`)
	env.invite = tok
	if got, err := p.login(t, env, map[string]any{"sub": "l"}); err == nil {
		t.Errorf("an old invitation worked: %+v", got)
	}
	// A link for a forgotten password does not tie the account to a provider.
	SetPassword(d, lee.ID, "correct horse")
	NewLink(d, secret, lee.ID)
	env.invite, _ = OpenLink(d, secret, lee.ID)
	if got, err := p.login(t, env, map[string]any{"sub": "l", "email": "x@example.com"}); err == nil {
		t.Errorf("a password link was used for single sign-on: %+v", got)
	}
}
