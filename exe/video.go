package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------------------------------------------------------------- video jobs
// Video downloads run through yt-dlp (YouTube and other video sites) with
// ffmpeg merging separate video+audio streams. Jobs appear in the same
// download list as aria2 downloads, with gids prefixed "v-".

type videoJob struct {
	ID              string
	URL             string
	Title           string
	FormatSpec      string
	Height          int
	AudioOnly       bool
	Status          string // active, paused, complete, error
	Phase           string // "", "merging" (post-download work)
	Percent         float64
	SpeedBps        int64
	EtaSeconds      *int64
	DownloadedBytes int64
	TotalBytes      int64
	FilePath        string
	Error           string

	cmd         *exec.Cmd
	paused      bool
	cookiesFile string
	infoJSON    []byte // cached yt-dlp info from the formats step
	destPath    string
	lastErrLine string

	// Progress accounting across the separate video and audio streams
	// yt-dlp downloads before merging. yt-dlp reports downloaded_bytes
	// per stream and resets it when the next stream starts, and its
	// total_bytes is the current stream's total (or NA). totalHint is
	// the quality list's combined video+audio estimate. streamBase is
	// the bytes of streams already finished in this attempt.
	totalHint            int64
	streamBase           int64
	lastStreamDownloaded int64
	lastStreamTotal      int64

	// Merging latch: once every expected stream has been banked (or
	// yt-dlp prints its [Merger] line), the job is in ffmpeg's hands.
	// The phase then stays "merging" until the job completes or
	// errors; byte estimates overshoot and must not clear it.
	expectedStreams int
	bankedStreams   int
	mergingLatched  bool
}

// expectedStreamsFor counts the streams a format spec downloads:
// "bv*+ba/b" fetches video and audio separately (2), a combined or
// audio-only spec fetches one (1).
func expectedStreamsFor(spec string, audioOnly bool) int {
	if audioOnly {
		return 1
	}
	if strings.Contains(spec, "+") {
		return 2
	}
	return 1
}

var (
	videoMu   sync.Mutex
	videoJobs = map[string]*videoJob{}
	videoSeq  int
)

func writeCookiesFile(cookies, pageURL string) string {
	cookies = strings.TrimSpace(cookies)
	if cookies == "" {
		return ""
	}
	host := ""
	secure := "FALSE"
	if u, err := url.Parse(pageURL); err == nil {
		host = u.Hostname()
		if u.Scheme == "https" {
			secure = "TRUE"
		}
	}
	if host == "" {
		return ""
	}
	var b strings.Builder
	b.WriteString("# Netscape HTTP Cookie File\n")
	for _, pair := range strings.Split(cookies, ";") {
		pair = strings.TrimSpace(pair)
		if pair == "" {
			continue
		}
		name, value, ok := strings.Cut(pair, "=")
		if !ok {
			continue
		}
		// A cookie value must never break out of its line in the
		// cookie file (tab/newline injection).
		clean := func(s string) string {
			return strings.Map(func(r rune) rune {
				if r == '\t' || r == '\r' || r == '\n' {
					return -1
				}
				return r
			}, strings.TrimSpace(s))
		}
		fmt.Fprintf(&b, ".%s\tTRUE\t/\t%s\t9999999999\t%s\t%s\n",
			host, secure, clean(name), clean(value))
	}
	path := filepath.Join(dataDir, fmt.Sprintf("cookies-%d.txt", time.Now().UnixNano()))
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		return ""
	}
	return path
}

func ytdlpArgsBase(cookiesFile string) []string {
	args := []string{"--no-playlist", "--no-warnings", "--newline", "--windows-filenames"}
	if cookiesFile != "" {
		args = append(args, "--cookies", cookiesFile)
	}
	return args
}

func isYouTubeURL(raw string) bool {
	return strings.Contains(raw, "youtube.com/") || strings.Contains(raw, "youtu.be/")
}

// YouTube serves different format sets to different player clients, and
// any one client can come back empty or refuse the download. Asking
// several clients in one run merges their format lists, which covers
// everything from 144p to 2160p (4K) and survives single-client blocks.
func youtubeClientArgs() []string {
	return []string{"--extractor-args", "youtube:player_client=visionos,android_vr,ios,mweb,web_safari,tv_embedded"}
}

// ---------------------------------------------------------------- formats

type ytFormat struct {
	FormatID     string  `json:"format_id"`
	Ext          string  `json:"ext"`
	Height       int     `json:"height"`
	FPS          float64 `json:"fps"`
	VCodec       string  `json:"vcodec"`
	ACodec       string  `json:"acodec"`
	TBR          float64 `json:"tbr"`
	ABR          float64 `json:"abr"`
	FileSize     int64   `json:"filesize"`
	FileSizeAppr int64   `json:"filesize_approx"`
	Protocol     string  `json:"protocol"`
	FormatNote   string  `json:"format_note"`
}

func audioScore(f *ytFormat) float64 {
	score := f.ABR
	if strings.Contains(f.FormatID, "-drc") || strings.Contains(f.FormatNote, "DRC") {
		score -= 1000 // prefer the original audio over the DRC variant
	}
	return score
}

type ytInfo struct {
	Title    string     `json:"title"`
	Duration float64    `json:"duration"`
	Formats  []ytFormat `json:"formats"`
}

