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
	// ListWatchedVideoIDs returns every video marked watched, sorted.
	ListWatchedVideoIDs(ctx context.Context) ([]string, error)
	// AddWatchedVideoIDs marks videos watched and returns how many were new.
	// Watched state is a grow-only set: it's idempotent and never removes
	// anything, so repeating or overlapping syncs always converge.
	AddWatchedVideoIDs(ctx context.Context, videoIDs []string, source string) (int, error)
	// Tombstones remember deliberate local removals (a deleted channel, or a
	// channel removed from a group) so additive pulls don't re-add them.
	// Channel ids and group names are stored lower-cased.
	ListTombstones(ctx context.Context) ([]model.Tombstone, error)
	// AddTombstones upserts tombstones.
	AddTombstones(ctx context.Context, tombstones []model.Tombstone) error
	// RemoveTombstones deletes the tombstones matching each (channel, group).
	RemoveTombstones(ctx context.Context, tombstones []model.Tombstone) error
	LoadSettings(ctx context.Context) (model.AppSettings, error)
	SaveSettings(ctx context.Context, settings model.AppSettings) error
}
