//go:build !windows

package main

// applyMarkOfTheWeb is a no-op off Windows (test builds).
func applyMarkOfTheWeb(path string) {}
