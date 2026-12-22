package commands

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"nyxbot-go/internal/httpx"
)

type velhaGame struct {
	Board   [9]string
	Player1 string
	Player2 string
	Turn    string
	IsBot   bool
}

var (
	gameMu      sync.Mutex
	adivinhaAns = make(map[string]int)
	mathAns     = make(map[string]int)
	anagramAns  = make(map[string]string)
	forcaState  = make(map[string]struct {
		Word    string
		Guessed map[rune]bool
		Errors  int
	})
	velhaGames = make(map[string]*velhaGame)
)

func fetchAIForcaWord(tema, avoid string) string {
	groqKey := strings.TrimSpace(os.Getenv("GROQ_API_KEY"))
	if groqKey == "" {
		return ""
	}
	prompt := fmt.Sprintf("Dê apenas 1 palavra simples (sem espaços, sem acentos, só letras A-Z, entre 4 e 12 letras) sobre o tema: %s. Não use a palavra %s. Responda SOMENTE a palavra.", tema, avoid)
	payload, _ := json.Marshal(map[string]any{
		"model": "llama-3.3-70b-versatile",
		"messages": []map[string]string{
			{"role": "user", "content": prompt},
		},
		"max_tokens":  16,
		"temperature": 0.9,
	})
	req, err := http.NewRequest("POST", "https://api.groq.com/openai/v1/chat/completions", bytes.NewReader(payload))
	if err != nil {
		return ""
	}
	req.Header.Set("Authorization", "Bearer "+groqKey)
	req.Header.Set("Content-Type", "application/json")
	client := httpx.Client(6 * time.Second)
	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || len(out.Choices) == 0 {
		return ""
	}
	w := strings.ToUpper(strings.TrimSpace(stripAccentsForca(out.Choices[0].Message.Content)))
	w = strings.Fields(w)[0]
	if len(w) < 4 || len(w) > 14 || w == avoid {
		return ""
	}
	for _, r := range w {
		if r < 'A' || r > 'Z' {
			return ""
		}
	}
	return w
}

func fetchJikanForcaWord(tema, avoid string) string {
	ep := "https://api.jikan.moe/v4/characters?q=" + url.QueryEscape(tema) + "&limit=15"
	var res struct {
		Data []struct {
			Name string `json:"name"`
		} `json:"data"`
	}
	if err := httpGetJSON(ep, &res); err != nil || len(res.Data) == 0 {
		return ""
	}
	var candidates []string
	for _, ch := range res.Data {
		for _, part := range strings.Fields(strings.ReplaceAll(ch.Name, ",", " ")) {
			w := strings.ToUpper(strings.TrimSpace(part))
			if len(w) < 4 || len(w) > 14 || w == avoid {
				continue
			}
			valid := true
			for _, r := range w {
				if r < 'A' || r > 'Z' {
					valid = false
					break
				}
			}
			if valid {
				candidates = append(candidates, w)
			}
		}
	}
	if len(candidates) == 0 {
		return ""
	}
	return candidates[randInt(0, len(candidates)-1)]
}

func stripAccentsForca(s string) string {
	r := strings.NewReplacer(
		"á", "a", "à", "a", "ã", "a", "â", "a", "Á", "A", "À", "A", "Ã", "A", "Â", "A",
		"é", "e", "ê", "e", "É", "E", "Ê", "E",
		"í", "i", "Í", "I",
		"ó", "o", "õ", "o", "ô", "o", "Ó", "O", "Õ", "O", "Ô", "O",
		"ú", "u", "ü", "u", "Ú", "U", "Ü", "U",
		"ç", "c", "Ç", "C",
	)
	return r.Replace(s)
}

func fetchWikiForcaWord(tema, avoid string) string {
	ep := "https://pt.wikipedia.org/w/api.php?action=query&list=search&srsearch=" + url.QueryEscape(tema) + "&format=json&srlimit=15"
	var res struct {
		Query struct {
			Search []struct {
				Title string `json:"title"`
			} `json:"search"`
		} `json:"query"`
	}
	if err := httpGetJSON(ep, &res); err != nil || len(res.Query.Search) == 0 {
		return ""
	}
	var candidates []string
	for _, s := range res.Query.Search {
		for _, part := range strings.Fields(s.Title) {
			w := strings.ToUpper(strings.TrimSpace(stripAccentsForca(part)))
			if len(w) < 4 || len(w) > 14 || w == avoid {
				continue
			}
			valid := true
			for _, r := range w {
				if r < 'A' || r > 'Z' {
					valid = false
					break
				}
			}
			if valid {
				candidates = append(candidates, w)
			}
		}
	}
	if len(candidates) == 0 {
		return ""
	}
	return candidates[randInt(0, len(candidates)-1)]
}

