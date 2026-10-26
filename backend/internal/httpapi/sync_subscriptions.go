package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const maxSyncAPIPayloadSize = 10 << 20

type syncRequestControls struct {
	RequestedMode string
	Mode          string
	Source        string
	DryRun        bool
}

func (s *Server) handleSyncCapabilities(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"service": "subrelay-api",
		"sync": map[string]any{
			"endpoint":    "/api/sync/subscriptions",
			"methods":     []string{"GET", "POST"},
			"defaultMode": "merge",
			"supportedModes": []string{
				"merge", "replace", "preview",
			},
			"maxJSONPayloadBytes": maxSyncAPIPayloadSize,
			"mergeBehavior":       "additive (keeps existing channels, adds new channels, skips duplicates; adds any groups the payload puts known channels in)",
			"exportShapes":        []string{"canonical", "ids", "freetube", "opml"},
			"exportFilters":       []string{"group"},
			"groups":              "each subscription may carry a groups array (channel groups: TubeShelf lists, FreeTube profiles, NewPipe channel groups, OPML folders)",
			"jsonCompatibility": []string{
				"canonical SubRelay payloads",
				"Invidious JSON (authorId/authorUrl variants)",
				"FreeTube JSON (legacy key variants like _id/channelName)",
				"FreeTube profiles (profiles become groups)",
				"TubeShelf-style JSON (subscriptions/items/channels/data)",
				"TubeShelf lists (GET /api/subscription-lists; lists become groups)",
				"generic JSON arrays/objects with nested subscription lists",
			},
		},
		"watched": map[string]any{
			"endpoint": "/api/sync/watched",
			"methods":  []string{"GET", "POST"},
			"behavior": "grow-only set of video ids; timestamps are neither stored from input nor returned",
		},
		"fileImports": map[string]any{
			"endpoint": "/api/imports/auto",
			"method":   "POST multipart/form-data (field: file)",
			"supportedApplications": []map[string]any{
				{"name": "YouTube / Google Takeout", "formats": []string{".opml", ".xml"}},
				{"name": "NewPipe", "formats": []string{".zip", ".db", ".sqlite", ".json"}},
				{"name": "FreeTube", "formats": []string{".db", ".json"}},
				{"name": "Invidious", "formats": []string{".json"}},
				{"name": "TubeShelf-compatible", "formats": []string{".json"}},
				{"name": "Generic channel lists", "formats": []string{".csv", ".txt", ".list"}},
			},
		},
		"auth": map[string]any{
			"authentication": "api-key (Authorization: Bearer <key> or X-API-Key)",
			"cors":           "*",
			"note":           "Generate user API keys in Settings. The web app uses internal proxy auth for signed-in users.",
		},
		"generatedAt": time.Now().UTC(),
	})
}

func (s *Server) handleSyncSubscriptions(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.exportSyncSubscriptions(w, r)
	case http.MethodPost:
		s.importSyncSubscriptions(w, r)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (s *Server) exportSyncSubscriptions(w http.ResponseWriter, r *http.Request) {
	subscriptions, err := s.store.ListSubscriptions(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load subscriptions"})
		return
	}

	shape := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("shape")))
	if shape == "" {
		shape = "canonical"
	}

	group := normalizeGroupName(r.URL.Query().Get("group"))
	subscriptions = filterSubscriptionsByGroup(subscriptions, group)
	fileSuffix := ""
	if group != "" {
		fileSuffix = "-" + groupSlug(group)
	}

	fileSubscriptions := subscriptions
	if group != "" {
		// A per-group file should hold just that group, not every other group
		// its channels also happen to be in.
		fileSubscriptions = restrictToGroup(subscriptions, group)
	}

	switch shape {
	case "freetube":
		body, err := buildFreeTubeProfilesExport(fileSubscriptions)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to build FreeTube export"})
			return
		}
		writeDownload(w, "application/x-ndjson; charset=utf-8", "freetube-subscriptions"+fileSuffix+".db", body)
		return
	case "opml":
		body, err := buildGroupedOPMLExport(fileSubscriptions)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to build OPML export"})
			return
		}
		writeDownload(w, "application/xml; charset=utf-8", "subrelay-subscriptions"+fileSuffix+".opml", body)
		return
	}

	if shape == "ids" {
		ids := make([]string, 0, len(subscriptions))
		for _, sub := range subscriptions {
			id := strings.TrimSpace(sub.ChannelID)
			if id == "" {
				continue
			}
			ids = append(ids, id)
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status":     "ok",
			"shape":      "ids",
			"count":      len(ids),
			"exportedAt": time.Now().UTC(),
			"channelIds": ids,
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":        "ok",
		"shape":         "canonical",
		"count":         len(subscriptions),
		"exportedAt":    time.Now().UTC(),
		"subscriptions": subscriptions,
		"groups":        summarizeGroups(subscriptions),
		"schema": map[string]any{
			"name":        "subrelay.sync.subscriptions",
			"version":     1,
			"defaultMode": "merge",
		},
	})
}

