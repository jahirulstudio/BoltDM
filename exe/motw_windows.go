//go:build windows

package main

import "os"

// applyMarkOfTheWeb tags a downloaded file with Windows' Zone
// Identifier (Internet zone), the same mark browsers apply. With
// it, Windows SmartScreen and Office protections treat the file as
// downloaded from the internet and warn before running it. Without
// it, a downloaded .exe would run with no warning at all.
func applyMarkOfTheWeb(path string) {
	if path == "" {
		return
	}
	_ = os.WriteFile(path+":Zone.Identifier", []byte("[ZoneTransfer]\r\nZoneId=3\r\n"), 0o644)
}
