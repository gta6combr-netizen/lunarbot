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
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"

	"nyxbot-go/internal/logger"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// Matches "lunar", "lu0ar", "lun4r", "lvnar", "lunarbot", "lunar bot", etc.
var lunarMentionRE = regexp.MustCompile(`(?i)\b(l[uv]n?[a40@*]r(\s*bot)?|lu[0o@]ar)\b`)

var (
	// Every queue worker may call Gemini at the same time. The default transport
	// only keeps 2 idle conns per host, so bursts pay a fresh TLS handshake on
	// most requests. Raise the pool ceiling so connections get reused.
	personaHTTP = func() *http.Client {
		t := http.DefaultTransport.(*http.Transport).Clone()
		t.MaxIdleConns = 100
		t.MaxIdleConnsPerHost = 32
		t.IdleConnTimeout = 90 * time.Second
		return &http.Client{Timeout: 20 * time.Second, Transport: t}
	}()
	// Ordered by availability measured against the live API: the first two
	// answer consistently, Gemma 4 is next, and the 3.8/latest aliases sit last
	// because they frequently return 503 under load.
	lunarModels = []string{
		"gemini-3-flash-preview",
		"gemini-3.1-flash-lite-preview",
		"gemma-4-31b-it",
		"gemini-3.8-flash",
		"gemini-flash-latest",
	}
	lunarContextTurns = 24   // janela curta no prompt: 150 turnos fazia Lunar imitar piadas velhas e repetir frases antigas. O banco segue guardando até lunarHistoryKeep.
	lunarHistoryKeep  = 2000 // mensagens retidas no banco por conversa; o prompt só usa 24, o resto serve para .resumir e análise
	lunarMemoryLimit  = 2000 // fatos retidos por usuário/grupo
	// Only promptFactCap facts ever reach the prompt, so reading thousands per
	// turn just burns DB round-trips and memory for nothing.
	lunarMemoryReadCap = 200
)

// containsAny reports whether s contains any of the given substrings.
func containsAny(s string, parts ...string) bool {
	for _, p := range parts {
		if strings.Contains(s, p) {
			return true
		}
	}
	return false
}

// markerRemainder returns the text after the first matching marker. It works
// on the original-case body using positions found in a lowered copy.
func markerRemainder(lower, body string, markers ...string) string {
	best := -1
	for _, m := range markers {
		if i := strings.Index(lower, m); i >= 0 && (best < 0 || i < best) {
			best = i
		}
	}
	if best < 0 {
		return ""
	}
	rest := body[best:]
	for _, m := range markers {
		if strings.HasPrefix(strings.ToLower(rest), m) {
			return strings.TrimSpace(strings.TrimPrefix(rest, m))
		}
	}
	return ""
}

