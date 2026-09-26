package httpapi

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"hash/fnv"
	"net/http"
	"net/url"
	"strings"

	"github.com/samumatic/subrelay/backend/internal/model"
)

// Readable on FreeTube's white profile text; picked per group by name hash so
// a group keeps its color across exports.
var freeTubeProfileColors = []string{
	"#D32F2F", "#C2185B", "#7B1FA2", "#512DA8", "#303F9F", "#1976D2",
	"#0288D1", "#00796B", "#388E3C", "#689F38", "#F57C00", "#E64A19",
	"#5D4037", "#455A64",
}

type freeTubeProfileChannel struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Thumbnail string `json:"thumbnail"`
}

type freeTubeProfile struct {
	Name          string                   `json:"name"`
	BgColor       string                   `json:"bgColor"`
	TextColor     string                   `json:"textColor"`
	Subscriptions []freeTubeProfileChannel `json:"subscriptions"`
	ID            string                   `json:"_id"`
}

// filterSubscriptionsByGroup keeps only channels in group (case-insensitive).
// An empty group returns everything.
func filterSubscriptionsByGroup(subs []model.Subscription, group string) []model.Subscription {
	group = normalizeGroupName(group)
	if group == "" {
		return subs
	}
	out := make([]model.Subscription, 0, len(subs))
	for _, sub := range subs {
		if hasGroup(sub.Groups, group) {
			out = append(out, sub)
		}
	}
	return out
}

// restrictToGroup returns copies of subs whose Groups contain only group
// (with the channel's own spelling of it). Callers filter to members first.
func restrictToGroup(subs []model.Subscription, group string) []model.Subscription {
	out := make([]model.Subscription, len(subs))
	for i, sub := range subs {
		sub.Groups = nil
		for _, name := range subs[i].Groups {
			if strings.EqualFold(name, group) {
				sub.Groups = []string{name}
				break
			}
		}
		out[i] = sub
	}
	return out
}

// buildFreeTubeProfilesExport renders FreeTube's native subscriptions/profiles
// file: newline-delimited JSON with the built-in "All Channels" profile plus
// one profile per SubRelay group. FreeTube's "Import Subscriptions" accepts
// this .db file and recreates the profiles, merging into same-named ones.
func buildFreeTubeProfilesExport(subs []model.Subscription) ([]byte, error) {
	toChannel := func(sub model.Subscription) freeTubeProfileChannel {
		title := strings.TrimSpace(sub.Title)
		if title == "" {
			title = sub.ChannelID
		}
		return freeTubeProfileChannel{ID: sub.ChannelID, Name: title, Thumbnail: ""}
	}

	all := freeTubeProfile{
		Name:          "All Channels",
		BgColor:       "#000000",
		TextColor:     "#FFFFFF",
		Subscriptions: make([]freeTubeProfileChannel, 0, len(subs)),
		ID:            freeTubeAllChannelsProfileID,
	}
	for _, sub := range subs {
		if strings.TrimSpace(sub.ChannelID) == "" {
			continue
		}
		all.Subscriptions = append(all.Subscriptions, toChannel(sub))
	}

	profiles := []freeTubeProfile{all}
	for _, group := range summarizeGroups(subs) {
		profile := freeTubeProfile{
			Name:          group.Name,
			BgColor:       freeTubeColorFor(group.Name),
			TextColor:     "#FFFFFF",
			Subscriptions: make([]freeTubeProfileChannel, 0, group.Count),
			ID:            "subrelay-" + groupSlug(group.Name),
		}
		for _, sub := range subs {
			if strings.TrimSpace(sub.ChannelID) != "" && hasGroup(sub.Groups, group.Name) {
				profile.Subscriptions = append(profile.Subscriptions, toChannel(sub))
			}
		}
		profiles = append(profiles, profile)
	}

	var buf bytes.Buffer
	for _, profile := range profiles {
		line, err := json.Marshal(profile)
		if err != nil {
			return nil, err
		}
		buf.Write(line)
		buf.WriteByte('\n')
	}
	return buf.Bytes(), nil
}

func freeTubeColorFor(name string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(strings.ToLower(name)))
	return freeTubeProfileColors[int(h.Sum32()%uint32(len(freeTubeProfileColors)))]
}

func groupSlug(name string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(name) {
		isAlnum := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		if isAlnum {
			b.WriteRune(r)
			lastDash = false
		} else if !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
	}
	slug := strings.TrimSuffix(b.String(), "-")
	if slug == "" {
		h := fnv.New32a()
		_, _ = h.Write([]byte(name))
		slug = fmt.Sprintf("group-%08x", h.Sum32())
	}
	return slug
}

type opmlExportOutline struct {
	XMLName  xml.Name            `xml:"outline"`
	Text     string              `xml:"text,attr"`
	Title    string              `xml:"title,attr"`
	Type     string              `xml:"type,attr,omitempty"`
	XMLURL   string              `xml:"xmlUrl,attr,omitempty"`
	HTMLURL  string              `xml:"htmlUrl,attr,omitempty"`
	Outlines []opmlExportOutline `xml:"outline"`
}

type opmlExportDocument struct {
	XMLName xml.Name `xml:"opml"`
	Version string   `xml:"version,attr"`
	Head    struct {
		Title string `xml:"title"`
	} `xml:"head"`
	Body struct {
		Outlines []opmlExportOutline `xml:"outline"`
	} `xml:"body"`
}

// buildGroupedOPMLExport renders an OPML file where every group is a folder
// outline and ungrouped channels sit at the top level. A channel in several
// groups appears in each folder; SubRelay's own OPML import folds those back
// into one channel with all its groups.
func buildGroupedOPMLExport(subs []model.Subscription) ([]byte, error) {
	feed := func(sub model.Subscription) opmlExportOutline {
		title := strings.TrimSpace(sub.Title)
		if title == "" {
			title = sub.ChannelID
		}
		return opmlExportOutline{
			Text:    title,
			Title:   title,
			Type:    "rss",
			XMLURL:  "https://www.youtube.com/feeds/videos.xml?channel_id=" + url.QueryEscape(sub.ChannelID),
			HTMLURL: "https://www.youtube.com/channel/" + url.PathEscape(sub.ChannelID),
		}
	}

	var doc opmlExportDocument
	doc.Version = "2.0"
	doc.Head.Title = "SubRelay Subscriptions"

	for _, group := range summarizeGroups(subs) {
		folder := opmlExportOutline{Text: group.Name, Title: group.Name}
		for _, sub := range subs {
			if strings.TrimSpace(sub.ChannelID) != "" && hasGroup(sub.Groups, group.Name) {
				folder.Outlines = append(folder.Outlines, feed(sub))
			}
		}
		doc.Body.Outlines = append(doc.Body.Outlines, folder)
	}
	for _, sub := range subs {
		if strings.TrimSpace(sub.ChannelID) != "" && len(normalizeGroups(sub.Groups)) == 0 {
			doc.Body.Outlines = append(doc.Body.Outlines, feed(sub))
		}
	}

	body, err := xml.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append([]byte(xml.Header), append(body, '\n')...), nil
}

func writeDownload(w http.ResponseWriter, contentType, fileName string, body []byte) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", fileName))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}
