// Package importold takes over the data of SubRelay 1: accounts, the list with
// its groups, API keys, single sign-on and the TubeShelf connection. The old
// database is only read.
package importold

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/samumatic/subrelay/internal/auth"
	"github.com/samumatic/subrelay/internal/db"
	"github.com/samumatic/subrelay/internal/places"
	"github.com/samumatic/subrelay/internal/relay"
	"github.com/samumatic/subrelay/internal/yt"
)

// FileName is the database of SubRelay 1 inside the data directory.
const FileName = "subrelay.sqlite"

// Result counts what was taken over.
type Result struct{ Users, Channels, Keys, Places, Skipped int }

func unix(s string) int64 {
	for _, f := range []string{time.RFC3339Nano, time.DateTime} {
		if t, err := time.Parse(f, s); err == nil {
			return t.Unix()
		}
	}
	return time.Now().Unix()
}

type account struct {
	id, email, name, hash, issuer, subject string
	admin, disabled                        bool
	created                                int64
}

// Run copies everything into d, which must have no accounts yet.
func Run(d *sql.DB, path string, secret auth.Secret) (Result, error) {
	var res Result
	old, err := sql.Open("sqlite", "file:"+(&url.URL{Path: path}).EscapedPath()+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return res, err
	}
	defer old.Close()
	has := func(table string) bool {
		var n int
		old.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&n)
		return n > 0
	}
	if !has("subrelay_subscriptions") || !has("user") {
		return res, errors.New("that is not a SubRelay 1 database")
	}

	if err := importSignOn(d, old, secret); err != nil {
		return res, err
	}
	users, err := readUsers(old, has("subrelay_user_meta"))
	if err != nil {
		return res, err
	}
	changes, skipped, err := readList(old)
	if err != nil {
		return res, err
	}
	res.Channels, res.Skipped = len(changes), skipped
	lib := &relay.Library{DB: d}
	for _, u := range users {
		if _, err := d.Exec(`INSERT INTO users (id, email, name, password_hash, oidc_issuer, oidc_subject, is_admin, disabled, email_unproven, created_at)
			VALUES (?, ?, ?, nullif(?, ''), nullif(?, ''), nullif(?, ''), ?, ?, ?, ?)`,
			u.id, u.email, u.name, u.hash, u.issuer, u.subject, u.admin, u.disabled, !u.admin && u.hash != "" && u.subject == "", u.created); err != nil {
			return res, fmt.Errorf("account %s: %w", u.id, err)
		}
		res.Users++
		// Version 1 had one list for everybody. Now each account has its own,
		// so everybody starts with a copy.
		if _, err := lib.Apply(u.id, relay.Source{Kind: "place", Name: "SubRelay 1"}, "Moved over from SubRelay 1", changes); err != nil {
			return res, err
		}
	}
	if has("subrelay_api_keys") {
		if res.Keys, err = importKeys(d, old); err != nil {
			return res, err
		}
	}
	if has("subrelay_user_connector_settings") {
		if res.Places, err = importTubeShelf(d, old, secret); err != nil {
			return res, err
		}
	}
	return res, nil
}