// friendlyVideoError turns raw yt-dlp output into a sentence a person
// can act on. The raw line stays in jdm.log.
func friendlyVideoError(raw string, waitErr error) string {
	lower := strings.ToLower(raw)
	switch {
	case strings.Contains(lower, "requested format is not available"), strings.Contains(lower, "no video formats found"):
		return "This video could not be downloaded in the chosen quality. Try Download best quality, or update the video engine from the tray."
	case strings.Contains(lower, "private video"), strings.Contains(lower, "video unavailable"), strings.Contains(lower, "this video is unavailable"), strings.Contains(lower, "removed by the uploader"):
		return "This video is private or unavailable."
	case strings.Contains(lower, "sign in to confirm your age"), strings.Contains(lower, "age-restricted"), strings.Contains(lower, "inappropriate for some users"):
		return "This video is age-restricted. Sign in to YouTube in Chrome, then try again."
	case strings.Contains(lower, "sign in to confirm"), strings.Contains(lower, "login required"), strings.Contains(lower, "members-only"), strings.Contains(lower, "join this channel"):
		return "This video needs a signed-in account. Sign in in Chrome, then try again."
	case strings.Contains(lower, "http error 403"), strings.Contains(lower, "forbidden"):
		return "The site blocked this download. Update the video engine from the tray (Update Video Engine), then try again."
	case strings.Contains(lower, "http error 429"), strings.Contains(lower, "too many requests"):
		return "The site is rate-limiting downloads right now. Wait a few minutes and try again."
	case strings.Contains(lower, "unable to download"), strings.Contains(lower, "network"), strings.Contains(lower, "timed out"), strings.Contains(lower, "connection"):
		return "Network problem while downloading. Check your connection and try again."
	case strings.Contains(lower, "not available in your country"), strings.Contains(lower, "blocked it in your country"), strings.Contains(lower, "geo"):
		return "This video is not available in your country."
	case strings.Contains(lower, "live event"), strings.Contains(lower, "is live"):
		return "This is a live stream. Live downloads are not supported yet."
	}
	if raw != "" {
		// Strip the "[youtube] id:" style prefix for readability.
		if i := strings.Index(raw, ": "); i >= 0 && strings.HasPrefix(raw, "[") {
			return raw[i+2:]
		}
		return raw
	}
	if waitErr != nil {
		return "Video download failed. Try again, or update the video engine from the tray."
	}
	return "Video download failed."
}

type qualityOption struct {
	Label       string `json:"label"`
	Height      int    `json:"height"`
	FormatSpec  string `json:"formatSpec"`
	Ext         string `json:"ext"`
	ApproxBytes int64  `json:"approxBytes"`
	AudioOnly   bool   `json:"audioOnly"`
}

func (f ytFormat) size() int64 {
	if f.FileSize > 0 {
		return f.FileSize
	}
	return f.FileSizeAppr
}

// Formats cache: the extension prefetches qualities when a video page
// loads, so clicking Download opens the list instantly instead of
// waiting for a fresh yt-dlp extraction (IDM feels instant because it
// sniffs media URLs; prefetch + cache closes that gap).
type formatsCacheEntry struct {
	title     string
	duration  float64
	qualities []qualityOption
	infoJSON  []byte // raw yt-dlp -J output, reused by the download
	at        time.Time
}

var (
	formatsCacheMu sync.Mutex
	formatsCache   = map[string]formatsCacheEntry{}
)

func formatsCacheKey(pageURL string) string {
	if id := youtubeVideoID(pageURL); id != "" {
		return "yt:" + id
	}
	return pageURL
}

func youtubeVideoID(raw string) string {
	for _, marker := range []string{"watch?v=", "youtu.be/", "/shorts/", "/live/", "/embed/"} {
		if i := strings.Index(raw, marker); i >= 0 {
			rest := raw[i+len(marker):]
			end := len(rest)
			for j, c := range rest {
				if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
					end = j
					break
				}
			}
			if end >= 6 {
				return rest[:end]
			}
		}
	}
	return ""
}

type formatsCall struct {
	done      chan struct{}
	title     string
	duration  float64
	qualities []qualityOption
	err       error
}

var (
	formatsInflightMu sync.Mutex
	formatsInflight   = map[string]*formatsCall{}
)

// fetchVideoFormats shares one in-flight extraction per video: the
// prefetch and a Download click moments later must not run two
// yt-dlp extractions for the same page.
func fetchVideoFormats(pageURL, cookies string) (title string, duration float64, qualities []qualityOption, err error) {
	key := formatsCacheKey(pageURL)
	formatsCacheMu.Lock()
	if entry, ok := formatsCache[key]; ok && time.Since(entry.at) < 15*time.Minute {
		formatsCacheMu.Unlock()
		return entry.title, entry.duration, entry.qualities, nil
	}
	formatsCacheMu.Unlock()

	formatsInflightMu.Lock()
	if call, ok := formatsInflight[key]; ok {
		formatsInflightMu.Unlock()
		<-call.done
		return call.title, call.duration, call.qualities, call.err
	}
	call := &formatsCall{done: make(chan struct{})}
	formatsInflight[key] = call
	formatsInflightMu.Unlock()
	defer func() {
		call.title, call.duration, call.qualities, call.err = title, duration, qualities, err
		formatsInflightMu.Lock()
		delete(formatsInflight, key)
		formatsInflightMu.Unlock()
		close(call.done)
	}()

	bin, err := ytdlpBinary()
	if err != nil {
		return "", 0, nil, err
	}
	cookiesFile := writeCookiesFile(cookies, pageURL)
	if cookiesFile != "" {
		defer os.Remove(cookiesFile)
	}

	// YouTube serves different format sets to different player clients, and
	// any one client can come back empty. Logged-in cookies can also make
	// every client return no formats for a public video, so try without
	// cookies first and keep cookies for the last attempts (they are only
	// needed for age-restricted or private videos).
	type formatAttempt struct {
		extraArgs  []string
		useCookies bool
	}
	attempts := []formatAttempt{{nil, false}, {nil, true}}
	if isYouTubeURL(pageURL) {
		attempts = []formatAttempt{
			{youtubeClientArgs(), false},
			{nil, false},
			{youtubeClientArgs(), true},
			{nil, true},
		}
	}

	var lastErr error
	for _, att := range attempts {
		cf := ""
		if att.useCookies {
			cf = cookiesFile
		}
		info, rawInfo, attemptErr := fetchVideoFormatsOnce(bin, cf, att.extraArgs, pageURL)
		if attemptErr != nil {
			lastErr = attemptErr
			continue
		}
		qualities = buildQualities(info.Formats)
		if len(qualities) > 0 {
			formatsCacheMu.Lock()
			formatsCache[key] = formatsCacheEntry{title: info.Title, duration: info.Duration, qualities: qualities, infoJSON: rawInfo, at: time.Now()}
			formatsCacheMu.Unlock()
			return info.Title, info.Duration, qualities, nil
		}
		lastErr = fmt.Errorf("no downloadable video found on this page")
		title, duration = info.Title, info.Duration
	}
	return title, duration, nil, lastErr
}

// ---------------------------------------------------------------- playlist

type playlistEntry struct {
	ID       string  `json:"id"`
	Title    string  `json:"title"`
	URL      string  `json:"url"`
	Duration float64 `json:"duration"`
}

type ytPlaylist struct {
	Title   string `json:"title"`
	Entries []struct {
		ID       string  `json:"id"`
		Title    string  `json:"title"`
		URL      string  `json:"url"`
		Duration float64 `json:"duration"`
	} `json:"entries"`
}

