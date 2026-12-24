package places

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/samumatic/subrelay/internal/formats"
	"github.com/samumatic/subrelay/internal/yt"
)

type tubeShelf struct{ api }

// List reads the OPML export: unlike the JSON list it carries the lists a
// channel is in, which become groups.
func (t *tubeShelf) List(ctx context.Context) ([]Entry, error) {
	status, body, err := t.call(ctx, http.MethodGet, "/api/subscriptions/export", nil)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK || !bytes.Contains(body[:min(len(body), 200)], []byte("<opml")) {
		return nil, errors.New("there is no TubeShelf 2 at that address")
	}
	f, err := formats.Read(body, "")
	if err != nil && !errors.Is(err, formats.ErrNothing) {
		return nil, err
	}
	out := make([]Entry, 0, len(f.Items))
	for _, it := range f.Items {
		if it.ID != "" {
			out = append(out, Entry{Item: it})
		}
	}
	return out, nil
}

func (t *tubeShelf) Add(ctx context.Context, id string) error {
	status, body, err := t.call(ctx, http.MethodPost, "/api/subscriptions", map[string]string{"channel": id})
	if err == nil && status != http.StatusOK && status != http.StatusCreated {
		err = refusal(status, body)
	}
	return err
}

func (t *tubeShelf) Remove(ctx context.Context, id string) error {
	status, body, err := t.call(ctx, http.MethodDelete, "/api/subscriptions/"+id, nil)
	if err == nil && status != http.StatusNoContent && status != http.StatusOK && status != http.StatusNotFound {
		err = refusal(status, body)
	}
	return err
}

// Watched reads the videos marked as watched, which TubeShelf hands out since
// the version after 2.1.
func (t *tubeShelf) Watched(ctx context.Context, tag string) ([]Video, string, error) {
	status, head, body, err := t.request(ctx, http.MethodGet, "/api/watched", nil, tag)
	switch {
	case err != nil:
		return nil, "", err
	case status == http.StatusNotModified:
		return nil, tag, nil
	case status == http.StatusNotFound:
		return nil, "", errors.New("this TubeShelf is too old to hand out watched videos; update it")
	}
	list := []Video{}
	if status != http.StatusOK || json.Unmarshal(body, &list) != nil || list == nil {
		return nil, "", errors.New("TubeShelf's list of watched videos could not be read")
	}
	return list, head.Get("ETag"), nil
}

type invidious struct{ api }

// InvidiousAuthorize is the page where a user lets SubRelay manage their
// subscriptions; Invidious sends the token back to callback.
func InvidiousAuthorize(base, callback string) string {
	q := url.Values{"scopes": {"GET;POST;DELETE:subscriptions*"}, "callback_url": {callback}}
	return base + "/authorize_token?" + q.Encode()
}

func (i *invidious) List(ctx context.Context) ([]Entry, error) {
	status, body, err := i.call(ctx, http.MethodGet, "/api/v1/auth/subscriptions", nil)
	if err != nil {
		return nil, err
	}
	var list []struct {
		Author   string `json:"author"`
		AuthorID string `json:"authorId"`
	}
	if status != http.StatusOK || json.Unmarshal(body, &list) != nil {
		return nil, errors.New("there is no Invidious with an open API at that address")
	}
	out := make([]Entry, 0, len(list))
	for _, c := range list {
		if yt.IsChannelID(c.AuthorID) {
			out = append(out, Entry{Item: formats.Item{ID: c.AuthorID, Title: strings.TrimSpace(c.Author)}})
		}
	}
	return out, nil
}

func (i *invidious) change(ctx context.Context, method, id string) error {
	status, body, err := i.call(ctx, method, "/api/v1/auth/subscriptions/"+id, nil)
	if err == nil && (status < 200 || status > 299) {
		err = refusal(status, body)
	}
	return err
}

func (i *invidious) Add(ctx context.Context, id string) error {
	return i.change(ctx, http.MethodPost, id)
}

func (i *invidious) Remove(ctx context.Context, id string) error {
	return i.change(ctx, http.MethodDelete, id)
}
