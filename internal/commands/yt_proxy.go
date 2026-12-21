package commands

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"nyxbot-go/internal/httpx"
)

type proxyPool struct {
	mu        sync.Mutex
	proxies   []string
	bad       map[string]time.Time
	fetchedAt time.Time
}

var ytProxyPool = &proxyPool{
	bad: make(map[string]time.Time),
}

// resolveCookieArgs preserves Netscape cookies.txt support from env or disk.
func resolveCookieArgs(rootDir string) []string {
	if rawCookies := os.Getenv("YOUTUBE_COOKIES"); rawCookies != "" {
		cPath := filepath.Join(rootDir, "temp", "yt_cookies.txt")
		if os.WriteFile(cPath, []byte(rawCookies), 0600) == nil {
			return []string{"--cookies", cPath}
		}
	}
	for _, cand := range []string{
		filepath.Join(rootDir, "cookies.txt"),
		filepath.Join(rootDir, "temp", "yt_cookies.txt"),
	} {
		if st, err := os.Stat(cand); err == nil && st.Size() > 0 {
			return []string{"--cookies", cand}
		}
	}
	return nil
}

// NextProxy returns a cached or freshly fetched free proxy (HTTP/SOCKS5) from
// ProxyScrape, GimmeProxy, or Dahono, skipping recently failed proxies.
func (p *proxyPool) NextProxy() string {
	// Prefer local Cloudflare WARP wireproxy SOCKS5 if running
	if conn, err := net.DialTimeout("tcp", "127.0.0.1:40000", 300*time.Millisecond); err == nil {
		_ = conn.Close()
		p.mu.Lock()
		until, isBad := p.bad["socks5://127.0.0.1:40000"]
		p.mu.Unlock()
		if !isBad || time.Now().After(until) {
			return "socks5://127.0.0.1:40000"
		}
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	now := time.Now()
	if len(p.proxies) == 0 || now.Sub(p.fetchedAt) > 10*time.Minute {
		p.refreshLocked()
		p.fetchedAt = now
	}

	for len(p.proxies) > 0 {
		cand := p.proxies[0]
		p.proxies = p.proxies[1:]
		if until, isBad := p.bad[cand]; isBad && now.Before(until) {
			continue
		}
		return cand
	}
	return ""
}

func (p *proxyPool) MarkBad(proxy string) {
	if proxy == "" {
		return
	}
	p.mu.Lock()
	p.bad[proxy] = time.Now().Add(15 * time.Minute)
	p.mu.Unlock()
}

func (p *proxyPool) refreshLocked() {
	client := httpx.Client(6 * time.Second)
	var collected []string

	// 1. ProxyScrape (SOCKS5 + HTTPS-capable HTTP)
	for _, proto := range []string{"socks5", "http"} {
		u := fmt.Sprintf("https://api.proxyscrape.com/v2/?request=displayproxies&protocol=%s&timeout=5000&country=all&ssl=yes&anonymity=elite", proto)
		if body, err := fetchText(client, u); err == nil {
			for _, line := range strings.Split(body, "\n") {
				line = strings.TrimSpace(line)
				if strings.Contains(line, ":") && !strings.Contains(line, " ") {
					collected = append(collected, proto+"://"+line)
				}
			}
		}
		if len(collected) >= 12 {
			break
		}
	}

	// 2. GimmeProxy (fallback)
	if len(collected) < 6 {
		for _, proto := range []string{"http", "socks5"} {
			u := fmt.Sprintf("https://gimmeproxy.com/api/getProxy?protocol=%s&supportsHttps=true", proto)
			if body, err := fetchText(client, u); err == nil {
				var gp struct {
					Curl string `json:"curl"`
					IP   string `json:"ip"`
					Port string `json:"port"`
				}
				if json.Unmarshal([]byte(body), &gp) == nil {
					if gp.Curl != "" {
						collected = append(collected, gp.Curl)
					} else if gp.IP != "" && gp.Port != "" {
						collected = append(collected, proto+"://"+gp.IP+":"+gp.Port)
					}
				}
			}
		}
	}

	// 3. Dahono (fallback)
	if len(collected) < 6 {
		if body, err := fetchText(client, "https://router.dahono.com/proxy/free"); err == nil {
			var list []struct {
				IP       string `json:"ip"`
				Port     string `json:"port"`
				Protocol string `json:"protocol"`
			}
			if json.Unmarshal([]byte(body), &list) == nil {
				for _, item := range list {
					if item.IP == "" || item.Port == "" {
						continue
					}
					proto := strings.ToLower(strings.TrimSpace(item.Protocol))
					if proto != "socks5" {
						proto = "http"
					}
					collected = append(collected, proto+"://"+item.IP+":"+item.Port)
					if len(collected) >= 15 {
						break
					}
				}
			}
		}
	}

	p.proxies = collected
}

func fetchText(client *http.Client, url string) (string, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "LunarBot/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("status %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	return string(b), err
}

func isYtDlpRetryableError(out string) bool {
	low := strings.ToLower(out)
	return strings.Contains(low, "not a bot") ||
		strings.Contains(low, "http error 403") ||
		strings.Contains(low, "http error 429") ||
		strings.Contains(low, "timed out") ||
		strings.Contains(low, "unable to download") ||
		strings.Contains(low, "requested format is not available") ||
		strings.Contains(low, "only images are available")
}

// UpdateYtDlp runs yt-dlp -U when explicitly requested via env YTDLP_AUTO_UPDATE=1.
func UpdateYtDlp() error {
	if os.Getenv("YTDLP_AUTO_UPDATE") != "1" {
		return nil
	}
	return exec.Command("yt-dlp", "-U").Run()
}

func extractYouTubeID(raw string) string {
	raw = strings.TrimSpace(raw)
	if len(raw) == 11 && !strings.ContainsAny(raw, " /:?&=") {
		return raw
	}
	for _, marker := range []string{"v=", "youtu.be/", "/shorts/", "/embed/"} {
		if idx := strings.Index(raw, marker); idx != -1 {
			rest := raw[idx+len(marker):]
			if cut := strings.IndexAny(rest, "?&#/"); cut != -1 {
				rest = rest[:cut]
			}
			if len(rest) == 11 {
				return rest
			}
		}
	}
	return ""
}

// downloadRapidYouTubeMP36 fetches MP3 audio via RapidAPI youtube-mp36.p.rapidapi.com.
func downloadRapidYouTubeMP36(apiKey, query string) ([]byte, error) {
	vid := extractYouTubeID(query)
	if vid == "" || apiKey == "" {
		return nil, fmt.Errorf("missing video id or key")
	}
	client := httpx.Client(20 * time.Second)
	req, err := http.NewRequest(http.MethodGet, "https://youtube-mp36.p.rapidapi.com/dl?id="+vid, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("x-rapidapi-key", apiKey)
	req.Header.Set("x-rapidapi-host", "youtube-mp36.p.rapidapi.com")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("youtube-mp36 status %d", resp.StatusCode)
	}
	var res struct {
		Link   string `json:"link"`
		Status string `json:"status"`
		Msg    string `json:"msg"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return nil, err
	}
	if res.Link == "" {
		return nil, fmt.Errorf("youtube-mp36 empty link: %s", res.Msg)
	}
	dlReq, err := http.NewRequest(http.MethodGet, res.Link, nil)
	if err != nil {
		return nil, err
	}
	dlReq.Header.Set("User-Agent", "Mozilla/5.0")
	dlResp, err := client.Do(dlReq)
	if err != nil {
		return nil, err
	}
	defer dlResp.Body.Close()
	if dlResp.StatusCode < 200 || dlResp.StatusCode >= 300 {
		return nil, fmt.Errorf("youtube-mp36 dl status %d", dlResp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(dlResp.Body, 25*1024*1024))
	if err != nil || len(data) < 1024 {
		return nil, fmt.Errorf("youtube-mp36 invalid audio")
	}
	return data, nil
}