func registerJogos(r *Registry) {
	r.Register(&Command{
		Name: "dado", Category: "jogos", Description: "Rola um dado D6",
		Execute: func(ctx *Context) error {
			n := randInt(1, 6)
			cap := fmt.Sprintf("🎲 Você rolou: *%d*", n)
			img, err := renderGameCard("DADO D6", fmt.Sprintf("Resultado: %d", n), []string{"Lado sorteado de 1 a 6."}, colPurple)
			return sendCard(ctx, img, err, cap)
		},
	})

	r.Register(&Command{
		Name: "dado20", Aliases: []string{"d20"}, Category: "jogos", Description: "Rola um dado D20",
		Execute: func(ctx *Context) error {
			n := randInt(1, 20)
			extra := ""
			accent := colCyan
			if n == 20 {
				extra = " 🔥 *CRÍTICO!*"
				accent = colEmerald
			} else if n == 1 {
				extra = " 💀 *FALHA CRÍTICA!*"
				accent = colRose
			}
			cap := fmt.Sprintf("🎲 D20: *%d*%s", n, extra)
			img, err := renderGameCard("DADO D20", fmt.Sprintf("Resultado: %d", n), []string{strings.TrimSpace(extra)}, accent)
			return sendCard(ctx, img, err, cap)
		},
	})

	r.Register(&Command{
		Name: "moeda", Aliases: []string{"caracoroa"}, Category: "jogos", Description: "Joga cara ou coroa",
		Execute: func(ctx *Context) error {
			side := "Cara!"
			accent := colAmber
			if randInt(0, 1) == 1 {
				side = "Coroa!"
				accent = colCyan
			}
			img, err := renderGameCard("CARA OU COROA", side, []string{"Moeda lançada."}, accent)
			return sendCard(ctx, img, err, "🪙 *"+side+"*")
		},
	})

	r.Register(&Command{
		Name: "slot", Aliases: []string{"cassino"}, Category: "jogos", Description: "Caça-níquel com aposta",
		Execute: func(ctx *Context) error {
			bet := int64(20)
			if len(ctx.Args) > 0 {
				if v, err := strconv.ParseInt(ctx.Args[0], 10, 64); err == nil && v > 0 {
					bet = v
				}
			}
			u := ctx.DB.GetScopedUser(ctx.ScopeID, ctx.Sender.String())
			if u.Coins < bet {
				cap := fmt.Sprintf("❌ Saldo insuficiente! Você tem *%d*.", u.Coins)
				img, err := renderGameCard("CASSINO SLOT", "Saldo insuficiente", []string{fmt.Sprintf("Você tem %d %s (aposta mínima: %d).", u.Coins, ctx.Config.Moeda.Simbolo, bet)}, colRose)
				return sendCard(ctx, img, err, cap)
			}
			syms := []string{"🍒", "🍋", "🍇", "💎", "7️⃣", "🔔"}
			names := []string{"Cereja", "Limão", "Uva", "Diamante", "7", "Sino"}
			ia, ib, ic := randInt(0, 5), randInt(0, 5), randInt(0, 5)
			usedClover := false
			if ia != ib && ib != ic && ia != ic {
				if newInv, ok := consumeInventoryItem(u.Inventory, "Trevo"); ok {
					u.Inventory = newInv
					usedClover = true
					ia, ib, ic = randInt(0, 5), randInt(0, 5), randInt(0, 5)
				}
			}
			a, b, c := syms[ia], syms[ib], syms[ic]
			var delta int64
			var msg string
			accent := colRose
			if a == b && b == c {
				delta = bet * 4
				u.Wins++
				msg = fmt.Sprintf("🎰 *JACKPOT!* Ganhou *+%d %s*!", delta, ctx.Config.Moeda.Simbolo)
				accent = colEmerald
			} else if a == b || b == c || a == c {
				delta = bet
				u.Wins++
				msg = fmt.Sprintf("🎰 *Dupla!* Ganhou *+%d %s*!", delta, ctx.Config.Moeda.Simbolo)
				accent = colAmber
			} else {
				delta = -bet
				u.Losses++
				msg = fmt.Sprintf("🎰 *Perdeu!* -%d %s", bet, ctx.Config.Moeda.Simbolo)
			}
			if usedClover {
				msg = "🍀 *Trevo da Sorte usado!* " + msg
			}
			u.Coins += delta
			if u.Coins < 0 {
				u.Coins = 0
			}
			_ = ctx.DB.SaveScopedUser(ctx.ScopeID, u)
			cap := fmt.Sprintf("[ %s | %s | %s ]\n\n%s\n💰 Saldo: *%d*", a, b, c, msg, u.Coins)
			img, err := renderGameCard("CASSINO SLOT", fmt.Sprintf("[ %s | %s | %s ]", names[ia], names[ib], names[ic]), []string{msg, fmt.Sprintf("Saldo atual: %d %s", u.Coins, ctx.Config.Moeda.Simbolo)}, accent)
			return sendCard(ctx, img, err, cap)
		},
	})

	r.Register(&Command{
		Name: "adivinha", Category: "jogos", Description: "Adivinhe o número de 1 a 100",
		Execute: func(ctx *Context) error {
			chat := ctx.From.String()
			gameMu.Lock()
			target, exists := adivinhaAns[chat]
			if !exists {
				target = randInt(1, 100)
				adivinhaAns[chat] = target
			}
			gameMu.Unlock()

			if ctx.Q == "" {
				cap := "🔢 Jogo iniciado! Chute um número de *1 a 100* com `.adivinha <n>`"
				img, err := renderGameCard("ADIVINHA", "Chute de 1 a 100", []string{"Use .adivinha <numero> para tentar."}, colPurple)
				return sendCard(ctx, img, err, cap)
			}
			guess, err := strconv.Atoi(ctx.Args[0])
			if err != nil {
				return ctx.Reply("❗ Informe um número.")
			}
			if guess == target {
				gameMu.Lock()
				delete(adivinhaAns, chat)
				gameMu.Unlock()
				ctx.DB.AddScopedCoins(ctx.ScopeID, ctx.Sender.String(), 50)
				cap := fmt.Sprintf("🎉 *ACERTOU!* Era *%d*! Você ganhou *+50 %s*!", target, ctx.Config.Moeda.Simbolo)
				img, err := renderGameCard("ADIVINHA", fmt.Sprintf("Acertou! Era %d", target), []string{"Recompensa: +50 " + ctx.Config.Moeda.Simbolo}, colEmerald)
				return sendCard(ctx, img, err, cap)
			}
			if guess < target {
				img, err := renderGameCard("ADIVINHA", fmt.Sprintf("Chute: %d", guess), []string{"Dica: Mais ALTO!"}, colAmber)
				return sendCard(ctx, img, err, "⬆️ Mais alto!")
			}
			img, err := renderGameCard("ADIVINHA", fmt.Sprintf("Chute: %d", guess), []string{"Dica: Mais BAIXO!"}, colCyan)
			return sendCard(ctx, img, err, "⬇️ Mais baixo!")
		},
	})

	r.Register(&Command{
		Name: "mathquiz", Category: "jogos", Description: "Desafio rápido de matemática",
		Execute: func(ctx *Context) error {
			chat := ctx.From.String()
			gameMu.Lock()
			ans, ok := mathAns[chat]
			if !ok || ctx.Q == "" {
				a, b := randInt(10, 99), randInt(10, 99)
				mathAns[chat] = a + b
				gameMu.Unlock()
				cap := fmt.Sprintf("🧮 Quanto é *%d + %d*? Responda com `.mathquiz <resposta>`", a, b)
				img, err := renderGameCard("MATH QUIZ", fmt.Sprintf("Quanto é %d + %d ?", a, b), []string{"Responda com .mathquiz <resposta>"}, colCyan)
				return sendCard(ctx, img, err, cap)
			}
			gameMu.Unlock()
			guess, err := strconv.Atoi(ctx.Args[0])
			if err != nil {
				return ctx.Reply("❗ Informe um número.")
			}
			if guess == ans {
				gameMu.Lock()
				delete(mathAns, chat)
				gameMu.Unlock()
				ctx.DB.AddScopedCoins(ctx.ScopeID, ctx.Sender.String(), 30)
				cap := fmt.Sprintf("✅ Correto! *+30 %s*", ctx.Config.Moeda.Simbolo)
				img, err := renderGameCard("MATH QUIZ", fmt.Sprintf("Correto! Resposta: %d", ans), []string{"+30 " + ctx.Config.Moeda.Simbolo}, colEmerald)
				return sendCard(ctx, img, err, cap)
			}
			img, err := renderGameCard("MATH QUIZ", "Resposta errada!", []string{"Tente novamente com .mathquiz <numero>"}, colRose)
			return sendCard(ctx, img, err, "❌ Errado! Tente novamente.")
		},
	})

	r.Register(&Command{
		Name: "anagrama", Category: "jogos", Description: "Desembaralhe a palavra",
		Execute: func(ctx *Context) error {
			chat := ctx.From.String()
			words := []string{"WHATSAPP", "PROGRAMACAO", "GOLANG", "SERVIDOR", "TERMINAL", "ALGORITMO", "SEGURANCA"}
			gameMu.Lock()
			ans, ok := anagramAns[chat]
			if !ok || ctx.Q == "" {
				w := words[randInt(0, len(words)-1)]
				anagramAns[chat] = w
				runes := []rune(w)
				for i := len(runes) - 1; i > 0; i-- {
					j := randInt(0, i)
					runes[i], runes[j] = runes[j], runes[i]
				}
				gameMu.Unlock()
				scr := string(runes)
				cap := fmt.Sprintf("🔤 Desembaralhe: *%s*\nResponda com `.anagrama <palavra>`", scr)
				img, err := renderGameCard("ANAGRAMA", scr, []string{"Desembaralhe a palavra e responda com .anagrama <palavra>"}, colPurple)
				return sendCard(ctx, img, err, cap)
			}
			gameMu.Unlock()
			if strings.EqualFold(ctx.Q, ans) {
				gameMu.Lock()
				delete(anagramAns, chat)
				gameMu.Unlock()
				ctx.DB.AddScopedCoins(ctx.ScopeID, ctx.Sender.String(), 40)
				cap := fmt.Sprintf("🎉 Acertou! Era *%s* (+40 %s)", ans, ctx.Config.Moeda.Simbolo)
				img, err := renderGameCard("ANAGRAMA", "Acertou: "+ans, []string{"+40 " + ctx.Config.Moeda.Simbolo}, colEmerald)
				return sendCard(ctx, img, err, cap)
			}
			img, err := renderGameCard("ANAGRAMA", "Não é essa palavra!", []string{"Tente novamente."}, colRose)
			return sendCard(ctx, img, err, "❌ Não é essa palavra!")
		},
	})

	r.Register(&Command{
		Name: "forca", Category: "jogos", Description: "Jogo da forca (.forca [letra])",
		Execute: func(ctx *Context) error {
			chat := ctx.From.String()
			qLower := strings.ToLower(strings.TrimSpace(ctx.Q))
			if qLower == "sair" || qLower == "encerrar" || qLower == "parar" || qLower == "reset" || qLower == "terminar" {
				gameMu.Lock()
				delete(forcaState, chat)
				gameMu.Unlock()
				return ctx.Reply("🛑 Partida de Forca encerrada.")
			}
			if qLower == "dica" {
				gameMu.Lock()
				st, ok := forcaState[chat]
				gameMu.Unlock()
				if !ok {
					return ctx.Reply("❗ Nenhuma partida de Forca ativa.")
				}
				var missing []rune
				for _, ch := range st.Word {
					if !st.Guessed[ch] {
						missing = append(missing, ch)
					}
				}
				if len(missing) == 0 {
					return ctx.Reply("🎉 A palavra já está quase completa!")
				}
				hint := missing[randInt(0, len(missing)-1)]
				return ctx.Reply(fmt.Sprintf("💡 *Dica:* a palavra tem a letra *%c* (%d letras no total).", hint, len([]rune(st.Word))))
			}
			if qLower == "resposta" {
				gameMu.Lock()
				st, ok := forcaState[chat]
				delete(forcaState, chat)
				gameMu.Unlock()
				if !ok {
					return ctx.Reply("❗ Nenhuma partida de Forca ativa.")
				}
				_, used := forcaMaskAndUsed(st.Word, st.Guessed)
				img, err := renderForcaCard(st.Word, st.Errors, 6, used, "A palavra era: "+st.Word)
				return sendCard(ctx, img, err, fmt.Sprintf("🔤 A palavra secreta era: *%s*", st.Word))
			}
			forcaThemes := map[string][]string{
				"naruto":     {"NARUTO", "SASUKE", "SAKURA", "KAKASHI", "ITACHI", "MADARA", "HINATA", "GAARA", "JIRAIYA", "TSUNADE", "OROCHIMARU", "AKATSUKI", "KONOHA", "SHARINGAN", "RASENGAN"},
				"anime":      {"GOKU", "VEGETA", "LUFFY", "ZORO", "NARUTO", "SASUKE", "TANJIRO", "NEZUKO", "GOJO", "SUKUNA", "EREN", "MIKASA", "SAITAMA", "ICHIGO"},
				"one piece":  {"LUFFY", "ZORO", "NAMI", "USOPP", "SANJI", "CHOPPER", "ROBIN", "FRANKY", "BROOK", "JINBE", "SHANKS", "KAIDO", "ACE", "SABO"},
				"futebol":    {"FLAMENGO", "PALMEIRAS", "CORINTHIANS", "NEYMAR", "MESSI", "RONALDO", "GOLEIRO", "ATACANTE", "PENALTI", "ESCANTEIO", "LIBERTADORES", "BRASILEIRAO"},
				"animais":    {"ELEFANTE", "CACHORRO", "BORBOLETA", "LEAO", "TIGRE", "GIRAFA", "PINGUIM", "GOLFINHO", "TUBARAO", "CROCODILO", "MACACO", "AGUIA"},
				"jogos":      {"MINECRAFT", "FORTNITE", "VALORANT", "FREEFIRE", "ROBLOX", "POKEMON", "ZELDA", "MARIO", "GTA", "COUNTER", "LOL", "CLASH"},
				"filmes":     {"VINGADORES", "TITANIC", "AVATAR", "MATRIX", "BATMAN", "CORINGA", "INTERESTELAR", "GLADIADOR", "SHREK", "FROZEN"},
				"paises":     {"BRASIL", "JAPAO", "ARGENTINA", "PORTUGAL", "FRANCA", "ALEMANHA", "ITALIA", "ESPANHA", "CANADA", "MEXICO"},
				"comidas":    {"MORANGO", "CHOCOLATE", "PIZZARIA", "HAMBURGUER", "LASANHA", "FEIJOADA", "CHURRASCO", "BRIGADEIRO", "COXINHA", "PASTEL"},
				"cantor pop": {"ANITTA", "RIHANNA", "BEYONCE", "ADELE", "TAYLOR", "SHAKIRA", "MADONNA", "JUSTIN", "ARIANA", "WEEKND", "BRUNO", "KATY"},
				"pop":        {"ANITTA", "RIHANNA", "BEYONCE", "ADELE", "TAYLOR", "SHAKIRA", "MADONNA", "JUSTIN", "ARIANA", "WEEKND", "BRUNO", "KATY"},
			}
			words := []string{
				"ELEFANTE", "COMPUTADOR", "BRASIL", "INTERNET", "RELOGIO", "MONTANHA",
				"CACHORRO", "MORANGO", "CHOCOLATE", "FUTEBOL", "GUITARRA", "OCEANO",
				"DIAMANTE", "ASTRONAUTA", "BORBOLETA", "CARNAVAL", "UNIVERSO", "PIZZARIA",
			}
			isTheme := false
			customWord := ""
			if strings.HasPrefix(qLower, "tema ") {
				tKey := strings.TrimSpace(strings.TrimPrefix(qLower, "tema "))
				for _, prep := range []string{"de ", "do ", "da "} {
					tKey = strings.TrimSpace(strings.TrimPrefix(tKey, prep))
				}
				if list, exists := forcaThemes[tKey]; exists {
					words = list
				} else {
					customWord = fetchAIForcaWord(tKey, "")
					if customWord == "" {
						customWord = fetchJikanForcaWord(tKey, "")
					}
					if customWord == "" {
						customWord = fetchWikiForcaWord(tKey, "")
					}
				}
				isTheme = true
			} else if list, exists := forcaThemes[qLower]; exists {
				words = list
				isTheme = true
			}
			gameMu.Lock()
			defer gameMu.Unlock()
			st, ok := forcaState[chat]
			if !ok || ctx.Q == "" || isTheme {
				if customWord != "" {
					st.Word = customWord
				} else {
					var pool []string
					for _, w := range words {
						if w != st.Word {
							pool = append(pool, w)
						}
					}
					if len(pool) == 0 {
						pool = words
					}
					st.Word = pool[randInt(0, len(pool)-1)]
				}
				st.Guessed = make(map[rune]bool)
				st.Errors = 0
				forcaState[chat] = st
				mask, used := forcaMaskAndUsed(st.Word, st.Guessed)
				img, err := renderForcaCard(mask, st.Errors, 6, used, "Use .forca <letra> para jogar")
				return sendCard(ctx, img, err, "🪢 *Jogo da Forca iniciado!*\n"+renderForca(st.Word, st.Guessed, st.Errors))
			}
			ch := []rune(strings.ToUpper(ctx.Args[0]))[0]
			if !st.Guessed[ch] {
				st.Guessed[ch] = true
				if !strings.ContainsRune(st.Word, ch) {
					st.Errors++
				}
			}
			forcaState[chat] = st
			disp := renderForca(st.Word, st.Guessed, st.Errors)
			mask, used := forcaMaskAndUsed(st.Word, st.Guessed)
			if !strings.Contains(disp, "_") {
				delete(forcaState, chat)
				ctx.DB.AddScopedCoins(ctx.ScopeID, ctx.Sender.String(), 60)
				img, err := renderForcaCard(mask, st.Errors, 6, used, "VOCÊ VENCEU! +60 "+ctx.Config.Moeda.Simbolo)
				return sendCard(ctx, img, err, "🎉 *VOCÊ VENCEU!*\n"+disp+"\n+60 "+ctx.Config.Moeda.Simbolo)
			}
			if st.Errors >= 6 {
				w := st.Word
				delete(forcaState, chat)
				img, err := renderForcaCard(w, 6, 6, used, "ENFORCADO! Palavra: "+w)
				return sendCard(ctx, img, err, "💀 *ENFORCADO!* A palavra era: *"+w+"*")
			}
			img, err := renderForcaCard(mask, st.Errors, 6, used, "Continue: .forca <letra>")
			return sendCard(ctx, img, err, disp)
		},
	})

	r.Register(&Command{
		Name: "quiz", Category: "jogos", Description: "Pergunta de conhecimentos gerais",
		Execute: func(ctx *Context) error {
			qs := []struct{ q, a string }{
				{"Qual linguagem foi criada pelo Google em 2009?", "Go"},
				{"Qual o maior planeta do sistema solar?", "Júpiter"},
				{"Em que ano o homem pisou na Lua?", "1969"},
			}
			p := qs[randInt(0, len(qs)-1)]
			cap := fmt.Sprintf("❓ *QUIZ:* %s\n\n||Resposta: %s||", p.q, p.a)
			img, err := renderGameCard("QUIZ", "Conhecimentos Gerais", []string{p.q, "(Resposta oculta na legenda)"}, colAmber)
			return sendCard(ctx, img, err, cap)
		},
	})

	r.Register(&Command{
		Name: "memoria", Category: "jogos", Description: "Desafio rápido de memória",
		Execute: func(ctx *Context) error {
			seq := fmt.Sprintf("%d - %d - %d - %d", randInt(1, 9), randInt(1, 9), randInt(1, 9), randInt(1, 9))
			img, err := renderGameCard("MEMÓRIA", seq, []string{"Memorize esta sequência!"}, colPurple)
			return sendCard(ctx, img, err, "🧠 Memorize a sequência: *"+seq+"*")
		},
	})

	r.Register(&Command{
		Name: "rpgstat", Category: "jogos", Description: "Mostra atributos RPG do usuário",
		Execute: func(ctx *Context) error {
			u := ctx.DB.GetScopedUser(ctx.ScopeID, ctx.Sender.String())
			atk := 10 + u.Level*3
			def := 8 + u.Level*2
			hp := 100 + u.Level*20
			cap := fmt.Sprintf("⚔️ *FICHA RPG*\n❤️ HP: *%d*\n🗡️ ATK: *%d*\n🛡️ DEF: *%d*\n⭐ Nível: *%d*", hp, atk, def, u.Level)
			img, err := renderGameCard("FICHA RPG", fmt.Sprintf("Nível %d", u.Level), []string{
				fmt.Sprintf("HP: %d   |   ATK: %d   |   DEF: %d", hp, atk, def),
				fmt.Sprintf("Vitórias: %d   |   Derrotas: %d", u.Wins, u.Losses),
			}, colEmerald)
			return sendCard(ctx, img, err, cap)
		},
	})

	r.Register(&Command{
		Name: "velha", Category: "jogos", Description: "Jogo da velha (.velha @oponente, .velha @Lunar ou .velha 1-9)",
		Execute: func(ctx *Context) error {
			chat := ctx.From.String()
			senderStr := ctx.Bot.ResolvePN(ctx.Sender).ToNonAD().String()
			gameMu.Lock()
			defer gameMu.Unlock()
			g := velhaGames[chat]
			if g == nil || strings.EqualFold(ctx.Q, "novo") {
				target := resolveTarget(ctx)
				isBot := false
				if ctx.Bot != nil && ctx.Bot.Raw() != nil && ctx.Bot.Raw().Store.ID != nil && !target.IsEmpty() {
					botID := ctx.Bot.Raw().Store.ID.ToNonAD()
					botLID := ctx.Bot.Raw().Store.LID.ToNonAD()
					tPN := ctx.Bot.ResolvePN(target).ToNonAD()
					if tPN.User == botID.User || target.User == botID.User || (!botLID.IsEmpty() && (tPN.User == botLID.User || target.User == botLID.User)) {
						isBot = true
					}
				}
				if strings.EqualFold(ctx.Q, "bot") || strings.EqualFold(ctx.Q, "lunar") || (!ctx.IsGroup && target.IsEmpty()) {
					isBot = true
				}
				if !isBot && target.IsEmpty() {
					return ctx.Reply("❗ Marque alguém (ou a `@Lunar`) para jogar: `.velha @oponente`")
				}
				p2Str := "Lunar"
				if !isBot {
					p2Str = ctx.Bot.ResolvePN(target).ToNonAD().String()
				}
				g = &velhaGame{
					Board:   [9]string{"1", "2", "3", "4", "5", "6", "7", "8", "9"},
					Player1: senderStr,
					Player2: p2Str,
					Turn:    senderStr,
					IsBot:   isBot,
				}
				velhaGames[chat] = g
				status := "Vez do X! Responda 1-9 ou .velha <1-9>"
				if isBot {
					status = "Você (X) vs Lunar (O)! Jogue 1-9"
				}
				img, err := renderVelhaCard(g.Board, status, shortJID(g.Player1), shortJID(g.Player2))
				return sendCard(ctx, img, err, "⭕❌ *Jogo da Velha iniciado!*\n"+renderVelha(g))
			}
			if senderStr != g.Turn {
				return ctx.Reply("⏳ Não é sua vez!")
			}
			pos, err := strconv.Atoi(strings.TrimSpace(ctx.Q))
			if err != nil || pos < 1 || pos > 9 {
				return ctx.Reply("❗ Escolha uma posição de 1 a 9.")
			}
			idx := pos - 1
			if g.Board[idx] == "X" || g.Board[idx] == "O" {
				return ctx.Reply("❗ Posição já ocupada.")
			}
			mark := "X"
			if senderStr == g.Player2 {
				mark = "O"
			}
			g.Board[idx] = mark
			if checkVelhaWin(g.Board, mark) {
				board := renderVelha(g)
				bCopy := g.Board
				p1, p2 := shortJID(g.Player1), shortJID(g.Player2)
				delete(velhaGames, chat)
				ctx.DB.AddScopedCoins(ctx.ScopeID, senderStr, 50)
				img, err := renderVelhaCard(bCopy, fmt.Sprintf("VITÓRIA DE %s! (+50 %s)", mark, ctx.Config.Moeda.Simbolo), p1, p2)
				return sendCard(ctx, img, err, "🏆 *VITÓRIA!*\n"+board)
			}
			if checkVelhaDraw(g.Board) {
				board := renderVelha(g)
				bCopy := g.Board
				p1, p2 := shortJID(g.Player1), shortJID(g.Player2)
				delete(velhaGames, chat)
				img, err := renderVelhaCard(bCopy, "EMPATE! Deu velha!", p1, p2)
				return sendCard(ctx, img, err, "🤝 *EMPATE!* Deu velha!\n"+board)
			}

			if g.IsBot {
				botIdx := pickVelhaBotMove(g.Board)
				if botIdx >= 0 {
					g.Board[botIdx] = "O"
					if checkVelhaWin(g.Board, "O") {
						board := renderVelha(g)
						bCopy := g.Board
						p1, p2 := shortJID(g.Player1), shortJID(g.Player2)
						delete(velhaGames, chat)
						img, err := renderVelhaCard(bCopy, "LUNAR (O) VENCEU! Haha", p1, p2)
						return sendCard(ctx, img, err, fmt.Sprintf("😈 *Ganhei!* Joguei na posição *%d*.\n%s", botIdx+1, board))
					}
					if checkVelhaDraw(g.Board) {
						board := renderVelha(g)
						bCopy := g.Board
						p1, p2 := shortJID(g.Player1), shortJID(g.Player2)
						delete(velhaGames, chat)
						img, err := renderVelhaCard(bCopy, "EMPATE! Deu velha!", p1, p2)
						return sendCard(ctx, img, err, "🤝 *EMPATE!* Deu velha!\n"+board)
					}
				}
				img, err := renderVelhaCard(g.Board, fmt.Sprintf("Lunar jogou %d! Sua vez (X)", botIdx+1), shortJID(g.Player1), shortJID(g.Player2))
				return sendCard(ctx, img, err, fmt.Sprintf("🌙 Joguei *%d*! Sua vez:\n%s", botIdx+1, renderVelha(g)))
			}

			nextMark := "O"
			if g.Turn == g.Player1 {
				g.Turn = g.Player2
			} else {
				g.Turn = g.Player1
				nextMark = "X"
			}
			img, err := renderVelhaCard(g.Board, fmt.Sprintf("Vez do %s! Responda 1-9 ou .velha <1-9>", nextMark), shortJID(g.Player1), shortJID(g.Player2))
			return sendCard(ctx, img, err, renderVelha(g))
		},
	})

	r.Register(&Command{
		Name: "jokenpo", Aliases: []string{"ppt", "pedrapapeltesoura"}, Category: "jogos",
		Description: "Pedra, papel ou tesoura contra a Lunar (.jokenpo pedra)",
		Execute: func(ctx *Context) error {
			choice := strings.ToLower(strings.TrimSpace(ctx.Q))
			if choice != "pedra" && choice != "papel" && choice != "tesoura" {
				return ctx.Reply("❗ Escolha: `.jokenpo pedra`, `.jokenpo papel` ou `.jokenpo tesoura`")
			}
			opts := []string{"pedra", "papel", "tesoura"}
			botChoice := opts[randInt(0, 2)]
			result := "Empate!"
			accent := colAmber
			if choice == botChoice {
				result = "Empate! Ninguém ganhou."
			} else if (choice == "pedra" && botChoice == "tesoura") ||
				(choice == "papel" && botChoice == "pedra") ||
				(choice == "tesoura" && botChoice == "papel") {
				ctx.DB.AddScopedCoins(ctx.ScopeID, ctx.Sender.String(), 25)
				result = fmt.Sprintf("Você venceu! +25 %s", ctx.Config.Moeda.Simbolo)
				accent = colEmerald
			} else {
				result = "Lunar venceu!"
				accent = colRose
			}
			img, err := renderGameCard("JOKENPO", result, []string{
				fmt.Sprintf("Você: %s   vs   Lunar: %s", strings.ToUpper(choice), strings.ToUpper(botChoice)),
			}, accent)
			cap := fmt.Sprintf("✊✋✌️ *JOKENPÔ*\nVocê: *%s* | Lunar: *%s*\n🏆 %s", choice, botChoice, result)
			return sendCard(ctx, img, err, cap)
		},
	})
}

