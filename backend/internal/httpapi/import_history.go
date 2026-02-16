package httpapi

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	defaultImportHistoryLimit = 50
	maxImportHistoryLimit     = 200
)

type importHistoryItem struct {
	ID                string    `json:"id"`
	Source            string    `json:"source"`
	FileName          string    `json:"fileName"`
	Status            string    `json:"status"`
	Size              int64     `json:"size"`
	SubscriptionCount int       `json:"subscriptionCount"`
	ReceivedAt        time.Time `json:"receivedAt"`
	StoredFiles       []string  `json:"storedFiles,omitempty"`
}

func (s *Server) handleImportHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	limit := defaultImportHistoryLimit
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err == nil && parsed > 0 {
			limit = parsed
		}
	}
	if limit > maxImportHistoryLimit {
		limit = maxImportHistoryLimit
	}

	items, err := loadImportHistory(filepath.Join(s.dataDir, "imports"), limit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load import history"})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"imports": items,
	})
}

func loadImportHistory(root string, limit int) ([]importHistoryItem, error) {
	entries := make([]importHistoryItem, 0)

	sourceDirs, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return entries, nil
		}
		return nil, err
	}

	for _, sourceDir := range sourceDirs {
		if !sourceDir.IsDir() {
			continue
		}
		source := sourceDir.Name()
		importRoot := filepath.Join(root, source)
		importDirs, err := os.ReadDir(importRoot)
		if err != nil {
			continue
		}

		for _, importDir := range importDirs {
			if !importDir.IsDir() {
				continue
			}
			importID := importDir.Name()
			importJSON := filepath.Join(importRoot, importID, "import.json")
			item, err := parseImportHistoryItem(importJSON, source, importID)
			if err != nil {
				continue
			}
			entries = append(entries, item)
		}
	}

	sort.Slice(entries, func(i, j int) bool {
		if entries[i].ReceivedAt.Equal(entries[j].ReceivedAt) {
			return entries[i].ID > entries[j].ID
		}
		return entries[i].ReceivedAt.After(entries[j].ReceivedAt)
	})

	if limit > 0 && len(entries) > limit {
		entries = entries[:limit]
	}

	return entries, nil
}

func parseImportHistoryItem(path, fallbackSource, fallbackID string) (importHistoryItem, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return importHistoryItem{}, err
	}

	type payload struct {
		ID                string    `json:"id"`
		Source            string    `json:"source"`
		FileName          string    `json:"fileName"`
		Status            string    `json:"status"`
		Size              int64     `json:"size"`
		SubscriptionCount int       `json:"subscriptionCount"`
		ReceivedAt        time.Time `json:"receivedAt"`
		StoredFiles       []string  `json:"storedFiles"`
	}

	var parsed payload
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return importHistoryItem{}, err
	}

	item := importHistoryItem{
		ID:                parsed.ID,
		Source:            parsed.Source,
		FileName:          parsed.FileName,
		Status:            parsed.Status,
		Size:              parsed.Size,
		SubscriptionCount: parsed.SubscriptionCount,
		ReceivedAt:        parsed.ReceivedAt,
		StoredFiles:       parsed.StoredFiles,
	}

	if item.ID == "" {
		item.ID = fallbackID
	}
	if item.Source == "" {
		item.Source = fallbackSource
	}
	if item.Status == "" {
		item.Status = "imported"
	}
	if item.ReceivedAt.IsZero() {
		if stat, err := os.Stat(path); err == nil {
			item.ReceivedAt = stat.ModTime().UTC()
		}
	}

	return item, nil
}
