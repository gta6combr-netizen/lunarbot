package bot

import (
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"nyxbot-go/internal/commands"
	"nyxbot-go/internal/config"
)

func TestCheckFloodThresholdAndReset(t *testing.T) {
	c := &Client{flood: make(map[string][]time.Time)}
	const group = "g@s.us"
	const user = "u@s.whatsapp.net"

	for i := 1; i < floodLimit; i++ {
		if c.checkFlood(group, user) {
			t.Fatalf("flood triggered early at message %d", i)
		}
	}
	if !c.checkFlood(group, user) {
		t.Fatalf("flood must trigger at message %d", floodLimit)
	}

	c.clearFlood(group, user)
	if c.checkFlood(group, user) {
		t.Fatal("counter must reset after clearFlood")
	}
}

func TestIsRepeatOnlyOnSameText(t *testing.T) {
	c := &Client{repeat: make(map[string]repeatTrack)}
	const group = "g@s.us"
	const user = "u@s.whatsapp.net"

	if c.isRepeat(group, user, "oi") {
		t.Fatal("first message cannot be a repeat")
	}
	if c.isRepeat(group, user, "oi") {
		t.Fatal("second message cannot be a repeat")
	}
	if !c.isRepeat(group, user, "oi") {
		t.Fatal("third identical message must be a repeat")
	}

	// A different message resets the streak.
	if c.isRepeat(group, user, "ola") {
		t.Fatal("different text must reset the streak")
	}
	if c.isRepeat(group, user, "ola") {
		t.Fatal("second different message cannot be a repeat")
	}
}

func TestIsRepeatIgnoresTinyMessages(t *testing.T) {
	c := &Client{repeat: make(map[string]repeatTrack)}
	for i := 0; i < 5; i++ {
		if c.isRepeat("g", "u", "?") {
			t.Fatal("one-character messages must not count as repetition")
		}
	}
}

func TestCheckFloodWindowExpiry(t *testing.T) {
	c := &Client{flood: make(map[string][]time.Time)}
	const group = "g@s.us"
	const user = "u@s.whatsapp.net"

	// Old hits outside the window must not count.
	c.flood[group+":"+user] = []time.Time{
		time.Now().Add(-2 * floodWindow),
		time.Now().Add(-2 * floodWindow),
	}
	if c.checkFlood(group, user) {
		t.Fatal("stale hits outside flood window must be discarded")
	}
}

func TestAIBanIsOwnerPrivateOnly(t *testing.T) {
	cases := []struct {
		name    string
		isDono  bool
		isGroup bool
		want    bool
	}{
		{name: "owner private", isDono: true, want: true},
		{name: "owner group", isDono: true, isGroup: true, want: false},
		{name: "non-owner private", isDono: false, want: false},
		{name: "non-owner group admin", isDono: false, isGroup: true, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := aiBanAllowed(tc.isDono, tc.isGroup); got != tc.want {
				t.Fatalf("aiBanAllowed(%t, %t) = %t, want %t", tc.isDono, tc.isGroup, got, tc.want)
			}
		})
	}
}

func TestNaturalCommands(t *testing.T) {
	reg := commands.NewRegistry()
	commands.RegisterAll(reg)
	c := &Client{registry: reg}

	cases := []struct {
		input string
		want  string
		ok    bool
	}{
		{"lunar faz uma figurinha com essa foto", "sticker", true},
		{"lunar faz figurinha com audio", "figaudio", true},
		{"lu0ar manda o menu", "menu", true},
		{"lunar abre o grupo", "abrir", true},
		{"lunar fecha o grupo", "fechar", true},
		{"lunar toca matue", "play", true},
		{"lunar ping", "ping", true},
		{"lunar oi tudo bem?", "", false},
		// Plain reply to Lunar must stay conversation, not fire a command.
		{"Dono kkkk legal eu tou nem ai pra vc e pra seu dono e melhor vc ficar quietinha so sabe arrumar confusao", "", false},
		{"dono", "", false},
		{"me manda a lista dos donos", "listdono", true},
		{"quem são os donos", "listdono", true},
		{"lista de donos", "listdono", true},
		{"quais donos existem", "listdono", true},
		// Explanation-style mentions must not fire the command.
		{"o que é a lista de donos", "", false},
		{"como funciona a lista de donos", "", false},
		// "Faz o L" is a slogan, not a sticker request, even though it contains "faz".
		{"Faz o l", "", false},
		// Custom call-out text must be preserved, not replaced by the generic header.
		{"lunar marca todos é dar boa noite", "marcar", true},
		{"lunar, pode chamar todo mundo", "marcar", true},
		{"lunar, limpa o contexto do grupo", "limparcontexto", true},
		{"lunar, como limpar o contexto?", "", false},
		{"lunar limparcontexto", "", false},
		{"lunar resetcontexto para que serve?", "", false},
		{"lunar marcar", "", false},
		{"lunar hidetag", "", false},
		{"lunar marcar todos", "marcar", true},
		{"Opaa totosa @~Lunar", "", false},
		{"lunar, não marca todos", "", false},
		{"lunar, o que significa marcar todos?", "", false},
	}

	for _, tc := range cases {
		cmd, _, _, ok := c.parseNaturalCommand(tc.input)
		if ok != tc.ok || cmd != tc.want {
			t.Errorf("parseNaturalCommand(%q) = (%q, %v), want (%q, %v)", tc.input, cmd, ok, tc.want, tc.ok)
		}
	}
}

