package store

import (
  "context"

  "github.com/samumatic/subrelay/backend/internal/model"
)

type Store interface {
  ListSubscriptions(ctx context.Context) ([]model.Subscription, error)
  SaveSubscriptions(ctx context.Context, subscriptions []model.Subscription) error
}
