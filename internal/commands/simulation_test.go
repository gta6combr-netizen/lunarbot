package commands

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"nyxbot-go/internal/config"
	"nyxbot-go/internal/db"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// This is an explicit, reviewed allowlist, not a runner for every registered
// handler. These handlers have no direct HTTP, subprocess, timer, or Raw
// whatsmeow side effect on the exercised paths. Any new entry needs a safety
// review as well as a test case below.
var safeSimulationAllowlist = map[string]struct{}{
	"ping": {}, "menu": {}, "meuid": {}, "quemdono": {}, "aluguel": {},
	"saldo": {}, "daily": {}, "level": {}, "rank": {}, "loja": {},
	"trabalhar": {}, "pagar": {}, "afk": {}, "autoreplyfaq": {}, "aistatus": {},
	"qrcode": {}, "calcular": {}, "base64": {}, "deb64": {}, "hex": {},
	"binario": {}, "frombinario": {}, "morse": {}, "ascii": {}, "maiuscula": {},
	"minuscula": {}, "invertertexto": {}, "contar": {}, "palindromo": {},
	"gerarsenha": {}, "uuid": {}, "gerarnome": {}, "useragent": {}, "lorem": {},
	"emoji": {}, "chance": {}, "conselho": {}, "fato": {}, "frase": {}, "piada": {},
	"data": {}, "idade": {}, "imc": {}, "agua": {}, "dicasono": {},
	"carreira": {}, "checklist": {}, "dicasreuniao": {}, "emailpro": {}, "meta": {},
	"motivacaotrabalho": {}, "produtividade": {}, "dicaestudo": {}, "resumo": {},
	"flashcard": {}, "juros": {}, "reserva": {}, "regra503020": {}, "botinfo": {},
	"criador": {}, "antiimg": {}, "protecoes": {}, "autoreply": {}, "bemvindo": {},
	"agendafechar": {}, "mute": {}, "unmute": {}, "mutetempo": {}, "warn": {},
	"listwarn": {}, "unwarn": {}, "listmutes": {},
}

var (
	errSimulationNotAllowlisted = errors.New("command is outside the safe simulation allowlist")
	errSimulationPermission     = errors.New("command denied by simulated permissions")
	errSimulationExternalCall   = errors.New("external service is disabled in simulation")
)

type blockedSimulationTransport struct{}

func (blockedSimulationTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errSimulationExternalCall
}

type simulatedAction struct {
	kind        string
	to          types.JID
	text        string
	mentions    []string
	payloadSize int
}

// simulationBot implements every BotAPI method. Outbound messaging and
// moderation methods only append to actions; Raw deliberately returns nil so
// an accidental direct whatsmeow call cannot reach the network.
type simulationBot struct {
	actions []simulatedAction
}

var _ BotAPI = (*simulationBot)(nil)

func (b *simulationBot) record(a simulatedAction) error {
	a.mentions = append([]string(nil), a.mentions...)
	b.actions = append(b.actions, a)
	return nil
}

func (b *simulationBot) Raw() *whatsmeow.Client { return nil }

func (b *simulationBot) ReplyText(_ *events.Message, text string) error {
	return b.record(simulatedAction{kind: "reply", text: text})
}

func (b *simulationBot) SendText(to types.JID, text string, mentions ...string) error {
	return b.record(simulatedAction{kind: "send_text", to: to, text: text, mentions: mentions})
}

func (b *simulationBot) React(_ *events.Message, emoji string) {
	_ = b.record(simulatedAction{kind: "react", text: emoji})
}

func (b *simulationBot) SendImage(to types.JID, data []byte, caption string, _ *events.Message, mentions ...string) error {
	return b.record(simulatedAction{kind: "send_image", to: to, text: caption, mentions: mentions, payloadSize: len(data)})
}