// playlistIDOf extracts a YouTube playlist id from a URL, if present.
func playlistIDOf(raw string) string {
	if !isYouTubeURL(raw) {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Query().Get("list")
}

// fetchPlaylist lists a playlist's videos without downloading them.
// A watch URL with a list parameter returns single-video JSON from
// yt-dlp, so fetch through the canonical playlist URL instead.
func fetchPlaylist(pageURL, cookies string) (string, []playlistEntry, error) {
	if id := playlistIDOf(pageURL); id != "" {
		pageURL = "https://www.youtube.com/playlist?list=" + id
	}
	bin, err := ytdlpBinary()
	if err != nil {
		return "", nil, err
	}
	cookiesFile := writeCookiesFile(cookies, pageURL)
	if cookiesFile != "" {
		defer os.Remove(cookiesFile)
	}
	attempts := [][]string{nil, youtubeClientArgs()}
	var lastErr error
	for _, extra := range attempts {
		for _, useCookies := range []bool{false, true} {
			cf := ""
			if useCookies {
				cf = cookiesFile
			}
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			args := ytdlpArgsBase(cf)
			args = append(args, extra...)
			args = append(args, "--flat-playlist", "--playlist-end", "200", "-J", "--", pageURL)
			cmd := exec.CommandContext(ctx, bin, args...)
			hideConsole(cmd)
			out, runErr := cmd.Output()
			cancel()
			if runErr != nil {
				lastErr = runErr
				continue
			}
			var pl ytPlaylist
			if err := json.Unmarshal(out, &pl); err != nil {
				lastErr = err
				continue
			}
			var entries []playlistEntry
			for _, e := range pl.Entries {
				entryURL := e.URL
				if entryURL == "" && e.ID != "" {
					entryURL = "https://www.youtube.com/watch?v=" + e.ID
				}
				if entryURL == "" {
					continue
				}
				entries = append(entries, playlistEntry{ID: e.ID, Title: e.Title, URL: entryURL, Duration: e.Duration})
			}
			if len(entries) > 0 {
				return pl.Title, entries, nil
			}
			lastErr = fmt.Errorf("no videos found in this playlist")
		}
	}
	return "", nil, lastErr
}

func fetchVideoFormatsOnce(bin, cookiesFile string, extraArgs []string, pageURL string) (*ytInfo, []byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	args := ytdlpArgsBase(cookiesFile)
	args = append(args, extraArgs...)
	args = append(args, "-J", "--", pageURL)
	cmd := exec.CommandContext(ctx, bin, args...)
	hideConsole(cmd)
	out, runErr := cmd.Output()
	if runErr != nil {
		msg := strings.TrimSpace(string(out))
		if exitErr, ok := runErr.(*exec.ExitError); ok {
			stderr := strings.TrimSpace(string(exitErr.Stderr))
			if stderr != "" {
				msg = stderr
			}
		}
		if msg == "" {
			msg = runErr.Error()
		}
		// Keep the last meaningful line for the user, without the raw
		// "ERROR: " prefix yt-dlp puts on it.
		lines := strings.Split(msg, "\n")
		for i := len(lines) - 1; i >= 0; i-- {
			if strings.TrimSpace(lines[i]) != "" {
				msg = strings.TrimSpace(lines[i])
				break
			}
		}
		return nil, nil, fmt.Errorf("%s", strings.TrimPrefix(msg, "ERROR: "))
	}

	var info ytInfo
	if err := json.Unmarshal(out, &info); err != nil {
		return nil, nil, fmt.Errorf("could not read video information")
	}
	return &info, out, nil
}

func buildQualities(formats []ytFormat) []qualityOption {
	var bestM4AAudio, bestAnyAudio *ytFormat
	byHeight := map[int]*ytFormat{}
	var heights []int

	for i := range formats {
		f := &formats[i]
		hasVideo := f.VCodec != "" && f.VCodec != "none"
		hasAudio := f.ACodec != "" && f.ACodec != "none"
		if !hasVideo && hasAudio {
			if bestAnyAudio == nil || audioScore(f) > audioScore(bestAnyAudio) {
				bestAnyAudio = f
			}
			if f.Ext == "m4a" && (bestM4AAudio == nil || audioScore(f) > audioScore(bestM4AAudio)) {
				bestM4AAudio = f
			}
			continue
		}
		if !hasVideo || f.Height <= 0 {
			continue
		}
		cur := byHeight[f.Height]
		if cur == nil {
			byHeight[f.Height] = f
			heights = append(heights, f.Height)
		} else if videoScore(f) > videoScore(cur) {
			byHeight[f.Height] = f
		}
	}

	sort.Sort(sort.Reverse(sort.IntSlice(heights)))
	var qualities []qualityOption
	for _, h := range heights {
		f := byHeight[h]
		hasAudio := f.ACodec != "" && f.ACodec != "none"
		spec := f.FormatID
		approx := f.size()
		ext := f.Ext
		if !hasAudio {
			audio := bestM4AAudio
			if f.Ext == "webm" && bestAnyAudio != nil {
				audio = bestAnyAudio
			}
			if audio == nil {
				audio = bestAnyAudio
			}
			if audio != nil {
				spec = f.FormatID + "+" + audio.FormatID
				approx += audio.size()
				ext = "mp4"
			}
		}
		label := fmt.Sprintf("%dp", h)
		if f.FPS >= 50 {
			label = fmt.Sprintf("%dp%d", h, int(f.FPS+0.5))
		}
		if h >= 2160 {
			label += " (4K)"
		} else if h >= 1440 {
			label += " (2K)"
		}
		qualities = append(qualities, qualityOption{
			Label: label, Height: h, FormatSpec: spec, Ext: ext, ApproxBytes: approx,
		})
	}

	if bestM4AAudio != nil || bestAnyAudio != nil {
		audio := bestM4AAudio
		if audio == nil {
			audio = bestAnyAudio
		}
		qualities = append(qualities, qualityOption{
			Label: "Audio (M4A)", FormatSpec: audio.FormatID, Ext: "m4a",
			ApproxBytes: audio.size(), AudioOnly: true,
		})
	}
	return qualities
}

func videoScore(f *ytFormat) float64 {
	score := f.TBR
	if f.Protocol == "https" {
		score += 100000
	}
	if f.Ext == "mp4" {
		score += 50000
	}
	if strings.HasPrefix(f.VCodec, "avc1") {
		score += 30000
	}
	return score
}

// ---------------------------------------------------------------- job runner

var (
	progressRe = regexp.MustCompile(`^JDM\|([^|]*)\|([^|]*)\|([^|]*)\|([^|]*)\|([^|]*)`)
	// aria2c progress line, e.g.
	// [#22b6f1 25MiB/153MiB(16%) CN:16 DL:3.2MiB ETA:39s]
	// Early lines can carry ETA:-- and streams without a known size
	// omit the /total(percent) part; both must still parse so the
	// popup shows live speed from the first second.
	aria2ProgressRe = regexp.MustCompile(`\[#[0-9a-fA-F]+ ([0-9.]+)([KMGT]?i?B)(?:/([0-9.]+)([KMGT]?i?B)\((\d+)%\))? CN:\d+ DL:([0-9.]+)([KMGT]?i?B)(?: ETA:([0-9hms]+|--))?\]`)
	destRe          = regexp.MustCompile(`^\[download\] Destination: (.+)$`)
	mergeRe         = regexp.MustCompile(`^\[Merger\] Merging formats into "(.+)"$`)
	extractRe       = regexp.MustCompile(`^\[ExtractAudio\]`)
)

func parseSpeed(s string) int64 {
	s = strings.TrimSpace(s)
	mult := float64(1)
	switch {
	case strings.HasSuffix(s, "GiB/s"):
		mult = 1024 * 1024 * 1024
	case strings.HasSuffix(s, "MiB/s"):
		mult = 1024 * 1024
	case strings.HasSuffix(s, "KiB/s"):
		mult = 1024
	case strings.HasSuffix(s, "B/s"):
		mult = 1
	default:
		return 0
	}
	num := strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(s, "GiB/s"), "MiB/s"), "KiB/s"), "B/s"))
	v, err := strconv.ParseFloat(num, 64)
	if err != nil {
		return 0
	}
	return int64(v * mult)
}