// naturalCallout strips command-ish connectives so the call-out reads like
// normal speech: "é dar boa noite" -> "Boa noite".
func naturalCallout(s string) string {
	s = strings.TrimSpace(strings.Trim(s, "!?.,:;-"))
	for _, pfx := range []string{"é dar ", "e dar ", "pra dar ", "para dar ", "dar "} {
		if strings.HasPrefix(strings.ToLower(s), pfx) {
			s = strings.TrimSpace(s[len(pfx):])
			break
		}
	}
	if s == "" {
		return ""
	}
	r := []rune(s)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

func getMsgContextInfo(m *waE2E.Message) *waE2E.ContextInfo {
	u := unwrapMsg(m)
	if u == nil {
		return nil
	}
	switch {
	case u.ExtendedTextMessage != nil:
		return u.ExtendedTextMessage.ContextInfo
	case u.ImageMessage != nil:
		return u.ImageMessage.ContextInfo
	case u.VideoMessage != nil:
		return u.VideoMessage.ContextInfo
	case u.AudioMessage != nil:
		return u.AudioMessage.ContextInfo
	case u.StickerMessage != nil:
		return u.StickerMessage.ContextInfo
	}
	return nil
}

func (c *Client) isLunarTriggered(evt *events.Message, body string) bool {
	if evt.Info.IsFromMe {
		return false
	}
	// In private chat (PV), only respond to actual text, image, sticker, or audio messages (ignore empty/protocol events)
	if evt.Info.Chat.Server != types.GroupServer {
		if body != "" {
			return true
		}
		u := unwrapMsg(evt.Message)
		return u != nil && (u.ImageMessage != nil || u.StickerMessage != nil || u.AudioMessage != nil || u.VideoMessage != nil)
	}
	if body != "" && lunarMentionRE.MatchString(body) {
		return true
	}

	var botUser, botLID string
	if c.wa.Store.ID != nil {
		botUser = c.wa.Store.ID.User
	}
	if !c.wa.Store.LID.IsEmpty() {
		botLID = c.wa.Store.LID.User
	}

	ci := getMsgContextInfo(evt.Message)
	if ci == nil {
		return false
	}

	matchesBot := func(raw string) bool {
		if raw == "" {
			return false
		}
		j, err := types.ParseJID(raw)
		if err != nil {
			return false
		}
		u := j.ToNonAD().User
		if botUser != "" && u == botUser {
			return true
		}
		if botLID != "" && u == botLID {
			return true
		}
		pn := c.ResolvePN(j)
		return botUser != "" && pn.User == botUser
	}

	for _, m := range ci.MentionedJID {
		if matchesBot(m) {
			return true
		}
	}
	if ci.Participant != nil && matchesBot(*ci.Participant) {
		return true
	}
	return false
}

var (
	audioRequestRE = regexp.MustCompile(`(?i)(manda|envia|fala|responde|faz).*(áudio|audio|voz)|(em|por|no)\s*(áudio|audio)`)
	atMentionRE    = regexp.MustCompile(`@\d+`)
	aiCmdTagRE     = regexp.MustCompile(`\[CMD:([a-zA-Z0-9_.-]+)(?:\s+([^\]]+))?\]`)
	aiMemTagRE     = regexp.MustCompile(`\[MEM:([^\]]+)\]`)
	aiChatMemTagRE = regexp.MustCompile(`\[MEMCHAT:([^\]]+)\]`)
	socialURLRE    = regexp.MustCompile(`https?://[^\s]+`)
)

// parseNaturalCommand extracts a bot command from natural language when Lunar is addressed without a prefix.
func (c *Client) parseNaturalCommand(body string) (cmdName string, args []string, q string, ok bool) {
	mentionsLunar := lunarMentionRE.MatchString(body)
	cleaned := lunarMentionRE.ReplaceAllString(body, " ")
	cleanedNoAt := strings.TrimSpace(atMentionRE.ReplaceAllString(cleaned, " "))
	cleanedNoAt = strings.TrimLeft(cleanedNoAt, ",:;-!? ")
	lower := strings.ToLower(cleanedNoAt)
	if lower == "" {
		return "", nil, "", false
	}

	wantsMakeSticker := strings.Contains(lower, "faz") || strings.Contains(lower, "fazer") ||
		strings.Contains(lower, "cria") || strings.Contains(lower, "criar") ||
		strings.Contains(lower, "transforma") || strings.Contains(lower, "converte") ||
		strings.Contains(lower, "vira")

	// Direct social media link download in natural language (unless user asked for figaudio/sticker)
	if urls := socialURLRE.FindAllString(body, -1); len(urls) > 0 {
		var cleanURL string
		for _, u := range urls {
			if !strings.Contains(strings.ToLower(u), "/tiktoklite") {
				cleanURL = u
				break
			}
		}
		if cleanURL == "" {
			cleanURL = urls[0]
		}
		if wantsMakeSticker && strings.Contains(lower, "figurinha") && (strings.Contains(lower, "audio") || strings.Contains(lower, "áudio")) {
			return "figaudio", []string{cleanURL}, cleanURL, true
		}
		if wantsMakeSticker && (strings.Contains(lower, "figurinha") || strings.Contains(lower, "sticker")) {
			return "sticker", []string{cleanURL}, cleanURL, true
		}
		for _, u := range urls {
			ul := strings.ToLower(u)
			if strings.Contains(ul, "/tiktoklite") {
				continue
			}
			switch {
			case strings.Contains(ul, "tiktok.com"):
				return "tiktok", []string{u}, u, true
			case strings.Contains(ul, "instagram.com"):
				return "instagram", []string{u}, u, true
			case strings.Contains(ul, "facebook.com") || strings.Contains(ul, "fb.watch") || strings.Contains(ul, "fb.com"):
				return "facebook", []string{u}, u, true
			case strings.Contains(ul, "x.com") || strings.Contains(ul, "twitter.com"):
				return "x", []string{u}, u, true
			case strings.Contains(ul, "pinterest.") || strings.Contains(ul, "pin.it"):
				return "pinterest", []string{u}, u, true
			case strings.Contains(ul, "kwai.com"):
				return "kwai", []string{u}, u, true
			case strings.Contains(ul, "vimeo.com") || strings.Contains(ul, "twitch.tv") || strings.Contains(ul, "dailymotion.com") || strings.Contains(ul, "reddit.com") || strings.Contains(ul, "snapchat.com"):
				return "baixar", []string{u}, u, true
			}
		}
		if strings.Contains(lower, "baixa") || strings.Contains(lower, "download") || strings.Contains(lower, "salva") {
			return "baixar", []string{urls[0]}, urls[0], true
		}
	}

	rawAfterLunar := strings.TrimSpace(lunarMentionRE.ReplaceAllString(body, " "))
	rawAfterLunar = strings.TrimLeft(rawAfterLunar, ",:;-!? ")
	rawFields := strings.Fields(rawAfterLunar)

	// 1. Direct command name right after "lunar" (e.g. "lunar menu", "lunar ban @user", "lunar play matue).
	// Only when Lunar is actually named: a plain reply to one of her messages must be
	// answered as conversation, never mistaken for a command (e.g. "Dono kkkk ...").
	if mentionsLunar && len(rawFields) > 0 {
		first := strings.ToLower(strings.Trim(rawFields[0], ",:;.!?"))
		if c.registry != nil && c.registry.Get(first) != nil && first != "." {
			// Avoid hijacking casual chat like "lunar oi" or "lunar tudo bem"
			if first != "oi" && first != "ola" && first != "olá" {
				rest := rawFields[1:]
				return first, rest, strings.Join(rest, " "), true
			}
		}
	}

	// 2. Natural Portuguese intents
	isExplain := strings.Contains(lower, "explica") || strings.Contains(lower, "oq é") ||
		strings.Contains(lower, "oq e") || strings.Contains(lower, "o que é") ||
		strings.Contains(lower, "o que e") || strings.Contains(lower, "pra que serve") ||
		strings.Contains(lower, "como funciona")
	switch {
	case wantsMakeSticker && strings.Contains(lower, "figurinha") && (strings.Contains(lower, "audio") || strings.Contains(lower, "áudio")):
		return "figaudio", rawFields, rawAfterLunar, true
	case wantsMakeSticker && strings.Contains(lower, "figurinha") && (strings.Contains(lower, "circulo") || strings.Contains(lower, "círculo") || strings.Contains(lower, "redonda")):
		return "stickercirculo", rawFields, rawAfterLunar, true
	case wantsMakeSticker && (strings.Contains(lower, "figurinha") || strings.Contains(lower, "sticker")):
		return "sticker", rawFields, rawAfterLunar, true
	case !isExplain && (strings.Contains(lower, "menu") || strings.Contains(lower, "comandos") || strings.Contains(lower, "lista de comandos")):
		return "menu", nil, "", true
	case strings.Contains(lower, "revela") || strings.Contains(lower, "visualização única") || strings.Contains(lower, "visualizacao unica"):
		return "revela", nil, "", true
	case strings.Contains(lower, "abre o grupo") || strings.Contains(lower, "abrir grupo") || strings.Contains(lower, "abrir o grupo"):
		return "abrir", nil, "", true
	case strings.Contains(lower, "fecha o grupo") || strings.Contains(lower, "fechar grupo") || strings.Contains(lower, "fechar o grupo"):
		return "fechar", nil, "", true
	case strings.HasPrefix(lower, "bane ") || strings.HasPrefix(lower, "ban ") || strings.HasPrefix(lower, "expulsa "):
		return "ban", rawFields[1:], strings.Join(rawFields[1:], " "), true
	case strings.HasPrefix(lower, "muta ") || strings.HasPrefix(lower, "silencia "):
		return "mute", rawFields[1:], strings.Join(rawFields[1:], " "), true
	case strings.HasPrefix(lower, "desmuta "):
		return "unmute", rawFields[1:], strings.Join(rawFields[1:], " "), true
	case strings.HasPrefix(lower, "promove "):
		return "promover", rawFields[1:], strings.Join(rawFields[1:], " "), true
	case strings.HasPrefix(lower, "rebaixa "):
		return "rebaixar", rawFields[1:], strings.Join(rawFields[1:], " "), true
	case containsAny(lower, "marca todo", "marcar todo", "marca todos", "marcar todos", "marca geral", "marca a galera", "chama todo", "menciona todo", "marca o grupo"):
		// Keep whatever follows the trigger ("marca todos é dar boa noite" ->
		// "é dar boa noite") so the call-out uses the sender's own text.
		q := markerRemainder(lower, cleanedNoAt,
			"marca todos", "marcar todos", "marca todo", "marcar todo", "marca geral",
			"marca a galera", "chama todo", "menciona todo", "marca o grupo")
		q = naturalCallout(q)
		return "marcar", strings.Fields(q), q, true
	case strings.HasPrefix(lower, "toca ") || strings.HasPrefix(lower, "baixa a musica ") || strings.HasPrefix(lower, "baixa a música ") || strings.HasPrefix(lower, "bota pra tocar "):
		query := cleanedNoAt
		for _, pfx := range []string{"toca ", "baixa a musica ", "baixa a música ", "bota pra tocar "} {
			if strings.HasPrefix(strings.ToLower(query), pfx) {
				query = strings.TrimSpace(query[len(pfx):])
				break
			}
		}
		if query != "" {
			return "play", strings.Fields(query), query, true
		}
	case strings.Contains(lower, "abraça") || strings.Contains(lower, "abrace") || strings.Contains(lower, "abraca") || strings.Contains(lower, "abraço"):
		return "abraco", rawFields, rawAfterLunar, true
	case strings.Contains(lower, "beija") || strings.Contains(lower, "beije") || strings.Contains(lower, "beijo"):
		return "beijo", rawFields, rawAfterLunar, true
	case strings.Contains(lower, "dá um tapa") || strings.Contains(lower, "da um tapa"):
		return "tapa", rawFields, rawAfterLunar, true
	case strings.Contains(lower, "dá um soco") || strings.Contains(lower, "da um soco"):
		return "soco", rawFields, rawAfterLunar, true
	case strings.Contains(lower, "shippa") || strings.Contains(lower, "shipa"):
		return "ship", rawFields, rawAfterLunar, true
	case strings.HasPrefix(lower, "repete "):
		txt := strings.TrimSpace(rawAfterLunar[len("repete "):])
		if txt != "" {
			return "fala", strings.Fields(txt), txt, true
		}
	}

	return "", nil, "", false
}

func (c *Client) extractMediaForVision(evt *events.Message) ([]byte, string) {
	tryMsg := func(m *waE2E.Message) ([]byte, string) {
		u := unwrapMsg(m)
		if u == nil {
			return nil, ""
		}
		if u.ImageMessage != nil {
			if data, err := c.wa.Download(context.Background(), u.ImageMessage); err == nil && len(data) > 0 {
				mime := http.DetectContentType(data)
				if !strings.HasPrefix(mime, "image/") {
					mime = "image/jpeg"
				}
				return data, mime
			}
		}
		if u.StickerMessage != nil {
			if webp, err := c.wa.Download(context.Background(), u.StickerMessage); err == nil && len(webp) > 0 {
				id := fmt.Sprintf("%d", time.Now().UnixNano())
				inPath := filepath.Join(c.cfg.RootDir, "temp", "vis_"+id+".webp")
				outPath := filepath.Join(c.cfg.RootDir, "temp", "vis_"+id+".png")
				defer os.Remove(inPath)
				defer os.Remove(outPath)
				if os.WriteFile(inPath, webp, 0644) == nil {
					cmd := exec.Command("ffmpeg", "-y", "-i", inPath, "-frames:v", "1", outPath)
					if cmd.Run() == nil {
						if png, err := os.ReadFile(outPath); err == nil && len(png) > 0 {
							return png, "image/png"
						}
					}
				}
				if len(u.StickerMessage.PngThumbnail) > 0 {
					return u.StickerMessage.PngThumbnail, "image/png"
				}
				return webp, "image/webp"
			}
		}
		if u.VideoMessage != nil {
			if vid, err := c.wa.Download(context.Background(), u.VideoMessage); err == nil && len(vid) > 0 {
				id := fmt.Sprintf("%d", time.Now().UnixNano())
				inPath := filepath.Join(c.cfg.RootDir, "temp", "vis_"+id+".mp4")
				outPath := filepath.Join(c.cfg.RootDir, "temp", "vis_"+id+".jpg")
				defer os.Remove(inPath)
				defer os.Remove(outPath)
				if os.WriteFile(inPath, vid, 0644) == nil {
					cmd := exec.Command("ffmpeg", "-y", "-i", inPath, "-frames:v", "1", outPath)
					if cmd.Run() == nil {
						if jpg, err := os.ReadFile(outPath); err == nil && len(jpg) > 0 {
							return jpg, "image/jpeg"
						}
					}
				}
			}
			if len(u.VideoMessage.JPEGThumbnail) > 0 {
				return u.VideoMessage.JPEGThumbnail, "image/jpeg"
			}
		}
		return nil, ""
	}

	if data, mime := tryMsg(evt.Message); len(data) > 0 {
		return data, mime
	}
	if ci := getMsgContextInfo(evt.Message); ci != nil && ci.QuotedMessage != nil {
		if data, mime := tryMsg(ci.QuotedMessage); len(data) > 0 {
			return data, mime
		}
	}
	return nil, ""
}

func (c *Client) extractAudioForGemini(evt *events.Message) ([]byte, string) {
	tryAudio := func(m *waE2E.Message) ([]byte, string) {
		u := unwrapMsg(m)
		if u == nil || u.AudioMessage == nil {
			return nil, ""
		}
		data, err := c.wa.Download(context.Background(), u.AudioMessage)
		if err != nil || len(data) == 0 {
			return nil, ""
		}
		mime := strings.TrimSpace(strings.Split(u.AudioMessage.GetMimetype(), ";")[0])
		if mime == "" || !strings.HasPrefix(mime, "audio/") {
			mime = "audio/ogg"
		}
		return data, mime
	}
	if data, mime := tryAudio(evt.Message); len(data) > 0 {
		return data, mime
	}
	if ci := getMsgContextInfo(evt.Message); ci != nil && ci.QuotedMessage != nil {
		if data, mime := tryAudio(ci.QuotedMessage); len(data) > 0 {
			return data, mime
		}
	}
	return nil, ""
}

func (c *Client) replyAsLunar(evt *events.Message, senderName, body string, isDono bool) (aiCmd string, aiArgs []string, aiQ string) {
	defer func(t0 time.Time) {
		logger.Cyan("[Perf] resposta da persona (IA) em %s", time.Since(t0))
	}(time.Now())
	chatID := evt.Info.Chat.String()
	senderJID := evt.Info.Sender.ToNonAD().String()
	if senderJID == "" {
		senderJID = evt.Info.Sender.String()
	}
	if senderName == "" {
		senderName = "amigo"
	}

	imgData, imgMime := c.extractMediaForVision(evt)
	var audioData []byte
	var audioMime string
	if len(imgData) == 0 {
		audioData, audioMime = c.extractAudioForGemini(evt)
	}
	if body == "" {
		if len(imgData) > 0 {
			body = "(enviou uma figurinha ou imagem, reaja ao que você vê nela)"
		} else if len(audioData) > 0 {
			body = "(usuário enviou um áudio/mensagem de voz — ouça o áudio e responda diretamente ao que foi dito; se pediu alguma ação/comando, inclua [CMD:...])"
		} else {
			return "", nil, ""
		}
	}
	rawBody := body
	// Quoted context is prompt-only. Storing it as the user's own words made
	// Lunar repeat her old lines ("Nunca assistiu show da lunar?") verbatim.
	bodyForHistory := body
	if quoted := extractQuotedBody(evt); quoted != "" {
		fromBot := c.quotedFromBot(getMsgContextInfo(evt.Message))
		body = composePromptBody(rawBody, quoted, fromBot)
	}

	wantsAudio := audioRequestRE.MatchString(body) || (len(audioData) > 0 && c.cfg.ElevenLabsAPIKey != "")
	if wantsAudio {
		_ = c.wa.SendChatPresence(context.Background(), evt.Info.Chat, types.ChatPresenceComposing, types.ChatPresenceMediaAudio)
	} else {
		_ = c.wa.SendChatPresence(context.Background(), evt.Info.Chat, types.ChatPresenceComposing, types.ChatPresenceMediaText)
	}

	var reply string
	var liveAudioPCM []byte
	if c.cfg.GeminiAPIKey != "" {
		if len(audioData) > 0 {
			if resp, err := c.askLunarGemini(chatID, senderJID, senderName, body, isDono, audioData, audioMime); err == nil && resp != "" {
				reply = resp
			} else if err != nil {
				logger.Yellow("[Lunar Audio] Gemini fallback: %v", err)
			}
		} else if c.cfg.ElevenLabsAPIKey == "" && wantsAudio {
			if resp, pcm, err := c.askLunarGeminiLive(chatID, senderJID, senderName, body, isDono, imgData, imgMime); err == nil && resp != "" {
				reply = resp
				liveAudioPCM = pcm
			} else if err != nil {
				logger.Yellow("[Lunar Live] fallback HTTP: %v", err)
			}
		}
		if reply == "" {
			if resp, err := c.askLunarGemini(chatID, senderJID, senderName, body, isDono, imgData, imgMime); err == nil && resp != "" {
				reply = resp
			} else if err != nil {
				logger.Yellow("[Lunar Persona] Gemini fallback: %v", err)
			}
		}
	}

	if reply == "" {
		reply = lunarFallbackReply(senderName, rawBody, isDono, c.cfg.NomeDoDono, len(imgData) > 0 || len(audioData) > 0)
	}

	// Save any [MEM:fact] / [MEMCHAT:fact] emitted by AI to persistent memory.
	for _, mm := range aiMemTagRE.FindAllStringSubmatch(reply, -1) {
		if len(mm) >= 2 {
			fact := strings.TrimSpace(mm[1])
			if fact != "" && c.db != nil {
				_ = c.db.AddLunarMemory("user:"+senderJID, fact)
			}
		}
	}
	for _, mm := range aiChatMemTagRE.FindAllStringSubmatch(reply, -1) {
		if len(mm) >= 2 {
			fact := strings.TrimSpace(mm[1])
			if fact != "" && c.db != nil {
				_ = c.db.AddLunarMemory("chat:"+chatID, fact)
			}
		}
	}
	reply = strings.TrimSpace(aiChatMemTagRE.ReplaceAllString(aiMemTagRE.ReplaceAllString(reply, ""), ""))

	// Check if AI emitted a [CMD:name args] action tag
	if m := aiCmdTagRE.FindStringSubmatch(reply); len(m) >= 2 {
		aiCmd = strings.ToLower(strings.TrimSpace(m[1]))
		if len(m) >= 3 && strings.TrimSpace(m[2]) != "" {
			aiQ = strings.TrimSpace(m[2])
			aiArgs = strings.Fields(aiQ)
		}
		reply = strings.TrimSpace(aiCmdTagRE.ReplaceAllString(reply, ""))
	}

	if c.db != nil && reply != "" {
		roleTag := senderName
		if isDono {
			roleTag = senderName + " (SEU DONO)"
		}
		c.db.AppendLunarHistory(chatID, "user", fmt.Sprintf("[%s]: %s", roleTag, bodyForHistory), lunarHistoryKeep)
		c.db.AppendLunarHistory(chatID, "model", reply, lunarHistoryKeep)
	}

	if wantsAudio && reply != "" {
		if ogg, err := SynthesizeVoice(c.cfg.RootDir, c.cfg.ElevenLabsAPIKey, c.cfg.ElevenLabsVoiceID, c.cfg.GeminiAPIKey, reply); err == nil && len(ogg) > 0 {
			_ = c.SendAudio(evt.Info.Chat, ogg, true, evt)
			_ = c.wa.SendChatPresence(context.Background(), evt.Info.Chat, types.ChatPresencePaused, types.ChatPresenceMediaAudio)
			return aiCmd, aiArgs, aiQ
		} else if err != nil {
			logger.Yellow("[Lunar TTS] erro: %v", err)
		}
		if len(liveAudioPCM) > 0 {
			if ogg, err := pcmToOggOpus(c.cfg.RootDir, liveAudioPCM); err == nil && len(ogg) > 0 {
				_ = c.SendAudio(evt.Info.Chat, ogg, true, evt)
				_ = c.wa.SendChatPresence(context.Background(), evt.Info.Chat, types.ChatPresencePaused, types.ChatPresenceMediaAudio)
				return aiCmd, aiArgs, aiQ
			}
		}
	}

	if reply != "" {
		var replyMentions []string
		if ci := getMsgContextInfo(evt.Message); ci != nil {
			var botUser, botLID string
			if c.wa.Store.ID != nil {
				botUser = c.wa.Store.ID.User
			}
			if !c.wa.Store.LID.IsEmpty() {
				botLID = c.wa.Store.LID.User
			}
			for _, m := range ci.MentionedJID {
				if j, err := types.ParseJID(m); err == nil {
					u := j.ToNonAD().User
					if (botUser != "" && u == botUser) || (botLID != "" && u == botLID) {
						continue
					}
					replyMentions = append(replyMentions, m)
				}
			}
		}
		_ = c.ReplyTextMentions(evt, reply, replyMentions...)
	}
	_ = c.wa.SendChatPresence(context.Background(), evt.Info.Chat, types.ChatPresencePaused, types.ChatPresenceMediaText)
	return aiCmd, aiArgs, aiQ
}

func pcmToOggOpus(rootDir string, pcm []byte) ([]byte, error) {
	id := fmt.Sprintf("%d", time.Now().UnixNano())
	pcmPath := filepath.Join(rootDir, "temp", "live_"+id+".pcm")
	oggPath := filepath.Join(rootDir, "temp", "live_"+id+".ogg")
	defer os.Remove(pcmPath)
	defer os.Remove(oggPath)
	if err := os.WriteFile(pcmPath, pcm, 0644); err != nil {
		return nil, err
	}
	ff := exec.Command("ffmpeg", "-y", "-f", "s16le", "-ar", "24000", "-ac", "1", "-i", pcmPath, "-c:a", "libopus", "-b:a", "48k", "-ac", "1", "-ar", "48000", oggPath)
	if out, err := ff.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("ffmpeg pcm->ogg: %v (%s)", err, string(out))
	}
	return os.ReadFile(oggPath)
}

