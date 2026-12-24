package places

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

const maxBody = 32 << 20

// OwnClient reaches servers whose address a user typed in. It never connects
// to link-local addresses, where clouds keep their metadata service, and
// follows no redirects. strict also shuts out private networks, for instances
// whose users should not reach the network the server is in.
func OwnClient(strict bool) *http.Client {
	d := &net.Dialer{Timeout: 10 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil {
			return err
		}
		return allowed(ap.Addr().Unmap(), strict)
	}}
	return &http.Client{
		Timeout:       60 * time.Second,
		Transport:     &http.Transport{DialContext: d.DialContext, TLSHandshakeTimeout: 10 * time.Second, MaxIdleConnsPerHost: 2, IdleConnTimeout: 30 * time.Second},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

var errAddress = errors.New("this server does not connect to that address")

func allowed(ip netip.Addr, strict bool) error {
	if ip.IsLinkLocalUnicast() || ip.IsMulticast() || ip.IsUnspecified() || ip == netip.MustParseAddr("fd00:ec2::254") {
		return errAddress
	}
	if strict && (ip.IsLoopback() || ip.IsPrivate() || netip.MustParsePrefix("100.64.0.0/10").Contains(ip)) {
		return errAddress
	}
	return nil
}

// CleanURL tidies a typed server address: no trailing slash, query or login.
// Without http or https in front it is https, or http inside a network, where
// servers seldom have a certificate.
func CleanURL(s string) (string, error) {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "://") {
		s = "https://" + s
		if u, err := url.Parse(s); err == nil && inside(u) {
			s = "http" + strings.TrimPrefix(s, "https")
		}
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", errors.New("enter the address you open it with, like https://tube.example.com")
	}
	u.User, u.RawQuery, u.Fragment = nil, "", ""
	return strings.TrimRight(u.String(), "/"), nil
}

// inside reports that an address is a private one, or a name without a dot,
// and not on a port that is known for https.
func inside(u *url.URL) bool {
	if p := u.Port(); p == "443" || p == "8443" {
		return false
	}
	ip, err := netip.ParseAddr(u.Hostname())
	if err != nil {
		return u.Hostname() != "" && !strings.Contains(u.Hostname(), ".")
	}
	return ip.IsPrivate() || ip.IsLoopback()
}

// api calls a JSON API with a bearer token.
type api struct {
	hc   *http.Client
	base string
	key  string
	name string
}

func (a api) call(ctx context.Context, method, path string, body any) (int, []byte, error) {
	status, _, raw, err := a.request(ctx, method, path, body, "")
	return status, raw, err
}

// request is call with the answer's headers. With a tag from an earlier answer
// the status is 304 when nothing changed.
func (a api) request(ctx context.Context, method, path string, body any, tag string) (int, http.Header, []byte, error) {
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, nil, nil, err
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.base+path, rd)
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+a.key)
	// Invidious wants the type even on a POST with no body.
	if method != http.MethodGet {
		req.Header.Set("Content-Type", "application/json")
	}
	if tag != "" {
		req.Header.Set("If-None-Match", tag)
	}
	res, err := a.hc.Do(req)
	if err != nil {
		return 0, nil, nil, reach(a.name, err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	if err != nil {
		return 0, nil, nil, reach(a.name, err)
	}
	switch c := res.StatusCode; {
	case c == http.StatusUnauthorized || c == http.StatusForbidden:
		return c, res.Header, raw, fmt.Errorf("%s: %w", a.name, ErrAuth)
	case c == http.StatusNotModified && tag != "":
	case c >= 300 && c < 400:
		return c, res.Header, raw, fmt.Errorf("%s sent SubRelay on to %s; use the address it really has, or let its API past the login page", a.name, res.Header.Get("Location"))
	case c == http.StatusTooManyRequests:
		return c, res.Header, raw, &Later{time.Now().Add(time.Hour), a.name + " asked SubRelay to slow down"}
	case c == http.StatusBadGateway || c == http.StatusServiceUnavailable || c == http.StatusGatewayTimeout:
		return c, res.Header, raw, fmt.Errorf("%s is not running right now (%s)", a.name, res.Status)
	}
	return res.StatusCode, res.Header, raw, nil
}

// reach says in plain words why a server could not be reached.
func reach(name string, err error) error {
	var dns *net.DNSError
	var op *net.OpError
	switch {
	case errors.Is(err, context.Canceled):
		return err
	case errors.Is(err, errAddress):
		return errAddress
	case errors.As(err, &dns):
		return fmt.Errorf("%s: there is no server called %s", name, dns.Name)
	case errors.Is(err, context.DeadlineExceeded) || isTimeout(err):
		return fmt.Errorf("%s did not answer in time", name)
	case errors.Is(err, syscall.ECONNREFUSED):
		return fmt.Errorf("%s is not running at that address", name)
	case errors.Is(err, http.ErrSchemeMismatch):
		return fmt.Errorf("%s answers there without encryption; write http:// in front of the address", name)
	case errors.As(err, &op):
		return fmt.Errorf("%s could not be reached: %v", name, op.Err)
	}
	var u *url.Error
	if errors.As(err, &u) {
		err = u.Err
	}
	return fmt.Errorf("%s could not be reached: %v", name, err)
}

func isTimeout(err error) bool {
	var t interface{ Timeout() bool }
	return errors.As(err, &t) && t.Timeout()
}

// refusal turns an unexpected answer about one channel into a Refused.
func refusal(status int, body []byte) error {
	var e struct {
		Error string `json:"error"`
	}
	json.Unmarshal(body, &e)
	if e.Error == "" {
		e.Error = fmt.Sprintf("it answered %d %s", status, http.StatusText(status))
	}
	if len(e.Error) > 200 {
		e.Error = e.Error[:200]
	}
	return &Refused{e.Error}
}
