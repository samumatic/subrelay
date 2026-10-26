package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/samumatic/subrelay/backend/internal/model"
)

const tubeShelfRequestTimeout = 20 * time.Second

type tubeShelfSyncRequest struct {
	Endpoint string `json:"endpoint"`
	Replace  bool   `json:"replace"`
	Prune    bool   `json:"prune"`
}

type tubeShelfStatusResponse struct {
	Enabled            bool       `json:"enabled"`
	ScheduledUserCount int        `json:"scheduledUserCount"`
	IntervalMinutes    int        `json:"intervalMinutes"`
	LastSyncAt         *time.Time `json:"lastSyncAt,omitempty"`
	LastSyncStatus     string     `json:"lastSyncStatus,omitempty"`
	LastSyncError      string     `json:"lastSyncError,omitempty"`
	NextSyncAt         *time.Time `json:"nextSyncAt,omitempty"`
	// WatchedCount is how many videos SubRelay has marked watched.
	WatchedCount int `json:"watchedCount"`
	// LastWatchedSync is the outcome of the most recent watched sync with
	// any TubeShelf (manual or scheduled), if one ran since startup.
	LastWatchedSync *watchedSyncStatus `json:"lastWatchedSync,omitempty"`
}

type tubeShelfPullResponse struct {
	Status              string                   `json:"status"`
	Endpoint            string                   `json:"endpoint"`
	RemoteCount         int                      `json:"remoteCount"`
	FinalCount          int                      `json:"finalCount"`
	Diff                subscriptionDiff         `json:"diff"`
	Warnings            []string                 `json:"warnings,omitempty"`
	SkippedLocalChanges int                      `json:"skippedLocalChanges"`
	UpdatedAt           time.Time                `json:"updatedAt"`
	Sample              []model.Subscription     `json:"sample,omitempty"`
	Watched             *tubeShelfWatchedSummary `json:"watched,omitempty"`
}

type tubeShelfPushResponse struct {
	Status          string                   `json:"status"`
	Endpoint        string                   `json:"endpoint"`
	LocalCount      int                      `json:"localCount"`
	RemoteCount     int                      `json:"remoteCount"`
	FinalRemote     int                      `json:"finalRemote"`
	Added           int                      `json:"added"`
	Removed         int                      `json:"removed"`
	Prune           bool                     `json:"prune"`
	Warnings        []string                 `json:"warnings,omitempty"`
	UpdatedAt       time.Time                `json:"updatedAt"`
	UpstreamRequest string                   `json:"upstreamRequest"`
	Watched         *tubeShelfWatchedSummary `json:"watched,omitempty"`
}

type tubeShelfFetchResult struct {
	Subscriptions []model.Subscription
	Endpoint      string
	Warnings      []string
}

var tubeShelfHTTPClient = func() *http.Client {
	client := newSafeOutboundHTTPClient(tubeShelfRequestTimeout)
	client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return client
}()

func (s *Server) handleTubeShelfStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	settings, err := s.loadSettings(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load settings"})
		return
	}

	endpoints, err := s.auth.listEnabledTubeShelfEndpoints(r.Context())
	if err != nil {
		endpoints = nil
	}

	status := s.getSyncRunStatus(schedulerJobTubeShelf)
	response := tubeShelfStatusResponse{
		Enabled:            settings.EnableTubeShelfSync,
		ScheduledUserCount: len(endpoints),
		IntervalMinutes:    settings.SyncIntervalMinutes,
	}
	if !status.LastRunAt.IsZero() {
		lastRunAt := status.LastRunAt
		response.LastSyncAt = &lastRunAt
		response.LastSyncStatus = status.LastStatus
		response.LastSyncError = status.LastError
		if settings.EnableTubeShelfSync && len(endpoints) > 0 {
			nextRunAt := lastRunAt.Add(schedulerInterval(settings))
			response.NextSyncAt = &nextRunAt
		}
	}

	if watched, err := s.store.ListWatchedVideoIDs(r.Context()); err == nil {
		response.WatchedCount = len(watched)
	}
	response.LastWatchedSync = s.lastWatchedSync.Load()

	writeJSON(w, http.StatusOK, response)
}

