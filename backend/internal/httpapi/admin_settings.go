package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/samumatic/subrelay/backend/internal/model"
)

// maxSmallJSONPayloadSize caps small JSON request bodies (settings, subscriptions, connector payloads).
const maxSmallJSONPayloadSize = 1 << 20

func (s *Server) handleAdminSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		settings, err := s.loadSettings(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, settings)
	case http.MethodPut:
		// Decode onto the stored settings so omitted fields keep their values.
		incoming, err := s.loadSettings(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxSmallJSONPayloadSize)
		if err := json.NewDecoder(r.Body).Decode(&incoming); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid settings payload"})
			return
		}
		settings := normalizeSettings(incoming)
		if err := validateSettings(settings); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if err := s.saveSettings(r.Context(), settings); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to store settings"})
			return
		}
		writeJSON(w, http.StatusOK, settings)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (s *Server) loadSettings(ctx context.Context) (model.AppSettings, error) {
	settings, err := s.store.LoadSettings(ctx)
	if err != nil {
		return model.AppSettings{}, fmt.Errorf("failed to read settings")
	}

	// Only normalize here. Full validation (including DNS lookups) runs on PUT;
	// a stored value that later fails validation must not break every handler.
	return normalizeSettings(settings), nil
}

func (s *Server) saveSettings(ctx context.Context, settings model.AppSettings) error {
	return s.store.SaveSettings(ctx, settings)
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
	if !settings.OidcEnabled {
		settings.DisableEmailPasswordLogin = false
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
	if settings.InvidiousInstance != "" {
		if err := validateSafeOutboundURL(settings.InvidiousInstance, "invidiousInstance"); err != nil {
			return err
		}
	}
	if settings.TubeShelfEndpoint != "" && !isValidURL(settings.TubeShelfEndpoint) {
		return fmt.Errorf("tubeShelfEndpoint must be a valid URL")
	}
	if settings.TubeShelfEndpoint != "" {
		if err := validateSafeOutboundURL(settings.TubeShelfEndpoint, "tubeShelfEndpoint"); err != nil {
			return err
		}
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
