package bot

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"nyxbot-go/internal/logger"
	"os"
	"regexp"
	"strings"
	"time"
)

func (c *Client) AskGeminiWithMedia(prompt string, media []byte, mime string) (string, error) {
	if c.cfg == nil || c.cfg.GeminiAPIKey == "" {
		return "", fmt.Errorf("GEMINI_API_KEY não configurada")
	}
	parts := []map[string]any{{"text": prompt}}
	if len(media) > 0 && mime != "" {
		parts = append(parts, map[string]any{
			"inlineData": map[string]string{
				"mimeType": mime,
				"data":     base64.StdEncoding.EncodeToString(media),
			},
		})
	}
	payload := map[string]any{
		"contents": []map[string]any{
			{"role": "user", "parts": parts},
		},
		"generationConfig": map[string]any{
			"temperature":     0.4,
			"maxOutputTokens": 1024,
		},
	}
	return c.callGeminiREST(payload)
}

// TranscribeAudioWithMedia prefers a dedicated speech-to-text model when the
// existing optional Groq key is configured; otherwise it uses Gemini's audio
// understanding with a literal-transcription prompt.
func (c *Client) TranscribeAudioWithMedia(audio []byte, mediaMIME string) (string, error) {
	if len(audio) == 0 {
		return "", fmt.Errorf("áudio vazio")
	}
	if apiKey := strings.TrimSpace(os.Getenv("GROQ_API_KEY")); apiKey != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		client := &http.Client{Transport: personaHTTP.Transport, Timeout: 30 * time.Second}
		model := strings.TrimSpace(os.Getenv("GROQ_TRANSCRIPTION_MODEL"))
		if model == "" {
			model = "whisper-large-v3"
		}
		transcript, err := transcribeAudioWithWhisper(ctx, client,
			"https://api.groq.com/openai/v1/audio/transcriptions", apiKey, model, audio, mediaMIME)
		cancel()
		if err == nil && strings.TrimSpace(transcript) != "" {
			logger.Green("[Transcrever] provider=groq-whisper")
			return strings.TrimSpace(transcript), nil
		}
		logger.Yellow("[Transcrever] Groq Whisper falhou; usando Gemini: %v", err)
	}

	return c.transcribeWithGemini(audio, mediaMIME)
}

func (c *Client) transcribeWithGemini(audio []byte, mediaMIME string) (string, error) {
	if c == nil || c.cfg == nil || c.cfg.GeminiAPIKey == "" {
		return "", fmt.Errorf("GEMINI_API_KEY não configurada")
	}
	parts := []map[string]any{
		{"text": "Transcreva literalmente este áudio no idioma em que foi falado. Não resuma, não traduza, não responda ao conteúdo e não complete frases por contexto. Preserve nomes próprios e gírias; pontue naturalmente. Se um trecho não der para entender, marque [inaudível]. Retorne somente o texto efetivamente falado, sem introdução nem comentário."},
		{"inlineData": map[string]string{
			"mimeType": mediaMIME,
			"data":     base64.StdEncoding.EncodeToString(audio),
		}},
	}
	payload := map[string]any{
		"contents": []map[string]any{{"role": "user", "parts": parts}},
		"generationConfig": map[string]any{
			"temperature":     0.1,
			"maxOutputTokens": 4096,
		},
	}
	transcript, err := c.callGeminiREST(payload)
	if err != nil {
		return "", err
	}
	logger.Green("[Transcrever] provider=gemini")
	return strings.TrimSpace(transcript), nil
}