func (s *Server) handleTubeShelfPull(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	settings, err := s.loadSettings(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load settings"})
		return
	}
	if !settings.EnableTubeShelfSync {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "tubeshelf integration is disabled by admin"})
		return
	}

	var payload tubeShelfSyncRequest
	r.Body = http.MaxBytesReader(w, r.Body, maxSmallJSONPayloadSize)
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}

	endpoint, err := resolveTubeShelfEndpoint(payload.Endpoint, settings.TubeShelfEndpoint)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	userConfig, err := s.auth.tubeShelfUserConfigFor(r.Context(), requestUserID(r), endpoint)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load tubeshelf settings"})
		return
	}

	// Watched state syncs on its own, before and regardless of the
	// subscription pull, so a problem with one never blocks the other.
	watched, watchedErr := s.syncTubeShelfWatchedIfEnabled(r.Context(), endpoint, userConfig)

	response, err := s.pullTubeShelf(r.Context(), endpoint, userConfig.APIKey, payload.Replace)
	if err != nil {
		status := http.StatusInternalServerError
		var upstreamErr upstreamError
		if errors.As(err, &upstreamErr) {
			status = http.StatusBadGateway
		}
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}
	response.Watched = watched
	if watchedErr != nil {
		response.Warnings = append(response.Warnings, "watched videos: "+watchedErr.Error())
	}

	writeJSON(w, http.StatusOK, response)
}

// upstreamError marks a failure talking to the remote TubeShelf (mapped to
// 502), as opposed to a local load/save failure (500).
type upstreamError struct{ err error }

func (e upstreamError) Error() string { return e.err.Error() }
func (e upstreamError) Unwrap() error { return e.err }

// pullTubeShelf fetches the given TubeShelf endpoint and merges it into the
// canonical subscription list. It backs both the interactive pull handler and
// the background scheduler, so behavior (additive merge unless replace is
// requested) stays identical between a manual click and an automatic run.
func (s *Server) pullTubeShelf(ctx context.Context, endpoint, apiKey string, replace bool) (tubeShelfPullResponse, error) {
	remoteResult, err := fetchTubeShelfSubscriptions(ctx, endpoint, apiKey)
	if err != nil {
		return tubeShelfPullResponse{}, upstreamError{err: err}
	}
	if replace && len(remoteResult.Subscriptions) == 0 {
		return tubeShelfPullResponse{}, upstreamError{err: errors.New("tubeshelf returned no subscriptions; refusing to replace local list")}
	}

	s.subsMu.Lock()
	defer s.subsMu.Unlock()

	existing, err := s.store.ListSubscriptions(ctx)
	if err != nil {
		return tubeShelfPullResponse{}, fmt.Errorf("failed to load local subscriptions: %w", err)
	}

	tombstones, err := loadTombstoneSet(ctx, s.store)
	if err != nil {
		return tubeShelfPullResponse{}, fmt.Errorf("failed to load tombstones: %w", err)
	}

	next, skippedLocalChanges := mergeTubeShelfSubscriptions(existing, remoteResult.Subscriptions, replace, tombstones)
	if replace {
		next = carryOverGroups(existing, next)
	}
	diff := computeSubscriptionDiff(existing, next)

	if diffHasChanges(diff) {
		if err := s.store.SaveSubscriptions(ctx, next); err != nil {
			return tubeShelfPullResponse{}, fmt.Errorf("failed to save subscriptions: %w", err)
		}
		if replace {
			// A replace pull is authoritative: what it imports is back.
			clearTombstonesFor(ctx, s.store, next)
		}
	}

	response := tubeShelfPullResponse{
		Status:              "imported",
		Endpoint:            remoteResult.Endpoint,
		RemoteCount:         len(remoteResult.Subscriptions),
		FinalCount:          len(next),
		Diff:                diff,
		SkippedLocalChanges: skippedLocalChanges,
		UpdatedAt:           time.Now().UTC(),
		Warnings:            remoteResult.Warnings,
	}
	if len(next) > 0 {
		limit := 10
		if len(next) < limit {
			limit = len(next)
		}
		response.Sample = next[:limit]
	}
	if !replace && skippedLocalChanges > 0 {
		response.Warnings = append(response.Warnings,
			fmt.Sprintf("kept %d local subscription titles/source values unchanged while merging", skippedLocalChanges),
		)
	}

	return response, nil
}

