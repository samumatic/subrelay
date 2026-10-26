package httpapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/xml"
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

const maxOPMLUploadSize = 20 << 20

type opmlImportResult struct {
	Status            string               `json:"status"`
	Applied           bool                 `json:"applied"`
	ImportID          string               `json:"importId"`
	FileName          string               `json:"fileName"`
	Size              int64                `json:"size"`
	Received          time.Time            `json:"received"`
	StoredFiles       []string             `json:"storedFiles,omitempty"`
	SubscriptionCount int                  `json:"subscriptionCount"`
	Diff              *subscriptionDiff    `json:"diff,omitempty"`
	Warnings          []string             `json:"warnings,omitempty"`
	Subscriptions     []model.Subscription `json:"subscriptions,omitempty"`
}

type opmlDocument struct {
	Body struct {
		Outlines []opmlOutline `xml:"outline"`
	} `xml:"body"`
}

type opmlOutline struct {
	Text     string        `xml:"text,attr"`
	Title    string        `xml:"title,attr"`
	XMLURL   string        `xml:"xmlUrl,attr"`
	XMLURL2  string        `xml:"xmlURL,attr"`
	HTMLURL  string        `xml:"htmlUrl,attr"`
	HTMLURL2 string        `xml:"htmlURL,attr"`
	Outlines []opmlOutline `xml:"outline"`
}

