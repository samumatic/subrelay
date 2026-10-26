package httpapi

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/samumatic/subrelay/backend/internal/model"
)

type subscriptionPayload struct {
	Title     string `json:"title"`
	ChannelID string `json:"channelId"`
	Source    string `json:"source"`
	// Groups is a pointer so PATCH can tell "leave groups alone" (absent)
	// apart from "remove from all groups" (an empty array).
	Groups *[]string `json:"groups"`
}

type subscriptionRestorePayload struct {
	VersionID int64 `json:"versionId"`
}

func (s *Server) handleSubscriptions(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.listSubscriptions(w, r)
	case http.MethodPost:
		s.createSubscription(w, r)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleSubscriptionByID(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/subscriptions/")
	if id == "" || strings.Contains(id, "/") {
		http.NotFound(w, r)
		return
	}

	switch r.Method {
	case http.MethodPatch:
		s.updateSubscription(w, r, id)
	case http.MethodDelete:
		s.deleteSubscription(w, r, id)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleSubscriptionHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	path := strings.TrimPrefix(r.URL.Path, "/api/subscriptions/history")
	path = strings.Trim(path, "/")
	if path == "" {
		versions, err := s.store.ListSubscriptionVersions(r.Context(), 200)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load subscription history"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"versions": versions})
		return
	}

	versionID, err := strconv.ParseInt(path, 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid version id"})
		return
	}

	version, err := s.store.GetSubscriptionVersion(r.Context(), versionID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "subscription version not found"})
		return
	}

	current, err := s.store.ListSubscriptions(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load current subscriptions"})
		return
	}

	diff := computeSubscriptionDiff(current, version.Subscriptions)
	writeJSON(w, http.StatusOK, map[string]any{
		"version": version,
		"diff":    diff,
	})
}

func (s *Server) handleSubscriptionRestore(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	var payload subscriptionRestorePayload
	r.Body = http.MaxBytesReader(w, r.Body, maxSmallJSONPayloadSize)
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	if payload.VersionID <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "versionId is required"})
		return
	}

	version, err := s.store.GetSubscriptionVersion(r.Context(), payload.VersionID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "subscription version not found"})
		return
	}

	s.subsMu.Lock()
	defer s.subsMu.Unlock()

	current, err := s.store.ListSubscriptions(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load current subscriptions"})
		return
	}

	diff := computeSubscriptionDiff(current, version.Subscriptions)
	if err := s.store.SaveSubscriptions(r.Context(), version.Subscriptions); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to restore subscriptions"})
		return
	}
	// Channels dropped by the restore are deliberate removals; channels the
	// restored version brings back are deliberate re-adds.
	recordTombstoneChanges(r.Context(), s.store, current, version.Subscriptions)

	writeJSON(w, http.StatusOK, map[string]any{
		"status":             "restored",
		"restoredVersionId":  payload.VersionID,
		"subscriptionCount":  len(version.Subscriptions),
		"changesToApply":     diff.Summary,
		"restoredAt":         time.Now().UTC(),
		"restoredSampleSize": minInt(10, len(version.Subscriptions)),
	})
}

func (s *Server) listSubscriptions(w http.ResponseWriter, r *http.Request) {
	subscriptions, err := s.store.ListSubscriptions(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load subscriptions"})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"subscriptions": subscriptions})
}

func (s *Server) createSubscription(w http.ResponseWriter, r *http.Request) {
	var payload subscriptionPayload
	r.Body = http.MaxBytesReader(w, r.Body, maxSmallJSONPayloadSize)
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}

	channelID := strings.TrimSpace(payload.ChannelID)
	if channelID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "channelId is required"})
		return
	}

	title := strings.TrimSpace(payload.Title)
	if title == "" {
		title = channelID
	}

	s.subsMu.Lock()
	defer s.subsMu.Unlock()

	subscriptions, err := s.store.ListSubscriptions(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load subscriptions"})
		return
	}

	for _, sub := range subscriptions {
		if strings.EqualFold(sub.ChannelID, channelID) {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "subscription already exists"})
			return
		}
	}

	subscription := model.Subscription{
		ID:        newSubscriptionID(),
		Title:     title,
		ChannelID: channelID,
		Source:    normalizeSource(payload.Source),
		UpdatedAt: time.Now().UTC(),
	}
	if payload.Groups != nil {
		subscription.Groups = normalizeGroups(*payload.Groups)
	}

	subscriptions = append(subscriptions, subscription)
	if err := s.store.SaveSubscriptions(r.Context(), subscriptions); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to save subscriptions"})
		return
	}
	// A manual add is an explicit re-add: lift any deletion memory for it.
	clearTombstonesFor(r.Context(), s.store, []model.Subscription{subscription})

	writeJSON(w, http.StatusCreated, map[string]any{"subscription": subscription})
}

func (s *Server) updateSubscription(w http.ResponseWriter, r *http.Request, id string) {
	var payload subscriptionPayload
	r.Body = http.MaxBytesReader(w, r.Body, maxSmallJSONPayloadSize)
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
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
	updated := false
	channelID := strings.TrimSpace(payload.ChannelID)
	if channelID != "" {
		for _, sub := range subscriptions {
			if sub.ID != id && strings.EqualFold(sub.ChannelID, channelID) {
				writeJSON(w, http.StatusConflict, map[string]string{"error": "subscription already exists"})
				return
			}
		}
	}
	for idx, sub := range subscriptions {
		if sub.ID != id {
			continue
		}

		if strings.TrimSpace(payload.Title) != "" {
			sub.Title = strings.TrimSpace(payload.Title)
		}
		if channelID != "" {
			sub.ChannelID = channelID
		}
		if strings.TrimSpace(payload.Source) != "" {
			sub.Source = normalizeSource(payload.Source)
		}
		if payload.Groups != nil {
			sub.Groups = normalizeGroups(*payload.Groups)
		}
		sub.UpdatedAt = time.Now().UTC()

		subscriptions[idx] = sub
		updated = true
		break
	}

	if !updated {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "subscription not found"})
		return
	}

	if err := s.store.SaveSubscriptions(r.Context(), subscriptions); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to save subscriptions"})
		return
	}
	recordTombstoneChanges(r.Context(), s.store, before, subscriptions)

	writeJSON(w, http.StatusOK, map[string]any{"subscriptionId": id})
}

func (s *Server) deleteSubscription(w http.ResponseWriter, r *http.Request, id string) {
	s.subsMu.Lock()
	defer s.subsMu.Unlock()

	subscriptions, err := s.store.ListSubscriptions(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load subscriptions"})
		return
	}

	next := make([]model.Subscription, 0, len(subscriptions))
	found := false
	for _, sub := range subscriptions {
		if sub.ID == id {
			found = true
			continue
		}
		next = append(next, sub)
	}

	if !found {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "subscription not found"})
		return
	}

	if err := s.store.SaveSubscriptions(r.Context(), next); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to save subscriptions"})
		return
	}
	recordTombstoneChanges(r.Context(), s.store, subscriptions, next)

	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func normalizeSource(value string) string {
	source := strings.TrimSpace(value)
	if source == "" {
		return "manual"
	}
	return source
}

func newSubscriptionID() string {
	random := make([]byte, 4)
	if _, err := rand.Read(random); err != nil {
		return fmt.Sprintf("sub_%s", time.Now().UTC().Format("20060102T150405"))
	}
	return fmt.Sprintf("sub_%s_%s", time.Now().UTC().Format("20060102T150405"), hex.EncodeToString(random))
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