func (s *Server) handleTubeShelfPush(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	settings, err := s.loadSettings(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load settings"})
		return
	}
	if !settings.EnableTubeShelfSync {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "tubeshelf integration is disabled by admin"})
		return
	}

	var payload tubeShelfSyncRequest
	r.Body = http.MaxBytesReader(w, r.Body, maxSmallJSONPayloadSize)
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}

	endpoint, err := resolveTubeShelfEndpoint(payload.Endpoint, settings.TubeShelfEndpoint)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	userConfig, err := s.auth.tubeShelfUserConfigFor(r.Context(), requestUserID(r), endpoint)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load tubeshelf settings"})
		return
	}
	apiKey := userConfig.APIKey

	// Watched state syncs on its own, before and regardless of the
	// subscription push (see handleTubeShelfPull).
	watched, watchedErr := s.syncTubeShelfWatchedIfEnabled(r.Context(), endpoint, userConfig)

	localSubscriptions, err := s.store.ListSubscriptions(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load local subscriptions"})
		return
	}

	remoteResult, err := fetchTubeShelfSubscriptions(r.Context(), endpoint, apiKey)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}

	localMap := toSubscriptionMap(localSubscriptions)
	remoteMap := toSubscriptionMap(remoteResult.Subscriptions)

	added := 0
	removed := 0
	for key := range localMap {
		if _, ok := remoteMap[key]; !ok {
			added++
		}
	}
	if payload.Prune {
		for key := range remoteMap {
			if _, ok := localMap[key]; !ok {
				removed++
			}
		}
	}

	nextRemote := mergeRemoteSnapshotForPush(localSubscriptions, remoteResult.Subscriptions, payload.Prune)
	upstreamRequest, err := sendTubeShelfSubscriptions(r.Context(), remoteResult.Endpoint, apiKey, nextRemote)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}

	response := tubeShelfPushResponse{
		Status:          "synced",
		Endpoint:        remoteResult.Endpoint,
		LocalCount:      len(localSubscriptions),
		RemoteCount:     len(remoteResult.Subscriptions),
		FinalRemote:     len(nextRemote),
		Added:           added,
		Removed:         removed,
		Prune:           payload.Prune,
		Warnings:        remoteResult.Warnings,
		UpdatedAt:       time.Now().UTC(),
		UpstreamRequest: upstreamRequest,
	}

	response.Watched = watched
	if watchedErr != nil {
		response.Warnings = append(response.Warnings, "watched videos: "+watchedErr.Error())
	}

	writeJSON(w, http.StatusOK, response)
}

func resolveTubeShelfEndpoint(requestEndpoint, settingsEndpoint string) (string, error) {
	endpoint := strings.TrimSpace(requestEndpoint)
	if endpoint == "" {
		endpoint = strings.TrimSpace(settingsEndpoint)
	}
	if endpoint == "" {
		return "", clientError{msg: "tubeshelf endpoint is required"}
	}
	if !strings.HasPrefix(endpoint, "http://") && !strings.HasPrefix(endpoint, "https://") {
		endpoint = "https://" + endpoint
	}
	if !isValidURL(endpoint) {
		return "", clientError{msg: "tubeshelf endpoint must be a valid URL"}
	}
	if err := validateSafeOutboundURL(endpoint, "tubeshelf endpoint"); err != nil {
		return "", err
	}
	return strings.TrimRight(endpoint, "/"), nil
}

func fetchTubeShelfSubscriptions(ctx context.Context, endpoint, apiKey string) (tubeShelfFetchResult, error) {
	var lastErr error
	for _, target := range tubeShelfEndpoints(endpoint) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", "subrelay/1.0")
		setTubeShelfAuth(req, apiKey)

		resp, err := tubeShelfHTTPClient.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("failed to reach tubeshelf endpoint")
			continue
		}

		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		resp.Body.Close()
		if readErr != nil {
			lastErr = fmt.Errorf("failed to read tubeshelf response")
			continue
		}

		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			lastErr = tubeShelfHTTPError("subscription fetch", resp.StatusCode, resp.Status, body, apiKey)
			continue
		}

		subs, warnings, err := parseTubeShelfSubscriptions(body)
		if err != nil {
			lastErr = err
			continue
		}

		return tubeShelfFetchResult{
			Subscriptions: subs,
			Endpoint:      target,
			Warnings:      warnings,
		}, nil
	}

	if lastErr == nil {
		lastErr = fmt.Errorf("failed to fetch from tubeshelf endpoint")
	}
	return tubeShelfFetchResult{}, lastErr
}