func (s *Server) handleOPMLImport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	settings, err := s.loadSettings(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load settings"})
		return
	}
	if !settings.EnableYouTubeImport {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "youtube import is disabled by admin"})
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxOPMLUploadSize)
	if err := r.ParseMultipartForm(maxOPMLUploadSize); err != nil {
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
	result, err := importOPML(r.Context(), s.store, s.dataDir, header.Filename, header.Size, file, settings.AutoMergeImports)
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

func importOPML(ctx context.Context, store store.Store, dataDir, fileName string, size int64, file io.Reader, applyImmediately bool) (opmlImportResult, error) {
	if fileName == "" {
		fileName = "youtube-subscriptions.opml"
	}

	importID := newPrefixedImportID("opml")
	importDir := filepath.Join(dataDir, "imports", "opml", importID)
	if err := os.MkdirAll(importDir, 0o755); err != nil {
		return opmlImportResult{}, fmt.Errorf("failed to prepare import storage")
	}

	reader := bufio.NewReader(file)
	headerBytes, _ := reader.Peek(256)
	trimmed := bytes.TrimSpace(headerBytes)
	if len(trimmed) == 0 || trimmed[0] != '<' {
		return opmlImportResult{}, clientError{msg: "unsupported file type"}
	}

	sourcePath := filepath.Join(importDir, "source.opml")
	written, err := copyToFile(sourcePath, reader)
	if err != nil {
		return opmlImportResult{}, fmt.Errorf("failed to store upload")
	}

	payload, err := os.ReadFile(sourcePath)
	if err != nil {
		return opmlImportResult{}, fmt.Errorf("failed to read uploaded OPML")
	}

	importedSubs, warnings, err := parseOPMLSubscriptions(payload)
	if err != nil {
		return opmlImportResult{}, err
	}

	if len(importedSubs) == 0 {
		return opmlImportResult{}, clientError{msg: "no subscriptions found in OPML"}
	}

	deduped, dedupeWarnings := dedupeSubscriptions(importedSubs)
	warnings = append(warnings, dedupeWarnings...)
	importedSubs = deduped

	existing, err := store.ListSubscriptions(ctx)
	if err != nil {
		return opmlImportResult{}, fmt.Errorf("failed to load current subscriptions")
	}

	nextSubs, skippedExisting := mergeImportedSubscriptions(existing, importedSubs)
	if skippedExisting > 0 {
		warnings = append(warnings, fmt.Sprintf("skipped %d channels already in current list", skippedExisting))
	}

	diff := computeSubscriptionDiff(existing, nextSubs)
	applied := false
	if applyImmediately {
		if diffHasChanges(diff) {
			if err := store.SaveSubscriptions(ctx, nextSubs); err != nil {
				return opmlImportResult{}, fmt.Errorf("failed to store subscriptions")
			}
			clearTombstonesFor(ctx, store, importedSubs)
		}
		applied = true
	}

	status := "preview"
	if applied {
		status = "imported"
	}

	result := opmlImportResult{
		Status:            status,
		Applied:           applied,
		ImportID:          importID,
		FileName:          fileName,
		Size:              written,
		Received:          time.Now().UTC(),
		StoredFiles:       []string{"source.opml"},
		SubscriptionCount: len(importedSubs),
		Diff:              &diff,
	}
	if !applied {
		result.Subscriptions = importedSubs
	}
	if size > 0 {
		result.Size = size
	}

	if err := writeJSONFile(filepath.Join(importDir, "subscriptions.json"), importedSubs); err != nil {
		warnings = append(warnings, "failed to write subscriptions.json")
	} else {
		result.StoredFiles = append(result.StoredFiles, "subscriptions.json")
	}

	summary := map[string]any{
		"id":                importID,
		"source":            "opml",
		"status":            result.Status,
		"fileName":          result.FileName,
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

func parseOPMLSubscriptions(payload []byte) ([]model.Subscription, []string, error) {
	var doc opmlDocument
	if err := xml.Unmarshal(payload, &doc); err != nil {
		return nil, nil, clientError{msg: "invalid OPML document"}
	}

	warnings := make([]string, 0)
	now := time.Now().UTC()
	out := make([]model.Subscription, 0)

	// Folder outlines (no feed URL, but child outlines) become channel groups.
	// YouTube's own export wraps everything in a single "YouTube
	// Subscriptions" folder, so a lone top-level folder with that name is
	// treated as the document root rather than as a group. Any other lone
	// folder (e.g. SubRelay's single-group export) stays a group.
	var walk func(items []opmlOutline, group string)
	walk = func(items []opmlOutline, group string) {
		for _, item := range items {
			rawURL := firstNonEmptyString(item.XMLURL, item.XMLURL2, item.HTMLURL, item.HTMLURL2)
			channelID := normalizeImportChannelID(rawURL)

			if channelID != "" {
				title := strings.TrimSpace(firstNonEmptyString(item.Text, item.Title))
				if title == "" {
					title = channelID
				}

				sub := model.Subscription{
					ID:        newSubscriptionID(),
					Title:     title,
					ChannelID: channelID,
					Source:    "youtube-opml",
					UpdatedAt: now,
				}
				if group != "" {
					sub.Groups = []string{group}
				}
				out = append(out, sub)
			} else if len(item.Outlines) == 0 && (rawURL != "" || item.Text != "" || item.Title != "") {
				warnings = append(warnings, fmt.Sprintf("ignored unsupported outline: %s", firstNonEmptyString(item.Text, item.Title, rawURL)))
			}

			if len(item.Outlines) > 0 {
				childGroup := group
				if rawURL == "" {
					if name := normalizeGroupName(firstNonEmptyString(item.Text, item.Title)); name != "" {
						childGroup = name
					}
				}
				walk(item.Outlines, childGroup)
			}
		}
	}

	root := doc.Body.Outlines
	if len(root) == 1 && len(root[0].Outlines) > 0 &&
		firstNonEmptyString(root[0].XMLURL, root[0].XMLURL2, root[0].HTMLURL, root[0].HTMLURL2) == "" &&
		strings.EqualFold(strings.TrimSpace(firstNonEmptyString(root[0].Text, root[0].Title)), "YouTube Subscriptions") {
		root = root[0].Outlines
	}
	walk(root, "")
	return out, warnings, nil
}

func normalizeImportChannelID(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if !strings.Contains(trimmed, "://") {
		return ""
	}

	parsed, err := url.Parse(trimmed)
	if err != nil {
		return ""
	}

	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(parts) >= 2 {
		switch strings.ToLower(parts[0]) {
		case "channel", "user", "c":
			return strings.TrimSpace(parts[1])
		}
	}
	if len(parts) >= 1 {
		if strings.HasPrefix(parts[0], "@") {
			return strings.TrimSpace(parts[0])
		}
	}

	queryChannelID := strings.TrimSpace(parsed.Query().Get("channel_id"))
	if queryChannelID != "" {
		return queryChannelID
	}

	return ""
}

func newPrefixedImportID(prefix string) string {
	return fmt.Sprintf("%s-%s", prefix, newImportID())
}