func (b *simulationBot) SendVideo(to types.JID, data []byte, caption string, _ bool, _ *events.Message, mentions ...string) error {
	return b.record(simulatedAction{kind: "send_video", to: to, text: caption, mentions: mentions, payloadSize: len(data)})
}

func (b *simulationBot) SendAudio(to types.JID, data []byte, _ bool, _ *events.Message) error {
	return b.record(simulatedAction{kind: "send_audio", to: to, payloadSize: len(data)})
}

func (b *simulationBot) SendAudioWithCard(to types.JID, data []byte, _ bool, title, body, _, _ string, thumb []byte, _ *events.Message) error {
	return b.record(simulatedAction{kind: "send_audio_card", to: to, text: title + "\n" + body, payloadSize: len(data) + len(thumb)})
}

func (b *simulationBot) SendSticker(to types.JID, data []byte, _ *events.Message) error {
	return b.record(simulatedAction{kind: "send_sticker", to: to, payloadSize: len(data)})
}

func (b *simulationBot) SendStickerWithAudio(to types.JID, webpData, audioData []byte, _ bool, _ *events.Message) error {
	return b.record(simulatedAction{kind: "send_sticker_audio", to: to, payloadSize: len(webpData) + len(audioData)})
}

func (b *simulationBot) SendDocument(to types.JID, data []byte, filename, mimetype, caption string, _ *events.Message) error {
	return b.record(simulatedAction{kind: "send_document", to: to, text: filename + " " + mimetype + " " + caption, payloadSize: len(data)})
}

func (b *simulationBot) SendInteractiveListMenu(to types.JID, imgData []byte, body, footer, buttonTitle string, _ []MenuListSection, _ *events.Message) error {
	return b.record(simulatedAction{kind: "send_interactive_menu", to: to, text: body + "\n" + footer + "\n" + buttonTitle, payloadSize: len(imgData)})
}

func (b *simulationBot) DeleteMessage(chat, sender types.JID, msgID types.MessageID) error {
	return b.record(simulatedAction{kind: "delete_message", to: chat, text: sender.String() + " " + fmt.Sprint(msgID)})
}

func (b *simulationBot) GetGroupInfo(context.Context, types.JID) (*types.GroupInfo, error) {
	return nil, errSimulationExternalCall
}

func (b *simulationBot) InvalidateGroupCache(jid types.JID) {
	_ = b.record(simulatedAction{kind: "invalidate_group_cache", to: jid})
}

func (b *simulationBot) RemoveGroupParticipant(chat, user types.JID) error {
	return b.record(simulatedAction{kind: "remove_group_participant", to: chat, text: user.String()})
}

func (b *simulationBot) ResolvePN(jid types.JID) types.JID { return jid.ToNonAD() }

func (b *simulationBot) SynthesizeVoice(string) ([]byte, error) {
	return nil, errSimulationExternalCall
}

func (b *simulationBot) AskGeminiWithMedia(string, []byte, string) (string, error) {
	return "", errSimulationExternalCall
}

func (b *simulationBot) Restart() {
	_ = b.record(simulatedAction{kind: "restart"})
}

func (b *simulationBot) visibleText() string {
	var out []string
	for _, a := range b.actions {
		switch a.kind {
		case "reply", "send_text", "send_image", "send_video", "send_audio_card", "send_document", "send_interactive_menu":
			if a.text != "" {
				out = append(out, a.text)
			}
		}
	}
	return strings.Join(out, "\n")
}

func (b *simulationBot) hasAction(kind string) bool {
	for _, a := range b.actions {
		if a.kind == kind {
			return true
		}
	}
	return false
}

func (b *simulationBot) hasVisibleOutput() bool {
	for _, a := range b.actions {
		switch a.kind {
		case "reply", "send_text", "send_image", "send_video", "send_audio", "send_audio_card", "send_sticker", "send_sticker_audio", "send_document", "send_interactive_menu":
			return true
		}
	}
	return false
}

type commandSimulation struct {
	registry *Registry
	database *db.DB
	rootDir  string
}