func parseTubeShelfSubscriptions(payload []byte) ([]model.Subscription, []string, error) {
	var raw any
	if err := json.Unmarshal(payload, &raw); err != nil {
		return nil, nil, fmt.Errorf("tubeshelf returned invalid JSON")
	}

	// TubeShelf's list-aware endpoint (/api/subscription-lists) keeps each
	// list as a SubRelay channel group.
	if subs, ok := parseTubeShelfListsPayload(raw); ok {
		if len(subs) == 0 {
			return nil, nil, fmt.Errorf("tubeshelf returned no subscriptions")
		}
		return subs, nil, nil
	}

	items := make([]any, 0)
	switch value := raw.(type) {
	case []any:
		items = value
	case map[string]any:
		if nested, ok := value["subscriptions"].([]any); ok {
			items = nested
		} else if nested, ok := value["items"].([]any); ok {
			items = nested
		} else if nested, ok := value["channels"].([]any); ok {
			items = nested
		} else if nested, ok := value["data"].([]any); ok {
			items = nested
		} else {
			return nil, nil, fmt.Errorf("tubeshelf response has an unexpected structure")
		}
	default:
		return nil, nil, fmt.Errorf("tubeshelf response has an unexpected structure")
	}

	now := time.Now().UTC()
	out := make([]model.Subscription, 0, len(items))
	warnings := make([]string, 0)
	for _, item := range items {
		sub, ok := tubeShelfItemToSubscription(item, now)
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

func tubeShelfItemToSubscription(item any, now time.Time) (model.Subscription, bool) {
	switch value := item.(type) {
	case string:
		channelID := normalizeTubeShelfChannelID(value)
		if channelID == "" {
			return model.Subscription{}, false
		}
		return model.Subscription{
			ID:        newSubscriptionID(),
			Title:     channelID,
			ChannelID: channelID,
			Source:    "tubeshelf",
			UpdatedAt: now,
		}, true
	case map[string]any:
		channelID := normalizeTubeShelfChannelID(firstNonEmptyString(
			value["channelId"],
			value["channel_id"],
			value["id"],
			value["ucid"],
			value["authorId"],
			value["channel"],
			value["url"],
			value["channelUrl"],
		))
		if channelID == "" {
			return model.Subscription{}, false
		}

		title := strings.TrimSpace(firstNonEmptyString(
			value["title"],
			value["name"],
			value["author"],
			value["channelName"],
			value["channel_name"],
		))
		if title == "" {
			title = channelID
		}

		source := strings.TrimSpace(firstNonEmptyString(value["source"]))
		if source == "" {
			source = "tubeshelf"
		}

		return model.Subscription{
			ID:        newSubscriptionID(),
			Title:     title,
			ChannelID: channelID,
			Source:    source,
			Groups:    groupsFromJSONValue(value),
			UpdatedAt: now,
		}, true
	default:
		return model.Subscription{}, false
	}
}

func normalizeTubeShelfChannelID(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return ""
	}
	if strings.Contains(trimmed, "://") {
		if parsed, err := url.Parse(trimmed); err == nil {
			if candidate := strings.TrimSpace(parsed.Query().Get("channel_id")); candidate != "" {
				return candidate
			}
		}
		if extracted := extractChannelIDFromURL(trimmed); extracted != "" {
			return extracted
		}
		return ""
	}
	return trimmed
}

// mergeTubeShelfSubscriptions merges a TubeShelf pull into the local list.
// An additive merge honors tombstones: deleted channels are not re-added and
// groups the user removed a channel from are not unioned back in. A replace
// is authoritative and ignores them.
func mergeTubeShelfSubscriptions(existing, remote []model.Subscription, replace bool, tombstones tombstoneSet) ([]model.Subscription, int) {
	if replace {
		next := make([]model.Subscription, 0, len(remote))
		for _, sub := range remote {
			sub.ID = newSubscriptionID()
			if strings.TrimSpace(sub.Source) == "" {
				sub.Source = "tubeshelf"
			}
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
			if strings.TrimSpace(local.Title) != strings.TrimSpace(remoteSub.Title) || local.Source != remoteSub.Source {
				skippedLocalChanges++
			}
			// Local title/source win, but TubeShelf list membership is added.
			if merged := unionGroups(local.Groups, tombstones.filterGroups(key, remoteSub.Groups)); !groupsEqual(local.Groups, merged) {
				local.Groups = merged
				local.UpdatedAt = time.Now().UTC()
				next[idx] = local
			}
			continue
		}

		if tombstones.channelDeleted(key) {
			continue
		}

		source := strings.TrimSpace(remoteSub.Source)
		if source == "" {
			source = "tubeshelf"
		}
		indexByKey[key] = len(next)
		next = append(next, model.Subscription{
			ID:        newSubscriptionID(),
			Title:     remoteSub.Title,
			ChannelID: remoteSub.ChannelID,
			Source:    source,
			Groups:    normalizeGroups(tombstones.filterGroups(key, remoteSub.Groups)),
			UpdatedAt: time.Now().UTC(),
		})
	}

	return next, skippedLocalChanges
}

func toSubscriptionMap(subs []model.Subscription) map[string]model.Subscription {
	out := make(map[string]model.Subscription, len(subs))
	for _, sub := range subs {
		key := subscriptionKey(sub)
		if key == "" {
			continue
		}
		out[key] = sub
	}
	return out
}

func mergeRemoteSnapshotForPush(local, remote []model.Subscription, prune bool) []model.Subscription {
	if prune {
		return normalizePushSubscriptions(local)
	}

	merged := make([]model.Subscription, 0, len(remote)+len(local))
	remoteMap := toSubscriptionMap(remote)
	seen := make(map[string]bool, len(remoteMap))

	for _, sub := range local {
		key := subscriptionKey(sub)
		if key == "" {
			continue
		}
		seen[key] = true
		// Additive push: keep the TubeShelf lists a channel is already in,
		// even if SubRelay hasn't pulled that grouping yet. (Prune mode
		// returned above and mirrors local groups exactly.)
		groups := sub.Groups
		if remoteSub, ok := remoteMap[key]; ok {
			groups = unionGroups(sub.Groups, remoteSub.Groups)
		}
		merged = append(merged, model.Subscription{
			ID:        sub.ID,
			Title:     sub.Title,
			ChannelID: sub.ChannelID,
			Source:    sub.Source,
			Groups:    groups,
			UpdatedAt: time.Now().UTC(),
		})
	}

	for key, sub := range remoteMap {
		if seen[key] {
			continue
		}
		merged = append(merged, sub)
	}

	return normalizePushSubscriptions(merged)
}

func normalizePushSubscriptions(subs []model.Subscription) []model.Subscription {
	out := make([]model.Subscription, 0, len(subs))
	for _, sub := range subs {
		channelID := normalizeTubeShelfChannelID(sub.ChannelID)
		if channelID == "" {
			continue
		}
		title := strings.TrimSpace(sub.Title)
		if title == "" {
			title = channelID
		}
		source := strings.TrimSpace(sub.Source)
		if source == "" {
			source = "subrelay"
		}
		out = append(out, model.Subscription{
			ID:        sub.ID,
			Title:     title,
			ChannelID: channelID,
			Source:    source,
			Groups:    sub.Groups,
			UpdatedAt: time.Now().UTC(),
		})
	}
	return out
}

func sendTubeShelfSubscriptions(ctx context.Context, endpoint, apiKey string, subscriptions []model.Subscription) (string, error) {
	payload := make([]map[string]any, 0, len(subscriptions))
	for _, sub := range subscriptions {
		payload = append(payload, map[string]any{
			"channelId": sub.ChannelID,
			"title":     sub.Title,
			"source":    sub.Source,
			"groups":    sub.Groups,
			"updatedAt": sub.UpdatedAt,
		})
	}

	objectBody, err := json.Marshal(map[string]any{"subscriptions": payload})
	if err != nil {
		return "", fmt.Errorf("failed to prepare tubeshelf payload")
	}
	arrayBody, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("failed to prepare tubeshelf payload")
	}

	type attempt struct {
		method string
		body   []byte
		label  string
	}
	attempts := []attempt{
		{method: http.MethodPut, body: objectBody, label: "PUT object"},
		{method: http.MethodPost, body: objectBody, label: "POST object"},
		{method: http.MethodPut, body: arrayBody, label: "PUT array"},
		{method: http.MethodPost, body: arrayBody, label: "POST array"},
	}

	var lastErr error
	for _, target := range tubeShelfEndpoints(endpoint) {
		for _, next := range attempts {
			req, err := http.NewRequestWithContext(ctx, next.method, target, bytes.NewReader(next.body))
			if err != nil {
				lastErr = err
				continue
			}
			req.Header.Set("Accept", "application/json")
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("User-Agent", "subrelay/1.0")
			setTubeShelfAuth(req, apiKey)

			resp, err := tubeShelfHTTPClient.Do(req)
			if err != nil {
				lastErr = fmt.Errorf("failed to push to tubeshelf endpoint")
				continue
			}

			body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			resp.Body.Close()

			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				return fmt.Sprintf("%s %s", next.method, target), nil
			}

			lastErr = tubeShelfHTTPError("sync ("+next.label+")", resp.StatusCode, resp.Status, body, apiKey)
		}
	}

	if lastErr == nil {
		lastErr = fmt.Errorf("failed to push to tubeshelf endpoint")
	}
	return "", lastErr
}

