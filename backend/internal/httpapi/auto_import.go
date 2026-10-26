package httpapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/samumatic/subrelay/backend/internal/model"
	"github.com/samumatic/subrelay/backend/internal/store"
)

const maxAutoImportUploadSize = 10 << 20

type autoImportResult struct {
	Status            string               `json:"status"`
	Applied           bool                 `json:"applied"`
	ImportID          string               `json:"importId"`
	FileName          string               `json:"fileName"`
	Size              int64                `json:"size"`
	Received          time.Time            `json:"received"`
	StoredFiles       []string             `json:"storedFiles,omitempty"`
	SubscriptionCount int                  `json:"subscriptionCount"`
	TableCounts       map[string]int       `json:"tableCounts,omitempty"`
	Diff              *subscriptionDiff    `json:"diff,omitempty"`
	Warnings          []string             `json:"warnings,omitempty"`
	DetectedSource    string               `json:"detectedSource,omitempty"`
	DetectedFormat    string               `json:"detectedFormat,omitempty"`
	Subscriptions     []model.Subscription `json:"subscriptions,omitempty"`
}

type autoImportDetection struct {
	Handler string
	Source  string
	Format  string
}

type autoParsedImport struct {
	Source        string
	Format        string
	Subscriptions []model.Subscription
	Warnings      []string
}

func (s *Server) handleAutoImport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	settings, err := s.loadSettings(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load settings"})
		return
	}

	if !settings.EnableYouTubeImport && !settings.EnableCompanionUploads {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "all imports are disabled by admin"})
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxAutoImportUploadSize)
	if err := r.ParseMultipartForm(maxAutoImportUploadSize); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "too large") {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "file exceeds 10 MB upload limit"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid multipart payload"})
		return
	}

	file, header, err := r.FormFile("file")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "file field missing"})
		return
	}
	defer file.Close()

	reader := bufio.NewReader(file)
	headerBytes, _ := reader.Peek(4096)
	detection := detectAutoImportByHeader(header.Filename, headerBytes)

	writeClientError := func(err error) {
		status := http.StatusInternalServerError
		var clientErr clientError
		if errors.As(err, &clientErr) {
			status = http.StatusBadRequest
		}
		writeJSON(w, status, map[string]string{"error": err.Error()})
	}

	switch detection.Handler {
	case "opml":
		if !settings.EnableYouTubeImport {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "opml import is disabled by admin"})
			return
		}
		s.subsMu.Lock()
		result, err := importOPML(r.Context(), s.store, s.dataDir, header.Filename, header.Size, reader, settings.AutoMergeImports)
		s.subsMu.Unlock()
		if err != nil {
			writeClientError(err)
			return
		}
		writeJSON(w, http.StatusOK, mapAutoFromOPML(result))
		return
	case "newpipe":
		if !settings.EnableCompanionUploads {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "app backup imports are disabled by admin"})
			return
		}
		s.subsMu.Lock()
		result, err := importNewPipe(r.Context(), s.store, s.dataDir, header.Filename, header.Size, reader, settings.AutoMergeImports)
		s.subsMu.Unlock()
		if err != nil {
			writeClientError(err)
			return
		}
		writeJSON(w, http.StatusOK, mapAutoFromNewPipe(result, detection.Format))
		return
	}

	payload, err := io.ReadAll(reader)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "failed to read uploaded file"})
		return
	}
	payload = trimUTF8BOM(payload)
	if len(bytes.TrimSpace(payload)) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "uploaded file is empty"})
		return
	}

	detection, err = detectAutoImportByPayload(header.Filename, payload)
	if err != nil {
		writeClientError(err)
		return
	}

	switch detection.Handler {
	case "opml":
		if !settings.EnableYouTubeImport {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "opml import is disabled by admin"})
			return
		}
		s.subsMu.Lock()
		result, err := importOPML(r.Context(), s.store, s.dataDir, header.Filename, header.Size, bytes.NewReader(payload), settings.AutoMergeImports)
		s.subsMu.Unlock()
		if err != nil {
			writeClientError(err)
			return
		}
		writeJSON(w, http.StatusOK, mapAutoFromOPML(result))
		return
	case "newpipe":
		if !settings.EnableCompanionUploads {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "app backup imports are disabled by admin"})
			return
		}
		s.subsMu.Lock()
		result, err := importNewPipe(r.Context(), s.store, s.dataDir, header.Filename, header.Size, bytes.NewReader(payload), settings.AutoMergeImports)
		s.subsMu.Unlock()
		if err != nil {
			writeClientError(err)
			return
		}
		writeJSON(w, http.StatusOK, mapAutoFromNewPipe(result, detection.Format))
		return
	case "json", "csv", "list":
		if !settings.EnableCompanionUploads {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "app backup imports are disabled by admin"})
			return
		}
		parsed, err := parseAutoPayloadSubscriptions(payload, header.Filename, detection)
		if err != nil {
			writeClientError(err)
			return
		}
		s.subsMu.Lock()
		result, err := importAutoParsedSubscriptions(r.Context(), s.store, s.dataDir, header.Filename, header.Size, payload, parsed, settings.AutoMergeImports)
		s.subsMu.Unlock()
		if err != nil {
			writeClientError(err)
			return
		}
		writeJSON(w, http.StatusOK, result)
		return
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported import format"})
	}
}

