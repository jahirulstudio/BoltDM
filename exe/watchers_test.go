package main

import "testing"

func TestNormalizeForDuplicate(t *testing.T) {
	a := normalizeForDuplicate("https://youtu.be/cTWJwcm-YfM?si=xyz")
	b := normalizeForDuplicate("https://www.youtube.com/watch?v=cTWJwcm-YfM&feature=share")
	if a != b {
		t.Errorf("youtube shapes differ: %q vs %q", a, b)
	}
	c := normalizeForDuplicate("https://example.com/f.zip?utm_source=x&id=3")
	d := normalizeForDuplicate("https://example.com/f.zip?id=3")
	if c != d {
		t.Errorf("tracking params differ: %q vs %q", c, d)
	}
}
