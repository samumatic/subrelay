package file

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"

	"github.com/samumatic/subrelay/backend/internal/model"
)

type Store struct {
	mu            sync.RWMutex
	path          string
	subscriptions []model.Subscription
}

func New(path string) *Store {
	store := &Store{
		path:          path,
		subscriptions: []model.Subscription{},
	}
	store.load()
	return store
}

func (s *Store) ListSubscriptions(_ context.Context) ([]model.Subscription, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	copyOut := make([]model.Subscription, len(s.subscriptions))
	copy(copyOut, s.subscriptions)
	return copyOut, nil
}

func (s *Store) SaveSubscriptions(_ context.Context, subscriptions []model.Subscription) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.subscriptions = make([]model.Subscription, len(subscriptions))
	copy(s.subscriptions, subscriptions)

	return s.persistLocked()
}

func (s *Store) load() {
	s.mu.Lock()
	defer s.mu.Unlock()

	data, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return
		}
		return
	}

	var payload struct {
		Subscriptions []model.Subscription `json:"subscriptions"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return
	}
	s.subscriptions = payload.Subscriptions
}

func (s *Store) persistLocked() error {
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	payload := struct {
		Subscriptions []model.Subscription `json:"subscriptions"`
	}{
		Subscriptions: s.subscriptions,
	}

	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}

	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}