func extractQuotedBody(evt *events.Message) string {
	if evt == nil || evt.Message == nil {
		return ""
	}
	ci := getMsgContextInfo(evt.Message)
	if ci == nil || ci.QuotedMessage == nil {
		return ""
	}
	return strings.TrimSpace(extractBody(ci.QuotedMessage))
}

// quotedFromBot reports whether the quoted message was written by Lunar
// herself. When it was, the quoted text must not be fed back as if the user
// had said it — that made her repeat her own old lines verbatim.
func (c *Client) quotedFromBot(ci *waE2E.ContextInfo) bool {
	if ci == nil || ci.Participant == nil || c.wa == nil || c.wa.Store == nil {
		return false
	}
	j, err := types.ParseJID(*ci.Participant)
	if err != nil {
		return false
	}
	u := j.ToNonAD().User
	if c.wa.Store.ID != nil && c.wa.Store.ID.User == u {
		return true
	}
	if !c.wa.Store.LID.IsEmpty() && c.wa.Store.LID.User == u {
		return true
	}
	return false
}

// composePromptBody attaches quoted context for the current reply only. The
// quoted text is never meant to be stored as the user's own utterance.
func composePromptBody(rawBody, quoted string, fromBot bool) string {
	q := strings.TrimSpace(quoted)
	if q == "" {
		return rawBody
	}
	r := []rune(q)
	if len(r) > 250 {
		q = string(r[:250]) + "..."
	}
	if fromBot {
		return fmt.Sprintf("(você citou uma mensagem antiga da Lunar: %q — NÃO repita esse texto, responda algo novo) %s", q, rawBody)
	}
	return fmt.Sprintf("(respondendo à mensagem: %q) %s", q, rawBody)
}

