package commands

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"nyxbot-go/internal/httpx"
)

// DownloadCobalt requests audio or video from a self-hosted Cobalt instance
// configured via COBALT_API_URL (e.g. http://cobalt.railway.internal:9000).
func DownloadCobalt(targetURL string, audioOnly bool, maxBytes int64) ([]byte, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(os.Getenv("COBALT_API_URL")), "/")
	if baseURL == "" || !strings.HasPrefix(targetURL, "http") {
		return nil, fmt.Errorf("cobalt not configured or invalid url")
	}

	payload := map[string]any{
		"url": targetURL,
	}
	if audioOnly {
		payload["downloadMode"] = "audio"
		payload["audioFormat"] = "mp3"
	} else {
		payload["downloadMode"] = "auto"
		payload["videoQuality"] = "720"
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	client := httpx.Client(25 * time.Second)
	req, err := http.NewRequest(http.MethodPost, baseURL+"/", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	if apiKey := strings.TrimSpace(os.Getenv("COBALT_API_KEY")); apiKey != "" {
		req.Header.Set("Authorization", "Api-Key "+apiKey)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cobalt request: %w", err)
	}
	defer resp.Body.Close()

	var res struct {
		Status string `json:"status"`
		URL    string `json:"url"`
		Error  struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return nil, fmt.Errorf("cobalt decode: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || res.Status == "error" {
		return nil, fmt.Errorf("cobalt error (%d): %s", resp.StatusCode, res.Error.Code)
	}
	if res.URL == "" {
		return nil, fmt.Errorf("cobalt empty url (status=%s)", res.Status)
	}

	dlReq, err := http.NewRequest(http.MethodGet, res.URL, nil)
	if err != nil {
		return nil, err
	}
	dlResp, err := client.Do(dlReq)
	if err != nil {
		return nil, fmt.Errorf("cobalt download: %w", err)
	}
	defer dlResp.Body.Close()

	if dlResp.StatusCode < 200 || dlResp.StatusCode >= 300 {
		return nil, fmt.Errorf("cobalt file status %d", dlResp.StatusCode)
	}
	if maxBytes <= 0 {
		maxBytes = 25 * 1024 * 1024
	}
	data, err := io.ReadAll(io.LimitReader(dlResp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("cobalt file exceeds %d bytes", maxBytes)
	}
	if len(data) < 1024 {
		return nil, fmt.Errorf("cobalt file too small")
	}
	return data, nil
}