func newCommandSimulation(t *testing.T) *commandSimulation {
	t.Helper()
	// db.Open consults DATABASE_URL. Blank it explicitly so this harness can
	// only open SQLite under t.TempDir, even when CI has production credentials.
	t.Setenv("DATABASE_URL", "")
	// Commands using the shared HTTP helper fail closed instead of reaching
	// external services if a reviewed handler changes unexpectedly.
	previousHTTPClient := httpClient
	httpClient = &http.Client{Transport: blockedSimulationTransport{}}
	t.Cleanup(func() { httpClient = previousHTTPClient })

	database, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open isolated simulation database: %v", err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Errorf("close isolated simulation database: %v", err)
		}
	})

	registry := NewRegistry()
	RegisterAll(registry)
	return &commandSimulation{
		registry: registry,
		database: database,
		rootDir:  t.TempDir(),
	}
}

func (s *commandSimulation) newContext(index int, tc commandSimulationCase) (*Context, *simulationBot) {
	sender := types.NewJID(fmt.Sprintf("551199%06d", index+1), types.DefaultUserServer)
	from := sender
	if tc.isGroup {
		from = types.NewJID(fmt.Sprintf("120363000000000000-%d", index+1), types.GroupServer)
	}
	bot := &simulationBot{}
	cfg := &config.Config{
		Prefix:         ".",
		NomeDoBot:      "Lunar Bot (simulação)",
		NomeDoDono:     "Dono de teste",
		NumeroDoDono:   "5511888000000",
		CooldownPadrao: 0,
		Moeda: config.MoedaConfig{
			Nome:     "LunarCoins",
			Simbolo:  "🌙",
			DailyMin: 50,
			DailyMax: 50,
		},
		Niveis:  config.NiveisConfig{XpBase: 100, Multiplicador: 1.35},
		RootDir: s.rootDir,
	}
	ctx := &Context{
		Bot:        bot,
		DB:         s.database,
		Config:     cfg,
		Registry:   s.registry,
		From:       from,
		Sender:     sender,
		PermSender: sender,
		PushName:   "Usuário de teste",
		IsGroup:    tc.isGroup,
		IsAdmin:    tc.isAdmin,
		IsBotAdmin: tc.isBotAdmin,
		Prefix:     cfg.Prefix,
		CmdName:    tc.command,
		Args:       append([]string(nil), tc.args...),
		Q:          tc.query,
		Body:       strings.TrimSpace(cfg.Prefix + tc.command + " " + tc.query),
		ScopeID:    from.String(),
	}
	return ctx, bot
}

func (s *commandSimulation) execute(ctx *Context, lookup string) error {
	cmd := s.registry.Get(lookup)
	if cmd == nil {
		return fmt.Errorf("unknown command %q", lookup)
	}
	if _, ok := safeSimulationAllowlist[cmd.Name]; !ok {
		return fmt.Errorf("%w: %s", errSimulationNotAllowlisted, cmd.Name)
	}
	if ok, reason := s.registry.CanRun(cmd, ctx); !ok {
		return fmt.Errorf("%w: %s", errSimulationPermission, reason)
	}
	return cmd.Execute(ctx)
}

type commandSimulationCase struct {
	name       string
	command    string
	query      string
	args       []string
	isGroup    bool
	isAdmin    bool
	isBotAdmin bool
	wantText   string
	wantAction string
	prepare    func(*testing.T, *Context)
	verify     func(*testing.T, *Context, *simulationBot)
}