func transcribeAudioWithWhisper(ctx context.Context, client *http.Client, endpoint, apiKey, model string, audio []byte, mediaMIME string) (string, error) {
	if client == nil {
		return "", fmt.Errorf("cliente HTTP não configurado")
	}
	if len(audio) == 0 {
		return "", fmt.Errorf("áudio vazio")
	}
	if strings.TrimSpace(apiKey) == "" {
		return "", fmt.Errorf("GROQ_API_KEY não configurada")
	}

	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	file, err := form.CreateFormFile("file", transcriptionFilename(mediaMIME))
	if err != nil {
		return "", err
	}
	if _, err := file.Write(audio); err != nil {
		return "", err
	}
	if strings.TrimSpace(model) == "" {
		model = "whisper-large-v3"
	}
	for key, value := range map[string]string{
		"model":           model,
		"language":        "pt",
		"response_format": "json",
		"temperature":     "0",
		"prompt":          "Transcrição literal em português do Brasil. Preserve nomes próprios e gírias; não traduza, não resuma e não invente palavras. Marque trechos inaudíveis como [inaudível].",
	} {
		if err := form.WriteField(key, value); err != nil {
			return "", err
		}
	}
	if err := form.Close(); err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
	req.Header.Set("Content-Type", form.FormDataContentType())
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("Groq Whisper HTTP %d: %s", resp.StatusCode, string(raw[:min(len(raw), 180)]))
	}
	var result struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return "", err
	}
	if strings.TrimSpace(result.Text) == "" {
		return "", fmt.Errorf("Groq Whisper retornou transcrição vazia")
	}
	return strings.TrimSpace(result.Text), nil
}

func transcriptionFilename(mediaMIME string) string {
	parsed, _, err := mime.ParseMediaType(mediaMIME)
	if err != nil {
		parsed = strings.ToLower(strings.TrimSpace(strings.Split(mediaMIME, ";")[0]))
	}
	switch parsed {
	case "audio/mpeg", "audio/mp3":
		return "audio.mp3"
	case "audio/mp4", "audio/x-m4a":
		return "audio.m4a"
	case "audio/ogg", "application/ogg":
		return "audio.ogg"
	case "audio/webm":
		return "audio.webm"
	case "audio/flac", "audio/x-flac":
		return "audio.flac"
	case "audio/wav", "audio/x-wav", "audio/wave":
		return "audio.wav"
	default:
		return "audio.wav"
	}
}

// nonPublicIP reports whether an address must be rejected before a request.
// Covers loopback, private, unspecified, link-local, multicast and other
// reserved ranges so a resolved hostname cannot reach internal services.
func nonPublicIP(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsInterfaceLocalMulticast()
}

// validExternalURL allows only http/https to a public host. Localhost,
// loopback, private and reserved addresses are rejected before any request,
// including when the host is a domain that resolves to a non-public IP.
func validExternalURL(raw string) (*url.URL, error) {
	return validExternalURLWithResolver(raw, func(host string) ([]net.IPAddr, error) {
		return net.DefaultResolver.LookupIPAddr(context.Background(), host)
	})
}

// validExternalURLWithResolver is the testable core of validExternalURL. The
// resolver is injected so tests can simulate DNS answers without real lookups.
func validExternalURLWithResolver(raw string, lookup func(host string) ([]net.IPAddr, error)) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, fmt.Errorf("invalid URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("scheme %q not allowed", u.Scheme)
	}
	host := u.Hostname()
	if host == "" {
		return nil, fmt.Errorf("missing host")
	}
	lower := strings.ToLower(host)
	if lower == "localhost" || strings.HasSuffix(lower, ".localhost") || strings.HasSuffix(lower, ".local") {
		return nil, fmt.Errorf("local host not allowed: %s", host)
	}
	if ip := net.ParseIP(host); ip != nil {
		if nonPublicIP(ip) {
			return nil, fmt.Errorf("non-public address not allowed: %s", host)
		}
		return u, nil
	}
	addrs, err := lookup(host)
	if err != nil {
		return nil, fmt.Errorf("resolve host %s: %w", host, err)
	}
	if len(addrs) == 0 {
		return nil, fmt.Errorf("host %s has no addresses", host)
	}
	for _, addr := range addrs {
		if nonPublicIP(addr.IP) {
			return nil, fmt.Errorf("host %s resolves to non-public address %s", host, addr.IP)
		}
	}
	return u, nil
}

