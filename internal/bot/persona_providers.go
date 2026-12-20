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
	"net"
	"net/http"
	"net/url"
	"nyxbot-go/internal/logger"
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
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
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
	// Google Search grounding is model-dependent. If every model rejected the
	// tools field, retry without it so the bot still answers from knowledge.
	if _, hasTools := payload["tools"]; hasTools {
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

	// Hard ceiling for the whole fallback chain. Without it, 5 models x 2
	// attempts x 20s could leave a user waiting well over a minute. On budget
	// exhaustion we bail to the static fallback instead of stalling forever.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var lastErr error
	for _, model := range lunarModels {
		if ctx.Err() != nil {
			lastErr = ctx.Err()
			logger.Yellow("[Lunar Model] orçamento de tempo esgotado, abortando cadeia")
			break
		}
		endpoint := fmt.Sprintf("https://generativelanguage.googleapis.com/v1beta/models/%s:generateContent?key=%s", model, url.QueryEscape(c.cfg.GeminiAPIKey))
		var respBytes []byte
		var status int
		for attempt := 0; attempt < 2; attempt++ {
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
			if err != nil {
				lastErr = err
				break
			}
			req.Header.Set("Content-Type", "application/json")
			resp, err := personaHTTP.Do(req)
			if err != nil {
				lastErr = err
				break
			}
			respBytes, err = io.ReadAll(io.LimitReader(resp.Body, 2<<20))
			status = resp.StatusCode
			resp.Body.Close()
			if err != nil {
				lastErr = err
				break
			}
			if status == http.StatusServiceUnavailable && attempt == 0 {
				time.Sleep(800 * time.Millisecond)
				continue
			}
			break
		}
		if status != http.StatusOK {
			if status != 0 {
				lastErr = fmt.Errorf("%s HTTP %d: %s", model, status, string(respBytes[:min(len(respBytes), 180)]))
				logger.Yellow("[Lunar Model] %v", lastErr)
			}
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
			if t := strings.TrimSpace(p.Text); t != "" {
				textParts = append(textParts, t)
			}
		}
		if text := strings.Join(textParts, " "); text != "" {
			return text, nil
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("empty gemini response")
	}
	return "", lastErr
}

// tavilySearch queries Tavily and returns compact snippets for prompt context.
func (c *Client) tavilySearch(query string) (string, error) {
	apiKey := c.cfg.TavilyAPIKey
	if apiKey == "" || strings.TrimSpace(query) == "" {
		return "", fmt.Errorf("tavily: missing key or query")
	}
	body, _ := json.Marshal(map[string]any{
		"api_key":        apiKey,
		"query":          query,
		"search_depth":   "basic",
		"max_results":    5,
		"include_answer": true,
		"topic":          "general",
	})
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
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
func (c *Client) serperSearch(query string) (string, error) {
	apiKey := c.cfg.SerperAPIKey
	if apiKey == "" || strings.TrimSpace(query) == "" {
		return "", fmt.Errorf("serper: missing key or query")
	}
	body, _ := json.Marshal(map[string]any{"q": query, "num": 5})
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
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

// searchCueRE covers factual, current and how-to language across common topics.
// A question mark also triggers search, so the list is not the only path in.
var searchCueRE = regexp.MustCompile(`(?i)\b(` +
	`o que|quem|como|quando|onde|por que|porque|qual|quais|quanto|quantos|quantas|qual[eé]|` +
	`not[ií]cia|noticias|novidade|lan[cç]amento|lançamento|lan[cç]ado|estreiou|estreia|` +
	`pre[cç]o|valor|cota[cç][aã]o|cambio|câmbio|d[oó]lar|euro|bitcoin|cripto|a[cç][aã]o|ação|bolsa|ibovespa|imposto|sal[aá]rio|` +
	`resultado|placar|jogo|partida|futebol|gols?|ao vivo|campeonato|classifica[cç][aã]o|tabela|score|time|sele[cç][aã]o|champions|libertadores|copa|` +
	`tempo|clima|chuva|temperatura|previs[aã]o|forecast|` +
	`hoje|agora|atual|recente|ontem|amanh[aã]|semana|m[eê]s|ano|202[0-9]|` +
	`busca|pesquisa|google|internet|site|p[aá]gina|link|endere[cç]o|url|` +
	`receita|ingrediente|como fazer|como se faz|passo a passo|tutorial|dica|` +
	`lei|regra|norma|direito|processo|documento|contrato|` +
	`sa[uú]de|doen[cç]a|sintoma|rem[eé]dio|medicamento|vacina|` +
	`cidade|pa[ií]s|estado|capital|popula[cç][aã]o|dist[aâ]ncia|rota|mapa|` +
	`filme|s[eé]rie|m[uú]sica|album|` +
	`[aá]lbum|artista|banda|jogo|lan[cç]amento|` +
	`traduz|tradu[cç][aã]o|significa|significado|sin[oô]nimo|` +
	`noticia|fato|dado|estat[ií]stica|dados|pesquisa|relat[oó]rio|` +
	`quem ganhou|quem[eé]|o que e|o que é|pra que serve|para que serve|como funciona|` +
	`aconteceu|ocorreu|noticiado|confirmado|oficial|fontes?)\b`)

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
	hasQuestion := strings.Contains(trimmed, "?")
	cleaned := strings.TrimSpace(lunarMentionRE.ReplaceAllString(atMentionRE.ReplaceAllString(trimmed, " "), " "))
	cleaned = strings.Trim(cleaned, " \t\r\n,:;-.@")
	if cleaned == "" || smallTalkRE.MatchString(cleaned) {
		return false
	}
	lower := strings.ToLower(cleaned)
	return hasQuestion || searchCueRE.MatchString(lower)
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
