package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/samumatic/subrelay/backend/internal/model"
)

const settingsFileName = "settings.json"

func (s *Server) handleAdminSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		settings, err := s.loadSettings()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, settings)
	case http.MethodPut:
		var incoming model.AppSettings
		if err := json.NewDecoder(r.Body).Decode(&incoming); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid settings payload"})
			return
		}
		settings := normalizeSettings(incoming)
		if err := validateSettings(settings); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if err := s.saveSettings(settings); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to store settings"})
			return
		}
		writeJSON(w, http.StatusOK, settings)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (s *Server) loadSettings() (model.AppSettings, error) {
	settings := defaultSettings()
	path := s.settingsPath()

	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if err := s.saveSettings(settings); err != nil {
				return settings, fmt.Errorf("failed to create settings")
			}
			return settings, nil
		}
		return settings, fmt.Errorf("failed to read settings")
	}

	if err := json.Unmarshal(data, &settings); err != nil {
		return settings, fmt.Errorf("invalid settings data")
	}

	settings = normalizeSettings(settings)
	if err := validateSettings(settings); err != nil {
		return settings, err
	}

	return settings, nil
}

func (s *Server) saveSettings(settings model.AppSettings) error {
	if err := s.ensureDataDir(); err != nil {
		return err
	}
	path := s.settingsPath()
	tmpPath := path + ".tmp"

	data, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(tmpPath, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmpPath, path)
}

func (s *Server) ensureDataDir() error {
	return os.MkdirAll(s.dataDir, 0o755)
}

func (s *Server) settingsPath() string {
	return filepath.Join(s.dataDir, settingsFileName)
}

func defaultSettings() model.AppSettings {
	return model.AppSettings{
		BaseURL:                "",
		Timezone:               "UTC",
		SyncIntervalMinutes:    30,
		ImportRetentionDays:    30,
		AutoMergeImports:       false,
		EnableCompanionUploads: true,
		EnableYouTubeImport:    true,
		InvidiousInstance:      "",
		TubeShelfEndpoint:      "",
		Notes:                  "",
		OidcEnabled:            false,
		OidcProviderId:         "oidc",
		OidcProviderName:       "OIDC",
		OidcDiscoveryUrl:       "",
		OidcClientId:           "",
		OidcClientSecret:       "",
		OidcScopes:             "openid email profile",
		OidcPkce:               true,
	}
}

func normalizeSettings(settings model.AppSettings) model.AppSettings {
	if settings.Timezone == "" {
		settings.Timezone = "UTC"
	}
	if settings.SyncIntervalMinutes <= 0 {
		settings.SyncIntervalMinutes = 30
	}
	if settings.SyncIntervalMinutes < 5 {
		settings.SyncIntervalMinutes = 5
	}
	if settings.SyncIntervalMinutes > 1440 {
		settings.SyncIntervalMinutes = 1440
	}
	if settings.ImportRetentionDays <= 0 {
		settings.ImportRetentionDays = 30
	}
	if settings.ImportRetentionDays > 365 {
		settings.ImportRetentionDays = 365
	}
	settings.OidcProviderId = normalizeProviderID(settings.OidcProviderId)
	if strings.TrimSpace(settings.OidcProviderName) == "" {
		settings.OidcProviderName = "OIDC"
	}
	if strings.TrimSpace(settings.OidcScopes) == "" {
		settings.OidcScopes = "openid email profile"
	}

	return settings
}

func validateSettings(settings model.AppSettings) error {
	if settings.BaseURL != "" && !isValidURL(settings.BaseURL) {
		return fmt.Errorf("baseUrl must be a valid URL")
	}
	if settings.InvidiousInstance != "" && !isValidURL(settings.InvidiousInstance) {
		return fmt.Errorf("invidiousInstance must be a valid URL")
	}
	if settings.TubeShelfEndpoint != "" && !isValidURL(settings.TubeShelfEndpoint) {
		return fmt.Errorf("tubeShelfEndpoint must be a valid URL")
	}
	if settings.OidcEnabled {
		if strings.TrimSpace(settings.OidcDiscoveryUrl) == "" {
			return fmt.Errorf("oidcDiscoveryUrl is required when OIDC is enabled")
		}
		if !isValidURL(settings.OidcDiscoveryUrl) {
			return fmt.Errorf("oidcDiscoveryUrl must be a valid URL")
		}
		if strings.TrimSpace(settings.OidcClientId) == "" {
			return fmt.Errorf("oidcClientId is required when OIDC is enabled")
		}
		if strings.TrimSpace(settings.OidcClientSecret) == "" {
			return fmt.Errorf("oidcClientSecret is required when OIDC is enabled")
		}
		if strings.TrimSpace(settings.OidcProviderId) == "" {
			return fmt.Errorf("oidcProviderId is required when OIDC is enabled")
		}
	}
	return nil
}

func isValidURL(value string) bool {
	parsed, err := url.Parse(value)
	if err != nil {
		return false
	}
	if parsed.Scheme == "" || parsed.Host == "" {
		return false
	}
	return parsed.Scheme == "http" || parsed.Scheme == "https"
}

func normalizeProviderID(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "oidc"
	}
	lower := strings.ToLower(trimmed)
	var builder strings.Builder
	for _, r := range lower {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			builder.WriteRune(r)
		} else {
			builder.WriteRune('-')
		}
	}
	result := builder.String()
	result = strings.Trim(result, "-")
	if result == "" {
		return "oidc"
	}
	return result
}