func parseETA(s string) *int64 {
	s = strings.TrimSpace(s)
	if s == "" || strings.EqualFold(s, "Unknown") || s == "--:--" {
		return nil
	}
	parts := strings.Split(s, ":")
	var total int64
	for _, p := range parts {
		n, err := strconv.ParseInt(p, 10, 64)
		if err != nil {
			return nil
		}
		total = total*60 + n
	}
	return &total
}

func startVideoJob(pageURL, formatSpec string, height int, audioOnly bool, cookies, titleHint string, totalHint int64) (*videoJob, error) {
	if _, err := ytdlpBinary(); err != nil {
		return nil, err
	}
	if formatSpec == "" {
		formatSpec = "bv*+ba/b"
	}
	videoMu.Lock()
	videoSeq++
	job := &videoJob{
		ID:         strconv.Itoa(videoSeq),
		URL:        pageURL,
		Title:      titleHint,
		FormatSpec: formatSpec,
		Height:     height,
		AudioOnly:  audioOnly,
		Status:     "active",
		TotalBytes: totalHint,
		totalHint:  totalHint,
	}
	if job.Title == "" {
		job.Title = "Video download"
	}
	job.cookiesFile = writeCookiesFile(cookies, pageURL)
	// Reuse the formats step's extraction: downloading with
	// --load-info-json skips the second 5-10s extraction.
	formatsCacheMu.Lock()
	if entry, ok := formatsCache[formatsCacheKey(pageURL)]; ok && time.Since(entry.at) < 15*time.Minute {
		job.infoJSON = entry.infoJSON
	}
	formatsCacheMu.Unlock()
	videoJobs[job.ID] = job
	videoMu.Unlock()

	go runVideoJob(job)
	saveVideoJobs()
	return job, nil
}

// Video jobs persist across app restarts, like IDM's queue: a paused
// or unfinished video download is still listed (and resumable) after
// BoltDM or the PC restarts. Cookies are never persisted; a resumed
// job runs the no-cookies attempts first, which is the normal path.
type persistedVideoJob struct {
	ID              string  `json:"id"`
	URL             string  `json:"url"`
	Title           string  `json:"title"`
	FormatSpec      string  `json:"formatSpec"`
	Height          int     `json:"height"`
	AudioOnly       bool    `json:"audioOnly"`
	Status          string  `json:"status"`
	Percent         float64 `json:"percent"`
	DownloadedBytes int64   `json:"downloadedBytes"`
	TotalBytes      int64   `json:"totalBytes"`
	TotalHint       int64   `json:"totalHint"`
	FilePath        string  `json:"filePath"`
	Error           string  `json:"error"`
}

func videoJobsPath() string {
	return filepath.Join(dataDir, "video-jobs.json")
}

func saveVideoJobs() {
	videoMu.Lock()
	list := make([]persistedVideoJob, 0, len(videoJobs))
	for _, job := range videoJobs {
		list = append(list, persistedVideoJob{
			ID: job.ID, URL: job.URL, Title: job.Title,
			FormatSpec: job.FormatSpec, Height: job.Height,
			AudioOnly: job.AudioOnly,
			Status:    job.Status, Percent: job.Percent,
			DownloadedBytes: job.DownloadedBytes,
			TotalBytes:      job.TotalBytes, TotalHint: job.totalHint,
			FilePath: job.FilePath, Error: job.Error,
		})
	}
	videoMu.Unlock()
	data, err := json.Marshal(list)
	if err != nil {
		return
	}
	tmp := videoJobsPath() + ".tmp"
	if os.WriteFile(tmp, data, 0o600) == nil {
		_ = os.Rename(tmp, videoJobsPath())
	}
}

func loadVideoJobs() {
	data, err := os.ReadFile(videoJobsPath())
	if err != nil {
		return
	}
	var list []persistedVideoJob
	if json.Unmarshal(data, &list) != nil {
		return
	}
	videoMu.Lock()
	defer videoMu.Unlock()
	for _, p := range list {
		job := &videoJob{
			ID: p.ID, URL: p.URL, Title: p.Title,
			FormatSpec: p.FormatSpec, Height: p.Height,
			AudioOnly: p.AudioOnly,
			Status:    p.Status, Percent: p.Percent,
			DownloadedBytes: p.DownloadedBytes,
			TotalBytes:      p.TotalBytes, totalHint: p.TotalHint,
			FilePath: p.FilePath, Error: p.Error,
		}
		switch job.Status {
		case "active":
			// Was mid-transfer when the app stopped: resumable.
			job.Status = "paused"
			job.paused = true
		case "paused":
			job.paused = true
		case "complete":
			if resolved := resolveVideoFilePath(job.FilePath); resolved != "" {
				job.FilePath = resolved
			} else {
				job.Status = "error"
				job.Error = "The downloaded file is missing."
			}
		}
		videoJobs[job.ID] = job
		if n, err := strconv.Atoi(job.ID); err == nil && n > videoSeq {
			videoSeq = n
		}
	}
	if len(list) > 0 {
		log.Printf("restored %d video jobs from previous run", len(list))
	}
}

