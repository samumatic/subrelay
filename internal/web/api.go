package web

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/samumatic/subrelay/internal/formats"
	"github.com/samumatic/subrelay/internal/relay"
	"github.com/samumatic/subrelay/internal/yt"
)

const maxJSON = 10 << 20

var viaAPI = relay.Source{Kind: "api", Name: "API"}

type apiChannel struct {
	ChannelID string   `json:"channelId"`
	Title     string   `json:"title"`
	URL       string   `json:"url"`
	Groups    []string `json:"groups"`
}

func apiChannels(chans []relay.Channel) []apiChannel {
	out := make([]apiChannel, 0, len(chans))
	for _, c := range chans {
		out = append(out, apiChannel{c.ID, c.Title, "https://www.youtube.com/channel/" + c.ID, append([]string{}, c.Groups...)})
	}
	return out
}

func apiFail(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, M{"error": err.Error()})
}

func (s *Server) apiList(w http.ResponseWriter, r *http.Request) {
	chans, err := s.Lib.Channels(s.user(r).ID)
	if err != nil {
		apiFail(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, apiChannels(chans))
}

func (s *Server) apiAdd(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Channel string   `json:"channel"`
		Groups  []string `json:"groups"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil || strings.TrimSpace(body.Channel) == "" {
		apiFail(w, http.StatusBadRequest, errors.New(`send {"channel": "<id, @handle or link>"}`))
		return
	}
	ch, err := s.resolve(r.Context(), body.Channel)
	if err != nil {
		apiFail(w, http.StatusNotFound, err)
		return
	}
	done, err := s.Lib.Apply(s.user(r).ID, viaAPI, "", []relay.Change{{Op: relay.Add, ID: ch.ID, Title: ch.Title, Avatar: ch.Thumbnail, Groups: tidyGroups(body.Groups)}})
	if err != nil {
		apiFail(w, http.StatusInternalServerError, err)
		return
	}
	status := http.StatusOK
	if len(done) > 0 {
		status = http.StatusCreated
	}
	writeJSON(w, status, M{"channelId": ch.ID, "title": ch.Title})
}

func tidyGroups(in []string) []string {
	var out []string
	for _, g := range in {
		if g = relay.GroupName(g); g != "" {
			out = append(out, g)
		}
	}
	return out
}

func (s *Server) apiRemove(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !yt.IsChannelID(id) {
		apiFail(w, http.StatusBadRequest, errors.New("that is not a channel id"))
		return
	}
	if _, err := s.Lib.Apply(s.user(r).ID, viaAPI, "", []relay.Change{{Op: relay.Remove, ID: id}}); err != nil {
		apiFail(w, http.StatusInternalServerError, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// The three handlers below keep the addresses and shapes of SubRelay 1.

func (s *Server) apiCapabilities(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, M{"service": "subrelay-api", "version": s.Version, "sync": M{
		"endpoint": "/api/sync/subscriptions", "methods": []string{"GET", "POST"}, "defaultMode": "merge",
		"supportedModes": []string{"merge", "replace", "preview"}, "maxJSONPayloadBytes": maxJSON,
		"exportShapes": []string{"canonical", "ids", "freetube", "newpipe", "opml", "csv"}, "exportFilters": []string{"group"}},
		"fileImports": M{"endpoint": "/api/imports/auto", "method": "POST multipart/form-data (field: file)"},
		"auth":        M{"authentication": "api-key (Authorization: Bearer <key> or X-API-Key)"}, "generatedAt": time.Now().UTC()})
}

func (s *Server) apiExport(w http.ResponseWriter, r *http.Request) {
	chans, err := s.Lib.Channels(s.user(r).ID)
	if err != nil {
		apiFail(w, http.StatusInternalServerError, err)
		return
	}
	if g := r.URL.Query().Get("group"); g != "" {
		chans = inGroup(chans, g)
	}
	switch shape := strings.ToLower(r.URL.Query().Get("shape")); shape {
	case "", "canonical":
		writeJSON(w, http.StatusOK, M{"status": "ok", "shape": "canonical", "count": len(chans), "exportedAt": time.Now().UTC(), "subscriptions": apiChannels(chans)})
	case "ids":
		ids := make([]string, 0, len(chans))
		for _, c := range chans {
			ids = append(ids, c.ID)
		}
		writeJSON(w, http.StatusOK, M{"status": "ok", "shape": "ids", "count": len(ids), "exportedAt": time.Now().UTC(), "channelIds": ids})
	default:
		out, err := formats.Write(shape, relay.Items(chans))
		if err != nil {
			apiFail(w, http.StatusBadRequest, errors.New("unknown shape; use canonical, ids, freetube, newpipe, opml or csv"))
			return
		}
		send(w, out)
	}
}

func (s *Server) apiImport(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxJSON))
	if err != nil {
		apiFail(w, http.StatusRequestEntityTooLarge, errors.New("the request is larger than 10 MB"))
		return
	}
	file, err := formats.Read(data, s.DataDir)
	if err != nil {
		apiFail(w, http.StatusBadRequest, err)
		return
	}
	var control struct {
		Mode   string `json:"mode"`
		Source string `json:"source"`
		DryRun bool   `json:"dryRun"`
	}
	json.Unmarshal(data, &control) // a bare list has none of these
	q := r.URL.Query()
	if m := q.Get("mode"); m != "" {
		control.Mode = m
	}
	if d := q.Get("dryRun"); d == "1" || d == "true" {
		control.DryRun = true
	}
	switch control.Mode {
	case "", "merge":
		control.Mode = "merge"
	case "replace":
	case "preview":
		control.Mode, control.DryRun = "merge", true
	default:
		apiFail(w, http.StatusBadRequest, errors.New("unknown mode; use merge, replace or preview"))
		return
	}
	s.apiApply(w, r, file, control.Mode == "replace", control.DryRun, control.Source)
}

func (s *Server) apiUpload(w http.ResponseWriter, r *http.Request) {
	file, _, err := s.readFile(w, r, "file")
	if err != nil {
		apiFail(w, http.StatusBadRequest, err)
		return
	}
	s.apiApply(w, r, file, false, r.URL.Query().Get("dryRun") == "1", "")
}

// apiApply merges a list. Channels the user removed before do not come back
// that way, because scripts tend to send their whole list every time; replace
// takes the list as it is.
func (s *Server) apiApply(w http.ResponseWriter, r *http.Request, file formats.File, replace, dry bool, source string) {
	u := s.user(r)
	s.lookUp(r.Context(), &file)
	set, err := s.Lib.Set(u.ID)
	if err != nil {
		apiFail(w, http.StatusInternalServerError, err)
		return
	}
	removed, err := s.Lib.Removed(u.ID)
	if err != nil {
		apiFail(w, http.StatusInternalServerError, err)
		return
	}
	var changes []relay.Change
	in := map[string]bool{}
	skipped := 0
	for _, it := range file.Items {
		in[it.ID] = true
		if _, here := set[it.ID]; !here && removed[it.ID] && !replace {
			skipped++
			continue
		}
		changes = append(changes, relay.Change{Op: relay.Add, ID: it.ID, Title: it.Title, Groups: tidyGroups(it.Groups)})
	}
	if replace {
		if len(in) == 0 {
			apiFail(w, http.StatusBadRequest, formats.ErrNothing)
			return
		}
		for id := range set {
			if !in[id] {
				changes = append(changes, relay.Change{Op: relay.Remove, ID: id})
			}
		}
	}
	src := viaAPI
	if name := relay.GroupName(source); name != "" {
		src.Name = name
	}
	added, gone := 0, 0
	for _, c := range changes {
		if _, here := set[c.ID]; c.Op == relay.Add && !here {
			added++
		} else if c.Op == relay.Remove {
			gone++
		}
	}
	if !dry {
		if _, err := s.Lib.Apply(u.ID, src, "", changes); err != nil {
			apiFail(w, http.StatusInternalServerError, err)
			return
		}
	}
	status := map[bool]string{true: "preview", false: "synced"}[dry]
	writeJSON(w, http.StatusOK, M{"status": status, "applied": !dry, "mode": map[bool]string{true: "replace", false: "merge"}[replace], "inputCount": len(file.Items),
		"resultCount": len(set) + added - gone, "added": added, "removed": gone, "skippedRemoved": skipped, "missed": append([]string{}, file.Missed...), "receivedAt": time.Now().UTC()})
}
