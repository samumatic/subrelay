// Package auth handles users, password and OIDC login, sessions and API keys.
package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
	"golang.org/x/crypto/scrypt"
)

const (
	SessionTTL   = 90 * 24 * time.Hour
	APIKeyPrefix = "srk_"
)

// PasswordCost is the bcrypt cost of new passwords. Tests lower it.
var PasswordCost = 12

var (
	ErrBadLogin   = errors.New("wrong email or password")
	ErrEmailTaken = errors.New("that email is already registered")
	ErrDisabled   = errors.New("this account is paused; ask your admin to turn it back on")
)

type User struct {
	ID      string
	Email   string
	Name    string
	IsAdmin bool
	HasPass bool
	Theme   string
}

// OldHashPrefix marks passwords taken over from SubRelay 1.x: scrypt as
// better-auth stores it, "<salt>:<key>", replaced by bcrypt at the next sign-in.
const OldHashPrefix = "scrypt:"

func oldHashMatches(stored, pw string) bool {
	salt, want, ok := strings.Cut(strings.TrimPrefix(stored, OldHashPrefix), ":")
	if !ok {
		return false
	}
	key, err := scrypt.Key([]byte(pw), []byte(salt), 16384, 16, 1, 64)
	return err == nil && subtle.ConstantTimeCompare([]byte(hex.EncodeToString(key)), []byte(want)) == 1
}

// NewID returns 16 random bytes as hex.
func NewID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func NewToken() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// HashToken is how session tokens and API keys are stored: only the hash is kept.
func HashToken(t string) string {
	sum := sha256.Sum256([]byte(t))
	return hex.EncodeToString(sum[:])
}

func HashPassword(pw string) (string, error) {
	if len(pw) < 8 {
		return "", errors.New("password must be at least 8 characters")
	}
	if len(pw) > 72 {
		return "", errors.New("password must be at most 72 characters")
	}
	h, err := bcrypt.GenerateFromPassword([]byte(pw), PasswordCost)
	return string(h), err
}

var dummyHash = sync.OnceValue(func() []byte {
	h, _ := bcrypt.GenerateFromPassword([]byte("subrelay"), PasswordCost)
	return h
})

const userCols = `id, email, name, is_admin, password_hash IS NOT NULL, theme`

func scanUser(row interface{ Scan(...any) error }) (*User, error) {
	u := &User{}
	if err := row.Scan(&u.ID, &u.Email, &u.Name, &u.IsAdmin, &u.HasPass, &u.Theme); err != nil {
		return nil, err
	}
	return u, nil
}

// UserCount is 0 until first-run setup has created the admin.
func UserCount(d *sql.DB) int {
	var n int
	d.QueryRow(`SELECT count(*) FROM users`).Scan(&n)
	return n
}

