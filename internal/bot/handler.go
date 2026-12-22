package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"nyxbot-go/internal/commands"
	"nyxbot-go/internal/config"
	"nyxbot-go/internal/logger"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

var (
	linkRE        = regexp.MustCompile(`(?i)(https?://[^\s]+)|(www\.[^\s]+)|(wa\.me/[^\s]+)|(chat\.whatsapp\.com/[^\s]+)`)
	atAllRE       = regexp.MustCompile(`(?i)(?:^|\s)@(?:todos|all)\b`)
	groupInviteRE = regexp.MustCompile(`(?i)chat\.whatsapp\.com/`)
)

// logErr registers best-effort failures (message deletes, sends) in the log
// instead of silently dropping them with `_ =`.
func logErr(op string, err error) {
	if err != nil {
		logger.Yellow("[ignored] %s: %v", op, err)
	}
}

// mediaGuard maps a message type to the group_feature that blocks it.
func mediaGuard(m *waE2E.Message) (feature, label string) {
	u := unwrapMsg(m)
	if u == nil {
		return "", ""
	}
	switch {
	case u.ImageMessage != nil:
		return "antiimg", "imagem"
	case u.AudioMessage != nil:
		return "antiaudio", "áudio"
	case u.VideoMessage != nil:
		return "antivideo", "vídeo"
	case u.DocumentMessage != nil:
		return "antidoc", "documento"
	case u.StickerMessage != nil:
		return "antisticker", "figurinha"
	case u.ContactMessage != nil || u.ContactsArrayMessage != nil:
		return "anticontato", "contato"
	case u.ProductMessage != nil:
		return "anticatalogo", "catálogo"
	case u.LocationMessage != nil || u.LiveLocationMessage != nil:
		return "antiloc", "localização"
	}
	return "", ""
}

// aiBanAllowed keeps the AI action path owner-only and private-only. The
// command handler still validates that both destination and target are explicit.
func aiBanAllowed(isDono, isGroup bool) bool {
	return isDono && !isGroup
}

// aiDownloadCmds are the commands that dump a file into the chat. When the
// persona asks for one of them without anyone requesting a download, the group
// eats an extra card plus audio for free — that is how Lunar answered a shared
// song with a stray .play of a track that did not exist ("Áudio do YouTube").
var aiDownloadCmds = map[string]bool{
	"play": true, "ytmp4": true, "ytsearch": true, "pinterest": true,
	"tomp3": true, "tiktok": true, "instagram": true, "facebook": true,
	"x": true, "kwai": true, "baixar": true,
}

// aiDownloadBlocked reports whether a download the persona asked for must be
// dropped: the member just shared media (audio, video, image, sticker,
// document) and asked for nothing, so they are showing it, not requesting a
// copy. Real requests arrive earlier — parseNaturalCommand ("lunar toca ...")
// handles them before the persona runs, and a pasted link keeps the download.
func aiDownloadBlocked(evt *events.Message, body, cmdName string) bool {
	if !aiDownloadCmds[cmdName] {
		return false
	}
	u := unwrapMsg(evt.Message)
	if u == nil {
		return false
	}
	shared := u.AudioMessage != nil || u.VideoMessage != nil ||
		u.ImageMessage != nil || u.StickerMessage != nil || u.DocumentMessage != nil
	if !shared {
		return false
	}
	if linkRE.MatchString(body) {
		return false
	}
	lower := strings.ToLower(body)
	for _, ask := range []string{"toca", "play", "baixa", "download", "salva", "extrai", "me manda", "manda o", "quero ouvir"} {
		if strings.Contains(lower, ask) {
			return false
		}
	}
	return true
}

func (c *Client) seenMessage(id string) bool {
	if id == "" {
		return false
	}
	now := time.Now()
	c.seenMu.Lock()
	defer c.seenMu.Unlock()
	if _, ok := c.seen[id]; ok {
		return true
	}
	c.seen[id] = now
	if len(c.seen) > 1000 {
		for k, t := range c.seen {
			if now.Sub(t) > time.Minute {
				delete(c.seen, k)
			}
		}
	}
	return false
}

func unwrapMsg(m *waE2E.Message) *waE2E.Message {
	if m == nil {
		return nil
	}
	cur := m
	for i := 0; i < 6; i++ {
		var next *waE2E.Message
		switch {
		case cur.EphemeralMessage != nil && cur.EphemeralMessage.Message != nil:
			next = cur.EphemeralMessage.Message
		case cur.ViewOnceMessage != nil && cur.ViewOnceMessage.Message != nil:
			next = cur.ViewOnceMessage.Message
		case cur.ViewOnceMessageV2 != nil && cur.ViewOnceMessageV2.Message != nil:
			next = cur.ViewOnceMessageV2.Message
		case cur.ViewOnceMessageV2Extension != nil && cur.ViewOnceMessageV2Extension.Message != nil:
			next = cur.ViewOnceMessageV2Extension.Message
		case cur.DocumentWithCaptionMessage != nil && cur.DocumentWithCaptionMessage.Message != nil:
			next = cur.DocumentWithCaptionMessage.Message
		case cur.EditedMessage != nil && cur.EditedMessage.Message != nil:
			next = cur.EditedMessage.Message
		}
		if next == nil || next == cur {
			break
		}
		cur = next
	}
	return cur
}