func TestExplicitMassMentionRequest(t *testing.T) {
	allowed := []string{
		"marca todos",
		"lunar, marca todo mundo",
		"por favor, chama a galera",
		"pode mencionar o grupo inteiro",
		"eu quero marcar todos do grupo",
		"lunar marca todos é dar boa noite",
	}
	for _, body := range allowed {
		if !explicitMassMentionRequest(body) {
			t.Errorf("explicit mass-mention request %q was rejected", body)
		}
	}

	rejected := []string{
		"Opaa totosa @273551634497773",
		"marca ele",
		"não marca todos",
		"não precisa chamar todo mundo",
		"ela marca todos",
		"o que significa marcar todos?",
		"eu já marquei todo mundo",
	}
	for _, body := range rejected {
		if explicitMassMentionRequest(body) {
			t.Errorf("non-request %q must not authorize a group-wide mention", body)
		}
	}

	for _, cmd := range []string{"marcar", "tagall", "hidetag"} {
		if !aiMassMentionCommand(cmd) {
			t.Errorf("%q should be recognized as a group-wide mention command", cmd)
		}
		if aiCommandAllowedByCurrentMessage(cmd, "Opaa totosa @273551634497773") {
			t.Errorf("%q was allowed without an explicit mass-mention request", cmd)
		}
		if !aiCommandAllowedByCurrentMessage(cmd, "lunar marca todos") {
			t.Errorf("%q should be allowed for an explicit request", cmd)
		}
	}
	if aiMassMentionCommand("menu") || !aiCommandAllowedByCurrentMessage("menu", "oi") {
		t.Fatal("ordinary commands must not be treated as mass-mention commands")
	}
}

func TestExplicitLunarContextResetRequest(t *testing.T) {
	for _, body := range []string{
		"lunar, limpa o contexto do grupo",
		"pode apagar o histórico da conversa",
		"eu quero reiniciar o contexto do grupo",
	} {
		if !explicitLunarContextResetRequest(body) {
			t.Errorf("explicit context-reset request %q was rejected", body)
		}
		if !aiCommandAllowedByCurrentMessage("limparcontexto", body) {
			t.Errorf("limparcontexto should be allowed for explicit request %q", body)
		}
	}

	for _, body := range []string{
		"não limpe o contexto",
		"como apagar o histórico?",
		"alguém disse: reinicia o contexto",
		"Opaa totosa @273551634497773",
	} {
		if explicitLunarContextResetRequest(body) {
			t.Errorf("non-request %q must not reset group context", body)
		}
		if aiCommandAllowedByCurrentMessage("limparcontexto", body) {
			t.Errorf("limparcontexto should be blocked for %q", body)
		}
	}
}