// buildHMSMessages assembles the OpenAI-compatible message list. With an image,
// the last user turn becomes typed content parts (text + image_url data URI) so
// a multimodal provider can actually see the picture instead of answering as
// if the attachment never existed.
func buildHMSMessages(systemPrompt string, hist []struct{ Role, Text string }, userMsg string, imgData []byte, imgMime string) []map[string]any {
	messages := make([]map[string]any, 0, len(hist)+2)
	messages = append(messages, map[string]any{"role": "system", "content": systemPrompt})
	for _, h := range hist {
		role := h.Role
		if role != "assistant" && role != "user" {
			role = "user"
		}
		messages = append(messages, map[string]any{"role": role, "content": h.Text})
	}
	if len(imgData) > 0 && imgMime != "" {
		dataURI := "data:" + imgMime + ";base64," + base64.StdEncoding.EncodeToString(imgData)
		messages = append(messages, map[string]any{
			"role": "user",
			"content": []map[string]any{
				{"type": "text", "text": userMsg},
				{"type": "image_url", "image_url": map[string]string{"url": dataURI}},
			},
		})
		return messages
	}
	return append(messages, map[string]any{"role": "user", "content": userMsg})
}

// callHMSChat sends an OpenAI-compatible chat request to the fallback
// provider. The system prompt and recent history are passed as messages so
// the persona, tone lock and anti-echo rules stay in force.
func (c *Client) callHMSChat(systemPrompt string, hist []struct{ Role, Text string }, userMsg string) (string, error) {
	return c.callHMSChatWithImage(systemPrompt, hist, userMsg, nil, "")
}

// callHMSChatWithImage is callHMSChat plus optional image input. OpenAI-style
// providers expect multimodal content as an array of typed parts, with the
// image embedded as a data URI.
func (c *Client) callHMSChatWithImage(systemPrompt string, hist []struct{ Role, Text string }, userMsg string, imgData []byte, imgMime string) (string, error) {
	if c.cfg == nil || c.cfg.HMSAPIKey == "" {
		return "", fmt.Errorf("HMS key not configured")
	}
	model := c.cfg.HMSModel
	if model == "" {
		model = "deepseek-v4.1-flash-free"
	}
	return c.openAIChatWithImage("HMS", c.cfg.HMSBaseURL, c.cfg.HMSAPIKey, model, systemPrompt, hist, userMsg, imgData, imgMime)
}

// callTokenHarborChatWithImage tries the TokenHarbor provider, walking its
// configured model list so a model without credit does not end the chain.
func (c *Client) callTokenHarborChatWithImage(systemPrompt string, hist []struct{ Role, Text string }, userMsg string, imgData []byte, imgMime string) (string, error) {
	if c.cfg == nil || c.cfg.TokenHarborAPIKey == "" {
		return "", fmt.Errorf("TokenHarbor key not configured")
	}
	models := c.cfg.TokenHarborModels
	if len(models) == 0 {
		models = []string{"deepseek-v4.1-flash:free"}
	}
	var lastErr error
	for _, model := range models {
		reply, err := c.openAIChatWithImage("TokenHarbor", c.cfg.TokenHarborBaseURL, c.cfg.TokenHarborAPIKey, model, systemPrompt, hist, userMsg, imgData, imgMime)
		if err == nil && reply != "" {
			return reply, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("TokenHarbor empty response")
	}
	return "", lastErr
}

// openAIChatWithImage sends an OpenAI-compatible chat request. The base URL is
// validated to be http/https on a public host before any request is made.
func (c *Client) openAIChatWithImage(provider, baseURL, apiKey, model, systemPrompt string, hist []struct{ Role, Text string }, userMsg string, imgData []byte, imgMime string) (string, error) {
	if apiKey == "" {
		return "", fmt.Errorf("%s key not configured", provider)
	}
	if model == "" {
		return "", fmt.Errorf("%s model not configured", provider)
	}
	base, err := validExternalURL(baseURL)
	if err != nil {
		return "", err
	}
	endpoint := strings.TrimRight(base.String(), "/") + "/chat/completions"
	messages := buildHMSMessages(systemPrompt, hist, userMsg, imgData, imgMime)
	body, err := json.Marshal(map[string]any{
		"model":    model,
		"messages": messages,
	})
	if err != nil {
		return "", err
	}
	// Fallback providers should rescue a failed primary, not hold the user for
	// another 25 seconds when a key/endpoint is unhealthy.
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := personaHTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s HTTP %d: %s", provider, resp.StatusCode, string(raw[:min(len(raw), 180)]))
	}
	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", err
	}
	if len(parsed.Choices) == 0 || strings.TrimSpace(parsed.Choices[0].Message.Content) == "" {
		return "", fmt.Errorf("%s empty response", provider)
	}
	return strings.TrimSpace(parsed.Choices[0].Message.Content), nil
}

