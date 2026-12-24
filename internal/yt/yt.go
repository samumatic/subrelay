// Package yt looks up channels on YouTube without an account or API key: the
// channel page turns handles, addresses and ids into a name and a picture.
package yt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	userAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 " +
		"(KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36"
	// Pre-answers the EU cookie wall so requests are not redirected to consent.youtube.com.
	consentCookie = "SOCS=CAISNQgDEitib3FfaWRlbnRpdHlmcm9udGVuZHVpc2VydmVyXzIwMjMwODI5LjA2X3AwGgJlbiAAKAA"
	maxBody       = 4 << 20
)

// ErrNotFound means YouTube answered 404: the channel or video is gone.
var ErrNotFound = errors.New("not found on YouTube")

// ErrNoChannel means the input is not an address that leads to a channel.
var ErrNoChannel = errors.New("not a YouTube channel")

// Client fetches from YouTube. BaseURL is overridable for tests.
type Client struct {
	HTTP    *http.Client
	BaseURL string
}

func New() *Client {
	return &Client{HTTP: &http.Client{Timeout: 15 * time.Second}, BaseURL: "https://www.youtube.com"}
}

func (c *Client) get(ctx context.Context, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept-Language", "en-US,en;q=0.8")
	req.Header.Set("Cookie", consentCookie)
	res, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return nil, ErrNotFound
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("YouTube answered %s", res.Status)
	}
	return io.ReadAll(io.LimitReader(res.Body, maxBody))
}

// Channel identifies a channel.
type Channel struct {
	ID        string
	Title     string
	Thumbnail string
}

var (
	reVideoID   = regexp.MustCompile(`^[\w-]{11}$`)
	reChannelID = regexp.MustCompile(`^UC[\w-]{22}$`)
	reCanonical = regexp.MustCompile(`<link rel="canonical" href="https://www\.youtube\.com/channel/(UC[\w-]{22})"`)
	reOGTitle   = regexp.MustCompile(`<meta property="og:title" content="([^"]*)"`)
	reOGImage   = regexp.MustCompile(`<meta property="og:image" content="([^"]*)"`)
)

// IsChannelID reports whether s looks like a channel id.
func IsChannelID(s string) bool { return reChannelID.MatchString(s) }

// IsVideoID reports whether s looks like a video id.
func IsVideoID(s string) bool { return reVideoID.MatchString(s) }

var reVanity = regexp.MustCompile(`^[A-Za-z0-9_.-]{3,100}$`)

// youtubePages are top-level paths that are not channels.
var youtubePages = map[string]bool{"watch": true, "results": true, "feed": true, "shorts": true, "playlist": true,
	"live": true, "embed": true, "hashtag": true, "redirect": true, "account": true, "premium": true, "gaming": true,
	"about": true, "t": true, "signin": true, "logout": true, "upload": true, "post": true, "channel": true, "c": true, "user": true}

// channelPath turns user input (channel id, @handle, or any youtube.com
// channel URL) into the path of that channel's page.
func channelPath(input string) (string, error) {
	s := strings.TrimSpace(input)
	if IsChannelID(s) {
		return "/channel/" + s, nil
	}
	if strings.HasPrefix(s, "@") {
		s = "youtube.com/" + s // read like a pasted URL, so "@x/videos" and encoded handles work
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", fmt.Errorf("%w: %q", ErrNoChannel, input)
	}
	host := strings.TrimPrefix(u.Hostname(), "www.")
	host = strings.TrimPrefix(strings.TrimPrefix(host, "m."), "music.")
	if host != "youtube.com" {
		return "", fmt.Errorf("%w: %q", ErrNoChannel, input)
	}
	parts := strings.Split(strings.Trim(u.EscapedPath(), "/"), "/")
	switch {
	case len(parts) >= 1 && strings.HasPrefix(parts[0], "@"):
		return "/" + parts[0], nil
	case len(parts) >= 2 && (parts[0] == "channel" || parts[0] == "c" || parts[0] == "user"):
		return "/" + parts[0] + "/" + parts[1], nil
	case len(parts) >= 1 && reVanity.MatchString(parts[0]) && !youtubePages[parts[0]]:
		return "/" + parts[0], nil // legacy custom URL, e.g. youtube.com/marquesbrownlee
	}
	return "", fmt.Errorf("%w: %q", ErrNoChannel, input)
}

// videoURL returns the canonical address of a video link, "" for anything else.
func videoURL(input string) string {
	s := strings.TrimSpace(input)
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	host := u.Hostname()
	for _, p := range []string{"www.", "m.", "music."} {
		host = strings.TrimPrefix(host, p)
	}
	id := ""
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	switch {
	case host == "youtu.be":
		id = parts[0]
	case host == "youtube.com" && parts[0] == "watch":
		id = u.Query().Get("v")
	case host == "youtube.com" && len(parts) == 2 && (parts[0] == "shorts" || parts[0] == "live"):
		id = parts[1]
	}
	if !reVideoID.MatchString(id) {
		return ""
	}
	return "https://www.youtube.com/watch?v=" + id
}

// LooksLikeLink reports whether input is an address, handle or id Resolve
// can look up, rather than words to search for.
func LooksLikeLink(input string) bool {
	if videoURL(input) != "" {
		return true
	}
	s := strings.TrimSpace(input)
	if !strings.HasPrefix(s, "@") && !IsChannelID(s) && !strings.Contains(s, "youtube.com/") {
		return false
	}
	_, err := channelPath(s)
	return err == nil
}

// Resolve looks up a channel from an id, @handle, channel URL or the link of
// one of its videos.
func (c *Client) Resolve(ctx context.Context, input string) (*Channel, error) {
	if v := videoURL(input); v != "" {
		body, err := c.get(ctx, "/oembed?format=json&url="+url.QueryEscape(v))
		if err != nil {
			return nil, err
		}
		var o struct {
			AuthorURL string `json:"author_url"`
		}
		if err := json.Unmarshal(body, &o); err != nil || o.AuthorURL == "" {
			return nil, errors.New("YouTube did not say which channel that video is from")
		}
		input = o.AuthorURL
	}
	path, err := channelPath(input)
	if err != nil {
		return nil, err
	}
	body, err := c.get(ctx, path+"?hl=en&gl=US")
	if err != nil {
		return nil, err
	}
	return parseChannel(body)
}

func parseChannel(body []byte) (*Channel, error) {
	m := reCanonical.FindSubmatch(body)
	if m == nil {
		return nil, errors.New("YouTube sent a page without a channel")
	}
	ch := &Channel{ID: string(m[1])}
	if t := reOGTitle.FindSubmatch(body); t != nil {
		ch.Title = html.UnescapeString(string(t[1]))
	}
	if t := reOGImage.FindSubmatch(body); t != nil {
		ch.Thumbnail = html.UnescapeString(string(t[1]))
	}
	if ch.Title == "" {
		ch.Title = ch.ID
	}
	return ch, nil
}
