package commands

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"nyxbot-go/internal/logger"
)

// sanitizePlayTerm keeps only characters that are safe in a yt-dlp search
// term. Shell metacharacters and control characters are removed entirely, so
// the value can only ever be a plain search string.
func sanitizePlayTerm(s string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(s) {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' ||
			r == ' ' || r == '-' || r == '_' || r == '?' || r == '!' || r == '.' ||
			r == ',' || r == ':' || r == '/' || r == '@' || r == '#' || r == '%' ||
			r == '(' || r == ')' || r == '&' || r == '=' || r == '+' {
			b.WriteRune(r)
		}
	}
	out := strings.Join(strings.Fields(b.String()), " ")
	if len(out) > 200 {
		out = out[:200]
	}
	return out
}

// SearchYouTubeIDViaYtDlp falls back to yt-dlp when the YouTube search HTML
// changes and the regex scrape stops matching. exec.Command passes every
// argument directly to the process; there is no shell involved.
func SearchYouTubeIDViaYtDlp(query string) (string, error) {
	term := fmt.Sprintf("ytsearch1:%s", sanitizePlayTerm(query))
	args := []string{}
	if ytdlpProxy := strings.TrimSpace(os.Getenv("YTDLP_PROXY")); ytdlpProxy != "" {
		args = append(args, "--proxy", ytdlpProxy)
	}
	args = append(args, "--flat-playlist", "--print", "%(id)s", term)
	out, err := exec.Command("yt-dlp", args...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("yt-dlp search: %v: %s", err, strings.TrimSpace(string(out)))
	}
	for _, line := range strings.Fields(strings.TrimSpace(string(out))) {
		if len(line) == 11 {
			return line, nil
		}
	}
	return "", fmt.Errorf("vídeo não encontrado")
}

