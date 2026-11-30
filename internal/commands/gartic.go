package commands

import (
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"

	"go.mau.fi/whatsmeow/types"
)

type garticGame struct {
	GroupID    string
	Active     bool
	Players    map[string]string
	Order      []string
	Turn       int
	Round      int
	MaxRounds  int
	Drawer     string
	Word       string
	Category   string
	Points     map[string]int
	Guessed    map[string]bool
	Deadline   time.Time
	LastActive time.Time
}

const (
	garticRoundTime  = 150 * time.Second
	garticIdleExpire = 45 * time.Minute
	garticPointsHit  = 10
	garticPointsDraw = 5
)

var garticWords = map[string][]string{
	"animais": {"gato", "cachorro", "elefante", "girafa", "tartaruga", "golfinho", "macaco", "leão", "pinguim", "coruja"},
	"objetos": {"cadeira", "guarda-chuva", "relógio", "tesoura", "lâmpada", "mochila", "escova", "chave", "espelho", "telefone"},
	"comida":  {"pizza", "banana", "sorvete", "hambúrguer", "sushi", "bolo", "morango", "pipoca", "queijo", "melancia"},
	"lugares": {"praia", "escola", "hospital", "castelo", "floresta", "deserto", "montanha", "cidade", "fazenda", "parque"},
	"filmes":  {"tubarão", "dinossauro", "robô", "pirata", "foguete", "fantasma", "vampiro", "dragão", "alienígena", "super-herói"},
}

var (
	garticMu    sync.Mutex
	garticGames = make(map[string]*garticGame)
)