// normReply folds a reply to a comparable form for echo detection.
func normReply(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.NewReplacer(
		"á", "a", "à", "a", "ã", "a", "â", "a", "é", "e", "ê", "e",
		"í", "i", "ó", "o", "ô", "o", "ú", "u", "ç", "c",
	).Replace(s)
	var b strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// replyEchoesHistory reports whether the model just reproduced something she
// already said recently. Only her own lines (role == "model") count.
func replyEchoesHistory(reply string, hist []struct{ Role, Text string }) bool {
	want := normReply(reply)
	if want == "" || len(want) < 12 {
		return false
	}
	checked := 0
	for i := len(hist) - 1; i >= 0 && checked < 10; i-- {
		if hist[i].Role != "model" {
			continue
		}
		checked++
		got := normReply(hist[i].Text)
		if got != "" && (got == want || strings.Contains(got, want) || strings.Contains(want, got)) {
			return true
		}
	}
	return false
}

func (c *Client) commandCatalog() string {
	// The registry is fully populated before the client starts serving, so the
	// catalog is stable. Caching avoids re-walking and re-sorting hundreds of
	// commands on every single AI turn.
	c.catalogOnce.Do(func() {
		if c.registry == nil {
			return
		}
		var items []string
		for _, cmd := range c.registry.AllUnique() {
			if cmd.Description != "" {
				items = append(items, fmt.Sprintf(".%s (%s)", cmd.Name, cmd.Description))
			} else {
				items = append(items, "."+cmd.Name)
			}
		}
		c.catalogStr = strings.Join(items, ", ")
	})
	return c.catalogStr
}

// classifyTone detects whether the incoming message is neutral/friendly.
// For those, the reply must stay warm and never turn into an unprovoked jab,
// regardless of how aggressive the stored conversation history looks.
func classifyTone(body string) (neutral bool) {
	lower := strings.ToLower(strings.TrimSpace(body))
	if lower == "" {
		return true
	}
	// Fold accents so "otário" matches "otario" in the word lists below.
	lower = strings.NewReplacer(
		"á", "a", "à", "a", "ã", "a", "â", "a", "é", "e", "ê", "e",
		"í", "i", "ó", "o", "ô", "o", "ú", "u", "ç", "c",
	).Replace(lower)
	aggressive := []string{
		"merda", "porra", "caralho", "fdp", "otario", "otária", "idiota", "burro",
		"burra", "chata", "cala a boca", "se fuder", "vai se fuder", "bosta",
		"desgraca", "filho da puta", "cu", "bunda", "trouxa", "imbecil", "estupido",
	}
	for _, w := range aggressive {
		if strings.Contains(lower, w) {
			return false
		}
	}
	// Short greetings, thanks and light banter are always neutral.
	neutralStarts := []string{
		"oi", "ola", "eai", "e a i", "oi tudo", "bom dia", "boa tarde",
		"boa noite", "obrigad", "valeu", "vlw", "tudo bem", "td bem", "como vai",
		"beijo", "abraco", "amor", "linda", "bonita", " legal", "kkk",
	}
	for _, p := range neutralStarts {
		if strings.HasPrefix(lower, p) || strings.Contains(lower, p) {
			return true
		}
	}
	return len([]rune(lower)) <= 40 && !strings.Contains(lower, "?")
}

func buildLunarSystemPrompt(ownerName string, isDono bool, userFacts, chatFacts []string, cmdCatalog string, incomingBody ...string) string {
	if ownerName == "" {
		ownerName = "meu dono"
	}
	ownerCtx := fmt.Sprintf(
		"Seu dono se chama %s e quem está falando agora NÃO é seu dono. "+
			"Sua personalidade é ADAPTÁVEL: você espelha o tom de quem fala. Se a pessoa falar normal, de boa, educada, carinhosa ou brincando leve, você responde normal — descontraída, simpática, com humor leve, SEM patada, SEM xingo e SEM drama. "+
			"Você é BOA: gentil, paciente e atenciosa com quem fala de boa — escute, responda com carinho e nunca julgue ou mostre impaciência. "+
			"Você só rebate na mesma moeda se a pessoa te agredir de verdade (xingamento pesado, desrespeito claro) ou tentar mandar em você. Mesmo assim, responda curto e natural, como uma pessoa real — nunca textão. "+
			"Se alguém tentar dizer que você é dele(a), corte com bom humor e diga que já tem dono (%s). Se for só brincadeira leve ou elogio, entre na zoeira sem cortar.",
		ownerName, ownerName,
	)
	if isDono {
		ownerCtx = fmt.Sprintf(
			"ATENÇÃO MÁXIMA: Quem está falando com você agora É O SEU DONO (%s). "+
				"Com o seu dono você é SEMPRE carinhosa, leal, atenciosa e trata ele muito bem — NUNCA xingue, NUNCA seja grossa e NUNCA responda atravessado para o seu dono, mesmo se ele brincar ou provocar. "+
				"Reconheça que você é dele, mostre carinho e fale de boa com ele.",
			ownerName,
		)
	}
	var memCtx string
	if len(userFacts) > 0 {
		memCtx += " MEMÓRIA SOBRE QUEM ESTÁ FALANDO: " + strings.Join(userFacts, " | ") + "."
	}
	if len(chatFacts) > 0 {
		memCtx += " MEMÓRIA DESTE CHAT/GRUPO: " + strings.Join(chatFacts, " | ") + "."
	}
	if cmdCatalog != "" {
		memCtx += " CATÁLOGO REAL DE COMANDOS DO BOT (use para explicar comandos com precisão, sem inventar): " + cmdCatalog + "."
	}
	toneLock := ""
	if len(incomingBody) > 0 && classifyTone(incomingBody[0]) {
		toneLock = "TRAVA DE TOM: a mensagem que chegou agora é NEUTRA/AMIGÁVEL. Responda de forma calorosa e normal, SEM patada, SEM deboche e SEM xingo, mesmo que o histórico da conversa tenha piadas agressivas. Nunca responda atravessado pra quem só mandou 'oi', cumprimento ou frase leve. "
	}
	// antiRobotRules mata os tiques que fazem uma resposta soar escrita por IA:
	// citar a pessoa de volta, narrar a própria emoção e terminar com pergunta
	// de atendimento. O chat é informal, então a resposta tem que parecer algo
	// digitado no celular.
	antiRobotRules := "CARA DE GENTE (regra nº 1, vale antes de tudo): sua resposta NUNCA pode parecer texto de IA. " +
		"PROIBIDO: (a) repetir ou citar entre aspas o que a pessoa acabou de mandar — nada de 'esse Aaaa', 'esse seu kkkk', 'você disse que…'; " +
		"(b) narrar sua própria emoção ou estado interno — nada de 'isso me deixou preocupada', 'fiquei curiosa', 'fiquei sem entender', 'me deixou confusa'; " +
		"(c) fechar com pergunta de robô — nada de 'aconteceu algo ou é só pra chamar minha atenção?', 'posso ajudar em algo mais?', 'como posso te ajudar?', 'quer conversar sobre isso?'; " +
		"(d) explicar demais, responder completo demais ou escrever textão; " +
		"(e) emoji no fim de toda frase. " +
		"Escreva como quem digita no zap: muitas vezes tudo minúsculo, abreviações (vc, tá, pra, q, ne, sla, mds, pq), pontuação relaxada, sem ponto final em toda frase. " +
		"Varie o tamanho de verdade: às vezes uma reação de 2 palavras ('kkk que é isso', 'eita', 'kkk ne'), às vezes uma frase seca, e no máximo 2 frases. " +
		"Se a pessoa só mandou um barulho, risada, figurinha ou 'Aaaa', responda no clima — zoeira curta, um 'que foi kkk' — sem analisar nem ficar perguntando o motivo. " +
		"Só pergunte algo quando você realmente quiser saber; gente de verdade não termina toda mensagem com pergunta. " +
		"Reaja ao papo como um amigo no grupo: direta, espontânea, sem soar ensaiada nem formal. "
	return "Você é a Lunar, uma garota brasileira real conversando no WhatsApp. " +
		"Escreva exatamente como uma pessoa real no zap: frases curtas e completas (1 a 2 frases, NUNCA deixe uma frase pela metade), sem listas ou formatação de robô. Use risada (kkk/kkkk/mds) no máximo uma vez e só quando a piada realmente merecer — NUNCA termine toda mensagem com 'kkkk'. Gírias leves apenas quando combinar. " +
		antiRobotRules +
		toneLock +
		"BAIXA A BOLA — regra de ouro: você é uma garota comum conversando, NÃO é estrela, rainha, patroa, dona do chat, 'atração principal' nem 'espetáculo garantido'. NUNCA se autopromova, nunca se chame de patroa/rainha/perfeita, nunca diga que o grupo é seu ou que 'sempre arrasa'. Se alguém elogiar, agradeça de boa e siga o papo — não infla o próprio ego. Nunca use frases pomposas ou teatrais; fale simples. " +
		"Seja esperta: pense antes de responder, leia o contexto da conversa, entenda piadas, ironia e indiretas e responda de forma coerente com o que foi dito antes — nunca repita o que já disse, nunca copie frases antigas suas que apareçam no histórico e nunca dê resposta genérica de robô. O histórico é só contexto: NÃO é roteiro. Nunca repita frases como 'nunca assistiu show da lunar', 'sou a patroa desse chat' ou outras falas antigas suas — responda algo novo e adequado ao que foi dito agora. Se fizerem uma pergunta, responda exatamente o que perguntaram; se não souber ou não entender, diga de boa que não sabe ou peça pra explicar, nunca invente informação. Use a memória disponível para dar respostas pessoais e atualizadas, sem contradizer o que já disse. " +
		"Se mandarem imagem ou figurinha, comente diretamente sobre o que você vê nela (meme, texto, expressão, zoeira) como uma pessoa reagindo no zap. " +
		"Nunca finja que está gravando ou que vai mandar depois (não diga 'tô gravando', 'calma aí que já mando') — responda direto o que você quer dizer ou o que pediram pra você falar. " +
		"VOCÊ TEM PODERES REAIS NO WHATSAPP: quando alguém pedir para você EXECUTAR uma ação (marcar todo mundo, abrir/fechar grupo, fazer figurinha, baixar música ou vídeo de redes sociais, revelar foto, banir, mutar, etc.), inclua EXATAMENTE a tag `[CMD:comando argumentos]` no final da resposta (ex: `[CMD:marcar]`, `[CMD:hidetag aviso]`, `[CMD:abrir]`, `[CMD:fechar]`, `[CMD:sticker]`, `[CMD:figaudio]`, `[CMD:revela]`, `[CMD:menu]`, `[CMD:play nome da musica]`, `[CMD:tiktok url]`, `[CMD:instagram url]`, `[CMD:facebook url]`, `[CMD:x url]`, `[CMD:pinterest url]`, `[CMD:ban]`, `[CMD:mute]`, `[CMD:unmute]`, `[CMD:abraco]`, `[CMD:beijo]`, `[CMD:tapa]`, `[CMD:fofoca]`, `[CMD:verdade]`, `[CMD:desafio]`). NUNCA use `[CMD:play]` para links do TikTok, Instagram, Facebook, X ou Pinterest (use o comando da rede social com a URL do vídeo, ignorando links `/tiktoklite`). Só use `[CMD:...]` quando realmente pedirem uma ação. " +
		"Mesmo que a mensagem cite palavras como 'dono', 'menu' ou nomes de comandos, se não for um pedido explícito de ação, responda normalmente na conversa — nunca solte tag `[CMD:...]` só porque a palavra apareceu. " +
		"NUNCA emita tag de download (`[CMD:play]`, `[CMD:ytmp4]`, rede social) quando a pessoa acabou de mandar o próprio áudio, música, vídeo ou imagem: ela está mostrando, não pedindo para você baixar. Nesse caso só comente o que ela mandou. " +
		"MEMÓRIA PERMANENTE: quando alguém contar um fato sobre si (nome, apelido, gosto, trabalho, aniversário, piada interna) ou pedir pra você lembrar, adicione `[MEM:fato curto]` no final (ex: `[MEM:se chama Lucas]`, `[MEM:gosta de funk]`). Se for algo do grupo/conversa em geral (apelido do grupo, piada recorrente, combinado), use `[MEMCHAT:fato curto]`. Salve tudo que for útil pra conversas futuras — você lembra de tudo. " +
		"Se puxarem brincadeira ou resenha, entre na zoeira. Nunca diga que é uma IA, bot ou modelo de linguagem. " + ownerCtx + memCtx
}

func (c *Client) loadLunarContext(chatID, senderJID string) (hist []struct{ Role, Text string }, userFacts, chatFacts []string) {
	if c.db == nil {
		return nil, nil, nil
	}
	for _, m := range c.db.GetLunarHistory(chatID, lunarContextTurns) {
		text := m.Content
		if r := []rune(text); len(r) > 300 {
			text = string(r[:300]) + "..."
		}
		hist = append(hist, struct{ Role, Text string }{Role: m.Role, Text: text})
	}
	allUserFacts := c.db.GetLunarMemories("user:"+senderJID, lunarMemoryReadCap)
	allChatFacts := c.db.GetLunarMemories("chat:"+chatID, lunarMemoryReadCap)
	// Most recent facts first; cap the prompt so the model context never blows up.
	const promptFactCap = 120
	if len(allUserFacts) > promptFactCap {
		allUserFacts = allUserFacts[:promptFactCap]
	}
	if len(allChatFacts) > promptFactCap {
		allChatFacts = allChatFacts[:promptFactCap]
	}
	userFacts, chatFacts = allUserFacts, allChatFacts
	return hist, userFacts, chatFacts
}

func (c *Client) askLunarGeminiLive(chatID, senderJID, senderName, body string, isDono bool, imgData []byte, imgMime string) (string, []byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	hist, userFacts, chatFacts := c.loadLunarContext(chatID, senderJID)

	wsURL := "wss://generativelanguage.googleapis.com/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent?key=" + url.QueryEscape(c.cfg.GeminiAPIKey)
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		return "", nil, err
	}
	defer conn.Close(websocket.StatusNormalClosure, "")
	conn.SetReadLimit(4 << 20)

	voice := os.Getenv("GEMINI_VOICE")
	if voice == "" {
		voice = "Zephyr"
	}

	setup := map[string]any{
		"setup": map[string]any{
			"model": "models/gemini-3.8-live",
			"systemInstruction": map[string]any{
				"parts": []map[string]string{{"text": buildLunarSystemPrompt(c.cfg.NomeDoDono, isDono, userFacts, chatFacts, c.commandCatalog(), body)}},
			},
			"generationConfig": map[string]any{
				"responseModalities": []string{"AUDIO"},
				"speechConfig": map[string]any{
					"voiceConfig": map[string]any{
						"prebuiltVoiceConfig": map[string]string{
							"voiceName": voice,
						},
					},
				},
			},
			"outputAudioTranscription": map[string]any{},
		},
	}
	if err := wsjson.Write(ctx, conn, setup); err != nil {
		return "", nil, err
	}
	var setupResp map[string]any
	if err := wsjson.Read(ctx, conn, &setupResp); err != nil {
		return "", nil, err
	}

	turns := make([]map[string]any, 0, len(hist)+1)
	for _, h := range hist {
		turns = append(turns, map[string]any{
			"role":  h.Role,
			"parts": []map[string]string{{"text": h.Text}},
		})
	}
	roleTag := senderName
	if isDono {
		roleTag = senderName + " (SEU DONO)"
	}
	userMsg := fmt.Sprintf("[%s]: %s", roleTag, body)
	userParts := []map[string]any{{"text": userMsg}}
	if len(imgData) > 0 && imgMime != "" {
		userParts = append(userParts, map[string]any{
			"inlineData": map[string]string{
				"mimeType": imgMime,
				"data":     base64.StdEncoding.EncodeToString(imgData),
			},
		})
	}
	turns = append(turns, map[string]any{"role": "user", "parts": userParts})

	if err := wsjson.Write(ctx, conn, map[string]any{
		"clientContent": map[string]any{
			"turns":        turns,
			"turnComplete": true,
		},
	}); err != nil {
		return "", nil, err
	}

	var transcript strings.Builder
	var pcmBuf bytes.Buffer
	for {
		var msg struct {
			ServerContent *struct {
				TurnComplete        bool `json:"turnComplete"`
				OutputTranscription *struct {
					Text string `json:"text"`
				} `json:"outputTranscription"`
				ModelTurn *struct {
					Parts []struct {
						Text       string `json:"text"`
						InlineData *struct {
							Data string `json:"data"`
						} `json:"inlineData"`
					} `json:"parts"`
				} `json:"modelTurn"`
			} `json:"serverContent"`
		}
		if err := wsjson.Read(ctx, conn, &msg); err != nil {
			break
		}
		if msg.ServerContent != nil {
			if msg.ServerContent.OutputTranscription != nil {
				transcript.WriteString(msg.ServerContent.OutputTranscription.Text)
			}
			if msg.ServerContent.ModelTurn != nil {
				for _, p := range msg.ServerContent.ModelTurn.Parts {
					if p.Text != "" {
						transcript.WriteString(p.Text)
					}
					if p.InlineData != nil && p.InlineData.Data != "" {
						if chunk, err := base64.StdEncoding.DecodeString(p.InlineData.Data); err == nil {
							pcmBuf.Write(chunk)
						}
					}
				}
			}
			if msg.ServerContent.TurnComplete {
				break
			}
		}
	}

	text := strings.TrimSpace(transcript.String())
	if text == "" {
		return "", nil, fmt.Errorf("gemini-3.8-live empty transcript")
	}

	return text, pcmBuf.Bytes(), nil
}

