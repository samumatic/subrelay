package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/samumatic/subrelay/backend/internal/model"
)

const invidiousRequestTimeout = 20 * time.Second

type invidiousSyncRequest struct {
	Instance string `json:"instance"`
	Token    string `json:"token"`
	Replace  bool   `json:"replace"`
	Prune    bool   `json:"prune"`
}

type invidiousStatusResponse struct {
	Enabled   bool   `json:"enabled"`
	Scheduled bool   `json:"scheduled"`
	Reason    string `json:"reason,omitempty"`
}

type invidiousPullResponse struct {
	Status              string               `json:"status"`
	Instance            string               `json:"instance"`
	RemoteCount         int                  `json:"remoteCount"`
	FinalCount          int                  `json:"finalCount"`
	Diff                subscriptionDiff     `json:"diff"`
	Warnings            []string             `json:"warnings,omitempty"`
	SkippedLocalChanges int                  `json:"skippedLocalChanges"`
	UpdatedAt           time.Time            `json:"updatedAt"`
	Sample              []model.Subscription `json:"sample,omitempty"`
}

type invidiousPushResponse struct {
	Status             string    `json:"status"`
	Instance           string    `json:"instance"`
	LocalCount         int       `json:"localCount"`
	RemoteCount        int       `json:"remoteCount"`
	Added              int       `json:"added"`
	Removed            int       `json:"removed"`
	Failed             int       `json:"failed"`
	Prune              bool      `json:"prune"`
	Warnings           []string  `json:"warnings,omitempty"`
	UpdatedAt          time.Time `json:"updatedAt"`
	SkippedUnsupported int       `json:"skippedUnsupported"`
}

var invidiousHTTPClient = func() *http.Client {
	client := newSafeOutboundHTTPClient(invidiousRequestTimeout)
	client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return client
}()

func (s *Server) handleInvidiousStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	settings, err := s.loadSettings(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load settings"})
		return
	}

	writeJSON(w, http.StatusOK, invidiousStatusResponse{
		Enabled:   settings.EnableInvidiousSync,
		Scheduled: false,
		Reason:    "Invidious requires a personal auth token that SubRelay does not store; pull or push manually from Connectors.",
	})
}

func (s *Server) handleInvidiousPull(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	settings, err := s.loadSettings(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load settings"})
		return
	}
	if !settings.EnableInvidiousSync {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "invidious integration is disabled by admin"})
		return
	}

	var payload invidiousSyncRequest
	r.Body = http.MaxBytesReader(w, r.Body, maxSmallJSONPayloadSize)
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}

	instance, token, err := s.resolveInvidiousConnection(payload.Instance, payload.Token)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	remoteSubscriptions, err := fetchInvidiousSubscriptions(r.Context(), instance, token)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}

	if payload.Replace && len(remoteSubscriptions) == 0 {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "invidious returned no subscriptions; refusing to replace local list"})
		return
	}

	s.subsMu.Lock()
	defer s.subsMu.Unlock()

	existing, err := s.store.ListSubscriptions(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load local subscriptions"})
		return
	}

	tombstones, err := loadTombstoneSet(r.Context(), s.store)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load tombstones"})
		return
	}

	next, skippedLocalChanges := mergeInvidiousSubscriptions(existing, remoteSubscriptions, payload.Replace, tombstones)
	if payload.Replace {
		// Invidious has no groups, so a replace keeps existing group assignments.
		next = carryOverGroups(existing, next)
	}
	diff := computeSubscriptionDiff(existing, next)

	if diffHasChanges(diff) {
		if err := s.store.SaveSubscriptions(r.Context(), next); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to save subscriptions"})
			return
		}
		if payload.Replace {
			// A replace pull is authoritative: what it imports is back.
			clearTombstonesFor(r.Context(), s.store, next)
		}
	}

	response := invidiousPullResponse{
		Status:              "imported",
		Instance:            instance,
		RemoteCount:         len(remoteSubscriptions),
		FinalCount:          len(next),
		Diff:                diff,
		SkippedLocalChanges: skippedLocalChanges,
		UpdatedAt:           time.Now().UTC(),
	}
	if len(next) > 0 {
		limit := 10
		if len(next) < limit {
			limit = len(next)
		}
		response.Sample = next[:limit]
	}
	if !payload.Replace && skippedLocalChanges > 0 {
		response.Warnings = []string{
			fmt.Sprintf("kept %d local subscription titles/source values unchanged while merging", skippedLocalChanges),
		}
	}

	writeJSON(w, http.StatusOK, response)
}

