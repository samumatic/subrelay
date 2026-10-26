package memory

import (
	"context"
	"testing"

	"github.com/samumatic/subrelay/backend/internal/model"
)

func TestTombstonesUpsertListRemove(t *testing.T) {
	ctx := context.Background()
	s := New()
	if err := s.AddTombstones(ctx, []model.Tombstone{
		{ChannelID: "UCA", Group: ""},
		{ChannelID: "UCA", Group: "Music"},
		{ChannelID: "UCA", Group: "music"}, // same key, case-insensitive
	}); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListTombstones(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ChannelID != "uca" || got[0].Group != "" || got[1].Group != "music" {
		t.Fatalf("unexpected tombstones: %+v", got)
	}
	if err := s.RemoveTombstones(ctx, []model.Tombstone{{ChannelID: "uca", Group: "MUSIC"}}); err != nil {
		t.Fatal(err)
	}
	got, _ = s.ListTombstones(ctx)
	if len(got) != 1 || got[0].Group != "" {
		t.Fatalf("after remove: %+v", got)
	}
}
