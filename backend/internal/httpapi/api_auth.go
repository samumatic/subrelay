package httpapi

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

type apiAuthenticator struct {
	db             *sql.DB
	internalSecret string
}

func newAPIAuthenticator(dbPath, internalSecret string) (*apiAuthenticator, error) {
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("failed to open auth sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetConnMaxLifetime(0)

	auth := &apiAuthenticator{
		db:             db,
		internalSecret: strings.TrimSpace(internalSecret),
	}
	if err := auth.initSchema(context.Background()); err != nil {
		_ = db.Close()
		return nil, err
	}

	return auth, nil
}

func (a *apiAuthenticator) initSchema(ctx context.Context) error {
	statements := []string{
		`PRAGMA journal_mode = WAL;`,
		`PRAGMA busy_timeout = 5000;`,
		`CREATE TABLE IF NOT EXISTS subrelay_api_keys (
			id TEXT PRIMARY KEY,
			userId TEXT NOT NULL,
			name TEXT NOT NULL,
			keyPrefix TEXT NOT NULL,
			keyHash TEXT NOT NULL UNIQUE,
			createdAt TEXT NOT NULL,
			lastUsedAt TEXT,
			revokedAt TEXT
		);`,
		`CREATE INDEX IF NOT EXISTS idx_subrelay_api_keys_user ON subrelay_api_keys(userId);`,
		`CREATE INDEX IF NOT EXISTS idx_subrelay_api_keys_hash ON subrelay_api_keys(keyHash);`,
	}

	for _, stmt := range statements {
		if _, err := a.db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("failed to initialize api key schema: %w", err)
		}
	}
	return nil
}

func (s *Server) withAPIAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions {
			next.ServeHTTP(w, r)
			return
		}

		path := r.URL.Path
		if path == "/" || path == "/healthz" || !strings.HasPrefix(path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}

		if s.auth == nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "api auth unavailable"})
			return
		}

		if s.auth.isInternalAuthorized(r) {
			next.ServeHTTP(w, r)
			return
		}

		apiKey := extractAPIKeyFromRequest(r)
		if apiKey == "" {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "api key required"})
			return
		}

		ok, err := s.auth.validateUserAPIKey(r.Context(), apiKey, r.UserAgent())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to validate api key"})
			return
		}
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid api key"})
			return
		}

		next.ServeHTTP(w, r)
	})
}

func (a *apiAuthenticator) isInternalAuthorized(r *http.Request) bool {
	if a == nil || a.internalSecret == "" {
		return false
	}
	return subtleConstantEqual(strings.TrimSpace(r.Header.Get("X-SubRelay-Internal-Auth")), a.internalSecret)
}

func extractAPIKeyFromRequest(r *http.Request) string {
	if token := strings.TrimSpace(r.Header.Get("X-API-Key")); token != "" {
		return token
	}

	authHeader := strings.TrimSpace(r.Header.Get("Authorization"))
	if authHeader == "" {
		return ""
	}

	parts := strings.Fields(authHeader)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return ""
	}
	return strings.TrimSpace(parts[1])
}

func (a *apiAuthenticator) validateUserAPIKey(ctx context.Context, rawKey, userAgent string) (bool, error) {
	if a == nil || strings.TrimSpace(rawKey) == "" {
		return false, nil
	}

	hashBytes := sha256.Sum256([]byte(rawKey))
	hashHex := hex.EncodeToString(hashBytes[:])

	var keyID string
	var revokedAt sql.NullString
	err := a.db.QueryRowContext(
		ctx,
		`SELECT id, revokedAt FROM subrelay_api_keys WHERE keyHash = ? LIMIT 1`,
		hashHex,
	).Scan(&keyID, &revokedAt)
	if err != nil {
		if err == sql.ErrNoRows {
			return false, nil
		}
		return false, err
	}
	if revokedAt.Valid && strings.TrimSpace(revokedAt.String) != "" {
		return false, nil
	}

	_, _ = a.db.ExecContext(
		ctx,
		`UPDATE subrelay_api_keys SET lastUsedAt = ? WHERE id = ?`,
		time.Now().UTC().Format(time.RFC3339Nano),
		keyID,
	)

	_ = userAgent // reserved for future audit columns
	return true, nil
}

func subtleConstantEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	var diff byte
	for i := 0; i < len(a); i++ {
		diff |= a[i] ^ b[i]
	}
	return diff == 0
}
