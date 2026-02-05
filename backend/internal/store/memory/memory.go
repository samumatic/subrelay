package memory

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/samumatic/subrelay/backend/internal/model"
)

type Store struct {
	mu            sync.RWMutex
	subscriptions []model.Subscription
	versions      []model.SubscriptionVersion
	nextVersionID int64
	settings      model.AppSettings
}

func New() *Store {
	now := time.Now().UTC()
	return &Store{
		subscriptions: []model.Subscription{},
		versions: []model.SubscriptionVersion{
			{
				SubscriptionVersionSummary: model.SubscriptionVersionSummary{
					ID:                1,
					CreatedAt:         now,
					SubscriptionCount: 0,
				},
				Subscriptions: []model.Subscription{},
			},
		},
		nextVersionID: 2,
		settings: model.AppSettings{
			Timezone:                  "UTC",
			SyncIntervalMinutes:       30,
			ImportRetentionDays:       30,
			EnableUserRegistration:    false,
			DisableEmailPasswordLogin: false,
			EnableCompanionUploads:    true,
			EnableInvidiousSync:       true,
			EnableTubeShelfSync:       true,
			EnableYouTubeImport:       true,
			OidcProviderId:            "oidc",
			OidcProviderName:          "OIDC",
			OidcScopes:                "openid email profile",
			OidcPkce:                  true,
		},
	}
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

	version := model.SubscriptionVersion{
		SubscriptionVersionSummary: model.SubscriptionVersionSummary{
			ID:                s.nextVersionID,
			CreatedAt:         time.Now().UTC(),
			SubscriptionCount: len(subscriptions),
		},
		Subscriptions: cloneSubscriptions(subscriptions),
	}
	s.nextVersionID++
	s.versions = append(s.versions, version)
	return nil
}

func (s *Store) ListSubscriptionVersions(_ context.Context, limit int) ([]model.SubscriptionVersionSummary, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if limit <= 0 {
		limit = 100
	}

	out := make([]model.SubscriptionVersionSummary, 0, len(s.versions))
	for i := len(s.versions) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, s.versions[i].SubscriptionVersionSummary)
	}
	return out, nil
}

func (s *Store) GetSubscriptionVersion(_ context.Context, id int64) (model.SubscriptionVersion, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	for _, version := range s.versions {
		if version.ID != id {
			continue
		}
		return model.SubscriptionVersion{
			SubscriptionVersionSummary: version.SubscriptionVersionSummary,
			Subscriptions:              cloneSubscriptions(version.Subscriptions),
		}, nil
	}

	return model.SubscriptionVersion{}, errors.New("subscription version not found")
}

func (s *Store) LoadSettings(_ context.Context) (model.AppSettings, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.settings, nil
}

func (s *Store) SaveSettings(_ context.Context, settings model.AppSettings) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.settings = settings
	return nil
}

func cloneSubscriptions(in []model.Subscription) []model.Subscription {
	out := make([]model.Subscription, len(in))
	copy(out, in)
	return out
}
