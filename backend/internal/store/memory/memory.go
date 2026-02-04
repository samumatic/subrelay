package memory

import (
  "context"
  "sync"

  "github.com/samumatic/subrelay/backend/internal/model"
)

type Store struct {
  mu            sync.RWMutex
  subscriptions []model.Subscription
}

func New() *Store {
  return &Store{subscriptions: []model.Subscription{}}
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
  return nil
}
