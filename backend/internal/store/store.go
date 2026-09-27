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
	ListWatchedVideos(ctx context.Context) ([]model.WatchedVideo, error)
	// MergeWatchedVideos adds videos not yet recorded and returns how many
	// were new. For known videos it keeps the earliest watchedAt and fills in
	// a missing title/channel; it never removes anything.
	MergeWatchedVideos(ctx context.Context, videos []model.WatchedVideo) (int, error)
	LoadSettings(ctx context.Context) (model.AppSettings, error)
	SaveSettings(ctx context.Context, settings model.AppSettings) error
}