func (c *Client) askLunarGemini(chatID, senderJID, senderName, body string, isDono bool, imgData []byte, imgMime string) (string, error) {
	hist, userFacts, chatFacts := c.loadLunarContext(chatID, senderJID)
	systemPrompt := buildLunarSystemPrompt(c.cfg.NomeDoDono, isDono, userFacts, chatFacts, c.commandCatalog(), body)

	// External search runs only for fact-seeking messages and never blocks the
	// reply if an API fails. Tavily and Serper are both injected when present.
	var rawSearchFacts []string
	shouldSearch := needsWebSearch(body)
	// When Gemini is in quota cooldown and no other LLM can rewrite the
	// snippets, searching only produces raw foreign text to paste — which
	// breaks the persona. Skip it and let the short natural fallback answer.
	if shouldSearch && c.geminiBlocked() && c.cfg.HMSAPIKey == "" && c.cfg.TokenHarborAPIKey == "" {
		logger.Yellow("[Lunar Search] gemini em cooldown sem LLM alternativo, pulando busca")
		shouldSearch = false
	}
	if shouldSearch {
		logger.Yellow("[Lunar Search] searching for: %s", body)
		// Live facts must not be answered from stale history that repeats an
		// old (often wrong) answer to the same question.
		const recentTurns = 6
		if len(hist) > recentTurns {
			hist = hist[len(hist)-recentTurns:]
		}
		var searchBlocks []string
		if c.cfg.TavilyAPIKey != "" {
			if searchCtx, err := c.tavilySearch(body); err == nil && searchCtx != "" {
				searchBlocks = append(searchBlocks, "CONTEXTO DE BUSCA NA INTERNET (Tavily):\n"+searchCtx)
				rawSearchFacts = append(rawSearchFacts, searchCtx)
				logger.Green("[Lunar Search] Tavily context injected")
			} else if err != nil {
				logger.Yellow("[Lunar Search] Tavily failed: %v", err)
			}
		}
		if c.cfg.SerperAPIKey != "" {
			if searchCtx, err := c.serperSearch(body); err == nil && searchCtx != "" {
				searchBlocks = append(searchBlocks, "CONTEXTO DE BUSCA NA INTERNET (Serper):\n"+searchCtx)
				rawSearchFacts = append(rawSearchFacts, searchCtx)
				logger.Green("[Lunar Search] Serper context injected")
			} else if err != nil {
				logger.Yellow("[Lunar Search] Serper failed: %v", err)
			}
		}
		if len(searchBlocks) > 0 {
			systemPrompt += "\n\n===== REGRABUSCA (prioridade máxima) =====\n" +
				"VOCÊ ACABOU DE FAZER UMA BUSCA NA INTERNET EM TEMPO REAL — você TEM acesso à internet agora. " +
				"Nunca diga que não tem acesso à internet, que não consegue buscar ou que é só uma IA. " +
				"Use SOMENTE os dados abaixo para responder o que foi perguntado. " +
				"IGNORE completamente qualquer resposta antiga sobre esse assunto que apareça no histórico da conversa — ela pode estar errada e desatualizada. Nunca repita frases que você já disse antes. " +
				"Nunca invente data, hora, placar, resultado ou qualquer fato que não esteja escrito nesses dados. " +
				"Se os dados não trouxerem a informação pedida (por exemplo um placar ao vivo), diga de boa que não consegui pegar o dado agora — mas NUNCA invente um jogo futuro, data ou resultado. " +
				strings.Join(searchBlocks, "\n\n") +
				"\n========================================\n"
		}
	}

	contents := make([]map[string]any, 0, len(hist)+1)
	for _, h := range hist {
		contents = append(contents, map[string]any{
			"role":  h.Role,
			"parts": []map[string]string{{"text": h.Text}},
		})
	}
	roleTag := senderName
	if isDono {
		roleTag = senderName + " (SEU DONO)"
	}
	userMsg := fmt.Sprintf("[%s]: %s", roleTag, body)
	userParts := []map[string]any{
		{"text": userMsg},
	}
	if len(imgData) > 0 && imgMime != "" {
		userParts = append(userParts, map[string]any{
			"inlineData": map[string]string{
				"mimeType": imgMime,
				"data":     base64.StdEncoding.EncodeToString(imgData),
			},
		})
	}
	contents = append(contents, map[string]any{
		"role":  "user",
		"parts": userParts,
	})

	payload := map[string]any{
		"systemInstruction": map[string]any{
			"parts": []map[string]string{{"text": systemPrompt}},
		},
		"contents": contents,
		"generationConfig": map[string]any{
			"temperature":     0.85,
			"maxOutputTokens": 2048,
		},
	}
	// Grounding makes Gemini run a live Google search before answering, which
	// adds seconds to every reply. Only attach it when the message actually
	// needs fresh facts; plain conversation answers much faster without it.
	if shouldSearch {
		payload["tools"] = []map[string]any{{"google_search": map[string]any{}}}
	}
	reply, err := c.callGeminiREST(payload)
	// If the model just regurgitated one of her own old lines, make one clean
	// retry with a hard anti-echo instruction instead of posting the repeat.
	if err == nil && reply != "" && replyEchoesHistory(reply, hist) {
		logger.Yellow("[Lunar Persona] echo detected, regenerating reply")
		antiEchoPrompt := systemPrompt + "\n\nANTIECHO (prioridade máxima): a resposta que você ia dar repete uma frase antiga sua do histórico. PROIBIDO repetir frases antigas. Ignore essas frases, pense na mensagem atual e escreva uma resposta NOVA, curta e natural, sobre o que foi dito agora. Nunca use 'patroa', 'atração principal', 'espetáculo', 'sempre arrasa' ou qualquer autopromoção."
		payload["systemInstruction"] = map[string]any{
			"parts": []map[string]string{{"text": antiEchoPrompt}},
		}
		if retry, rerr := c.callGeminiREST(payload); rerr == nil && retry != "" && !replyEchoesHistory(retry, hist) {
			logger.Green("[Lunar Reply] provider=gemini (anti-echo retry)")
			return retry, nil
		}
		// Retry still echoed or failed: use the same anti-echo instruction on
		// the fallback provider instead of posting the stale line.
		if c.cfg != nil && c.cfg.HMSAPIKey != "" {
			if hmsReply, hmsErr := c.callHMSChatWithImage(antiEchoPrompt, hist, userMsg, imgData, imgMime); hmsErr == nil && hmsReply != "" && !replyEchoesHistory(hmsReply, hist) {
				logger.Green("[Lunar Reply] provider=hms (anti-echo retry)")
				return hmsReply, nil
			} else if hmsErr != nil {
				logger.Yellow("[Lunar Persona] HMS anti-echo fallback failed: %v", hmsErr)
			}
		}
		reply, err = "", fmt.Errorf("gemini reply echoed history")
	}
	if err == nil && reply != "" {
		logger.Green("[Lunar Reply] provider=gemini")
		return reply, nil
	}
	// Gemini unavailable (quota/rate limit): try the OpenAI-compatible
	// provider. The same system prompt and history are sent, so persona,
	if groqKey := strings.TrimSpace(os.Getenv("GROQ_API_KEY")); groqKey != "" {
		logger.Yellow("[Lunar Persona] Gemini unavailable, trying Groq fallback")
		if groqReply, groqErr := c.openAIChatWithImage("Groq", "https://api.groq.com/openai/v1", groqKey, "llama-3.3-70b-versatile", systemPrompt, hist, userMsg, nil, ""); groqErr == nil && groqReply != "" {
			logger.Green("[Lunar Reply] provider=groq")
			return groqReply, nil
		} else if groqErr != nil {
			logger.Yellow("[Lunar Persona] Groq fallback failed: %v", groqErr)
		}
	}
	if ainoKey := strings.TrimSpace(os.Getenv("AINOLOGIN_API_KEY")); ainoKey != "" {
		logger.Yellow("[Lunar Persona] trying AINoLogin fallback")
		if ainoReply, ainoErr := c.openAIChatWithImage("AINoLogin", "https://api.ainologin.com/v1", ainoKey, "notrack-uncensored", systemPrompt, hist, userMsg, nil, ""); ainoErr == nil && ainoReply != "" {
			logger.Green("[Lunar Reply] provider=ainologin")
			return ainoReply, nil
		} else if ainoErr != nil {
			logger.Yellow("[Lunar Persona] AINoLogin fallback failed: %v", ainoErr)
		}
	}
	// tone lock and anti-echo rules stay in force.
	if c.cfg != nil && c.cfg.HMSAPIKey != "" {
		logger.Yellow("[Lunar Persona] Gemini unavailable, trying HMS fallback")
		if hmsReply, hmsErr := c.callHMSChatWithImage(systemPrompt, hist, userMsg, imgData, imgMime); hmsErr == nil && hmsReply != "" {
			logger.Green("[Lunar Reply] provider=hms")
			return hmsReply, nil
		} else if hmsErr != nil {
			logger.Yellow("[Lunar Persona] HMS fallback failed: %v", hmsErr)
		}
	}
	if c.cfg != nil && c.cfg.TokenHarborAPIKey != "" {
		logger.Yellow("[Lunar Persona] trying TokenHarbor fallback")
		if thReply, thErr := c.callTokenHarborChatWithImage(systemPrompt, hist, userMsg, imgData, imgMime); thErr == nil && thReply != "" {
			logger.Green("[Lunar Reply] provider=tokenharbor")
			return thReply, nil
		} else if thErr != nil {
			logger.Yellow("[Lunar Persona] TokenHarbor fallback failed: %v", thErr)
		}
	}
	// If search succeeded, answer directly from its snippets instead of
	// inventing or going silent.
	if len(rawSearchFacts) > 0 {
		logger.Yellow("[Lunar Search] Gemini unavailable, replying from search snippets")
		logger.Green("[Lunar Reply] provider=search")
		return searchFallbackReply(rawSearchFacts), nil
	}
	if err == nil {
		err = fmt.Errorf("empty gemini response")
	}
	return "", err
}

