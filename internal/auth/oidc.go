package auth

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// CallbackPath plus the provider's id is the redirect URI. SubRelay 1.x used
// the same path, so identity providers need no change.
const CallbackPath = "/api/auth/oauth2/callback/"

type Provider struct {
	ID            string
	Name          string
	Issuer        string
	ClientID      string
	ClientSecret  string // sealed with Secret
	Scopes        string
	AutoProvision bool
	GroupClaim    string
	AdminGroup    string
	Enabled       bool
}

const providerCols = `id, name, issuer, client_id, client_secret, scopes, auto_provision, group_claim, admin_group, enabled`

func Providers(d *sql.DB, enabledOnly bool) ([]Provider, error) {
	q := `SELECT ` + providerCols + ` FROM oidc_providers`
	if enabledOnly {
		q += ` WHERE enabled = 1`
	}
	rows, err := d.Query(q + ` ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Provider
	for rows.Next() {
		var p Provider
		if err := rows.Scan(&p.ID, &p.Name, &p.Issuer, &p.ClientID, &p.ClientSecret, &p.Scopes,
			&p.AutoProvision, &p.GroupClaim, &p.AdminGroup, &p.Enabled); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func providerByID(d *sql.DB, id string) (*Provider, error) {
	var p Provider
	err := d.QueryRow(`SELECT `+providerCols+` FROM oidc_providers WHERE id = ? AND enabled = 1`, id).
		Scan(&p.ID, &p.Name, &p.Issuer, &p.ClientID, &p.ClientSecret, &p.Scopes,
			&p.AutoProvision, &p.GroupClaim, &p.AdminGroup, &p.Enabled)
	return &p, err
}

// discover reads the provider's configuration. Some issuers end in a slash and
// must be written that way; a wrong one is corrected instead of refused.
func discover(ctx context.Context, issuer *string) (*oidc.Provider, error) {
	op, err := oidc.NewProvider(ctx, *issuer)
	if err == nil {
		return op, nil
	}
	other := strings.TrimSuffix(*issuer, "/")
	if other == *issuer {
		other += "/"
	}
	if op, err2 := oidc.NewProvider(ctx, other); err2 == nil {
		*issuer = other
		return op, nil
	}
	return nil, err
}

// CheckIssuer runs OIDC discovery, so a typo in the issuer shows up on save
// instead of at the first sign-in.
func CheckIssuer(ctx context.Context, issuer string) error {
	issuer = strings.TrimSpace(issuer)
	if _, err := discover(ctx, &issuer); err != nil {
		return fmt.Errorf("could not reach %s/.well-known/openid-configuration (%v); check the issuer URL", strings.TrimRight(issuer, "/"), err)
	}
	return nil
}

// NewProviderID is short, because people copy it as part of the redirect URI.
func NewProviderID() string { return NewID()[:8] }

// SaveProvider inserts or updates a provider. The id may be chosen before the
// first save, because the redirect URI contains it. An empty plainSecret keeps
// the stored one.
func SaveProvider(d *sql.DB, s Secret, p Provider, plainSecret string) error {
	p.Issuer = strings.TrimSpace(p.Issuer)
	if p.Name == "" || p.Issuer == "" || p.ClientID == "" {
		return errors.New("name, issuer and client id are required")
	}
	if p.Scopes == "" {
		p.Scopes = "openid profile email"
	}
	var known int
	d.QueryRow(`SELECT count(*) FROM oidc_providers WHERE id = ?`, p.ID).Scan(&known)
	if known == 0 {
		if plainSecret == "" {
			return errors.New("client secret is required")
		}
		if p.ID == "" {
			p.ID = NewProviderID()
		}
		_, err := d.Exec(`INSERT INTO oidc_providers (`+providerCols+`) VALUES (?,?,?,?,?,?,?,?,?,?)`,
			p.ID, p.Name, p.Issuer, p.ClientID, s.Seal(plainSecret), p.Scopes, p.AutoProvision, p.GroupClaim, p.AdminGroup, p.Enabled)
		return err
	}
	_, err := d.Exec(`UPDATE oidc_providers SET name=?, issuer=?, client_id=?, scopes=?, auto_provision=?,
		group_claim=?, admin_group=?, enabled=? WHERE id=?`,
		p.Name, p.Issuer, p.ClientID, p.Scopes, p.AutoProvision, p.GroupClaim, p.AdminGroup, p.Enabled, p.ID)
	if err == nil && plainSecret != "" {
		_, err = d.Exec(`UPDATE oidc_providers SET client_secret = ? WHERE id = ?`, s.Seal(plainSecret), p.ID)
	}
	return err
}

// flow is the login attempt, sealed into a short-lived cookie between
// redirect and callback.
type flow struct {
	Provider string `json:"p"`
	State    string `json:"s"`
	Nonce    string `json:"n"`
	Verifier string `json:"v"`
	Expires  int64  `json:"e"`
	Invite   string `json:"i,omitempty"` // token of the invitation it began at
}

func (p *Provider) config(ctx context.Context, s Secret, baseURL string) (*oidc.Provider, *oauth2.Config, error) {
	op, err := discover(ctx, &p.Issuer)
	if err != nil {
		return nil, nil, providerFailed(fmt.Errorf("oidc discovery for %s: %w", p.Name, err))
	}
	secret, err := s.Open(p.ClientSecret)
	if err != nil {
		return nil, nil, fmt.Errorf("client secret of %s cannot be decrypted; save it again under Settings", p.Name)
	}
	return op, &oauth2.Config{
		ClientID:     p.ClientID,
		ClientSecret: secret,
		Endpoint:     op.Endpoint(),
		RedirectURL:  baseURL + CallbackPath + p.ID,
		Scopes:       strings.Fields(p.Scopes),
	}, nil
}

// OIDCStart returns the provider URL to redirect to and the sealed cookie
// value that OIDCFinish needs back. invite is the token of the invitation the
// person came from, or "".
func OIDCStart(ctx context.Context, d *sql.DB, s Secret, providerID, invite, baseURL string) (redirect, cookie string, err error) {
	ctx, cancel := providerContext(ctx)
	defer cancel()
	p, err := providerByID(d, providerID)
	if err != nil {
		return "", "", errors.New("unknown login provider")
	}
	_, cfg, err := p.config(ctx, s, baseURL)
	if err != nil {
		return "", "", err
	}
	f := flow{Provider: p.ID, State: NewToken(), Nonce: NewToken(), Verifier: oauth2.GenerateVerifier(),
		Expires: time.Now().Add(10 * time.Minute).Unix(), Invite: invite}
	raw, _ := json.Marshal(f)
	return cfg.AuthCodeURL(f.State, oidc.Nonce(f.Nonce), oauth2.S256ChallengeOption(f.Verifier)), s.For("oidc").Seal(string(raw)), nil
}

// FlowInvite is the token of the invitation a login attempt began at, or "".
func FlowInvite(s Secret, cookie string) string {
	var f flow
	if raw, err := s.For("oidc").Open(cookie); err == nil {
		json.Unmarshal([]byte(raw), &f)
	}
	return f.Invite
}

// OIDCFinish validates the callback and returns the matching local user,
// creating one when the provider allows auto-provisioning.
func OIDCFinish(ctx context.Context, d *sql.DB, s Secret, cookie, state, code, baseURL string) (*User, error) {
	ctx, cancel := providerContext(ctx)
	defer cancel()
	raw, err := s.For("oidc").Open(cookie)
	if err != nil {
		return nil, errors.New("login expired, try again")
	}
	var f flow
	if json.Unmarshal([]byte(raw), &f) != nil || f.Expires < time.Now().Unix() || f.State == "" || f.State != state {
		return nil, errors.New("login expired, try again")
	}
	p, err := providerByID(d, f.Provider)
	if err != nil {
		return nil, errors.New("unknown login provider")
	}
	op, cfg, err := p.config(ctx, s, baseURL)
	if err != nil {
		return nil, err
	}
	tok, err := cfg.Exchange(ctx, code, oauth2.VerifierOption(f.Verifier))
	if err != nil {
		return nil, providerFailed(fmt.Errorf("oidc code exchange: %w", err))
	}
	rawID, _ := tok.Extra("id_token").(string)
	idTok, err := op.Verifier(&oidc.Config{ClientID: p.ClientID}).Verify(ctx, rawID)
	if err != nil {
		return nil, providerFailed(fmt.Errorf("oidc id token: %w", err))
	}
	if idTok.Nonce != f.Nonce {
		return nil, providerFailed(errors.New("oidc nonce mismatch"))
	}
	claims := map[string]any{}
	if err := idTok.Claims(&claims); err != nil {
		return nil, err
	}
	// Some providers only put profile claims on the userinfo endpoint.
	if _, ok := claims["email"]; !ok {
		// Only when it describes the same person as the token.
		if info, err := op.UserInfo(ctx, cfg.TokenSource(ctx, tok)); err == nil && info.Subject == idTok.Subject {
			info.Claims(&claims)
		}
	}
	email, _ := claims["email"].(string)
	// A provider that lets people type any address marks it unverified; such an
	// address must not open the local account that has it. No claim: trust the provider.
	if v, ok := claims["email_verified"].(bool); ok && !v {
		email = ""
	}
	// Opening an existing local account by email needs the provider to vouch for
	// the address explicitly; a missing claim is not enough there.
	verified := claims["email_verified"] == true || claims["email_verified"] == "true"
	name, _ := claims["name"].(string)
	admin := p.AdminGroup != "" && hasGroup(claims[p.GroupClaim], p.AdminGroup)
	return oidcUser(d, p, idTok.Subject, email, name, f.Invite, admin, verified)
}

func hasGroup(claim any, want string) bool {
	switch v := claim.(type) {
	case string:
		return v == want
	case []any:
		for _, g := range v {
			if s, _ := g.(string); s == want {
				return true
			}
		}
	}
	return false
}

func oidcUser(d *sql.DB, p *Provider, subject, email, name, invite string, admin, verified bool) (*User, error) {
	// Admin follows the group only when a group mapping is configured.
	sync := func(id string) (*User, error) {
		var disabled bool
		if d.QueryRow(`SELECT disabled FROM users WHERE id = ?`, id).Scan(&disabled); disabled {
			return nil, ErrDisabled
		}
		if p.AdminGroup != "" {
			// Never demote the last admin: that would lock everyone out of the admin pages.
			var others int
			d.QueryRow(`SELECT count(*) FROM users WHERE is_admin = 1 AND id != ? AND disabled = 0
				AND (password_hash IS NOT NULL OR oidc_subject IS NOT NULL)`, id).Scan(&others)
			if admin || others > 0 {
				d.Exec(`UPDATE users SET is_admin = ? WHERE id = ?`, admin, id)
			}
		}
		return UserByID(d, id)
	}
	var id string
	if d.QueryRow(`SELECT id FROM users WHERE rtrim(oidc_issuer, '/') = rtrim(?, '/') AND oidc_subject = ?`, p.Issuer, subject).Scan(&id) == nil {
		return sync(id)
	}
	// An invitation opens the account it was made for, whatever address the
	// provider has: its link alone would do too, with a new password.
	if u, err := LinkUser(d, invite); err == nil && !u.HasPass {
		if err := joinWith(d, invite, u.ID, p.Issuer, subject, shorten(name)); err != nil {
			return nil, err
		}
		return sync(u.ID)
	}
	if email == "" {
		return nil, errors.New("the login provider did not share a verified email address")
	}
	// First OIDC login of an existing local account links it by email.
	var unproven bool
	if d.QueryRow(`SELECT id, email_unproven FROM users WHERE email = ? AND oidc_subject IS NULL`, email).Scan(&id, &unproven) == nil {
		if !verified {
			return nil, providerFailed(errors.New("oidc: not linking " + email + " to an existing account: email_verified is not true"))
		}
		// Otherwise a member could take somebody's address, and wait inside the
		// account until its real owner signs in.
		if unproven {
			return nil, errors.New("there is an account for " + email + " already, but nobody confirmed that the address is its owner's; ask an admin to do that under People")
		}
		d.Exec(`UPDATE users SET oidc_issuer = ?, oidc_subject = ? WHERE id = ?`, p.Issuer, subject, id)
		d.Exec(`DELETE FROM signin_links WHERE user_id = ?`, id) // an invitation is used up now
		return sync(id)
	}
	if !p.AutoProvision {
		return nil, errors.New("no account exists for " + email + "; ask an admin to create one")
	}
	u, err := CreateUser(d, email, shorten(name), "", admin)
	if err != nil {
		return nil, err
	}
	d.Exec(`UPDATE users SET oidc_issuer = ?, oidc_subject = ? WHERE id = ?`, p.Issuer, subject, u.ID)
	return u, nil
}

// shorten cuts a long name from the provider rather than refusing the login.
func shorten(name string) string {
	for len(name) > 80 {
		_, size := utf8.DecodeLastRuneInString(name)
		name = name[:len(name)-size]
	}
	return name
}

// joinWith uses an invitation up and ties its account to a provider's.
func joinWith(d *sql.DB, invite, userID, issuer, subject, name string) error {
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Deleting comes first: of two people who use the link at once, one wins.
	res, err := tx.Exec(`DELETE FROM signin_links WHERE token_hash = ? AND user_id = ?`, HashToken(invite), userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrLinkGone
	}
	res, err = tx.Exec(`UPDATE users SET oidc_issuer = ?, oidc_subject = ?, name = CASE name WHEN '' THEN ? ELSE name END
		WHERE id = ? AND oidc_subject IS NULL`, issuer, subject, name, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrLinkGone
	}
	return tx.Commit()
}

// providerContext bounds every call to the login provider, so one that accepts
// connections but never answers cannot hang the login.
func providerContext(ctx context.Context) (context.Context, context.CancelFunc) {
	client := &http.Client{Timeout: 15 * time.Second}
	ctx = context.WithValue(oidc.ClientContext(ctx, client), oauth2.HTTPClient, client)
	return context.WithTimeout(ctx, 30*time.Second)
}

// errProviderFailed is what people who are not signed in see; the details
// (addresses, issuers, token times) only go to the server log.
var errProviderFailed = errors.New("sign-in with the login provider failed; an admin can find the reason in the server log")

func providerFailed(err error) error {
	slog.Warn("oidc login failed", "err", err)
	return errProviderFailed
}