func TestSafeCommandSimulation(t *testing.T) {
	sim := newCommandSimulation(t)
	cases := []commandSimulationCase{
		{name: "ping", command: "ping", wantText: "Pong!"},
		{name: "menu through alias", command: "help", query: "completo", wantText: ".rank"},
		{name: "meuid", command: "meuid", wantText: "Seu ID"},
		{name: "quemdono", command: "quemdono", wantText: "Dono de teste"},
		{name: "aluguel status", command: "aluguel", isGroup: true, wantText: "Grupo não ativado"},
		{name: "saldo inicial", command: "saldo", wantText: "0 LunarCoins"},
		{
			name: "daily resgata e persiste no banco temporário", command: "daily", wantText: "resgatou *50",
			verify: func(t *testing.T, ctx *Context, _ *simulationBot) {
				if got := ctx.DB.GetScopedUser(ctx.ScopeID, ctx.Sender.String()).Coins; got != 50 {
					t.Fatalf("daily deixou saldo %d, esperado 50 na base temporária", got)
				}
			},
		},
		{name: "level inicial", command: "level", wantText: "Nível *1"},
		{name: "rank vazio", command: "rank", wantText: "Ranking vazio"},
		{
			name: "loja mostra cartão simulado", command: "loja", wantText: "LOJA LUNAR", wantAction: "send_image",
		},
		{
			name: "loja compra apenas na base temporária", command: "loja", query: "2", args: []string{"2"}, wantText: "Você comprou",
			prepare: func(t *testing.T, ctx *Context) {
				ctx.DB.AddScopedCoins(ctx.ScopeID, ctx.Sender.String(), 500)
			},
			verify: func(t *testing.T, ctx *Context, _ *simulationBot) {
				u := ctx.DB.GetScopedUser(ctx.ScopeID, ctx.Sender.String())
				if u.Coins != 200 || len(u.Inventory) != 1 || u.Inventory[0] != "🛡️ Escudo" {
					t.Fatalf("compra simulada inesperada: saldo=%d inventário=%v", u.Coins, u.Inventory)
				}
			},
		},
		{
			name: "trabalhar credita somente a base temporária", command: "trabalhar", wantText: "ganhou *+",
			verify: func(t *testing.T, ctx *Context, _ *simulationBot) {
				got := ctx.DB.GetScopedUser(ctx.ScopeID, ctx.Sender.String()).Coins
				if got < 30 || got > 95 {
					t.Fatalf("saldo de trabalho %d fora do intervalo 30..95", got)
				}
			},
		},
		{
			name: "pagar transfere no banco temporário", command: "pagar", args: []string{"@5511888777666", "25"}, wantText: "transferiu *25",
			prepare: func(t *testing.T, ctx *Context) {
				ctx.DB.AddScopedCoins(ctx.ScopeID, ctx.Sender.String(), 100)
			},
			verify: func(t *testing.T, ctx *Context, _ *simulationBot) {
				if got := ctx.DB.GetScopedUser(ctx.ScopeID, ctx.Sender.String()).Coins; got != 75 {
					t.Fatalf("saldo do pagador=%d, esperado 75", got)
				}
				recipient := types.NewJID("5511888777666", types.DefaultUserServer)
				if got := ctx.DB.GetScopedUser(ctx.ScopeID, recipient.String()).Coins; got != 25 {
					t.Fatalf("saldo do destinatário=%d, esperado 25", got)
				}
			},
		},
		{name: "afk persiste no banco temporário", command: "afk", query: "volto logo", wantText: "volto logo", verify: func(t *testing.T, ctx *Context, _ *simulationBot) {
			if got := ctx.DB.GetAFK(ctx.Sender.String()); got == nil || got.Reason != "volto logo" {
				t.Fatalf("AFK não persistido no banco temporário: %+v", got)
			}
		}},
		{name: "autoreply FAQ", command: "autoreplyfaq", wantText: "Autoreply FAQ"},
		{name: "status de IA sem credencial", command: "aistatus", wantText: "IA offline"},
		{name: "qrcode permanece em memória e envio mock", command: "qrcode", query: "https://example.invalid/test", wantText: "QR Code gerado", wantAction: "send_image"},
		{name: "calculadora", command: "calcular", query: "10 + 5", args: []string{"10", "+", "5"}, wantText: "Resultado: *15*"},
		{name: "calculadora bloqueia divisão por zero", command: "calc", query: "10 / 0", args: []string{"10", "/", "0"}, wantText: "Divisão por zero"},
		{name: "base64", command: "base64", query: "lunar", wantText: "bHVuYXI="},
		{name: "deb64", command: "deb64", query: "bHVuYXI=", wantText: "lunar"},
		{name: "hex", command: "hex", query: "lua", wantText: "6c7561"},
		{name: "binario", command: "binario", query: "A", wantText: "01000001"},
		{name: "frombinario", command: "frombinario", query: "01000001", wantText: "A"},
		{name: "morse", command: "morse", query: "SOS", wantText: "... --- ..."},
		{name: "ascii", command: "ascii", query: "A", wantText: "65"},
		{name: "maiuscula", command: "maiuscula", query: "Lunar Bot", wantText: "LUNAR BOT"},
		{name: "minuscula", command: "minuscula", query: "LUNAR BOT", wantText: "lunar bot"},
		{name: "invertertexto", command: "invertertexto", query: "lua", wantText: "aul"},
		{name: "contar", command: "contar", query: "lua bot", wantText: "Caracteres: *7* | Palavras: *2*"},
		{name: "palindromo", command: "palindromo", query: "arara", wantText: "É um palíndromo"},
		{name: "gerarsenha", command: "gerarsenha", args: []string{"16"}, wantText: "🔐 `", verify: func(t *testing.T, _ *Context, bot *simulationBot) {
			got := strings.TrimSuffix(strings.TrimPrefix(bot.visibleText(), "🔐 `"), "`")
			if len(got) != 16 {
				t.Fatalf("senha simulada tem %d bytes, esperado 16: %q", len(got), got)
			}
		}},
		{name: "uuid", command: "uuid", wantText: "🆔 `", verify: func(t *testing.T, _ *Context, bot *simulationBot) {
			got := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(bot.visibleText(), "🆔 `"), "`"))
			if len(got) != 36 || strings.Count(got, "-") != 4 {
				t.Fatalf("UUID inesperado: %q", got)
			}
		}},
		{name: "gerarnome", command: "gerarnome", wantText: "👤 *"},
		{name: "useragent", command: "useragent", wantText: "Mozilla/5.0"},
		{name: "lorem", command: "lorem", wantText: "Lorem ipsum"},
		{name: "emoji aleatório", command: "emoji", verify: func(t *testing.T, _ *Context, bot *simulationBot) {
			allowed := []string{"🔥", "💀", "🩸", "⚡", "👑", "🎰", "🚀", "💎", "🐍", "🐺"}
			got := strings.TrimSpace(bot.visibleText())
			for _, emoji := range allowed {
				if got == emoji {
					return
				}
			}
			t.Fatalf("emoji inesperado: %q", got)
		}},
		{name: "chance", command: "chance", query: "teste", wantText: "Chance de *teste*: *"},
		{name: "conselho", command: "conselho", wantText: "💡 "},
		{name: "fato", command: "fato", wantText: "🧠 "},
		{name: "frase", command: "frase", wantText: "✨ "},
		{name: "piada", command: "piada", wantText: "😂 "},
		{name: "data", command: "data", wantText: "🕒 "},
		{name: "idade", command: "idade", query: "2000", wantText: "Idade aproximada"},
		{name: "imc", command: "imc", args: []string{"70", "1.75"}, wantText: "22.86 (Peso normal)"},
		{name: "agua", command: "agua", query: "70", wantText: "2.45 litros/dia"},
		{name: "dicasono", command: "dicasono", wantText: "Evite telas"},
		{name: "carreira", command: "carreira", wantText: "portfólio público"},
		{name: "checklist", command: "checklist", wantText: "Prioridade máxima"},
		{name: "dicasreuniao", command: "dicasreuniao", wantText: "pauta, dono e próximo passo"},
		{name: "emailpro", command: "emailpro", wantText: "Assunto claro"},
		{name: "meta", command: "meta", wantText: "Específica"},
		{name: "motivacaotrabalho", command: "motivacaotrabalho", wantText: "Progresso diário"},
		{name: "produtividade", command: "produtividade", wantText: "90 minutos"},
		{name: "dicaestudo", command: "dicaestudo", wantText: "repetição espaçada"},
		{name: "resumo método Feynman", command: "resumo", wantText: "linguagem simples"},
		{name: "flashcard", command: "flashcard", wantText: "1 conceito por cartão"},
		{name: "juros", command: "juros", wantText: "M = C"},
		{name: "reserva", command: "reserva", wantText: "6 meses"},
		{name: "regra503020", command: "regra503020", wantText: "50% essenciais"},
		{name: "botinfo", command: "botinfo", wantText: "Lunar Bot Go"},
		{name: "criador", command: "criador", wantText: "Base original NyxBot V2"},
		{
			name: "antiimg altera somente o banco temporário", command: "antiimg", query: "1", isGroup: true, isAdmin: true,
			wantText: "Ativado", verify: func(t *testing.T, ctx *Context, _ *simulationBot) {
				if !ctx.DB.GetGroupFeature(ctx.From.String(), "antiimg") {
					t.Fatal("antiimg não foi gravado no banco temporário")
				}
			},
		},
		{name: "protecoes lista estado local", command: "protecoes", isGroup: true, isAdmin: true, wantText: "Proteções do grupo"},
		{
			name: "autoreply grava apenas no banco temporário", command: "autoreply", query: "add oi | Olá", args: []string{"add"}, isGroup: true, isAdmin: true,
			wantText: "Auto-resposta adicionada", verify: func(t *testing.T, ctx *Context, _ *simulationBot) {
				if got := ctx.DB.GetAutoreplies(ctx.From.String())["oi"]; got != "Olá" {
					t.Fatalf("auto-resposta gravada=%q, esperado Olá", got)
				}
			},
		},
		{
			name: "bemvindo altera somente o banco temporário", command: "bemvindo", query: "1", isGroup: true, isAdmin: true,
			wantText: "Boas-vindas ativadas", verify: func(t *testing.T, ctx *Context, _ *simulationBot) {
				if !ctx.DB.IsWelcomeEnabled(ctx.From.String()) {
					t.Fatal("boas-vindas não foram gravadas no banco temporário")
				}
			},
		},
		{
			name: "agendafechar salva configuração local sem agendar timer", command: "agendafechar", args: []string{"23:30"}, isGroup: true, isAdmin: true, isBotAdmin: true,
			wantText: "agendado para fechar às *23:30*", verify: func(t *testing.T, ctx *Context, _ *simulationBot) {
				closes := ctx.DB.GetScheduledCloses("23:30")
				if len(closes) != 1 || closes[0].GroupID != ctx.From.String() {
					t.Fatalf("fechamento agendado inesperado: %+v", closes)
				}
			},
		},
		{
			name: "mute grava estado local", command: "mute", args: []string{"@5511888999000"}, isGroup: true, isAdmin: true, isBotAdmin: true,
			wantText: "foi silenciado", verify: func(t *testing.T, ctx *Context, _ *simulationBot) {
				target := types.NewJID("5511888999000", types.DefaultUserServer)
				if !ctx.DB.IsMuted(ctx.From.String(), target.String()) {
					t.Fatal("mute não foi gravado no banco temporário")
				}
			},
		},
		{
			name: "mutetempo grava estado local", command: "mutetempo", args: []string{"@5511888999001", "15"}, isGroup: true, isAdmin: true, isBotAdmin: true,
			wantText: "por *15 min*", verify: func(t *testing.T, ctx *Context, _ *simulationBot) {
				target := types.NewJID("5511888999001", types.DefaultUserServer)
				if !ctx.DB.IsMuted(ctx.From.String(), target.String()) {
					t.Fatal("mute temporário não foi gravado no banco temporário")
				}
			},
		},
		{
			name: "unmute remove somente estado local", command: "unmute", args: []string{"@5511888999002"}, isGroup: true, isAdmin: true,
			wantText: "pode falar novamente", prepare: func(t *testing.T, ctx *Context) {
				target := types.NewJID("5511888999002", types.DefaultUserServer)
				if err := ctx.DB.SetMute(ctx.From.String(), target.String(), 0); err != nil {
					t.Fatalf("preparar mute: %v", err)
				}
			}, verify: func(t *testing.T, ctx *Context, _ *simulationBot) {
				target := types.NewJID("5511888999002", types.DefaultUserServer)
				if ctx.DB.IsMuted(ctx.From.String(), target.String()) {
					t.Fatal("unmute deixou o estado local ativo")
				}
			},
		},
		{
			name: "warn abaixo do limite não remove ninguém", command: "warn", args: []string{"@5511888999003"}, isGroup: true, isAdmin: true,
			wantText: "recebeu uma advertência (*1/3*)", verify: func(t *testing.T, ctx *Context, bot *simulationBot) {
				if bot.hasAction("remove_group_participant") {
					t.Fatal("advertência abaixo do limite não pode tentar remover participante")
				}
				target := types.NewJID("5511888999003", types.DefaultUserServer)
				if got := ctx.DB.ListWarns(ctx.From.String())[target.String()].Count; got != 1 {
					t.Fatalf("contagem de advertências=%d, esperado 1", got)
				}
			},
		},
		{
			name: "listwarn lê somente o banco temporário", command: "listwarn", isGroup: true, isAdmin: true,
			wantText: "Advertências do Grupo", prepare: func(t *testing.T, ctx *Context) {
				if got := ctx.DB.AddWarn(ctx.From.String(), "5511888999004@s.whatsapp.net", "teste"); got != 1 {
					t.Fatalf("preparar warn retornou %d, esperado 1", got)
				}
			},
		},
		{
			name: "unwarn remove somente registro local", command: "unwarn", args: []string{"@5511888999005"}, isGroup: true, isAdmin: true,
			wantText: "Advertência removida", prepare: func(t *testing.T, ctx *Context) {
				ctx.DB.AddWarn(ctx.From.String(), "5511888999005@s.whatsapp.net", "teste")
			}, verify: func(t *testing.T, ctx *Context, _ *simulationBot) {
				target := types.NewJID("5511888999005", types.DefaultUserServer)
				if got := ctx.DB.ListWarns(ctx.From.String())[target.String()].Count; got != 0 {
					t.Fatalf("advertências restantes=%d, esperado 0", got)
				}
			},
		},
		{
			name: "listmutes lê somente o banco temporário", command: "listmutes", isGroup: true, isAdmin: true,
			wantText: "Membros Silenciados", prepare: func(t *testing.T, ctx *Context) {
				target := types.NewJID("5511888999006", types.DefaultUserServer)
				if err := ctx.DB.SetMute(ctx.From.String(), target.String(), 0); err != nil {
					t.Fatalf("preparar mute: %v", err)
				}
			},
		},
	}

	covered := make(map[string]bool)
	for index, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cmd := sim.registry.Get(tc.command)
			if cmd == nil {
				t.Fatalf("comando %q não registrado", tc.command)
			}
			if _, ok := safeSimulationAllowlist[cmd.Name]; !ok {
				t.Fatalf("comando %q não foi aprovado para simulação segura", cmd.Name)
			}
			covered[cmd.Name] = true

			ctx, bot := sim.newContext(index, tc)
			if tc.prepare != nil {
				tc.prepare(t, ctx)
			}
			if err := sim.execute(ctx, tc.command); err != nil {
				t.Fatalf("simular .%s: %v", tc.command, err)
			}
			if !bot.hasVisibleOutput() {
				t.Fatalf(".%s não produziu saída simulada; ações: %+v", tc.command, bot.actions)
			}
			if tc.wantText != "" && !strings.Contains(bot.visibleText(), tc.wantText) {
				t.Fatalf("saída de .%s não contém %q: %q", tc.command, tc.wantText, bot.visibleText())
			}
			if tc.wantAction != "" && !bot.hasAction(tc.wantAction) {
				t.Fatalf(".%s não chamou o mock %q; ações: %+v", tc.command, tc.wantAction, bot.actions)
			}
			if tc.verify != nil {
				tc.verify(t, ctx, bot)
			}
		})
	}

	for name := range safeSimulationAllowlist {
		if !covered[name] {
			t.Errorf("comando allowlisted %q não tem cenário executável", name)
		}
	}
	for _, cmd := range sim.registry.AllUnique() {
		if cmd.Execute == nil {
			t.Errorf("comando registrado %q não tem handler", cmd.Name)
		}
	}

	var untested []string
	for _, cmd := range sim.registry.AllUnique() {
		if !covered[cmd.Name] {
			untested = append(untested, cmd.Name)
		}
	}
	t.Logf("SIMULATION SUMMARY: %d/%d handlers executados com mocks; %d não executados.", len(covered), len(sim.registry.AllUnique()), len(untested))
	t.Logf("Handlers não executados (fora da allowlist segura): %s", strings.Join(untested, ", "))
}