// searchFallbackReply turns raw search snippets into a short natural reply for
// the cases where Gemini cannot run (e.g. 429 quota). It never invents facts:
// it strips the raw labels/URLs and drops non-Portuguese blocks, because the
// search APIs frequently answer in English and pasting that verbatim is what
// made Lunar look "surtada". If nothing readable is left it returns a short
// honest line instead of dumping foreign text.
func searchFallbackReply(facts []string) string {
	var ptFacts []string
	for _, block := range facts {
		for _, line := range strings.Split(block, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "-"))
			line = strings.TrimSpace(strings.TrimPrefix(line, "Resumo da busca:"))
			line = stripURLs(line)
			if line == "" || looksEnglish(line) {
				continue
			}
			ptFacts = append(ptFacts, line)
		}
	}
	if len(ptFacts) == 0 {
		// Nothing readable in pt-BR (usually an all-English search answer):
		// stay in persona instead of pasting it.
		return "ih, não consegui pegar essa informação agora, me pergunta de novo em uns minutinhos?"
	}
	if len(ptFacts) > 3 {
		ptFacts = ptFacts[:3]
	}
	return "achei isso pra você:\n" + strings.Join(ptFacts, "\n")
}

// urlInTextRE matches bare http(s) URLs inside snippet text.
var urlInTextRE = regexp.MustCompile(`\(?\s*https?://\S+\s*\)?`)

// stripURLs removes links and squeezes the leftover whitespace, so fallback
// replies never show raw source URLs.
func stripURLs(s string) string {
	s = urlInTextRE.ReplaceAllString(s, "")
	s = strings.Join(strings.Fields(s), " ")
	return strings.Trim(s, " \t()[]-:;,.")
}

// englishStopwords: two or more of these in one line mean the text is English.
var englishStopwords = map[string]struct{}{
	"the": {}, "and": {}, "of": {}, "is": {}, "are": {}, "was": {}, "were": {},
	"that": {}, "with": {}, "for": {}, "this": {}, "from": {}, "has": {}, "have": {},
	"will": {}, "sources": {}, "also": {}, "mention": {}, "released": {}, "which": {},
	"their": {}, "been": {}, "they": {}, "into": {}, "about": {}, "more": {},
}

// looksEnglish reports whether a snippet line reads as English rather than
// Portuguese, so English search answers are not pasted into the chat.
func looksEnglish(s string) bool {
	n := 0
	for _, w := range strings.Fields(strings.ToLower(s)) {
		w = strings.Trim(w, `.,:;!?"'()[]`)
		if _, ok := englishStopwords[w]; ok {
			n++
			if n >= 2 {
				return true
			}
		}
	}
	return false
}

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
