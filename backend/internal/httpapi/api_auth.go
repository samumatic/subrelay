package httpapi

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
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

type apiKeyIdentity struct {
	KeyID   string
	UserID  string
	IsAdmin bool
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
			// The web app's relay says which signed-in user it's acting for.
			// Trusted only here, after the internal secret checked out.
			if userID := strings.TrimSpace(r.Header.Get("X-SubRelay-User-Id")); userID != "" {
				r = r.WithContext(context.WithValue(r.Context(), requestUserIDKey{}, userID))
			}
			next.ServeHTTP(w, r)
			return
		}

		apiKey := extractAPIKeyFromRequest(r)
		if apiKey == "" {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "api key required"})
			return
		}

		identity, err := s.auth.validateUserAPIKey(r.Context(), apiKey, r.UserAgent())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to validate api key"})
			return
		}
		if identity == nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid api key"})
			return
		}
		if backendRouteRequiresAdmin(path, r.Method) && !identity.IsAdmin {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "admin api key required"})
			return
		}

		r = r.WithContext(context.WithValue(r.Context(), requestUserIDKey{}, identity.UserID))
		next.ServeHTTP(w, r)
	})
}

type requestUserIDKey struct{}

// requestUserID is the SubRelay user a request acts for: the relay's
// signed-in user, or the owner of the API key used. Empty when unknown.
func requestUserID(r *http.Request) string {
	userID, _ := r.Context().Value(requestUserIDKey{}).(string)
	return userID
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

func (a *apiAuthenticator) validateUserAPIKey(ctx context.Context, rawKey, userAgent string) (*apiKeyIdentity, error) {
	if a == nil || strings.TrimSpace(rawKey) == "" {
		return nil, nil
	}

	hashBytes := sha256.Sum256([]byte(rawKey))
	hashHex := hex.EncodeToString(hashBytes[:])

	var keyID string
	var userID string
	var revokedAt sql.NullString
	err := a.db.QueryRowContext(
		ctx,
		`SELECT id, userId, revokedAt FROM subrelay_api_keys WHERE keyHash = ? LIMIT 1`,
		hashHex,
	).Scan(&keyID, &userID, &revokedAt)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	if revokedAt.Valid && strings.TrimSpace(revokedAt.String) != "" {
		return nil, nil
	}

	isAdmin, disabled, err := a.lookupUserRole(ctx, userID)
	if err != nil {
		if errors.Is(err, errUserNotFound) {
			// Key outlived its user (api keys have no foreign key to user).
			return nil, nil
		}
		return nil, err
	}
	if disabled {
		return nil, nil
	}

	_, _ = a.db.ExecContext(
		ctx,
		`UPDATE subrelay_api_keys SET lastUsedAt = ? WHERE id = ?`,
		time.Now().UTC().Format(time.RFC3339Nano),
		keyID,
	)

	_ = userAgent // reserved for future audit columns
	return &apiKeyIdentity{
		KeyID:   keyID,
		UserID:  userID,
		IsAdmin: isAdmin,
	}, nil
}

var errUserNotFound = errors.New("user not found")

func (a *apiAuthenticator) lookupUserRole(ctx context.Context, userID string) (isAdmin bool, disabled bool, err error) {
	if a == nil || strings.TrimSpace(userID) == "" {
		return false, false, nil
	}

	var role sql.NullString
	var disabledValue sql.NullInt64
	err = a.db.QueryRowContext(
		ctx,
		`SELECT role, disabled FROM subrelay_user_meta WHERE userId = ? LIMIT 1`,
		userID,
	).Scan(&role, &disabledValue)
	if err != nil {
		if err == sql.ErrNoRows {
			return false, false, errUserNotFound
		}
		lower := strings.ToLower(err.Error())
		if strings.Contains(lower, "no such table") && strings.Contains(lower, "subrelay_user_meta") {
			// User meta is owned by the frontend auth bootstrap. Fail closed for
			// privilege checks by treating keys as non-admin if the table is absent.
			return false, false, nil
		}
		return false, false, err
	}

	return strings.EqualFold(strings.TrimSpace(role.String), "admin"),
		disabledValue.Valid && disabledValue.Int64 != 0,
		nil
}

func backendRouteRequiresAdmin(path, method string) bool {
	cleanPath := strings.TrimSpace(path)
	isReadMethod := method == http.MethodGet || method == http.MethodHead

	if strings.HasPrefix(cleanPath, "/api/admin/") {
		return true
	}
	if cleanPath == "/api/subscriptions" || strings.HasPrefix(cleanPath, "/api/subscriptions/") {
		return true
	}
	if cleanPath == "/api/imports/auto" || cleanPath == "/api/imports/newpipe" || cleanPath == "/api/imports/opml" {
		return true
	}
	if cleanPath == "/api/imports/history" || strings.HasPrefix(cleanPath, "/api/imports/history/") {
		return !isReadMethod
	}
	if strings.HasPrefix(cleanPath, "/api/connectors/invidious/") || strings.HasPrefix(cleanPath, "/api/connectors/tubeshelf/") {
		if strings.HasSuffix(cleanPath, "/status") && isReadMethod {
			return false
		}
		return true
	}
	// Writes to the shared canonical data need an admin key; reads don't.
	if cleanPath == "/api/sync/subscriptions" || cleanPath == "/api/sync/watched" {
		return !isReadMethod
	}

	return false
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