func detectAutoImportByHeader(fileName string, header []byte) autoImportDetection {
	uploadType := detectNewPipeUploadType(fileName, header)
	switch uploadType {
	case "zip", "sqlite":
		return autoImportDetection{Handler: "newpipe", Source: "newpipe", Format: uploadType}
	}

	trimmed := bytes.TrimSpace(trimUTF8BOM(header))
	if len(trimmed) > 0 && trimmed[0] == '<' {
		return autoImportDetection{Handler: "opml", Source: "opml", Format: "opml"}
	}

	return autoImportDetection{}
}

func detectAutoImportByPayload(fileName string, payload []byte) (autoImportDetection, error) {
	trimmed := bytes.TrimSpace(trimUTF8BOM(payload))
	if len(trimmed) == 0 {
		return autoImportDetection{}, clientError{msg: "uploaded file is empty"}
	}

	if trimmed[0] == '<' {
		return autoImportDetection{Handler: "opml", Source: "opml", Format: "opml"}, nil
	}
	if trimmed[0] == '{' || trimmed[0] == '[' {
		// FreeTube's native export is newline-delimited JSON (one profile
		// per line), which a plain json.Unmarshal rejects.
		if _, ok := parseFreeTubeProfiles(trimmed); ok {
			return autoImportDetection{Handler: "json", Source: "freetube", Format: "json"}, nil
		}
		var raw any
		if err := json.Unmarshal(trimmed, &raw); err != nil {
			return autoImportDetection{}, clientError{msg: "invalid JSON export"}
		}
		return detectJSONImportSource(fileName, raw), nil
	}

	ext := strings.ToLower(filepath.Ext(fileName))
	switch ext {
	case ".csv":
		return autoImportDetection{Handler: "csv", Source: "csv", Format: "csv"}, nil
	case ".txt", ".list":
		return autoImportDetection{Handler: "list", Source: "list", Format: "text"}, nil
	}

	if looksLikeDelimitedText(trimmed) {
		return autoImportDetection{Handler: "csv", Source: "csv", Format: "csv"}, nil
	}
	if looksLikeLineList(trimmed) {
		return autoImportDetection{Handler: "list", Source: "list", Format: "text"}, nil
	}

	return autoImportDetection{}, clientError{msg: "unsupported import format"}
}

func detectJSONImportSource(fileName string, raw any) autoImportDetection {
	lowerName := strings.ToLower(filepath.Base(fileName))
	items := sampleJSONItems(raw, 16)

	if strings.Contains(lowerName, "newpipe") || anyItemMatches(items, looksLikeNewPipeJSONItem) {
		return autoImportDetection{Handler: "newpipe", Source: "newpipe", Format: "json"}
	}
	if strings.Contains(lowerName, "invidious") || anyItemMatches(items, looksLikeInvidiousJSONItem) {
		return autoImportDetection{Handler: "json", Source: "invidious", Format: "json"}
	}
	if strings.Contains(lowerName, "tubeshelf") || anyItemMatches(items, looksLikeTubeShelfJSONItem) {
		return autoImportDetection{Handler: "json", Source: "tubeshelf", Format: "json"}
	}
	if strings.Contains(lowerName, "freetube") || anyItemMatches(items, looksLikeFreeTubeJSONItem) {
		return autoImportDetection{Handler: "json", Source: "freetube", Format: "json"}
	}

	return autoImportDetection{Handler: "json", Source: "json", Format: "json"}
}

