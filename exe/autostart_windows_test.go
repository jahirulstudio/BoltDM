//go:build windows

package main

import (
	"strings"
	"testing"
)

func TestAutostartCommandQuoting(t *testing.T) {
	cmd := autostartCommand()
	if cmd == "" {
		t.Skip("no executable path in test environment")
	}
	if strings.Contains(cmd, `\\`) {
		t.Errorf("autostartCommand contains doubled backslashes: %q", cmd)
	}
	if !strings.HasPrefix(cmd, `"`) || !strings.HasSuffix(cmd, `" --tray`) {
		t.Errorf("autostartCommand shape wrong: %q", cmd)
	}
}
