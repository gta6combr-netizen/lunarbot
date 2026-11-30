package commands

import (
	"context"
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"time"

	"nyxbot-go/internal/config"
	"nyxbot-go/internal/logger"

	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

var startTime = time.Now()

func registerDono(r *Registry) {
	r.Register(&Command{
		Name: "adddono", Category: "dono", Dono: true,
		Description: "Adiciona um dono extra",
		Execute: func(ctx *Context) error {
			target := resolveTarget(ctx)
			if target.IsEmpty() {
				return ctx.Reply("❗ Marque ou informe o número.")
			}
			_ = ctx.DB.AddDono(target.String())
			return ctx.Bot.SendText(ctx.From, fmt.Sprintf("👑 %s adicionado como dono!", mentionTag(target)), target.String())
		},
	})

	r.Register(&Command{
		Name: "deldono", Category: "dono", Dono: true,
		Description: "Remove um dono extra",
		Execute: func(ctx *Context) error {
			target := resolveTarget(ctx)
			if target.IsEmpty() {
				return ctx.Reply("❗ Marque ou informe o número.")
			}
			_ = ctx.DB.DelDono(target.String())
			return ctx.Bot.SendText(ctx.From, fmt.Sprintf("✅ %s removido dos donos.", mentionTag(target)), target.String())
		},
	})

	r.Register(&Command{
		Name: "listdono", Category: "dono", Dono: true,
		Description: "Lista donos extras",
		Execute: func(ctx *Context) error {
			list := ctx.DB.ListDonos()
			return ctx.Reply(fmt.Sprintf("👑 *Dono principal:* %s\n*Extras:*\n%s", ctx.Config.NumeroDoDono, strings.Join(list, "\n")))
		},
	})

	r.Register(&Command{
		Name: "addvip", Category: "dono", Dono: true,
		Description: "Adiciona usuário VIP/Premium (.addvip,dias,numero ou .addvip @user [dias])",
		Execute: func(ctx *Context) error {
			target := resolveTarget(ctx)
			days := 30
			tokens := strings.Fields(strings.ReplaceAll(ctx.Q, ",", " "))
			for _, tok := range tokens {
				tok = strings.TrimSpace(tok)
				if tok == "" || strings.HasPrefix(tok, "@") {
					continue
				}
				digits := config.CleanNumber(tok)
				if len(digits) >= 8 && digits == tok || (len(digits) >= 10 && target.IsEmpty()) {
					if target.IsEmpty() {
						target = types.NewJID(digits, types.DefaultUserServer)
					}
					continue
				}
				if v, err := strconv.Atoi(tok); err == nil && v >= 0 {
					days = v
				}
			}
			if target.IsEmpty() {
				return ctx.Reply("❗ Use `.addvip,dias,numero` ou `.addvip @user [dias]`.")
			}
			_ = ctx.DB.AddPremium(target.String(), days)
			if days == 0 {
				return ctx.Bot.SendText(ctx.From, fmt.Sprintf("💎 %s agora é *VIP permanente*!", mentionTag(target)), target.String())
			}
			return ctx.Bot.SendText(ctx.From, fmt.Sprintf("💎 %s agora é *VIP* por *%d dias*!", mentionTag(target), days), target.String())
		},
	})

	r.Register(&Command{
		Name: "delvip", Category: "dono", Dono: true,
		Description: "Remove usuário VIP",
		Execute: func(ctx *Context) error {
			target := resolveTarget(ctx)
			if target.IsEmpty() {
				return ctx.Reply("❗ Marque ou informe o número.")
			}
			_ = ctx.DB.DelPremium(target.String())
			return ctx.Reply("✅ VIP removido.")
		},
	})

	r.Register(&Command{
		Name: "listvip", Category: "dono", Dono: true,
		Description: "Lista usuários VIP",
		Execute: func(ctx *Context) error {
			list := ctx.DB.ListPremium()
			if len(list) == 0 {
				return ctx.Reply("💎 Nenhum VIP ativo.")
			}
			return ctx.Reply("💎 *VIPs Ativos:*\n" + strings.Join(list, "\n"))
		},
	})

	r.Register(&Command{
		Name: "bcgrupo", Aliases: []string{"broadcast"}, Category: "dono", Dono: true,
		Description: "Envia uma mensagem para todos os grupos do bot",
		Execute: func(ctx *Context) error {
			if ctx.Q == "" {
				return ctx.Reply("❗ Informe a mensagem do broadcast.")
			}
			groups, err := ctx.Bot.Raw().GetJoinedGroups(context.Background())
			if err != nil {
				return ctx.Reply("❌ Erro ao listar grupos: " + err.Error())
			}
			sent := 0
			msg := fmt.Sprintf("📢 *TRANSMISSÃO %s*\n\n%s", strings.ToUpper(ctx.Config.NomeDoBot), ctx.Q)
			for _, g := range groups {
				if err := ctx.Bot.SendText(g.JID, msg); err == nil {
					sent++
				}
				time.Sleep(350 * time.Millisecond)
			}
			return ctx.Reply(fmt.Sprintf("✅ Transmissão enviada para *%d/%d* grupos.", sent, len(groups)))
		},
	})

	r.Register(&Command{
		Name: "block", Category: "dono", Dono: true,
		Description: "Bloqueia um usuário",
		Execute: func(ctx *Context) error {
			target := resolveTarget(ctx)
			if target.IsEmpty() {
				return ctx.Reply("❗ Informe o usuário.")
			}
			_, err := ctx.Bot.Raw().UpdateBlocklist(context.Background(), target, events.BlocklistChangeActionBlock, "")
			if err != nil {
				return ctx.Reply("❌ Erro: " + err.Error())
			}
			return ctx.Reply("🚫 Usuário bloqueado.")
		},
	})

	r.Register(&Command{
		Name: "unblock", Category: "dono", Dono: true,
		Description: "Desbloqueia um usuário",
		Execute: func(ctx *Context) error {
			target := resolveTarget(ctx)
			if target.IsEmpty() {
				return ctx.Reply("❗ Informe o usuário.")
			}
			_, err := ctx.Bot.Raw().UpdateBlocklist(context.Background(), target, events.BlocklistChangeActionUnblock, "")
			if err != nil {
				return ctx.Reply("❌ Erro: " + err.Error())
			}
			return ctx.Reply("✅ Usuário desbloqueado.")
		},
	})

	r.Register(&Command{
		Name: "join", Aliases: []string{"entrar"}, Category: "dono", Dono: true,
		Description: "Entra em um grupo via link de convite",
		Execute: func(ctx *Context) error {
			if ctx.Q == "" {
				return ctx.Reply("❗ Informe o link de convite.")
			}
			code := strings.TrimSpace(ctx.Q)
			code = strings.TrimPrefix(code, "https://chat.whatsapp.com/")
			code = strings.TrimPrefix(code, "http://chat.whatsapp.com/")
			if idx := strings.Index(code, "?"); idx != -1 {
				code = code[:idx]
			}
			jid, err := ctx.Bot.Raw().JoinGroupWithLink(context.Background(), code)
			if err != nil {
				return ctx.Reply("❌ Erro ao entrar: " + err.Error())
			}
			return ctx.Reply("✅ Entrei no grupo: `" + jid.String() + "`")
		},
	})

	r.Register(&Command{
		Name: "sair", Category: "dono", Dono: true, OnlyGroup: true,
		Description: "Faz o bot sair do grupo atual",
		Execute: func(ctx *Context) error {
			_ = ctx.Reply("👋 Saindo do grupo...")
			return ctx.Bot.Raw().LeaveGroup(context.Background(), ctx.From)
		},
	})

	r.Register(&Command{
		Name: "listgrupos", Category: "dono", Dono: true,
		Description: "Lista todos os grupos que o bot participa",
		Execute: func(ctx *Context) error {
			groups, err := ctx.Bot.Raw().GetJoinedGroups(context.Background())
			if err != nil {
				return ctx.Reply("❌ Erro: " + err.Error())
			}
			var sb strings.Builder
			sb.WriteString(fmt.Sprintf("📋 *Grupos (%d):*\n\n", len(groups)))
			for i, g := range groups {
				sb.WriteString(fmt.Sprintf("%d. *%s* (%d membros)\n`%s`\n", i+1, g.Name, len(g.Participants), g.JID.String()))
			}
			return ctx.Reply(sb.String())
		},
	})

	r.Register(&Command{
		Name: "logs", Category: "dono", Dono: true,
		Description: "Mostra os últimos logs do bot",
		Execute: func(ctx *Context) error {
			lines := logger.Recent(20)
			if len(lines) == 0 {
				return ctx.Reply("📭 Sem logs recentes.")
			}
			return ctx.Reply("📜 *Últimos Logs:*\n```\n" + strings.Join(lines, "\n") + "\n```")
		},
	})

	r.Register(&Command{
		Name: "setprefix", Category: "dono", Admin: true,
		Description: "Altera o prefixo no grupo atual (ou global se no PV)",
		Execute: func(ctx *Context) error {
			if ctx.Q == "" {
				return ctx.Reply("❗ Informe o novo prefixo.")
			}
			p := strings.TrimSpace(ctx.Args[0])
			if ctx.IsGroup {
				_ = ctx.DB.SetGroupPrefix(ctx.From.String(), p)
				return ctx.Reply(fmt.Sprintf("✅ Prefixo deste grupo alterado para *%s*", p))
			}
			ctx.Config.Prefix = p
			return ctx.Reply(fmt.Sprintf("✅ Prefixo global alterado para *%s*", p))
		},
	})

	r.Register(&Command{
		Name: "setbio", Category: "dono", Dono: true,
		Description: "Altera a bio/recado do bot",
		Execute: func(ctx *Context) error {
			if ctx.Q == "" {
				return ctx.Reply("❗ Informe a nova bio.")
			}
			txt := ctx.Q
			if err := ctx.Bot.Raw().SetStatusMessage(context.Background(), types.SetStatusInput{Text: &txt}); err != nil {
				return ctx.Reply("❌ Erro: " + err.Error())
			}
			return ctx.Reply("✅ Bio atualizada!")
		},
	})

	r.Register(&Command{
		Name: "setnome", Category: "dono", Dono: true,
		Description: "Altera o nome do bot em memória",
		Execute: func(ctx *Context) error {
			if ctx.Q == "" {
				return ctx.Reply("❗ Informe o novo nome.")
			}
			ctx.Config.NomeDoBot = ctx.Q
			return ctx.Reply("✅ Nome do bot atualizado para *" + ctx.Q + "*!")
		},
	})

	r.Register(&Command{
		Name: "status", Aliases: []string{"painel"}, Category: "dono", Dono: true,
		Description: "Mostra status do servidor e runtime Go",
		Execute: func(ctx *Context) error {
			var ms runtime.MemStats
			runtime.ReadMemStats(&ms)
			uptime := time.Since(startTime).Round(time.Second)
			groups, _ := ctx.Bot.Raw().GetJoinedGroups(context.Background())
			return ctx.Reply(fmt.Sprintf(
				"⚙️ *PAINEL %s (Go)*\n\n"+
					"⏱️ Uptime: *%s*\n"+
					"🧠 Memória Alloc: *%.2f MB*\n"+
					"⚡ Goroutines: *%d*\n"+
					"👥 Grupos: *%d*\n"+
					"🧩 Comandos: *%d*\n"+
					"🔧 Go: *%s*",
				ctx.Config.NomeDoBot,
				uptime,
				float64(ms.Alloc)/1024/1024,
				runtime.NumGoroutine(),
				len(groups),
				len(ctx.Registry.AllUnique()),
				runtime.Version(),
			))
		},
	})

	r.Register(&Command{
		Name: "reiniciar", Aliases: []string{"restart"}, Category: "dono", Dono: true,
		Description: "Reinicia o processo do bot",
		Execute: func(ctx *Context) error {
			_ = ctx.Reply("🔄 Reiniciando bot...")
			go func() {
				time.Sleep(1 * time.Second)
				ctx.Bot.Restart()
			}()
			return nil
		},
	})

	r.Register(&Command{
		Name: "darmoeda", Aliases: []string{"darcoins", "addmoeda", "addcoins", "givecoins"}, Category: "dono", Dono: true,
		Description: "Dá LunarCoins pra você ou pra alguém marcado (.darmoeda 1000 [@alguém])",
		NoCooldown:  true,
		Execute: func(ctx *Context) error {
			amount, idx, ok := parseGiveAmount(ctx)
			if !ok || amount <= 0 || amount > 1_000_000_000 {
				return ctx.Reply("❗ Use `.darmoeda <quantia> [@alguém]` — sem marcar, cai em você.")
			}
			target := resolveGiveTarget(ctx, idx)
			bal := ctx.DB.AddScopedCoins(ctx.ScopeID, target.String(), amount)
			nome, sim := ctx.Config.Moeda.Nome, ctx.Config.Moeda.Simbolo
			if target.User == ctx.PermSender.User {
				return ctx.Reply(fmt.Sprintf("🌙 *+%d %s* pra você.\n💳 Saldo: *%d %s*", amount, nome, bal, sim))
			}
			return ctx.Bot.SendText(ctx.From,
				fmt.Sprintf("🌙 *+%d %s* pro %s.\n💳 Saldo dele: *%d %s*", amount, nome, mentionTag(target), bal, sim),
				target.String())
		},
	})

	r.Register(&Command{
		Name: "darnivel", Aliases: []string{"setlevel", "darlvl", "setlvl"}, Category: "dono", Dono: true,
		Description: "Define o nível de alguém ou o seu (.darnivel 50 [@alguém])",
		NoCooldown:  true,
		Execute: func(ctx *Context) error {
			lvl, idx, ok := parseGiveAmount(ctx)
			if !ok || lvl < 1 || lvl > 50000000000 {
				return ctx.Reply("❗ Use `.darnivel <nível> [@alguém]` — de 1 a 50000000000.")
			}
			target := resolveGiveTarget(ctx, idx)
			ctx.DB.SetScopedLevel(ctx.ScopeID, target.String(), lvl)
			if target.User == ctx.PermSender.User {
				return ctx.Reply(fmt.Sprintf("⬆️ Você agora é *nível %d*.", lvl))
			}
			return ctx.Bot.SendText(ctx.From,
				fmt.Sprintf("⬆️ %s agora é *nível %d*.", mentionTag(target), lvl),
				target.String())
		},
	})
}

// resolveGiveTarget picks who receives an owner-granted value: the first
// mention, the quoted message author, an explicit phone number, or the sender.
// skipIdx is the Args slot already consumed as the value, so a bare numeric
// value is never mistaken for a phone JID.
func resolveGiveTarget(ctx *Context, skipIdx int) types.JID {
	if ci := getContextInfo(ctx.Message); ci != nil {
		if len(ci.MentionedJID) > 0 {
			if j, err := types.ParseJID(ci.MentionedJID[0]); err == nil {
				return j.ToNonAD()
			}
		}
		if ci.Participant != nil && *ci.Participant != "" {
			if j, err := types.ParseJID(*ci.Participant); err == nil {
				return j.ToNonAD()
			}
		}
	}
	for i, tok := range ctx.Args {
		if i == skipIdx {
			continue
		}
		// Phone numbers are long; granted values are consumed above via skipIdx.
		if d := cleanDigits(tok); len(d) >= 10 {
			return types.NewJID(d, types.DefaultUserServer)
		}
	}
	return ctx.PermSender
}

// parseGiveAmount returns the first numeric token, its index in Args (so the
// target resolver can skip it), and whether one was found. Values may be
// integer literals with thousands separators up to 15 digits.
func parseGiveAmount(ctx *Context) (int64, int, bool) {
	for i, tok := range ctx.Args {
		tok = strings.TrimSpace(tok)
		if tok == "" || strings.HasPrefix(tok, "@") {
			continue
		}
		tok = strings.ReplaceAll(tok, ".", "") // 1.000 -> 1000
		if len(tok) > 15 || !allDigits(tok) {
			continue
		}
		if v, err := strconv.ParseInt(tok, 10, 64); err == nil {
			return v, i, true
		}
	}
	return 0, -1, false
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
