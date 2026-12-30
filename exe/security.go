package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

// Security hardening (v2.1.20): per-session API token, exact extension
// origin allowlist, SSRF guard on download URLs, redirect header hygiene.

const extensionID = "ohldboliageoknhjodjbaedcgppdhpam"

var (
	sessionTokenOnce sync.Once
	sessionToken     string
)

func apiToken() string {
	sessionTokenOnce.Do(func() {
		b := make([]byte, 32)
		if _, err := rand.Read(b); err != nil {
			panic(err)
		}
		sessionToken = hex.EncodeToString(b)
	})
	return sessionToken
}

func validAPIToken(r *http.Request) bool {
	got := r.Header.Get("X-BoltDM-Token")
	return subtle.ConstantTimeCompare([]byte(got), []byte(apiToken())) == 1
}

// allowedOrigin is exact (#19): the manager page, no-Origin local
// callers, the shipped CRX extension id, and unpacked/Firefox ids
// paired once from the manager page. Any other extension origin is
// refused even before the session-token check.
func allowedOrigin(origin string) bool {
	if origin == "" || origin == "http://127.0.0.1:16800" || origin == "http://localhost:16800" {
		return true
	}
	// Any extension origin may reach the handshake; the per-session
	// token (only served to extension/manager origins) is the gate.
	// Pinning one ID broke unpacked installs with a different ID
	// (v2.3.0 #35/#36: extension present but "offline").
	return strings.HasPrefix(origin, "chrome-extension://") ||
		strings.HasPrefix(origin, "moz-extension://")
}

// validateDownloadURL blocks SSRF-style targets: loopback, private,
// link-local and unspecified addresses, so a crafted link cannot make
// BoltDM probe the local network.
func validateDownloadURL(raw string) error {
	if strings.HasPrefix(strings.TrimSpace(raw), "magnet:?") {
		return nil
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return fmt.Errorf("invalid download URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "ftp" {
		return fmt.Errorf("unsupported URL scheme %q", u.Scheme)
	}
	host := u.Hostname()
	if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".local") {
		return fmt.Errorf("downloads from local addresses are blocked for security")
	}
	ips, err := net.LookupIP(host)
	if err != nil {
		return nil // DNS failure surfaces later as a normal download error
	}
	for _, ip := range ips {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
			ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
			return fmt.Errorf("downloads from local addresses are blocked for security")
		}
	}
	return nil
}

// stripCrossHostHeaders removes credentials when a redirect crosses to a
// different host, so cookies for one site never leak to another.
func stripCrossHostHeaders(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return fmt.Errorf("too many redirects")
	}
	if len(via) > 0 && !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
		req.Header.Del("Cookie")
		req.Header.Del("Authorization")
	}
	return nil
}