func importSignOn(d, old *sql.DB, secret auth.Secret) error {
	var id, name, discovery, client, clientSecret, scopes string
	var enabled, register, noPassword bool
	err := old.QueryRow(`SELECT enable_user_registration, disable_email_password_login, oidc_enabled, oidc_provider_id, oidc_provider_name,
		oidc_discovery_url, oidc_client_id, oidc_client_secret, oidc_scopes FROM subrelay_settings LIMIT 1`).
		Scan(&register, &noPassword, &enabled, &id, &name, &discovery, &client, &clientSecret, &scopes)
	if err != nil {
		return nil // an early version without these settings
	}
	if register {
		if err := db.SetSetting(d, "registration", "1"); err != nil {
			return err
		}
	}
	if discovery == "" || client == "" || clientSecret == "" || id == "" {
		return nil
	}
	issuer := strings.TrimSuffix(strings.TrimSpace(discovery), "/.well-known/openid-configuration")
	if _, err := d.Exec(`INSERT INTO oidc_providers (id, name, issuer, client_id, client_secret, scopes, auto_provision, enabled) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		id, name, issuer, client, secret.Seal(clientSecret), scopes, register, enabled); err != nil {
		return err
	}
	if noPassword && enabled {
		return db.SetSetting(d, "oidc_only", "1")
	}
	return nil
}

func readUsers(old *sql.DB, meta bool) ([]account, error) {
	role := `'admin', 0`
	join := ""
	if meta {
		role, join = `coalesce(m.role, 'user'), coalesce(m.disabled, 0)`, ` LEFT JOIN subrelay_user_meta m ON m.userId = u.id`
	}
	rows, err := old.Query(`SELECT u.id, u.email, u.name, cast(u.createdAt AS TEXT), ` + role + ` FROM user u` + join + ` ORDER BY u.createdAt, u.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []account
	admins := 0
	for rows.Next() {
		var a account
		var created, role string
		if err := rows.Scan(&a.id, &a.email, &a.name, &created, &role, &a.disabled); err != nil {
			return nil, err
		}
		a.created, a.admin = unix(created), role == "admin"
		if a.admin && !a.disabled {
			admins++
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if admins == 0 && len(out) > 0 { // somebody has to be able to manage the instance
		out[0].admin, out[0].disabled = true, false
	}
	var issuer string
	old.QueryRow(`SELECT oidc_discovery_url FROM subrelay_settings LIMIT 1`).Scan(&issuer)
	issuer = strings.TrimSuffix(strings.TrimSpace(issuer), "/.well-known/openid-configuration")
	for i := range out {
		a := &out[i]
		var hash sql.NullString
		if old.QueryRow(`SELECT password FROM account WHERE userId = ? AND providerId = 'credential'`, a.id).Scan(&hash); hash.String != "" {
			a.hash = auth.OldHashPrefix + hash.String
		}
		if issuer != "" {
			if old.QueryRow(`SELECT accountId FROM account WHERE userId = ? AND providerId != 'credential' LIMIT 1`, a.id).Scan(&a.subject) == nil {
				a.issuer = issuer
			}
		}
	}
	return out, nil
}

func readList(old *sql.DB) (changes []relay.Change, skipped int, err error) {
	rows, err := old.Query(`SELECT channel_id, title, coalesce(groups_json, '[]') FROM subrelay_subscriptions ORDER BY title`)
	if err != nil { // before groups existed
		rows, err = old.Query(`SELECT channel_id, title, '[]' FROM subrelay_subscriptions ORDER BY title`)
	}
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		c := relay.Change{Op: relay.Add}
		var groups string
		if err := rows.Scan(&c.ID, &c.Title, &groups); err != nil {
			return nil, 0, err
		}
		if !yt.IsChannelID(c.ID) { // the old app also kept handles it could not resolve
			skipped++
			continue
		}
		var names []string
		json.Unmarshal([]byte(groups), &names)
		for _, g := range names {
			if g = relay.GroupName(g); g != "" {
				c.Groups = append(c.Groups, g)
			}
		}
		changes = append(changes, c)
	}
	return changes, skipped, rows.Err()
}

func importKeys(d, old *sql.DB) (int, error) {
	rows, err := old.Query(`SELECT id, userId, name, keyHash, createdAt, coalesce(lastUsedAt, '') FROM subrelay_api_keys WHERE revokedAt IS NULL`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var id, user, name, hash, created, used string
		if err := rows.Scan(&id, &user, &name, &hash, &created, &used); err != nil {
			return n, err
		}
		var last any
		if used != "" {
			last = unix(used)
		}
		res, err := d.Exec(`INSERT INTO api_keys (id, user_id, name, key_hash, created_at, last_used_at)
			SELECT ?, id, ?, ?, ?, ? FROM users WHERE id = ?`, id, name, hash, unix(created), last, user)
		if err != nil {
			return n, err
		}
		if k, _ := res.RowsAffected(); k > 0 {
			n++
		}
	}
	return n, rows.Err()
}

// importTubeShelf keeps the address and key. The place starts paused: the new
// version also changes TubeShelf, so a person should start it.
func importTubeShelf(d, old *sql.DB, secret auth.Secret) (int, error) {
	rows, err := old.Query(`SELECT c.userId, c.config FROM subrelay_user_connector_settings c JOIN user u ON u.id = c.userId
		WHERE c.connectorId = 'tubeshelf' AND c.enabled = 1`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	store := &relay.Store{DB: d, Secret: secret}
	kind, _ := places.KindOf("tubeshelf")
	n := 0
	for rows.Next() {
		var user, raw string
		if err := rows.Scan(&user, &raw); err != nil {
			return n, err
		}
		var c struct{ Endpoint, APIKey string }
		if json.Unmarshal([]byte(raw), &c) != nil {
			continue
		}
		address, err := places.CleanURL(c.Endpoint)
		if err != nil || c.APIKey == "" {
			continue
		}
		p := &relay.Place{UserID: user, Kind: kind, Name: kind.Name, Removals: true, Config: places.Config{URL: address, Key: c.APIKey}}
		if err := store.Add(p); err != nil {
			return n, err
		}
		p.Paused = true
		if err := store.Save(p); err != nil {
			return n, err
		}
		n++
	}
	return n, rows.Err()
}
