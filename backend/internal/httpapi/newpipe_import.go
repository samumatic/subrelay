package httpapi

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/samumatic/subrelay/backend/internal/model"
	"github.com/samumatic/subrelay/backend/internal/store"
)

const (
	maxNewPipeUploadSize           = 200 << 20
	maxNewPipeZipEntryExtractSize  = 128 << 20
	maxNewPipeZipTotalExtractSize  = 256 << 20
	maxNewPipeZipExpansionRatioMax = 200
)

type newPipeImportResult struct {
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
	Subscriptions     []model.Subscription `json:"subscriptions,omitempty"`
}

type subscriptionDiff struct {
	Summary         diffSummary          `json:"summary"`
	Added           []model.Subscription `json:"added,omitempty"`
	Removed         []model.Subscription `json:"removed,omitempty"`
	Updated         []subscriptionUpdate `json:"updated,omitempty"`
	UnchangedSample []model.Subscription `json:"unchangedSample,omitempty"`
}

type diffSummary struct {
	TotalBefore int `json:"totalBefore"`
	TotalAfter  int `json:"totalAfter"`
	Added       int `json:"added"`
	Removed     int `json:"removed"`
	Updated     int `json:"updated"`
	Unchanged   int `json:"unchanged"`
}

type subscriptionUpdate struct {
	Before model.Subscription `json:"before"`
	After  model.Subscription `json:"after"`
}

type clientError struct {
	msg string
}

func (e clientError) Error() string {
	return e.msg
}

func (s *Server) handleNewPipeImport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	settings, err := s.loadSettings(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load settings"})
		return
	}
	if !settings.EnableCompanionUploads {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "newpipe integration is disabled by admin"})
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxNewPipeUploadSize)
	if err := r.ParseMultipartForm(maxNewPipeUploadSize); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid multipart payload"})
		return
	}

	file, header, err := r.FormFile("file")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "file field missing"})
		return
	}
	defer file.Close()

	s.subsMu.Lock()
	result, err := importNewPipe(r.Context(), s.store, s.dataDir, header.Filename, header.Size, file, settings.AutoMergeImports)
	s.subsMu.Unlock()
	if err != nil {
		status := http.StatusInternalServerError
		var clientErr clientError
		if errors.As(err, &clientErr) {
			status = http.StatusBadRequest
		}
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, result)
}

