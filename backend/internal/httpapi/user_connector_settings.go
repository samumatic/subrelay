package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

// tubeShelfTarget is one TubeShelf instance to sync with, plus the TubeShelf
// API key (if any) the user saved for it. TubeShelf's API requires a signed-in
// user, so without a key only unauthenticated/compatible endpoints work.
type tubeShelfTarget struct {
	Endpoint    string
	APIKey      string
	SyncWatched bool
}

type tubeShelfConnectorConfig struct {
	Endpoint string `json:"endpoint"`
	APIKey   string `json:"apiKey"`
	// SyncWatched is a pointer so configs saved before watched sync existed
	// (no field) default to on.
	SyncWatched *bool `json:"syncWatched"`
}

func (c tubeShelfConnectorConfig) syncWatched() bool {
	return c.SyncWatched == nil || *c.SyncWatched
}

// tubeShelfUserConfig is what a connector request needs from the calling
// user's saved TubeShelf settings.
type tubeShelfUserConfig struct {
	APIKey      string
	SyncWatched bool
}

// listEnabledTubeShelfEndpoints reads the per-user connector settings the
// frontend writes into subrelay_user_connector_settings (the same sqlite
// file api_auth.go already opens for API keys/roles) and returns the
// distinct, non-empty TubeShelf endpoint/key pairs for users who have
// enabled it.
//
// Unlike Invidious, whose auth token is never persisted, TubeShelf's
// credential is a revocable, subscription-scoped API key the user saves
// deliberately so the background scheduler can pull automatically.
func (a *apiAuthenticator) listEnabledTubeShelfEndpoints(ctx context.Context) ([]tubeShelfTarget, error) {
	if a == nil {
		return nil, nil
	}

	rows, err := a.db.QueryContext(
		ctx,
		`SELECT config FROM subrelay_user_connector_settings WHERE connectorId = 'tubeshelf' AND enabled = 1`,
	)
	if err != nil {
		if isMissingTableErr(err) {
			// No user has ever visited the connectors page yet.
			return nil, nil
		}
		return nil, err
	}
	defer rows.Close()

	seen := make(map[tubeShelfTarget]struct{})
	targets := make([]tubeShelfTarget, 0)

	for rows.Next() {
		var configRaw string
		if err := rows.Scan(&configRaw); err != nil {
			continue
		}

		var config tubeShelfConnectorConfig
		if err := json.Unmarshal([]byte(configRaw), &config); err != nil {
			continue
		}

		target := tubeShelfTarget{
			Endpoint:    strings.TrimSpace(config.Endpoint),
			APIKey:      strings.TrimSpace(config.APIKey),
			SyncWatched: config.syncWatched(),
		}
		if target.Endpoint == "" {
			continue
		}
		if _, exists := seen[target]; exists {
			continue
		}
		seen[target] = struct{}{}
		targets = append(targets, target)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return targets, nil
}

// tubeShelfUserConfigFor returns userID's saved TubeShelf settings. The API
// key is only returned if they saved it for endpoint - a key is never sent to
// any other host, even one the same user names in a request.
func (a *apiAuthenticator) tubeShelfUserConfigFor(ctx context.Context, userID, endpoint string) (tubeShelfUserConfig, error) {
	out := tubeShelfUserConfig{SyncWatched: true}
	if a == nil || strings.TrimSpace(userID) == "" {
		return out, nil
	}

	var configRaw string
	err := a.db.QueryRowContext(
		ctx,
		`SELECT config FROM subrelay_user_connector_settings WHERE userId = ? AND connectorId = 'tubeshelf'`,
		userID,
	).Scan(&configRaw)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) || isMissingTableErr(err) {
			return out, nil
		}
		return out, err
	}

	var config tubeShelfConnectorConfig
	if err := json.Unmarshal([]byte(configRaw), &config); err != nil {
		return out, nil
	}
	out.SyncWatched = config.syncWatched()

	// endpoint was already validated by the caller; this only has to decide
	// whether it's the same URL the key was saved with.
	apiKey := strings.TrimSpace(config.APIKey)
	if apiKey != "" && comparableTubeShelfEndpoint(config.Endpoint) == comparableTubeShelfEndpoint(endpoint) {
		out.APIKey = apiKey
	}
	return out, nil
}

func comparableTubeShelfEndpoint(raw string) string {
	endpoint := strings.TrimSpace(raw)
	if endpoint == "" {
		return ""
	}
	if !strings.HasPrefix(endpoint, "http://") && !strings.HasPrefix(endpoint, "https://") {
		endpoint = "https://" + endpoint
	}
	return strings.ToLower(strings.TrimRight(endpoint, "/"))
}

func isMissingTableErr(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "no such table")
}