func (s *Server) importSyncSubscriptions(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxSyncAPIPayloadSize)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "too large") {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "request body exceeds 10 MB limit"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "failed to read request body"})
		return
	}

	body = bytes.TrimSpace(trimUTF8BOM(body))
	if len(body) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "request body is empty"})
		return
	}

	var raw any
	if err := json.Unmarshal(body, &raw); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON payload"})
		return
	}

	controls, err := syncControlsFromRequest(r, raw)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	detection := detectJSONImportSource("sync.json", raw)
	sourceHint := strings.TrimSpace(controls.Source)
	if sourceHint == "" || strings.EqualFold(sourceHint, "auto") {
		sourceHint = detection.Source
	}
	if sourceHint == "" {
		sourceHint = "json"
	}

	parsedSubs, warnings, detectedSource, err := parseAutoJSONSubscriptions(body, sourceHint)
	if err != nil {
		status := http.StatusBadRequest
		var clientErr clientError
		if !errors.As(err, &clientErr) {
			status = http.StatusInternalServerError
		}
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}

	deduped, dedupeWarnings := dedupeSubscriptions(parsedSubs)
	warnings = append(warnings, dedupeWarnings...)
	parsedSubs = deduped
	if len(parsedSubs) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "no subscriptions found in sync payload"})
		return
	}

	s.subsMu.Lock()
	defer s.subsMu.Unlock()

	existing, err := s.store.ListSubscriptions(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load current subscriptions"})
		return
	}

	nextSubs := parsedSubs
	if controls.Mode == "merge" {
		// Connectors (e.g. TubeShelf's own sync) push their full list in
		// merge mode on every run, so honor local deletions here like an
		// additive pull would.
		tombstones, err := loadTombstoneSet(r.Context(), s.store)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load deletions"})
			return
		}
		incoming, skippedDeleted := tombstones.filterSubscriptions(parsedSubs)
		if skippedDeleted > 0 {
			warnings = append(warnings, "skipped "+itoa(skippedDeleted)+" channels deleted in SubRelay")
		}
		var skippedExisting int
		nextSubs, skippedExisting = mergeImportedSubscriptions(existing, incoming)
		if skippedExisting > 0 {
			warnings = append(warnings, "skipped "+itoa(skippedExisting)+" channels already in current list")
		}
	} else {
		// A replace from a group-unaware client keeps existing groups for the
		// channels that remain; a payload that carries groups is authoritative.
		nextSubs = uniqueSubscriptionIDs(carryOverGroups(existing, nextSubs))
	}

	diff := computeSubscriptionDiff(existing, nextSubs)
	if !controls.DryRun && diffHasChanges(diff) {
		if err := s.store.SaveSubscriptions(r.Context(), nextSubs); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to save subscriptions"})
			return
		}
	}
	if !controls.DryRun && controls.Mode != "merge" {
		// A replace is authoritative: what it carries is deliberately back.
		clearTombstonesFor(r.Context(), s.store, parsedSubs)
	}

	statusText := "preview"
	if !controls.DryRun {
		statusText = "synced"
	}

	response := map[string]any{
		"status":         statusText,
		"applied":        !controls.DryRun,
		"requestedMode":  controls.RequestedMode,
		"mode":           controls.Mode,
		"detectedSource": detectedSource,
		"detectedFormat": "json",
		"receivedAt":     time.Now().UTC(),
		"inputCount":     len(parsedSubs),
		"resultCount":    len(nextSubs),
		"diff":           diff,
	}
	if len(warnings) > 0 {
		response["warnings"] = warnings
	}

	writeJSON(w, http.StatusOK, response)
}

func syncControlsFromRequest(r *http.Request, raw any) (syncRequestControls, error) {
	controls := syncRequestControls{
		RequestedMode: "merge",
		Mode:          "merge",
	}

	if mapped, ok := raw.(map[string]any); ok {
		if mode := syncStringField(mapped, "mode"); mode != "" {
			controls.RequestedMode = mode
		}
		if source := syncStringField(mapped, "source"); source != "" {
			controls.Source = source
		}
		if dryRun, ok := syncBoolField(mapped, "dryRun"); ok {
			controls.DryRun = dryRun
		} else if preview, ok := syncBoolField(mapped, "preview"); ok {
			controls.DryRun = preview
		}
	}

	query := r.URL.Query()
	if mode := strings.TrimSpace(query.Get("mode")); mode != "" {
		controls.RequestedMode = mode
	}
	if source := strings.TrimSpace(query.Get("source")); source != "" {
		controls.Source = source
	}
	if dryRun, ok := syncBoolQuery(query.Get("dryRun")); ok {
		controls.DryRun = dryRun
	}
	if preview, ok := syncBoolQuery(query.Get("preview")); ok {
		controls.DryRun = preview
	}

	mode, forceDryRun, err := normalizeSyncMode(controls.RequestedMode)
	if err != nil {
		return syncRequestControls{}, err
	}
	controls.Mode = mode
	if forceDryRun {
		controls.DryRun = true
	}
	if controls.RequestedMode == "" {
		controls.RequestedMode = "merge"
	}

	return controls, nil
}

func normalizeSyncMode(raw string) (mode string, forceDryRun bool, err error) {
	mode = strings.ToLower(strings.TrimSpace(raw))
	switch mode {
	case "", "merge", "add", "additive":
		return "merge", false, nil
	case "replace", "overwrite":
		return "replace", false, nil
	case "preview", "dryrun", "dry-run":
		return "merge", true, nil
	default:
		return "", false, clientError{msg: "unsupported sync mode (use merge, replace, or preview)"}
	}
}

func syncStringField(m map[string]any, key string) string {
	value, ok := m[key]
	if !ok {
		return ""
	}
	text, ok := value.(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(text)
}

func syncBoolField(m map[string]any, key string) (bool, bool) {
	value, ok := m[key]
	if !ok {
		return false, false
	}
	switch v := value.(type) {
	case bool:
		return v, true
	case string:
		return syncBoolQuery(v)
	case float64:
		return v != 0, true
	default:
		return false, false
	}
}

func syncBoolQuery(raw string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return false, false
	case "1", "true", "yes", "on":
		return true, true
	case "0", "false", "no", "off":
		return false, true
	default:
		return false, false
	}
}

func itoa(value int) string {
	return strconv.Itoa(value)
}