func TestCommandSimulationBlocksUnapprovedHandler(t *testing.T) {
	sim := newCommandSimulation(t)
	tc := commandSimulationCase{command: "bcgrupo"}
	ctx, bot := sim.newContext(0, tc)
	if err := sim.execute(ctx, "bcgrupo"); !errors.Is(err, errSimulationNotAllowlisted) {
		t.Fatalf("bcgrupo deveria ser bloqueado pela allowlist, erro=%v", err)
	}
	if len(bot.actions) != 0 {
		t.Fatalf("handler não aprovado gerou ações simuladas: %+v", bot.actions)
	}
	if bot.Raw() != nil {
		t.Fatal("Raw deve permanecer nil no modo de simulação")
	}
}

func TestCommandSimulationEnforcesPermissionsBeforeHandler(t *testing.T) {
	sim := newCommandSimulation(t)
	tc := commandSimulationCase{command: "antiimg", query: "1", isGroup: true}
	ctx, bot := sim.newContext(0, tc)
	if err := sim.execute(ctx, "antiimg"); !errors.Is(err, errSimulationPermission) {
		t.Fatalf("antiimg sem admin deveria ser bloqueado, erro=%v", err)
	}
	if len(bot.actions) != 0 {
		t.Fatalf("comando negado gerou ações: %+v", bot.actions)
	}
	if ctx.DB.GetGroupFeature(ctx.From.String(), "antiimg") {
		t.Fatal("comando negado alterou até mesmo o banco temporário")
	}
}

func TestCommandSimulationDailyCooldown(t *testing.T) {
	sim := newCommandSimulation(t)
	tc := commandSimulationCase{command: "daily"}
	ctx, bot := sim.newContext(0, tc)
	if err := sim.execute(ctx, "daily"); err != nil {
		t.Fatalf("primeiro daily: %v", err)
	}
	first := bot.visibleText()
	if !strings.Contains(first, "resgatou *50") {
		t.Fatalf("primeiro daily inesperado: %q", first)
	}
	bot.actions = nil
	if err := sim.execute(ctx, "daily"); err != nil {
		t.Fatalf("segundo daily: %v", err)
	}
	if got := bot.visibleText(); !strings.Contains(got, "já resgatou hoje") {
		t.Fatalf("daily repetido deveria ser limitado: %q", got)
	}
	if got := ctx.DB.GetScopedUser(ctx.ScopeID, ctx.Sender.String()).Coins; got != 50 {
		t.Fatalf("daily repetido alterou saldo para %d, esperado 50", got)
	}
}
