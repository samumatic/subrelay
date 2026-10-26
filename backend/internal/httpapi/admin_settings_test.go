package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/samumatic/subrelay/backend/internal/model"
	"github.com/samumatic/subrelay/backend/internal/store/memory"
)

func TestPutSettingsKeepsOmittedFields(t *testing.T) {
	st := memory.New()
	if err := st.SaveSettings(t.Context(), model.AppSettings{
		Timezone: "Europe/Berlin", EnableInvidiousSync: true, EnableTubeShelfSync: true, EnableYouTubeImport: true,
	}); err != nil {
		t.Fatal(err)
	}
	s := &Server{store: st}

	req := httptest.NewRequest(http.MethodPut, "/api/admin/settings", strings.NewReader(`{"timezone":"UTC"}`))
	rec := httptest.NewRecorder()
	s.handleAdminSettings(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}

	got, err := st.LoadSettings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got.Timezone != "UTC" || !got.EnableInvidiousSync || !got.EnableTubeShelfSync || !got.EnableYouTubeImport {
		t.Errorf("omitted fields were reset: %+v", got)
	}
}

func TestPutSettingsRejectsOversizedBody(t *testing.T) {
	s := &Server{store: memory.New()}
	body := `{"notes":"` + strings.Repeat("a", maxSmallJSONPayloadSize+1) + `"}`
	req := httptest.NewRequest(http.MethodPut, "/api/admin/settings", strings.NewReader(body))
	rec := httptest.NewRecorder()
	s.handleAdminSettings(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status %d, want 400", rec.Code)
	}
}

func TestLoadSettingsDoesNotValidateStoredValues(t *testing.T) {
	st := memory.New()
	if err := st.SaveSettings(t.Context(), model.AppSettings{
		InvidiousInstance: "http://does-not-resolve.invalid",
		TubeShelfEndpoint: "not a url",
		OidcEnabled:       true,
	}); err != nil {
		t.Fatal(err)
	}
	s := &Server{store: st}

	if _, err := s.loadSettings(t.Context()); err != nil {
		t.Fatalf("loadSettings must not validate: %v", err)
	}

	rec := httptest.NewRecorder()
	s.handleAdminSettings(rec, httptest.NewRequest(http.MethodGet, "/api/admin/settings", nil))
	if rec.Code != http.StatusOK {
		t.Errorf("GET status %d, want 200 so admin can fix settings", rec.Code)
	}

	// PUT still validates.
	rec = httptest.NewRecorder()
	s.handleAdminSettings(rec, httptest.NewRequest(http.MethodPut, "/api/admin/settings", strings.NewReader(`{}`)))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("PUT status %d, want 400", rec.Code)
	}
}