func importNewPipe(ctx context.Context, store store.Store, dataDir, fileName string, size int64, file io.Reader, applyImmediately bool) (newPipeImportResult, error) {
	if fileName == "" {
		fileName = "newpipe-export"
	}

	importID := newImportID()
	importDir := filepath.Join(dataDir, "imports", "newpipe", importID)

	if err := os.MkdirAll(importDir, 0o755); err != nil {
		return newPipeImportResult{}, fmt.Errorf("failed to prepare import storage")
	}

	reader := bufio.NewReader(file)
	headerBytes, _ := reader.Peek(16)
	uploadType := detectNewPipeUploadType(fileName, headerBytes)
	if uploadType == "unknown" {
		return newPipeImportResult{}, clientError{msg: "unsupported file type"}
	}

	sourceExt := uploadExt(uploadType, fileName)
	sourcePath := filepath.Join(importDir, "source"+sourceExt)
	written, err := copyToFile(sourcePath, reader)
	if err != nil {
		return newPipeImportResult{}, fmt.Errorf("failed to store upload")
	}

	result := newPipeImportResult{
		Status:      "stored",
		ImportID:    importID,
		FileName:    fileName,
		Size:        written,
		Received:    time.Now().UTC(),
		StoredFiles: []string{filepath.Base(sourcePath)},
	}

	if size > 0 {
		result.Size = size
	}

	var dbPath string
	var warnings []string
	var importedSubs []model.Subscription
	var tableCounts map[string]int
	skippedServices := 0

	switch uploadType {
	case "zip":
		extracted, err := extractNewPipeZip(sourcePath, importDir)
		if err != nil {
			return newPipeImportResult{}, err
		}
		dbPath = extracted.dbPath
		result.StoredFiles = append(result.StoredFiles, extracted.storedFiles...)
		warnings = append(warnings, extracted.warnings...)
	case "sqlite":
		dbPath = filepath.Join(importDir, "newpipe.db")
		if err := copyFile(sourcePath, dbPath); err != nil {
			return newPipeImportResult{}, fmt.Errorf("failed to stage database")
		}
		result.StoredFiles = append(result.StoredFiles, filepath.Base(dbPath))
	case "json":
		subs, skipped, warn, err := parseNewPipeSubscriptionsJSON(sourcePath)
		if err != nil {
			return newPipeImportResult{}, err
		}
		if warn != "" {
			warnings = append(warnings, warn)
		}
		importedSubs = subs
		skippedServices += skipped
		if len(subs) == 0 {
			return newPipeImportResult{}, clientError{msg: "no YouTube subscriptions found"}
		}
	}

	if dbPath != "" {
		subs, skipped, parsedCounts, err := parseNewPipeDB(dbPath)
		if err != nil {
			return newPipeImportResult{}, err
		}
		tableCounts = parsedCounts
		importedSubs = subs
		skippedServices += skipped
	}
	if skippedServices > 0 {
		warnings = append(warnings, fmt.Sprintf("skipped %d non-YouTube subscriptions", skippedServices))
	}

	if len(importedSubs) > 0 {
		deduped, dedupeWarnings := dedupeSubscriptions(importedSubs)
		warnings = append(warnings, dedupeWarnings...)
		importedSubs = deduped

		existing, err := store.ListSubscriptions(ctx)
		if err != nil {
			return newPipeImportResult{}, fmt.Errorf("failed to load current subscriptions")
		}

		nextSubs, skippedExisting := mergeImportedSubscriptions(existing, importedSubs)
		if skippedExisting > 0 {
			warnings = append(warnings, fmt.Sprintf("skipped %d channels already in current list", skippedExisting))
		}

		diff := computeSubscriptionDiff(existing, nextSubs)
		result.Diff = &diff
		result.SubscriptionCount = len(importedSubs)
		result.TableCounts = tableCounts

		if applyImmediately {
			if diffHasChanges(diff) {
				if err := store.SaveSubscriptions(ctx, nextSubs); err != nil {
					return newPipeImportResult{}, fmt.Errorf("failed to store subscriptions")
				}
				clearTombstonesFor(ctx, store, importedSubs)
			}
			result.Applied = true
		} else {
			result.Subscriptions = importedSubs
		}
		if err := writeJSONFile(filepath.Join(importDir, "subscriptions.json"), importedSubs); err != nil {
			warnings = append(warnings, "failed to write subscriptions.json")
		} else {
			result.StoredFiles = append(result.StoredFiles, "subscriptions.json")
		}
	}

	if len(warnings) > 0 {
		result.Warnings = warnings
	}

	if len(importedSubs) == 0 || applyImmediately {
		result.Status = "imported"
	} else {
		result.Status = "preview"
	}

	summary := map[string]any{
		"id":                importID,
		"source":            "newpipe",
		"status":            result.Status,
		"fileName":          result.FileName,
		"size":              result.Size,
		"receivedAt":        result.Received,
		"storedFiles":       result.StoredFiles,
		"subscriptionCount": result.SubscriptionCount,
		"tableCounts":       result.TableCounts,
		"diff":              result.Diff,
		"warnings":          result.Warnings,
	}
	if err := writeJSONFile(filepath.Join(importDir, "import.json"), summary); err != nil {
		result.Warnings = append(result.Warnings, "failed to write import.json")
	}

	return result, nil
}

type extractionResult struct {
	dbPath      string
	storedFiles []string
	warnings    []string
}