func extractBody(m *waE2E.Message) string {
	u := unwrapMsg(m)
	if u == nil {
		return ""
	}
	switch {
	case u.Conversation != nil:
		return *u.Conversation
	case u.ExtendedTextMessage != nil && u.ExtendedTextMessage.Text != nil:
		return *u.ExtendedTextMessage.Text
	case u.ImageMessage != nil && u.ImageMessage.Caption != nil:
		return *u.ImageMessage.Caption
	case u.VideoMessage != nil && u.VideoMessage.Caption != nil:
		return *u.VideoMessage.Caption
	case u.DocumentMessage != nil && u.DocumentMessage.Caption != nil:
		return *u.DocumentMessage.Caption
	case u.ButtonsResponseMessage != nil && u.ButtonsResponseMessage.GetSelectedButtonID() != "":
		return u.ButtonsResponseMessage.GetSelectedButtonID()
	case u.ButtonsResponseMessage != nil && u.ButtonsResponseMessage.GetSelectedDisplayText() != "":
		return u.ButtonsResponseMessage.GetSelectedDisplayText()
	case u.ListResponseMessage != nil && u.ListResponseMessage.GetSingleSelectReply().GetSelectedRowID() != "":
		return u.ListResponseMessage.GetSingleSelectReply().GetSelectedRowID()
	case u.ListResponseMessage != nil && u.ListResponseMessage.Title != nil:
		return *u.ListResponseMessage.Title
	case u.InteractiveResponseMessage != nil && u.InteractiveResponseMessage.GetNativeFlowResponseMessage() != nil:
		if pjson := u.InteractiveResponseMessage.GetNativeFlowResponseMessage().GetParamsJSON(); pjson != "" {
			var parsed struct {
				ID         string `json:"id"`
				SelectedID string `json:"selectedId"`
			}
			if json.Unmarshal([]byte(pjson), &parsed) == nil {
				if parsed.ID != "" {
					return parsed.ID
				}
				if parsed.SelectedID != "" {
					return parsed.SelectedID
				}
			}
		}
		return u.InteractiveResponseMessage.GetBody().GetText()
	case u.TemplateButtonReplyMessage != nil && u.TemplateButtonReplyMessage.GetSelectedID() != "":
		return u.TemplateButtonReplyMessage.GetSelectedID()
	case u.TemplateButtonReplyMessage != nil && u.TemplateButtonReplyMessage.SelectedDisplayText != nil:
		return *u.TemplateButtonReplyMessage.SelectedDisplayText
	case u.GroupInviteMessage != nil && u.GroupInviteMessage.Caption != nil:
		return *u.GroupInviteMessage.Caption
	}
	return ""
}

// isInteractiveReply reports whether the message came from a button or list tap.
func isInteractiveReply(m *waE2E.Message) bool {
	u := unwrapMsg(m)
	if u == nil {
		return false
	}
	return u.ButtonsResponseMessage != nil ||
		u.ListResponseMessage != nil ||
		u.InteractiveResponseMessage != nil ||
		u.TemplateButtonReplyMessage != nil
}

func hasLink(m *waE2E.Message, body string) bool {
	if linkRE.MatchString(body) {
		return true
	}
	u := unwrapMsg(m)
	if u == nil {
		return false
	}
	if u.GroupInviteMessage != nil {
		return true
	}
	if u.ExtendedTextMessage != nil && u.ExtendedTextMessage.MatchedText != nil {
		if linkRE.MatchString(*u.ExtendedTextMessage.MatchedText) {
			return true
		}
	}
	return false
}

const (
	floodWindow = 60 * time.Second
	floodLimit  = 6
)

func (c *Client) checkFlood(groupID, userID string) bool {
	key := groupID + ":" + userID
	now := time.Now()
	c.floodMu.Lock()
	defer c.floodMu.Unlock()
	times := c.flood[key]
	var fresh []time.Time
	for _, t := range times {
		if now.Sub(t) < floodWindow {
			fresh = append(fresh, t)
		}
	}
	fresh = append(fresh, now)
	c.flood[key] = fresh
	return len(fresh) >= floodLimit
}

// clearFlood resets the counter after a penalty so a muted user starts fresh.
func (c *Client) clearFlood(groupID, userID string) {
	c.floodMu.Lock()
	delete(c.flood, groupID+":"+userID)
	c.floodMu.Unlock()
}

const (
	repeatWindow   = 30 * time.Second
	repeatLimit    = 3
	repeatMinChars = 2
)

type repeatTrack struct {
	text  string
	count int
	until time.Time
}