func (s *Server) handleInvidiousPush(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	settings, err := s.loadSettings(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load settings"})
		return
	}
	if !settings.EnableInvidiousSync {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "invidious integration is disabled by admin"})
		return
	}

	var payload invidiousSyncRequest
	r.Body = http.MaxBytesReader(w, r.Body, maxSmallJSONPayloadSize)
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}

	instance, token, err := s.resolveInvidiousConnection(payload.Instance, payload.Token)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	localSubscriptions, err := s.store.ListSubscriptions(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load local subscriptions"})
		return
	}

	remoteSubscriptions, err := fetchInvidiousSubscriptions(r.Context(), instance, token)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}

	subscribe, unsubscribe, skippedUnsupported := planInvidiousPush(localSubscriptions, remoteSubscriptions, payload.Prune)
	warnings := make([]string, 0)

	added := 0
	removed := 0
	failed := 0

	for _, id := range subscribe {
		if err := mutateInvidiousSubscription(r.Context(), instance, token, id, http.MethodPost); err != nil {
			failed++
			warnings = append(warnings, fmt.Sprintf("failed to subscribe %s: %v", id, err))
			continue
		}
		added++
	}

	for _, id := range unsubscribe {
		if err := mutateInvidiousSubscription(r.Context(), instance, token, id, http.MethodDelete); err != nil {
			failed++
			warnings = append(warnings, fmt.Sprintf("failed to unsubscribe %s: %v", id, err))
			continue
		}
		removed++
	}

	response := invidiousPushResponse{
		Status:             "synced",
		Instance:           instance,
		LocalCount:         len(localSubscriptions),
		RemoteCount:        len(remoteSubscriptions),
		Added:              added,
		Removed:            removed,
		Failed:             failed,
		Prune:              payload.Prune,
		Warnings:           warnings,
		UpdatedAt:          time.Now().UTC(),
		SkippedUnsupported: skippedUnsupported,
	}

	writeJSON(w, http.StatusOK, response)
}

// planInvidiousPush returns the channel ids to subscribe to (local-only) and,
// when prune is set, to unsubscribe from (remote-only). Ids are compared
// case-insensitively but returned as-is, since YouTube ids are case-sensitive.
func planInvidiousPush(local, remote []model.Subscription, prune bool) (subscribe, unsubscribe []string, skippedUnsupported int) {
	localMap := make(map[string]string, len(local))
	remoteMap := make(map[string]string, len(remote))
	for _, sub := range local {
		id, ok := invidiousChannelID(sub.ChannelID)
		if !ok {
			skippedUnsupported++
			continue
		}
		localMap[strings.ToLower(id)] = id
	}
	for _, sub := range remote {
		if id, ok := invidiousChannelID(sub.ChannelID); ok {
			remoteMap[strings.ToLower(id)] = id
		}
	}
	for key, id := range localMap {
		if _, exists := remoteMap[key]; !exists {
			subscribe = append(subscribe, id)
		}
	}
	if prune {
		for key, id := range remoteMap {
			if _, exists := localMap[key]; !exists {
				unsubscribe = append(unsubscribe, id)
			}
		}
	}
	return subscribe, unsubscribe, skippedUnsupported
}

func (s *Server) resolveInvidiousConnection(requestInstance, requestToken string) (string, string, error) {
	token := strings.TrimSpace(requestToken)
	if strings.HasPrefix(strings.ToLower(token), "bearer ") {
		token = strings.TrimSpace(token[7:])
	}
	if token == "" {
		return "", "", clientError{msg: "invidious token is required"}
	}

	instance := strings.TrimSpace(requestInstance)
	if instance == "" {
		return "", "", clientError{msg: "invidious instance is required"}
	}
	if !strings.HasPrefix(instance, "http://") && !strings.HasPrefix(instance, "https://") {
		instance = "https://" + instance
	}
	if !isValidURL(instance) {
		return "", "", clientError{msg: "invidious instance must be a valid URL"}
	}
	if err := validateSafeOutboundURL(instance, "invidious instance"); err != nil {
		return "", "", err
	}

	return strings.TrimRight(instance, "/"), token, nil
}

func fetchInvidiousSubscriptions(ctx context.Context, instance, token string) ([]model.Subscription, error) {
	endpoint := instance + "/api/v1/auth/subscriptions?fields=author,authorId"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to prepare invidious request")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Authentication", "Bearer "+token)
	req.Header.Set("User-Agent", "subrelay/1.0")

	resp, err := invidiousHTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to reach invidious instance")
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		message := strings.TrimSpace(string(raw))
		if message == "" {
			message = resp.Status
		}
		return nil, fmt.Errorf("invidious rejected subscription fetch (%d): %s", resp.StatusCode, message)
	}

	payload, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read invidious response")
	}

	subs, _, err := parseInvidiousSubscriptions(payload)
	if err != nil {
		return nil, err
	}
	return subs, nil
}

func parseInvidiousSubscriptions(payload []byte) ([]model.Subscription, []string, error) {
	var raw any
	if err := json.Unmarshal(payload, &raw); err != nil {
		return nil, nil, fmt.Errorf("invidious returned invalid JSON")
	}

	items := make([]any, 0)
	switch value := raw.(type) {
	case []any:
		items = value
	case map[string]any:
		if nested, ok := value["subscriptions"].([]any); ok {
			items = nested
		} else if nested, ok := value["data"].([]any); ok {
			items = nested
		} else {
			return nil, nil, fmt.Errorf("invidious response has an unexpected structure")
		}
	default:
		return nil, nil, fmt.Errorf("invidious response has an unexpected structure")
	}

	out := make([]model.Subscription, 0, len(items))
	warnings := make([]string, 0)
	now := time.Now().UTC()

	for _, item := range items {
		sub, ok := invidiousItemToSubscription(item, now)
		if !ok {
			warnings = append(warnings, "ignored an entry with no channel identifier")
			continue
		}
		out = append(out, sub)
	}

	deduped, dedupeWarnings := dedupeSubscriptions(out)
	warnings = append(warnings, dedupeWarnings...)

	return deduped, warnings, nil
}

