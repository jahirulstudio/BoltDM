package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDirectDownloadAgainstRangeServer(t *testing.T) {
	if os.Getenv("JDM_DIRECT_TEST") != "1" {
		t.Skip("set JDM_DIRECT_TEST=1 with /tmp/range-server.py running")
	}
	dir := t.TempDir()
	gid := startDirectDownload(&addInfo{
		url: "http://127.0.0.1:18098/bigfile.bin",
		out: "bigfile.bin",
		dir: dir,
	})
	if gid == "" {
		t.Fatal("no gid")
	}
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		views := directJobsAsViews()
		if len(views) == 1 {
			if views[0].Status == "complete" {
				st, err := os.Stat(filepath.Join(dir, "bigfile.bin"))
				if err != nil {
					t.Fatal(err)
				}
				if st.Size() != 20*1024*1024 {
					t.Fatalf("size %d, want %d", st.Size(), 20*1024*1024)
				}
				return
			}
			if views[0].Status == "error" {
				t.Fatalf("direct download errored: %s", views[0].ErrorMessage)
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("direct download did not complete in time")
}

func TestParallelDirectDownload(t *testing.T) {
	data := make([]byte, 10<<20)
	for i := range data {
		data[i] = byte(i * 31 % 251)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "big.bin", time.Unix(0, 0), bytes.NewReader(data))
	}))
	defer srv.Close()
	dir := t.TempDir()
	// dataDir is used by saveDirectJobs; point it at the temp dir.
	oldDataDir := dataDir
	dataDir = dir
	defer func() { dataDir = oldDataDir }()
	gid := startDirectDownload(&addInfo{url: srv.URL + "/big.bin", out: "big.bin", dir: dir})
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		views := directJobsAsViews()
		for _, v := range views {
			if v.GID == gid && v.Status == "complete" {
				got, err := os.ReadFile(filepath.Join(dir, "big.bin"))
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(got, data) {
					t.Fatalf("content mismatch: got %d bytes", len(got))
				}
				if _, err := os.Stat(filepath.Join(dir, "big.bin.jdm-segs")); !os.IsNotExist(err) {
					t.Fatal("segment meta left behind")
				}
				return
			}
			if v.GID == gid && v.Status == "error" {
				t.Fatalf("parallel download errored: %s", v.ErrorMessage)
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("parallel download did not complete in time")
}