// isRepeat reports whether the same short message is being sent over and over
// by the same person. Short greetings ("oi") are the common case.
func (c *Client) isRepeat(groupID, userID, text string) bool {
	text = strings.TrimSpace(text)
	if len([]rune(text)) < repeatMinChars {
		return false
	}
	key := groupID + ":" + userID
	now := time.Now()
	c.repeatMu.Lock()
	defer c.repeatMu.Unlock()
	tr := c.repeat[key]
	if tr.text != text || now.After(tr.until) {
		c.repeat[key] = repeatTrack{text: text, count: 1, until: now.Add(repeatWindow)}
		return false
	}
	tr.count++
	tr.until = now.Add(repeatWindow)
	c.repeat[key] = tr
	return tr.count >= repeatLimit
}

// clearRepeatReset drops the streak after the bot refuses to answer.
func (c *Client) clearRepeat(groupID, userID string) {
	c.repeatMu.Lock()
	delete(c.repeat, groupID+":"+userID)
	c.repeatMu.Unlock()
}

// simiLast is the previous message in a group, kept so the next message from
// someone else can be learned as a reply to it.
type simiLast struct {
	text   string
	sender string
	at     time.Time
}

const (
	simiMinChars = 2
	simiMaxChars = 300
	simiTTL      = 5 * time.Minute
)

// learnSimi records the current message as a possible reply to the previous
// message of another member in the same group.
func (c *Client) learnSimi(groupID, sender, text string) {
	text = strings.TrimSpace(text)
	if n := len([]rune(text)); n < simiMinChars || n > simiMaxChars {
		return
	}
	now := time.Now()

	c.simiMu.Lock()
	prev, ok := c.simi[groupID]
	c.simi[groupID] = simiLast{text: text, sender: sender, at: now}
	if len(c.simi) > 500 {
		for k, v := range c.simi {
			if now.Sub(v.at) > simiTTL {
				delete(c.simi, k)
			}
		}
	}
	c.simiMu.Unlock()

	if !ok || prev.sender == sender || now.Sub(prev.at) > simiTTL {
		return
	}
	if err := c.db.LearnSimiPair(groupID, prev.text, text); err != nil {
		logger.Yellow("[Simi] falha ao aprender par: %v", err)
	}
}

func samePhone(a, b string) bool {
	da := config.CleanNumber(a)
	db := config.CleanNumber(b)
	if da == "" || db == "" {
		return false
	}
	if da == db {
		return true
	}
	// Normalize Brazilian mobile numbers (55 + 2-digit DDD + optional '9' + 8 digits)
	normBR := func(s string) string {
		if strings.HasPrefix(s, "55") && len(s) == 13 && s[4] == '9' {
			return s[:4] + s[5:]
		}
		return s
	}
	return normBR(da) == normBR(db)
}

var (
	lunarIgnoreMu    sync.Mutex
	lunarIgnoreUntil = map[string]time.Time{}
)

func isLunarIgnored(chat, user string) bool {
	key := chat + "|" + user
	lunarIgnoreMu.Lock()
	until, ok := lunarIgnoreUntil[key]
	if ok && time.Now().After(until) {
		delete(lunarIgnoreUntil, key)
		ok = false
	}
	lunarIgnoreMu.Unlock()
	return ok
}

func setLunarIgnored(chat, user string, d time.Duration) {
	key := chat + "|" + user
	lunarIgnoreMu.Lock()
	lunarIgnoreUntil[key] = time.Now().Add(d)
	lunarIgnoreMu.Unlock()
}

func isInsultingLunar(body string) bool {
	l := strings.ToLower(body)
	for _, w := range []string{"cachorra", "burra", "imprestavel", "imprestável", "vagabunda", "inutil", "inútil", "lixo", "idiota", "otaria", "otária", "fdp", "desgraca", "desgraça"} {
		if strings.Contains(l, w) {
			return true
		}
	}
	return false
}

