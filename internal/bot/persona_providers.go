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
	"regexp"
	"strings"
	"time"
)

// AskAIWithMedia answers one-shot commands (horoscope, chat resume, music
// identification, ...) with the same CrowLLM chat models. Images go to the
// vision model, everything else to the text model. It keeps no history and no
// tools: a straight prompt -> reply.
func (c *Client) AskAIWithMedia(prompt string, media []byte, mime string) (string, error) {
	if strings.TrimSpace(prompt) == "" {
		return "", fmt.Errorf("prompt required")
	}
	if len(media) > 0 && strings.TrimSpace(mime) == "" {
		return "", fmt.Errorf("media type missing")
	}
	return c.callCrowLLMChat("", nil, prompt, media, mime)
}

// crowllmModel picks the model for one exchange. Images go to the vision
// model; everything else goes to the text model. The vision model is only
// used when there is actually an image to look at — sending one to the
// text model would make it fail or hallucinate a description.
func (c *Client) crowllmModel(imgData []byte, imgMime string) string {
	textModel := strings.TrimSpace(c.cfg.CrowLLMModel)
	if textModel == "" {
		textModel = "nemotron-3.5-lightning-30b-a3b:free"
	}
	if len(imgData) > 0 && strings.HasPrefix(strings.ToLower(strings.TrimSpace(imgMime)), "image/") {
		if visionModel := strings.TrimSpace(c.cfg.CrowLLMVisionModel); visionModel != "" {
			return visionModel
		}
	}
	return textModel
}

// callCrowLLMChat runs one chat exchange against the CrowLLM OpenAI-compatible
// endpoint and returns the trimmed assistant reply. It uses the same network
// rules as other outbound HTTP calls (public host, timeout) and shares the
// persona's HTTP transport.
func (c *Client) callCrowLLMChat(systemPrompt string, hist []struct{ Role, Text string }, userMsg string, imgData []byte, imgMime string) (string, error) {
	if c.cfg == nil || strings.TrimSpace(c.cfg.CrowLLMAPIKey) == "" {
		return "", fmt.Errorf("CROWLLM_API_KEY not configured")
	}
	return c.openAIChatWithImage("CrowLLM", c.cfg.CrowLLMBaseURL, c.cfg.CrowLLMAPIKey, c.crowllmModel(imgData, imgMime), systemPrompt, hist, userMsg, imgData, imgMime, crowllmTimeout)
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

// buildOpenAIMessages assembles the OpenAI-compatible message list. With an
// image, the last user turn becomes typed content parts (text + image_url data
// URI) so a multimodal provider can actually see the picture instead of
// answering as if the attachment never existed. An empty system prompt simply
// omits the system message, letting providers fall back to their default.
func buildOpenAIMessages(systemPrompt string, hist []struct{ Role, Text string }, userMsg string, imgData []byte, imgMime string) []map[string]any {
	messages := make([]map[string]any, 0, len(hist)+2)
	if strings.TrimSpace(systemPrompt) != "" {
		messages = append(messages, map[string]any{"role": "system", "content": systemPrompt})
	}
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

// outputLimitFinishReason identifies provider responses that stopped because
// the generated output reached its token limit, rather than finishing normally.
func outputLimitFinishReason(reason string) bool {
	switch strings.ToLower(strings.TrimSpace(reason)) {
	case "max_tokens", "length":
		return true
	default:
		return false
	}
}

// openAIChatWithImage sends an OpenAI-compatible chat request. The base URL is
// validated to be http/https on a public host before any request is made.
// The timeout is caller-controlled: CrowLLM free models carry ~40s average
// latency, so the caller decides how long to wait.
func (c *Client) openAIChatWithImage(provider, baseURL, apiKey, model, systemPrompt string, hist []struct{ Role, Text string }, userMsg string, imgData []byte, imgMime string, timeout time.Duration) (string, error) {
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
	messages := buildOpenAIMessages(systemPrompt, hist, userMsg, imgData, imgMime)
	body, err := json.Marshal(map[string]any{
		"model":       model,
		"messages":    messages,
		"temperature": 0.4,
		"max_tokens":  1024,
	})
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := crowllmHTTP.Do(req)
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
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", err
	}
	if len(parsed.Choices) == 0 {
		return "", fmt.Errorf("%s empty response", provider)
	}
	if outputLimitFinishReason(parsed.Choices[0].FinishReason) {
		return "", fmt.Errorf("%s response reached output token limit", provider)
	}
	if strings.TrimSpace(parsed.Choices[0].Message.Content) == "" {
		return "", fmt.Errorf("%s empty response", provider)
	}
	return strings.TrimSpace(parsed.Choices[0].Message.Content), nil
}

// crowllmTimeout bounds a single chat request. The free tier reports average
// latencies around 40s, so the wait budget must cover the slow tail.
const crowllmTimeout = 90 * time.Second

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

// hasSearchEvidence reports whether the reply is grounded for a live-fact
// question. External search snippets are the only evidence the model chain
// carries: the CrowLLM chat call has no native search grounding, so a reply
// to a search-worthy question without external snippets must not be shown.
func hasSearchEvidence(searchRequested, externalResults bool) bool {
	return !searchRequested || externalResults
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