// geminiCooldown is how long the provider is skipped after a quota error.
// Short enough to recover on its own, long enough to stop burning requests on
// every incoming message.
const geminiCooldown = 3 * time.Minute

// geminiBlocked reports whether the provider is in quota cooldown.
func (c *Client) geminiBlocked() bool {
	c.geminiMu.Lock()
	defer c.geminiMu.Unlock()
	return time.Now().Before(c.geminiBlockedUntil)
}

// blockGemini opens the circuit after a quota error.
func (c *Client) blockGemini() {
	c.geminiMu.Lock()
	defer c.geminiMu.Unlock()
	c.geminiBlockedUntil = time.Now().Add(geminiCooldown)
}

// isQuotaError reports whether the error is a quota/rate-limit response, which
// is account-wide and will not succeed on another model or retry.
func isQuotaError(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	return strings.Contains(s, "429") || strings.Contains(s, "RESOURCE_EXHAUSTED")
}

func (c *Client) callGeminiREST(payload map[string]any) (string, error) {
	if c.geminiBlocked() {
		return "", fmt.Errorf("gemini quota cooldown active (429)")
	}
	text, err := c.callGeminiModels(payload)
	if isQuotaError(err) {
		c.blockGemini()
		logger.Yellow("[Lunar Model] quota exhausted, skipping Gemini for %s", geminiCooldown)
		return "", err
	}
	if err == nil && text != "" {
		return text, nil
	}
	// Google Search grounding is model-dependent. Retry without it only when
	// the API explicitly rejected the grounding/tool field; other errors will
	// not improve by replaying the same request.
	lowerErr := ""
	if err != nil {
		lowerErr = strings.ToLower(err.Error())
	}
	groundingRejected := strings.Contains(lowerErr, "http 400") &&
		(strings.Contains(lowerErr, "tool") || strings.Contains(lowerErr, "google_search") || strings.Contains(lowerErr, "grounding"))
	if _, hasTools := payload["tools"]; hasTools && groundingRejected {
		plain := make(map[string]any, len(payload))
		for k, v := range payload {
			if k != "tools" {
				plain[k] = v
			}
		}
		if plainText, plainErr := c.callGeminiModels(plain); plainErr == nil && plainText != "" {
			logger.Yellow("[Lunar Search] grounding unavailable, replied without it")
			logger.Green("[Lunar Reply] provider=gemini (no grounding)")
			return plainText, nil
		}
	}
	if err == nil {
		err = fmt.Errorf("empty gemini response")
	}
	return "", err
}

