package memory

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/samumatic/subrelay/backend/internal/model"
)

// maxSubscriptionVersions is how many history snapshots SaveSubscriptions keeps.
const maxSubscriptionVersions = 200

type Store struct {
	mu            sync.RWMutex
	subscriptions []model.Subscription
	versions      []model.SubscriptionVersion
	nextVersionID int64
	settings      model.AppSettings
	watched       map[string]struct{}
	tombstones    map[[2]string]time.Time
}

func tombstoneKey(t model.Tombstone) [2]string {
	return [2]string{strings.ToLower(strings.TrimSpace(t.ChannelID)), strings.ToLower(strings.TrimSpace(t.Group))}
}

func (s *Store) ListTombstones(_ context.Context) ([]model.Tombstone, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]model.Tombstone, 0, len(s.tombstones))
	for key, at := range s.tombstones {
		out = append(out, model.Tombstone{ChannelID: key[0], Group: key[1], DeletedAt: at})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ChannelID != out[j].ChannelID {
			return out[i].ChannelID < out[j].ChannelID
		}
		return out[i].Group < out[j].Group
	})
	return out, nil
}

func (s *Store) AddTombstones(_ context.Context, tombstones []model.Tombstone) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.tombstones == nil {
		s.tombstones = make(map[[2]string]time.Time)
	}
	for _, t := range tombstones {
		key := tombstoneKey(t)
		if key[0] == "" {
			continue
		}
		at := t.DeletedAt
		if at.IsZero() {
			at = time.Now().UTC()
		}
		s.tombstones[key] = at
	}
	return nil
}

func (s *Store) RemoveTombstones(_ context.Context, tombstones []model.Tombstone) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, t := range tombstones {
		delete(s.tombstones, tombstoneKey(t))
	}
	return nil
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

	out := cloneSubscriptions(s.subscriptions)
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	return out, nil
}

func (s *Store) SaveSubscriptions(_ context.Context, subscriptions []model.Subscription) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	cloned := cloneSubscriptions(subscriptions)
	now := time.Now().UTC()
	seen := make(map[string]struct{}, len(cloned))
	for i := range cloned {
		if _, dup := seen[cloned[i].ChannelID]; dup {
			return fmt.Errorf("duplicate channel_id %q", cloned[i].ChannelID)
		}
		seen[cloned[i].ChannelID] = struct{}{}
		if cloned[i].UpdatedAt.IsZero() {
			cloned[i].UpdatedAt = now
		}
	}
	s.subscriptions = cloned

	version := model.SubscriptionVersion{
		SubscriptionVersionSummary: model.SubscriptionVersionSummary{
			ID:                s.nextVersionID,
			CreatedAt:         time.Now().UTC(),
			SubscriptionCount: len(cloned),
		},
		Subscriptions: cloneSubscriptions(cloned),
	}
	s.nextVersionID++
	s.versions = append(s.versions, version)
	if len(s.versions) > maxSubscriptionVersions {
		s.versions = append([]model.SubscriptionVersion(nil), s.versions[len(s.versions)-maxSubscriptionVersions:]...)
	}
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

func (s *Store) ListWatchedVideoIDs(_ context.Context) ([]string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]string, 0, len(s.watched))
	for id := range s.watched {
		out = append(out, id)
	}
	sort.Strings(out)
	return out, nil
}

func (s *Store) AddWatchedVideoIDs(_ context.Context, videoIDs []string, _ string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.watched == nil {
		s.watched = make(map[string]struct{})
	}
	added := 0
	for _, id := range videoIDs {
		if _, ok := s.watched[id]; ok {
			continue
		}
		s.watched[id] = struct{}{}
		added++
	}
	return added, nil
}
