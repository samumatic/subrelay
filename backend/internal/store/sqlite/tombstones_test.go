package sqlite

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/samumatic/subrelay/backend/internal/model"
)

func TestTombstonesUpsertListRemove(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "subs.sqlite")
	s, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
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
	if len(got) != 2 || got[0].ChannelID != "uca" || got[0].Group != "" || got[1].Group != "music" || got[1].DeletedAt.IsZero() {
		t.Fatalf("unexpected tombstones: %+v", got)
	}

	// Survives reopening (schema init is idempotent).
	s2, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ = s2.ListTombstones(ctx); len(got) != 2 {
		t.Fatalf("after reopen: %+v", got)
	}
	if err := s2.RemoveTombstones(ctx, []model.Tombstone{{ChannelID: "uca", Group: "MUSIC"}}); err != nil {
		t.Fatal(err)
	}
	if got, _ = s2.ListTombstones(ctx); len(got) != 1 || got[0].Group != "" {
		t.Fatalf("after remove: %+v", got)
	}
}
