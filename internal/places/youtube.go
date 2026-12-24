package places

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/samumatic/subrelay/internal/formats"
)

// Google's addresses, changed by tests.
var (
	GoogleAPI  = "https://www.googleapis.com/youtube/v3"
	GoogleAuth = "https://oauth2.googleapis.com"
)

const (
	youTubeScope = "https://www.googleapis.com/auth/youtube"
	// A Google project gets 10,000 units a day; a list page costs 1, a change
	// 50. Staying below leaves room for reading.
	dailyUnits = 9000
	changeCost = 50
)

// Google resets quotas at midnight Pacific time. Standard time all year is at
// most an hour late and needs no time zone database.
var pacific = time.FixedZone("PT", -8*3600)

type youTube struct {
	hc  *http.Client
	cfg *Config
	ids map[string]string // channel id to subscription id, from List
}

// DeviceCode is a pending sign-in: the user enters UserCode at URL.
type DeviceCode struct {
	Device   string `json:"device_code"`
	UserCode string `json:"user_code"`
	URL      string `json:"verification_url"`
	Interval int    `json:"interval"`
	Expires  int    `json:"expires_in"`
}

type tokenAnswer struct {
	Access  string `json:"access_token"`
	Refresh string `json:"refresh_token"`
	Expires int64  `json:"expires_in"`
	Scope   string `json:"scope"`
	Error   string `json:"error"`
	About   string `json:"error_description"`
}

func googleForm(ctx context.Context, hc *http.Client, path string, form url.Values, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, GoogleAuth+path, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := hc.Do(req)
	if err != nil {
		return reach("Google", err)
	}
	defer res.Body.Close()
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(out); err != nil {
		return fmt.Errorf("Google answered %s", res.Status)
	}
	return nil
}

// StartDevice asks Google for a code the user confirms on any device.
func StartDevice(ctx context.Context, hc *http.Client, clientID string) (*DeviceCode, error) {
	var out struct {
		DeviceCode
		Error string `json:"error"`
		About string `json:"error_description"`
	}
	if err := googleForm(ctx, hc, "/device/code", url.Values{"client_id": {clientID}, "scope": {youTubeScope}}, &out); err != nil {
		return nil, err
	}
	switch out.Error {
	case "":
	case "invalid_client":
		return nil, errors.New(`Google does not know that client. Check the client ID, and that its type is "TVs and Limited Input devices"`)
	default:
		return nil, fmt.Errorf("Google refused: %s", firstOf(out.About, out.Error))
	}
	if out.Device == "" || out.UserCode == "" {
		return nil, errors.New("Google sent no code; try again")
	}
	return &out.DeviceCode, nil
}

// ErrPending means the user has not confirmed the code yet.
var ErrPending = errors.New("waiting for you to confirm the code")

// FinishDevice stores the tokens in cfg once the user confirmed the code.
func FinishDevice(ctx context.Context, hc *http.Client, cfg *Config, device string) error {
	var t tokenAnswer
	if err := googleForm(ctx, hc, "/token", url.Values{"client_id": {cfg.ClientID}, "client_secret": {cfg.ClientSecret},
		"device_code": {device}, "grant_type": {"urn:ietf:params:oauth:grant-type:device_code"}}, &t); err != nil {
		return err
	}
	switch t.Error {
	case "":
	case "authorization_pending", "slow_down":
		return ErrPending
	case "access_denied":
		return errors.New("you declined the access, so nothing was connected")
	case "expired_token":
		return errors.New("the code ran out; start again to get a new one")
	case "invalid_client":
		return errors.New("Google does not accept the client secret; check it and start again")
	default:
		return fmt.Errorf("Google refused: %s", firstOf(t.About, t.Error))
	}
	if t.Refresh == "" || !strings.Contains(t.Scope, "auth/youtube") {
		return errors.New("Google did not grant access to your YouTube subscriptions; start again and leave the box ticked")
	}
	cfg.Refresh, cfg.Access, cfg.Expires = t.Refresh, t.Access, time.Now().Unix()+t.Expires
	return nil
}

func firstOf(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}

func (y *youTube) token(ctx context.Context) error {
	if y.cfg.Access != "" && time.Now().Unix() < y.cfg.Expires-60 {
		return nil
	}
	var t tokenAnswer
	if err := googleForm(ctx, y.hc, "/token", url.Values{"client_id": {y.cfg.ClientID}, "client_secret": {y.cfg.ClientSecret},
		"refresh_token": {y.cfg.Refresh}, "grant_type": {"refresh_token"}}, &t); err != nil {
		return err
	}
	switch t.Error {
	case "":
	case "invalid_grant", "invalid_client", "deleted_client":
		return fmt.Errorf("Google: %w", ErrAuth)
	default:
		return fmt.Errorf("Google refused: %s", firstOf(t.About, t.Error))
	}
	y.cfg.Access, y.cfg.Expires = t.Access, time.Now().Unix()+t.Expires
	return nil
}

// spend counts quota units and stops before Google does.
func (y *youTube) spend(units int) error {
	now := time.Now().In(pacific)
	if day := now.Format(time.DateOnly); y.cfg.QuotaDay != day {
		y.cfg.QuotaDay, y.cfg.QuotaUsed = day, 0
	}
	if units >= changeCost && y.cfg.QuotaUsed+units > dailyUnits {
		return quotaLater()
	}
	y.cfg.QuotaUsed += units
	return nil
}

func quotaLater() error {
	n := time.Now().In(pacific)
	next := time.Date(n.Year(), n.Month(), n.Day()+1, 0, 10, 0, 0, pacific)
	return &Later{next, "YouTube's daily limit is used up; the rest follows tomorrow"}
}