func HasVelhaTurn(chatID, senderJID string) bool {
	gameMu.Lock()
	defer gameMu.Unlock()
	g := velhaGames[chatID]
	return g != nil && g.Turn == senderJID
}

// HasActiveForca returns true if there is an active forca game in the given chat.
func HasActiveForca(chatID string) bool {
	gameMu.Lock()
	defer gameMu.Unlock()
	_, ok := forcaState[chatID]
	return ok
}

func pickVelhaBotMove(b [9]string) int {
	// 1. Win if possible
	for i := 0; i < 9; i++ {
		if b[i] != "X" && b[i] != "O" {
			orig := b[i]
			b[i] = "O"
			win := checkVelhaWin(b, "O")
			b[i] = orig
			if win {
				return i
			}
		}
	}
	// 2. Block player win
	for i := 0; i < 9; i++ {
		if b[i] != "X" && b[i] != "O" {
			orig := b[i]
			b[i] = "X"
			win := checkVelhaWin(b, "X")
			b[i] = orig
			if win {
				return i
			}
		}
	}
	// 3. Center, then corners, then edges
	for _, i := range []int{4, 0, 2, 6, 8, 1, 3, 5, 7} {
		if b[i] != "X" && b[i] != "O" {
			return i
		}
	}
	return -1
}