func normGuess(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	for _, r := range s {
		switch r {
		case 'á', 'à', 'â', 'ã', 'ä':
			r = 'a'
		case 'é', 'è', 'ê', 'ë':
			r = 'e'
		case 'í', 'ì', 'î', 'ï':
			r = 'i'
		case 'ó', 'ò', 'ô', 'õ', 'ö':
			r = 'o'
		case 'ú', 'ù', 'û', 'ü':
			r = 'u'
		case 'ç':
			r = 'c'
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func garticMatch(guess, word string) bool {
	return normGuess(guess) == normGuess(word)
}

func garticPickWord(used map[string]bool) (word, category string) {
	var cats []string
	for c := range garticWords {
		cats = append(cats, c)
	}
	// Deterministic-enough shuffle: try random picks until an unused word.
	for attempts := 0; attempts < 60; attempts++ {
		c := cats[randInt(0, len(cats)-1)]
		list := garticWords[c]
		w := list[randInt(0, len(list)-1)]
		if !used[w] {
			return w, c
		}
	}
	// Fallback: any word.
	c := cats[randInt(0, len(cats)-1)]
	list := garticWords[c]
	return list[randInt(0, len(list)-1)], c
}

func garticRooms() *garticGame {
	return &garticGame{
		Players: make(map[string]string),
		Points:  make(map[string]int),
		Guessed: make(map[string]bool),
	}
}

// garticStartRound advances to a new drawer and word. send delivers the secret
// word to the drawer in private; it may be nil when no sender is available.
func garticStartRound(g *garticGame, send func(jid, text string) error) string {
	g.Turn++
	if len(g.Order) == 0 {
		for jid := range g.Players {
			g.Order = append(g.Order, jid)
		}
	}
	if len(g.Order) == 0 {
		return "⚠️ Nenhum jogador na partida."
	}
	g.Drawer = g.Order[g.Turn%len(g.Order)]
	g.Round++
	g.Guessed = make(map[string]bool)
	word, cat := garticPickWord(map[string]bool{})
	g.Word = word
	g.Category = cat
	g.Deadline = time.Now().Add(garticRoundTime)
	g.LastActive = time.Now()

	name := g.Players[g.Drawer]
	if send != nil {
		_ = send(g.Drawer, fmt.Sprintf("🎨 *Sua vez no Gartic!*\nPalavra secreta: *%s*\nCategoria: %s\n\nDesenhe no papel/app, mande a foto no grupo e os outros tentam adivinhar. Não fale a palavra!", word, cat))
	}
	return fmt.Sprintf("🎨 *Rodada %d/%d* — quem desenha: *%s*\nCategoria: *%s* (%d letras).\nOs outros mandam o palpite aqui no grupo. Tempo: %d segundos.",
		g.Round, g.MaxRounds, name, cat, len([]rune(word)), int(garticRoundTime.Seconds()))
}

func garticScoreText(g *garticGame) string {
	if len(g.Points) == 0 {
		return "Nenhum ponto ainda."
	}
	var sb strings.Builder
	type entry struct {
		jid string
		pts int
	}
	var list []entry
	for jid, pts := range g.Points {
		list = append(list, entry{jid, pts})
	}
	for i := 0; i < len(list); i++ {
		for j := i + 1; j < len(list); j++ {
			if list[j].pts > list[i].pts {
				list[i], list[j] = list[j], list[i]
			}
		}
	}
	for _, e := range list {
		name := g.Players[e.jid]
		if name == "" {
			name = e.jid
		}
		sb.WriteString(fmt.Sprintf("• %s — %d pts\n", name, e.pts))
	}
	return sb.String()
}

// GarticGuessHandler is called by the bot handler for plain messages while a
// game is active. send delivers private messages (secret word).
func GarticGuessHandler(group, user, name, body string, send func(jid, text string) error) (string, bool) {
	garticMu.Lock()
	defer garticMu.Unlock()
	g := garticGames[group]
	if g == nil || !g.Active || g.Word == "" {
		return "", false
	}
	// Expire abandoned games.
	if time.Since(g.LastActive) > garticIdleExpire {
		delete(garticGames, group)
		return "", false
	}
	if _, ok := g.Players[user]; !ok {
		return "", false
	}
	if user == g.Drawer || g.Guessed[user] {
		return "", false
	}
	// Timed out: close the round before judging.
	if time.Now().After(g.Deadline) {
		old := g.Word
		next := garticStartRound(g, send)
		return fmt.Sprintf("⏰ Tempo esgotado! A palavra era *%s*.\n\n%s", old, next), true
	}
	if !garticMatch(body, g.Word) {
		return "", false
	}
	// Correct guess.
	g.Guessed[user] = true
	g.Points[user] += garticPointsHit
	g.Points[g.Drawer] += garticPointsDraw
	g.LastActive = time.Now()
	correct := fmt.Sprintf("✅ *%s* acertou! Era *%s*. +%d pts (desenhista +%d pts).",
		g.Players[user], g.Word, garticPointsHit, garticPointsDraw)
	if g.Round >= g.MaxRounds {
		ranking := garticScoreText(g)
		delete(garticGames, group)
		return correct + "\n\n🏁 *Fim de partida!*\n" + ranking + "\nUse *.gartic 1* e *.gartic entrar* para jogar de novo.", true
	}
	return correct + "\n\n" + garticStartRound(g, send), true
}

func garticSendFunc(ctx *Context) func(jid, text string) error {
	return func(jid, text string) error {
		j, err := types.ParseJID(jid)
		if err != nil {
			return err
		}
		return ctx.Bot.SendText(j, text)
	}
}

func garticJoin(g *garticGame, jid, name string) bool {
	if _, ok := g.Players[jid]; ok {
		return false
	}
	g.Players[jid] = name
	g.Order = append(g.Order, jid)
	return true
}

func garticLeave(g *garticGame, jid string) bool {
	if _, ok := g.Players[jid]; !ok {
		return false
	}
	delete(g.Players, jid)
	delete(g.Points, jid)
	var order []string
	for _, j := range g.Order {
		if j != jid {
			order = append(order, j)
		}
	}
	g.Order = order
	if g.Drawer == jid {
		g.Word = ""
	}
	return true
}

func registerGartic(r *Registry) {
	r.Register(&Command{
		Name: "gartic", Category: "jogos",
		Description: "Jogo de desenho e adivinhação no grupo",
		Usage:       ".gartic 1/0 | entrar | sair | iniciar | palavra | pular | pontos",
		Cooldown:    2,
		Execute: func(ctx *Context) error {
			if !ctx.IsGroup {
				return ctx.Reply("🔒 O Gartic só funciona em grupos.")
			}
			gid := ctx.From.String()
			sub := strings.ToLower(strings.TrimSpace(ctx.Q))
			garticMu.Lock()
			g := garticGames[gid]
			if g == nil {
				g = garticRooms()
				g.GroupID = gid
				garticGames[gid] = g
			}
			defer garticMu.Unlock()

			switch sub {
			case "1", "on", "ativar", "ligar":
				if !ctx.IsAdmin && !ctx.IsDono {
					return ctx.Reply("🔒 Apenas administradores podem ativar o Gartic.")
				}
				g.Active = true
				return ctx.Reply("🎨 *Gartic ativado!*\nEntrem com *" + ctx.Prefix + "gartic entrar*. Quando houver pelo menos 2 jogadores, um admin usa *" + ctx.Prefix + "gartic iniciar*.")
			case "0", "off", "desativar", "desligar":
				if !ctx.IsAdmin && !ctx.IsDono {
					return ctx.Reply("🔒 Apenas administradores podem desativar o Gartic.")
				}
				delete(garticGames, gid)
				return ctx.Reply("🛑 Gartic encerrado neste grupo.")
			case "entrar", "join", "participar":
				if !g.Active {
					return ctx.Reply("❗ O Gartic está desativado. Um admin ativa com *" + ctx.Prefix + "gartic 1*.")
				}
				if garticJoin(g, ctx.PermSender.String(), ctx.PushName) {
					return ctx.Reply(fmt.Sprintf("✅ *%s* entrou no Gartic! (%d jogadores)", ctx.PushName, len(g.Players)))
				}
				return ctx.Reply("Você já está na partida.")
			case "sair", "leave":
				if garticLeave(g, ctx.PermSender.String()) {
					return ctx.Reply(fmt.Sprintf("👋 *%s* saiu do Gartic.", ctx.PushName))
				}
				return ctx.Reply("Você não está na partida.")
			case "iniciar", "start":
				if !ctx.IsAdmin && !ctx.IsDono {
					return ctx.Reply("🔒 Apenas administradores podem iniciar a partida.")
				}
				if len(g.Players) < 2 {
					return ctx.Reply("❗ Precisa de pelo menos 2 jogadores. Usem *" + ctx.Prefix + "gartic entrar*.")
				}
				g.Round = 0
				g.Turn = -1
				g.Points = make(map[string]int)
				g.MaxRounds = len(g.Players) * 2
				if g.MaxRounds < 4 {
					g.MaxRounds = 4
				}
				return ctx.Reply("🏁 Partida iniciada!\n\n" + garticStartRound(g, garticSendFunc(ctx)))
			case "palavra", "word":
				if g.Word == "" {
					return ctx.Reply("❗ Nenhuma rodada ativa.")
				}
				if ctx.PermSender.String() != g.Drawer {
					return ctx.Reply("🔒 Só quem está desenhando pode ver a palavra.")
				}
				return ctx.Reply(fmt.Sprintf("🎨 Sua palavra: *%s* (categoria: %s)", g.Word, g.Category))
			case "pular", "skip":
				if !ctx.IsAdmin && !ctx.IsDono && ctx.PermSender.String() != g.Drawer {
					return ctx.Reply("🔒 Apenas admin ou o desenhista podem pular.")
				}
				if g.Word == "" {
					return ctx.Reply("❗ Nenhuma rodada ativa.")
				}
				old := g.Word
				return ctx.Reply(fmt.Sprintf("⏭️ Rodada pulada. A palavra era *%s*.\n\n%s", old, garticStartRound(g, garticSendFunc(ctx))))
			case "pontos", "placar", "ranking":
				return ctx.Reply("🏆 *Placar do Gartic*\n" + garticScoreText(g))
			case "ajuda", "help":
				return ctx.Reply("🎨 *Gartic*\n*" + ctx.Prefix + "gartic 1* — ativa (admin)\n*" + ctx.Prefix + "gartic entrar* — entra\n*" + ctx.Prefix + "gartic sair* — sai\n*" + ctx.Prefix + "gartic iniciar* — começa (admin, 2+ jogadores)\n*" + ctx.Prefix + "gartic palavra* — desenhista vê a palavra\n*" + ctx.Prefix + "gartic pular* — pula a rodada\n*" + ctx.Prefix + "gartic pontos* — placar\n\nQuem desenha manda a foto no grupo; os outros chutam por mensagem.")
			default:
				state := "desativado"
				if g.Active {
					state = "ativado"
				}
				extra := ""
				if g.Word != "" {
					extra = fmt.Sprintf("\nRodada %d/%d — desenhista: *%s* — categoria: *%s*", g.Round, g.MaxRounds, g.Players[g.Drawer], g.Category)
				}
				return ctx.Reply(fmt.Sprintf("🎨 *Gartic*: %s — %d jogadores.%s\n\nUse *%sgartic ajuda* para os comandos.", state, len(g.Players), extra, ctx.Prefix))
			}
		},
	})

	r.Register(&Command{
		Name: "garticrank", Aliases: []string{"garticranking"}, Category: "jogos",
		Description: "Ranking persistente do Gartic no grupo",
		OnlyGroup:   true,
		Execute: func(ctx *Context) error {
			top := ctx.DB.GarticTop(ctx.From.String(), 10)
			if len(top) == 0 {
				return ctx.Reply("📭 Ainda não há pontos de Gartic registrados neste grupo.")
			}
			var sb strings.Builder
			for i, s := range top {
				name := s.UserJID
				if j, err := types.ParseJID(s.UserJID); err == nil {
					name = "+" + j.User
				}
				sb.WriteString(fmt.Sprintf("%d. %s — %d pts (%d rodadas)\n", i+1, name, s.Points, s.Rounds))
			}
			return ctx.Reply("🏆 *Ranking do Gartic*\n" + sb.String())
		},
	})
}
