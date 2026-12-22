//go:build !windows

package main

import (
	"os"
	"os/signal"
	"syscall"
)

// runTray on non-Windows (test builds) just blocks until a signal or the
// shutdown endpoint asks the app to quit.
func runTray() {
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	select {
	case <-sig:
	case <-quitCh:
	}
}