func extractNewPipeZip(sourcePath, importDir string) (extractionResult, error) {
	reader, err := zip.OpenReader(sourcePath)
	if err != nil {
		return extractionResult{}, clientError{msg: "invalid zip file"}
	}
	defer reader.Close()

	result := extractionResult{}
	seen := map[string]bool{}
	var totalExtracted int64

	for _, file := range reader.File {
		if file.FileInfo().IsDir() {
			continue
		}

		base := strings.ToLower(path.Base(file.Name))
		switch base {
		case "newpipe.db", "newpipe.settings", "preferences.json":
			if seen[base] {
				continue
			}
			if file.UncompressedSize64 > maxNewPipeZipEntryExtractSize {
				return extractionResult{}, clientError{msg: base + " exceeds supported extracted size limit"}
			}
			if file.UncompressedSize64 > 0 && file.CompressedSize64 > 0 {
				ratio := file.UncompressedSize64 / file.CompressedSize64
				if ratio > maxNewPipeZipExpansionRatioMax {
					return extractionResult{}, clientError{msg: "zip entry compression ratio is too large"}
				}
			}
			if totalExtracted+int64(file.UncompressedSize64) > maxNewPipeZipTotalExtractSize {
				return extractionResult{}, clientError{msg: "zip export exceeds supported extracted size limit"}
			}

			storedName := base
			dest := filepath.Join(importDir, storedName)
			remainingTotal := maxNewPipeZipTotalExtractSize - totalExtracted
			entryLimit := int64(maxNewPipeZipEntryExtractSize)
			if remainingTotal < entryLimit {
				entryLimit = remainingTotal
			}
			written, err := extractZipFile(file, dest, entryLimit)
			if err != nil {
				var clientErr clientError
				if errors.As(err, &clientErr) {
					return extractionResult{}, clientErr
				}
				return extractionResult{}, fmt.Errorf("failed to extract %s", base)
			}
			totalExtracted += written
			seen[base] = true
			result.storedFiles = append(result.storedFiles, storedName)
			if base == "newpipe.db" {
				result.dbPath = dest
			}
		}
	}

	if result.dbPath == "" {
		return extractionResult{}, clientError{msg: "newpipe.db not found in export"}
	}
	if !seen["preferences.json"] {
		result.warnings = append(result.warnings, "preferences.json missing from export")
	}
	if !seen["newpipe.settings"] {
		result.warnings = append(result.warnings, "newpipe.settings missing from export")
	}

	return result, nil
}

func extractZipFile(file *zip.File, dest string, maxBytes int64) (int64, error) {
	if maxBytes <= 0 {
		return 0, clientError{msg: "zip export exceeds supported extracted size limit"}
	}

	reader, err := file.Open()
	if err != nil {
		return 0, err
	}
	defer reader.Close()

	out, err := os.Create(dest)
	if err != nil {
		return 0, err
	}
	defer func() {
		_ = out.Close()
	}()

	limited := io.LimitReader(reader, maxBytes+1)
	written, err := io.Copy(out, limited)
	if err != nil {
		_ = os.Remove(dest)
		return 0, err
	}
	if written > maxBytes {
		_ = os.Remove(dest)
		return 0, clientError{msg: "zip export exceeds supported extracted size limit"}
	}
	return written, nil
}