func parseAutoPayloadSubscriptions(payload []byte, fileName string, detection autoImportDetection) (autoParsedImport, error) {
	switch detection.Handler {
	case "json":
		subs, warnings, source, err := parseAutoJSONSubscriptions(payload, detection.Source)
		if err != nil {
			return autoParsedImport{}, err
		}
		return autoParsedImport{Source: source, Format: "json", Subscriptions: subs, Warnings: warnings}, nil
	case "csv":
		subs, warnings, err := parseDelimitedSubscriptionList(payload, "csv")
		if err != nil {
			return autoParsedImport{}, err
		}
		return autoParsedImport{Source: "csv", Format: "csv", Subscriptions: subs, Warnings: warnings}, nil
	case "list":
		subs, warnings, err := parseLineSubscriptionList(payload)
		if err != nil {
			return autoParsedImport{}, err
		}
		return autoParsedImport{Source: "list", Format: "text", Subscriptions: subs, Warnings: warnings}, nil
	default:
		return autoParsedImport{}, clientError{msg: fmt.Sprintf("unsupported import handler for %s", fileName)}
	}
}

func importAutoParsedSubscriptions(ctx context.Context, store store.Store, dataDir, fileName string, size int64, payload []byte, parsed autoParsedImport, applyImmediately bool) (autoImportResult, error) {
	if strings.TrimSpace(fileName) == "" {
		fileName = "import"
	}
	if len(parsed.Subscriptions) == 0 {
		return autoImportResult{}, clientError{msg: "no subscriptions found in import file"}
	}

	importID := newPrefixedImportID("auto")
	importDir := filepath.Join(dataDir, "imports", "auto", importID)
	if err := os.MkdirAll(importDir, 0o755); err != nil {
		return autoImportResult{}, fmt.Errorf("failed to prepare import storage")
	}

	sourceExt := storedImportExtension(parsed.Format, fileName)
	sourceName := "source" + sourceExt
	sourcePath := filepath.Join(importDir, sourceName)
	if err := os.WriteFile(sourcePath, payload, 0o644); err != nil {
		return autoImportResult{}, fmt.Errorf("failed to store upload")
	}

	deduped, dedupeWarnings := dedupeSubscriptions(parsed.Subscriptions)
	warnings := append([]string{}, parsed.Warnings...)
	warnings = append(warnings, dedupeWarnings...)
	parsed.Subscriptions = deduped
	if len(parsed.Subscriptions) == 0 {
		return autoImportResult{}, clientError{msg: "no subscriptions found in import file"}
	}

	existing, err := store.ListSubscriptions(ctx)
	if err != nil {
		return autoImportResult{}, fmt.Errorf("failed to load current subscriptions")
	}
	nextSubs, skippedExisting := mergeImportedSubscriptions(existing, parsed.Subscriptions)
	if skippedExisting > 0 {
		warnings = append(warnings, fmt.Sprintf("skipped %d channels already in current list", skippedExisting))
	}
	diff := computeSubscriptionDiff(existing, nextSubs)

	applied := false
	if applyImmediately {
		if diffHasChanges(diff) {
			if err := store.SaveSubscriptions(ctx, nextSubs); err != nil {
				return autoImportResult{}, fmt.Errorf("failed to store subscriptions")
			}
			clearTombstonesFor(ctx, store, parsed.Subscriptions)
		}
		applied = true
	}

	status := "preview"
	if applied {
		status = "imported"
	}

	result := autoImportResult{
		Status:            status,
		Applied:           applied,
		ImportID:          importID,
		FileName:          fileName,
		Size:              int64(len(payload)),
		Received:          time.Now().UTC(),
		StoredFiles:       []string{sourceName},
		SubscriptionCount: len(parsed.Subscriptions),
		Diff:              &diff,
		DetectedSource:    parsed.Source,
		DetectedFormat:    parsed.Format,
	}
	if size > 0 {
		result.Size = size
	}
	if !applied {
		result.Subscriptions = parsed.Subscriptions
	}

	if err := writeJSONFile(filepath.Join(importDir, "subscriptions.json"), parsed.Subscriptions); err != nil {
		warnings = append(warnings, "failed to write subscriptions.json")
	} else {
		result.StoredFiles = append(result.StoredFiles, "subscriptions.json")
	}

	summary := map[string]any{
		"id":                importID,
		"source":            parsed.Source,
		"format":            parsed.Format,
		"status":            result.Status,
		"fileName":          fileName,
		"size":              result.Size,
		"receivedAt":        result.Received,
		"storedFiles":       result.StoredFiles,
		"subscriptionCount": result.SubscriptionCount,
		"diff":              result.Diff,
		"warnings":          warnings,
	}
	if err := writeJSONFile(filepath.Join(importDir, "import.json"), summary); err != nil {
		warnings = append(warnings, "failed to write import.json")
	}

	if len(warnings) > 0 {
		result.Warnings = warnings
	}

	return result, nil
}

