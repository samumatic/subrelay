package httpapi

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
)

// OutboundStrictEnv names the environment variable that restores public-only
// connector targets.
const OutboundStrictEnv = "SUBRELAY_OUTBOUND_STRICT"

// SubRelay is homelab-first: TubeShelf/Invidious usually live on the same LAN,
// Docker network, or tailnet. So by default connector requests may reach
// loopback, private (RFC1918 / IPv6 ULA), and CGNAT (100.64.0.0/10, e.g.
// Tailscale) addresses. Strict mode blocks all of those again, for instances
// exposed to untrusted users - any signed-in user can point a connector at a
// URL, so without it they can make SubRelay request services on its network.
//
// Link-local (incl. the 169.254.169.254 cloud metadata endpoint), multicast,
// and unspecified addresses are blocked in both modes.
var outboundStrictMode atomic.Bool

// ConfigureOutboundPolicy is called once at startup.
func ConfigureOutboundPolicy(strict bool) {
	outboundStrictMode.Store(strict)
}

func OutboundStrictModeEnabled() bool {
	return outboundStrictMode.Load()
}

func validateSafeOutboundURL(rawValue, fieldName string) error {
	parsed, err := url.Parse(strings.TrimSpace(rawValue))
	if err != nil || parsed == nil {
		return clientError{msg: fieldName + " must be a valid URL"}
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return clientError{msg: fieldName + " must use http or https"}
	}

	host := strings.TrimSpace(parsed.Hostname())
	if host == "" {
		return clientError{msg: fieldName + " must include a host"}
	}

	if isBlockedOutboundHostname(host) {
		return blockedOutboundTargetError(fieldName)
	}

	if addr, err := netip.ParseAddr(host); err == nil {
		if isBlockedOutboundAddr(addr) {
			return blockedOutboundTargetError(fieldName)
		}
		return nil
	}

	ips, err := net.LookupIP(host)
	if err != nil || len(ips) == 0 {
		return clientError{msg: fieldName + " host could not be resolved"}
	}
	for _, ip := range ips {
		addr, ok := netip.AddrFromSlice(ip)
		if !ok {
			continue
		}
		if isBlockedOutboundAddr(addr.Unmap()) {
			return blockedOutboundTargetError(fieldName)
		}
	}

	return nil
}

func blockedOutboundTargetError(fieldName string) error {
	if outboundStrictMode.Load() {
		return clientError{msg: fieldName + " must not target localhost or private networks (" + OutboundStrictEnv + " is enabled)"}
	}
	return clientError{msg: fieldName + " must not target link-local, multicast, or unspecified addresses"}
}

func isBlockedOutboundHostname(host string) bool {
	lower := strings.ToLower(strings.TrimSpace(host))
	if lower == "" {
		return true
	}
	if lower == "localhost" || strings.HasSuffix(lower, ".localhost") {
		return outboundStrictMode.Load()
	}
	return false
}

func isBlockedOutboundAddr(addr netip.Addr) bool {
	addr = addr.Unmap()
	if isAlwaysBlockedOutboundAddr(addr) {
		return true
	}
	if !outboundStrictMode.Load() {
		return false
	}
	return isLocalNetworkOutboundAddr(addr)
}

// isAlwaysBlockedOutboundAddr covers addresses that are never a legitimate
// connector target, whatever the mode.
func isAlwaysBlockedOutboundAddr(addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsValid() {
		return true
	}
	if addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsInterfaceLocalMulticast() {
		return true
	}
	if addr.IsMulticast() || addr.IsUnspecified() {
		return true
	}
	if addr.Is4() {
		a4 := addr.As4()
		switch {
		case a4[0] == 169 && a4[1] == 254: // link-local incl. cloud metadata (defense in depth)
			return true
		case a4[0] == 0: // 0.0.0.0/8 "this network"
			return true
		}
	}
	return false
}

// isLocalNetworkOutboundAddr covers the non-public ranges that are allowed by
// default and blocked in strict mode.
func isLocalNetworkOutboundAddr(addr netip.Addr) bool {
	addr = addr.Unmap()
	if addr.IsLoopback() || addr.IsPrivate() {
		return true
	}

	// CGNAT (incl. Tailscale) / benchmarking / documentation ranges.
	if addr.Is4() {
		a4 := addr.As4()
		switch {
		case a4[0] == 100 && a4[1] >= 64 && a4[1] <= 127: // 100.64.0.0/10
			return true
		case a4[0] == 198 && (a4[1] == 18 || a4[1] == 19): // benchmarking
			return true
		case a4[0] == 192 && a4[1] == 0 && a4[2] == 2: // TEST-NET-1
			return true
		case a4[0] == 198 && a4[1] == 51 && a4[2] == 100: // TEST-NET-2
			return true
		case a4[0] == 203 && a4[1] == 0 && a4[2] == 113: // TEST-NET-3
			return true
		}
	} else {
		// Unique local addresses (fc00::/7) are treated as private by IsPrivate,
		// but keep explicit checks for readability and older platform behavior.
		a16 := addr.As16()
		if (a16[0] & 0xfe) == 0xfc {
			return true
		}
		if a16[0] == 0x20 && a16[1] == 0x01 && a16[2] == 0x0d && a16[3] == 0xb8 { // 2001:db8::/32
			return true
		}
	}

	return false
}

func newSafeOutboundHTTPClient(timeout time.Duration) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	// Connect straight to the target so the checks below see the real
	// destination; an environment proxy would hide it.
	transport.Proxy = nil
	dialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
	}

	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(port) == "" {
			return nil, fmt.Errorf("missing port in outbound address")
		}

		if isBlockedOutboundHostname(host) {
			return nil, fmt.Errorf("outbound host is blocked")
		}

		if parsedIP, err := netip.ParseAddr(host); err == nil {
			if isBlockedOutboundAddr(parsedIP.Unmap()) {
				return nil, fmt.Errorf("outbound host is blocked")
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(parsedIP.Unmap().String(), port))
		}

		ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, err
		}
		if len(ips) == 0 {
			return nil, fmt.Errorf("host did not resolve")
		}

		allowed := make([]netip.Addr, 0, len(ips))
		for _, ip := range ips {
			addr, ok := netip.AddrFromSlice(ip.IP)
			if !ok {
				continue
			}
			addr = addr.Unmap()
			if isBlockedOutboundAddr(addr) {
				return nil, fmt.Errorf("outbound host resolved to a blocked address")
			}
			allowed = append(allowed, addr)
		}
		if len(allowed) == 0 {
			return nil, fmt.Errorf("host did not resolve to a usable address")
		}

		var lastErr error
		for _, addr := range allowed {
			conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(addr.String(), port))
			if err == nil {
				return conn, nil
			}
			lastErr = err
		}
		if lastErr == nil {
			lastErr = fmt.Errorf("failed to connect")
		}
		return nil, lastErr
	}

	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
	}
}