func (y *youTube) call(ctx context.Context, method, path string, units int, body, out any) error {
	if err := y.token(ctx); err != nil {
		return err
	}
	if err := y.spend(units); err != nil {
		return err
	}
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, GoogleAPI+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+y.cfg.Access)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := y.hc.Do(req)
	if err != nil {
		return reach("YouTube", err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	if err != nil {
		return reach("YouTube", err)
	}
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		if out == nil {
			return nil
		}
		return json.Unmarshal(raw, out)
	}
	return googleError(res.StatusCode, raw)
}

func googleError(status int, raw []byte) error {
	var e struct {
		Error struct {
			Message string `json:"message"`
			Errors  []struct {
				Reason string `json:"reason"`
			} `json:"errors"`
		} `json:"error"`
	}
	json.Unmarshal(raw, &e)
	reason := ""
	if len(e.Error.Errors) > 0 {
		reason = e.Error.Errors[0].Reason
	}
	switch reason {
	case "quotaExceeded", "dailyLimitExceeded":
		return quotaLater()
	case "rateLimitExceeded", "userRateLimitExceeded", "RATE_LIMIT_EXCEEDED":
		return &Later{time.Now().Add(time.Hour), "YouTube asked SubRelay to slow down"}
	case "accessNotConfigured":
		return errors.New("the YouTube Data API is not switched on in your Google project")
	case "youtubeSignupRequired":
		return errors.New("that Google account has no YouTube channel; open YouTube once and create one")
	case "subscriptionDuplicate":
		return nil
	case "publisherNotFound", "subscriptionNotFound":
		return &Refused{"YouTube no longer has this channel"}
	case "publisherInvalid", "subscriptionForbidden":
		return &Refused{"YouTube does not let you subscribe to this channel"}
	}
	switch {
	case status == http.StatusUnauthorized:
		return fmt.Errorf("Google: %w", ErrAuth)
	case status == http.StatusTooManyRequests:
		return &Later{time.Now().Add(time.Hour), "YouTube asked SubRelay to slow down"}
	case status >= 500:
		return fmt.Errorf("YouTube has a problem right now (%d)", status)
	}
	return &Refused{firstOf(e.Error.Message, fmt.Sprintf("YouTube answered %d", status))}
}

type subscriptionPage struct {
	Next  string `json:"nextPageToken"`
	Items []struct {
		ID      string `json:"id"`
		Snippet struct {
			Title    string `json:"title"`
			Resource struct {
				ChannelID string `json:"channelId"`
			} `json:"resourceId"`
			Thumbnails map[string]struct {
				URL string `json:"url"`
			} `json:"thumbnails"`
		} `json:"snippet"`
	} `json:"items"`
}

func (y *youTube) page(ctx context.Context, q url.Values) (*subscriptionPage, error) {
	q.Set("part", "snippet")
	q.Set("mine", "true")
	q.Set("maxResults", "50")
	var p subscriptionPage
	if err := y.call(ctx, http.MethodGet, "/subscriptions?"+q.Encode(), 1, nil, &p); err != nil {
		return nil, err
	}
	if y.ids == nil {
		y.ids = map[string]string{}
	}
	for _, it := range p.Items {
		y.ids[it.Snippet.Resource.ChannelID] = it.ID
	}
	return &p, nil
}

func (y *youTube) List(ctx context.Context) ([]Entry, error) {
	var out []Entry
	seen := map[string]bool{}
	next := ""
	for range 400 {
		q := url.Values{"order": {"alphabetical"}}
		if next != "" {
			q.Set("pageToken", next)
		}
		p, err := y.page(ctx, q)
		if err != nil {
			return nil, err
		}
		for _, it := range p.Items {
			id := it.Snippet.Resource.ChannelID
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, Entry{Item: formats.Item{ID: id, Title: it.Snippet.Title}, Avatar: it.Snippet.Thumbnails["default"].URL})
		}
		if next = p.Next; next == "" {
			break
		}
	}
	return out, nil
}

// Has asks for single channels: long lists come back with gaps now and then,
// and a gap must not unsubscribe anyone.
func (y *youTube) Has(ctx context.Context, ids []string) (map[string]bool, error) {
	out := map[string]bool{}
	for len(ids) > 0 {
		n := min(50, len(ids))
		p, err := y.page(ctx, url.Values{"forChannelId": {strings.Join(ids[:n], ",")}})
		if err != nil {
			return nil, err
		}
		for _, it := range p.Items {
			out[it.Snippet.Resource.ChannelID] = true
		}
		ids = ids[n:]
	}
	return out, nil
}

func (y *youTube) Add(ctx context.Context, id string) error {
	return y.call(ctx, http.MethodPost, "/subscriptions?part=snippet", changeCost, map[string]any{
		"snippet": map[string]any{"resourceId": map[string]string{"kind": "youtube#channel", "channelId": id}}}, nil)
}

func (y *youTube) Remove(ctx context.Context, id string) error {
	if y.ids[id] == "" {
		if _, err := y.Has(ctx, []string{id}); err != nil {
			return err
		}
	}
	sub := y.ids[id]
	if sub == "" {
		return nil // already gone
	}
	err := y.call(ctx, http.MethodDelete, "/subscriptions?id="+url.QueryEscape(sub), changeCost, nil, nil)
	var r *Refused
	if errors.As(err, &r) && strings.Contains(r.Reason, "no longer has") {
		return nil
	}
	return err
}
