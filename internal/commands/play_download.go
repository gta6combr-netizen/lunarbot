package commands

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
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
	out, err := exec.Command("yt-dlp", "--flat-playlist", "--print", "%(id)s", term).CombinedOutput()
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
	term := sanitizePlayTerm(query)
	var lastErr error
	for _, client := range []string{"android", "web", "tv", "ios"} {
		outTmpl := filepath.Join(rootDir, "temp", fmt.Sprintf("play_%d.%%(ext)s", time.Now().UnixNano()))
		out, err := exec.Command("yt-dlp",
			"--extractor-args", "youtube:player_client="+client,
			"-x", "--audio-format", "mp3", "--max-filesize", "25M",
			"-o", outTmpl, term,
		).CombinedOutput()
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
	if lastErr == nil {
		lastErr = fmt.Errorf("falha ao baixar áudio")
	}
	return nil, lastErr
}
