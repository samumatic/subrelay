package web

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/samumatic/subrelay/internal/auth"
	"github.com/samumatic/subrelay/internal/formats"
	"github.com/samumatic/subrelay/internal/places"
	"github.com/samumatic/subrelay/internal/relay"
	"github.com/samumatic/subrelay/internal/yt"
)

// readFile recognises an upload and looks up what it only names by handle.
func (s *Server) readFile(w http.ResponseWriter, r *http.Request, field string) (formats.File, string, error) {
	var none formats.File
	r.Body = http.MaxBytesReader(w, r.Body, formats.MaxFile)
	f, head, err := formFile(r, field)
	if err != nil {
		var big *http.MaxBytesError
		if errors.As(err, &big) {
			return none, "", errors.New("that file is larger than 64 MB")
		}
		return none, "", errors.New("choose a file first")
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		return none, "", errors.New("the upload broke off; try again")
	}
	file, err := formats.Read(data, s.DataDir)
	if err != nil {
		return none, head.Filename, err
	}
	s.lookUp(r.Context(), &file)
	for _, it := range file.Items {
		if it.ID != "" {
			return file, head.Filename, nil
		}
	}
	return none, head.Filename, formats.ErrNothing
}

// formFile keeps the whole form in memory: the container has no folder for
// temporary files.
func formFile(r *http.Request, field string) (multipart.File, *multipart.FileHeader, error) {
	if err := r.ParseMultipartForm(formats.MaxFile); err != nil {
		return nil, nil, err
	}
	return r.FormFile(field)
}

const maxLookups = 60

// lookUp resolves handles and old-style addresses, a few at a time. What
// YouTube does not know ends up in Missed.
func (s *Server) lookUp(ctx context.Context, f *formats.File) {
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	slots := make(chan struct{}, 6)
	n := 0
	for i := range f.Items {
		it := &f.Items[i]
		if it.ID != "" {
			continue
		}
		if n++; n > maxLookups {
			break
		}
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			if ch, err := s.YT.Resolve(ctx, it.Ref); err == nil {
				it.ID, it.Title = ch.ID, ch.Title
			}
		})
	}
	wg.Wait()
	seen := map[string]bool{}
	f.Items = slices.DeleteFunc(f.Items, func(it formats.Item) bool {
		if it.ID == "" {
			f.Missed = append(f.Missed, it.Ref)
			return true
		}
		dup := seen[it.ID]
		seen[it.ID] = true
		return dup
	})
}

// upload takes a file dropped anywhere. It goes to the place it looks like it
// came from, when there is exactly one.
func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	file, name, err := s.readFile(w, r, "file")
	if err != nil {
		s.fail(w, r, from(r, "/places"), err)
		return
	}
	s.review(w, r, nil, name, file)
}

func (s *Server) placeFile(w http.ResponseWriter, r *http.Request) {
	p := s.place(w, r)
	if p == nil {
		return
	}
	file, name, err := s.readFile(w, r, "file")
	if err != nil {
		s.fail(w, r, "/places/"+p.ID, err)
		return
	}
	s.review(w, r, p, name, file)
}

// sameFiles are kinds whose files cannot be told apart.
var sameFiles = map[string]string{"libretube": "newpipe"}

func (s *Server) review(w http.ResponseWriter, r *http.Request, p *relay.Place, name string, file formats.File) {
	u := s.user(r)
	if p == nil {
		ps, err := s.Store.Places(u.ID)
		if err != nil {
			s.broken(w, r, err)
			return
		}
		var match []*relay.Place
		for _, x := range ps {
			if !x.Kind.Live && (x.Kind.ID == file.App || sameFiles[x.Kind.ID] == file.App) {
				match = append(match, x)
			}
		}
		if len(match) == 1 {
			p = match[0]
		}
	}
	id, err := s.Sync.Upload(u.ID, p, name, file)
	if err != nil {
		s.broken(w, r, err)
		return
	}
	http.Redirect(w, r, "/reviews/"+id, http.StatusSeeOther)
}

// share takes what a phone's share sheet sends: a file, or a link that apps
// put into any of the text fields.
func (s *Server) share(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, formats.MaxFile)
	if err := r.ParseMultipartForm(formats.MaxFile); err != nil {
		s.fail(w, r, "/", errors.New("SubRelay could not read what was shared"))
		return
	}
	if len(r.MultipartForm.File["file"]) > 0 {
		s.upload(w, r)
		return
	}
	for _, field := range []string{"url", "text", "title"} {
		for word := range strings.FieldsSeq(r.FormValue(field)) {
			if yt.LooksLikeLink(word) {
				http.Redirect(w, r, "/?q="+url.QueryEscape(word), http.StatusSeeOther)
				return
			}
		}
	}
	s.fail(w, r, "/", errors.New("there was no YouTube link in what you shared"))
}