func mapAutoFromOPML(result opmlImportResult) autoImportResult {
	return autoImportResult{
		Status:            result.Status,
		Applied:           result.Applied,
		ImportID:          result.ImportID,
		FileName:          result.FileName,
		Size:              result.Size,
		Received:          result.Received,
		StoredFiles:       result.StoredFiles,
		SubscriptionCount: result.SubscriptionCount,
		Diff:              result.Diff,
		Warnings:          result.Warnings,
		DetectedSource:    "opml",
		DetectedFormat:    "opml",
		Subscriptions:     result.Subscriptions,
	}
}

func mapAutoFromNewPipe(result newPipeImportResult, detectedFormat string) autoImportResult {
	if detectedFormat == "" {
		detectedFormat = strings.TrimPrefix(strings.ToLower(filepath.Ext(result.FileName)), ".")
	}
	if detectedFormat == "" {
		detectedFormat = "backup"
	}
	return autoImportResult{
		Status:            result.Status,
		Applied:           result.Applied,
		ImportID:          result.ImportID,
		FileName:          result.FileName,
		Size:              result.Size,
		Received:          result.Received,
		StoredFiles:       result.StoredFiles,
		SubscriptionCount: result.SubscriptionCount,
		TableCounts:       result.TableCounts,
		Diff:              result.Diff,
		Warnings:          result.Warnings,
		DetectedSource:    "newpipe",
		DetectedFormat:    detectedFormat,
		Subscriptions:     result.Subscriptions,
	}
}

func parseAutoJSONSubscriptions(payload []byte, sourceHint string) ([]model.Subscription, []string, string, error) {
	sourceHint = strings.TrimSpace(strings.ToLower(sourceHint))
	if sourceHint == "" {
		sourceHint = "json"
	}

	if subs, source, ok := parseGroupedExport(payload); ok {
		if len(subs) == 0 {
			return nil, nil, source, clientError{msg: "no subscriptions found in JSON export"}
		}
		return subs, nil, source, nil
	}

	if sourceHint == "invidious" {
		if subs, warnings, err := parseInvidiousSubscriptions(payload); err == nil && len(subs) > 0 {
			return subs, warnings, "invidious", nil
		}
	}
	if sourceHint == "tubeshelf" {
		if subs, warnings, err := parseTubeShelfSubscriptions(payload); err == nil && len(subs) > 0 {
			return subs, warnings, "tubeshelf", nil
		}
	}
	if sourceHint == "json" {
		if subs, warnings, err := parseInvidiousSubscriptions(payload); err == nil && len(subs) > 0 {
			return subs, warnings, "invidious", nil
		}
		if subs, warnings, err := parseTubeShelfSubscriptions(payload); err == nil && len(subs) > 0 {
			return subs, warnings, "tubeshelf", nil
		}
	}

	var raw any
	if err := json.Unmarshal(payload, &raw); err != nil {
		return nil, nil, "", clientError{msg: "invalid JSON export"}
	}

	now := time.Now().UTC()
	warnings := make([]string, 0)
	items, ok := findLikelySubscriptionJSONArray(raw, 0)
	if !ok {
		if itemMap, isMap := raw.(map[string]any); isMap && autoJSONMapLooksLikeSubscription(itemMap) {
			items = []any{itemMap}
		} else {
			return nil, nil, "", clientError{msg: "unsupported JSON import structure"}
		}
	}

	out := make([]model.Subscription, 0, len(items))
	for _, item := range items {
		sub, warn, ok := autoJSONItemToSubscription(item, sourceHint, now)
		if warn != "" {
			warnings = append(warnings, warn)
		}
		if !ok {
			continue
		}
		out = append(out, sub)
	}

	if len(out) == 0 {
		return nil, warnings, sourceHint, clientError{msg: "no subscriptions found in JSON export"}
	}

	finalSource := sourceHint
	if finalSource == "json" {
		if anyItemMatches(sampleJSONItems(raw, 16), looksLikeFreeTubeJSONItem) {
			finalSource = "freetube"
		}
	}
	return out, warnings, finalSource, nil
}