func parseNewPipeDB(dbPath string) ([]model.Subscription, int, map[string]int, error) {
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, 0, nil, fmt.Errorf("failed to open newpipe.db")
	}
	defer db.Close()

	tableCounts := map[string]int{}
	tables, err := db.Query(`SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		return nil, 0, nil, fmt.Errorf("failed to read table list")
	}
	defer tables.Close()

	var tableName string
	for tables.Next() {
		if err := tables.Scan(&tableName); err != nil {
			return nil, 0, nil, fmt.Errorf("failed to scan table list")
		}
		count, err := countTable(db, tableName)
		if err == nil {
			tableCounts[tableName] = count
		}
	}
	if err := tables.Err(); err != nil {
		return nil, 0, nil, fmt.Errorf("failed to read table list")
	}

	rows, err := db.Query(`SELECT uid, service_id, url, name FROM subscriptions`)
	if err != nil {
		return nil, 0, tableCounts, fmt.Errorf("subscriptions table missing")
	}
	defer rows.Close()

	groupsByUID := readNewPipeFeedGroups(db)

	subs := make([]model.Subscription, 0)
	skipped := 0
	for rows.Next() {
		var uid int64
		var serviceID int
		var urlVal sql.NullString
		var nameVal sql.NullString
		if err := rows.Scan(&uid, &serviceID, &urlVal, &nameVal); err != nil {
			return nil, 0, tableCounts, fmt.Errorf("failed to parse subscriptions")
		}

		if serviceID != newPipeYouTubeServiceID {
			skipped++
			continue
		}

		channelURL := strings.TrimSpace(urlVal.String)
		channelID := extractChannelID(channelURL)
		if channelID == "" {
			channelID = channelURL
		}
		title := strings.TrimSpace(nameVal.String)
		if title == "" {
			title = channelID
		}

		subs = append(subs, model.Subscription{
			ID:        fmt.Sprintf("newpipe:%d:%d", serviceID, uid),
			Title:     title,
			ChannelID: channelID,
			Source:    fmt.Sprintf("newpipe:%d", serviceID),
			Groups:    groupsByUID[uid],
			UpdatedAt: time.Now().UTC(),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, 0, tableCounts, fmt.Errorf("failed to parse subscriptions")
	}

	return subs, skipped, tableCounts, nil
}

// readNewPipeFeedGroups maps subscription uid -> NewPipe channel group names
// ("feed groups" in NewPipe's schema). They only exist in the full backup
// (newpipe.db), not in the plain subscriptions.json export. Older backups
// without these tables just yield no groups.
func readNewPipeFeedGroups(db *sql.DB) map[int64][]string {
	out := make(map[int64][]string)
	rows, err := db.Query(`
		SELECT j.subscription_id, g.name
		FROM feed_group_subscription_join j
		JOIN feed_group g ON g.uid = j.group_id
		ORDER BY g.sort_order, g.uid`)
	if err != nil {
		return out
	}
	defer rows.Close()

	for rows.Next() {
		var subscriptionUID int64
		var name sql.NullString
		if err := rows.Scan(&subscriptionUID, &name); err != nil {
			continue
		}
		out[subscriptionUID] = unionGroups(out[subscriptionUID], []string{name.String})
	}
	return out
}

// NewPipe service_id 0 is YouTube; others (SoundCloud, PeerTube, ...) are not
// importable as YouTube channels.
const newPipeYouTubeServiceID = 0

type newPipeJSONEntry struct {
	ServiceID int    `json:"service_id"`
	URL       string `json:"url"`
	Name      string `json:"name"`
}

func parseNewPipeSubscriptionsJSON(path string) ([]model.Subscription, int, string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, 0, "", fmt.Errorf("failed to read JSON export")
	}

	var export struct {
		Subscriptions []newPipeJSONEntry `json:"subscriptions"`
	}

	if err := json.Unmarshal(data, &export); err == nil && len(export.Subscriptions) > 0 {
		subs, skipped := mapNewPipeJSON(export.Subscriptions)
		return subs, skipped, "", nil
	}

	var list []newPipeJSONEntry
	if err := json.Unmarshal(data, &list); err == nil && len(list) > 0 {
		subs, skipped := mapNewPipeJSON(list)
		return subs, skipped, "", nil
	}

	return nil, 0, "unrecognized JSON structure", nil
}

func mapNewPipeJSON(entries []newPipeJSONEntry) ([]model.Subscription, int) {
	subs := make([]model.Subscription, 0, len(entries))
	skipped := 0
	for idx, entry := range entries {
		if entry.ServiceID != newPipeYouTubeServiceID {
			skipped++
			continue
		}
		channelID := extractChannelID(entry.URL)
		if channelID == "" {
			channelID = strings.TrimSpace(entry.URL)
		}
		title := strings.TrimSpace(entry.Name)
		if title == "" {
			title = channelID
		}
		subs = append(subs, model.Subscription{
			ID:        fmt.Sprintf("newpipe:%d:json:%d", entry.ServiceID, idx),
			Title:     title,
			ChannelID: channelID,
			Source:    fmt.Sprintf("newpipe:%d", entry.ServiceID),
			UpdatedAt: time.Now().UTC(),
		})
	}
	return subs, skipped
}

func countTable(db *sql.DB, name string) (int, error) {
	safe := strings.ReplaceAll(name, "\"", "\"\"")
	query := fmt.Sprintf(`SELECT COUNT(*) FROM "%s"`, safe)
	var count int
	if err := db.QueryRow(query).Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}

func detectNewPipeUploadType(fileName string, header []byte) string {
	if len(header) >= 4 && header[0] == 'P' && header[1] == 'K' {
		return "zip"
	}
	if len(header) >= 16 && string(header[:15]) == "SQLite format 3" {
		return "sqlite"
	}

	trimmed := bytes.TrimSpace(header)
	if len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[') {
		return "json"
	}

	ext := strings.ToLower(filepath.Ext(fileName))
	switch ext {
	case ".zip":
		return "zip"
	case ".db":
		return "sqlite"
	case ".json":
		return "json"
	default:
		return "unknown"
	}
}

func uploadExt(uploadType, fileName string) string {
	switch uploadType {
	case "zip":
		return ".zip"
	case "sqlite":
		return ".db"
	case "json":
		return ".json"
	default:
		ext := filepath.Ext(fileName)
		if ext == "" {
			return ".bin"
		}
		return ext
	}
}

func copyToFile(dest string, reader io.Reader) (int64, error) {
	out, err := os.Create(dest)
	if err != nil {
		return 0, err
	}
	defer out.Close()

	return io.Copy(out, reader)
}

func copyFile(src, dest string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer out.Close()

	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return nil
}

func writeJSONFile(path string, payload any) error {
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func extractChannelID(raw string) string {
	if raw == "" {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	segments := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(segments) >= 2 {
		switch segments[0] {
		case "channel", "user", "c":
			return segments[1]
		}
	}
	return ""
}

func newImportID() string {
	now := time.Now().UTC().Format("20060102T150405Z")
	random := make([]byte, 4)
	if _, err := rand.Read(random); err != nil {
		return fmt.Sprintf("np-%s", now)
	}
	return fmt.Sprintf("np-%s-%s", now, hex.EncodeToString(random))
}

func dedupeSubscriptions(subs []model.Subscription) ([]model.Subscription, []string) {
	seen := make(map[string]int)
	deduped := make([]model.Subscription, 0, len(subs))
	duplicates := 0

	for _, sub := range subs {
		key := subscriptionKey(sub)
		if key == "" {
			continue
		}
		if idx, ok := seen[key]; ok {
			duplicates++
			// A channel listed twice (e.g. once per group) keeps every group.
			deduped[idx].Groups = unionGroups(deduped[idx].Groups, sub.Groups)
			continue
		}
		seen[key] = len(deduped)
		sub.Groups = normalizeGroups(sub.Groups)
		deduped = append(deduped, sub)
	}

	if duplicates > 0 {
		return deduped, []string{fmt.Sprintf("ignored %d duplicate subscriptions", duplicates)}
	}
	return deduped, nil
}

func mergeImportedSubscriptions(existing, imported []model.Subscription) ([]model.Subscription, int) {
	merged := make([]model.Subscription, 0, len(existing)+len(imported))
	merged = append(merged, existing...)

	indexByKey := make(map[string]int, len(existing)+len(imported))
	usedIDs := make(map[string]bool, len(existing)+len(imported))
	for i, sub := range existing {
		usedIDs[sub.ID] = true
		key := subscriptionKey(sub)
		if key == "" {
			continue
		}
		indexByKey[key] = i
	}

	skippedExisting := 0
	for _, sub := range imported {
		key := subscriptionKey(sub)
		if key == "" {
			continue
		}
		if idx, ok := indexByKey[key]; ok {
			skippedExisting++
			// Additive merge: the channel itself is already known, but any
			// groups the import puts it in are added to the ones it has.
			if len(sub.Groups) > 0 && !groupsEqual(merged[idx].Groups, unionGroups(merged[idx].Groups, sub.Groups)) {
				updated := merged[idx]
				updated.Groups = unionGroups(updated.Groups, sub.Groups)
				updated.UpdatedAt = time.Now().UTC()
				merged[idx] = updated
			}
			continue
		}
		// Importer ids can be deterministic (NewPipe), so a repeat import would
		// collide with the id of an already-saved row.
		if sub.ID == "" || usedIDs[sub.ID] {
			sub.ID = newSubscriptionID()
		}
		usedIDs[sub.ID] = true
		indexByKey[key] = len(merged)
		merged = append(merged, sub)
	}

	return merged, skippedExisting
}

// uniqueSubscriptionIDs gives a fresh id to any subscription whose id is empty
// or already used earlier in the list, since ids are the table primary key.
func uniqueSubscriptionIDs(subs []model.Subscription) []model.Subscription {
	seen := make(map[string]bool, len(subs))
	for i := range subs {
		if subs[i].ID == "" || seen[subs[i].ID] {
			subs[i].ID = newSubscriptionID()
		}
		seen[subs[i].ID] = true
	}
	return subs
}

func diffHasChanges(diff subscriptionDiff) bool {
	return diff.Summary.Added > 0 || diff.Summary.Removed > 0 || diff.Summary.Updated > 0
}

func computeSubscriptionDiff(existing, imported []model.Subscription) subscriptionDiff {
	diff := subscriptionDiff{
		Summary: diffSummary{
			TotalBefore: len(existing),
			TotalAfter:  len(imported),
		},
	}

	existingMap := make(map[string]model.Subscription, len(existing))
	for _, sub := range existing {
		key := subscriptionKey(sub)
		if key == "" {
			continue
		}
		existingMap[key] = sub
	}

	visited := make(map[string]bool, len(imported))
	unchangedCount := 0

	for _, sub := range imported {
		key := subscriptionKey(sub)
		if key == "" {
			continue
		}
		if prev, ok := existingMap[key]; ok {
			visited[key] = true
			if strings.TrimSpace(prev.Title) != strings.TrimSpace(sub.Title) || prev.Source != sub.Source || !groupsEqual(prev.Groups, sub.Groups) {
				diff.Updated = append(diff.Updated, subscriptionUpdate{Before: prev, After: sub})
			} else {
				unchangedCount++
				if len(diff.UnchangedSample) < 20 {
					diff.UnchangedSample = append(diff.UnchangedSample, sub)
				}
			}
		} else {
			diff.Added = append(diff.Added, sub)
		}
	}

	for key, sub := range existingMap {
		if !visited[key] {
			diff.Removed = append(diff.Removed, sub)
		}
	}

	diff.Summary.Added = len(diff.Added)
	diff.Summary.Removed = len(diff.Removed)
	diff.Summary.Updated = len(diff.Updated)
	diff.Summary.Unchanged = unchangedCount

	return diff
}

func subscriptionKey(sub model.Subscription) string {
	key := strings.TrimSpace(sub.ChannelID)
	if key == "" {
		key = strings.TrimSpace(sub.ID)
	}
	return strings.ToLower(key)
}
