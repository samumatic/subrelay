package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"testing"
)

func TestValidateUserAPIKeyRejectsDeletedUser(t *testing.T) {
	ctx := context.Background()
	auth, err := newAPIAuthenticator(filepath.Join(t.TempDir(), "auth.sqlite"), "secret")
	if err != nil {
		t.Fatal(err)
	}
	defer auth.db.Close()

	if _, err := auth.db.ExecContext(ctx, `CREATE TABLE subrelay_user_meta (
		userId TEXT PRIMARY KEY, role TEXT NOT NULL, disabled INTEGER NOT NULL DEFAULT 0)`); err != nil {
		t.Fatal(err)
	}

	addKey := func(id, userID, raw string) {
		sum := sha256.Sum256([]byte(raw))
		if _, err := auth.db.ExecContext(ctx,
			`INSERT INTO subrelay_api_keys (id, userId, name, keyPrefix, keyHash, createdAt) VALUES (?, ?, 'k', 'p', ?, 'now')`,
			id, userID, hex.EncodeToString(sum[:])); err != nil {
			t.Fatal(err)
		}
	}
	addKey("k1", "alive", "key-alive")
	addKey("k2", "gone", "key-gone")
	if _, err := auth.db.ExecContext(ctx, `INSERT INTO subrelay_user_meta (userId, role) VALUES ('alive', 'user')`); err != nil {
		t.Fatal(err)
	}

	identity, err := auth.validateUserAPIKey(ctx, "key-alive", "")
	if err != nil || identity == nil || identity.UserID != "alive" {
		t.Fatalf("expected valid identity, got %+v, err %v", identity, err)
	}

	identity, err = auth.validateUserAPIKey(ctx, "key-gone", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if identity != nil {
		t.Fatalf("key of deleted user must be invalid, got %+v", identity)
	}
}