// CreateUser adds a local user. pw may be empty for invited and OIDC-only users.
func CreateUser(d *sql.DB, email, name, pw string, admin bool) (*User, error) {
	email, err := cleanEmail(email)
	if err != nil {
		return nil, err
	}
	if name, err = cleanName(name); err != nil {
		return nil, err
	}
	var hash any
	if pw != "" {
		h, err := HashPassword(pw)
		if err != nil {
			return nil, err
		}
		hash = h
	}
	u := &User{ID: NewID(), Email: email, Name: name, IsAdmin: admin, HasPass: pw != ""}
	_, err = d.Exec(`INSERT INTO users (id, email, name, password_hash, is_admin, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		u.ID, u.Email, u.Name, hash, admin, time.Now().Unix())
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return nil, ErrEmailTaken
		}
		return nil, err
	}
	return u, nil
}

// Login checks an email and password.
func Login(d *sql.DB, email, pw string) (*User, error) {
	var hash sql.NullString
	var id string
	var disabled bool
	err := d.QueryRow(`SELECT id, password_hash, disabled FROM users WHERE email = ?`, strings.TrimSpace(email)).Scan(&id, &hash, &disabled)
	if err != nil || !hash.Valid {
		// Burn the same time as a real check so timing does not reveal which emails exist.
		bcrypt.CompareHashAndPassword(dummyHash(), []byte(pw))
		return nil, ErrBadLogin
	}
	if strings.HasPrefix(hash.String, OldHashPrefix) {
		if !oldHashMatches(hash.String, pw) {
			return nil, ErrBadLogin
		}
		// Too long for bcrypt: the old hash simply stays.
		if h, err := HashPassword(pw); err == nil {
			d.Exec(`UPDATE users SET password_hash = ? WHERE id = ?`, h, id)
		}
	} else if bcrypt.CompareHashAndPassword([]byte(hash.String), []byte(pw)) != nil {
		return nil, ErrBadLogin
	}
	if disabled {
		return nil, ErrDisabled
	}
	return UserByID(d, id)
}

func UserByID(d *sql.DB, id string) (*User, error) {
	return scanUser(d.QueryRow(`SELECT `+userCols+` FROM users WHERE id = ?`, id))
}

// SetPassword replaces a user's password, signs out their other sessions and
// ends a link they may still have.
func SetPassword(d *sql.DB, userID, pw string) error {
	h, err := HashPassword(pw)
	if err != nil {
		return err
	}
	if _, err := d.Exec(`UPDATE users SET password_hash = ? WHERE id = ?`, h, userID); err != nil {
		return err
	}
	d.Exec(`DELETE FROM signin_links WHERE user_id = ?`, userID)
	return EndOtherSessions(d, userID, "")
}

// NewSession creates a session and returns its cookie token.
func NewSession(d *sql.DB, userID string) (string, error) {
	tok := NewToken()
	now := time.Now()
	_, err := d.Exec(`INSERT INTO sessions (token_hash, user_id, expires_at, created_at) VALUES (?, ?, ?, ?)`,
		HashToken(tok), userID, now.Add(SessionTTL).Unix(), now.Unix())
	if err != nil {
		return "", err
	}
	d.Exec(`UPDATE users SET last_seen_at = ? WHERE id = ?`, now.Unix(), userID)
	return tok, nil
}

// seenEvery is how often using the app updates last_seen_at; finer is not worth a write per request.
const seenEvery = time.Hour

func touchSeen(d *sql.DB, userID string, seen int64, now time.Time) {
	if now.Unix()-seen >= int64(seenEvery.Seconds()) {
		d.Exec(`UPDATE users SET last_seen_at = ? WHERE id = ?`, now.Unix(), userID)
	}
}

// SessionUser returns the user of a session token. renew reports that the
// session passed half its lifetime and was extended, so the cookie should be reissued.
func SessionUser(d *sql.DB, tok string) (u *User, renew bool, err error) {
	if tok == "" {
		return nil, false, sql.ErrNoRows
	}
	h := HashToken(tok)
	now := time.Now()
	var exp, seen int64
	u = &User{}
	err = d.QueryRow(`SELECT u.id, u.email, u.name, u.is_admin, u.password_hash IS NOT NULL, u.theme, s.expires_at, coalesce(u.last_seen_at, 0)
		FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.token_hash = ? AND s.expires_at > ? AND u.disabled = 0`,
		h, now.Unix()).Scan(&u.ID, &u.Email, &u.Name, &u.IsAdmin, &u.HasPass, &u.Theme, &exp, &seen)
	if err != nil {
		return nil, false, err
	}
	touchSeen(d, u.ID, seen, now)
	if time.Unix(exp, 0).Sub(now) < SessionTTL/2 {
		d.Exec(`UPDATE sessions SET expires_at = ? WHERE token_hash = ?`, now.Add(SessionTTL).Unix(), h)
		renew = true
	}
	return u, renew, nil
}

func EndSession(d *sql.DB, tok string) {
	d.Exec(`DELETE FROM sessions WHERE token_hash = ?`, HashToken(tok))
}

// NewAPIKey creates a key and returns it once; only its hash is stored.
func NewAPIKey(d *sql.DB, userID, name string) (string, error) {
	key := APIKeyPrefix + NewToken()
	_, err := d.Exec(`INSERT INTO api_keys (id, user_id, name, key_hash, created_at) VALUES (?, ?, ?, ?, ?)`,
		NewID(), userID, strings.TrimSpace(name), HashToken(key), time.Now().Unix())
	return key, err
}

// APIKeyUser returns the owner of an API key.
func APIKeyUser(d *sql.DB, key string) (*User, error) {
	if !strings.HasPrefix(key, APIKeyPrefix) {
		return nil, sql.ErrNoRows
	}
	h := HashToken(key)
	u := &User{}
	var seen int64
	err := d.QueryRow(`SELECT u.id, u.email, u.name, u.is_admin, u.password_hash IS NOT NULL, u.theme, coalesce(u.last_seen_at, 0)
		FROM api_keys k JOIN users u ON u.id = k.user_id WHERE k.key_hash = ? AND u.disabled = 0`, h).
		Scan(&u.ID, &u.Email, &u.Name, &u.IsAdmin, &u.HasPass, &u.Theme, &seen)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	d.Exec(`UPDATE api_keys SET last_used_at = ? WHERE key_hash = ?`, now.Unix(), h)
	touchSeen(d, u.ID, seen, now)
	return u, nil
}

// Secret is the instance key used to encrypt OIDC client secrets and sign the
// OIDC state cookie.
type Secret [32]byte

// LoadSecret returns the instance key. SUBRELAY_SECRET wins when set.
// Otherwise the key lives in dataDir/.secret, created on first start.
func LoadSecret(dataDir string) (Secret, error) {
	raw := os.Getenv("SUBRELAY_SECRET")
	if raw == "" {
		path := filepath.Join(dataDir, ".secret")
		b, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			b = []byte(NewToken())
			err = os.WriteFile(path, b, 0o600)
		}
		if err != nil {
			return Secret{}, err
		}
		raw = strings.TrimSpace(string(b))
	}
	return sha256.Sum256([]byte("subrelay:" + raw)), nil
}

// For derives a key for one purpose. Cookies use it, so that a sealed value
// from one place cannot be opened by handing it in at another.
func (s Secret) For(purpose string) Secret {
	return sha256.Sum256(append([]byte("subrelay for "+purpose+":"), s[:]...))
}

func (s Secret) gcm() cipher.AEAD {
	block, _ := aes.NewCipher(s[:])
	g, _ := cipher.NewGCM(block)
	return g
}

// Seal encrypts and authenticates plain; the result is URL- and cookie-safe.
func (s Secret) Seal(plain string) string {
	g := s.gcm()
	nonce := make([]byte, g.NonceSize())
	rand.Read(nonce)
	return base64.RawURLEncoding.EncodeToString(g.Seal(nonce, nonce, []byte(plain), nil))
}

// Open reverses Seal.
func (s Secret) Open(sealed string) (string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(sealed)
	g := s.gcm()
	if err != nil || len(raw) < g.NonceSize() {
		return "", errors.New("auth: malformed sealed value")
	}
	plain, err := g.Open(nil, raw[:g.NonceSize()], raw[g.NonceSize():], nil)
	return string(plain), err
}