func shortJID(jid string) string {
	if i := strings.IndexByte(jid, '@'); i > 0 {
		return jid[:i]
	}
	return jid
}

func forcaMaskAndUsed(word string, guessed map[rune]bool) (string, string) {
	var sb strings.Builder
	for _, r := range word {
		if guessed[r] {
			sb.WriteRune(r)
		} else {
			sb.WriteRune('_')
		}
		sb.WriteRune(' ')
	}
	var letters []string
	for r := range guessed {
		letters = append(letters, string(r))
	}
	sort.Strings(letters)
	return strings.TrimSpace(sb.String()), strings.Join(letters, " ")
}

func checkVelhaDraw(b [9]string) bool {
	for _, v := range b {
		if v != "X" && v != "O" {
			return false
		}
	}
	return true
}

func renderForca(word string, guessed map[rune]bool, errs int) string {
	var sb strings.Builder
	for _, r := range word {
		if guessed[r] {
			sb.WriteRune(r)
		} else {
			sb.WriteRune('_')
		}
		sb.WriteRune(' ')
	}
	return fmt.Sprintf("`%s`\n❌ Erros: *%d/6*", strings.TrimSpace(sb.String()), errs)
}

func renderVelha(g *velhaGame) string {
	return fmt.Sprintf("`%s | %s | %s`\n`%s | %s | %s`\n`%s | %s | %s`",
		g.Board[0], g.Board[1], g.Board[2],
		g.Board[3], g.Board[4], g.Board[5],
		g.Board[6], g.Board[7], g.Board[8],
	)
}

func checkVelhaWin(b [9]string, m string) bool {
	wins := [8][3]int{{0, 1, 2}, {3, 4, 5}, {6, 7, 8}, {0, 3, 6}, {1, 4, 7}, {2, 5, 8}, {0, 4, 8}, {2, 4, 6}}
	for _, w := range wins {
		if b[w[0]] == m && b[w[1]] == m && b[w[2]] == m {
			return true
		}
	}
	return false
}