func parseDelimitedSubscriptionList(payload []byte, defaultSource string) ([]model.Subscription, []string, error) {
	reader := csv.NewReader(bytes.NewReader(payload))
	reader.FieldsPerRecord = -1
	reader.TrimLeadingSpace = true

	rows, err := reader.ReadAll()
	if err != nil {
		return nil, nil, clientError{msg: "invalid CSV import"}
	}
	if len(rows) == 0 {
		return nil, nil, clientError{msg: "empty CSV import"}
	}

	normalizedHeader := make([]string, 0)
	hasHeader := false
	if len(rows[0]) > 0 {
		normalizedHeader = normalizeCSVHeader(rows[0])
		hasHeader = csvHeaderLooksStructured(normalizedHeader)
	}

	startIdx := 0
	if hasHeader {
		startIdx = 1
	}

	now := time.Now().UTC()
	warnings := make([]string, 0)
	subs := make([]model.Subscription, 0)
	for idx := startIdx; idx < len(rows); idx++ {
		row := rows[idx]
		if isCSVRowEmpty(row) {
			continue
		}
		channelID, title := csvRowToSubscriptionFields(row, normalizedHeader, hasHeader)
		channelID = normalizeAutoChannelID(channelID)
		if channelID == "" {
			warnings = append(warnings, fmt.Sprintf("ignored CSV row %d with no channel identifier", idx+1))
			continue
		}
		if strings.TrimSpace(title) == "" {
			title = channelID
		}
		subs = append(subs, model.Subscription{
			ID:        newSubscriptionID(),
			Title:     strings.TrimSpace(title),
			ChannelID: channelID,
			Source:    defaultSource,
			UpdatedAt: now,
		})
	}
	if len(subs) == 0 {
		return nil, warnings, clientError{msg: "no subscriptions found in CSV import"}
	}
	return subs, warnings, nil
}

func parseLineSubscriptionList(payload []byte) ([]model.Subscription, []string, error) {
	lines := strings.Split(string(payload), "\n")
	now := time.Now().UTC()
	warnings := make([]string, 0)
	subs := make([]model.Subscription, 0, len(lines))

	for idx, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := splitLineSubscription(line)
		channelID := normalizeAutoChannelID(parts[0])
		if channelID == "" {
			warnings = append(warnings, fmt.Sprintf("ignored line %d with no channel identifier", idx+1))
			continue
		}
		title := ""
		if len(parts) > 1 {
			title = strings.TrimSpace(parts[1])
		}
		if title == "" {
			title = channelID
		}
		subs = append(subs, model.Subscription{
			ID:        newSubscriptionID(),
			Title:     title,
			ChannelID: channelID,
			Source:    "list",
			UpdatedAt: now,
		})
	}

	if len(subs) == 0 {
		return nil, warnings, clientError{msg: "no subscriptions found in text import"}
	}
	return subs, warnings, nil
}

func splitLineSubscription(line string) []string {
	for _, sep := range []string{"\t", ",", "|"} {
		if strings.Contains(line, sep) {
			parts := strings.SplitN(line, sep, 2)
			for i := range parts {
				parts[i] = strings.TrimSpace(parts[i])
			}
			return parts
		}
	}
	return []string{line}
}

