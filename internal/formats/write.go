package formats

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"hash/fnv"
	"slices"
	"strings"
)

// Output is a finished file.
type Output struct {
	Name string
	Type string
	Body []byte
}

func channelURL(id string) string { return "https://www.youtube.com/channel/" + id }
func feedURL(id string) string {
	return "https://www.youtube.com/feeds/videos.xml?channel_id=" + id
}

func name(it Item) string {
	if it.Title == "" {
		return it.ID
	}
	return it.Title
}

func groupNames(items []Item) []string {
	var out []string
	for _, it := range items {
		for _, g := range it.Groups {
			if !fold(out, g) {
				out = append(out, g)
			}
		}
	}
	slices.SortFunc(out, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	return out
}

// Write makes a file in the given format: newpipe, freetube, opml, csv or json.
func Write(format string, items []Item) (Output, error) {
	switch format {
	case "newpipe":
		return newPipe(items)
	case "freetube":
		return freeTube(items)
	case "opml":
		return OPML(items)
	case "csv":
		var b bytes.Buffer
		w := csv.NewWriter(&b)
		w.Write([]string{"Channel Id", "Channel Url", "Channel Title"})
		for _, it := range items {
			w.Write([]string{it.ID, channelURL(it.ID), name(it)})
		}
		w.Flush()
		return Output{"subscriptions.csv", "text/csv; charset=utf-8", b.Bytes()}, w.Error()
	case "json":
		type entry struct {
			ChannelID string   `json:"channelId"`
			Title     string   `json:"title"`
			Groups    []string `json:"groups,omitempty"`
		}
		list := make([]entry, 0, len(items))
		for _, it := range items {
			list = append(list, entry{it.ID, name(it), it.Groups})
		}
		body, err := json.MarshalIndent(map[string]any{"subscriptions": list}, "", "  ")
		return Output{"subrelay.json", "application/json", body}, err
	}
	return Output{}, fmt.Errorf("unknown format %q", format)
}

// newPipe writes what NewPipe and its forks read under Import from › Previous export.
func newPipe(items []Item) (Output, error) {
	type entry struct {
		ServiceID int    `json:"service_id"`
		URL       string `json:"url"`
		Name      string `json:"name"`
	}
	list := make([]entry, 0, len(items))
	for _, it := range items {
		list = append(list, entry{0, channelURL(it.ID), name(it)})
	}
	body, err := json.Marshal(struct {
		AppVersion    string  `json:"app_version"`
		AppVersionInt int     `json:"app_version_int"`
		Subscriptions []entry `json:"subscriptions"`
	}{"0.27.0", 997, list})
	return Output{"newpipe_subscriptions.json", "application/json", body}, err
}

var profileColors = []string{"#D32F2F", "#C2185B", "#7B1FA2", "#512DA8", "#303F9F", "#1976D2",
	"#0288D1", "#00796B", "#388E3C", "#689F38", "#F57C00", "#E64A19", "#5D4037", "#455A64"}

// freeTube writes FreeTube's own export: one JSON line per profile, groups as profiles.
func freeTube(items []Item) (Output, error) {
	type channel struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		Thumbnail string `json:"thumbnail"`
	}
	type profile struct {
		Name          string    `json:"name"`
		BgColor       string    `json:"bgColor"`
		TextColor     string    `json:"textColor"`
		Subscriptions []channel `json:"subscriptions"`
		ID            string    `json:"_id"`
	}
	all := profile{Name: "All Channels", BgColor: "#000000", TextColor: "#FFFFFF", ID: "allChannels", Subscriptions: []channel{}}
	for _, it := range items {
		all.Subscriptions = append(all.Subscriptions, channel{it.ID, name(it), ""})
	}
	profiles := []profile{all}
	for _, g := range groupNames(items) {
		h := fnv.New32a()
		h.Write([]byte(strings.ToLower(g)))
		p := profile{Name: g, BgColor: profileColors[h.Sum32()%uint32(len(profileColors))], TextColor: "#FFFFFF",
			ID: fmt.Sprintf("subrelay-%08x", h.Sum32())}
		for _, it := range items {
			if fold(it.Groups, g) {
				p.Subscriptions = append(p.Subscriptions, channel{it.ID, name(it), ""})
			}
		}
		profiles = append(profiles, p)
	}
	var b bytes.Buffer
	for _, p := range profiles {
		line, err := json.Marshal(p)
		if err != nil {
			return Output{}, err
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	return Output{"freetube-subscriptions.db", "application/x-ndjson", b.Bytes()}, nil
}

// OPML writes channels without a group at the top and one folder per group.
func OPML(items []Item) (Output, error) {
	feed := func(it Item) outline {
		return outline{Text: name(it), Title: name(it), Type: "rss", XMLURL: feedURL(it.ID), HTMLURL: channelURL(it.ID)}
	}
	doc := opmlDoc{Version: "2.0", Title: "SubRelay"}
	for _, it := range items {
		if len(it.Groups) == 0 {
			doc.Body = append(doc.Body, feed(it))
		}
	}
	for _, g := range groupNames(items) {
		folder := outline{Text: g, Title: g}
		for _, it := range items {
			if fold(it.Groups, g) {
				folder.Children = append(folder.Children, feed(it))
			}
		}
		doc.Body = append(doc.Body, folder)
	}
	body, err := xml.MarshalIndent(doc, "", "  ")
	return Output{"subrelay.opml", "text/x-opml; charset=utf-8", append([]byte(xml.Header), body...)}, err
}
