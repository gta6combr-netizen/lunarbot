package commands

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"github.com/google/uuid"
	qrcode "github.com/skip2/go-qrcode"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
	"math/big"
	"net"
	"net/url"
	"nyxbot-go/internal/db"
	"nyxbot-go/internal/logger"
	"nyxbot-go/internal/safego"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

func randInt(min, max int) int {
	if max <= min {
		return min
	}
	n, err := rand.Int(rand.Reader, big.NewInt(int64(max-min+1)))
	if err != nil {
		return min
	}
	return min + int(n.Int64())
}

var (
	viewOnceCacheMu sync.Mutex
	viewOnceCache   = map[string]*waE2E.Message{}
	viewOnceOrder   []string
	viewOnceDir     string
)

const viewOnceCacheMax = 500

// SetViewOnceDir enables on-disk persistence for the view-once cache so
// .revela keeps working after restarts/deploys, and drops copies older
// than 48h.
func SetViewOnceDir(dir string) {
	if dir == "" {
		return
	}
	viewOnceDir = dir
	_ = os.MkdirAll(dir, 0o755)
	cutoff := time.Now().Add(-48 * time.Hour)
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if fi, err := e.Info(); err == nil && fi.ModTime().Before(cutoff) {
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
}

// CacheViewOnce stores incoming view-once messages by stanza ID so .revela can
// download them even when WhatsApp strips URL/DirectPath from the quoted stub.
// Only view-once messages that actually carry media are kept — common traffic
// must not flood the cache — the oldest entry is evicted instead of wiping
// everything, and the metadata is mirrored to disk to survive restarts.
func CacheViewOnce(id string, msg *waE2E.Message) {
	if id == "" || msg == nil {
		return
	}
	inner, isWrapper := unwrapViewOnceLayers(msg)
	if !hasMedia(inner) {
		return
	}
	// View-once pode chegar como envelope (viewOnceMessageV2...) OU apenas
	// como flag viewOnce dentro da própria mídia — os dois casos precisam
	// do cache, porque a mensagem citada vem sem directPath.
	isViewOnce := isWrapper || hasViewOnceFlag(inner)
	if !isViewOnce {
		return
	}
	viewOnceCachePut(id, msg)
	persistViewOnce(id, msg)
	logger.Yellow("[ViewOnce] cacheado id=%s directPath=%v", id, hasDirectPathMedia(inner))
}

// hasViewOnceFlag reports whether the media itself carries the viewOnce flag
// (view-once messages that arrive without an envelope wrapper).
func hasViewOnceFlag(m *waE2E.Message) bool {
	return m.GetImageMessage().GetViewOnce() ||
		m.GetVideoMessage().GetViewOnce() ||
		m.GetAudioMessage().GetViewOnce()
}

// hasDirectPathMedia reports whether any downloadable part of the message has
// the directPath required by whatsmeow's Download (its absence yields
// "no url present").
func hasDirectPathMedia(m *waE2E.Message) bool {
	return m.GetImageMessage().GetDirectPath() != "" ||
		m.GetVideoMessage().GetDirectPath() != "" ||
		m.GetAudioMessage().GetDirectPath() != "" ||
		m.GetDocumentMessage().GetDirectPath() != ""
}

func viewOnceCachePut(id string, msg *waE2E.Message) {
	viewOnceCacheMu.Lock()
	defer viewOnceCacheMu.Unlock()
	if _, exists := viewOnceCache[id]; !exists {
		viewOnceOrder = append(viewOnceOrder, id)
	}
	viewOnceCache[id] = msg
	for len(viewOnceCache) > viewOnceCacheMax {
		oldest := viewOnceOrder[0]
		viewOnceOrder = viewOnceOrder[1:]
		delete(viewOnceCache, oldest)
	}
}

func persistViewOnce(id string, msg *waE2E.Message) {
	if viewOnceDir == "" {
		return
	}
	data, err := proto.Marshal(msg)
	if err != nil {
		return
	}
	tmp := filepath.Join(viewOnceDir, id+".tmp")
	if err := os.WriteFile(tmp, data, 0o644); err == nil {
		_ = os.Rename(tmp, filepath.Join(viewOnceDir, id+".bin"))
	}
}

// GetCachedViewOnce returns a previously cached view-once message by stanza ID,
// falling back to the on-disk copy after a restart/deploy.
func GetCachedViewOnce(id string) *waE2E.Message {
	if id == "" {
		return nil
	}
	viewOnceCacheMu.Lock()
	m := viewOnceCache[id]
	viewOnceCacheMu.Unlock()
	if m != nil {
		return m
	}
	if viewOnceDir == "" {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(viewOnceDir, id+".bin"))
	if err != nil {
		return nil
	}
	var out waE2E.Message
	if err := proto.Unmarshal(data, &out); err != nil {
		return nil
	}
	viewOnceCachePut(id, &out)
	return &out
}

var (
	botBlockedMu    sync.Mutex
	botBlockedUsers = map[string]bool{}
)

// SetBotBlocked marks or unmarks a user (by User/phone) as blocked from using the bot.
func SetBotBlocked(user string, blocked bool) {
	if user == "" {
		return
	}
	botBlockedMu.Lock()
	if blocked {
		botBlockedUsers[user] = true
	} else {
		delete(botBlockedUsers, user)
	}
	botBlockedMu.Unlock()
}

// IsBotBlocked reports whether a user is blocked from using the bot.
func IsBotBlocked(user string) bool {
	botBlockedMu.Lock()
	defer botBlockedMu.Unlock()
	return botBlockedUsers[user]
}

func registerUtilidades(r *Registry) {
	r.Register(&Command{
		Name: "ping", Category: "utilidades", Description: "Mede latência do bot",
		Execute: func(ctx *Context) error {
			start := time.Now()
			ctx.React("🏓")
			lat := time.Since(start).Milliseconds()
			return ctx.Reply(fmt.Sprintf("🏓 *Pong!*\n⚡ Latência: *%dms*\n⏱️ Uptime: *%s*", lat, time.Since(startTime).Round(time.Second)))
		},
	})

	r.Register(&Command{
		Name: "pinghost", Category: "utilidades", Description: "Testa conexão TCP em um host",
		Execute: func(ctx *Context) error {
			if ctx.Q == "" {
				return ctx.Reply("❗ Informe o host (ex: google.com:443)")
			}
			host := ctx.Q
			if !strings.Contains(host, ":") {
				host += ":80"
			}
			t0 := time.Now()
			conn, err := net.DialTimeout("tcp", host, 5*time.Second)
			if err != nil {
				return ctx.Reply("❌ Falha: " + err.Error())
			}
			conn.Close()
			return ctx.Reply(fmt.Sprintf("🌐 *%s* respondeu em *%dms*", host, time.Since(t0).Milliseconds()))
		},
	})

	r.Register(&Command{
		Name: "menu", Aliases: []string{"ajuda", "help", "commands", "comandos"}, Category: "utilidades",
		Description: "Exibe o menu de comandos do bot",
		NoCooldown:  true,
		Execute: func(ctx *Context) error {
			ctx.React("🌙")

			filter := strings.ToLower(strings.TrimSpace(ctx.Q))

			// Sem filtro: mostra os comandos principais no texto + botão para o resto por categoria.
			if filter == "" {
				mainText := fmt.Sprintf(
					"🌙 *Menu %s*\n\n"+
						"⭐ *Principais:*\n"+
						"• `%srank` / `%sperfil` / `%sdaily`\n"+
						"• `%ss` (figurinha) / `%splay` (música)\n"+
						"• `%sduelo` / `%sroletarussa`\n"+
						"• `%smenu <categoria>` / `%smenu completo`\n\n"+
						"👇 Toque no botão abaixo para ver todas as categorias:",
					ctx.Config.NomeDoBot,
					ctx.Prefix, ctx.Prefix, ctx.Prefix,
					ctx.Prefix, ctx.Prefix,
					ctx.Prefix, ctx.Prefix,
					ctx.Prefix, ctx.Prefix,
				)
				if sections := buildMenuGroupRows(ctx); len(sections) > 0 {
					err := ctx.SendInteractiveListMenu(
						menuBannerBytes(ctx),
						mainText,
						"Use "+ctx.Prefix+"menu <categoria> ou toque no botão.",
						"📋 Abrir categorias",
						sections,
					)
					if err == nil {
						return nil
					}
				}
				return ctx.Reply(renderMenuText(ctx, ""))
			}
			if filter == "completo" || filter == "all" || filter == "tudo" {
				return ctx.Reply(renderMenuText(ctx, ""))
			}

			// Nível 1 escolheu um grupo: abre as categorias dele.
			if key, ok := strings.CutPrefix(filter, "g:"); ok {
				if sections, found := buildMenuCatRows(ctx, key); found {
					if err := ctx.SendInteractiveListMenu(
						menuBannerBytes(ctx),
						"📂 Escolha a categoria:",
						"Use "+ctx.Prefix+"menu pra voltar ao início.",
						"📂 Abrir categorias",
						sections,
					); err == nil {
						return nil
					}
				}
				return ctx.Reply(renderMenuText(ctx, ""))
			}

			// Nome de categoria, apelido curto ou o label do botão ("🎮 JOGOS").
			if cat := matchMenuCategory(ctx, filter); cat != "" {
				return ctx.Reply(renderMenuText(ctx, cat))
			}

			if cmd := ctx.Registry.Get(strings.TrimPrefix(filter, ctx.Prefix)); cmd != nil {
				aliases := "nenhum"
				if len(cmd.Aliases) > 0 {
					aliases = ctx.Prefix + strings.Join(cmd.Aliases, ", "+ctx.Prefix)
				}
				var flags []string
				if cmd.Admin {
					flags = append(flags, "Admin")
				}
				if cmd.Dono {
					flags = append(flags, "Dono")
				}
				if cmd.Premium {
					flags = append(flags, "VIP")
				}
				if cmd.OnlyGroup {
					flags = append(flags, "Grupo")
				}
				perm := "Livre"
				if len(flags) > 0 {
					perm = strings.Join(flags, ", ")
				}
				return ctx.Reply(fmt.Sprintf("📘 *Comando:* `%s%s`\n📂 *Categoria:* %s\n📝 *Descrição:* %s\n🔁 *Aliases:* %s\n🔐 *Acesso:* %s",
					ctx.Prefix, cmd.Name, cmd.Category, cmd.Description, aliases, perm))
			}
			return ctx.Reply(fmt.Sprintf("❌ Categoria ou comando *%s* não encontrado.", ctx.Q))
		},
	})

	r.Register(&Command{
		Name: "meuid", Category: "utilidades", Description: "Mostra seu JID e ID do chat",
		Execute: func(ctx *Context) error {
			return ctx.Reply(fmt.Sprintf("🆔 *Seu ID:* `%s`\n💬 *Chat:* `%s`", ctx.Sender.String(), ctx.From.String()))
		},
	})

	r.Register(&Command{
		Name: "quemdono", Aliases: []string{"dono"}, Category: "utilidades", Description: "Mostra informações do dono",
		Execute: func(ctx *Context) error {
			return ctx.Reply(fmt.Sprintf("👑 *Dono:* %s\n📱 *Contato:* wa.me/%s", ctx.Config.NomeDoDono, configClean(ctx.Config.NumeroDoDono)))
		},
	})

	r.Register(&Command{
		Name: "aluguel", Category: "utilidades", OnlyGroup: true, Description: "Verifica status de ativação do grupo",
		Execute: func(ctx *Context) error {
			exists, exp := ctx.DB.GetGroupExpiry(ctx.From.String())
			if !exists {
				if ctx.DB.IsRentalRequired() {
					return ctx.Reply(fmt.Sprintf("⛔ *Grupo não ativado.*\nPeça ao dono (%s) para ativar com *%sativar_grupo <dias>*.", ctx.Config.NomeDoDono, ctx.Prefix))
				}
				return ctx.Reply("✅ Grupo sem restrição de aluguel.")
			}
			if exp == 0 {
				return ctx.Reply("✅ Grupo ativo *permanentemente*.")
			}
			if exp < time.Now().UnixMilli() {
				return ctx.Reply("⛔ Aluguel expirado. Peça ao dono para renovar.")
			}
			rem := time.Until(time.UnixMilli(exp)).Round(time.Hour)
			return ctx.Reply(fmt.Sprintf("✅ Grupo ativo! Expira em *%s* (%s).", rem, time.UnixMilli(exp).Format("02/01/2006")))
		},
	})

	r.Register(&Command{
		Name: "perfil", Aliases: []string{"profile", "nivel"}, Category: "utilidades", Description: "Mostra seu perfil de economia e nível",
		Execute: func(ctx *Context) error {
			target := resolveTarget(ctx)
			if target.IsEmpty() {
				target = ctx.Sender
			}
			u := ctx.DB.GetScopedUser(ctx.ScopeID, target.String())
			need := db.XPForLevel(u.Level, ctx.Config.Niveis.XpBase, ctx.Config.Niveis.Multiplicador)
			spouseTxt := "Solteiro(a)"
			if u.Spouse != "" {
				spouseTxt = "@" + strings.Split(u.Spouse, "@")[0]
			}
			dispName := u.Nome
			if dispName == "" && target == ctx.Sender {
				dispName = ctx.PushName
			}
			cap := fmt.Sprintf(
				"👤 *PERFIL*\n\n"+
					"🪙 %s: *%d* %s\n"+
					"⭐ Nível: *%d* (%d/%d XP)\n"+
					"🏆 Vitórias: *%d* | 💀 Derrotas: *%d*\n"+
					"💍 Estado civil: %s",
				ctx.Config.Moeda.Nome, u.Coins, ctx.Config.Moeda.Simbolo,
				u.Level, u.XP, need, u.Wins, u.Losses, spouseTxt,
			)
			img, err := renderProfileCard(dispName, target.User, u.Coins, u.XP, need, u.Level, u.Wins, u.Losses, spouseTxt, u.Inventory, fetchAvatar(ctx, target))
			return sendCard(ctx, img, err, cap, target.String())
		},
	})

	r.Register(&Command{
		Name: "saldo", Aliases: []string{"coins", "carteira"}, Category: "utilidades", Description: "Consulta seu saldo",
		Execute: func(ctx *Context) error {
			u := ctx.DB.GetScopedUser(ctx.ScopeID, ctx.Sender.String())
			return ctx.Reply(fmt.Sprintf("%s Seu saldo: *%d %s*", ctx.Config.Moeda.Simbolo, u.Coins, ctx.Config.Moeda.Nome))
		},
	})

	r.Register(&Command{
		Name: "daily", Category: "utilidades", Description: "Resgata recompensa diária",
		Execute: func(ctx *Context) error {
			u := ctx.DB.GetScopedUser(ctx.ScopeID, ctx.Sender.String())
			now := time.Now().UnixMilli()
			cd := int64(24 * time.Hour / time.Millisecond)
			if now-u.Daily < cd {
				rem := time.Duration(cd-(now-u.Daily)) * time.Millisecond
				return ctx.Reply(fmt.Sprintf("⏳ Você já resgatou hoje! Volte em *%s*.", rem.Round(time.Minute)))
			}
			reward := int64(randInt(int(ctx.Config.Moeda.DailyMin), int(ctx.Config.Moeda.DailyMax)))
			u.Coins += reward
			u.Daily = now
			_ = ctx.DB.SaveScopedUser(ctx.ScopeID, u)
			return ctx.Reply(fmt.Sprintf("🎁 Você resgatou *%d %s* %s!\n💰 Novo saldo: *%d*", reward, ctx.Config.Moeda.Nome, ctx.Config.Moeda.Simbolo, u.Coins))
		},
	})

	r.Register(&Command{
		Name: "level", Aliases: []string{"xp"}, Category: "utilidades", Description: "Mostra seu nível atual",
		Execute: func(ctx *Context) error {
			u := ctx.DB.GetScopedUser(ctx.ScopeID, ctx.Sender.String())
			need := db.XPForLevel(u.Level, ctx.Config.Niveis.XpBase, ctx.Config.Niveis.Multiplicador)
			return ctx.Reply(fmt.Sprintf("⭐ Nível *%d* — XP: *%d / %d*", u.Level, u.XP, need))
		},
	})

	runRank := func(ctx *Context, by string) error {
		limit := 10
		if ctx.GroupInfo != nil && len(ctx.GroupInfo.Participants) > 0 {
			limit = 50
		}
		users := ctx.DB.TopScopedUsers(ctx.ScopeID, by, limit)
		if ctx.GroupInfo != nil && len(ctx.GroupInfo.Participants) > 0 {
			members := make(map[string]bool, len(ctx.GroupInfo.Participants)*2)
			for _, p := range ctx.GroupInfo.Participants {
				if !p.JID.IsEmpty() {
					members[p.JID.ToNonAD().String()] = true
				}
				if !p.PhoneNumber.IsEmpty() {
					members[p.PhoneNumber.ToNonAD().String()] = true
				}
				if !p.LID.IsEmpty() {
					members[p.LID.ToNonAD().String()] = true
				}
			}
			filtered := make([]*db.User, 0, 10)
			botUser := ""
			if raw := ctx.Bot.Raw(); raw != nil && raw.Store != nil && raw.Store.ID != nil {
				botUser = raw.Store.ID.User
			}
			for _, u := range users {
				if botUser != "" && strings.Split(u.JID, "@")[0] == botUser {
					continue
				}
				if members[u.JID] {
					filtered = append(filtered, u)
					if len(filtered) == 10 {
						break
					}
				}
			}
			users = filtered
		}
		if len(users) == 0 {
			return ctx.Reply("📭 Ranking vazio.")
		}
		var sb strings.Builder
		sb.WriteString(fmt.Sprintf("🏆 *RANKING (%s)*\n\n", strings.ToUpper(by)))
		entries := make([]rankEntry, len(users))
		var mentions []string
		for i, u := range users {
			tag := strings.Split(u.JID, "@")[0]
			display := tag
			if u.Nome != "" {
				display = u.Nome
			}
			mentions = append(mentions, u.JID)
			sb.WriteString(fmt.Sprintf("%d. @%s — Nv.*%d* | %d %s\n", i+1, tag, u.Level, u.Coins, ctx.Config.Moeda.Simbolo))

			var stat string
			switch by {
			case "coins":
				stat = fmt.Sprintf("%d %s  |  Nv.%d", u.Coins, ctx.Config.Moeda.Simbolo, u.Level)
			case "wins":
				stat = fmt.Sprintf("%d Vitorias  |  Nv.%d", u.Wins, u.Level)
			default:
				stat = fmt.Sprintf("Nv.%d  |  %d %s", u.Level, u.Coins, ctx.Config.Moeda.Simbolo)
			}

			var avatar []byte
			if j, err := types.ParseJID(u.JID); err == nil {
				avatar = fetchAvatar(ctx, j)
			}
			entries[i] = rankEntry{
				Pos:    i + 1,
				Name:   display,
				Stat:   stat,
				Avatar: avatar,
			}
		}
		img, err := renderRankCard(ctx.Config.RootDir, "RANKING ("+strings.ToUpper(by)+")", entries, colAmber)
		return sendCard(ctx, img, err, sb.String(), mentions...)
	}

	r.Register(&Command{
		Name: "rank", Aliases: []string{"top", "leaderboard", "rankcoins", "topcoins", "rankmoedas", "rankwins", "topwins", "rankvitorias"}, Category: "utilidades", Description: "Ranking de níveis, moedas ou vitórias",
		Execute: func(ctx *Context) error {
			by := "level"
			if strings.Contains(ctx.CmdName, "coin") || strings.Contains(ctx.CmdName, "moeda") ||
				strings.EqualFold(ctx.Q, "coins") || strings.EqualFold(ctx.Q, "saldo") || strings.EqualFold(ctx.Q, "moedas") {
				by = "coins"
			} else if strings.Contains(ctx.CmdName, "win") || strings.Contains(ctx.CmdName, "vitoria") ||
				strings.EqualFold(ctx.Q, "wins") || strings.EqualFold(ctx.Q, "vitorias") {
				by = "wins"
			}
			return runRank(ctx, by)
		},
	})

	r.Register(&Command{
		Name: "loja", Category: "utilidades", Description: "Loja de itens do bot",
		Execute: func(ctx *Context) error {
			items := map[string]struct {
				name  string
				price int64
			}{
				"1": {"💍 Aliança", 500},
				"2": {"🛡️ Escudo", 300},
				"3": {"🍀 Trevo da Sorte", 250},
				"4": {"💎 Passe VIP (1d)", 2000},
			}
			if ctx.Q == "" {
				cap := "🛒 *LOJA LUNAR*\n\n1. 💍 Aliança — 500\n2. 🛡️ Escudo — 300 (bloqueia .roubar)\n3. 🍀 Trevo da Sorte — 250 (reroll no .slot)\n4. 💎 Passe VIP (1d) — 2000\n\nUse: *.loja <número>*"
				img, err := renderGameCard("LOJA LUNAR", "Itens & Power-ups", []string{
					"1. Aliança - 500",
					"2. Escudo - 300 (bloqueia .roubar)",
					"3. Trevo da Sorte - 250 (reroll no .slot)",
					"4. Passe VIP (1d) - 2000 (ativa VIP na hora)",
					"Use .loja <numero> para comprar",
				}, colAmber)
				return sendCard(ctx, img, err, cap)
			}
			it, ok := items[ctx.Args[0]]
			if !ok {
				return ctx.Reply("❗ Item inválido.")
			}
			u := ctx.DB.GetScopedUser(ctx.ScopeID, ctx.Sender.String())
			if u.Coins < it.price {
				return ctx.Reply(fmt.Sprintf("❌ Saldo insuficiente! Precisa de *%d*.", it.price))
			}
			u.Coins -= it.price
			u.Inventory = append(u.Inventory, it.name)
			_ = ctx.DB.SaveScopedUser(ctx.ScopeID, u)
			if ctx.Args[0] == "4" {
				_ = ctx.DB.AddPremium(ctx.Sender.String(), 1)
			}
			return ctx.Reply(fmt.Sprintf("✅ Você comprou *%s* por *%d*!", it.name, it.price))
		},
	})

	workCooldown := make(map[string]time.Time)
	r.Register(&Command{
		Name: "trabalhar", Aliases: []string{"work"}, Category: "utilidades", Description: "Trabalha e ganha LunarCoins (1h cooldown)",
		Execute: func(ctx *Context) error {
			key := ctx.Sender.String()
			if last, ok := workCooldown[key]; ok && time.Since(last) < time.Hour {
				rem := (time.Hour - time.Since(last)).Round(time.Minute)
				return ctx.Reply(fmt.Sprintf("⏳ Descanse um pouco! Volte em *%s*.", rem))
			}
			workCooldown[key] = time.Now()
			earned := int64(randInt(30, 95))
			bal := ctx.DB.AddScopedCoins(ctx.ScopeID, key, earned)
			jobs := []string{"fez freela de dev", "editou vídeo pro TikTok", "entregou açaí", "moderou o grupo", "vendeu figurinha rara"}
			job := jobs[randInt(0, len(jobs)-1)]
			cap := fmt.Sprintf("💼 Você %s e ganhou *+%d %s*!\n💰 Saldo: *%d*", job, earned, ctx.Config.Moeda.Simbolo, bal)
			img, err := renderGameCard("TRABALHO", fmt.Sprintf("+%d %s", earned, ctx.Config.Moeda.Simbolo), []string{"Você " + job + "!", fmt.Sprintf("Saldo atual: %d %s", bal, ctx.Config.Moeda.Simbolo)}, colEmerald)
			return sendCard(ctx, img, err, cap)
		},
	})

	r.Register(&Command{
		Name: "pagar", Aliases: []string{"pix", "transferir"}, Category: "utilidades", Description: "Transfere LunarCoins (.pagar @pessoa <valor>)",
		Execute: func(ctx *Context) error {
			target := resolveTarget(ctx)
			if target.IsEmpty() || target == ctx.Sender {
				return ctx.Reply("❗ Marque quem vai receber: `.pagar @pessoa <valor>`")
			}
			var amount int64
			for _, a := range ctx.Args {
				if !strings.HasPrefix(a, "@") {
					if v, err := strconv.ParseInt(a, 10, 64); err == nil && v > 0 {
						amount = v
						break
					}
				}
			}
			if amount <= 0 {
				return ctx.Reply("❗ Informe um valor válido.")
			}
			u := ctx.DB.GetScopedUser(ctx.ScopeID, ctx.Sender.String())
			if u.Coins < amount {
				return ctx.Reply(fmt.Sprintf("❌ Saldo insuficiente! Você tem *%d*.", u.Coins))
			}
			u.Coins -= amount
			_ = ctx.DB.SaveScopedUser(ctx.ScopeID, u)
			ctx.DB.AddScopedCoins(ctx.ScopeID, target.String(), amount)
			return ctx.Bot.SendText(ctx.From, fmt.Sprintf("💸 %s transferiu *%d %s* para %s!", mentionTag(ctx.Sender), amount, ctx.Config.Moeda.Simbolo, mentionTag(target)), ctx.Sender.String(), target.String())
		},
	})

	r.Register(&Command{
		Name: "resumir", Aliases: []string{"resumirchat", "tldr"}, Category: "utilidades",
		Description: "Resume as últimas conversas do chat usando IA",
		Execute: func(ctx *Context) error {
			hist := ctx.DB.GetLunarHistory(ctx.From.String(), 30)
			if len(hist) == 0 {
				return ctx.Reply("📭 Ainda não há histórico suficiente neste chat.")
			}
			ctx.React("🧠")
			var sb strings.Builder
			for _, m := range hist {
				sb.WriteString(m.Role + ": " + m.Content + "\n")
			}
			prompt := "Resuma a conversa abaixo em português brasileiro em até 4 tópicos curtos e diretos, destacando o assunto principal e quem falou o quê:\n\n" + sb.String()
			out, err := ctx.Bot.AskGeminiWithMedia(prompt, nil, "")
			if err != nil || out == "" {
				return ctx.Reply("❌ Não consegui resumir agora.")
			}
			return ctx.Reply("📝 *RESUMO DO CHAT:*\n\n" + out)
		},
	})

	r.Register(&Command{
		Name: "transcrever", Aliases: []string{"transcribe", "ouvir"}, Category: "utilidades",
		Description: "Transcreve literalmente um áudio ou vídeo respondido para texto",
		Execute: func(ctx *Context) error {
			data, kind, mime, err := downloadContextMediaWithMIME(ctx)
			if err != nil || (kind != "audio" && kind != "video") {
				return ctx.Reply("❗ Responda a mensagem de voz ou vídeo que quer transcrever.")
			}
			if len(data) == 0 {
				return ctx.Reply("❌ A mídia chegou vazia; não consegui ouvir esse áudio.")
			}
			ctx.React("📝")

			inputExt := "mp4"
			if kind == "audio" {
				switch normalizeAudioMIME(mime) {
				case "audio/mpeg":
					inputExt = "mp3"
				case "audio/mp4":
					inputExt = "m4a"
				case "audio/wav":
					inputExt = "wav"
				case "audio/webm":
					inputExt = "webm"
				case "audio/flac":
					inputExt = "flac"
				default:
					inputExt = "ogg"
				}
			}
			// WhatsApp voice notes arrive in several codecs and MIME variants.
			// Normalize all inputs to the same clean speech format instead of
			// labelling every file as audio/ogg and making Gemini guess the codec.
			wav, err := runFFmpeg(ctx, data, inputExt, "wav", []string{
				"-vn", "-ac", "1", "-ar", "16000", "-c:a", "pcm_s16le",
			})
			if err != nil {
				logger.Yellow("[Transcrever] falha ao normalizar áudio (%s): %v", mime, err)
				return ctx.Reply("❌ Não consegui preparar o áudio para transcrição.")
			}

			chunks, err := splitPCM16WAV(wav, transcriptionChunkSeconds, transcriptionChunkOverlapSeconds)
			if err != nil {
				logger.Yellow("[Transcrever] falha ao dividir áudio normalizado: %v", err)
				return ctx.Reply("❌ Não consegui preparar o áudio completo para transcrição.")
			}
			logger.Green("[Transcrever] processando %d trecho(s) de áudio", len(chunks))

			transcriber, hasDedicatedTranscriber := ctx.Bot.(interface {
				TranscribeAudioWithMedia([]byte, string) (string, error)
			})
			const prompt = "Transcreva literalmente este trecho de áudio no idioma em que foi falado. Ouça o trecho inteiro, do início ao fim; não pare após a primeira frase. Não resuma, não traduza, não responda ao conteúdo e não complete frases por contexto. Preserve nomes próprios e gírias; pontue naturalmente. Se um trecho não der para entender, marque [inaudível]. Retorne somente o texto efetivamente falado, sem introdução nem comentário."
			out, err := transcribeAudioChunks(chunks, func(audioChunk []byte) (string, error) {
				if hasDedicatedTranscriber {
					return transcriber.TranscribeAudioWithMedia(audioChunk, "audio/wav")
				}
				return ctx.Bot.AskGeminiWithMedia(prompt, audioChunk, "audio/wav")
			})
			if err != nil || strings.TrimSpace(out) == "" {
				logger.Yellow("[Transcrever] transcrição completa falhou: %v", err)
				return ctx.Reply("❌ Não consegui concluir a transcrição completa deste áudio. Tente novamente.")
			}
			return ctx.Reply("🎙️ *Transcrição:*\n\n" + strings.TrimSpace(out))
		},
	})

	r.Register(&Command{
		Name: "quemusica", Aliases: []string{"shazam", "musicname"}, Category: "utilidades",
		Description: "Identifica a música de um áudio ou vídeo",
		Execute: func(ctx *Context) error {
			data, kind, err := downloadContextMedia(ctx)
			if err != nil || (kind != "audio" && kind != "video") {
				return ctx.Reply("❗ Responda um áudio ou vídeo com música.")
			}
			ctx.React("🎵")
			mime := "audio/ogg"
			if kind == "video" {
				mp3, err := runFFmpeg(ctx, data, "mp4", "mp3", []string{"-vn", "-ab", "128k"})
				if err != nil {
					return ctx.Reply("❌ Erro ao extrair áudio do vídeo.")
				}
				data = mp3
				mime = "audio/mp3"
			}
			out, err := ctx.Bot.AskGeminiWithMedia("Identifique o nome da música e o artista/cantor que está tocando neste áudio. Responda curto: '🎵 Música: ... | Artista: ...'. Se não der para identificar, diga que não reconheceu.", data, mime)
			if err != nil || out == "" {
				return ctx.Reply("❌ Não consegui identificar a música.")
			}
			return ctx.Reply(out)
		},
	})

	r.Register(&Command{
		Name: "afk", Category: "utilidades", Description: "Define status AFK (ausente)",
		Execute: func(ctx *Context) error {
			reason := ctx.Q
			if reason == "" {
				reason = "Ausente no momento"
			}
			_ = ctx.DB.SetAFK(ctx.Sender.String(), reason)
			return ctx.Reply(fmt.Sprintf("💤 Modo AFK ativado: *%s*", reason))
		},
	})

	r.Register(&Command{
		Name: "autoreply", Category: "utilidades", Admin: true, OnlyGroup: true,
		Description: "Gerencia respostas automáticas (.autoreply add gatilho|resposta / del gatilho / list)",
		Execute: func(ctx *Context) error {
			if len(ctx.Args) == 0 || ctx.Args[0] == "list" {
				m := ctx.DB.GetAutoreplies(ctx.From.String())
				if len(m) == 0 {
					return ctx.Reply("📭 Nenhuma auto-resposta configurada.")
				}
				var sb strings.Builder
				sb.WriteString("🤖 *Auto-respostas:*\n")
				for k, v := range m {
					sb.WriteString(fmt.Sprintf("• `%s` → %s\n", k, v))
				}
				return ctx.Reply(sb.String())
			}
			sub := strings.ToLower(ctx.Args[0])
			rest := strings.TrimSpace(strings.TrimPrefix(ctx.Q, ctx.Args[0]))
			if sub == "add" {
				parts := strings.SplitN(rest, "|", 2)
				if len(parts) != 2 {
					return ctx.Reply("❗ Use: *.autoreply add palavra | resposta*")
				}
				_ = ctx.DB.SetAutoreply(ctx.From.String(), strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]))
				return ctx.Reply("✅ Auto-resposta adicionada!")
			}
			if sub == "del" {
				_ = ctx.DB.DelAutoreply(ctx.From.String(), rest)
				return ctx.Reply("✅ Auto-resposta removida!")
			}
			return ctx.Reply("❗ Use: add, del ou list.")
		},
	})

	r.Register(&Command{
		Name: "autoreplyfaq", Category: "utilidades", Description: "Ajuda sobre autoreply",
		Execute: func(ctx *Context) error {
			return ctx.Reply("🤖 *Autoreply FAQ*\nAdicione: `.autoreply add oi | Olá!`\nRemova: `.autoreply del oi`\nListe: `.autoreply list`")
		},
	})

	r.Register(&Command{
		Name: "ia", Aliases: []string{"gpt", "gemini"}, Category: "utilidades",
		Description: "Pergunta para a IA (Gemini)",
		Execute: func(ctx *Context) error {
			if ctx.Q == "" {
				return ctx.Reply("❗ Escreva sua pergunta.")
			}
			key := ctx.Config.GeminiAPIKey
			if key == "" {
				return ctx.Reply("⚠️ `GEMINI_API_KEY` não configurada.")
			}
			endpoint := "https://generativelanguage.googleapis.com/v1beta/models/gemini-3-flash-preview:generateContent?key=" + url.QueryEscape(key)
			payload := map[string]any{
				"contents": []map[string]any{
					{"parts": []map[string]string{{"text": ctx.Q}}},
				},
			}
			var res struct {
				Candidates []struct {
					Content struct {
						Parts []struct {
							Text string `json:"text"`
						} `json:"parts"`
					} `json:"content"`
				} `json:"candidates"`
			}
			if err := httpPostJSON(endpoint, payload, nil, &res); err != nil {
				return ctx.Reply("❌ Erro na IA: " + err.Error())
			}
			if len(res.Candidates) == 0 || len(res.Candidates[0].Content.Parts) == 0 {
				return ctx.Reply("❌ Sem resposta da IA.")
			}
			return ctx.Reply("🤖 " + res.Candidates[0].Content.Parts[0].Text)
		},
	})

	r.Register(&Command{
		Name: "aistatus", Category: "utilidades", Description: "Verifica status da chave Gemini",
		Execute: func(ctx *Context) error {
			if ctx.Config.GeminiAPIKey == "" {
				return ctx.Reply("🔴 IA offline (sem chave configurada).")
			}
			return ctx.Reply("🟢 IA Gemini configurada e pronta.")
		},
	})

	r.Register(&Command{
		Name: "revela", Aliases: []string{".", "salvarviewonce"}, Category: "utilidades",
		Description: "Revela mídia de visualização única respondida",
		Execute: func(ctx *Context) error {
			qm, fromCache := quotedOrCachedViewOnce(ctx)
			if qm == nil {
				return ctx.Reply("❗ Responda uma mídia de visualização única.")
			}
			inner := unwrapViewOnce(qm)
			origem := "citada"
			if fromCache {
				origem = "cache"
			}
			logger.Cyan("[Revela] stanzaID=%q origem=%s directPath=%v", replyStanzaID(ctx), origem, hasDirectPathMedia(inner))
			if inner.ImageMessage != nil {
				if inner.ImageMessage.GetURL() == "" && inner.ImageMessage.GetDirectPath() != "" {
					u := "https://mmg.whatsapp.net" + inner.ImageMessage.GetDirectPath()
					inner.ImageMessage.URL = &u
				}
				data, err := ctx.Bot.Raw().Download(context.Background(), inner.ImageMessage)
				if err != nil {
					return ctx.Reply("❌ Erro ao baixar imagem: " + err.Error())
				}
				return ctx.SendImage(data, inner.ImageMessage.GetCaption())
			}
			if inner.VideoMessage != nil {
				if inner.VideoMessage.GetURL() == "" && inner.VideoMessage.GetDirectPath() != "" {
					u := "https://mmg.whatsapp.net" + inner.VideoMessage.GetDirectPath()
					inner.VideoMessage.URL = &u
				}
				data, err := ctx.Bot.Raw().Download(context.Background(), inner.VideoMessage)
				if err != nil {
					return ctx.Reply("❌ Erro ao baixar vídeo: " + err.Error())
				}
				return ctx.SendVideo(data, inner.VideoMessage.GetCaption(), false)
			}
			if inner.AudioMessage != nil {
				if inner.AudioMessage.GetURL() == "" && inner.AudioMessage.GetDirectPath() != "" {
					u := "https://mmg.whatsapp.net" + inner.AudioMessage.GetDirectPath()
					inner.AudioMessage.URL = &u
				}
				data, err := ctx.Bot.Raw().Download(context.Background(), inner.AudioMessage)
				if err != nil {
					return ctx.Reply("❌ Erro ao baixar áudio: " + err.Error())
				}
				return ctx.SendAudio(data, inner.AudioMessage.GetPTT())
			}
			return ctx.Reply("❗ Mídia não encontrada. Se a foto chegou enquanto o bot estava offline ou reiniciando, ela não foi cacheada — envie novamente e use o comando na hora.")
		},
	})

	r.Register(&Command{
		Name: "tagall", Category: "utilidades", Admin: true, OnlyGroup: true,
		Description: "Alias para marcar todos",
		Execute: func(ctx *Context) error {
			return r.Get("marcar").Execute(ctx)
		},
	})

	r.Register(&Command{
		Name: "qrcode", Category: "utilidades", Description: "Gera QR Code de um texto",
		Execute: func(ctx *Context) error {
			if ctx.Q == "" {
				return ctx.Reply("❗ Informe o texto ou link.")
			}
			png, err := qrcode.Encode(ctx.Q, qrcode.Medium, 512)
			if err != nil {
				return ctx.Reply("❌ Erro: " + err.Error())
			}
			return ctx.SendImage(png, "✅ QR Code gerado!")
		},
	})

	r.Register(&Command{
		Name: "cep", Category: "utilidades", Description: "Consulta CEP via ViaCEP",
		Execute: func(ctx *Context) error {
			cep := cleanDigits(ctx.Q)
			if len(cep) != 8 {
				return ctx.Reply("❗ Informe um CEP válido (8 dígitos).")
			}
			var res struct {
				CEP        string `json:"cep"`
				Logradouro string `json:"logradouro"`
				Bairro     string `json:"bairro"`
				Localidade string `json:"localidade"`
				UF         string `json:"uf"`
				Erro       bool   `json:"erro"`
			}
			if err := httpGetJSON("https://viacep.com.br/ws/"+cep+"/json/", &res); err != nil || res.Erro {
				return ctx.Reply("❌ CEP não encontrado.")
			}
			return ctx.Reply(fmt.Sprintf("📮 *CEP %s*\n📍 %s\n🏘️ %s\n🏙️ %s - %s", res.CEP, res.Logradouro, res.Bairro, res.Localidade, res.UF))
		},
	})

	r.Register(&Command{
		Name: "clima", Category: "utilidades", Description: "Consulta clima de uma cidade",
		Execute: func(ctx *Context) error {
			if ctx.Q == "" {
				return ctx.Reply("❗ Informe a cidade.")
			}
			b, err := httpGetBytes("https://wttr.in/" + url.PathEscape(ctx.Q) + "?format=%l:+%c+%t+(%f)+%w+%h&lang=pt")
			if err != nil {
				return ctx.Reply("❌ Erro ao consultar clima.")
			}
			return ctx.Reply("🌤️ " + strings.TrimSpace(string(b)))
		},
	})

	r.Register(&Command{
		Name: "cotacao", Aliases: []string{"moeda_convert"}, Category: "utilidades", Description: "Cotação USD/EUR/BTC em BRL",
		Execute: func(ctx *Context) error {
			var res map[string]struct {
				Name string `json:"name"`
				Bid  string `json:"bid"`
			}
			if err := httpGetJSON("https://economia.awesomeapi.com.br/last/USD-BRL,EUR-BRL,BTC-BRL", &res); err != nil {
				return ctx.Reply("❌ Erro ao consultar cotações.")
			}
			return ctx.Reply(fmt.Sprintf(
				"💱 *COTAÇÕES*\n\n🇺🇸 Dólar: R$ %s\n🇪🇺 Euro: R$ %s\n₿ Bitcoin: R$ %s",
				res["USDBRL"].Bid, res["EURBRL"].Bid, res["BTCBRL"].Bid,
			))
		},
	})

	r.Register(&Command{
		Name: "ddd", Category: "utilidades", Description: "Consulta estado e cidades de um DDD",
		Execute: func(ctx *Context) error {
			ddd := cleanDigits(ctx.Q)
			if len(ddd) != 2 {
				return ctx.Reply("❗ Informe um DDD de 2 dígitos.")
			}
			var res struct {
				State  string   `json:"state"`
				Cities []string `json:"cities"`
			}
			if err := httpGetJSON("https://brasilapi.com.br/api/ddd/v1/"+ddd, &res); err != nil || res.State == "" {
				return ctx.Reply("❌ DDD não encontrado.")
			}
			limit := len(res.Cities)
			if limit > 15 {
				limit = 15
			}
			return ctx.Reply(fmt.Sprintf("📞 *DDD %s* — Estado: *%s*\n🏙️ Cidades: %s...", ddd, res.State, strings.Join(res.Cities[:limit], ", ")))
		},
	})

	r.Register(&Command{
		Name: "ipinfo", Category: "utilidades", Description: "Consulta informações de um IP",
		Execute: func(ctx *Context) error {
			if ctx.Q == "" {
				return ctx.Reply("❗ Informe um IP.")
			}
			var res struct {
				Query   string `json:"query"`
				Country string `json:"country"`
				Region  string `json:"regionName"`
				City    string `json:"city"`
				ISP     string `json:"isp"`
			}
			if err := httpGetJSON("http://ip-api.com/json/"+url.PathEscape(ctx.Q), &res); err != nil {
				return ctx.Reply("❌ Erro ao consultar IP.")
			}
			return ctx.Reply(fmt.Sprintf("🌐 *IP:* %s\n🏳️ %s (%s - %s)\n📡 ISP: %s", res.Query, res.Country, res.City, res.Region, res.ISP))
		},
	})

	r.Register(&Command{
		Name: "github", Category: "utilidades", Description: "Consulta perfil do GitHub",
		Execute: func(ctx *Context) error {
			if ctx.Q == "" {
				return ctx.Reply("❗ Informe o usuário do GitHub.")
			}
			var res struct {
				Login       string `json:"login"`
				Name        string `json:"name"`
				Bio         string `json:"bio"`
				PublicRepos int    `json:"public_repos"`
				Followers   int    `json:"followers"`
				HTMLURL     string `json:"html_url"`
			}
			if err := httpGetJSON("https://api.github.com/users/"+url.PathEscape(ctx.Q), &res); err != nil || res.Login == "" {
				return ctx.Reply("❌ Usuário não encontrado.")
			}
			return ctx.Reply(fmt.Sprintf("🐙 *%s* (%s)\n📝 %s\n📦 Repos: *%d* | 👥 Seguidores: *%d*\n🔗 %s", res.Login, res.Name, res.Bio, res.PublicRepos, res.Followers, res.HTMLURL))
		},
	})

	r.Register(&Command{
		Name: "anime", Category: "utilidades", Description: "Busca informações de um anime",
		Execute: func(ctx *Context) error {
			if ctx.Q == "" {
				return ctx.Reply("❗ Informe o nome do anime.")
			}
			var res struct {
				Data []struct {
					Title    string  `json:"title"`
					Score    float64 `json:"score"`
					Episodes int     `json:"episodes"`
					Status   string  `json:"status"`
					URL      string  `json:"url"`
				} `json:"data"`
			}
			if err := httpGetJSON("https://api.jikan.moe/v4/anime?limit=1&q="+url.QueryEscape(ctx.Q), &res); err != nil || len(res.Data) == 0 {
				return ctx.Reply("❌ Anime não encontrado.")
			}
			a := res.Data[0]
			return ctx.Reply(fmt.Sprintf("🎌 *%s*\n⭐ Nota: *%.2f*\n📺 Episódios: *%d*\n📌 Status: %s\n🔗 %s", a.Title, a.Score, a.Episodes, a.Status, a.URL))
		},
	})

	r.Register(&Command{
		Name: "serie", Category: "utilidades", Description: "Busca informações de uma série",
		Execute: func(ctx *Context) error {
			if ctx.Q == "" {
				return ctx.Reply("❗ Informe o nome da série.")
			}
			var res struct {
				Name    string `json:"name"`
				Status  string `json:"status"`
				Summary string `json:"summary"`
				URL     string `json:"url"`
			}
			if err := httpGetJSON("https://api.tvmaze.com/singlesearch/shows?q="+url.QueryEscape(ctx.Q), &res); err != nil || res.Name == "" {
				return ctx.Reply("❌ Série não encontrada.")
			}
			return ctx.Reply(fmt.Sprintf("📺 *%s* (%s)\n🔗 %s", res.Name, res.Status, res.URL))
		},
	})

	r.Register(&Command{
		Name: "traduzir", Category: "utilidades", Description: "Traduz texto para português (.traduzir <texto>)",
		Execute: func(ctx *Context) error {
			if ctx.Q == "" {
				return ctx.Reply("❗ Informe o texto para traduzir.")
			}
			var res struct {
				ResponseData struct {
					TranslatedText string `json:"translatedText"`
				} `json:"responseData"`
			}
			u := "https://api.mymemory.translated.net/get?q=" + url.QueryEscape(ctx.Q) + "&langpair=en|pt"
			if err := httpGetJSON(u, &res); err != nil {
				return ctx.Reply("❌ Erro na tradução.")
			}
			return ctx.Reply("🌐 *Tradução:*\n" + res.ResponseData.TranslatedText)
		},
	})

	r.Register(&Command{
		Name: "encurtar", Category: "utilidades", Description: "Encurta uma URL",
		Execute: func(ctx *Context) error {
			if ctx.Q == "" {
				return ctx.Reply("❗ Informe a URL.")
			}
			b, err := httpGetBytes("https://is.gd/create.php?format=simple&url=" + url.QueryEscape(ctx.Q))
			if err != nil {
				return ctx.Reply("❌ Erro ao encurtar.")
			}
			return ctx.Reply("🔗 " + strings.TrimSpace(string(b)))
		},
	})

	r.Register(&Command{
		Name: "enquete", Category: "utilidades", Description: "Cria uma enquete (.enquete Pergunta | Op1 | Op2)",
		Execute: func(ctx *Context) error {
			parts := strings.Split(ctx.Q, "|")
			if len(parts) < 3 {
				return ctx.Reply("❗ Use: *.enquete Pergunta | Opção 1 | Opção 2*")
			}
			q := strings.TrimSpace(parts[0])
			var opts []string
			for _, p := range parts[1:] {
				if t := strings.TrimSpace(p); t != "" {
					opts = append(opts, t)
				}
			}
			msg := ctx.Bot.Raw().BuildPollCreation(q, opts, 1)
			_, err := ctx.Bot.Raw().SendMessage(context.Background(), ctx.From, msg)
			return err
		},
	})

	r.Register(&Command{
		Name: "sorteio", Category: "utilidades", Description: "Sorteia um item ou participante",
		Execute: func(ctx *Context) error {
			if ctx.Q != "" {
				items := strings.Split(ctx.Q, ",")
				if len(items) == 1 {
					items = ctx.Args
				}
				pick := strings.TrimSpace(items[randInt(0, len(items)-1)])
				return ctx.Reply("🎲 Sorteado: *" + pick + "*")
			}
			if ctx.IsGroup && ctx.GroupInfo != nil && len(ctx.GroupInfo.Participants) > 0 {
				p := ctx.GroupInfo.Participants[randInt(0, len(ctx.GroupInfo.Participants)-1)]
				return ctx.Bot.SendText(ctx.From, fmt.Sprintf("🎉 Sorteado: %s!", mentionTag(p.JID)), p.JID.String())
			}
			return ctx.Reply("❗ Informe opções separadas por vírgula.")
		},
	})

	r.Register(&Command{
		Name: "lembrete", Category: "utilidades", Description: "Define um lembrete (.lembrete 5m Tomar água)",
		Execute: func(ctx *Context) error {
			if len(ctx.Args) < 2 {
				return ctx.Reply("❗ Use: *.lembrete 5m Mensagem*")
			}
			d, err := time.ParseDuration(ctx.Args[0])
			if err != nil || d <= 0 || d > 24*time.Hour {
				return ctx.Reply("❗ Duração inválida (use ex: 30s, 5m, 1h).")
			}
			msg := strings.TrimSpace(strings.TrimPrefix(ctx.Q, ctx.Args[0]))
			safego.Go(func() {
				time.Sleep(d)
				logErr("SendText", ctx.Bot.SendText(ctx.From, fmt.Sprintf("⏰ *Lembrete para %s:*\n%s", mentionTag(ctx.Sender), msg), ctx.Sender.String()))
			})
			return ctx.Reply(fmt.Sprintf("⏰ Lembrete definido para daqui *%s*!", d))
		},
	})

	r.Register(&Command{
		Name: "calcular", Aliases: []string{"calc"}, Category: "utilidades", Description: "Calculadora básica (+ - * /)",
		Execute: func(ctx *Context) error {
			if len(ctx.Args) < 3 {
				return ctx.Reply("❗ Use: *.calcular 10 + 5*")
			}
			a, err1 := strconv.ParseFloat(ctx.Args[0], 64)
			op := ctx.Args[1]
			b, err2 := strconv.ParseFloat(ctx.Args[2], 64)
			if err1 != nil || err2 != nil {
				return ctx.Reply("❗ Números inválidos.")
			}
			var res float64
			switch op {
			case "+":
				res = a + b
			case "-":
				res = a - b
			case "*", "x":
				res = a * b
			case "/":
				if b == 0 {
					return ctx.Reply("❌ Divisão por zero.")
				}
				res = a / b
			default:
				return ctx.Reply("❗ Operador inválido (+, -, *, /).")
			}
			return ctx.Reply(fmt.Sprintf("🧮 Resultado: *%g*", res))
		},
	})

	// Text encoders/utilities
	r.Register(&Command{Name: "base64", Category: "utilidades", Description: "Codifica em Base64", Execute: func(ctx *Context) error {
		return ctx.Reply(base64.StdEncoding.EncodeToString([]byte(ctx.Q)))
	}})
	r.Register(&Command{Name: "deb64", Category: "utilidades", Description: "Decodifica Base64", Execute: func(ctx *Context) error {
		b, err := base64.StdEncoding.DecodeString(ctx.Q)
		if err != nil {
			return ctx.Reply("❌ Base64 inválido.")
		}
		return ctx.Reply(string(b))
	}})
	r.Register(&Command{Name: "hex", Category: "utilidades", Description: "Converte para Hexadecimal", Execute: func(ctx *Context) error {
		return ctx.Reply(hex.EncodeToString([]byte(ctx.Q)))
	}})
	r.Register(&Command{Name: "binario", Category: "utilidades", Description: "Converte texto para binário", Execute: func(ctx *Context) error {
		var parts []string
		for _, b := range []byte(ctx.Q) {
			parts = append(parts, fmt.Sprintf("%08b", b))
		}
		return ctx.Reply(strings.Join(parts, " "))
	}})
	r.Register(&Command{Name: "frombinario", Category: "utilidades", Description: "Converte binário para texto", Execute: func(ctx *Context) error {
		var out []byte
		for _, tok := range strings.Fields(ctx.Q) {
			v, err := strconv.ParseUint(tok, 2, 8)
			if err == nil {
				out = append(out, byte(v))
			}
		}
		return ctx.Reply(string(out))
	}})
	r.Register(&Command{Name: "morse", Category: "utilidades", Description: "Converte texto para código Morse", Execute: func(ctx *Context) error {
		m := map[rune]string{'A': ".-", 'B': "-...", 'C': "-.-.", 'D': "-..", 'E': ".", 'F': "..-.", 'G': "--.", 'H': "....", 'I': "..", 'J': ".---", 'K': "-.-", 'L': ".-..", 'M': "--", 'N': "-.", 'O': "---", 'P': ".--.", 'Q': "--.-", 'R': ".-.", 'S': "...", 'T': "-", 'U': "..-", 'V': "...-", 'W': ".--", 'X': "-..-", 'Y': "-.--", 'Z': "--..", ' ': "/"}
		var out []string
		for _, r := range strings.ToUpper(ctx.Q) {
			if code, ok := m[r]; ok {
				out = append(out, code)
			}
		}
		return ctx.Reply(strings.Join(out, " "))
	}})
	r.Register(&Command{Name: "ascii", Category: "utilidades", Description: "Códigos ASCII do texto", Execute: func(ctx *Context) error {
		var out []string
		for _, b := range []byte(ctx.Q) {
			out = append(out, strconv.Itoa(int(b)))
		}
		return ctx.Reply(strings.Join(out, " "))
	}})
	r.Register(&Command{Name: "maiuscula", Category: "utilidades", Description: "Texto em MAIÚSCULAS", Execute: func(ctx *Context) error {
		return ctx.Reply(strings.ToUpper(ctx.Q))
	}})
	r.Register(&Command{Name: "minuscula", Category: "utilidades", Description: "Texto em minúsculas", Execute: func(ctx *Context) error {
		return ctx.Reply(strings.ToLower(ctx.Q))
	}})
	r.Register(&Command{Name: "invertertexto", Category: "utilidades", Description: "Inverte um texto", Execute: func(ctx *Context) error {
		runes := []rune(ctx.Q)
		for i, j := 0, len(runes)-1; i < j; i, j = i+1, j-1 {
			runes[i], runes[j] = runes[j], runes[i]
		}
		return ctx.Reply(string(runes))
	}})
	r.Register(&Command{Name: "contar", Category: "utilidades", Description: "Conta caracteres e palavras", Execute: func(ctx *Context) error {
		return ctx.Reply(fmt.Sprintf("📝 Caracteres: *%d* | Palavras: *%d*", len([]rune(ctx.Q)), len(strings.Fields(ctx.Q))))
	}})
	r.Register(&Command{Name: "palindromo", Category: "utilidades", Description: "Verifica se é palíndromo", Execute: func(ctx *Context) error {
		clean := strings.ToLower(strings.ReplaceAll(ctx.Q, " ", ""))
		runes := []rune(clean)
		ok := true
		for i, j := 0, len(runes)-1; i < j; i, j = i+1, j-1 {
			if runes[i] != runes[j] {
				ok = false
				break
			}
		}
		if ok {
			return ctx.Reply("✅ É um palíndromo!")
		}
		return ctx.Reply("❌ Não é um palíndromo.")
	}})
	r.Register(&Command{Name: "gerarsenha", Aliases: []string{"senha"}, Category: "utilidades", Description: "Gera senha aleatória", Execute: func(ctx *Context) error {
		n := 16
		if len(ctx.Args) > 0 {
			if v, err := strconv.Atoi(ctx.Args[0]); err == nil && v >= 4 && v <= 64 {
				n = v
			}
		}
		const chars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789!@#$%&*"
		b := make([]byte, n)
		for i := range b {
			b[i] = chars[randInt(0, len(chars)-1)]
		}
		return ctx.Reply("🔐 `" + string(b) + "`")
	}})
	r.Register(&Command{Name: "uuid", Category: "utilidades", Description: "Gera UUID v4", Execute: func(ctx *Context) error {
		return ctx.Reply("🆔 `" + uuid.NewString() + "`")
	}})
	r.Register(&Command{Name: "gerarnome", Category: "utilidades", Description: "Gera nome aleatório", Execute: func(ctx *Context) error {
		nomes := []string{"Lucas", "Gabriel", "Rafael", "Mariana", "Beatriz", "Camila", "Thiago", "Pedro", "Julia", "Larissa"}
		sobs := []string{"Silva", "Santos", "Oliveira", "Souza", "Pereira", "Costa", "Rodrigues", "Almeida"}
		return ctx.Reply("👤 *" + nomes[randInt(0, len(nomes)-1)] + " " + sobs[randInt(0, len(sobs)-1)] + "*")
	}})
	r.Register(&Command{Name: "useragent", Category: "utilidades", Description: "User-Agent aleatório", Execute: func(ctx *Context) error {
		return ctx.Reply("🌐 `Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36`")
	}})
	r.Register(&Command{Name: "lorem", Category: "utilidades", Description: "Gera texto Lorem Ipsum", Execute: func(ctx *Context) error {
		return ctx.Reply("Lorem ipsum dolor sit amet, consectetur adipiscing elit. Sed do eiusmod tempor incididunt ut labore et dolore magna aliqua.")
	}})
	r.Register(&Command{Name: "emoji", Category: "utilidades", Description: "Emoji aleatório", Execute: func(ctx *Context) error {
		em := []string{"🔥", "💀", "🩸", "⚡", "👑", "🎰", "🚀", "💎", "🐍", "🐺"}
		return ctx.Reply(em[randInt(0, len(em)-1)])
	}})
	r.Register(&Command{Name: "chance", Category: "utilidades", Description: "Calcula chance de algo acontecer", Execute: func(ctx *Context) error {
		return ctx.Reply(fmt.Sprintf("🎲 Chance de *%s*: *%d%%*", ctx.Q, randInt(0, 100)))
	}})
	r.Register(&Command{Name: "conselho", Category: "utilidades", Description: "Conselho aleatório", Execute: func(ctx *Context) error {
		c := []string{"Não tome decisões permanentes baseadas em emoções temporárias.", "Faça o básico bem feito todos os dias.", "Durma antes de responder mensagens difíceis."}
		return ctx.Reply("💡 " + c[randInt(0, len(c)-1)])
	}})
	r.Register(&Command{Name: "fato", Category: "utilidades", Description: "Fato curioso", Execute: func(ctx *Context) error {
		f := []string{"Polvos têm três corações.", "O mel nunca estraga.", "Vênus gira no sentido contrário à maioria dos planetas."}
		return ctx.Reply("🧠 " + f[randInt(0, len(f)-1)])
	}})
	r.Register(&Command{Name: "frase", Category: "utilidades", Description: "Frase motivacional", Execute: func(ctx *Context) error {
		f := []string{"Disciplina vence motivação.", "Feito é melhor que perfeito.", "Consistência constrói impérios."}
		return ctx.Reply("✨ " + f[randInt(0, len(f)-1)])
	}})
	r.Register(&Command{Name: "piada", Category: "utilidades", Description: "Conta uma piada", Execute: func(ctx *Context) error {
		p := []string{"Por que o programador morreu no chuveiro? Porque o shampoo dizia: aplique, enxágue, repita.", "O que o zero disse para o oito? Belo cinto!"}
		return ctx.Reply("😂 " + p[randInt(0, len(p)-1)])
	}})
	r.Register(&Command{Name: "data", Aliases: []string{"horario"}, Category: "utilidades", Description: "Data e hora atual", Execute: func(ctx *Context) error {
		return ctx.Reply("🕒 " + time.Now().Format("02/01/2006 15:04:05"))
	}})
	r.Register(&Command{Name: "idade", Category: "utilidades", Description: "Calcula idade pelo ano de nascimento", Execute: func(ctx *Context) error {
		y, err := strconv.Atoi(ctx.Q)
		if err != nil || y < 1900 || y > time.Now().Year() {
			return ctx.Reply("❗ Informe o ano (ex: .idade 2000)")
		}
		return ctx.Reply(fmt.Sprintf("🎂 Idade aproximada: *%d anos*", time.Now().Year()-y))
	}})

	r.Register(&Command{
		Name: "wiki", Aliases: []string{"wikipedia"}, Category: "utilidades", Description: "Pesquisa resumo na Wikipedia PT-BR",
		Execute: func(ctx *Context) error {
			if ctx.Q == "" {
				return ctx.Reply("❗ Informe o termo. Ex: `.wiki Lua`")
			}
			var res struct {
				Title   string `json:"title"`
				Extract string `json:"extract"`
			}
			u := "https://pt.wikipedia.org/api/rest_v1/page/summary/" + url.PathEscape(strings.ReplaceAll(ctx.Q, " ", "_"))
			if err := httpGetJSON(u, &res); err != nil || res.Extract == "" {
				return ctx.Reply("❌ Nada encontrado na Wikipedia.")
			}
			return ctx.Reply(fmt.Sprintf("📚 *%s*\n\n%s", res.Title, res.Extract))
		},
	})

	r.Register(&Command{
		Name: "pokemon", Aliases: []string{"pokedex"}, Category: "utilidades", Description: "Consulta um Pokémon na PokéAPI",
		Execute: func(ctx *Context) error {
			if ctx.Q == "" {
				return ctx.Reply("❗ Informe o nome ou número. Ex: `.pokemon pikachu`")
			}
			var res struct {
				Name   string `json:"name"`
				ID     int    `json:"id"`
				Height int    `json:"height"`
				Weight int    `json:"weight"`
				Types  []struct {
					Type struct {
						Name string `json:"name"`
					} `json:"type"`
				} `json:"types"`
				Sprites struct {
					FrontDefault string `json:"front_default"`
				} `json:"sprites"`
			}
			if err := httpGetJSON("https://pokeapi.co/api/v2/pokemon/"+url.PathEscape(strings.ToLower(ctx.Q)), &res); err != nil || res.Name == "" {
				return ctx.Reply("❌ Pokémon não encontrado.")
			}
			var types []string
			for _, t := range res.Types {
				types = append(types, t.Type.Name)
			}
			caption := fmt.Sprintf("⚡ *#%d %s*\n🏷️ Tipo: %s\n📏 Altura: %.1fm | ⚖️ Peso: %.1fkg",
				res.ID, strings.ToUpper(res.Name), strings.Join(types, ", "), float64(res.Height)/10, float64(res.Weight)/10)
			if res.Sprites.FrontDefault != "" {
				if img, err := httpGetBytes(res.Sprites.FrontDefault); err == nil {
					return ctx.SendImage(img, caption)
				}
			}
			return ctx.Reply(caption)
		},
	})

	r.Register(&Command{
		Name: "crypto", Category: "utilidades", Description: "Cotação de criptomoeda via CoinGecko (.crypto bitcoin)",
		Execute: func(ctx *Context) error {
			coin := strings.ToLower(strings.TrimSpace(ctx.Q))
			if coin == "" {
				coin = "bitcoin"
			}
			var res map[string]struct {
				BRL float64 `json:"brl"`
				USD float64 `json:"usd"`
			}
			u := "https://api.coingecko.com/api/v3/simple/price?ids=" + url.QueryEscape(coin) + "&vs_currencies=brl,usd"
			if err := httpGetJSON(u, &res); err != nil {
				return ctx.Reply("❌ Erro na CoinGecko.")
			}
			c, ok := res[coin]
			if !ok {
				return ctx.Reply("❌ Moeda não encontrada (use o ID, ex: bitcoin, ethereum, solana).")
			}
			return ctx.Reply(fmt.Sprintf("🪙 *%s*\n🇧🇷 R$ %.2f\n🇺🇸 US$ %.2f", strings.ToUpper(coin), c.BRL, c.USD))
		},
	})

	r.Register(&Command{
		Name: "feriado", Aliases: []string{"feriados"}, Category: "utilidades", Description: "Lista feriados nacionais do Brasil (.feriado 2026)",
		Execute: func(ctx *Context) error {
			yr := strconv.Itoa(time.Now().Year())
			if ctx.Q != "" {
				yr = cleanDigits(ctx.Q)
			}
			var res []struct {
				Date string `json:"date"`
				Name string `json:"name"`
			}
			if err := httpGetJSON("https://brasilapi.com.br/api/feriados/v1/"+yr, &res); err != nil || len(res) == 0 {
				return ctx.Reply("❌ Erro ao consultar feriados.")
			}
			var sb strings.Builder
			sb.WriteString(fmt.Sprintf("📅 *Feriados Nacionais (%s):*\n\n", yr))
			for _, f := range res {
				sb.WriteString(fmt.Sprintf("• *%s* — %s\n", f.Date, f.Name))
			}
			return ctx.Reply(sb.String())
		},
	})

	r.Register(&Command{
		Name: "cnpj", Category: "utilidades", Description: "Consulta CNPJ via BrasilAPI",
		Execute: func(ctx *Context) error {
			cnpj := cleanDigits(ctx.Q)
			if len(cnpj) != 14 {
				return ctx.Reply("❗ Informe um CNPJ válido (14 dígitos).")
			}
			var res struct {
				RazaoSocial  string `json:"razao_social"`
				NomeFantasia string `json:"nome_fantasia"`
				Situacao     string `json:"descricao_situacao_cadastral"`
				Municipio    string `json:"municipio"`
				UF           string `json:"uf"`
			}
			if err := httpGetJSON("https://brasilapi.com.br/api/cnpj/v1/"+cnpj, &res); err != nil || res.RazaoSocial == "" {
				return ctx.Reply("❌ CNPJ não encontrado.")
			}
			return ctx.Reply(fmt.Sprintf("🏢 *%s*\n🏷️ Fantasia: %s\n📌 Situação: %s\n📍 %s - %s", res.RazaoSocial, res.NomeFantasia, res.Situacao, res.Municipio, res.UF))
		},
	})
}

