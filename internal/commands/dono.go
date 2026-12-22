package commands

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"nyxbot-go/internal/config"
	"nyxbot-go/internal/logger"
	"nyxbot-go/internal/safego"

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
			var mentions []string
			var sb strings.Builder
			sb.WriteString("👑 *Dono principal:* ")
			sb.WriteString(donoLine(ctx, ctx.Config.NumeroDoDono, &mentions))
			if len(list) == 0 {
				sb.WriteString("\n*Extras:* nenhum")
				return ctx.Bot.SendText(ctx.From, strings.TrimRight(sb.String(), "\n"), mentions...)
			}
			sb.WriteString("\n*Extras:*\n")
			for _, entry := range list {
				sb.WriteString("• " + donoLine(ctx, entry, &mentions) + "\n")
			}
			return ctx.Bot.SendText(ctx.From, strings.TrimRight(sb.String(), "\n"), mentions...)
		},
	})

	r.Register(&Command{
		Name: "fixids", Aliases: []string{"consolidarids", "unificarids"}, Category: "dono", Dono: true,
		Description: "Consolida identidades LID/PN duplicadas no ranking",
		Execute: func(ctx *Context) error {
			merged := 0
			if fixer, ok := ctx.Bot.(interface{ ConsolidateIdentities() int }); ok {
				merged = fixer.ConsolidateIdentities()
			}
			known := len(ctx.DB.IdentityPairs())
			return ctx.Reply(fmt.Sprintf("🔗 *Identidades consolidadas agora:* %d\n📇 *Pares LID/PN conhecidos:* %d\nOs duplicados do ranking já foram absorvidos na linha do número.", merged, known))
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
			target = ctx.Bot.ResolvePN(target)
			SetBotBlocked(target.User, true)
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
			target = ctx.Bot.ResolvePN(target)
			SetBotBlocked(target.User, false)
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
			logErr("Reply", ctx.Reply("👋 Saindo do grupo..."))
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
			logErr("Reply", ctx.Reply("🔄 Reiniciando bot..."))
			safego.Go(func() {
				time.Sleep(1 * time.Second)
				ctx.Bot.Restart()
			})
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
			target, bad := resolveGiveTarget(ctx, idx)
			if bad {
				return ctx.Reply("❗ Não achei essa pessoa — marque tocando no nome dela ou mande o número.")
			}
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
			target, bad := resolveGiveTarget(ctx, idx)
			if bad {
				return ctx.Reply("❗ Não achei essa pessoa — marque tocando no nome dela ou mande o número.")
			}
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

// resolveGiveTarget picks who receives an owner-granted value and reports
// whether the user aimed at someone the bot could not identify.
//
// Order matters: a structured mention wins, then an explicit phone number, then
// a textual "@Nome" matched against the group, then the quoted author of an
// actual reply. bad=true means the user clearly aimed at someone but nothing
// matched, so the command warns instead of silently applying to the sender.
func resolveGiveTarget(ctx *Context, skipIdx int) (types.JID, bool) {
	j, bad := resolveGiveTargetRaw(ctx, skipIdx)
	if bad || j.IsEmpty() {
		return j, bad
	}
	return canonicalTarget(ctx, j), false
}

func resolveGiveTargetRaw(ctx *Context, skipIdx int) (types.JID, bool) {
	ci := getContextInfo(ctx.Message)
	if ci != nil && len(ci.MentionedJID) > 0 {
		if j, err := types.ParseJID(ci.MentionedJID[0]); err == nil {
			return j.ToNonAD(), false
		}
	}

	atHint := false
	for i, tok := range ctx.Args {
		if i == skipIdx {
			continue
		}
		tok = strings.TrimSpace(tok)
		if strings.HasPrefix(tok, "@") {
			atHint = true
		}
		if d := cleanDigits(tok); len(d) >= 10 {
			return types.NewJID(d, types.DefaultUserServer), false
		}
	}

	if j := resolveNamedMention(ctx, skipIdx); !j.IsEmpty() {
		return j, false
	}

	// ContextInfo.Participant is the author of the context, which in groups is
	// usually the sender themselves. Only trust it for a genuine reply, and only
	// after the explicit hints above, so ".darnivel 200 @Alguém" never lands on
	// whoever the command replied to.
	if ci != nil && ci.QuotedMessage != nil && ci.Participant != nil && *ci.Participant != "" {
		if j, err := types.ParseJID(*ci.Participant); err == nil {
			return j.ToNonAD(), false
		}
	}

	if atHint {
		return types.EmptyJID, true
	}
	return ctx.PermSender, false
}

// resolveNamedMention maps a textual "@Nome" argument to a group participant by
// comparing it with push names from the WhatsApp contact store. Typed mentions
// and clients that send the display name instead of a JID end up here.
func resolveNamedMention(ctx *Context, skipIdx int) types.JID {
	if ctx.GroupInfo == nil || len(ctx.GroupInfo.Participants) == 0 {
		return types.EmptyJID
	}
	want := ""
	for i, tok := range ctx.Args {
		if i == skipIdx {
			continue
		}
		t := strings.TrimSpace(tok)
		if !strings.HasPrefix(t, "@") {
			continue
		}
		if len(cleanDigits(t)) >= 10 {
			return types.EmptyJID // already covered as an explicit phone number
		}
		want = normalizeName(strings.TrimPrefix(t, "@"))
		if want != "" {
			break
		}
	}
	if want == "" {
		return types.EmptyJID
	}

	var match types.JID
	hits := 0
	for _, p := range ctx.GroupInfo.Participants {
		names := []string{p.DisplayName}
		for _, j := range []types.JID{p.PhoneNumber, p.JID, p.LID} {
			names = append(names, contactNames(ctx, j)...)
		}
		for _, n := range names {
			if n != "" && normalizeName(n) == want {
				match = preferredJID(ctx, p.PhoneNumber, p.JID, p.LID)
				hits++
				break
			}
		}
	}
	if hits == 1 && !match.IsEmpty() {
		return match.ToNonAD()
	}
	return types.EmptyJID
}

// preferredJID prefers a real phone number, resolving a LID when only that is
// known, so economy rows stay under the phone identity the rest of the bot uses.
func preferredJID(ctx *Context, candidates ...types.JID) types.JID {
	for _, j := range candidates {
		if !j.IsEmpty() && j.Server != types.HiddenUserServer {
			return j
		}
	}
	if ctx.Bot != nil {
		if raw := ctx.Bot.Raw(); raw != nil && raw.Store != nil && raw.Store.LIDs != nil {
			for _, j := range candidates {
				if j.IsEmpty() {
					continue
				}
				if pn, err := raw.Store.LIDs.GetPNForLID(context.Background(), j); err == nil && !pn.IsEmpty() {
					return pn
				}
			}
		}
	}
	for _, j := range candidates {
		if !j.IsEmpty() {
			return j
		}
	}
	return types.EmptyJID
}

// parseDonoJID turns a raw stored JID/number into a usable JID.
// types.ParseJID never errors on a bare number — it treats the whole string as
// the server and leaves the user empty — so only an entry with a real "@server"
// and a user is trusted as-is; otherwise digits are extracted into a phone JID.
func parseDonoJID(ctx *Context, raw string) types.JID {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return types.EmptyJID
	}
	j, err := types.ParseJID(raw)
	if err == nil && !j.IsEmpty() && j.User != "" {
		j = j.ToNonAD()
		if j.Server != types.DefaultUserServer && ctx != nil && ctx.Bot != nil {
			if pn := ctx.Bot.ResolvePN(j); !pn.IsEmpty() && pn.Server != types.HiddenUserServer {
				j = pn.ToNonAD()
			}
		}
		return j
	}
	digits := cleanDigits(raw)
	if digits == "" {
		return types.EmptyJID
	}
	return types.NewJID(digits, types.DefaultUserServer)
}

// displayNameForJIDString parses a raw stored JID/number and renders it.
func displayNameForJIDString(ctx *Context, raw string) string {
	j := parseDonoJID(ctx, raw)
	if j.IsEmpty() {
		if strings.TrimSpace(raw) == "" {
			return ""
		}
		return strings.TrimSpace(raw)
	}
	return displayNameForJID(ctx, j)
}

// displayNameForJID turns a dono JID into a legible contact label. Raw JIDs
// ("55948...@s.whatsapp.net") and bare numbers look like emails to the chat,
// so the contact's push name / full name is shown whenever it is known.
func displayNameForJID(ctx *Context, j types.JID) string {
	if j.IsEmpty() {
		return ""
	}
	resolved := j.ToNonAD()
	if resolved.Server != types.DefaultUserServer && ctx != nil && ctx.Bot != nil {
		if pn := ctx.Bot.ResolvePN(resolved); !pn.IsEmpty() && pn.Server != types.HiddenUserServer {
			resolved = pn.ToNonAD()
		}
	}
	for _, name := range contactNames(ctx, resolved) {
		if name = strings.TrimSpace(name); name != "" {
			return name
		}
	}
	if resolved.Server == types.DefaultUserServer && resolved.User != "" {
		return "+" + resolved.User
	}
	return resolved.String()
}

// formatWhatsAppNumber renders a BR phone as WhatsApp does: "+55 (22) 9XXXX-XXXX"
// for mobiles (13-digit), "+55 (22) XXXX-XXXX" for landlines (12-digit). Anything
// else keeps the raw digits.
func formatWhatsAppNumber(digits string) string {
	if !strings.HasPrefix(digits, "55") {
		return "+" + digits
	}
	if len(digits) == 13 {
		rest := digits[4:]
		return fmt.Sprintf("+55 (%s) %s-%s", digits[2:4], rest[:5], rest[5:])
	}
	if len(digits) == 12 {
		rest := digits[4:]
		return fmt.Sprintf("+55 (%s) %s-%s", digits[2:4], rest[:4], rest[4:])
	}
	return "+" + digits
}

// groupParticipantFor returns the participant of the current group whose
// identity matches the dono JID (phone number, own JID or LID).
func groupParticipantFor(ctx *Context, j types.JID) *types.GroupParticipant {
	if ctx == nil || !ctx.IsGroup || ctx.GroupInfo == nil || j.IsEmpty() {
		return nil
	}
	for i := range ctx.GroupInfo.Participants {
		p := &ctx.GroupInfo.Participants[i]
		if p.JID.ToNonAD() == j || p.PhoneNumber.ToNonAD() == j {
			return p
		}
		if !p.LID.IsEmpty() && p.LID.ToNonAD() == j {
			return p
		}
	}
	return nil
}

// donoLine renders one .listdono row: the contact's name and, when the person
// is in the current group, a @mention tag (number stays hidden); otherwise the
// WhatsApp-style number. Empty entries keep the raw text rather than lying.
func donoLine(ctx *Context, raw string, mentions *[]string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "desconhecido"
	}
	j := parseDonoJID(ctx, raw)
	if j.IsEmpty() {
		return raw
	}
	name := ""
	for _, n := range contactNames(ctx, j) {
		if n = strings.TrimSpace(n); n != "" {
			name = n
			break
		}
	}
	if ctx != nil && ctx.IsGroup && ctx.GroupInfo != nil {
		if p := groupParticipantFor(ctx, j); p != nil {
			if name == "" {
				name = strings.TrimSpace(p.DisplayName)
			}
			tag := mentionTag(p.JID)
			if len(tag) > 1 && !slices.Contains(*mentions, p.JID.String()) {
				*mentions = append(*mentions, p.JID.String())
			}
			if name != "" {
				return name + " " + tag
			}
			return tag
		}
	}
	number := ""
	if j.Server == types.DefaultUserServer && j.User != "" {
		number = formatWhatsAppNumber(j.User)
	}
	if name == "" {
		if number != "" {
			return number
		}
		return j.String()
	}
	if number == "" {
		return name
	}
	return name + " " + number
}

func contactNames(ctx *Context, j types.JID) []string {
	if ctx.Bot == nil || j.IsEmpty() {
		return nil
	}
	raw := ctx.Bot.Raw()
	if raw == nil || raw.Store == nil || raw.Store.Contacts == nil {
		return nil
	}
	ci, err := raw.Store.Contacts.GetContact(context.Background(), j)
	if err != nil {
		return nil
	}
	return []string{ci.FullName, ci.PushName, ci.FirstName}
}

// normalizeName keeps only letters and digits, lowercased, so "Ryan Derson😍"
// and "@ryanderson" compare equal.
func normalizeName(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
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
