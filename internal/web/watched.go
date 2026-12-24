package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/samumatic/subrelay/internal/places"
	"github.com/samumatic/subrelay/internal/relay"
)

const watchedPageSize = 100

// WatchedDay is a day with the videos watched on it.
type WatchedDay struct {
	Name   string
	Videos []WatchedVideo
}

// WatchedVideo is one line of the watched page.
type WatchedVideo struct {
	places.Video
	Clock  string
	Length string
	Pic    relay.Channel // what the channel's round picture is drawn from
}

func (s *Server) watchedPage(w http.ResponseWriter, r *http.Request) {
	u := s.user(r)
	q := strings.TrimSpace(r.URL.Query().Get("find"))
	var after places.Video
	if at, id, ok := strings.Cut(r.URL.Query().Get("after"), "."); ok {
		if n, err := strconv.ParseInt(at, 10, 64); err == nil {
			after = places.Video{ID: id, WatchedAt: n}
		}
	}
	total, err := s.Lib.WatchedCount(u.ID)
	if err != nil {
		s.broken(w, r, err)
		return
	}
	list, err := s.Lib.Watched(u.ID, q, after, watchedPageSize+1)
	if err != nil {
		s.broken(w, r, err)
		return
	}
	chans, err := s.Lib.Channels(u.ID)
	if err != nil {
		s.broken(w, r, err)
		return
	}
	ps, err := s.Store.Places(u.ID)
	if err != nil {
		s.broken(w, r, err)
		return
	}
	more := ""
	if len(list) > watchedPageSize {
		list = list[:watchedPageSize]
		last := list[watchedPageSize-1]
		v := url.Values{"after": {fmt.Sprintf("%d.%s", last.WatchedAt, last.ID)}}
		if q != "" {
			v.Set("find", q)
		}
		more = "/watched?" + v.Encode()
	}
	var from, can []*relay.Place // places that send videos, and that could
	for _, p := range ps {
		if p.Watched {
			from = append(from, p)
		} else if p.Kind.Watched {
			can = append(can, p)
		}
	}
	s.render(w, r, "watched", M{"Total": total, "Days": watchedDays(list, chans, zone(r)), "Find": q, "More": more, "First": after.ID == "", "From": from, "Can": can})
}

func watchedDays(list []places.Video, chans []relay.Channel, zone *time.Location) []WatchedDay {
	pictures := map[string]bool{}
	for _, c := range chans {
		pictures[c.ID] = c.Avatar
	}
	var out []WatchedDay
	now := time.Now().In(zone)
	for _, v := range list {
		at := time.Unix(v.WatchedAt, 0).In(zone)
		if name := dayName(at, now); len(out) == 0 || out[len(out)-1].Name != name {
			out = append(out, WatchedDay{Name: name})
		}
		d := &out[len(out)-1]
		d.Videos = append(d.Videos, WatchedVideo{v, at.Format("15:04"), length(v.Seconds),
			relay.Channel{ID: v.ChannelID, Title: v.Channel, Avatar: pictures[v.ChannelID]}})
	}
	return out
}

// length writes seconds like YouTube does: 9:48 or 1:02:03.
func length(sec int64) string {
	switch {
	case sec <= 0:
		return ""
	case sec < 3600:
		return fmt.Sprintf("%d:%02d", sec/60, sec%60)
	}
	return fmt.Sprintf("%d:%02d:%02d", sec/3600, sec/60%60, sec%60)
}

func (s *Server) unwatch(w http.ResponseWriter, r *http.Request) {
	v, err := s.Lib.Unwatch(s.user(r).ID, r.PathValue("id"))
	if err != nil {
		s.broken(w, r, err)
		return
	}
	if v != nil {
		raw, _ := json.Marshal(v)
		s.flash(w, r, Flash{Text: "Taken out. It stays out until you play it again", Video: string(raw)})
	}
	http.Redirect(w, r, from(r, "/watched"), http.StatusSeeOther)
}

func (s *Server) rewatch(w http.ResponseWriter, r *http.Request) {
	var v places.Video
	err := errors.New("there is nothing to put back")
	if json.Unmarshal([]byte(r.FormValue("video")), &v) == nil {
		err = s.Lib.Rewatch(s.user(r).ID, v)
	}
	if err != nil {
		s.fail(w, r, "/watched", err)
		return
	}
	http.Redirect(w, r, from(r, "/watched"), http.StatusSeeOther)
}

func (s *Server) clearWatched(w http.ResponseWriter, r *http.Request) {
	if err := s.Lib.ClearWatched(s.user(r).ID); err != nil {
		s.broken(w, r, err)
		return
	}
	s.done(w, r, "/watched", "The list of watched videos is empty now")
}

func (s *Server) apiWatched(w http.ResponseWriter, r *http.Request) {
	list, err := s.Lib.Watched(s.user(r).ID, "", places.Video{}, 0)
	if err != nil {
		apiFail(w, http.StatusInternalServerError, err)
		return
	}
	body, err := json.Marshal(list)
	if err != nil {
		apiFail(w, http.StatusInternalServerError, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("ETag", fmt.Sprintf(`W/"%x"`, sha256.Sum256(body)))
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(body))
}