func configClean(s string) string {
	return cleanDigits(s)
}

// unwrapViewOnceLayers peels view-once/ephemeral/edited wrappers in whatever
// order they arrive (e.g. viewOnceMessageV2 > ephemeralMessage > imageMessage,
// which the old single-level unwrap missed) and reports whether a view-once
// layer was present.
func unwrapViewOnceLayers(m *waE2E.Message) (*waE2E.Message, bool) {
	if m == nil {
		return &waE2E.Message{}, false
	}
	cur := m
	found := false
	for i := 0; i < 6; i++ {
		var next *waE2E.Message
		switch {
		case cur.ViewOnceMessage != nil && cur.ViewOnceMessage.Message != nil:
			next, found = cur.ViewOnceMessage.Message, true
		case cur.ViewOnceMessageV2 != nil && cur.ViewOnceMessageV2.Message != nil:
			next, found = cur.ViewOnceMessageV2.Message, true
		case cur.ViewOnceMessageV2Extension != nil && cur.ViewOnceMessageV2Extension.Message != nil:
			next, found = cur.ViewOnceMessageV2Extension.Message, true
		case cur.EphemeralMessage != nil && cur.EphemeralMessage.Message != nil:
			next = cur.EphemeralMessage.Message
		case cur.EditedMessage != nil && cur.EditedMessage.Message != nil:
			next = cur.EditedMessage.Message
		case cur.DocumentWithCaptionMessage != nil && cur.DocumentWithCaptionMessage.Message != nil:
			next = cur.DocumentWithCaptionMessage.Message
		}
		if next == nil || next == cur {
			break
		}
		cur = next
	}
	return cur, found
}

