package auth

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

// LinkTTL is how long an invitation or a link for a forgotten password works.
const LinkTTL = 7 * 24 * time.Hour

var ErrLinkGone = errors.New("this link no longer works; ask for a new one")

// NewLink makes a one-time link token for a user. An earlier one stops working.
func NewLink(d *sql.DB, s Secret, userID string) error {
	tok := NewToken()
	_, err := d.Exec(`INSERT INTO signin_links (user_id, token_hash, sealed, expires_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(user_id) DO UPDATE SET token_hash = excluded.token_hash, sealed = excluded.sealed, expires_at = excluded.expires_at`,
		userID, HashToken(tok), s.Seal(tok), time.Now().Add(LinkTTL).Unix())
	return err
}

// OpenLink returns the token of a user's link that still works, or "".
func OpenLink(d *sql.DB, s Secret, userID string) (tok string, expires int64) {
	var sealed string
	if d.QueryRow(`SELECT sealed, expires_at FROM signin_links WHERE user_id = ? AND expires_at > ?`, userID, time.Now().Unix()).Scan(&sealed, &expires) != nil {
		return "", 0
	}
	tok, err := s.Open(sealed)
	if err != nil {
		return "", 0
	}
	return tok, expires
}

// LinkUser returns whom a link is for, without using it up.
func LinkUser(d *sql.DB, tok string) (*User, error) {
	u, err := scanUser(d.QueryRow(`SELECT `+userCols+` FROM users WHERE disabled = 0 AND id =
		(SELECT user_id FROM signin_links WHERE token_hash = ? AND expires_at > ?)`, HashToken(tok), time.Now().Unix()))
	if err != nil {
		return nil, ErrLinkGone
	}
	return u, nil
}

// UseLink sets the password somebody chose through a link. The link and all
// earlier sessions end. An empty name keeps the one there is.
func UseLink(d *sql.DB, tok, name, pw string) (*User, error) {
	name, err := cleanName(name)
	if err != nil {
		return nil, err
	}
	u, err := LinkUser(d, tok)
	if err != nil {
		return nil, err
	}
	h, err := HashPassword(pw)
	if err != nil {
		return nil, err
	}
	tx, err := d.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// Deleting comes first: of two people who send the form at once, one wins.
	res, err := tx.Exec(`DELETE FROM signin_links WHERE token_hash = ?`, HashToken(tok))
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrLinkGone
	}
	if _, err := tx.Exec(`UPDATE users SET password_hash = ?, name = CASE ? WHEN '' THEN name ELSE ? END WHERE id = ?`, h, name, name, u.ID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`DELETE FROM sessions WHERE user_id = ?`, u.ID); err != nil {
		return nil, err
	}
	return u, tx.Commit()
}

func cleanName(name string) (string, error) {
	// Longer names break the list of people.
	if name = strings.TrimSpace(name); len(name) > 80 {
		return "", errors.New("name is too long")
	}
	return name, nil
}

func cleanEmail(email string) (string, error) {
	if email = strings.TrimSpace(email); !strings.Contains(email, "@") {
		return "", errors.New("enter a valid email address")
	}
	return email, nil
}

// SetProfile changes a user's name and address. own says that a member typed
// the address for themselves, so that nobody vouches for it.
func SetProfile(d *sql.DB, userID, name, email string, own bool) error {
	name, err := cleanName(name)
	if err != nil {
		return err
	}
	if email, err = cleanEmail(email); err != nil {
		return err
	}
	_, err = d.Exec(`UPDATE users SET name = ?, email = ?, email_unproven = CASE WHEN email != ? THEN ? ELSE email_unproven END WHERE id = ?`,
		name, email, email, own, userID)
	if err != nil && strings.Contains(err.Error(), "UNIQUE") {
		return ErrEmailTaken
	}
	return err
}

// SetUnproven notes whether anybody vouches for a user's address.
func SetUnproven(d *sql.DB, userID string, unproven bool) error {
	_, err := d.Exec(`UPDATE users SET email_unproven = ? WHERE id = ?`, unproven, userID)
	return err
}

// EndOtherSessions signs a user out everywhere but where keep is used. An
// empty keep ends all of them.
func EndOtherSessions(d *sql.DB, userID, keep string) error {
	_, err := d.Exec(`DELETE FROM sessions WHERE user_id = ? AND token_hash != ?`, userID, HashToken(keep))
	return err
}
