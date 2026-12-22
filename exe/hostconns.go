package main

import (
	"encoding/json"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Per-host connection learning: when a host refuses 16-connection
// downloads and the retry ladder has to step down, remember the
// level that worked so the next download from that host starts
// there directly instead of failing first.
var (
	hostConnMu   sync.Mutex
	hostConnCaps = map[string]int{}
)

func hostConnsPath() string {
	return filepath.Join(dataDir, "host-conns.json")
}

func loadHostConns() {
	raw, err := os.ReadFile(hostConnsPath())
	if err != nil {
		return
	}
	var m map[string]int
	if json.Unmarshal(raw, &m) == nil {
		hostConnMu.Lock()
		hostConnCaps = m
		hostConnMu.Unlock()
	}
}

func hostOf(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

// connectionsForHost caps the configured connection count at what
// this host is known to accept.
func connectionsForHost(configured int, rawURL string) int {
	host := hostOf(rawURL)
	if host == "" {
		return configured
	}
	hostConnMu.Lock()
	cap, ok := hostConnCaps[host]
	hostConnMu.Unlock()
	if ok && cap > 0 && cap < configured {
		return cap
	}
	return configured
}

// recordHostCap remembers that host needed at most n connections.
func recordHostCap(rawURL string, n int) {
	host := hostOf(rawURL)
	if host == "" || n <= 0 {
		return
	}
	hostConnMu.Lock()
	if cur, ok := hostConnCaps[host]; ok && cur <= n {
		hostConnMu.Unlock()
		return
	}
	hostConnCaps[host] = n
	raw, _ := json.Marshal(hostConnCaps)
	hostConnMu.Unlock()
	if err := os.WriteFile(hostConnsPath(), raw, 0o644); err != nil {
		log.Printf("host connection memory save failed: %v", err)
		return
	}
	log.Printf("host %s connection cap learned: %d", host, n)
}