func hasMedia(m *waE2E.Message) bool {
	return m.GetImageMessage() != nil || m.GetVideoMessage() != nil ||
		m.GetAudioMessage() != nil || m.GetStickerMessage() != nil ||
		m.GetDocumentMessage() != nil
}

// unwrapViewOnce returns a clone of the message with view-once wrappers
// removed, whatever the nesting order.
func unwrapViewOnce(m *waE2E.Message) *waE2E.Message {
	inner, _ := unwrapViewOnceLayers(m)
	return proto.Clone(inner).(*waE2E.Message)
}

// replyStanzaID returns the stanza ID of the message being replied to.
func replyStanzaID(ctx *Context) string {
	ci := getContextInfo(ctx.Message)
	if ci == nil && ctx.Message != nil && ctx.Message.EphemeralMessage != nil {
		ci = getContextInfo(ctx.Message.EphemeralMessage.Message)
	}
	if ci == nil {
		return ""
	}
	return ci.GetStanzaID()
}

// quotedOrCachedViewOnce returns the view-once message for the replied stanza,
// preferring the cache (memory or disk) — reported via the second result.
// WhatsApp strips the media from the quoted stub of view-once messages, so
// the cached copy is the only one that reliably carries directPath.
func quotedOrCachedViewOnce(ctx *Context) (*waE2E.Message, bool) {
	if sid := replyStanzaID(ctx); sid != "" {
		if m := GetCachedViewOnce(sid); m != nil {
			return m, true
		}
	}
	return getQuotedMessage(ctx), false
}
