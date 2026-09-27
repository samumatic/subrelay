package memory

import (
	"context"
	"errors"
	"sort"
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
	watched       map[string]model.WatchedVideo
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

	return cloneSubscriptions(s.subscriptions), nil
}

func (s *Store) SaveSubscriptions(_ context.Context, subscriptions []model.Subscription) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.subscriptions = cloneSubscriptions(subscriptions)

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
	for i := range out {
		if out[i].Groups != nil {
			out[i].Groups = append([]string(nil), out[i].Groups...)
		}
	}
	return out
}

func (s *Store) ListWatchedVideos(_ context.Context) ([]model.WatchedVideo, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]model.WatchedVideo, 0, len(s.watched))
	for _, video := range s.watched {
		out = append(out, video)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].WatchedAt.Equal(out[j].WatchedAt) {
			return out[i].WatchedAt.After(out[j].WatchedAt)
		}
		return out[i].VideoID < out[j].VideoID
	})
	return out, nil
}

func (s *Store) MergeWatchedVideos(_ context.Context, videos []model.WatchedVideo) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.watched == nil {
		s.watched = make(map[string]model.WatchedVideo)
	}
	added := 0
	for _, video := range videos {
		existing, ok := s.watched[video.VideoID]
		if !ok {
			s.watched[video.VideoID] = video
			added++
			continue
		}
		if !video.WatchedAt.IsZero() && (existing.WatchedAt.IsZero() || video.WatchedAt.Before(existing.WatchedAt)) {
			existing.WatchedAt = video.WatchedAt
		}
		if existing.Title == "" {
			existing.Title = video.Title
		}
		if existing.ChannelID == "" {
			existing.ChannelID = video.ChannelID
		}
		s.watched[video.VideoID] = existing
	}
	return added, nil
}