func (c *Client) handleMessage(evt *events.Message) {
	if evt == nil || evt.Message == nil {
		return
	}
	commands.CacheViewOnce(evt.Info.ID, evt.Message)
	// Consume the enqueue timestamp before any early return, or duplicates
	// leak their entry in enqAt.
	waited := c.takeQueueDelay(evt.Info.ID)
	if c.seenMessage(evt.Info.ID) {
		return
	}
	if waited > 500*time.Millisecond {
		logger.Yellow("[Perf] fila: %s esperou %s antes de ser processada", evt.Info.ID, waited)
	}
	chat := evt.Info.Chat
	if chat.String() == "status@broadcast" || chat.Server == types.NewsletterServer {
		return
	}

	isGroup := chat.Server == types.GroupServer
	sender := evt.Info.Sender.ToNonAD()
	permSender := c.canonicalSender(sender, evt.Info.SenderAlt, nil)
	if !isGroup && permSender.Server == types.HiddenUserServer && chat.Server == types.DefaultUserServer {
		permSender = chat.ToNonAD()
	}
	if commands.IsBotBlocked(permSender.User) {
		return
	}

	prefix := c.cfg.Prefix
	if isGroup {
		if gp := c.db.GetGroupPrefix(chat.String()); gp != "" {
			prefix = gp
		}
	}

	body := strings.TrimSpace(extractBody(evt.Message))
	interactive := isInteractiveReply(evt.Message)
	if evt.Info.IsFromMe && !strings.HasPrefix(body, prefix) {
		return
	}

	// Simi learns from plain conversation only: no commands, no bot output.
	if isGroup && !evt.Info.IsFromMe && body != "" && !strings.HasPrefix(body, prefix) &&
		c.db.GetGroupFeature(chat.String(), "simi") {
		c.learnSimi(chat.String(), permSender.String(), body)
	}

	// Dono check (handles BR 9th digit & LID/PN)
	donoNum := config.CleanNumber(c.cfg.NumeroDoDono)
	senderNum := config.CleanNumber(permSender.User)
	botNum := ""
	if c.wa.Store.ID != nil {
		botNum = config.CleanNumber(c.wa.Store.ID.User)
	}
	isDono := samePhone(senderNum, donoNum) ||
		samePhone(sender.User, donoNum) ||
		samePhone(senderNum, botNum) ||
		c.db.IsDonoExtra(permSender.String()) ||
		c.db.IsDonoExtra(sender.String())

	isVip := c.db.IsPremium(permSender.String()) || c.db.IsPremium(sender.String())

	var groupInfo *types.GroupInfo
	var groupName string
	var isAdmin, isSuperAdmin, isBotAdmin bool
	if isGroup {
		if gi, err := c.GetGroupInfo(context.Background(), chat); err == nil && gi != nil {
			groupInfo = gi
			groupName = gi.Name
			// A lista de participantes é onde os grupos migrados para LID
			// expõem o telefone pareado: melhor fonte para aprender identidade.
			if refined := c.canonicalSender(sender, evt.Info.SenderAlt, gi.Participants); refined.Server != types.HiddenUserServer {
				permSender = refined
			}
			for _, p := range gi.Participants {
				pPN := c.ResolvePN(p.JID)
				if !p.PhoneNumber.IsEmpty() {
					pPN = p.PhoneNumber.ToNonAD()
				}
				if p.JID.ToNonAD() == sender || p.LID.ToNonAD() == sender || pPN == permSender {
					if permSender.Server == types.HiddenUserServer && !pPN.IsEmpty() {
						permSender = pPN
					}
					if p.IsSuperAdmin {
						isSuperAdmin = true
						isAdmin = true
					} else if p.IsAdmin {
						isAdmin = true
					}
				}
				if (c.wa.Store.ID != nil && (p.JID.User == c.wa.Store.ID.User || pPN.User == c.wa.Store.ID.User)) ||
					(!c.wa.Store.LID.IsEmpty() && (p.JID.User == c.wa.Store.LID.User || p.LID.User == c.wa.Store.LID.User)) {
					if p.IsAdmin || p.IsSuperAdmin {
						isBotAdmin = true
					}
				}
			}
			if !isDono {
				isDono = samePhone(permSender.User, donoNum) ||
					c.db.IsDonoExtra(permSender.String())
			}
		}
	}
	if isDono {
		isAdmin = true
	}

	// cmdEnv agrupa o contexto imutável da mensagem que executeCommand
	// precisa, evitando repassar 11 parâmetros em cada call site.
	env := &cmdEnv{
		evt: evt, chat: chat, permSender: permSender,
		isGroup: isGroup, isDono: isDono, isAdmin: isAdmin,
		isSuperAdmin: isSuperAdmin, isBotAdmin: isBotAdmin, isVip: isVip,
		groupInfo: groupInfo, groupName: groupName, prefix: prefix,
	}

	// AFK return check
	if afk := c.db.GetAFK(permSender.String()); afk != nil && !strings.HasPrefix(body, prefix+"afk") {
		_ = c.db.ClearAFK(permSender.String())
		_ = c.ReplyText(evt, fmt.Sprintf("👋 Bem-vindo(a) de volta! Você estava AFK desde %s.", time.UnixMilli(afk.SinceTS).Format("15:04")))
	}

	// Mute and antiflood apply to regular members; admins and the owner may
	// post freely.
	if isGroup && !isAdmin {
		gid := chat.String()

		// Mute check
		if c.db.IsMuted(gid, permSender.String()) || c.db.IsMuted(gid, sender.String()) {
			if isBotAdmin {
				logErr("DeleteMessage", c.DeleteMessage(chat, evt.Info.Sender, evt.Info.ID))
			}
			return
		}

		// Antiflood check. Button taps are navigation, not flood.
		if c.db.GetGroupFeature(gid, "antiflood") && !interactive && c.checkFlood(gid, permSender.String()) {
			if isBotAdmin {
				logErr("DeleteMessage", c.DeleteMessage(chat, evt.Info.Sender, evt.Info.ID))
			}
			_ = c.db.SetMute(gid, permSender.String(), time.Now().Add(2*time.Minute).UnixMilli())
			c.clearFlood(gid, permSender.String())
			_ = c.SendText(chat, fmt.Sprintf("🌊 %s, devagar com o flood! Silenciado por 2 minutos.", "@"+permSender.User), permSender.String())
			return
		}
	}

	// Group passive protections
	if isGroup && !isAdmin {
		gid := chat.String()

		// Antilink check
		if c.db.GetGroupFeature(gid, "antilink") && hasLink(evt.Message, body) {
			if !isBotAdmin {
				_ = c.SendText(chat, "⚠️ *Antilink ativo*, mas preciso ser *admin* do grupo para apagar links.")
				return
			}
			if err := c.DeleteMessage(chat, evt.Info.Sender, evt.Info.ID); err == nil {
				_ = c.SendText(chat, "🔗 Link removido (antilink).")
			} else {
				logger.Yellow("[Antilink] erro ao apagar: %v", err)
			}
			return
		}

		// Anti-todos: regular members cannot mention everyone.
		if c.db.GetGroupFeature(gid, "antitodos") && atAllRE.MatchString(body) {
			if isBotAdmin {
				logErr("DeleteMessage", c.DeleteMessage(chat, evt.Info.Sender, evt.Info.ID))
			}
			_ = c.SendText(chat, fmt.Sprintf("🚫 %s, apenas admins podem marcar todos.", "@"+permSender.User), permSender.String())
			return
		}

		// Media guards: delete the message when its type is blocked.
		if feature, label := mediaGuard(evt.Message); feature != "" && c.db.GetGroupFeature(gid, feature) {
			if isBotAdmin {
				logErr("DeleteMessage", c.DeleteMessage(chat, evt.Info.Sender, evt.Info.ID))
			}
			_ = c.SendText(chat, fmt.Sprintf("🚫 %s, %s não é permitido(a) neste grupo.", "@"+permSender.User, label), permSender.String())
			return
		}

		// Group-invite links get their own guard.
		if c.db.GetGroupFeature(gid, "antilinkgp") && groupInviteRE.MatchString(body) {
			if isBotAdmin {
				logErr("DeleteMessage", c.DeleteMessage(chat, evt.Info.Sender, evt.Info.ID))
			}
			_ = c.SendText(chat, fmt.Sprintf("🔗 %s, convite de grupo não é permitido aqui.", "@"+permSender.User), permSender.String())
			return
		}

		// Strict link filter: any link, plus a warning recorded.
		if c.db.GetGroupFeature(gid, "antilinkhard") && hasLink(evt.Message, body) {
			if isBotAdmin {
				logErr("DeleteMessage", c.DeleteMessage(chat, evt.Info.Sender, evt.Info.ID))
			}
			warns := c.db.AddWarn(gid, permSender.String(), "link com antilinkhard")
			_ = c.SendText(chat, fmt.Sprintf("🔗 %s, links são proibidos aqui. Advertências: %d.", "@"+permSender.User, warns), permSender.String())
			return
		}

		// Autoreply check
		if body != "" {
			lower := strings.ToLower(body)
			for trig, resp := range c.db.GetAutoreplies(gid) {
				if trig != "" && strings.Contains(lower, trig) {
					_ = c.ReplyText(evt, resp)
					break
				}
			}
		}

		// Filtro de palavras proibidas: apaga e avisa, sem passar pela persona.
		if body != "" {
			if word := c.db.MatchBannedWord(gid, body); word != "" {
				if isBotAdmin {
					logErr("DeleteMessage", c.DeleteMessage(chat, evt.Info.Sender, evt.Info.ID))
				}
				_ = c.SendText(chat, fmt.Sprintf("🚫 %s, essa palavra não é permitida aqui.", "@"+permSender.User), permSender.String())
				return
			}
		}
	}

	// Akinator: a plain "sim"/"não"/"1"/"2"/"3" answers the active session.
	if body != "" && !strings.HasPrefix(body, prefix) && !evt.Info.IsFromMe {
		if reply, ok := commands.TryAkinatorAnswer(chat.String(), permSender.String(), body); ok {
			_ = c.SendText(chat, reply)
			return
		}
	}

	// Gartic: a plain message from a participant can be a guess.
	if isGroup && body != "" && !strings.HasPrefix(body, prefix) && !evt.Info.IsFromMe {
		send := func(jid, text string) error {
			j, err := types.ParseJID(jid)
			if err != nil {
				return err
			}
			return c.SendText(j, text)
		}
		if reply, ok := commands.GarticGuessHandler(chat.String(), permSender.String(), evt.Info.PushName, body, send); ok {
			_ = c.SendText(chat, reply)
			return
		}
	}

	// Non-command XP & Lunar natural-language commands / human-like persona reply
	if !strings.HasPrefix(body, prefix) {
		if len(body) == 1 && body >= "1" && body <= "9" && commands.HasVelhaTurn(chat.String(), permSender.String()) {
			if cmd := c.registry.Get("velha"); cmd != nil {
				c.executeCommand(env, cmd, "velha", []string{body}, body, body)
				return
			}
		}
		if body != "" {
			c.db.AddScopedXP(chat.String(), permSender.String(), c.cfg.Moeda.XpPorMensagem, c.cfg.Niveis.XpBase, c.cfg.Niveis.Multiplicador)
		}
		if trimmed := strings.TrimSpace(body); len([]rune(trimmed)) == 1 {
			r := []rune(trimmed)[0]
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
				if c.isLunarTriggered(evt, body) {
					if idx := strings.Index(strings.ToLower(body), "forca tema "); idx >= 0 {
						tema := strings.TrimSpace(body[idx+len("forca tema "):])
						if tema != "" {
							if cmd := c.registry.Get("forca"); cmd != nil {
								c.executeCommand(env, cmd, "forca", []string{"tema", tema}, "tema "+tema, body)
								return
							}
						}
					}
					if gameCmd := map[string]string{
						"forca": "forca", "velha": "velha", "jogo da velha": "velha",
						"minado": "minado", "campo minado": "minado", "gartic": "gartic",
						"akinator": "akinator", "jokenpo": "jokenpo", "anagrama": "anagrama",
						"quiz": "quiz", "mathquiz": "mathquiz", "adivinha": "adivinha",
						"memoria": "memoria", "slot": "slot", "dado": "dado", "moeda": "moeda",
					}[strings.ToLower(strings.TrimSpace(body))]; gameCmd != "" {
						if cmd := c.registry.Get(gameCmd); cmd != nil {
							c.executeCommand(env, cmd, gameCmd, nil, "", body)
							return
						}
					}
					if containsAny(strings.ToLower(body), "terminar a partida", "encerrar a partida", "encerrar forca", "terminar forca", "parar forca", "parar a forca", "cancelar forca", "fechar forca") {
						if cmd := c.registry.Get("forca"); cmd != nil {
							c.executeCommand(env, cmd, "forca", []string{"encerrar"}, "encerrar", body)
							return
						}
					}
					if containsAny(strings.ToLower(body), "dar uma dica", "me da uma dica", "me dá uma dica", "uma dica", "manda uma dica", "quero dica", "me ajuda") {
						if cmd := c.registry.Get("forca"); cmd != nil {
							c.executeCommand(env, cmd, "forca", []string{"dica"}, "dica", body)
							return
						}
					}
					if containsAny(strings.ToLower(body), "dar a resposta", "qual a resposta", "qual é a resposta", "revelar palavra", "qual a palavra", "desisto", "fala a palavra") {
						if cmd := c.registry.Get("forca"); cmd != nil {
							c.executeCommand(env, cmd, "forca", []string{"resposta"}, "resposta", body)
							return
						}
					}
					if commands.HasActiveForca(chat.String()) {
						if cmd := c.registry.Get("forca"); cmd != nil {
							c.executeCommand(env, cmd, "forca", []string{trimmed}, trimmed, body)
							return
						}
					}
				}
			}
		}
		if c.isLunarTriggered(evt, body) {
			if idx := strings.Index(strings.ToLower(body), "forca tema "); idx >= 0 {
				tema := strings.TrimSpace(body[idx+len("forca tema "):])
				if tema != "" {
					if cmd := c.registry.Get("forca"); cmd != nil {
						c.executeCommand(env, cmd, "forca", []string{"tema", tema}, "tema "+tema, body)
						return
					}
				}
			}
			if gameCmd := map[string]string{
				"forca": "forca", "velha": "velha", "jogo da velha": "velha",
				"minado": "minado", "campo minado": "minado", "gartic": "gartic",
				"akinator": "akinator", "jokenpo": "jokenpo", "anagrama": "anagrama",
				"quiz": "quiz", "mathquiz": "mathquiz", "adivinha": "adivinha",
				"memoria": "memoria", "slot": "slot", "dado": "dado", "moeda": "moeda",
			}[strings.ToLower(strings.TrimSpace(body))]; gameCmd != "" {
				if cmd := c.registry.Get(gameCmd); cmd != nil {
					c.executeCommand(env, cmd, gameCmd, nil, "", body)
					return
				}
			}
			if containsAny(strings.ToLower(body), "terminar a partida", "encerrar a partida", "encerrar forca", "terminar forca", "parar forca", "parar a forca", "cancelar forca", "fechar forca") {
				if cmd := c.registry.Get("forca"); cmd != nil {
					c.executeCommand(env, cmd, "forca", []string{"encerrar"}, "encerrar", body)
					return
				}
			}
			if containsAny(strings.ToLower(body), "dar uma dica", "me da uma dica", "me dá uma dica", "uma dica", "manda uma dica", "quero dica", "me ajuda") {
				if cmd := c.registry.Get("forca"); cmd != nil {
					c.executeCommand(env, cmd, "forca", []string{"dica"}, "dica", body)
					return
				}
			}
			if containsAny(strings.ToLower(body), "dar a resposta", "qual a resposta", "qual é a resposta", "revelar palavra", "qual a palavra", "desisto", "fala a palavra") {
				if cmd := c.registry.Get("forca"); cmd != nil {
					c.executeCommand(env, cmd, "forca", []string{"resposta"}, "resposta", body)
					return
				}
			}
			if isDono && containsAny(strings.ToLower(body), "para de ignorar", "pode responder", "desbloqueia", "volta a responder") {
				lunarIgnoreMu.Lock()
				prefixKey := chat.String() + "|"
				for k := range lunarIgnoreUntil {
					if strings.HasPrefix(k, prefixKey) {
						delete(lunarIgnoreUntil, k)
					}
				}
				lunarIgnoreMu.Unlock()
			}
			if !isDono && isLunarIgnored(chat.String(), permSender.String()) {
				return
			}
			if !isDono && isInsultingLunar(body) {
				setLunarIgnored(chat.String(), permSender.String(), 10*time.Minute)
				_ = c.ReplyText(evt, "😤 Cansei de você. Vou te ignorar pelos próximos 10 minutos.")
				return
			}
			if isGroup && !isDono && !isVip && !c.db.IsGroupActive(chat.String()) {
				return
			}
			// Reconhecimento natural para qualquer ranking pedido sem prefixo (ex: "Lunar rank dos melhores suporte").
			lowerBody := strings.ToLower(body)
			for _, kw := range []string{"ranking ", "rank "} {
				if idx := strings.Index(lowerBody, kw); idx >= 0 {
					tema := strings.TrimSpace(body[idx+len(kw):])
					for _, prep := range []string{"de ", "do ", "da ", "dos ", "das "} {
						if strings.HasPrefix(strings.ToLower(tema), prep) {
							tema = strings.TrimSpace(tema[len(prep):])
							break
						}
					}
					tl := strings.ToLower(tema)
					if tema != "" && tl != "coins" && tl != "moedas" && tl != "saldo" && tl != "wins" && tl != "vitorias" && tl != "level" && tl != "nivel" {
						if cmd := c.registry.Get("rankde"); cmd != nil {
							c.executeCommand(env, cmd, "rankde", strings.Fields(tema), tema, body)
							return
						}
					}
					break
				}
			}
			if cmdName, args, q, ok := c.parseNaturalCommand(body); ok {
				if cmd := c.registry.Get(cmdName); cmd != nil {
					c.executeCommand(env, cmd, cmdName, args, q, body)
					return
				}
			}
			// Stop answering the same line over and over. Admins and the
			// owner are free to repeat themselves.
			if isGroup && !isAdmin && !isDono && !interactive && c.isRepeat(chat.String(), permSender.String(), body) {
				c.clearRepeat(chat.String(), permSender.String())
				return
			}
			if aiCmd, aiArgs, aiQ := c.replyAsLunar(evt, evt.Info.PushName, body, isDono, isAdmin, isVip, isBotAdmin, isGroup); aiCmd != "" {
				if cmd := c.registry.Get(aiCmd); cmd != nil {
					if cmd.Name == "ban" || cmd.Name == "kick" {
						if aiBanAllowed(isDono, isGroup) {
							// Owner-only private bans are still validated against explicit
							// group and target identifiers by the command itself.
							c.executeCommand(env, cmd, aiCmd, aiArgs, aiQ, body)
						} else {
							logger.Yellow("[Lunar CMD] %s bloqueado: ban automático só é permitido ao dono no privado", cmd.Name)
						}
					} else if (cmd.Name == "play" || cmd.Name == "ytmp3" || cmd.Name == "musica" || cmd.Name == "ytmp4") &&
						!containsAny(strings.ToLower(body), "play", "baixa", "música", "musica", "toca", "som", "audio", "áudio", "video", "vídeo", "mp3", "mp4", "youtube", "http") {
						logger.Yellow("[Lunar CMD] %s ignorado: usuário não pediu para baixar", cmd.Name)
					} else if aiDownloadBlocked(evt, body, cmd.Name) {
						logger.Yellow("[Lunar CMD] %s ignorado: mídia recebida sem pedido de download", cmd.Name)
					} else {
						runAsAdmin := isAdmin
						if cmd.Name == "mute" || cmd.Name == "silenciar" {
							if !strings.Contains(aiQ, "@") {
								logger.Yellow("[Lunar CMD] %s ignorado: sem alvo @ explícito", cmd.Name)
								return
							}
							runAsAdmin = true
							if c.wa != nil && c.wa.Store != nil && c.wa.Store.ID != nil {
								botUser := c.wa.Store.ID.User
								filtered := make([]string, 0, len(aiArgs))
								for _, a := range aiArgs {
									if strings.TrimPrefix(a, "@") != botUser {
										filtered = append(filtered, a)
									}
								}
								if len(filtered) > 0 {
									aiArgs = filtered
									aiQ = strings.Join(filtered, " ")
								}
							}
							if !strings.Contains(aiQ, "@") {
								logger.Yellow("[Lunar CMD] %s ignorado: sem alvo @ válido após remover bot", cmd.Name)
								return
							}
						}
						adminEnv := *env
						adminEnv.isAdmin = runAsAdmin
						c.executeCommand(&adminEnv, cmd, aiCmd, aiArgs, aiQ, body)
					}
				}
			}
		}
		return
	}

	withoutPrefix := strings.TrimSpace(strings.TrimPrefix(body, prefix))
	var cmdName, q string
	var args []string
	if withoutPrefix == "" && body == prefix {
		cmdName = "."
	} else {
		fields := strings.Fields(withoutPrefix)
		if len(fields) > 0 {
			cmdName = strings.ToLower(fields[0])
			args = fields[1:]
			if strings.Contains(cmdName, ",") && c.registry.Get(cmdName) == nil {
				parts := strings.Split(cmdName, ",")
				cmdName = strings.TrimSpace(parts[0])
				var extra []string
				for _, p := range parts[1:] {
					if p = strings.TrimSpace(p); p != "" {
						extra = append(extra, p)
					}
				}
				args = append(extra, args...)
			}
			q = strings.Join(args, " ")
		}
	}

	cmd := c.registry.Get(cmdName)
	if cmd == nil {
		return
	}

	c.executeCommand(env, cmd, cmdName, args, q, body)
}

