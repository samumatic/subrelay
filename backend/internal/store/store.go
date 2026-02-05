package store

import (
	"context"

	"github.com/samumatic/subrelay/backend/internal/model"
)

type Store interface {
	ListSubscriptions(ctx context.Context) ([]model.Subscription, error)
	SaveSubscriptions(ctx context.Context, subscriptions []model.Subscription) error
	ListSubscriptionVersions(ctx context.Context, limit int) ([]model.SubscriptionVersionSummary, error)
	GetSubscriptionVersion(ctx context.Context, id int64) (model.SubscriptionVersion, error)
	LoadSettings(ctx context.Context) (model.AppSettings, error)
	SaveSettings(ctx context.Context, settings model.AppSettings) error
}
