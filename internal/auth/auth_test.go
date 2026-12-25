package auth

import (
	"database/sql"
	"encoding/hex"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/scrypt"

	"github.com/samumatic/subrelay/internal/db"
)

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func TestLoginAndSessions(t *testing.T) {
	d := testDB(t)
	u, err := CreateUser(d, "A@Example.com", "A", "correct horse", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CreateUser(d, "a@example.com", "", "another password", false); !errors.Is(err, ErrEmailTaken) {
		t.Errorf("duplicate email (other case): err = %v", err)
	}
	if _, err := CreateUser(d, "c@example.com", strings.Repeat("x", 81), "correct horse", false); err == nil {
		t.Error("an 81-character name was accepted")
	}
	if _, err := CreateUser(d, "b@example.com", "", "short", false); err == nil {
		t.Error("7-character password accepted")
	}
	if _, err := Login(d, "a@example.com", "wrong"); !errors.Is(err, ErrBadLogin) {
		t.Errorf("wrong password: err = %v", err)
	}
	if _, err := Login(d, "nobody@example.com", "x"); !errors.Is(err, ErrBadLogin) {
		t.Errorf("unknown email: err = %v", err)
	}
	got, err := Login(d, "a@example.com", "correct horse")
	if err != nil || got.ID != u.ID || !got.IsAdmin {
		t.Fatalf("login: %+v, %v", got, err)
	}

	tok, err := NewSession(d, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	var stored string
	d.QueryRow(`SELECT token_hash FROM sessions`).Scan(&stored)
	if stored == tok {
		t.Error("session token stored unhashed")
	}
	if su, renew, err := SessionUser(d, tok); err != nil || su.ID != u.ID || renew {
		t.Errorf("fresh session: %+v renew=%v err=%v", su, renew, err)
	}
	// Past half its life the session is extended.
	d.Exec(`UPDATE sessions SET expires_at = ?`, time.Now().Add(time.Hour).Unix())
	if _, renew, err := SessionUser(d, tok); err != nil || !renew {
		t.Errorf("old session: renew=%v err=%v", renew, err)
	}
	d.Exec(`UPDATE sessions SET expires_at = ?`, time.Now().Add(-time.Second).Unix())
	if _, _, err := SessionUser(d, tok); err == nil {
		t.Error("expired session accepted")
	}

	// Changing the password ends every session.
	tok, _ = NewSession(d, u.ID)
	if err := SetPassword(d, u.ID, "a new password"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := SessionUser(d, tok); err == nil {
		t.Error("session survived a password change")
	}
}

// A password hashed by SubRelay 1.x opens the account once and is then stored as bcrypt.
func TestOldPasswordHash(t *testing.T) {
	d := testDB(t)
	key, _ := scrypt.Key([]byte("from the old app"), []byte("aa11"), 16384, 16, 1, 64)
	d.Exec(`INSERT INTO users (id, email, password_hash, created_at) VALUES ('u', 'v1@example.com', ?, 0)`, OldHashPrefix+"aa11:"+hex.EncodeToString(key))
	if _, err := Login(d, "v1@example.com", "wrong password"); err == nil {
		t.Error("wrong password accepted")
	}
	for range 2 {
		if _, err := Login(d, "v1@example.com", "from the old app"); err != nil {
			t.Errorf("old hash rejected: %v", err)
		}
	}
	var h string
	d.QueryRow(`SELECT password_hash FROM users`).Scan(&h)
	if !strings.HasPrefix(h, "$2a$") {
		t.Errorf("hash was not replaced: %.10s", h)
	}
}

func TestAPIKeys(t *testing.T) {
	d := testDB(t)
	u, _ := CreateUser(d, "a@example.com", "", "correct horse", false)
	key, err := NewAPIKey(d, u.ID, "script")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := APIKeyUser(d, key); err != nil || got.ID != u.ID {
		t.Errorf("valid key: %+v, %v", got, err)
	}
	for _, bad := range []string{"", "srk_wrong", key[4:]} {
		if _, err := APIKeyUser(d, bad); err == nil {
			t.Errorf("key %q accepted", bad)
		}
	}
}

func TestSecretSealOpen(t *testing.T) {
	t.Setenv("SUBRELAY_SECRET", "")
	dir := t.TempDir()
	s1, err := LoadSecret(dir)
	if err != nil {
		t.Fatal(err)
	}
	s2, _ := LoadSecret(dir)
	if s1 != s2 {
		t.Error("generated secret is not stable across restarts")
	}
	sealed := s1.Seal("client-secret")
	if got, err := s2.Open(sealed); err != nil || got != "client-secret" {
		t.Errorf("open = %q, %v", got, err)
	}
	if _, err := s1.For("cookie").Open(sealed); err == nil {
		t.Error("a stored value opened as a cookie")
	}
	if got, err := s2.For("cookie").Open(s1.For("cookie").Seal("x")); err != nil || got != "x" {
		t.Errorf("open for one purpose = %q, %v", got, err)
	}
	t.Setenv("SUBRELAY_SECRET", "other")
	s3, _ := LoadSecret(dir)
	if _, err := s3.Open(sealed); err == nil {
		t.Error("opened with a different secret")
	}
	if _, err := s1.Open("garbage"); err == nil {
		t.Error("garbage opened")
	}
}

func TestHasGroup(t *testing.T) {
	if !hasGroup([]any{"users", "admin"}, "admin") || !hasGroup("admin", "admin") {
		t.Error("admin group not found")
	}
	if hasGroup([]any{"users"}, "admin") || hasGroup(nil, "admin") {
		t.Error("admin group found where there is none")
	}
}