type videoAttempt struct {
	spec        string
	extraArgs   []string
	useCookies  bool
	useInfoJSON bool
}

func (job *videoJob) attempts() []videoAttempt {
	heightSpec := "bv*+ba/b"
	if job.Height > 0 {
		heightSpec = fmt.Sprintf("bv*[height<=%d]+ba/b[height<=%d]", job.Height, job.Height)
	}
	if job.AudioOnly {
		heightSpec = "ba[ext=m4a]/ba/b"
	}
	// No-cookies attempts first: logged-in cookies can make YouTube return
	// no formats for a public video ("Requested format is not available"
	// on every attempt). Cookies stay as the last resort for videos that
	// need a login.
	var attempts []videoAttempt
	if len(job.infoJSON) > 0 {
		// Fast path first: the formats step already extracted
		// everything. If its stream URLs have expired, the
		// normal attempts below re-extract.
		attempts = append(attempts, videoAttempt{spec: heightSpec, useInfoJSON: true})
	}
	if isYouTubeURL(job.URL) {
		attempts = append(attempts,
			videoAttempt{spec: heightSpec, extraArgs: youtubeClientArgs()},
			videoAttempt{spec: job.FormatSpec, extraArgs: youtubeClientArgs()},
			videoAttempt{spec: heightSpec, extraArgs: nil},
			videoAttempt{spec: heightSpec, extraArgs: youtubeClientArgs(), useCookies: true},
			videoAttempt{spec: heightSpec, extraArgs: nil, useCookies: true},
		)
		return attempts
	}
	attempts = append(attempts,
		videoAttempt{spec: heightSpec, extraArgs: nil},
		videoAttempt{spec: job.FormatSpec, extraArgs: nil},
		videoAttempt{spec: heightSpec, extraArgs: nil, useCookies: true},
	)
	return attempts
}

// videoSem caps simultaneous video downloads so a playlist does not
// start twenty transfers at once.
var videoSem = make(chan struct{}, 2)

func runVideoJob(job *videoJob) {
	videoSem <- struct{}{}
	defer func() { <-videoSem }()
	// A pause that arrived while this job waited for a slot must
	// win: do not start downloading a paused job.
	videoMu.Lock()
	paused := job.paused || job.Status == "paused"
	videoMu.Unlock()
	if paused {
		return
	}
	attempts := job.attempts()
	for i, att := range attempts {
		outcome := runVideoAttempt(job, att)
		if outcome == "complete" {
			return
		}
		if outcome != "error" {
			return
		}
		videoMu.Lock()
		paused := job.paused
		videoMu.Unlock()
		if paused {
			return
		}
		if i < len(attempts)-1 {
			log.Printf("video job %s attempt %d failed, retrying with fallback", job.ID, i+1)
		}
	}
}