// cmdEnv carrega o contexto imutável da mensagem (remetente, chat, permissões
// e grupo) do ponto em que handleMessage o calcula até o executeCommand.
type cmdEnv struct {
	evt          *events.Message
	chat         types.JID
	permSender   types.JID
	isGroup      bool
	isDono       bool
	isAdmin      bool
	isSuperAdmin bool
	isBotAdmin   bool
	isVip        bool
	groupInfo    *types.GroupInfo
	groupName    string
	prefix       string
}

func (c *Client) executeCommand(env *cmdEnv, cmd *commands.Command, cmdName string, args []string, q, body string) {
	// Aliases: o corpo abaixo permanece inalterado.
	evt := env.evt
	chat := env.chat
	permSender := env.permSender
	isGroup := env.isGroup
	isDono := env.isDono
	isAdmin := env.isAdmin
	isSuperAdmin := env.isSuperAdmin
	isBotAdmin := env.isBotAdmin
	isVip := env.isVip
	groupInfo := env.groupInfo
	groupName := env.groupName
	prefix := env.prefix
	defer func(t0 time.Time) {
		logger.Cyan("[Perf] comando .%s executado em %s", cmdName, time.Since(t0))
	}(time.Now())

	ctx := &commands.Context{
		Bot:          c,
		DB:           c.db,
		Config:       c.cfg,
		LATAM:        c.latam,
		Registry:     c.registry,
		Event:        evt,
		Message:      unwrapMsg(evt.Message),
		From:         chat,
		Sender:       permSender,
		PermSender:   permSender,
		PushName:     evt.Info.PushName,
		IsGroup:      isGroup,
		IsDono:       isDono,
		IsAdmin:      isAdmin,
		IsSuperAdmin: isSuperAdmin,
		IsBotAdmin:   isBotAdmin,
		IsVip:        isVip,
		GroupInfo:    groupInfo,
		GroupName:    groupName,
		Prefix:       prefix,
		CmdName:      cmdName,
		Args:         args,
		Q:            q,
		Body:         body,
		ScopeID:      chat.String(),
	}

	// Group active (aluguel) check
	if isGroup && !isDono && !isVip {
		allowAlways := map[string]bool{
			"dono": true, "quemdono": true, "meuid": true, "ping": true,
			"menu": true, "ajuda": true, "help": true, "commands": true,
			"comandos": true, "aluguel": true, "ativar_grupo": true,
		}
		if !allowAlways[cmd.Name] && !c.db.IsGroupActive(chat.String()) {
			_ = ctx.Reply(fmt.Sprintf("⛔ *Bot não ativo neste grupo.*\nPeça ao dono para ativar com *%sativar_grupo*.", prefix))
			return
		}
	}

	if ok, reason := c.registry.CanRun(cmd, ctx); !ok {
		_ = ctx.Reply(reason)
		return
	}

	logger.Command(evt.Info.PushName, groupName, prefix+cmdName, isGroup)

	leveled, newLvl := c.db.AddScopedXP(chat.String(), permSender.String(), c.cfg.Moeda.XpPorComando, c.cfg.Niveis.XpBase, c.cfg.Niveis.Multiplicador)
	if leveled {
		_ = ctx.Reply(fmt.Sprintf("✨ Você subiu para o nível *%d*!", newLvl))
	}

	_ = c.wa.SendChatPresence(context.Background(), chat, types.ChatPresenceComposing, types.ChatPresenceMediaText)
	if err := cmd.Execute(ctx); err != nil {
		logger.Red("Erro no comando %s: %v", cmdName, err)
		_ = ctx.Reply(fmt.Sprintf("❌ Erro ao executar o comando.\n`%v`", err))
	}
	_ = c.wa.SendChatPresence(context.Background(), chat, types.ChatPresencePaused, types.ChatPresenceMediaText)
}