func (c *Client) callGeminiModels(payload map[string]any) (string, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}

	// Bound both the whole fallback chain and each model attempt. A 429 or a
	// payload/auth error is account/request-wide, so trying more model names
	// cannot help and only makes the user wait longer.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	var lastErr error
	for _, model := range lunarModels {
		if err := ctx.Err(); err != nil {
			lastErr = err
			logger.Yellow("[Lunar Model] orçamento de tempo esgotado, abortando cadeia")
			break
		}
		endpoint := fmt.Sprintf("https://generativelanguage.googleapis.com/v1beta/models/%s:generateContent?key=%s", model, url.QueryEscape(c.cfg.GeminiAPIKey))
		requestCtx, cancelRequest := context.WithTimeout(ctx, 10*time.Second)
		req, err := http.NewRequestWithContext(requestCtx, http.MethodPost, endpoint, bytes.NewReader(raw))
		if err != nil {
			cancelRequest()
			lastErr = err
			continue
		}
		req.Header.Set("Content-Type", "application/json")
		started := time.Now()
		resp, err := personaHTTP.Do(req)
		if err != nil {
			cancelRequest()
			lastErr = err
			logger.Yellow("[Lunar Model] %s request failed after %s: %v", model, time.Since(started), err)
			continue
		}
		respBytes, readErr := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		status := resp.StatusCode
		resp.Body.Close()
		cancelRequest()
		if readErr != nil {
			lastErr = readErr
			continue
		}
		if status != http.StatusOK {
			lastErr = fmt.Errorf("%s HTTP %d: %s", model, status, string(respBytes[:min(len(respBytes), 180)]))
			logger.Yellow("[Lunar Model] %v", lastErr)
			if status == http.StatusBadRequest || status == http.StatusUnauthorized ||
				status == http.StatusForbidden || status == http.StatusTooManyRequests {
				return "", lastErr
			}
			// 404/5xx are often model-specific or transient; move to the next
			// candidate immediately instead of retrying this one after a sleep.
			continue
		}

		var parsed struct {
			Candidates []struct {
				Content struct {
					Parts []struct {
						Text    string `json:"text"`
						Thought bool   `json:"thought"`
					} `json:"parts"`
				} `json:"content"`
			} `json:"candidates"`
		}
		if err := json.Unmarshal(respBytes, &parsed); err != nil {
			lastErr = err
			continue
		}
		if len(parsed.Candidates) == 0 || len(parsed.Candidates[0].Content.Parts) == 0 {
			lastErr = fmt.Errorf("%s empty candidates", model)
			continue
		}

		var textParts []string
		for _, p := range parsed.Candidates[0].Content.Parts {
			// Thinking models (Gemini 3.x, Gemma 4) emit the reasoning as a
			// separate part flagged thought=true. Joining it would leak the
			// model's internal monologue into the chat.
			if p.Thought {
				continue
			}
			if text := strings.TrimSpace(p.Text); text != "" {
				textParts = append(textParts, text)
			}
		}
		if text := strings.Join(textParts, " "); text != "" {
			logger.Cyan("[Perf] Gemini %s respondeu em %s", model, time.Since(started))
			return text, nil
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("empty gemini response")
	}
	return "", lastErr
}