// FindAudioFromYtDlp retries across YouTube player clients; each can fail
// independently due to bot checks or signature changes.
func FindAudioFromYtDlp(rootDir, query string) ([]byte, error) {
	if os.Getenv("COBALT_API_URL") != "" && strings.HasPrefix(query, "http") {
		if mp3, err := DownloadCobalt(query, true, 25*1024*1024); err == nil && len(mp3) > 1024 {
			return mp3, nil
		} else if err != nil {
			logger.Yellow("[Cobalt] fallback para yt-dlp: %v", err)
		}
	}
	if rapidKey := os.Getenv("RAPIDAPI_KEY"); rapidKey != "" {
		if mp3, err := downloadRapidYouTubeMP36(rapidKey, query); err == nil && len(mp3) > 1024 {
			return mp3, nil
		}
	}
	_ = UpdateYtDlp()
	term := sanitizePlayTerm(query)
	cookieArgs := resolveCookieArgs(rootDir)

	clients := []string{"web", "android", "tv_embedded"}
	if len(cookieArgs) == 0 {
		clients = append(clients, "ios")
	}

	runYtDlp := func(a []string) ([]byte, error) {
		cctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		return exec.CommandContext(cctx, "yt-dlp", a...).CombinedOutput()
	}

	ytdlpProxy := strings.TrimSpace(os.Getenv("YTDLP_PROXY"))

	var lastErr error
	for _, client := range clients {
		outTmpl := filepath.Join(rootDir, "temp", fmt.Sprintf("play_%d.%%(ext)s", time.Now().UnixNano()))
		args := append([]string{}, cookieArgs...)
		if ytdlpProxy != "" {
			args = append(args, "--proxy", ytdlpProxy)
		}
		args = append(args, "--remote-components", "ejs:github", "--socket-timeout", "10", "--retries", "1", "--extractor-retries", "1",
			"--extractor-args", "youtube:player_client="+client,
			"-f", "bestaudio/best", "-x", "--audio-format", "mp3", "--max-filesize", "25M",
			"-o", outTmpl, term)
		out, err := runYtDlp(args)
		if err != nil && isYtDlpRetryableError(string(out)) {
			if px := ytProxyPool.NextProxy(); px != "" {
				pxArgs := append([]string{"--proxy", px}, args...)
				if pxOut, pxErr := runYtDlp(pxArgs); pxErr == nil {
					out, err = pxOut, nil
				} else {
					ytProxyPool.MarkBad(px)
				}
			}
		}
		if err == nil {
			pattern := strings.Replace(outTmpl, "%(ext)s", "*", 1)
			matches, _ := filepath.Glob(pattern)
			if len(matches) > 0 {
				data, rerr := os.ReadFile(matches[0])
				os.Remove(matches[0])
				if rerr == nil && len(data) > 0 {
					return data, nil
				}
				lastErr = rerr
			} else {
				lastErr = fmt.Errorf("arquivo de áudio não encontrado")
			}
			continue
		}
		lastErr = fmt.Errorf("player_client=%s: %v: %s", client, err, strings.TrimSpace(string(out)))
	}
	if rapidKey := os.Getenv("RAPIDAPI_KEY"); rapidKey != "" && strings.HasPrefix(term, "http") {
		if rawVid, isImg, err := downloadRapidAllVideo(rapidKey, term); err == nil && !isImg && len(rawVid) > 1024 {
			inP := filepath.Join(rootDir, "temp", fmt.Sprintf("rplay_%d.mp4", time.Now().UnixNano()))
			outP := filepath.Join(rootDir, "temp", fmt.Sprintf("rplay_%d.mp3", time.Now().UnixNano()))
			defer os.Remove(inP)
			defer os.Remove(outP)
			if os.WriteFile(inP, rawVid, 0644) == nil {
				if exec.Command("ffmpeg", "-y", "-i", inP, "-vn", "-ab", "192k", outP).Run() == nil {
					if mp3, err := os.ReadFile(outP); err == nil && len(mp3) > 1024 {
						return mp3, nil
					}
				}
			}
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("falha ao baixar áudio")
	}
	return nil, lastErr
}

// ---- .play audio cache ---------------------------------------------------
//
// Repeated .play of the same song is common in a group chat. Caching the last
// downloads in memory turns the second request into an instant reply instead
// of another yt-dlp run. Bounded by both item count and total bytes.

var (
	playCacheMu   sync.Mutex
	playCacheBuf  = map[string][]byte{}
	playCacheKeys []string
	playCacheSize int
)

const (
	playCacheMaxBytes = 64 << 20
	playCacheMaxItems = 24
	// playFetchBudget caps how long .play waits for audio before giving up, so
	// a hung download never holds a queue worker for minutes.
	playFetchBudget = 120 * time.Second
	// rapidGracePeriod is how long RapidAPI may run alone before yt-dlp is
	// started in parallel. Whichever answers first wins.
	rapidGracePeriod = 10 * time.Second
)

func playCacheGet(key string) []byte {
	if key == "" {
		return nil
	}
	playCacheMu.Lock()
	defer playCacheMu.Unlock()
	return playCacheBuf[key]
}

func playCachePut(key string, data []byte) {
	if key == "" || len(data) == 0 || len(data) > playCacheMaxBytes {
		return
	}
	playCacheMu.Lock()
	defer playCacheMu.Unlock()
	if _, ok := playCacheBuf[key]; ok {
		return
	}
	playCacheBuf[key] = data
	playCacheKeys = append(playCacheKeys, key)
	playCacheSize += len(data)
	for len(playCacheKeys) > playCacheMaxItems || playCacheSize > playCacheMaxBytes {
		old := playCacheKeys[0]
		playCacheKeys = playCacheKeys[1:]
		if b, ok := playCacheBuf[old]; ok {
			delete(playCacheBuf, old)
			playCacheSize -= len(b)
		}
	}
}

// fetchPlayAudio resolves the song bytes for .play, racing RapidAPI (when a
// key is configured) against yt-dlp. When the video id is known, yt-dlp is
// pointed straight at the watch URL so it does not repeat the YouTube search.
func fetchPlayAudio(rootDir, rapidKey, vid, query string) ([]byte, error) {
	cacheKey := playCacheKey(vid, query)
	if b := playCacheGet(cacheKey); len(b) > 0 {
		return b, nil
	}

	dlQuery := query
	switch {
	case vid != "":
		dlQuery = "https://www.youtube.com/watch?v=" + vid
	case !strings.HasPrefix(query, "http"):
		dlQuery = "ytsearch1:" + query
	}

	ctx, cancel := context.WithTimeout(context.Background(), playFetchBudget)
	defer cancel()

	type audioRes struct {
		data []byte
		err  error
	}
	ch := make(chan audioRes, 2)

	ytStarted := false
	startYt := func() {
		if ytStarted {
			return
		}
		ytStarted = true
		go func() {
			defer func() {
				if r := recover(); r != nil {
					logger.Red("[safego] panic em tarefa de download: %v", r)
					ch <- audioRes{err: fmt.Errorf("panic no download: %v", r)}
				}
			}()
			d, e := FindAudioFromYtDlp(rootDir, dlQuery)
			ch <- audioRes{d, e}
		}()
	}

	pending := 0
	if rapidKey != "" && vid != "" {
		pending = 1
		go func() {
			defer func() {
				if r := recover(); r != nil {
					logger.Red("[safego] panic em tarefa de download: %v", r)
					ch <- audioRes{err: fmt.Errorf("panic no download: %v", r)}
				}
			}()
			d, e := downloadRapidAPIMP3(rapidKey, vid)
			ch <- audioRes{d, e}
		}()
	} else {
		startYt()
		pending = 1
	}

	grace := time.NewTimer(rapidGracePeriod)
	defer grace.Stop()

	var lastErr error
	for pending > 0 {
		var timeout <-chan time.Time
		if !ytStarted {
			timeout = grace.C
		}
		select {
		case r := <-ch:
			pending--
			if r.err == nil && len(r.data) > 0 {
				playCachePut(cacheKey, r.data)
				return r.data, nil
			}
			if r.err != nil {
				lastErr = r.err
			}
			// RapidAPI failed early: fall back to yt-dlp immediately.
			if !ytStarted {
				startYt()
				pending++
			}
		case <-timeout:
			startYt()
			pending++
		case <-ctx.Done():
			return nil, fmt.Errorf("tempo esgotado ao baixar o áudio")
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("falha ao baixar áudio")
	}
	return nil, lastErr
}
