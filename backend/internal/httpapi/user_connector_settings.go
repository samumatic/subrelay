package httpapi

import (
	"context"
	"encoding/json"
	"strings"
)

// listEnabledTubeShelfEndpoints reads the per-user connector settings the
// frontend writes into subrelay_user_connector_settings (the same sqlite
// file api_auth.go already opens for API keys/roles) and returns the
// distinct, non-empty TubeShelf endpoints for users who have enabled it.
//
// TubeShelf needs no secret beyond a URL, so - unlike Invidious, whose auth
// token is never persisted - it's safe for the background scheduler to pull
// it automatically on the admin's configured interval.
func (a *apiAuthenticator) listEnabledTubeShelfEndpoints(ctx context.Context) ([]string, error) {
	if a == nil {
		return nil, nil
	}

	rows, err := a.db.QueryContext(
		ctx,
		`SELECT config FROM subrelay_user_connector_settings WHERE connectorId = 'tubeshelf' AND enabled = 1`,
	)
	if err != nil {
		lower := strings.ToLower(err.Error())
		if strings.Contains(lower, "no such table") {
			// No user has ever visited the connectors page yet.
			return nil, nil
		}
		return nil, err
	}
	defer rows.Close()

	seen := make(map[string]struct{})
	endpoints := make([]string, 0)

	for rows.Next() {
		var configRaw string
		if err := rows.Scan(&configRaw); err != nil {
			continue
		}

		var config struct {
			Endpoint string `json:"endpoint"`
		}
		if err := json.Unmarshal([]byte(configRaw), &config); err != nil {
			continue
		}

		endpoint := strings.TrimSpace(config.Endpoint)
		if endpoint == "" {
			continue
		}
		if _, exists := seen[endpoint]; exists {
			continue
		}
		seen[endpoint] = struct{}{}
		endpoints = append(endpoints, endpoint)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return endpoints, nil
}