// tavilySearch queries Tavily and returns compact snippets for prompt context.
func (c *Client) tavilySearch(ctx context.Context, query string) (string, error) {
	apiKey := c.cfg.TavilyAPIKey
	if apiKey == "" || strings.TrimSpace(query) == "" {
		return "", fmt.Errorf("tavily: missing key or query")
	}
	body, _ := json.Marshal(map[string]any{
		"api_key":        apiKey,
		"query":          query,
		"search_depth":   "basic",
		"max_results":    3,
		"include_answer": true,
		"topic":          "general",
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.tavily.com/search", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)
	resp, err := personaHTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("tavily HTTP %d: %s", resp.StatusCode, string(raw[:min(len(raw), 160)]))
	}
	var result struct {
		Answer  string `json:"answer"`
		Results []struct {
			Title   string `json:"title"`
			Content string `json:"content"`
			URL     string `json:"url"`
		} `json:"results"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return "", err
	}
	var sb strings.Builder
	if answer := strings.TrimSpace(result.Answer); answer != "" {
		sb.WriteString("Resumo da busca: " + answer + "\n")
	}
	for _, r := range result.Results {
		content := strings.TrimSpace(r.Content)
		if len([]rune(content)) > 240 {
			content = string([]rune(content)[:240]) + "..."
		}
		sb.WriteString(fmt.Sprintf("- %s: %s (%s)\n", r.Title, content, r.URL))
	}
	return strings.TrimSpace(sb.String()), nil
}

// serperSearch queries Google through Serper and returns compact snippets.
func (c *Client) serperSearch(ctx context.Context, query string) (string, error) {
	apiKey := c.cfg.SerperAPIKey
	if apiKey == "" || strings.TrimSpace(query) == "" {
		return "", fmt.Errorf("serper: missing key or query")
	}
	body, _ := json.Marshal(map[string]any{"q": query, "num": 3})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://google.serper.dev/search", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-KEY", apiKey)
	resp, err := personaHTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("serper HTTP %d: %s", resp.StatusCode, string(raw[:min(len(raw), 160)]))
	}
	var result struct {
		AnswerBox struct {
			Answer  string `json:"answer"`
			Snippet string `json:"snippet"`
		} `json:"answerBox"`
		Organic []struct {
			Title   string `json:"title"`
			Snippet string `json:"snippet"`
			Link    string `json:"link"`
		} `json:"organic"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return "", err
	}
	var sb strings.Builder
	if answer := strings.TrimSpace(result.AnswerBox.Answer); answer != "" {
		sb.WriteString("Resumo da busca: " + answer + "\n")
	} else if snippet := strings.TrimSpace(result.AnswerBox.Snippet); snippet != "" {
		sb.WriteString("Resumo da busca: " + snippet + "\n")
	}
	for _, r := range result.Organic {
		snippet := strings.TrimSpace(r.Snippet)
		if len([]rune(snippet)) > 240 {
			snippet = string([]rune(snippet)[:240]) + "..."
		}
		sb.WriteString(fmt.Sprintf("- %s: %s (%s)\n", r.Title, snippet, r.Link))
	}
	return strings.TrimSpace(sb.String()), nil
}

// Search only when the answer is likely to be live, changeable, or explicitly
// requested from the web. A bare question mark or generic "como/qual" used to
// trigger several network searches for recipes, definitions, and small talk.
var explicitSearchRE = regexp.MustCompile(`(?i)\b(busca|buscar|busque|pesquisa|pesquisar|pesquise|procura|procurar|procure|` +
	`pesquisa na internet|na internet|google|fontes?|cite fontes?|links?|urls?)\b`)
var changingFactRE = regexp.MustCompile(`(?i)\b(pre[cç]o|valor|custa|quanto sai|quanto vale|cota[cç][aã]o|c[aâ]mbio|` +
	`d[oó]lar|euro|bitcoin|cripto|bolsa|ibovespa|selic|gasolina|sal[aá]rio m[ií]nimo|juros|` +
	`placar|resultado|quem ganhou|quem venceu|partida|futebol|gols?|campeonato|classifica[cç][aã]o|tabela|score|` +
	`previs[aã]o|clima|chuva|temperatura|not[ií]cia|novidade|lan[cç]amento|estreia|` +
	`popula[cç][aã]o|habitantes|presidente|governador|prefeito|primeiro-ministro|elei[cç][aã]o|` +
	`sintoma|rem[eé]dio|medicamento|vacina|lei|norma|regra atual|ao vivo)\b`)
var freshnessCueRE = regexp.MustCompile(`(?i)\b(hoje|agora|atual|atualmente|atualizado|recente|ontem|amanh[aã]|` +
	`ultim[oa]s?|pr[oó]xim[oa]s?|ao vivo|20[2-9][0-9])\b`)

// smallTalkRE is the short list of messages that must never hit a search API.
var smallTalkRE = regexp.MustCompile(`(?i)^\s*(?:@\S+\s*)*(?:lunar\s+)?` +
	`(?:oi|ol[aá]|eai|e a i|bom dia|boa tarde|boa noite|obrigad[oa]?|valeu|vlw|` +
	`kkk+|haha+|lol|sim|n[aã]o|ok|beijo|abraco|abra[cç]o|amor|linda|bonita|` +
	`tudo bem|td bem|como vai|sil[eê]ncio|opa|ei|oi tudo|fala|chefe)\b[\s!?.,:;\-]*$`)

// needsWebSearch reports whether a message should trigger a live search.
func needsWebSearch(body string) bool {
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return false
	}
	// Placeholders generated for media/quoted messages are not questions.
	if strings.HasPrefix(trimmed, "(") {
		return false
	}
	cleaned := strings.TrimSpace(lunarMentionRE.ReplaceAllString(atMentionRE.ReplaceAllString(trimmed, " "), " "))
	cleaned = strings.Trim(cleaned, " \t\r\n,:;-.@")
	if cleaned == "" || smallTalkRE.MatchString(cleaned) {
		return false
	}
	lower := strings.ToLower(cleaned)
	if explicitSearchRE.MatchString(lower) || changingFactRE.MatchString(lower) {
		return true
	}
	// A generic time word should only trigger a search when the user is asking
	// a question; "tô cansado hoje" is not a request for live information.
	return strings.Contains(cleaned, "?") && freshnessCueRE.MatchString(lower)
}

