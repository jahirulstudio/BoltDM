package main

import "testing"

func TestAria2ProgressRe(t *testing.T) {
	cases := []struct {
		line  string
		match bool
	}{
		{"[#22b6f1 25MiB/153MiB(16%) CN:16 DL:3.2MiB ETA:39s]", true},
		{"[#22b6f1 1.2MiB/283MiB(0%) CN:16 DL:1.9MiB ETA:--]", true},
		{"[#22b6f1 512KiB/283MiB(0%) CN:16 DL:900KiB ETA:5m12s]", true},
		{"[#22b6f1 25MiB CN:16 DL:3.2MiB ETA:39s]", true},
		{"[#22b6f1 25MiB/153MiB(16%) CN:16 DL:0B]", true},
		{"[#22b6f1 25MiB/153MiB(16%) CN:16 DL:3.2MiB ETA:1h2m3s]", true},
		{"[download] 16.0% of 153MiB", false},
	}
	for _, c := range cases {
		got := aria2ProgressRe.FindStringSubmatch(c.line) != nil
		if got != c.match {
			t.Errorf("line %q: match=%v want %v", c.line, got, c.match)
		}
	}
}

func TestHandleVideoLineMergePhase(t *testing.T) {
	job := &videoJob{Status: "active", SpeedBps: 5000000}
	handleVideoLine(job, `[Merger] Merging formats into "/tmp/x.mp4"`)
	if job.Phase != "merging" || job.SpeedBps != 0 {
		t.Errorf("merge phase: phase=%q speed=%d", job.Phase, job.SpeedBps)
	}
	// MP3 conversion was removed in v2.1.17: an ExtractAudio line no
	// longer sets any phase.
	job2 := &videoJob{Status: "active", SpeedBps: 5000000}
	handleVideoLine(job2, `[ExtractAudio] Destination: /tmp/x.mp3`)
	if job2.Phase != "" {
		t.Errorf("extract line set phase=%q, want none", job2.Phase)
	}
}

func TestMergingLatchSurvivesEstimateOvershoot(t *testing.T) {
	// Two-stream job whose combined estimate overshoots the real
	// bytes: the old code flipped merging off and stuck at 99%.
	job := &videoJob{Status: "active", totalHint: 1000, expectedStreams: 2}
	applyProgress(job, 100, 5000000, nil, 800, 800) // video stream done
	applyProgress(job, 50, 5000000, nil, 50, 100)   // audio starts (bank)
	if job.bankedStreams != 1 {
		t.Fatalf("bankedStreams=%d want 1", job.bankedStreams)
	}
	applyProgress(job, 100, 5000000, nil, 100, 100) // audio done
	if job.Phase != "merging" {
		t.Fatalf("phase=%q want merging", job.Phase)
	}
	// A late progress line with the overshot estimate must not
	// clear the latch.
	applyProgress(job, 99, 5000000, nil, 100, 100)
	if job.Phase != "merging" || job.Percent != 99.9 || job.SpeedBps != 0 {
		t.Errorf("latch cleared: phase=%q pct=%v speed=%d", job.Phase, job.Percent, job.SpeedBps)
	}
}

func TestExpectedStreamsFor(t *testing.T) {
	if got := expectedStreamsFor("bv*+ba/b", false); got != 2 {
		t.Errorf("bv*+ba/b: %d want 2", got)
	}
	if got := expectedStreamsFor("b", false); got != 1 {
		t.Errorf("b: %d want 1", got)
	}
	if got := expectedStreamsFor("ba[ext=m4a]/ba/b", true); got != 1 {
		t.Errorf("audio: %d want 1", got)
	}
}

func TestHandleVideoLineAria2EtaDash(t *testing.T) {
	job := &videoJob{Status: "active", totalHint: 283 * 1024 * 1024}
	handleVideoLine(job, "[#22b6f1 1.2MiB/283MiB(0%) CN:16 DL:1.9MiB ETA:--]")
	if job.SpeedBps <= 0 {
		t.Errorf("ETA:-- line dropped: speed=%d", job.SpeedBps)
	}
	if job.DownloadedBytes <= 0 {
		t.Errorf("ETA:-- line dropped: downloaded=%d", job.DownloadedBytes)
	}
}
