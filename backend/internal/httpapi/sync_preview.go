package httpapi

import (
	"net/http"
	"time"
)

// syncPreviewResponse describes what the most recent change to the
// canonical subscription list actually did. SubRelay has no queue of
// pending external changes to predict, so "preview" here means the diff
// between the two most recent recorded subscription-list versions (every
// pull, push, import, or manual edit appends one) - the honest answer to
// "what did the last sync change", rather than a guess about the future.
type syncPreviewResponse struct {
	HasHistory bool       `json:"hasHistory"`
	AsOf       *time.Time `json:"asOf,omitempty"`
	Additions  int        `json:"additions"`
	Updates    int        `json:"updates"`
	Removals   int        `json:"removals"`
	Unchanged  int        `json:"unchanged"`
	TotalCount int        `json:"totalCount"`
}

func (s *Server) handleSyncPreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	versions, err := s.store.ListSubscriptionVersions(r.Context(), 2)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load subscription history"})
		return
	}
	if len(versions) == 0 {
		writeJSON(w, http.StatusOK, syncPreviewResponse{HasHistory: false})
		return
	}

	latest, err := s.store.GetSubscriptionVersion(r.Context(), versions[0].ID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load latest subscription version"})
		return
	}
	asOf := latest.CreatedAt

	if len(versions) < 2 {
		// Nothing recorded before this version - there's no prior state to
		// diff against yet.
		writeJSON(w, http.StatusOK, syncPreviewResponse{
			HasHistory: true,
			AsOf:       &asOf,
			TotalCount: len(latest.Subscriptions),
		})
		return
	}

	previous, err := s.store.GetSubscriptionVersion(r.Context(), versions[1].ID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load previous subscription version"})
		return
	}

	diff := computeSubscriptionDiff(previous.Subscriptions, latest.Subscriptions)
	writeJSON(w, http.StatusOK, syncPreviewResponse{
		HasHistory: true,
		AsOf:       &asOf,
		Additions:  diff.Summary.Added,
		Updates:    diff.Summary.Updated,
		Removals:   diff.Summary.Removed,
		Unchanged:  diff.Summary.Unchanged,
		TotalCount: diff.Summary.TotalAfter,
	})
}
