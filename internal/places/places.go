// Package places talks to the apps and accounts that hold a copy of the list.
package places

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/samumatic/subrelay/internal/formats"
)

// Kind describes a sort of place.
type Kind struct {
	ID      string
	Name    string
	Live    bool   // SubRelay reads and changes it over the network by itself
	Format  string // the file it imports, for places that take files
	Exports bool   // it can hand its list back as a file
	Groups  bool   // it tells us groups
	Watched bool   // it tells us which videos were watched
}

// Kinds lists every sort of place in the order the app offers them.
var Kinds = []Kind{
	{ID: "youtube", Name: "YouTube", Live: true},
	{ID: "tubeshelf", Name: "TubeShelf", Live: true, Groups: true, Watched: true},
	{ID: "invidious", Name: "Invidious", Live: true},
	{ID: "newpipe", Name: "NewPipe", Format: "newpipe", Exports: true, Groups: true},
	{ID: "freetube", Name: "FreeTube", Format: "freetube", Exports: true, Groups: true},
	{ID: "libretube", Name: "LibreTube", Format: "newpipe", Exports: true},
	{ID: "takeout", Name: "YouTube by hand", Exports: true},
	{ID: "reader", Name: "Feed reader"},
}

// KindOf finds a kind by its id.
func KindOf(id string) (Kind, bool) {
	for _, k := range Kinds {
		if k.ID == id {
			return k, true
		}
	}
	return Kind{}, false
}

// Config is how to reach a place. It is stored sealed.
type Config struct {
	URL string `json:"url,omitempty"`
	Key string `json:"key,omitempty"` // API key or token

	// YouTube
	ClientID     string `json:"client_id,omitempty"`
	ClientSecret string `json:"client_secret,omitempty"`
	Refresh      string `json:"refresh,omitempty"`
	Access       string `json:"access,omitempty"`
	Expires      int64  `json:"expires,omitempty"`
	QuotaDay     string `json:"quota_day,omitempty"`
	QuotaUsed    int    `json:"quota_used,omitempty"`

	// Link is the feed reader link, kept so it can be shown again.
	Link string `json:"link,omitempty"`
}

// Entry is one channel at a place.
type Entry struct {
	formats.Item
	Avatar string
}

// Remote is a live place. It may update the Config it was opened with; the
// caller stores it afterwards.
type Remote interface {
	List(ctx context.Context) ([]Entry, error)
	Add(ctx context.Context, channelID string) error
	Remove(ctx context.Context, channelID string) error
}

// Confirmer is a Remote whose List may leave channels out. Has checks single
// channels, before their absence is taken for an unsubscribe.
type Confirmer interface {
	Has(ctx context.Context, channelIDs []string) (map[string]bool, error)
}

// Video is one somebody finished watching.
type Video struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	ChannelID string `json:"channelId"`
	Channel   string `json:"channel"`
	Seconds   int64  `json:"duration"` // 0 when unknown
	WatchedAt int64  `json:"watchedAt"`
}

// Watcher is a Remote that also tells which videos were watched there: always
// all of them. tag is the one that came with the last answer; the list is nil
// when nothing changed since then.
type Watcher interface {
	Watched(ctx context.Context, tag string) (list []Video, newTag string, err error)
}

// ErrAuth means the place no longer accepts the key: only a person can fix it.
var ErrAuth = errors.New("it no longer accepts the connection")

// Refused means the place will not take one channel; the others still work.
type Refused struct{ Reason string }

func (r *Refused) Error() string { return r.Reason }

// Later means the place asked to wait.
type Later struct {
	Until  time.Time
	Reason string
}

func (l *Later) Error() string { return l.Reason }

// Clients are the HTTP clients places are reached with.
type Clients struct {
	Own    *http.Client // addresses a user typed
	Google *http.Client
}

// Open connects to a live place.
func (c Clients) Open(kind string, cfg *Config) (Remote, error) {
	switch kind {
	case "tubeshelf":
		return &tubeShelf{api{c.Own, cfg.URL, cfg.Key, "TubeShelf"}}, nil
	case "invidious":
		return &invidious{api{c.Own, cfg.URL, cfg.Key, "Invidious"}}, nil
	case "youtube":
		return &youTube{hc: c.Google, cfg: cfg}, nil
	}
	return nil, fmt.Errorf("%s has no live connection", kind)
}