func trimUTF8BOM(payload []byte) []byte {
	if len(payload) >= 3 && payload[0] == 0xEF && payload[1] == 0xBB && payload[2] == 0xBF {
		return payload[3:]
	}
	return payload
}

func storedImportExtension(format, fileName string) string {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "opml":
		return ".opml"
	case "json":
		return ".json"
	case "csv":
		return ".csv"
	case "text", "list":
		return ".txt"
	case "zip":
		return ".zip"
	case "sqlite":
		return ".db"
	}
	ext := strings.TrimSpace(strings.ToLower(filepath.Ext(fileName)))
	if ext == "" {
		return ".bin"
	}
	return ext
}

func looksLikeDelimitedText(payload []byte) bool {
	line := string(payload)
	if idx := strings.IndexByte(line, '\n'); idx >= 0 {
		line = line[:idx]
	}
	line = strings.TrimSpace(line)
	if line == "" {
		return false
	}
	return strings.Count(line, ",") >= 1 && !strings.HasPrefix(line, "{") && !strings.HasPrefix(line, "[") && !strings.HasPrefix(line, "<")
}

func looksLikeLineList(payload []byte) bool {
	lines := strings.SplitN(string(payload), "\n", 6)
	seenCandidates := 0
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		candidate := line
		if parts := splitLineSubscription(line); len(parts) > 0 {
			candidate = parts[0]
		}
		if normalizeAutoChannelID(candidate) != "" {
			seenCandidates++
		}
	}
	return seenCandidates > 0
}

func parseURLChannelID(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	if candidate := strings.TrimSpace(parsed.Query().Get("channel_id")); candidate != "" {
		return candidate
	}
	if candidate := strings.TrimSpace(parsed.Query().Get("ucid")); candidate != "" {
		return candidate
	}
	return ""
}

func normalizeAutoChannelID(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if strings.Contains(trimmed, "://") {
		if candidate := normalizeTubeShelfChannelID(trimmed); candidate != "" {
			return strings.TrimSpace(candidate)
		}
		if candidate := normalizeImportChannelID(trimmed); candidate != "" {
			return strings.TrimSpace(candidate)
		}
		if candidate := extractChannelID(trimmed); candidate != "" {
			return strings.TrimSpace(candidate)
		}
		if candidate := extractChannelIDFromURL(trimmed); candidate != "" {
			return strings.TrimSpace(candidate)
		}
		if candidate := parseURLChannelID(trimmed); candidate != "" {
			return strings.TrimSpace(candidate)
		}
		return ""
	}
	if strings.HasPrefix(trimmed, "@") {
		return trimmed
	}
	if strings.ContainsAny(trimmed, " \t\r\n") {
		return ""
	}
	return trimmed
}

func sampleJSONItems(raw any, limit int) []any {
	items, ok := findLikelySubscriptionJSONArray(raw, 0)
	if !ok {
		if itemMap, isMap := raw.(map[string]any); isMap && autoJSONMapLooksLikeSubscription(itemMap) {
			return []any{itemMap}
		}
		return nil
	}
	if limit <= 0 || len(items) <= limit {
		return items
	}
	return items[:limit]
}

func findLikelySubscriptionJSONArray(raw any, depth int) ([]any, bool) {
	if depth > 6 {
		return nil, false
	}

	switch value := raw.(type) {
	case []any:
		if autoJSONArrayLooksLikeSubscriptions(value) {
			return value, true
		}
		for i := 0; i < len(value) && i < 8; i++ {
			if nested, ok := findLikelySubscriptionJSONArray(value[i], depth+1); ok {
				return nested, true
			}
		}
	case map[string]any:
		preferredKeys := []string{"subscriptions", "channels", "items", "data", "feeds", "content", "entries"}
		for _, key := range preferredKeys {
			if nested, exists := value[key]; exists {
				if arr, ok := findLikelySubscriptionJSONArray(nested, depth+1); ok {
					return arr, true
				}
			}
		}
		for _, nested := range value {
			if arr, ok := findLikelySubscriptionJSONArray(nested, depth+1); ok {
				return arr, true
			}
		}
	}

	return nil, false
}

