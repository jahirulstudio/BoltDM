package main

import "testing"

func TestSanitizeFilename(t *testing.T) {
	cases := []struct{ in, want string }{
		{"../../evil.exe", "evil.exe"},
		{`C:\Windows\evil.exe`, "evil.exe"},
		{"CON.txt", "_CON.txt"},
		{"aux", "_aux"},
		{"report.pdf ", "report.pdf"},
		{"report.pdf...", "report.pdf"},
		{"a<b>c:d\"e|f?g*h.txt", "a_b_c_d_e_f_g_h.txt"},
		{"normal file.zip", "normal file.zip"},
		{"..", ""},
		{"", ""},
	}
	for _, c := range cases {
		if got := sanitizeFilename(c.in); got != c.want {
			t.Errorf("sanitizeFilename(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestRewriteDownloadURL(t *testing.T) {
	got := rewriteDownloadURL("https://www.dropbox.com/s/abc/file.zip?dl=0")
	want := "https://www.dropbox.com/s/abc/file.zip?dl=1"
	if got != want {
		t.Errorf("dropbox rewrite = %q, want %q", got, want)
	}
	other := "https://example.com/file.zip?dl=0"
	if rewriteDownloadURL(other) != other {
		t.Errorf("non-dropbox URL changed")
	}
}

func TestFilenameFromDisposition(t *testing.T) {
	got := filenameFromDisposition("attachment; filename*=UTF-8''%E0%A6%AC%E0%A6%BE%E0%A6%82%E0%A6%B2%E0%A6%BE.zip")
	if got != "বাংলা.zip" {
		t.Errorf("rfc5987 name = %q", got)
	}
	got2 := filenameFromDisposition(`attachment; filename="plain.zip"`)
	if got2 != "plain.zip" {
		t.Errorf("plain name = %q", got2)
	}
}

func TestRedactURL(t *testing.T) {
	if got := redactURL("https://cdn.example.com/file.zip?token=secret123&x=1"); got != "https://cdn.example.com/file.zip?…" {
		t.Errorf("redactURL signed: got %q", got)
	}
	if got := redactURL("https://example.com/file.zip"); got != "https://example.com/file.zip" {
		t.Errorf("redactURL plain: got %q", got)
	}
}

func TestRedactURLsInText(t *testing.T) {
	in := `Get "https://cdn.example.com/f.zip?token=abc&sig=xyz": dial timeout`
	got := redactURLsInText(in)
	if got != `Get "https://cdn.example.com/f.zip?…": dial timeout` {
		t.Errorf("redactURLsInText: got %q", got)
	}
}

func TestClampConnections(t *testing.T) {
	// aria2 rejects max-connection-per-server above 16.
	if got := clampConnections(32); got != 16 {
		t.Errorf("clampConnections(32) = %d, want 16", got)
	}
	if got := clampConnections(16); got != 16 {
		t.Errorf("clampConnections(16) = %d, want 16", got)
	}
	if got := clampConnections(0); got != 1 {
		t.Errorf("clampConnections(0) = %d, want 1", got)
	}
}

func TestSanitizeFilenameTrims(t *testing.T) {
	if got := sanitizeFilename("        [abc].mp4"); got != "[abc].mp4" {
		t.Errorf("sanitizeFilename leading spaces: got %q", got)
	}
	if got := sanitizeFilename("  name.zip  "); got != "name.zip" {
		t.Errorf("sanitizeFilename trim: got %q", got)
	}
}

func TestHostFolderNameMagnific(t *testing.T) {
	for _, u := range []string{"https://www.freepik.com/download/1", "https://www.magnific.com/download/1"} {
		if got := hostFolderName(u); got != "Magnific" {
			t.Errorf("hostFolderName(%q) = %q, want Magnific", u, got)
		}
	}
}
