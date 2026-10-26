package memory

import (
	"context"
	"testing"

	"github.com/samumatic/subrelay/backend/internal/model"
)

func TestSaveSubscriptionsPrunesVersions(t *testing.T) {
	ctx := context.Background()
	s := New()
	for i := 0; i < maxSubscriptionVersions+25; i++ {
		if err := s.SaveSubscriptions(ctx, []model.Subscription{{ID: "a", ChannelID: "UC1"}}); err != nil {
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
	if versions[0].ID != s.nextVersionID-1 {
		t.Errorf("newest version should be kept first, got %d", versions[0].ID)
	}
}