// runVideoAttempt runs one yt-dlp invocation. It returns "complete",
// "paused", or "error" and updates the job state accordingly.
func runVideoAttempt(job *videoJob, att videoAttempt) string {
	bin, err := ytdlpBinary()
	if err != nil {
		videoMu.Lock()
		job.Status = "error"
		job.Error = err.Error()
		videoMu.Unlock()
		return "error"
	}
	ffmpegPath, _ := ffmpegBinary()

	s := getSettings()
	ensureDir(s.DownloadDir)
	destDir := categoryDirFor(s.DownloadDir, "video.mp4", "", true, job.URL)
	if job.AudioOnly {
		destDir = categoryDirFor(s.DownloadDir, "audio.m4a", "", false, job.URL)
	}
	// Trim very long titles so the full path stays well inside
	// Windows limits.
	outTemplate := filepath.Join(destDir, "%(title).120B [%(id)s].%(ext)s")

	cookiesFile := ""
	if att.useCookies {
		cookiesFile = job.cookiesFile
	}
	args := ytdlpArgsBase(cookiesFile)
	args = append(args, att.extraArgs...)
	args = append(args,
		"--newline",
		"--progress",
		"--progress-template", "download:JDM|%(progress._percent_str)s|%(progress._speed_str)s|%(progress._eta_str)s|%(progress.downloaded_bytes)s|%(progress.total_bytes)s",
		"--print", "after_move:JDMFILE|%(filepath)s",
		"-o", outTemplate,
	)
	// IDM-style segmented download: hand the actual transfer to aria2c
	// with 16 connections per stream. A single connection crawls at a
	// fraction of the line speed on YouTube's servers; 16 segments is
	// what makes IDM fast. Progress arrives as aria2c's own [#...]
	// lines, parsed in handleVideoLine. Fragmented formats also get
	// concurrent fragment downloads. --http-chunk-size defeats
	// YouTube's per-connection throttling on progressive streams.
	args = append(args, "--http-chunk-size", "10M")
	if aria2Path, err := aria2Binary(); err == nil {
		aria2Args := "aria2c:-x 16 -s 16 -k 1M --min-split-size=1M --continue=true --file-allocation=none --console-log-level=warn --summary-interval=1"
		args = append(args,
			"--external-downloader", aria2Path,
			"--external-downloader-args", aria2Args,
			"--concurrent-fragments", "32",
		)
	}
	if ffmpegPath != "" {
		args = append(args, "--ffmpeg-location", ffmpegPath)
	}
	if job.AudioOnly {
		args = append(args, "-f", att.spec)
	} else if job.AudioOnly {
		args = append(args, "-f", att.spec)
	} else {
		args = append(args, "-f", att.spec, "--merge-output-format", "mp4")
	}
	if att.useInfoJSON && len(job.infoJSON) > 0 {
		infoPath := filepath.Join(dataDir, "video-info-"+job.ID+".json")
		if err := os.WriteFile(infoPath, job.infoJSON, 0o600); err == nil {
			defer os.Remove(infoPath)
			args = append(args, "--load-info-json", infoPath)
		} else {
			args = append(args, "--", job.URL)
		}
	} else {
		args = append(args, "--", job.URL)
	}

	cmd := exec.Command(bin, args...)
	hideConsole(cmd)
	stdout, _ := cmd.StdoutPipe()
	stderr, _ := cmd.StderrPipe()

	videoMu.Lock()
	if job.paused {
		// Paused after the slot check but before the engine
		// started: honor the pause instead of clearing it.
		job.Status = "paused"
		videoMu.Unlock()
		saveVideoJobs()
		return "paused"
	}
	job.cmd = cmd
	job.Status = "active"
	job.Error = ""
	job.lastErrLine = ""
	job.streamBase = 0
	job.lastStreamDownloaded = 0
	job.lastStreamTotal = 0
	job.Phase = ""
	job.bankedStreams = 0
	job.mergingLatched = false
	job.expectedStreams = expectedStreamsFor(att.spec, job.AudioOnly)
	// Keep the last shown bytes/percent across a resume: the first
	// progress line of the new attempt reports cumulative bytes
	// (aria2c and yt-dlp both count the resumed portion), so the
	// popup holds its place instead of flashing back to 0%.
	if job.TotalBytes <= 0 {
		job.TotalBytes = job.totalHint
	}
	videoMu.Unlock()

	if err := cmd.Start(); err != nil {
		videoMu.Lock()
		job.Status = "error"
		job.Error = "video engine failed to start: " + err.Error()
		job.cmd = nil
		videoMu.Unlock()
		return "error"
	}

	scan := func(r *bufio.Reader) {
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc.Scan() {
			line := sc.Text()
			handleVideoLine(job, line)
		}
	}
	doneScan := make(chan struct{}, 2)
	go func() { scan(bufio.NewReader(stdout)); doneScan <- struct{}{} }()
	go func() { scan(bufio.NewReader(stderr)); doneScan <- struct{}{} }()

	waitErr := cmd.Wait()
	<-doneScan
	<-doneScan

	videoMu.Lock()
	job.cmd = nil
	wasPaused := job.paused
	outcome := "complete"
	if wasPaused {
		job.Status = "paused"
		job.Phase = ""
		job.SpeedBps = 0
		outcome = "paused"
	} else if waitErr != nil {
		job.Status = "error"
		job.Phase = ""
		if job.lastErrLine != "" {
			log.Printf("video job %s failed: %s", job.ID, redactURLsInText(job.lastErrLine))
		}
		job.Error = friendlyVideoError(job.lastErrLine, waitErr)
		job.SpeedBps = 0
		outcome = "error"
	} else {
		job.Status = "complete"
		job.Phase = ""
		job.Percent = 100
		job.SpeedBps = 0
		zero := int64(0)
		job.EtaSeconds = &zero
		if job.FilePath == "" {
			job.FilePath = job.destPath
		}
		// The merged file can carry a different extension than the
		// per-stream destination yt-dlp printed, and the size
		// estimate is only an estimate. Resolve the real file and
		// report its real size so the completed row and the Open
		// File / Open Folder actions point at the truth.
		if resolved := resolveVideoFilePath(job.FilePath); resolved != "" {
			job.FilePath = resolved
			if info, err := os.Stat(resolved); err == nil {
				job.TotalBytes = info.Size()
				job.DownloadedBytes = info.Size()
			}
		}
		// yt-dlp titles can start with spaces, leaving files like
		// "        [id].mp4" that Explorer actions handle badly.
		// Trim leading/trailing spaces and dots from the final name.
		if job.FilePath != "" {
			dir, base := filepath.Dir(job.FilePath), filepath.Base(job.FilePath)
			if clean := strings.Trim(base, " ."); clean != "" && clean != base {
				target := filepath.Join(dir, clean)
				if _, err := os.Stat(target); os.IsNotExist(err) {
					if err := os.Rename(job.FilePath, target); err == nil {
						job.FilePath = target
					}
				}
			}
		}
		if job.cookiesFile != "" {
			os.Remove(job.cookiesFile)
			job.cookiesFile = ""
		}
	}
	videoMu.Unlock()
	saveVideoJobs()
	log.Printf("video job %s attempt finished with status %s", job.ID, outcome)
	return outcome
}

// resolveVideoFilePath finds the finished file for a path yt-dlp
// reported. Merging renames per-stream files ("Title.f137.mp4" plus
// "Title.f140.m4a" become "Title.mp4"), and post-processing can change
// the extension, so try the reported path, the same name without the
// ".f<format>" infix, and common media extensions. Returns "" when
// nothing exists on disk.
func resolveVideoFilePath(p string) string {
	if p == "" {
		return ""
	}
	if _, err := os.Stat(p); err == nil {
		return p
	}
	dir := filepath.Dir(p)
	base := filepath.Base(p)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if i := strings.LastIndex(stem, ".f"); i > 0 {
		stem = stem[:i]
	}
	for _, e := range []string{".mp4", ".mkv", ".webm", ".m4a", ".mp3", ".mov"} {
		candidate := filepath.Join(dir, stem+e)
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}
	return ""
}

