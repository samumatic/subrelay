package httpapi

import (
	"context"
	"log"
	"strings"
	"time"

	"github.com/samumatic/subrelay/backend/internal/model"
	"github.com/samumatic/subrelay/backend/internal/store"
)

// Tombstones make local deletions stick. Without them the next additive
// connector pull (TubeShelf/Invidious) would re-add a deleted channel or put
// a channel back into a group it was removed from. A tombstone is recorded
// when the user removes something, cleared when the user explicitly adds it
// back (manual create, file import, group add, restore, replace pull), and
// consulted by additive pulls. Callers hold s.subsMu.

// tombstoneSet is the in-memory lookup used by the additive merges.
type tombstoneSet struct {
	channels map[string]bool
	groups   map[string]map[string]bool // channel key -> lower-cased group
}

func newTombstoneSet(list []model.Tombstone) tombstoneSet {
	set := tombstoneSet{channels: map[string]bool{}, groups: map[string]map[string]bool{}}
	for _, t := range list {
		channel := strings.ToLower(strings.TrimSpace(t.ChannelID))
		group := strings.ToLower(strings.TrimSpace(t.Group))
		if channel == "" {
			continue
		}
		if group == "" {
			set.channels[channel] = true
			continue
		}
		if set.groups[channel] == nil {
			set.groups[channel] = map[string]bool{}
		}
		set.groups[channel][group] = true
	}
	return set
}

func (t tombstoneSet) channelDeleted(key string) bool {
	return t.channels[key]
}

// filterGroups drops groups the user removed this channel from.
func (t tombstoneSet) filterGroups(key string, groups []string) []string {
	blocked := t.groups[key]
	if len(blocked) == 0 || len(groups) == 0 {
		return groups
	}
	out := make([]string, 0, len(groups))
	for _, name := range groups {
		if !blocked[strings.ToLower(name)] {
			out = append(out, name)
		}
	}
	return out
}

// filterSubscriptions drops deleted channels and tombstoned groups from an
// incoming additive payload, returning how many channels were dropped.
func (t tombstoneSet) filterSubscriptions(subs []model.Subscription) ([]model.Subscription, int) {
	out := make([]model.Subscription, 0, len(subs))
	skipped := 0
	for _, sub := range subs {
		key := subscriptionKey(sub)
		if key != "" && t.channelDeleted(key) {
			skipped++
			continue
		}
		sub.Groups = t.filterGroups(key, sub.Groups)
		out = append(out, sub)
	}
	return out, skipped
}

func loadTombstoneSet(ctx context.Context, st store.Store) (tombstoneSet, error) {
	list, err := st.ListTombstones(ctx)
	if err != nil {
		return tombstoneSet{}, err
	}
	return newTombstoneSet(list), nil
}

// recordTombstoneChanges syncs tombstones with a user edit from before to
// after: a channel that disappeared, or a group a channel left, is
// tombstoned; everything now present has its tombstones cleared. Failures
// are logged, not returned: the edit itself already saved.
func recordTombstoneChanges(ctx context.Context, st store.Store, before, after []model.Subscription) {
	now := time.Now().UTC()
	afterByKey := make(map[string]model.Subscription, len(after))
	for _, sub := range after {
		if key := subscriptionKey(sub); key != "" {
			afterByKey[key] = sub
		}
	}

	var add []model.Tombstone
	for _, sub := range before {
		key := subscriptionKey(sub)
		if key == "" {
			continue
		}
		next, still := afterByKey[key]
		if !still {
			add = append(add, model.Tombstone{ChannelID: key, DeletedAt: now})
			continue
		}
		for _, name := range normalizeGroups(sub.Groups) {
			if !hasGroup(next.Groups, name) {
				add = append(add, model.Tombstone{ChannelID: key, Group: strings.ToLower(name), DeletedAt: now})
			}
		}
	}

	if len(add) > 0 {
		if err := st.AddTombstones(ctx, add); err != nil {
			log.Printf("[tombstones] failed to record deletions: %v", err)
		}
	}
	clearTombstonesFor(ctx, st, after)
}

// clearTombstonesFor removes the channel tombstone and the tombstones for
// every group the given subscriptions carry (an explicit user re-add).
func clearTombstonesFor(ctx context.Context, st store.Store, subs []model.Subscription) {
	if len(subs) == 0 {
		return
	}
	existing, err := st.ListTombstones(ctx)
	if err != nil {
		log.Printf("[tombstones] failed to load tombstones: %v", err)
		return
	}
	if len(existing) == 0 {
		return
	}
	set := newTombstoneSet(existing)
	var clear []model.Tombstone
	for _, sub := range subs {
		key := subscriptionKey(sub)
		if key == "" {
			continue
		}
		if set.channels[key] {
			clear = append(clear, model.Tombstone{ChannelID: key})
		}
		for _, name := range normalizeGroups(sub.Groups) {
			if set.groups[key][strings.ToLower(name)] {
				clear = append(clear, model.Tombstone{ChannelID: key, Group: strings.ToLower(name)})
			}
		}
	}
	if len(clear) == 0 {
		return
	}
	if err := st.RemoveTombstones(ctx, clear); err != nil {
		log.Printf("[tombstones] failed to clear tombstones: %v", err)
	}
}