func autoJSONArrayLooksLikeSubscriptions(items []any) bool {
	if len(items) == 0 {
		return false
	}
	matches := 0
	checked := 0
	for _, item := range items {
		if checked >= 10 {
			break
		}
		checked++
		switch value := item.(type) {
		case string:
			if normalizeAutoChannelID(value) != "" {
				matches++
			}
		case map[string]any:
			if autoJSONMapLooksLikeSubscription(value) {
				matches++
			}
		}
	}
	return matches > 0
}

func autoJSONMapLooksLikeSubscription(item map[string]any) bool {
	if item == nil {
		return false
	}
	if autoExtractChannelID(item) != "" {
		return true
	}
	if nested, ok := item["channel"].(map[string]any); ok && autoExtractChannelID(nested) != "" {
		return true
	}
	if nested, ok := item["snippet"].(map[string]any); ok {
		if autoExtractChannelID(nested) != "" {
			return true
		}
		if resource, ok := nested["resourceId"].(map[string]any); ok && autoExtractChannelID(resource) != "" {
			return true
		}
	}
	return false
}

func autoJSONItemToSubscription(item any, sourceHint string, now time.Time) (model.Subscription, string, bool) {
	switch value := item.(type) {
	case string:
		channelID := normalizeAutoChannelID(value)
		if channelID == "" {
			return model.Subscription{}, "ignored an entry with no channel identifier", false
		}
		return model.Subscription{
			ID:        newSubscriptionID(),
			Title:     channelID,
			ChannelID: channelID,
			Source:    normalizeAutoSource(sourceHint),
			UpdatedAt: now,
		}, "", true
	case map[string]any:
		channelID := autoExtractChannelID(value)
		if channelID == "" {
			if nested, ok := value["channel"].(map[string]any); ok {
				channelID = autoExtractChannelID(nested)
			}
		}
		if channelID == "" {
			if snippet, ok := value["snippet"].(map[string]any); ok {
				channelID = autoExtractChannelID(snippet)
				if channelID == "" {
					if resource, ok := snippet["resourceId"].(map[string]any); ok {
						channelID = autoExtractChannelID(resource)
					}
				}
			}
		}
		channelID = normalizeAutoChannelID(channelID)
		if channelID == "" {
			return model.Subscription{}, "ignored an entry with no channel identifier", false
		}

		title := strings.TrimSpace(firstNonEmptyString(
			value["title"],
			value["name"],
			value["channelName"],
			value["channel_name"],
			value["author"],
			value["authorName"],
		))
		if title == "" {
			if nested, ok := value["channel"].(map[string]any); ok {
				title = strings.TrimSpace(firstNonEmptyString(nested["name"], nested["title"], nested["author"]))
			}
		}
		if title == "" {
			if snippet, ok := value["snippet"].(map[string]any); ok {
				title = strings.TrimSpace(firstNonEmptyString(snippet["title"], snippet["channelTitle"]))
			}
		}
		if title == "" {
			title = channelID
		}

		source := normalizeAutoSource(sourceHint)
		if source == "json" {
			if candidate := strings.TrimSpace(firstNonEmptyString(value["source"])); candidate != "" {
				source = normalizeAutoSource(candidate)
			}
		}

		return model.Subscription{
			ID:        newSubscriptionID(),
			Title:     title,
			ChannelID: channelID,
			Source:    source,
			Groups:    groupsFromJSONValue(value),
			UpdatedAt: now,
		}, "", true
	default:
		return model.Subscription{}, "ignored an unsupported entry", false
	}
}

func autoExtractChannelID(item map[string]any) string {
	if item == nil {
		return ""
	}

	keys := []string{
		"channelId", "channel_id", "channelID", "ucid", "authorId", "author_id",
		"_id", "channel", "url", "channelUrl", "channel_url", "authorUrl", "author_url",
		"xmlUrl", "xmlURL", "id",
	}
	for _, key := range keys {
		value, exists := item[key]
		if !exists {
			continue
		}
		if key == "channel" {
			if nested, ok := value.(map[string]any); ok {
				if candidate := autoExtractChannelID(nested); candidate != "" {
					return candidate
				}
				continue
			}
		}
		if candidate := normalizeAutoChannelID(firstNonEmptyString(value)); candidate != "" {
			if key == "id" && strings.HasPrefix(candidate, "PL") {
				continue
			}
			return candidate
		}
	}

	if nested, ok := item["resourceId"].(map[string]any); ok {
		if candidate := autoExtractChannelID(nested); candidate != "" {
			return candidate
		}
	}
	if nested, ok := item["snippet"].(map[string]any); ok {
		if candidate := autoExtractChannelID(nested); candidate != "" {
			return candidate
		}
	}
	if metadata, ok := item["metadata"].(map[string]any); ok {
		if candidate := autoExtractChannelID(metadata); candidate != "" {
			return candidate
		}
	}

	return ""
}