// applyProgress folds one stream progress report into the job's overall
// progress (banking finished streams so video+audio counts stay honest).
// downloaded/total of -1 mean "not reported".
func applyProgress(job *videoJob, streamPct float64, speedBps int64, eta *int64, downloaded, total int64) {
	videoMu.Lock()
	defer videoMu.Unlock()
	job.SpeedBps = speedBps
	job.EtaSeconds = eta
	if downloaded >= 0 {
		n := downloaded
		// A drop in downloaded_bytes means yt-dlp finished one
		// stream (the video) and started the next (the audio).
		// Bank the finished stream's bytes so the overall count
		// keeps growing instead of resetting.
		if n < job.lastStreamDownloaded/2 && job.lastStreamDownloaded > 0 {
			banked := job.lastStreamTotal
			if job.lastStreamDownloaded > banked {
				banked = job.lastStreamDownloaded
			}
			job.streamBase += banked
			job.lastStreamTotal = 0
			job.bankedStreams++
		}
		job.lastStreamDownloaded = n
		job.DownloadedBytes = job.streamBase + n
	}
	if total > 0 {
		job.lastStreamTotal = total
	}
	// Overall total: the combined video+audio estimate when we
	// have one, otherwise finished streams plus the current
	// stream's total. Never let the total sit below the bytes
	// already downloaded, which is what produced percentages
	// far past 100 in v2.1.3.
	overall := job.totalHint
	if job.lastStreamTotal > 0 {
		if candidate := job.streamBase + job.lastStreamTotal; candidate > overall {
			overall = candidate
		}
	}
	if overall > 0 && job.DownloadedBytes > overall {
		overall = job.DownloadedBytes
	}
	job.TotalBytes = overall
	if overall > 0 {
		pct := float64(job.DownloadedBytes) / float64(overall) * 100
		if pct > 99.9 {
			pct = 99.9
		}
		job.Percent = pct
		// Merging latch: when every expected stream is banked and
		// the last stream's bytes are complete (or the byte total
		// is reached), ffmpeg owns the job. Latch the phase and
		// never clear it on estimate movement: format size
		// estimates overshoot, which used to flip the phase back
		// off within a second and leave the popup stuck at 99%.
		streamDone := job.lastStreamTotal > 0 && job.lastStreamDownloaded >= job.lastStreamTotal
		allStreamsDone := job.expectedStreams > 0 && job.bankedStreams >= job.expectedStreams-1 && (streamDone || job.Percent >= 99)
		byteDone := job.DownloadedBytes >= overall && (job.lastStreamTotal == 0 || streamDone)
		if (allStreamsDone || byteDone) && job.Status == "active" && !job.AudioOnly {
			job.mergingLatched = true
		}
		if job.mergingLatched && job.Status == "active" {
			job.Phase = "merging"
			job.SpeedBps = 0
			job.EtaSeconds = nil
			job.Percent = 99.9
		}
		// yt-dlp's ETA covers only the current stream; the
		// overall ETA from speed and remaining bytes is the
		// honest one for the popup.
		if job.SpeedBps > 0 && overall > job.DownloadedBytes {
			eta := (overall - job.DownloadedBytes) / job.SpeedBps
			job.EtaSeconds = &eta
		}
	} else {
		// No size known at all: show the current stream's own
		// percent, capped so it never claims completion early.
		if streamPct > 99.9 {
			streamPct = 99.9
		}
		job.Percent = streamPct
		if job.expectedStreams > 0 && job.bankedStreams >= job.expectedStreams-1 && streamPct >= 99.9 && job.Status == "active" && !job.AudioOnly {
			job.mergingLatched = true
		}
		if job.mergingLatched && job.Status == "active" {
			job.Phase = "merging"
			job.SpeedBps = 0
			job.EtaSeconds = nil
			job.Percent = 99.9
		}
	}
}

// parseAria2Size converts an aria2c size like 3.2MiB or 240KiB to bytes.
func parseAria2Size(num, unit string) int64 {
	v, err := strconv.ParseFloat(num, 64)
	if err != nil || v < 0 {
		return -1
	}
	mult := float64(1)
	switch strings.ToUpper(unit) {
	case "KB", "KIB":
		mult = 1024
	case "MB", "MIB":
		mult = 1024 * 1024
	case "GB", "GIB":
		mult = 1024 * 1024 * 1024
	case "TB", "TIB":
		mult = 1024 * 1024 * 1024 * 1024
	}
	return int64(v * mult)
}

// parseAria2ETA converts an aria2c ETA like 2m5s, 39s or 1h2m3s to seconds.
func parseAria2ETA(s string) (int64, bool) {
	var total int64
	num := ""
	flush := func(unit byte) bool {
		if num == "" {
			return false
		}
		n, err := strconv.ParseInt(num, 10, 64)
		if err != nil {
			return false
		}
		switch unit {
		case 'h':
			total += n * 3600
		case 'm':
			total += n * 60
		case 's':
			total += n
		default:
			return false
		}
		num = ""
		return true
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= '0' && c <= '9' {
			num += string(c)
		} else if !flush(c) {
			return 0, false
		}
	}
	if num != "" {
		return 0, false
	}
	return total, true
}

func handleVideoLine(job *videoJob, line string) {
	if m := progressRe.FindStringSubmatch(line); m != nil {
		pctText := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(m[1]), "%"))
		streamPct, _ := strconv.ParseFloat(pctText, 64)
		downloaded, total := int64(-1), int64(-1)
		if n, err := strconv.ParseInt(strings.TrimSpace(m[4]), 10, 64); err == nil && n >= 0 {
			downloaded = n
		}
		if n, err := strconv.ParseInt(strings.TrimSpace(m[5]), 10, 64); err == nil && n > 0 {
			total = n
		}
		applyProgress(job, streamPct, parseSpeed(m[2]), parseETA(m[3]), downloaded, total)
		return
	}
	if m := aria2ProgressRe.FindStringSubmatch(line); m != nil {
		downloaded := parseAria2Size(m[1], m[2])
		total := parseAria2Size(m[3], m[4])
		streamPct, _ := strconv.ParseFloat(m[5], 64)
		speed := parseAria2Size(m[6], m[7])
		var eta *int64
		if m[8] != "" {
			if secs, ok := parseAria2ETA(m[8]); ok {
				eta = &secs
			}
		}
		applyProgress(job, streamPct, speed, eta, downloaded, total)
		return
	}
	if strings.HasPrefix(line, "JDMFILE|") {
		videoMu.Lock()
		job.FilePath = strings.TrimSpace(strings.TrimPrefix(line, "JDMFILE|"))
		if job.Title == "Video download" && job.FilePath != "" {
			job.Title = baseName(job.FilePath)
		}
		videoMu.Unlock()
		return
	}
	if m := destRe.FindStringSubmatch(line); m != nil {
		videoMu.Lock()
		newDest := strings.TrimSpace(m[1])
		// A second Destination with a different path means the
		// previous stream finished and the next one started.
		if job.destPath != "" && newDest != job.destPath && job.bankedStreams < job.expectedStreams-1 {
			job.bankedStreams++
		}
		job.destPath = newDest
		if job.Title == "Video download" {
			job.Title = baseName(job.destPath)
		}
		videoMu.Unlock()
		return
	}
	if (strings.Contains(line, "[Merger]") || strings.Contains(line, "Merging formats")) && mergeRe.FindStringSubmatch(line) == nil {
		videoMu.Lock()
		job.mergingLatched = true
		job.Phase = "merging"
		job.SpeedBps = 0
		job.EtaSeconds = nil
		videoMu.Unlock()
		return
	}
	if m := mergeRe.FindStringSubmatch(line); m != nil {
		videoMu.Lock()
		job.destPath = strings.TrimSpace(m[1])
		// The transfer is done; ffmpeg is joining video and audio.
		// No progress lines arrive during this, so say so plainly
		// instead of leaving the last speed frozen on screen.
		job.mergingLatched = true
		job.Phase = "merging"
		job.SpeedBps = 0
		job.EtaSeconds = nil
		videoMu.Unlock()
		return
	}
	if strings.HasPrefix(line, "ERROR:") {
		videoMu.Lock()
		job.lastErrLine = strings.TrimSpace(strings.TrimPrefix(line, "ERROR:"))
		videoMu.Unlock()
	}
}

