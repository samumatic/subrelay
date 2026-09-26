package httpapi

import (
	"net/netip"
	"strings"
	"testing"
)

func withOutboundStrictMode(t *testing.T, strict bool) {
	t.Helper()
	previous := OutboundStrictModeEnabled()
	ConfigureOutboundPolicy(strict)
	t.Cleanup(func() { ConfigureOutboundPolicy(previous) })
}

var (
	localNetworkAddrs = []string{
		"127.0.0.1", "::1", // loopback
		"10.1.2.3", "172.18.0.5", "192.168.1.20", // RFC1918 (LAN, Docker networks)
		"100.101.102.103",     // CGNAT (Tailscale)
		"fd12:3456:789a::1",   // IPv6 ULA
		"::ffff:192.168.1.20", // IPv4-mapped LAN address
	}
	alwaysBlockedAddrs = []string{
		"169.254.169.254", // cloud metadata
		"169.254.1.1",     // IPv4 link-local
		"fe80::1",         // IPv6 link-local
		"224.0.0.1",       // multicast
		"ff02::1",         // IPv6 multicast
		"0.0.0.0",         // unspecified
		"::",              // IPv6 unspecified
		"0.1.2.3",         // "this network"
		"::ffff:169.254.169.254",
	}
	publicAddrs = []string{"1.1.1.1", "142.250.74.46", "2606:4700:4700::1111"}
)

func TestOutboundDefaultAllowsLocalNetwork(t *testing.T) {
	withOutboundStrictMode(t, false)

	for _, raw := range append(append([]string{}, localNetworkAddrs...), publicAddrs...) {
		if isBlockedOutboundAddr(netip.MustParseAddr(raw)) {
			t.Errorf("default mode blocked %s", raw)
		}
	}
	for _, raw := range alwaysBlockedAddrs {
		if !isBlockedOutboundAddr(netip.MustParseAddr(raw)) {
			t.Errorf("default mode allowed %s", raw)
		}
	}
	for _, host := range []string{"localhost", "tubeshelf", "invidious.lan", "app.localhost"} {
		if isBlockedOutboundHostname(host) {
			t.Errorf("default mode blocked hostname %q", host)
		}
	}
	if !isBlockedOutboundHostname("  ") {
		t.Error("an empty hostname must always be blocked")
	}
}

func TestOutboundStrictModeBlocksLocalNetwork(t *testing.T) {
	withOutboundStrictMode(t, true)

	for _, raw := range append(append([]string{}, localNetworkAddrs...), alwaysBlockedAddrs...) {
		if !isBlockedOutboundAddr(netip.MustParseAddr(raw)) {
			t.Errorf("strict mode allowed %s", raw)
		}
	}
	for _, raw := range publicAddrs {
		if isBlockedOutboundAddr(netip.MustParseAddr(raw)) {
			t.Errorf("strict mode blocked public %s", raw)
		}
	}
	for _, host := range []string{"localhost", "LOCALHOST", "app.localhost"} {
		if !isBlockedOutboundHostname(host) {
			t.Errorf("strict mode allowed hostname %q", host)
		}
	}
}

func TestValidateSafeOutboundURLByMode(t *testing.T) {
	withOutboundStrictMode(t, false)
	for _, target := range []string{"http://192.168.1.20:3000", "http://127.0.0.1:3000", "http://[fd12::1]:3000"} {
		if err := validateSafeOutboundURL(target, "endpoint"); err != nil {
			t.Errorf("default mode rejected %s: %v", target, err)
		}
	}
	err := validateSafeOutboundURL("http://169.254.169.254/latest/meta-data", "endpoint")
	if err == nil || !strings.Contains(err.Error(), "link-local") {
		t.Errorf("metadata endpoint must stay blocked, got %v", err)
	}

	ConfigureOutboundPolicy(true)
	err = validateSafeOutboundURL("http://192.168.1.20:3000", "endpoint")
	if err == nil || !strings.Contains(err.Error(), OutboundStrictEnv) {
		t.Errorf("strict mode should reject a LAN target and name the setting, got %v", err)
	}
	if err := validateSafeOutboundURL("http://localhost:3000", "endpoint"); err == nil {
		t.Error("strict mode should reject localhost")
	}
}
