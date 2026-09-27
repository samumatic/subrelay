package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Watched state is synced as a grow-only set of YouTube video ids - no
// timestamps, titles, or progress. Union is commutative, associative, and
// idempotent, so syncs can be repeated, interrupted, or run in any order
// between any number of apps and still converge to the same set.

const maxWatchedSyncItems = 200000

var youTubeVideoIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)

// normalizeVideoID accepts a bare YouTube video id or a watch/short/embed/
// youtu.be URL and returns the 11-character id, or "" if there isn't one.
func normalizeVideoID(raw string) string {
	value := strings.TrimSpace(raw)
	if youTubeVideoIDPattern.MatchString(value) {
		return value
	}
	if !strings.Contains(value, "/") {
		return ""
	}
	if !strings.Contains(value, "://") {
		value = "https://" + value
	}
	parsed, err := url.Parse(value)
	if err != nil {
		return ""
	}
	if id := parsed.Query().Get("v"); youTubeVideoIDPattern.MatchString(id) {
		return id
	}
	segments := strings.FieldsFunc(parsed.Path, func(r rune) bool { return r == '/' })
	host := strings.ToLower(parsed.Hostname())
	if len(segments) == 1 && (host == "youtu.be" || strings.HasSuffix(host, ".youtu.be")) {
		if youTubeVideoIDPattern.MatchString(segments[0]) {
			return segments[0]
		}
	}
	for i := 0; i+1 < len(segments); i++ {
		switch segments[i] {
		case "shorts", "embed", "live", "v":
			if youTubeVideoIDPattern.MatchString(segments[i+1]) {
				return segments[i+1]
			}
		}
	}
	return ""
}

// parseWatchedVideoIDs reads video ids from a JSON array, or from an object
// holding one under "videoIds", "watched", "videos", "history", or
// "watchedVideos". Items are ids, YouTube URLs, or objects with videoId (or
// video_id/id/url); any other fields - timestamps included - are ignored.
// Returns the unique ids in input order and how many items were unusable.
func parseWatchedVideoIDs(body []byte) ([]string, int, error) {
	var raw any
	if err := json.Unmarshal(bytes.TrimSpace(trimUTF8BOM(body)), &raw); err != nil {
		return nil, 0, clientError{msg: "invalid JSON payload"}
	}

	var items []any
	switch value := raw.(type) {
	case []any:
		items = value
	case map[string]any:
		for _, key := range []string{"videoIds", "watched", "videos", "history", "watchedVideos"} {
			if nested, ok := value[key].([]any); ok {
				items = nested
				break
			}
		}
		if items == nil {
			return nil, 0, clientError{msg: `expected an array or {"videoIds": [...]}`}
		}
	default:
		return nil, 0, clientError{msg: `expected an array or {"videoIds": [...]}`}
	}
	if len(items) > maxWatchedSyncItems {
		return nil, 0, clientError{msg: "too many watched videos in one request"}
	}

	seen := make(map[string]struct{}, len(items))
	ids := make([]string, 0, len(items))
	ignored := 0
	for _, item := range items {
		var id string
		switch value := item.(type) {
		case string:
			id = normalizeVideoID(value)
		case map[string]any:
			id = normalizeVideoID(firstNonEmptyString(
				value["videoId"], value["video_id"], value["id"], value["url"], value["videoUrl"],
			))
		}
		if id == "" {
			ignored++
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	return ids, ignored, nil
}

func (s *Server) handleSyncWatched(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		ids, err := s.store.ListWatchedVideoIDs(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load watched videos"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status":     "ok",
			"count":      len(ids),
			"exportedAt": time.Now().UTC(),
			"videoIds":   ids,
		})
	case http.MethodPost:
		s.importWatched(w, r)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (s *Server) importWatched(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxSyncAPIPayloadSize)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "failed to read request body (10 MB limit)"})
		return
	}

	ids, ignored, err := parseWatchedVideoIDs(body)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	source := normalizeAutoSource(firstNonEmptyString(r.URL.Query().Get("source"), "api"))
	if len(source) > 32 {
		source = source[:32]
	}
	added, err := s.store.AddWatchedVideoIDs(r.Context(), ids, source)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to save watched videos"})
		return
	}
	all, err := s.store.ListWatchedVideoIDs(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load watched videos"})
		return
	}

	response := map[string]any{
		"status":   "synced",
		"received": len(ids),
		"added":    added,
		"total":    len(all),
	}
	if ignored > 0 {
		response["warnings"] = []string{"ignored " + itoa(ignored) + " entries without a YouTube video id"}
	}
	writeJSON(w, http.StatusOK, response)
}