// clearVideoHistory drops finished video jobs (complete/error) from
// the list. Downloaded files stay on disk.
func clearVideoHistory() int {
	videoMu.Lock()
	removed := 0
	for id, job := range videoJobs {
		if job.Status == "complete" || job.Status == "error" {
			delete(videoJobs, id)
			removed++
		}
	}
	videoMu.Unlock()
	if removed > 0 {
		saveVideoJobs()
	}
	return removed
}

// stopAllVideoJobs pauses every running video job and kills its
// process tree, used on app shutdown so no engine process is
// orphaned.
func stopAllVideoJobs() {
	videoMu.Lock()
	var cmds []*exec.Cmd
	for _, job := range videoJobs {
		if job.Status == "active" {
			job.paused = true
			job.Status = "paused"
			job.Phase = ""
			job.SpeedBps = 0
			if job.cmd != nil {
				cmds = append(cmds, job.cmd)
			}
		}
	}
	videoMu.Unlock()
	for _, cmd := range cmds {
		if cmd.Process != nil {
			_ = killProcessTree(cmd)
		}
	}
	saveVideoJobs()
}

func videoJobAction(id, action string, deleteFile bool) error {
	videoMu.Lock()
	job := videoJobs[id]
	videoMu.Unlock()
	if job == nil {
		return fmt.Errorf("video download not found")
	}
	switch action {
	case "pause":
		videoMu.Lock()
		job.paused = true
		cmd := job.cmd
		videoMu.Unlock()
		if cmd != nil && cmd.Process != nil {
			_ = killProcessTree(cmd)
		}
		videoMu.Lock()
		job.Status = "paused"
		job.Phase = ""
		job.SpeedBps = 0
		videoMu.Unlock()
		saveVideoJobs()
		return nil
	case "resume":
		// Pause kills the engine process, but the attempt goroutine needs
		// a moment to reap it and clear job.cmd. A Resume clicked inside
		// that window must wait for the reap and then start, not quietly
		// do nothing and leave the job paused.
		deadline := time.Now().Add(5 * time.Second)
		for {
			videoMu.Lock()
			running := job.cmd != nil
			status := job.Status
			videoMu.Unlock()
			if !running {
				if status == "paused" || status == "error" {
					videoMu.Lock()
					job.paused = false
					job.Status = "active"
					videoMu.Unlock()
					go runVideoJob(job)
				}
				return nil
			}
			if time.Now().After(deadline) {
				return nil
			}
			time.Sleep(100 * time.Millisecond)
		}
	case "remove":
		videoMu.Lock()
		job.paused = true
		cmd := job.cmd
		filePath := job.FilePath
		if filePath == "" {
			filePath = job.destPath
		}
		cookiesFile := job.cookiesFile
		delete(videoJobs, id)
		videoMu.Unlock()
		if cmd != nil && cmd.Process != nil {
			_ = killProcessTree(cmd)
		}
		if cookiesFile != "" {
			os.Remove(cookiesFile)
		}
		if deleteFile && filePath != "" {
			os.Remove(filePath)
			os.Remove(filePath + ".part")
			os.Remove(filePath + ".ytdl")
		}
		saveVideoJobs()
		return nil
	}
	return fmt.Errorf("unknown action")
}

func videoJobsAsViews() []downloadView {
	videoMu.Lock()
	defer videoMu.Unlock()
	var views []downloadView
	// Newest first.
	ids := make([]int, 0, len(videoJobs))
	for id := range videoJobs {
		n, _ := strconv.Atoi(id)
		ids = append(ids, n)
	}
	sort.Sort(sort.Reverse(sort.IntSlice(ids)))
	for _, n := range ids {
		job := videoJobs[strconv.Itoa(n)]
		if job == nil {
			continue
		}
		status := job.Status
		if status == "active" {
			status = "active"
		}
		views = append(views, downloadView{
			GID:             "v-" + job.ID,
			Name:            job.Title,
			URL:             job.URL,
			Status:          status,
			Phase:           job.Phase,
			TotalLength:     job.TotalBytes,
			CompletedLength: job.DownloadedBytes,
			Percent:         job.Percent,
			DownloadSpeed:   job.SpeedBps,
			EtaSeconds:      job.EtaSeconds,
			Dir:             getSettings().DownloadDir,
			FilePath:        job.FilePath,
			ErrorMessage:    job.Error,
		})
	}
	return views
}

func updateVideoEngine() (string, error) {
	bin, err := ytdlpBinary()
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-U")
	hideConsole(cmd)
	out, runErr := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	lines := strings.Split(text, "\n")
	var tail []string
	for i := len(lines) - 1; i >= 0 && len(tail) < 3; i-- {
		if strings.TrimSpace(lines[i]) != "" {
			tail = append([]string{strings.TrimSpace(lines[i])}, tail...)
		}
	}
	summary := strings.Join(tail, " ")
	if runErr != nil {
		return summary, runErr
	}
	log.Printf("video engine update: %s", summary)
	return summary, nil
}

var videoPagePatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)youtube\.com/(watch|shorts|live)`),
	regexp.MustCompile(`(?i)youtu\.be/`),
	regexp.MustCompile(`(?i)vimeo\.com/\d+`),
	regexp.MustCompile(`(?i)facebook\.com/.+/(videos|reel)/`),
	regexp.MustCompile(`(?i)instagram\.com/(reel|p|tv)/`),
	regexp.MustCompile(`(?i)(twitter\.com|x\.com)/.+/status/`),
	regexp.MustCompile(`(?i)tiktok\.com/.+/video/`),
	regexp.MustCompile(`(?i)dailymotion\.com/video/`),
	// File-host pages the video engine can resolve to a direct
	// file (designer asset sites): Google Drive share pages,
	// MediaFire file pages, GoFile share pages.
	regexp.MustCompile(`(?i)drive\.google\.com/(file|drive/folders)/`),
	regexp.MustCompile(`(?i)mediafire\.com/file/`),
	regexp.MustCompile(`(?i)gofile\.io/d/`),
}

func isVideoPageURL(raw string) bool {
	for _, p := range videoPagePatterns {
		if p.MatchString(raw) {
			return true
		}
	}
	return false
}
