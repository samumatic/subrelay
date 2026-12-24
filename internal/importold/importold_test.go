package importold

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/samumatic/subrelay/internal/auth"
	"github.com/samumatic/subrelay/internal/db"
	"github.com/samumatic/subrelay/internal/relay"
)

// The tables as SubRelay 1 created them, with one password hash made by it.
const old = `
CREATE TABLE subrelay_subscriptions (id TEXT PRIMARY KEY, title TEXT NOT NULL, channel_id TEXT NOT NULL UNIQUE, source TEXT NOT NULL, updated_at TEXT NOT NULL, groups_json TEXT NOT NULL DEFAULT '[]');
INSERT INTO subrelay_subscriptions VALUES ('1', 'Alpha', 'UCaaaaaaaaaaaaaaaaaaaaaa', 'newpipe', '2026-01-01T10:00:00Z', '["Music","Tech"]'), ('2', 'Beta', '@beta', 'x', '', '[]');
CREATE TABLE subrelay_settings (id INTEGER PRIMARY KEY, enable_user_registration INTEGER, disable_email_password_login INTEGER, oidc_enabled INTEGER, oidc_provider_id TEXT, oidc_provider_name TEXT, oidc_discovery_url TEXT, oidc_client_id TEXT, oidc_client_secret TEXT, oidc_scopes TEXT);
INSERT INTO subrelay_settings VALUES (1, 0, 0, 1, 'oidc', 'Login', 'https://id.example.org/.well-known/openid-configuration', 'client', 'hush', 'openid email profile');
CREATE TABLE subrelay_api_keys (id TEXT PRIMARY KEY, userId TEXT, name TEXT, keyPrefix TEXT, keyHash TEXT, createdAt TEXT, lastUsedAt TEXT, revokedAt TEXT);
CREATE TABLE "user" ("id" text primary key, "name" text, "email" text, "emailVerified" integer, "image" text, "createdAt" date, "updatedAt" date);
INSERT INTO user VALUES ('u1', 'Sam', 'sam@example.org', 0, NULL, '2026-12-24T00:00:05.984Z', ''), ('u2', 'Kim', 'kim@example.org', 0, NULL, '2026-12-25T00:00:05.984Z', '');
CREATE TABLE "account" ("id" text primary key, "issuer" text, "accountId" text, "providerId" text, "userId" text, "password" text);
INSERT INTO account VALUES ('a1', 'local:credential', 'u1', 'credential', 'u1', '0b98ef968333438c2c53fd45e3d7811d:5903921455a9043a6dd97437aa4a9a6fff486424f73f7e58a224ade29a4d75c2f989eaed747ec6899b28e09648172bd9596e0aca46503ecb1e7f981e64630d51'),
	('a2', 'x', 'subject-2', 'oidc', 'u2', NULL);
CREATE TABLE subrelay_user_meta (userId TEXT PRIMARY KEY, role TEXT, disabled INTEGER);
INSERT INTO subrelay_user_meta VALUES ('u1', 'admin', 0), ('u2', 'user', 0);
CREATE TABLE subrelay_user_connector_settings (userId TEXT, connectorId TEXT, enabled INTEGER, config TEXT);
INSERT INTO subrelay_user_connector_settings VALUES ('u1', 'tubeshelf', 1, '{"endpoint": "http://shelf:3000/", "apiKey": "tsk_old", "syncWatched": true}');
`

func TestRun(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, FileName)
	o, _ := sql.Open("sqlite", path)
	if _, err := o.Exec(old); err != nil {
		t.Fatal(err)
	}
	key := "srk_abcd1234_test"
	o.Exec(`INSERT INTO subrelay_api_keys VALUES ('k', 'u1', 'script', 'srk_', ?, '2026-10-01T00:00:00Z', NULL, NULL), ('k2', 'u1', 'gone', 'srk_', 'h', '', NULL, '2026-10-02')`, auth.HashToken(key))
	o.Close()

	d, err := db.Open(filepath.Join(dir, "relay.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	secret, _ := auth.LoadSecret(dir)
	res, err := Run(d, path, secret)
	if err != nil || res != (Result{Users: 2, Channels: 1, Keys: 1, Places: 1, Skipped: 1}) {
		t.Fatalf("%+v %v", res, err)
	}
	for range 2 { // the second time with the new hash
		u, err := auth.Login(d, "sam@example.org", "Correct-Horse-9x!")
		if err != nil || !u.IsAdmin || u.ID != "u1" {
			t.Fatalf("sign-in: %+v %v", u, err)
		}
	}
	if u, err := auth.APIKeyUser(d, key); err != nil || u.ID != "u1" {
		t.Errorf("key: %v", err)
	}
	lib := &relay.Library{DB: d}
	for _, id := range []string{"u1", "u2"} {
		c, _ := lib.Channels(id)
		if len(c) != 1 || c[0].Title != "Alpha" || len(c[0].Groups) != 2 {
			t.Errorf("%s: %+v", id, c)
		}
	}
	ps, _ := (&relay.Store{DB: d, Secret: secret}).Places("u1")
	if len(ps) != 1 || !ps[0].Paused || ps[0].Config.URL != "http://shelf:3000" || ps[0].Config.Key != "tsk_old" {
		t.Errorf("%+v", ps)
	}
	pr, _ := auth.Providers(d, true)
	if len(pr) != 1 || pr[0].ID != "oidc" || pr[0].Issuer != "https://id.example.org" {
		t.Errorf("%+v", pr)
	}
	var subject string
	d.QueryRow(`SELECT oidc_subject FROM users WHERE id = 'u2'`).Scan(&subject)
	if subject != "subject-2" {
		t.Errorf("subject %q", subject)
	}
}