func normalizeAutoSource(source string) string {
	trimmed := strings.ToLower(strings.TrimSpace(source))
	switch trimmed {
	case "", "auto", "generic", "generic-json":
		return "json"
	case "youtube", "youtube-opml":
		return "opml"
	case "newpipe", "invidious", "tubeshelf", "freetube", "csv", "list", "json":
		return trimmed
	default:
		return trimmed
	}
}

func anyItemMatches(items []any, fn func(map[string]any) bool) bool {
	for _, item := range items {
		if mapped, ok := item.(map[string]any); ok && fn(mapped) {
			return true
		}
	}
	return false
}

func looksLikeNewPipeJSONItem(item map[string]any) bool {
	if item == nil {
		return false
	}
	_, hasURL := item["url"]
	_, hasServiceID := item["service_id"]
	_, hasServiceIDAlt := item["serviceId"]
	return hasURL && (hasServiceID || hasServiceIDAlt)
}

func looksLikeInvidiousJSONItem(item map[string]any) bool {
	if item == nil {
		return false
	}
	if _, ok := item["authorId"]; ok {
		return true
	}
	if _, ok := item["authorUrl"]; ok {
		return true
	}
	if _, ok := item["author_url"]; ok {
		return true
	}
	return false
}

func looksLikeTubeShelfJSONItem(item map[string]any) bool {
	if item == nil {
		return false
	}
	for _, key := range []string{"channelId", "channel_id", "channelUrl", "channel_url", "source"} {
		if _, ok := item[key]; ok {
			return true
		}
	}
	return false
}

func looksLikeFreeTubeJSONItem(item map[string]any) bool {
	if item == nil {
		return false
	}
	for _, key := range []string{"_id", "channelName", "channelThumbnail", "channelThumbnailUrl"} {
		if _, ok := item[key]; ok {
			return true
		}
	}
	if _, ok := item["isSubscribed"]; ok {
		return true
	}
	return false
}

func normalizeCSVHeader(row []string) []string {
	normalized := make([]string, 0, len(row))
	for _, cell := range row {
		cell = strings.ToLower(strings.TrimSpace(cell))
		cell = strings.ReplaceAll(cell, " ", "")
		cell = strings.ReplaceAll(cell, "-", "")
		normalized = append(normalized, cell)
	}
	return normalized
}

func csvHeaderLooksStructured(header []string) bool {
	for _, col := range header {
		switch col {
		case "channelid", "channel_id", "id", "url", "channelurl", "authorurl", "name", "title", "channelname":
			return true
		}
	}
	return false
}

func isCSVRowEmpty(row []string) bool {
	for _, cell := range row {
		if strings.TrimSpace(cell) != "" {
			return false
		}
	}
	return true
}

func csvRowToSubscriptionFields(row, header []string, hasHeader bool) (string, string) {
	if hasHeader {
		channelID := ""
		title := ""
		for idx, cell := range row {
			if idx >= len(header) {
				continue
			}
			switch header[idx] {
			case "channelid", "channel_id", "channelurl", "authorurl", "url", "_id":
				if channelID == "" {
					channelID = cell
				}
			case "id":
				if channelID == "" {
					channelID = cell
				}
			case "name", "title", "channelname":
				if title == "" {
					title = cell
				}
			}
		}
		if channelID != "" || title != "" {
			return channelID, title
		}
	}

	if len(row) == 0 {
		return "", ""
	}
	channelID := row[0]
	title := ""
	if len(row) > 1 {
		title = row[1]
	}
	return channelID, title
}
