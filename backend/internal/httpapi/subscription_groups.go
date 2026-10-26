package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/samumatic/subrelay/backend/internal/model"
)

type subscriptionGroupsRequest struct {
	// Action is one of: add, remove, rename, delete.
	Action string `json:"action"`
	// Group is the target group (add/remove/delete) or the current name (rename).
	Group string `json:"group"`
	// NewName is the new name for rename. Renaming onto an existing group
	// merges the two.
	NewName string `json:"newName"`
	// IDs are the subscription ids to add to / remove from Group.
	IDs []string `json:"ids"`
}

// handleSubscriptionGroups lists channel groups (GET) and applies one group
// operation across many channels as a single save (POST), so bulk
// organizing produces one history snapshot rather than one per channel.
func (s *Server) handleSubscriptionGroups(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		subscriptions, err := s.store.ListSubscriptions(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load subscriptions"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"groups": summarizeGroups(subscriptions)})
	case http.MethodPost:
		s.applySubscriptionGroupAction(w, r)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (s *Server) applySubscriptionGroupAction(w http.ResponseWriter, r *http.Request) {
	var payload subscriptionGroupsRequest
	r.Body = http.MaxBytesReader(w, r.Body, maxSmallJSONPayloadSize)
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}

	action := strings.ToLower(strings.TrimSpace(payload.Action))
	group := normalizeGroupName(payload.Group)
	if group == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "group is required"})
		return
	}

	var newName string
	targetIDs := make(map[string]bool, len(payload.IDs))
	switch action {
	case "add", "remove":
		for _, id := range payload.IDs {
			if id = strings.TrimSpace(id); id != "" {
				targetIDs[id] = true
			}
		}
		if len(targetIDs) == 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ids are required"})
			return
		}
	case "rename":
		newName = normalizeGroupName(payload.NewName)
		if newName == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "newName is required"})
			return
		}
	case "delete":
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported action (use add, remove, rename, or delete)"})
		return
	}

	s.subsMu.Lock()
	defer s.subsMu.Unlock()

	subscriptions, err := s.store.ListSubscriptions(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load subscriptions"})
		return
	}

	before := append([]model.Subscription(nil), subscriptions...)
	now := time.Now().UTC()
	changed := 0
	for idx, sub := range subscriptions {
		var next []string
		switch action {
		case "add":
			if !targetIDs[sub.ID] || hasGroup(sub.Groups, group) {
				continue
			}
			next = unionGroups(sub.Groups, []string{group})
		case "remove":
			if !targetIDs[sub.ID] || !hasGroup(sub.Groups, group) {
				continue
			}
			next = withoutGroup(sub.Groups, group)
		case "rename":
			if !hasGroup(sub.Groups, group) {
				continue
			}
			renamed := make([]string, 0, len(sub.Groups))
			for _, name := range sub.Groups {
				if strings.EqualFold(name, group) {
					name = newName
				}
				renamed = append(renamed, name)
			}
			next = normalizeGroups(renamed)
		case "delete":
			if !hasGroup(sub.Groups, group) {
				continue
			}
			next = withoutGroup(sub.Groups, group)
		}
		sub.Groups = next
		sub.UpdatedAt = now
		subscriptions[idx] = sub
		changed++
	}

	if changed > 0 {
		if err := s.store.SaveSubscriptions(r.Context(), subscriptions); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to save subscriptions"})
			return
		}
		// remove/delete/rename drop memberships (tombstoned so a pull can't
		// restore them); add/rename-target are explicit and clear them.
		recordTombstoneChanges(r.Context(), s.store, before, subscriptions)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"action":  action,
		"changed": changed,
		"groups":  summarizeGroups(subscriptions),
	})
}

func withoutGroup(groups []string, name string) []string {
	out := make([]string, 0, len(groups))
	for _, existing := range groups {
		if !strings.EqualFold(existing, name) {
			out = append(out, existing)
		}
	}
	return normalizeGroups(out)
}