// download writes the list as a file. With place, SubRelay takes it that the
// app will import it, and counts it as up to date.
func (s *Server) download(w http.ResponseWriter, r *http.Request) {
	u := s.user(r)
	chans, err := s.Lib.Channels(u.ID)
	if err != nil {
		s.broken(w, r, err)
		return
	}
	if g := r.URL.Query().Get("group"); g != "" {
		chans = inGroup(chans, g)
	}
	out, err := formats.Write(r.PathValue("format"), relay.Items(chans))
	if err != nil {
		s.notFound(w, r)
		return
	}
	if id := r.URL.Query().Get("place"); id != "" {
		p, err := s.Store.Place(u.ID, id)
		if err != nil || p.Kind.Live || p.Kind.Format != r.PathValue("format") {
			s.notFound(w, r)
			return
		}
		if err := s.Store.HandedOut(p, relay.Items(chans)); err != nil {
			s.broken(w, r, err)
			return
		}
	}
	send(w, out)
}

// inGroup keeps the channels of one group, and only that group on them.
func inGroup(chans []relay.Channel, g string) []relay.Channel {
	var out []relay.Channel
	for _, c := range chans {
		if hasGroup(c, g) {
			c.Groups = []string{g}
			out = append(out, c)
		}
	}
	return out
}

func send(w http.ResponseWriter, out formats.Output) {
	w.Header().Set("Content-Type", out.Type)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", out.Name))
	w.Header().Set("Cache-Control", "no-store")
	w.Write(out.Body)
}

// readerList is the live link for feed readers. Whoever has it can read the
// list, nothing else.
func (s *Server) readerList(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSuffix(r.PathValue("token"), ".opml")
	var user, link string
	if s.DB.QueryRow(`SELECT p.user_id, l.id FROM links l JOIN places p ON p.id = l.place_id JOIN users u ON u.id = p.user_id
		WHERE l.token_hash = ? AND u.disabled = 0`, auth.HashToken(token)).Scan(&user, &link) != nil {
		http.NotFound(w, r)
		return
	}
	chans, err := s.Lib.Channels(user)
	if err != nil {
		s.broken(w, r, err)
		return
	}
	if g := r.URL.Query().Get("group"); g != "" {
		chans = inGroup(chans, g)
	}
	out, err := formats.OPML(relay.Items(chans))
	if err != nil {
		s.broken(w, r, err)
		return
	}
	now := time.Now().Unix()
	s.DB.Exec(`UPDATE links SET last_used_at = ? WHERE id = ?`, now, link)
	s.DB.Exec(`UPDATE places SET last_at = ? WHERE id = (SELECT place_id FROM links WHERE id = ?)`, now, link)
	w.Header().Set("Content-Type", out.Type)
	w.Header().Set("Cache-Control", "no-store")
	w.Write(out.Body)
}

func (s *Server) reviewPage(w http.ResponseWriter, r *http.Request) {
	rv, err := s.Sync.Review(s.user(r).ID, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, "/", err)
		return
	}
	type line struct {
		relay.Proposal
		N int
	}
	parts := map[relay.Op][]line{}
	var offered []line
	for i, p := range rv.Items {
		if p.Title == "" {
			p.Title = p.ID
		}
		if p.Offered {
			offered = append(offered, line{p, i})
			continue
		}
		parts[p.Op] = append(parts[p.Op], line{p, i})
	}
	data := M{"R": rv, "Offered": offered, "Sure": len(rv.Items) - len(offered), "Adds": parts[relay.Add], "Removes": parts[relay.Remove], "Groups": append(parts[relay.GroupAdd], parts[relay.GroupDrop]...), "Held": len(rv.Held)}
	name := ""
	if rv.PlaceID != "" {
		p, err := s.Store.Place(rv.UserID, rv.PlaceID)
		if err != nil {
			s.fail(w, r, "/", err)
			return
		}
		name = p.Name
		data["Place"] = p
	} else if k, ok := places.KindOf(rv.App); ok && !k.Live {
		name = k.Name
		data["Offer"] = k
	}
	data["Name"] = name
	s.render(w, r, "review", data)
}

func (s *Server) decide(w http.ResponseWriter, r *http.Request) {
	u := s.user(r)
	rv, err := s.Sync.Review(u.ID, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, "/", err)
		return
	}
	do := r.FormValue("do")
	if rv.Kind == "hold" {
		if err := s.Sync.Decide(rv, do == "follow"); err != nil {
			s.fail(w, r, "/", err)
			return
		}
		if do == "follow" {
			s.flash(w, r, Flash{Text: count(len(rv.Items), "channel") + " removed from your list", Undo: s.lastEvent(u.ID)})
		} else {
			s.flash(w, r, Flash{Text: "Kept. They go back with the next sync"})
		}
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if do == "discard" {
		if err := s.Sync.Discard(u.ID, rv.ID); err != nil {
			s.broken(w, r, err)
			return
		}
		s.done(w, r, "/", "Nothing was changed")
		return
	}
	r.ParseForm()
	ticked := map[int]bool{}
	for _, v := range r.PostForm["on"] {
		if n, err := strconv.Atoi(v); err == nil {
			ticked[n] = true
		}
	}
	done, p, err := s.Sync.Accept(rv, ticked, r.FormValue("remember") == "1")
	if err != nil {
		s.broken(w, r, err)
		return
	}
	f := Flash{Text: "Nothing changed on your list"}
	if len(done) > 0 {
		f = Flash{Text: relay.Count(done), Undo: s.lastEvent(u.ID)}
	}
	to := "/"
	if p != nil {
		f.Go, f.Label = "/places/"+p.ID, "Open "+p.Name
	}
	s.flash(w, r, f)
	http.Redirect(w, r, to, http.StatusSeeOther)
}