func lunarFallbackReply(senderName, body string, isDono bool, ownerName string, hasMedia bool) string {
	lower := strings.ToLower(strings.TrimSpace(body))
	if ownerName == "" {
		ownerName = "meu dono"
	}
	// With every provider down the static pool cannot see the image/audio, so
	// it must not pretend the message was plain text. Acknowledge the media and
	// ask for a retry instead of inventing a reaction to something unseen.
	if hasMedia {
		pool := []string{
			"vi que você mandou mídia, mas tô sem conexão com o cérebro agora — me manda de novo em uns minutinhos?",
			"recebi aqui, só não tô conseguindo enxergar direito agora. tenta de novo daqui a pouco?",
			"chegou sim, mas meu servidor tá de birra. repete em uns minutos que eu comento",
		}
		n, _ := rand.Int(rand.Reader, big.NewInt(int64(len(pool))))
		return pool[int(n.Int64())]
	}
	neutral := classifyTone(body)
	var pool []string
	switch {
	case isDono:
		pool = []string{
			"tô aqui, dono 🌙 o que foi?",
			"fala, tô ouvindo",
			"chamou? manda aí",
			"oi! tudo bem?",
		}
	case !neutral:
		// Real aggression only. Playful teasing ("otário" between friends)
		// goes through classifyTone and lands in the friendly branch.
		pool = []string{
			"ei, baixa a bola comigo",
			"fala de boa que eu respondo de boa",
			"não vim aqui pra briga não viu",
		}
	case strings.Contains(lower, "dono") || strings.Contains(lower, "minha"):
		pool = []string{
			fmt.Sprintf("sou do %s 🌙", ownerName),
			fmt.Sprintf("já tenho dono, ele é o %s", ownerName),
		}
	case strings.HasPrefix(lower, "oi") || strings.HasPrefix(lower, "olá") || strings.HasPrefix(lower, "ola") || strings.HasPrefix(lower, "eai") || strings.HasPrefix(lower, "e a i"):
		pool = []string{
			fmt.Sprintf("oi %s, tudo bem? 👀", senderName),
			"e aí! falou comigo?",
			"opa, tô por aqui sim 🌙",
		}
	case strings.Contains(lower, "tudo bem") || strings.Contains(lower, "td bem") || strings.Contains(lower, "como vai"):
		pool = []string{
			"tudo ótimo por aqui e com vc?",
			"suave demais, e aí?",
			"na paz! e vc como tá?",
		}
	case strings.Contains(lower, "?"):
		pool = []string{
			"boa pergunta, me conta mais",
			"depende hein 👀 explica direito isso aí",
			"sei não viu, o que você acha?",
		}
	default:
		pool = []string{
			fmt.Sprintf("tô ouvindo %s, manda a boa 👀", senderName),
			"oii, fala comigo 🌙",
			"tô aqui! o que rolou?",
			"eita, que foi?",
		}
	}
	n, _ := rand.Int(rand.Reader, big.NewInt(int64(len(pool))))
	return pool[int(n.Int64())]
}
