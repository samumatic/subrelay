package httpapi

import (
	"bufio"
	"bytes"
	"encoding/json"
	"strings"
	"time"

	"github.com/samumatic/subrelay/backend/internal/model"
)

// Channel groups are SubRelay's portable version of TubeShelf lists,
// FreeTube profiles, NewPipe channel groups, and OPML folders. A channel can
// belong to any number of groups; a group exists as long as at least one
// channel is in it. Group names are the identity (compared case-insensitively).

const maxGroupNameLength = 64

// normalizeGroups trims, length-limits, and case-insensitively dedupes group
// names while keeping their first-seen order and spelling.
func normalizeGroups(groups []string) []string {
	if len(groups) == 0 {
		return nil
	}
	out := make([]string, 0, len(groups))
	seen := make(map[string]bool, len(groups))
	for _, raw := range groups {
		name := normalizeGroupName(raw)
		if name == "" {
			continue
		}
		key := strings.ToLower(name)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, name)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func normalizeGroupName(raw string) string {
	name := strings.Join(strings.Fields(raw), " ")
	if len([]rune(name)) > maxGroupNameLength {
		name = string([]rune(name)[:maxGroupNameLength])
	}
	return name
}

// unionGroups returns base plus any groups from extra that base lacks.
func unionGroups(base, extra []string) []string {
	if len(extra) == 0 {
		return normalizeGroups(base)
	}
	combined := make([]string, 0, len(base)+len(extra))
	combined = append(combined, base...)
	combined = append(combined, extra...)
	return normalizeGroups(combined)
}

func groupsEqual(a, b []string) bool {
	a = normalizeGroups(a)
	b = normalizeGroups(b)
	if len(a) != len(b) {
		return false
	}
	set := make(map[string]bool, len(a))
	for _, name := range a {
		set[strings.ToLower(name)] = true
	}
	for _, name := range b {
		if !set[strings.ToLower(name)] {
			return false
		}
	}
	return true
}

func hasGroup(groups []string, name string) bool {
	for _, existing := range groups {
		if strings.EqualFold(existing, name) {
			return true
		}
	}
	return false
}

func anySubscriptionHasGroups(subs []model.Subscription) bool {
	for _, sub := range subs {
		if len(sub.Groups) > 0 {
			return true
		}
	}
	return false
}

// carryOverGroups keeps the existing group assignments for channels that
// survive a replace from a source that doesn't know about groups at all
// (YouTube, Invidious, plain lists). Without this, a "replace" sync from any
// of those would silently wipe the user's organization.
func carryOverGroups(existing, next []model.Subscription) []model.Subscription {
	if anySubscriptionHasGroups(next) {
		return next
	}
	byKey := make(map[string][]string, len(existing))
	for _, sub := range existing {
		if key := subscriptionKey(sub); key != "" && len(sub.Groups) > 0 {
			byKey[key] = sub.Groups
		}
	}
	if len(byKey) == 0 {
		return next
	}
	out := make([]model.Subscription, len(next))
	copy(out, next)
	for i := range out {
		if groups, ok := byKey[subscriptionKey(out[i])]; ok {
			out[i].Groups = append([]string(nil), groups...)
		}
	}
	return out
}

type groupSummary struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// summarizeGroups lists every group with its channel count, in first-seen
// order across the (most-recently-updated-first) subscription list.
func summarizeGroups(subs []model.Subscription) []groupSummary {
	out := make([]groupSummary, 0)
	index := make(map[string]int)
	for _, sub := range subs {
		for _, name := range normalizeGroups(sub.Groups) {
			key := strings.ToLower(name)
			if idx, ok := index[key]; ok {
				out[idx].Count++
				continue
			}
			index[key] = len(out)
			out = append(out, groupSummary{Name: name, Count: 1})
		}
	}
	return out
}

// groupedSubscriptionBuilder collects channels from exports that list the
// same channel once per group (TubeShelf lists, FreeTube profiles), folding
// repeats into one subscription carrying every group it appeared in.
type groupedSubscriptionBuilder struct {
	source string
	now    time.Time
	order  []string
	byKey  map[string]*model.Subscription
}

func newGroupedSubscriptionBuilder(source string) *groupedSubscriptionBuilder {
	return &groupedSubscriptionBuilder{
		source: source,
		now:    time.Now().UTC(),
		byKey:  make(map[string]*model.Subscription),
	}
}

func (b *groupedSubscriptionBuilder) add(channelID, title, group string) {
	channelID = normalizeAutoChannelID(channelID)
	if channelID == "" {
		return
	}
	key := strings.ToLower(channelID)
	title = strings.TrimSpace(title)

	sub, ok := b.byKey[key]
	if !ok {
		if title == "" {
			title = channelID
		}
		sub = &model.Subscription{
			ID:        newSubscriptionID(),
			Title:     title,
			ChannelID: channelID,
			Source:    b.source,
			UpdatedAt: b.now,
		}
		b.byKey[key] = sub
		b.order = append(b.order, key)
	} else if (sub.Title == "" || sub.Title == sub.ChannelID) && title != "" {
		sub.Title = title
	}
	if group != "" {
		sub.Groups = unionGroups(sub.Groups, []string{group})
	}
}

func (b *groupedSubscriptionBuilder) result() []model.Subscription {
	out := make([]model.Subscription, 0, len(b.order))
	for _, key := range b.order {
		out = append(out, *b.byKey[key])
	}
	return out
}

// parseTubeShelfListsPayload recognizes TubeShelf's list-aware shape
// (GET /api/subscription-lists): {"lists":[{"id","name","subscriptions":[...]}],
// "defaultListId": "..."}. The catch-all default list maps to "no group" so it
// round-trips as TubeShelf's default list rather than a group named "Default".
func parseTubeShelfListsPayload(raw any) ([]model.Subscription, bool) {
	root, ok := raw.(map[string]any)
	if !ok {
		return nil, false
	}
	lists, ok := root["lists"].([]any)
	if !ok || len(lists) == 0 {
		return nil, false
	}
	defaultListID := strings.TrimSpace(firstNonEmptyString(root["defaultListId"]))

	builder := newGroupedSubscriptionBuilder("tubeshelf")
	recognized := false
	for _, entry := range lists {
		list, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		items, ok := list["subscriptions"].([]any)
		if !ok {
			continue
		}
		recognized = true

		listID := strings.TrimSpace(firstNonEmptyString(list["id"]))
		group := normalizeGroupName(firstNonEmptyString(list["name"]))
		if (defaultListID != "" && listID == defaultListID) ||
			strings.HasPrefix(listID, "default") ||
			strings.EqualFold(group, "default") {
			group = ""
		}

		for _, item := range items {
			switch value := item.(type) {
			case string:
				builder.add(value, "", group)
			case map[string]any:
				builder.add(
					firstNonEmptyString(value["channelId"], value["channel_id"], value["url"], value["id"]),
					firstNonEmptyString(value["title"], value["name"]),
					group,
				)
			}
		}
	}
	if !recognized {
		return nil, false
	}
	return builder.result(), true
}

const freeTubeAllChannelsProfileID = "allChannels"

// parseFreeTubeProfiles recognizes FreeTube's native subscription/profile
// export: newline-delimited JSON (a ".db" file), one profile per line -
// {"name","bgColor","textColor","subscriptions":[{"id","name","thumbnail"}],"_id"}.
// A JSON array of the same objects is accepted too. The built-in
// "All Channels" profile maps to "no group"; every other profile is a group.
func parseFreeTubeProfiles(payload []byte) ([]model.Subscription, bool) {
	profiles := make([]map[string]any, 0)

	trimmed := bytes.TrimSpace(trimUTF8BOM(payload))
	if len(trimmed) == 0 {
		return nil, false
	}
	if trimmed[0] == '[' {
		var arr []any
		if err := json.Unmarshal(trimmed, &arr); err != nil {
			return nil, false
		}
		for _, item := range arr {
			if profile, ok := item.(map[string]any); ok {
				profiles = append(profiles, profile)
			}
		}
	} else {
		scanner := bufio.NewScanner(bytes.NewReader(trimmed))
		scanner.Buffer(make([]byte, 0, 64*1024), maxSyncAPIPayloadSize)
		for scanner.Scan() {
			line := bytes.TrimSpace(scanner.Bytes())
			if len(line) == 0 {
				continue
			}
			var profile map[string]any
			if err := json.Unmarshal(line, &profile); err != nil {
				return nil, false
			}
			profiles = append(profiles, profile)
		}
		if scanner.Err() != nil {
			return nil, false
		}
	}

	if len(profiles) == 0 {
		return nil, false
	}
	for _, profile := range profiles {
		if !looksLikeFreeTubeProfile(profile) {
			return nil, false
		}
	}

	builder := newGroupedSubscriptionBuilder("freetube")
	// All Channels first so channel order follows the user's main list.
	for pass := 0; pass < 2; pass++ {
		for _, profile := range profiles {
			isAll := strings.TrimSpace(firstNonEmptyString(profile["_id"])) == freeTubeAllChannelsProfileID
			if (pass == 0) != isAll {
				continue
			}
			group := ""
			if !isAll {
				group = normalizeGroupName(firstNonEmptyString(profile["name"]))
			}
			items, _ := profile["subscriptions"].([]any)
			for _, item := range items {
				entry, ok := item.(map[string]any)
				if !ok {
					continue
				}
				builder.add(
					firstNonEmptyString(entry["id"], entry["channelId"]),
					firstNonEmptyString(entry["name"], entry["title"]),
					group,
				)
			}
		}
	}
	return builder.result(), true
}

func looksLikeFreeTubeProfile(profile map[string]any) bool {
	if profile == nil {
		return false
	}
	if _, ok := profile["subscriptions"].([]any); !ok {
		return false
	}
	if _, ok := profile["name"].(string); !ok {
		return false
	}
	_, hasID := profile["_id"]
	_, hasBg := profile["bgColor"]
	return hasID || hasBg
}

// parseGroupedExport tries every group-aware export shape. It runs before the
// generic JSON parsers, which would otherwise flatten the groups away.
func parseGroupedExport(payload []byte) ([]model.Subscription, string, bool) {
	if subs, ok := parseFreeTubeProfiles(payload); ok {
		return subs, "freetube", true
	}
	var raw any
	if err := json.Unmarshal(bytes.TrimSpace(trimUTF8BOM(payload)), &raw); err != nil {
		return nil, "", false
	}
	if subs, ok := parseTubeShelfListsPayload(raw); ok {
		return subs, "tubeshelf", true
	}
	return nil, "", false
}

// groupsFromJSONValue reads a "groups" (or TubeShelf-style "tags") field from
// a generic JSON subscription item.
func groupsFromJSONValue(item map[string]any) []string {
	for _, key := range []string{"groups", "tags"} {
		values, ok := item[key].([]any)
		if !ok {
			continue
		}
		out := make([]string, 0, len(values))
		for _, value := range values {
			if text, ok := value.(string); ok {
				out = append(out, text)
			}
		}
		return normalizeGroups(out)
	}
	return nil
}