func invidiousItemToSubscription(item any, now time.Time) (model.Subscription, bool) {
	switch value := item.(type) {
	case string:
		channelID, ok := invidiousChannelID(value)
		if !ok {
			return model.Subscription{}, false
		}
		return model.Subscription{
			ID:        newSubscriptionID(),
			Title:     channelID,
			ChannelID: channelID,
			Source:    "invidious",
			UpdatedAt: now,
		}, true
	case map[string]any:
		channelID := firstNonEmptyString(
			value["authorId"],
			value["ucid"],
			value["channelId"],
			value["channel_id"],
			value["id"],
		)
		if channelID == "" {
			channelID = extractChannelIDFromURL(firstNonEmptyString(value["authorUrl"], value["author_url"], value["url"]))
		}
		channelID, ok := invidiousChannelID(channelID)
		if !ok {
			return model.Subscription{}, false
		}

		title := firstNonEmptyString(
			value["author"],
			value["title"],
			value["name"],
			value["channel"],
			value["authorName"],
		)
		if title == "" {
			title = channelID
		}

		return model.Subscription{
			ID:        newSubscriptionID(),
			Title:     strings.TrimSpace(title),
			ChannelID: channelID,
			Source:    "invidious",
			UpdatedAt: now,
		}, true
	default:
		return model.Subscription{}, false
	}
}

func firstNonEmptyString(values ...any) string {
	for _, value := range values {
		switch typed := value.(type) {
		case string:
			trimmed := strings.TrimSpace(typed)
			if trimmed != "" {
				return trimmed
			}
		}
	}
	return ""
}

func invidiousChannelID(value string) (string, bool) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "", false
	}
	if strings.Contains(trimmed, "://") {
		extracted := extractChannelIDFromURL(trimmed)
		if extracted != "" {
			trimmed = extracted
		}
	}
	if strings.HasPrefix(trimmed, "@") {
		return "", false
	}
	return trimmed, true
}

func extractChannelIDFromURL(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}

	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(parts) == 0 {
		return ""
	}

	if len(parts) >= 2 {
		switch strings.ToLower(parts[0]) {
		case "channel", "c", "user":
			return strings.TrimSpace(parts[1])
		}
	}

	candidate := strings.TrimSpace(parts[0])
	if strings.HasPrefix(candidate, "@") {
		return ""
	}
	if candidate == "" {
		return ""
	}
	return candidate
}

// mergeInvidiousSubscriptions merges an Invidious pull into the local list.
// An additive merge skips channels the user deleted; a replace ignores
// tombstones.
func mergeInvidiousSubscriptions(existing, remote []model.Subscription, replace bool, tombstones tombstoneSet) ([]model.Subscription, int) {
	if replace {
		next := make([]model.Subscription, 0, len(remote))
		for _, sub := range remote {
			sub.ID = newSubscriptionID()
			sub.Source = "invidious"
			sub.UpdatedAt = time.Now().UTC()
			next = append(next, sub)
		}
		return next, 0
	}

	next := make([]model.Subscription, len(existing))
	copy(next, existing)

	indexByKey := make(map[string]int, len(existing))
	for i, sub := range existing {
		key := subscriptionKey(sub)
		if key == "" {
			continue
		}
		indexByKey[key] = i
	}

	skippedLocalChanges := 0
	for _, remoteSub := range remote {
		key := subscriptionKey(remoteSub)
		if key == "" {
			continue
		}
		if idx, exists := indexByKey[key]; exists {
			local := next[idx]
			if strings.TrimSpace(local.Title) != strings.TrimSpace(remoteSub.Title) || local.Source != "invidious" {
				skippedLocalChanges++
			}
			continue
		}
		if tombstones.channelDeleted(key) {
			continue
		}
		next = append(next, model.Subscription{
			ID:        newSubscriptionID(),
			Title:     remoteSub.Title,
			ChannelID: remoteSub.ChannelID,
			Source:    "invidious",
			UpdatedAt: time.Now().UTC(),
		})
	}

	return next, skippedLocalChanges
}

func mutateInvidiousSubscription(ctx context.Context, instance, token, channelID, method string) error {
	escaped := url.PathEscape(channelID)
	endpoint := fmt.Sprintf("%s/api/v1/auth/subscriptions/%s", instance, escaped)

	req, err := http.NewRequestWithContext(ctx, method, endpoint, nil)
	if err != nil {
		return fmt.Errorf("failed to prepare request")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Authentication", "Bearer "+token)
	req.Header.Set("User-Agent", "subrelay/1.0")

	resp, err := invidiousHTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("request failed")
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	message := strings.TrimSpace(string(raw))
	if message == "" {
		message = resp.Status
	}

	return fmt.Errorf("invidious returned %d: %s", resp.StatusCode, message)
}
