package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/samumatic/subrelay/backend/internal/model"
	"github.com/samumatic/subrelay/backend/internal/store"
)

type Server struct {
	store   store.Store
	dataDir string
	auth    *apiAuthenticator

	// subsMu serializes every load-modify-save of the subscription list, so
	// concurrent handlers and the scheduler can't overwrite each other. Never
	// hold it across outbound network calls.
	subsMu sync.Mutex

	schedulerMu     sync.Mutex
	schedulerStatus map[string]syncRunStatus

	// watchedSyncLocks serializes watched syncs per TubeShelf endpoint, so a
	// manual pull and a scheduled run never interleave for the same target.
	watchedSyncLocks sync.Map // endpoint -> *sync.Mutex
	lastWatchedSync  atomic.Pointer[watchedSyncStatus]
}

type Config struct {
	DataDir           string
	InternalAPISecret string
}

func NewServer(store store.Store, cfg Config) (*Server, error) {
	dataDir := cfg.DataDir
	if dataDir == "" {
		dataDir = "data"
	}

	auth, err := newAPIAuthenticator(filepath.Join(dataDir, "subrelay.sqlite"), cfg.InternalAPISecret)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize api auth: %w", err)
	}

	return &Server{store: store, dataDir: dataDir, auth: auth, schedulerStatus: make(map[string]syncRunStatus)}, nil
}

func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/", s.handleRoot)
	mux.HandleFunc("/healthz", s.handleHealth)
	mux.HandleFunc("/api/connectors", s.handleConnectors)
	mux.HandleFunc("/api/sync/capabilities", s.handleSyncCapabilities)
	mux.HandleFunc("/api/sync/subscriptions", s.handleSyncSubscriptions)
	mux.HandleFunc("/api/sync/preview", s.handleSyncPreview)
	mux.HandleFunc("/api/sync/watched", s.handleSyncWatched)
	mux.HandleFunc("/api/admin/settings", s.handleAdminSettings)
	mux.HandleFunc("/api/admin/settings/", s.handleAdminSettings)
	mux.HandleFunc("/api/subscriptions", s.handleSubscriptions)
	mux.HandleFunc("/api/subscriptions/history", s.handleSubscriptionHistory)
	mux.HandleFunc("/api/subscriptions/history/", s.handleSubscriptionHistory)
	mux.HandleFunc("/api/subscriptions/restore", s.handleSubscriptionRestore)
	mux.HandleFunc("/api/subscriptions/groups", s.handleSubscriptionGroups)
	mux.HandleFunc("/api/subscriptions/", s.handleSubscriptionByID)
	mux.HandleFunc("/api/imports/auto", s.handleAutoImport)
	mux.HandleFunc("/api/imports/newpipe", s.handleNewPipeImport)
	mux.HandleFunc("/api/imports/opml", s.handleOPMLImport)
	mux.HandleFunc("/api/imports/history", s.handleImportHistory)
	mux.HandleFunc("/api/connectors/invidious/status", s.handleInvidiousStatus)
	mux.HandleFunc("/api/connectors/invidious/pull", s.handleInvidiousPull)
	mux.HandleFunc("/api/connectors/invidious/push", s.handleInvidiousPush)
	mux.HandleFunc("/api/connectors/tubeshelf/status", s.handleTubeShelfStatus)
	mux.HandleFunc("/api/connectors/tubeshelf/pull", s.handleTubeShelfPull)
	mux.HandleFunc("/api/connectors/tubeshelf/push", s.handleTubeShelfPush)

	return withCORS(s.withAPIAuth(mux))
}

func (s *Server) handleRoot(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"service": "subrelay-api",
		"status":  "online",
	})
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleConnectors(w http.ResponseWriter, r *http.Request) {
	settings, err := s.loadSettings(r.Context())
	if err != nil {
		settings = model.AppSettings{
			EnableCompanionUploads: true,
			EnableInvidiousSync:    true,
			EnableTubeShelfSync:    true,
			EnableYouTubeImport:    true,
		}
	}

	newPipeStatus := "available"
	if !settings.EnableCompanionUploads {
		newPipeStatus = "disabled"
	}

	// FreeTube has no network API to pull/push against - it's a desktop app
	// with a local subscription store - so, like NewPipe, its only sync path
	// is a file upload through /api/imports/auto. That's been fully
	// implemented since looksLikeFreeTubeJSONItem was added (same handler,
	// same settings.EnableCompanionUploads gate); this just stopped
	// hardcoding "planned" for it.
	freeTubeStatus := "available"
	if !settings.EnableCompanionUploads {
		freeTubeStatus = "disabled"
	}

	invidiousStatus := "available"
	if !settings.EnableInvidiousSync {
		invidiousStatus = "disabled"
	}

	tubeShelfStatus := "available"
	if !settings.EnableTubeShelfSync {
		tubeShelfStatus = "disabled"
	}

	youTubeStatus := "available"
	if !settings.EnableYouTubeImport {
		youTubeStatus = "disabled"
	}

	connectors := []model.Connector{
		{ID: "freetube", Name: "FreeTube", Category: "frontend", Capabilities: []string{"import", "export"}, Status: freeTubeStatus},
		{ID: "invidious", Name: "Invidious", Category: "frontend", Capabilities: []string{"pull", "push"}, Status: invidiousStatus},
		{ID: "newpipe", Name: "NewPipe", Category: "frontend", Capabilities: []string{"import", "export"}, Status: newPipeStatus},
		{ID: "tubeshelf", Name: "TubeShelf", Category: "frontend", Capabilities: []string{"import", "export"}, Status: tubeShelfStatus},
		{ID: "youtube", Name: "YouTube", Category: "import", Capabilities: []string{"import"}, Status: youTubeStatus},
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"connectors": connectors,
		"updatedAt":  time.Now().UTC(),
	})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET,POST,PUT,PATCH,DELETE,OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-API-Key")

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		next.ServeHTTP(w, r)
	})
}
