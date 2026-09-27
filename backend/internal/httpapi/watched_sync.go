package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/samumatic/subrelay/backend/internal/model"
)

const maxWatchedSyncItems = 100000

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

// parseWatchedTime reads an RFC3339 string or a Unix timestamp (seconds or
// milliseconds - FreeTube uses milliseconds).
func parseWatchedTime(value any) time.Time {
	switch typed := value.(type) {
	case string:
		text := strings.TrimSpace(typed)
		for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05", "2006-01-02"} {
			if parsed, err := time.Parse(layout, text); err == nil {
				return parsed.UTC()
			}
		}
	case float64:
		if typed <= 0 || math.IsNaN(typed) || math.IsInf(typed, 0) {
			return time.Time{}
		}
		if typed > 1e11 { // milliseconds
			return time.UnixMilli(int64(typed)).UTC()
		}
		return time.Unix(int64(typed), 0).UTC()
	}
	return time.Time{}
}

// parseWatchedPayload accepts a JSON array, or an object holding one under
// "watched", "videos", "history", or "watchedVideos". Items are video ids/URLs
// or objects with videoId (or video_id/id/url) and optional watchedAt,
// title, and channelId.
func parseWatchedPayload(body []byte, source string) ([]model.WatchedVideo, []string, error) {
	var raw any
	if err := json.Unmarshal(bytes.TrimSpace(trimUTF8BOM(body)), &raw); err != nil {
		return nil, nil, clientError{msg: "invalid JSON payload"}
	}

	var items []any
	switch value := raw.(type) {
	case []any:
		items = value
	case map[string]any:
		for _, key := range []string{"watched", "videos", "history", "watchedVideos"} {
			if nested, ok := value[key].([]any); ok {
				items = nested
				break
			}
		}
		if items == nil {
			return nil, nil, clientError{msg: `expected an array or {"watched": [...]}`}
		}
	default:
		return nil, nil, clientError{msg: `expected an array or {"watched": [...]}`}
	}
	if len(items) > maxWatchedSyncItems {
		return nil, nil, clientError{msg: "too many watched videos in one request"}
	}

	byID := make(map[string]int, len(items))
	out := make([]model.WatchedVideo, 0, len(items))
	ignored := 0
	for _, item := range items {
		video, ok := watchedItemToVideo(item, source)
		if !ok {
			ignored++
			continue
		}
		if idx, seen := byID[video.VideoID]; seen {
			if !video.WatchedAt.IsZero() && (out[idx].WatchedAt.IsZero() || video.WatchedAt.Before(out[idx].WatchedAt)) {
				out[idx].WatchedAt = video.WatchedAt
			}
			continue
		}
		byID[video.VideoID] = len(out)
		out = append(out, video)
	}

	var warnings []string
	if ignored > 0 {
		warnings = append(warnings, "ignored "+itoa(ignored)+" entries without a YouTube video id")
	}
	return out, warnings, nil
}

func watchedItemToVideo(item any, source string) (model.WatchedVideo, bool) {
	switch value := item.(type) {
	case string:
		id := normalizeVideoID(value)
		return model.WatchedVideo{VideoID: id, Source: source}, id != ""
	case map[string]any:
		id := normalizeVideoID(firstNonEmptyString(
			value["videoId"], value["video_id"], value["id"], value["url"], value["videoUrl"],
		))
		if id == "" {
			return model.WatchedVideo{}, false
		}
		watchedAt := time.Time{}
		for _, key := range []string{"watchedAt", "watched_at", "timeWatched", "lastWatched", "timestamp"} {
			if parsed := parseWatchedTime(value[key]); !parsed.IsZero() {
				watchedAt = parsed
				break
			}
		}
		return model.WatchedVideo{
			VideoID:   id,
			WatchedAt: watchedAt,
			Title:     strings.TrimSpace(firstNonEmptyString(value["title"], value["videoTitle"])),
			ChannelID: strings.TrimSpace(firstNonEmptyString(value["channelId"], value["channel_id"], value["authorId"])),
			Source:    source,
		}, true
	}
	return model.WatchedVideo{}, false
}

func (s *Server) handleSyncWatched(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.exportWatched(w, r)
	case http.MethodPost:
		s.importWatched(w, r)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (s *Server) exportWatched(w http.ResponseWriter, r *http.Request) {
	videos, err := s.store.ListWatchedVideos(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load watched videos"})
		return
	}

	if raw := strings.TrimSpace(r.URL.Query().Get("since")); raw != "" {
		since := parseWatchedTime(raw)
		if since.IsZero() {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "since must be an RFC3339 time"})
			return
		}
		filtered := videos[:0]
		for _, video := range videos {
			if !video.WatchedAt.Before(since) {
				filtered = append(filtered, video)
			}
		}
		videos = filtered
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":     "ok",
		"count":      len(videos),
		"exportedAt": time.Now().UTC(),
		"watched":    videos,
	})
}

func (s *Server) importWatched(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxSyncAPIPayloadSize)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "failed to read request body (10 MB limit)"})
		return
	}

	source := normalizeAutoSource(firstNonEmptyString(r.URL.Query().Get("source"), "api"))
	if len(source) > 32 {
		source = source[:32]
	}
	videos, warnings, err := parseWatchedPayload(body, source)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	added, err := s.store.MergeWatchedVideos(r.Context(), videos)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to save watched videos"})
		return
	}
	total, err := s.store.ListWatchedVideos(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load watched videos"})
		return
	}

	response := map[string]any{
		"status":   "synced",
		"received": len(videos),
		"added":    added,
		"total":    len(total),
	}
	if len(warnings) > 0 {
		response["warnings"] = warnings
	}
	writeJSON(w, http.StatusOK, response)
}
