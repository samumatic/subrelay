package sqlite

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/samumatic/subrelay/backend/internal/model"
)

func TestSaveSubscriptionsPrunesVersions(t *testing.T) {
	ctx := context.Background()
	s, err := New(filepath.Join(t.TempDir(), "subs.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < maxSubscriptionVersions+25; i++ {
		if err := s.SaveSubscriptions(ctx, []model.Subscription{{ID: "a", ChannelID: "UC1", Title: "t"}}); err != nil {
			t.Fatal(err)
		}
	}
	versions, err := s.ListSubscriptionVersions(ctx, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if len(versions) != maxSubscriptionVersions {
		t.Fatalf("kept %d versions, want %d", len(versions), maxSubscriptionVersions)
	}
	if _, err := s.GetSubscriptionVersion(ctx, versions[0].ID); err != nil {
		t.Errorf("newest version missing: %v", err)
	}
}