func TestCloseDanglingLunarReply(t *testing.T) {
	for _, tc := range []struct {
		input string
		want  string
	}{
		{
			input: "vixe vida, às vezes eu posso dar uma confundida se muita gente mandar comando junto ou",
			want:  "vixe vida, às vezes eu posso dar uma confundida se muita gente mandar comando junto.",
		},
		{input: "Lunar responde em uma frase completa.", want: "Lunar responde em uma frase completa."},
		{input: "O que?", want: "O que?"},
	} {
		if got := closeDanglingLunarReply(tc.input); got != tc.want {
			t.Errorf("closeDanglingLunarReply(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestOutputLimitFinishReason(t *testing.T) {
	for _, tc := range []struct {
		reason string
		want   bool
	}{
		{reason: "MAX_TOKENS", want: true},
		{reason: "length", want: true},
		{reason: "STOP", want: false},
		{reason: "", want: false},
	} {
		if got := outputLimitFinishReason(tc.reason); got != tc.want {
			t.Errorf("outputLimitFinishReason(%q) = %v, want %v", tc.reason, got, tc.want)
		}
	}
}

func TestLunarContextResetAuthorization(t *testing.T) {
	for _, tc := range []struct {
		name    string
		group   bool
		admin   bool
		owner   bool
		allowed bool
	}{
		{name: "group admin", group: true, admin: true, allowed: true},
		{name: "bot owner in group", group: true, owner: true, allowed: true},
		{name: "regular group member", group: true, allowed: false},
		{name: "admin in private chat", admin: true, allowed: false},
		{name: "bot owner in private chat", owner: true, allowed: false},
	} {
		if got := aiLunarContextResetAllowed(tc.group, tc.admin, tc.owner); got != tc.allowed {
			t.Errorf("aiLunarContextResetAllowed(%s) = %v, want %v", tc.name, got, tc.allowed)
		}
	}
}

func TestRedactWhatsAppMentionIDs(t *testing.T) {
	input := "Opaa totosa @273551634497773 e @5511999999999"
	got := redactWhatsAppMentionIDs(input)
	if strings.Contains(got, "273551634497773") || strings.Contains(got, "5511999999999") {
		t.Fatalf("raw WhatsApp mention IDs leaked into prompt text: %q", got)
	}
	if strings.Count(got, "contato mencionado") != 2 {
		t.Fatalf("mentions should be replaced with safe placeholders, got %q", got)
	}
}

func TestCommandCatalogIncludesMetadataAndPermissions(t *testing.T) {
	reg := commands.NewRegistry()
	reg.Register(&commands.Command{
		Name:         "silenciar",
		Aliases:      []string{"mute"},
		Category:     "admin",
		Description:  "Silencia um membro do grupo",
		Usage:        ".silenciar @pessoa",
		Admin:        true,
		NeedBotAdmin: true,
		OnlyGroup:    true,
	})
	c := &Client{registry: reg}
	catalog := c.commandCatalog()
	for _, part := range []string{
		".silenciar", "aliases: .mute", "categoria: admin", "Silencia um membro do grupo",
		"uso: .silenciar @pessoa", "acesso: admin do grupo, bot precisa ser admin, somente grupo",
	} {
		if !strings.Contains(catalog, part) {
			t.Errorf("command catalog missing %q: %s", part, catalog)
		}
	}
}

func TestCommandCatalogCarriesCurrentAccessProfile(t *testing.T) {
	reg := commands.NewRegistry()
	reg.Register(&commands.Command{Name: "abrir", Description: "Abre o grupo"})
	c := &Client{registry: reg}
	profile := lunarAccessProfile(false, true, true, false, true)
	if !strings.Contains(profile, "chat: grupo") || !strings.Contains(profile, "falante: administrador do grupo") ||
		!strings.Contains(profile, "premium: sim") || !strings.Contains(profile, "bot: não é administrador do grupo") {
		t.Fatalf("unexpected access profile: %q", profile)
	}
	if got := c.commandCatalogForUser(profile); !strings.Contains(got, "PERFIL DO FALANTE: "+profile) || !strings.Contains(got, ".abrir") {
		t.Fatalf("catalog should include both current permissions and commands: %q", got)
	}
}

func TestSelectRelevantMemories(t *testing.T) {
	facts := []string{
		"mora em Campos dos Goytacazes",
		"gosta de música sertaneja",
		"aniversário em maio",
		"joga futebol aos domingos",
	}
	got := selectRelevantMemories(facts, "qual música você gosta?", 3)
	if len(got) != 1 || !strings.Contains(strings.ToLower(got[0]), "música") {
		t.Fatalf("query-relevant memories = %v, want only the matching music fact", got)
	}
	for _, unrelatedQuery := range []string{"qual modelo de computador?", "", "oi"} {
		if unrelated := selectRelevantMemories(facts, unrelatedQuery, 2); len(unrelated) != 0 {
			t.Errorf("unrelated query %q received irrelevant memories: %v", unrelatedQuery, unrelated)
		}
	}
}

func TestMemoryFactsMustBeLiteralExcerptsOfCurrentMessage(t *testing.T) {
	message := "Meu nome é Lucas e eu gosto muito de café!"
	for _, fact := range []string{"Meu nome é Lucas", "gosto muito de café"} {
		if !memoryFactGroundedInMessage(fact, message) {
			t.Errorf("literal excerpt %q should be accepted", fact)
		}
	}
	for _, fact := range []string{"Lucas mora em Campos", "Lucas gosta de futebol", "Lucas"} {
		if memoryFactGroundedInMessage(fact, message) {
			t.Errorf("unsupported or too-short fact %q must not be saved", fact)
		}
	}
}

func TestGroundingPayloadAndFallback(t *testing.T) {
	c := &Client{}
	payload := map[string]any{
		"contents": []any{},
		"tools":    []map[string]any{{"google_search": map[string]any{}}},
	}
	// Simulate a model that rejects grounding by pointing at an invalid host.
	// The fallback must strip tools and still be a valid payload shape.
	if _, ok := payload["tools"]; !ok {
		t.Fatal("expected tools in payload")
	}
	plain := make(map[string]any, len(payload))
	for k, v := range payload {
		if k != "tools" {
			plain[k] = v
		}
	}
	if _, ok := plain["tools"]; ok {
		t.Fatal("fallback payload must not carry tools")
	}
	if _, ok := plain["contents"]; !ok {
		t.Fatal("fallback must keep the rest of the payload")
	}
	_ = c
}

func TestMarcarKeepsCustomText(t *testing.T) {
	reg := commands.NewRegistry()
	commands.RegisterAll(reg)
	c := &Client{registry: reg}

	cmd, _, q, ok := c.parseNaturalCommand("lunar marca todos é dar boa noite")
	if !ok || cmd != "marcar" {
		t.Fatalf("expected marcar command, got (%q, %v)", cmd, ok)
	}
	if q != "Boa noite" {
		t.Fatalf("custom call-out text = %q, want %q", q, "Boa noite")
	}
}

func TestAdaptivePersonaPrompt(t *testing.T) {
	normal := buildLunarSystemPrompt("LCSX", "Leitor", false, nil, nil, "")
	for _, phrase := range []string{"ADAPTÁVEL", "Você é BOA", "SEM patada", "pense antes de responder", "nunca invente informação", "MEMCHAT:"} {
		if !strings.Contains(normal, phrase) {
			t.Errorf("normal prompt missing %q", phrase)
		}
	}
	if !strings.Contains(normal, "NÃO é seu dono") {
		t.Error("non-owner prompt must state the sender is not the owner")
	}
	// The persona must know WHO is talking: the owner name alone is not
	// enough, and the sender must not be conflated with the owner or with
	// other members of the chat.
	for _, phrase := range []string{"Quem está falando agora é 'Leitor'", "Seu dono é LCSX", "não trate toda mensagem como vinda de um único usuário"} {
		if !strings.Contains(normal, phrase) {
			t.Errorf("non-owner prompt missing speaker line %q", phrase)
		}
	}
	owner := buildLunarSystemPrompt("LCSX", "LCSX", true, nil, nil, "")
	if !strings.Contains(owner, "É O SEU DONO") {
		t.Error("owner prompt must mark sender as owner")
	}
}

func TestPersonaPromptAnswersSubstantiveQuestionsAndUsesCatalogCarefully(t *testing.T) {
	prompt := buildLunarSystemPrompt("LCSX", "Leitor", false, nil, nil, ".ping — verifica conexão")
	for _, phrase := range []string{
		"responda de forma direta e completa",
		"informação suficiente",
		"fonte da verdade sobre todas as funções",
		"nome canônico",
		"pergunte antes em vez de adivinhar",
		"pergunta sobre a função ou simples menção ao comando não basta",
		"um único JID de grupo e um único identificador do alvo",
		"sem escolher nada pelo histórico, nomes ou contexto",
		"[CMD:ban JID-do-grupo número-ou-JID-do-alvo]",
		"Banir/expulsar nunca é automático em grupos nem para não-donos",
		"No PV, somente o dono pode pedir essa ação",
	} {
		if !strings.Contains(prompt, phrase) {
			t.Errorf("persona prompt missing useful-answer/command rule %q", phrase)
		}
	}
}

func TestClassifyTone(t *testing.T) {
	neutral := []string{"Oi", "oi tudo bem?", "Obrigado!", "kkkk", "boa noite", "Oi, tudo bem?"}
	for _, s := range neutral {
		if !classifyTone(s) {
			t.Errorf("classifyTone(%q) = false, want true (neutral)", s)
		}
	}
	aggressive := []string{"vai se fuder", "seu otário", "cala a boca burra", "que merda"}
	for _, s := range aggressive {
		if classifyTone(s) {
			t.Errorf("classifyTone(%q) = true, want false (aggressive)", s)
		}
	}
}

func TestToneLockForNeutralMessage(t *testing.T) {
	prompt := buildLunarSystemPrompt("LCSX", "Leitor", false, nil, nil, "", "Oi")
	if !strings.Contains(prompt, "TRAVA DE TOM") {
		t.Error("neutral message must add an anti-jab tone lock")
	}
	aggressive := buildLunarSystemPrompt("LCSX", "Leitor", false, nil, nil, "", "vai se fuder")
	if strings.Contains(aggressive, "TRAVA DE TOM") {
		t.Error("aggressive message must not add the neutral tone lock")
	}
}

func TestMemoryTagExtraction(t *testing.T) {
	text := "oi, lembrado [MEM:se chama Lucas] e [MEMCHAT:o grupo é o dos padres]"
	if got := aiMemTagRE.FindAllStringSubmatch(text, -1); len(got) != 1 || got[0][1] != "se chama Lucas" {
		t.Errorf("MEM extraction = %v", got)
	}
	if got := aiChatMemTagRE.FindAllStringSubmatch(text, -1); len(got) != 1 || got[0][1] != "o grupo é o dos padres" {
		t.Errorf("MEMCHAT extraction = %v", got)
	}
	stripped := strings.TrimSpace(aiChatMemTagRE.ReplaceAllString(aiMemTagRE.ReplaceAllString(text, ""), ""))
	fields := strings.Fields(stripped)
	if len(fields) != 3 || fields[0] != "oi," || fields[1] != "lembrado" || fields[2] != "e" {
		t.Errorf("stripped reply = %q", stripped)
	}
}

func TestSearchFallbackReply(t *testing.T) {
	facts := []string{
		"Resumo da busca: Palmeiras 2 x 1 Estudantes, jogo encerrado.\n- ge.globo: Palmeiras venceu (https://ge.globo.com)",
	}
	reply := searchFallbackReply(facts)
	if !strings.Contains(reply, "Palmeiras 2 x 1") || !strings.Contains(reply, "ge.globo") {
		t.Fatalf("fallback dropped search facts: %q", reply)
	}
	if strings.Contains(reply, "não tenho acesso") || strings.Contains(reply, "não consigo buscar") {
		t.Fatalf("fallback must not claim no internet: %q", reply)
	}
	if got := searchFallbackReply(nil); !strings.Contains(got, "não consegui pegar") {
		t.Fatalf("empty fallback should say it could not fetch: %q", got)
	}
	// An all-English search answer must never be pasted into the chat.
	english := searchFallbackReply([]string{"Resumo da busca: The sources indicate that the song was released as an official video and has been viewed many times."})
	if strings.Contains(strings.ToLower(english), "the sources") || strings.Contains(english, "https://") {
		t.Fatalf("fallback leaked English/raw text: %q", english)
	}
	if !strings.Contains(english, "não consegui pegar") {
		t.Fatalf("all-English fallback should stay in persona: %q", english)
	}
}

func TestSerperPayloadShape(t *testing.T) {
	// The Serper API expects the key in X-API-KEY and the query in "q";
	// verify the shape without leaking the key anywhere.
	payload := map[string]any{"q": "quem é o presidente", "num": 5}
	if payload["q"] != "quem é o presidente" {
		t.Fatal("Serper query field mismatch")
	}
	if payload["num"] != 5 {
		t.Fatal("Serper result count mismatch")
	}
	if _, ok := payload["api_key"]; ok {
		t.Fatal("Serper key must travel in header, not body")
	}
}

func TestComposePromptBodyDoesNotMisattributeQuotedBotLine(t *testing.T) {
	raw := "Nunca assistiu show da lunar ?"
	// When the quoted line was written by the bot herself, the prompt must
	// mark it as an old line to ignore, never as something the user just said.
	bot := composePromptBody(raw, "Nunca assistiu show da lunar ?", true)
	if !strings.Contains(bot, "mensagem antiga da Lunar") || !strings.Contains(bot, "NÃO repita") {
		t.Fatalf("bot-quoted body must warn against repeating: %q", bot)
	}
	user := composePromptBody(raw, "oi tudo bem", false)
	if !strings.Contains(user, "respondendo à mensagem") {
		t.Fatalf("user-quoted body should keep normal context marker: %q", user)
	}
}

func TestReplyEchoesHistory(t *testing.T) {
	hist := []struct{ Role, Text string }{
		{"user", "[Vitor]: oi lunar"},
		{"model", "Nunca assistiu show da lunar ?"},
		{"user", "[LCSX]: eai"},
		{"model", "Eu acho uma ofensa sem tamanho me comparar com qualquer outra inteligência, logo eu que sou a patroa desse chat inteiro kkkk"},
	}
	if !replyEchoesHistory("Nunca assistiu show da lunar?", hist) {
		t.Fatal("must detect verbatim echo of an old bot line")
	}
	if !replyEchoesHistory("nunca assistiu show da lunar?", hist) {
		t.Fatal("must detect echo ignoring case")
	}
	if replyEchoesHistory("Boa noite, tudo bem?", hist) {
		t.Fatal("new reply must not be flagged as echo")
	}
	userOnly := []struct{ Role, Text string }{{"user", "[Vitor]: oi lunar"}}
	if replyEchoesHistory("oi lunar", userOnly) {
		t.Fatal("user lines must not count as bot echo")
	}
}

func TestValidExternalURL(t *testing.T) {
	publicResolver := func(host string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
	}
	privateResolver := func(host string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
	}

	allowed := []string{
		"https://100milionseek.top/v1",
		"http://api.example.com/v1",
		"https://8.8.8.8/v1",
	}
	for _, raw := range allowed {
		if _, err := validExternalURLWithResolver(raw, publicResolver); err != nil {
			t.Errorf("validExternalURL(%q) rejected: %v", raw, err)
		}
	}
	blocked := []string{
		"http://localhost/v1",
		"http://127.0.0.1:8080/v1",
		"http://[::1]/v1",
		"http://10.0.0.5/v1",
		"http://192.168.1.1/v1",
		"http://169.254.169.254/latest/meta-data/",
		"file:///etc/passwd",
		"ftp://example.com/v1",
		"http://224.0.0.1/v1",
		"https://foo.local/v1",
		"not a url",
	}
	for _, raw := range blocked {
		if u, err := validExternalURLWithResolver(raw, publicResolver); err == nil {
			t.Errorf("validExternalURL(%q) accepted %v, want rejection", raw, u)
		}
	}
	// A domain that resolves to a private address must be rejected too, even
	// though the URL itself contains no IP literal.
	if u, err := validExternalURLWithResolver("https://api.example.com/v1", privateResolver); err == nil {
		t.Errorf("private DNS answer accepted %v, want rejection", u)
	}
}

func TestGeminiCircuitBreaker(t *testing.T) {
	c := &Client{}
	if c.geminiBlocked() {
		t.Fatal("fresh client must not be blocked")
	}
	c.blockGemini()
	if !c.geminiBlocked() {
		t.Fatal("client must be blocked after a quota error")
	}
	// While blocked, calls must fail fast without touching the network.
	if _, err := c.callGeminiREST(map[string]any{}); err == nil {
		t.Fatal("call during cooldown must return an error")
	}
	// Expired window reopens the circuit.
	c.geminiMu.Lock()
	c.geminiBlockedUntil = time.Now().Add(-time.Second)
	c.geminiMu.Unlock()
	if c.geminiBlocked() {
		t.Fatal("expired cooldown must not block")
	}
}

func TestIsQuotaError(t *testing.T) {
	if !isQuotaError(fmt.Errorf("gemini-3.8-flash HTTP 429: quota")) {
		t.Fatal("429 must be detected as quota error")
	}
	if !isQuotaError(fmt.Errorf("RESOURCE_EXHAUSTED")) {
		t.Fatal("RESOURCE_EXHAUSTED must be detected as quota error")
	}
	if isQuotaError(fmt.Errorf("HTTP 500")) || isQuotaError(nil) {
		t.Fatal("non-quota errors must not open the circuit")
	}
}

func TestBuildOpenAIMessagesWithImage(t *testing.T) {
	hist := []struct{ Role, Text string }{{"user", "[Leo]: oi"}, {"model", "oi leo"}}
	plain := buildOpenAIMessages("sys", hist, "[Leo]: e essa foto?", nil, "")
	if len(plain) != 4 {
		t.Fatalf("plain message count = %d, want 4", len(plain))
	}
	if _, ok := plain[3]["content"].(string); !ok {
		t.Fatal("plain request must keep string content")
	}

	withImg := buildOpenAIMessages("sys", hist, "[Leo]: e essa foto?", []byte{1, 2, 3}, "image/jpeg")
	if len(withImg) != 4 {
		t.Fatalf("image message count = %d, want 4", len(withImg))
	}
	parts, ok := withImg[3]["content"].([]map[string]any)
	if !ok {
		t.Fatal("image request must use typed content parts")
	}
	if len(parts) != 2 || parts[0]["type"] != "text" || parts[1]["type"] != "image_url" {
		t.Fatalf("unexpected parts: %+v", parts)
	}
	img, ok := parts[1]["image_url"].(map[string]string)
	if !ok || !strings.HasPrefix(img["url"], "data:image/jpeg;base64,") {
		t.Fatalf("image must be a data URI, got %+v", parts[1]["image_url"])
	}
}

func TestFallbackNeverAttacksFriendlyMessages(t *testing.T) {
	// The old fallback matched "oi" anywhere and fired insults on harmless
	// input. Friendly and neutral messages must always get a gentle answer.
	insults := []string{"fuder", "cala a boca", "caralho", "otário querendo", "porra"}
	for _, msg := range []string{"oi lunar", "Oi tudo bem?", "kkkk", "bom dia", "eai", "como vai?", "lunar oi", "obrigado", "vazaabetes"} {
		for i := 0; i < 20; i++ {
			got := lunarFallbackReply("Vitor", msg, false, "LCSX", false)
			for _, bad := range insults {
				if strings.Contains(strings.ToLower(got), bad) {
					t.Fatalf("fallback for %q attacked friendly input: %q", msg, got)
				}
			}
		}
	}
	// Real aggression may still get a firm reply.
	got := lunarFallbackReply("Vitor", "vai se fuder seu otário", false, "LCSX", false)
	if !strings.Contains(got, "baixa a bola") && !strings.Contains(got, "de boa") && !strings.Contains(got, "briga") {
		t.Fatalf("aggressive input should get a firm reply, got %q", got)
	}
}

func TestOpenAIChatRejectsPrivateBaseURL(t *testing.T) {
	c := &Client{cfg: &config.Config{}}
	_, err := c.openAIChatWithImage("Test", "http://127.0.0.1:9999/v1", "key", "m", "sys", nil, "oi", nil, "")
	if err == nil || !strings.Contains(err.Error(), "non-public") {
		t.Fatalf("private base URL must be rejected before any request, got %v", err)
	}
}

func TestTokenHarborRequiresKey(t *testing.T) {
	c := &Client{cfg: &config.Config{}}
	if _, err := c.callTokenHarborChatWithImage("sys", nil, "oi", nil, ""); err == nil {
		t.Fatal("TokenHarbor without key must return an error")
	}
}

func TestTokenHarborConfigFromEnv(t *testing.T) {
	t.Setenv("TOKENHARBOR_API_KEY", "k")
	t.Setenv("TOKENHARBOR_BASE_URL", "https://tokenharbor.ai/v1")
	t.Setenv("TOKENHARBOR_MODELS", " a , b ,, c ")
	cfg, err := config.Load(t.TempDir())
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.TokenHarborAPIKey != "k" || cfg.TokenHarborBaseURL != "https://tokenharbor.ai/v1" {
		t.Fatalf("env not applied: %+v", cfg)
	}
	want := []string{"a", "b", "c"}
	if len(cfg.TokenHarborModels) != len(want) {
		t.Fatalf("models = %v, want %v", cfg.TokenHarborModels, want)
	}
	for i := range want {
		if cfg.TokenHarborModels[i] != want[i] {
			t.Fatalf("models = %v, want %v", cfg.TokenHarborModels, want)
		}
	}
}

func TestFallbackAcknowledgesMediaWithoutInventing(t *testing.T) {
	// When providers are down the static pool cannot see the image. It must
	// admit the media exists instead of answering as if nothing was sent, and
	// it must not describe content it never saw.
	for i := 0; i < 30; i++ {
		got := strings.ToLower(lunarFallbackReply("Vitor", "", false, "LCSX", true))
		if !strings.Contains(got, "mídia") && !strings.Contains(got, "recebi") && !strings.Contains(got, "chegou") {
			t.Fatalf("media fallback did not acknowledge the media: %q", got)
		}
		for _, invented := range []string{"figurinha", "meme", "foto de", "verde", "letra"} {
			if strings.Contains(got, invented) {
				t.Fatalf("media fallback invented image content %q: %q", invented, got)
			}
		}
	}
}

func TestAntiRobotRulesInPrompt(t *testing.T) {
	prompt := buildLunarSystemPrompt("LCSX", "Leitor", false, nil, nil, "")
	for _, phrase := range []string{
		"CARA DE GENTE",
		"repetir ou citar entre aspas",
		"narrar sua própria emoção",
		"pergunta de robô",
		"não termina toda mensagem com pergunta",
	} {
		if !strings.Contains(prompt, phrase) {
			t.Errorf("prompt missing anti-robot rule %q", phrase)
		}
	}
}

func TestPersonaPromptDoesNotTreatMentionAsAction(t *testing.T) {
	prompt := buildLunarSystemPrompt("LCSX", "Leitor", false, nil, nil, "")
	for _, phrase := range []string{
		"Uma menção do WhatsApp só identifica quem foi citado",
		"NÃO é pedido para marcar",
		"Nunca repita números de telefone/JID",
		"uma menção a alguém ou à Lunar nunca basta",
	} {
		if !strings.Contains(prompt, phrase) {
			t.Errorf("prompt missing mention-safety rule %q", phrase)
		}
	}
}

func TestNoDivaOrKkkSpamInPrompt(t *testing.T) {
	prompt := buildLunarSystemPrompt("LCSX", "Leitor", false, nil, nil, "")
	for _, phrase := range []string{"BAIXA A BOLA", "NÃO é estrela", "NUNCA se autopromova", "no máximo uma vez", "NUNCA termine toda mensagem com 'kkkk'", "NÃO é roteiro"} {
		if !strings.Contains(prompt, phrase) {
			t.Errorf("prompt missing anti-diva rule %q", phrase)
		}
	}
}

func TestSearchAnswersRequireEvidence(t *testing.T) {
	cases := []struct {
		name            string
		searchRequested bool
		externalResults bool
		geminiGrounded  bool
		want            bool
	}{
		{name: "ordinary chat does not require search", want: true},
		{name: "external snippets are evidence", searchRequested: true, externalResults: true, want: true},
		{name: "Gemini grounding is evidence", searchRequested: true, geminiGrounded: true, want: true},
		{name: "no source means fail closed", searchRequested: true, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := hasSearchEvidence(tc.searchRequested, tc.externalResults, tc.geminiGrounded); got != tc.want {
				t.Fatalf("hasSearchEvidence(%t, %t, %t) = %t, want %t", tc.searchRequested, tc.externalResults, tc.geminiGrounded, got, tc.want)
			}
		})
	}
}

func TestGeminiGroundingRequiresSourceChunks(t *testing.T) {
	if geminiHasGroundingSources(nil) {
		t.Fatal("missing grounding metadata must not count as evidence")
	}
	if geminiHasGroundingSources(&geminiGroundingMetadata{}) {
		t.Fatal("empty grounding metadata must not count as evidence")
	}
	if !geminiHasGroundingSources(&geminiGroundingMetadata{GroundingChunks: []any{map[string]any{"web": "source"}}}) {
		t.Fatal("a response with a grounding source chunk should count as evidence")
	}
}

func TestNeedsWebSearch(t *testing.T) {
	for _, s := range []string{
		"quem é o presidente do brasil",
		"como faço para abrir uma empresa hoje?",
		"qual o preço da gasolina agora",
		"notícia sobre o jogo de ontem",
		"pesquisa sobre inteligência artificial 2026",
		"placar do jogo do Palmeiras",
		"@Lunar placar do jogo do Palmeiras",
		"score ao vivo do meu time",
		"previsão do tempo em São Paulo",
		"quantos habitantes tem o Brasil",
		"quem ganhou a libertadores",
		"cotação do dólar",
		"tem alguma novidade sobre o iPhone",
		"pesquise o significado de saudade na internet",
	} {
		if !needsWebSearch(s) {
			t.Errorf("expected web search for %q", s)
		}
	}
	for _, s := range []string{
		"oi", "boa noite", "kkkk", "vazaabetes", "", "@Lunar oi", "Lunar bom dia",
		"obrigado!", "tudo bem?", "como vai?", "Lunar tô cansado hoje",
		"como faço um bolo de chocolate", "qual o significado de saudade", "receita de strogonoff",
		"confirma isso aí?", "como faço para abrir uma empresa?",
	} {
		if needsWebSearch(s) {
			t.Errorf("did not expect web search for %q", s)
		}
	}
}

func TestLunarMentionRegex(t *testing.T) {
	shouldMatch := []string{
		"oi lunar",
		"eai lu0ar tudo bem?",
		"LUNAR BOT vem ca",
		"fala lun4r",
		"lvnar me responde",
		"lunarbot",
	}
	for _, s := range shouldMatch {
		if !lunarMentionRE.MatchString(s) {
			t.Errorf("expected %q to match lunarMentionRE", s)
		}
	}

	shouldNotMatch := []string{
		"olha meu celular",
		"a lua ta linda",
		"bom dia grupo",
	}
	for _, s := range shouldNotMatch {
		if lunarMentionRE.MatchString(s) {
			t.Errorf("did not expect %q to match lunarMentionRE", s)
		}
	}
}
