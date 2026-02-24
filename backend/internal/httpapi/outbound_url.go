package httpapi

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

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
		return clientError{msg: fieldName + " must not target localhost or private networks"}
	}

	if addr, err := netip.ParseAddr(host); err == nil {
		if isBlockedOutboundAddr(addr) {
			return clientError{msg: fieldName + " must not target localhost or private networks"}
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
			return clientError{msg: fieldName + " must not target localhost or private networks"}
		}
	}

	return nil
}

func isBlockedOutboundHostname(host string) bool {
	lower := strings.ToLower(strings.TrimSpace(host))
	if lower == "" {
		return true
	}
	if lower == "localhost" || strings.HasSuffix(lower, ".localhost") {
		return true
	}
	return false
}

func isBlockedOutboundAddr(addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsValid() {
		return true
	}
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() {
		return true
	}
	if addr.IsMulticast() || addr.IsUnspecified() {
		return true
	}

	// Block CGNAT / benchmarking / documentation / other non-public ranges.
	if addr.Is4() {
		a4 := addr.As4()
		switch {
		case a4[0] == 100 && a4[1] >= 64 && a4[1] <= 127: // 100.64.0.0/10
			return true
		case a4[0] == 169 && a4[1] == 254: // link-local (defense in depth)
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