func setTubeShelfAuth(req *http.Request, apiKey string) {
	if apiKey = strings.TrimSpace(apiKey); apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
}

// tubeShelfStatusError is a non-2xx answer from TubeShelf. Its status code
// decides whether a retry could help (see isRetryableTubeShelfError).
type tubeShelfStatusError struct {
	StatusCode int
	msg        string
}

func (e *tubeShelfStatusError) Error() string { return e.msg }

func tubeShelfHTTPError(action string, statusCode int, status string, body []byte, apiKey string) error {
	message := strings.TrimSpace(string(body))
	if len(message) > 300 {
		message = message[:300] + "..."
	}
	if message == "" {
		message = status
	}
	switch {
	case statusCode == http.StatusUnauthorized && apiKey == "":
		message += " - add a TubeShelf API key (TubeShelf: Account Settings > API Keys) to this connector"
	case statusCode == http.StatusUnauthorized:
		message += " - the saved TubeShelf API key was rejected; it may have been revoked"
	}
	return &tubeShelfStatusError{
		StatusCode: statusCode,
		msg:        fmt.Sprintf("tubeshelf rejected %s (%d): %s", action, statusCode, message),
	}
}

func tubeShelfEndpoints(endpoint string) []string {
	trimmed := strings.TrimRight(strings.TrimSpace(endpoint), "/")
	if trimmed == "" {
		return nil
	}

	candidates := make([]string, 0, 3)
	// A bare instance URL (https://tubeshelf.example) most likely means a
	// real TubeShelf, whose list-aware API is /api/subscription-lists - try
	// that first so its lists come through as SubRelay channel groups.
	if parsed, err := url.Parse(trimmed); err == nil && strings.Trim(parsed.Path, "/") == "" {
		candidates = append(candidates, trimmed+"/api/subscription-lists")
	}
	candidates = append(candidates, trimmed)
	if !strings.HasSuffix(strings.ToLower(trimmed), "/subscriptions") {
		candidates = append(candidates, trimmed+"/subscriptions")
	}

	dedup := make([]string, 0, len(candidates))
	seen := map[string]bool{}
	for _, candidate := range candidates {
		if candidate == "" || seen[candidate] {
			continue
		}
		seen[candidate] = true
		dedup = append(dedup, candidate)
	}
	return dedup
}

// tubeShelfBaseURL is the TubeShelf app root for an endpoint: everything
// before "/api/" if the endpoint names an API path, else the endpoint itself.
func tubeShelfBaseURL(endpoint string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(endpoint), "/")
	if idx := strings.Index(trimmed, "/api/"); idx >= 0 {
		return trimmed[:idx]
	}
	if strings.HasSuffix(trimmed, "/api") {
		return strings.TrimSuffix(trimmed, "/api")
	}
	return trimmed
}
