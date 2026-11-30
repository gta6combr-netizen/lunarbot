package commands

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// akinatorQuestion is a boolean trait used to split the candidate list.
type akinatorQuestion struct {
	Text string
	Tag  string
}

// akinatorChar is a character the game can guess. Tags are the traits the
// questions test; a missing tag means "no".
type akinatorChar struct {
	Name string
	Tags map[string]bool
}

func aki(name string, tags ...string) akinatorChar {
	m := make(map[string]bool, len(tags))
	for _, t := range tags {
		m[t] = true
	}
	return akinatorChar{Name: name, Tags: m}
}

var akinatorChars = []akinatorChar{
	aki("Naruto Uzumaki", "anime", "protagonista", "jovem", "loiro", "poder", "superforca", "militar"),
	aki("Son Goku", "anime", "protagonista", "poder", "superforca", "voa"),
	aki("Monkey D. Luffy", "anime", "protagonista", "jovem", "poder", "superforca"),
	aki("Ichigo Kurosaki", "anime", "protagonista", "jovem", "espada", "poder", "ruivo"),
	aki("Light Yagami", "anime", "vilao", "jovem", "poder", "moreno"),
	aki("Levi Ackerman", "anime", "espada", "militar", "moreno"),
	aki("Eren Yeager", "anime", "protagonista", "jovem", "poder", "militar", "moreno"),
	aki("Mikasa Ackerman", "anime", "feminino", "jovem", "espada", "militar", "moreno"),
	aki("Satoru Gojo", "anime", "poder", "militar", "branco", "mascara", "superforca"),
	aki("Ryomen Sukuna", "anime", "vilao", "poder", "superforca"),
	aki("Tanjiro Kamado", "anime", "protagonista", "jovem", "espada", "poder", "cicatriz", "ruivo"),
	aki("Nezuko Kamado", "anime", "feminino", "jovem", "poder", "animal"),
	aki("Roronoa Zoro", "anime", "espada", "superforca"),
	aki("Sanji", "anime", "loiro", "superforca"),
	aki("Sakura Haruno", "anime", "feminino", "jovem", "poder"),
	aki("Sasuke Uchiha", "anime", "jovem", "espada", "poder", "moreno"),
	aki("Saitama", "anime", "protagonista", "careca", "superforca", "heroi"),
	aki("Guts", "anime", "espada", "militar", "cicatriz", "moreno"),
	aki("Edward Elric", "anime", "protagonista", "jovem", "loiro", "poder"),
	aki("L Lawliet", "anime", "jovem", "moreno"),
	aki("Pikachu", "anime", "animal", "poder", "jovem"),
	aki("Mario", "jogo", "protagonista", "heroi"),
	aki("Link", "jogo", "protagonista", "espada", "loiro", "medieval", "heroi"),
	aki("Princesa Zelda", "jogo", "feminino", "realeza", "loiro", "medieval", "poder"),
	aki("Kratos", "jogo", "protagonista", "careca", "superforca", "militar"),
	aki("Geralt de Rivia", "jogo", "espada", "branco", "poder", "medieval"),
	aki("Batman", "quadrinhos", "heroi", "mascara", "capa", "medieval_falso"),
	aki("Superman", "quadrinhos", "heroi", "capa", "poder", "voa", "superforca", "moreno"),
	aki("Homem-Aranha", "quadrinhos", "heroi", "mascara", "jovem", "poder", "superforca"),
	aki("Darth Vader", "filme", "vilao", "mascara", "capa", "espada", "poder"),
	aki("Harry Potter", "filme", "jovem", "poder", "cicatriz", "moreno"),
	aki("Hermione Granger", "filme", "feminino", "jovem", "poder", "moreno"),
}

var akinatorQuestions = []akinatorQuestion{
	{"É de anime ou mangá?", "anime"},
	{"É o vilão da história?", "vilao"},
	{"Usa espada?", "espada"},
	{"Tem cabelo loiro?", "loiro"},
	{"Tem cabelo vermelho?", "ruivo"},
	{"Tem cabelo branco ou grisalho?", "branco"},
	{"É careca?", "careca"},
	{"Tem poderes sobrenaturais?", "poder"},
	{"É mais forte que um humano normal?", "superforca"},
	{"Consegue voar?", "voa"},
	{"É de videogame?", "jogo"},
	{"É de quadrinhos (Marvel/DC)?", "quadrinhos"},
	{"É de filme ou livro?", "filme"},
	{"É um animal?", "animal"},
	{"É mulher?", "feminino"},
	{"É criança ou adolescente?", "jovem"},
	{"É da realeza?", "realeza"},
	{"Faz parte de uma organização militar?", "militar"},
	{"Usa máscara ou algo cobrindo o rosto?", "mascara"},
	{"Usa capa?", "capa"},
	{"Tem cicatriz no rosto ou no corpo?", "cicatriz"},
	{"Vive em um mundo medieval ou de fantasia?", "medieval"},
	{"É o protagonista da história?", "protagonista"},
	{"É considerado um herói?", "heroi"},
}

type akinatorSession struct {
	Key        string
	Candidates []int
	Asked      map[int]bool
	Guesses    int
	Pending    int // index in Candidates being guessed, -1 when none
	Deadline   time.Time
	LastPrompt string
}

const akinatorTTL = 12 * time.Minute

var (
	akiMu       sync.Mutex
	akiSessions = make(map[string]*akinatorSession)
)

func akiKey(group, user string) string { return group + "|" + user }

func akiCleanupLocked(now time.Time) {
	for k, s := range akiSessions {
		if now.After(s.Deadline) {
			delete(akiSessions, k)
		}
	}
}

func akiCreate(group, user string) *akinatorSession {
	s := &akinatorSession{
		Key:        akiKey(group, user),
		Candidates: make([]int, len(akinatorChars)),
		Asked:      make(map[int]bool),
		Pending:    -1,
		Deadline:   time.Now().Add(akinatorTTL),
	}
	for i := range akinatorChars {
		s.Candidates[i] = i
	}
	return s
}

func akiAbs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// akiNextQuestion picks the question with the most even split among the
// remaining candidates. It returns an empty string when no question is useful.
func akiNextQuestion(s *akinatorSession) int {
	best, bestScore := -1, 1<<30
	for qi, q := range akinatorQuestions {
		if s.Asked[qi] {
			continue
		}
		yes, no := 0, 0
		for _, ci := range s.Candidates {
			if akinatorChars[ci].Tags[q.Tag] {
				yes++
			} else {
				no++
			}
		}
		if yes == 0 || no == 0 {
			continue
		}
		score := akiAbs(yes - no)
		if score < bestScore {
			bestScore, best = score, qi
		}
	}
	return best
}

type akiStep struct {
	Text     string // message to send
	Finished bool
}

// akiPrompt produces the next question or guess for the session.
func akiPrompt(s *akinatorSession) akiStep {
	// A guess is pending: expect yes/no about it.
	if s.Pending >= 0 && s.Pending < len(s.Candidates) {
		return akiStep{Text: fmt.Sprintf("🤔 Você pensou em *%s*? (sim/não)", akinatorChars[s.Candidates[s.Pending]].Name)}
	}
	if len(s.Candidates) == 0 {
		return akiStep{Text: "😅 Desisto! Não consegui adivinhar. Use *" + ".resetaki* para começar de novo.", Finished: true}
	}
	if len(s.Candidates) == 1 {
		s.Pending = 0
		return akiStep{Text: fmt.Sprintf("🤔 Você pensou em *%s*? (sim/não)", akinatorChars[s.Candidates[0]].Name)}
	}
	qi := akiNextQuestion(s)
	if qi == -1 {
		// No useful question left: guess the first candidate.
		s.Pending = 0
		return akiStep{Text: fmt.Sprintf("🤔 Só me resta uma aposta: *%s*? (sim/não)", akinatorChars[s.Candidates[0]].Name)}
	}
	s.Asked[qi] = true
	return akiStep{Text: fmt.Sprintf("❓ *Pergunta %d:* %s\n\nResponda *1* (sim), *2* (não) ou *3* (não sei).\nPara desistir: *.resetaki*", len(s.Asked), akinatorQuestions[qi].Text)}
}

// akiAnswer applies a yes/no/idk answer and returns the next step.
func akiAnswer(s *akinatorSession, ans int) akiStep {
	// Guess confirmation.
	if s.Pending >= 0 && s.Pending < len(s.Candidates) {
		name := akinatorChars[s.Candidates[s.Pending]].Name
		s.Pending = -1
		if ans == 1 {
			delete(akiSessions, s.Key)
			return akiStep{Text: fmt.Sprintf("🎉 Acertei! Era *%s*. Quer jogar de novo? Use *.akinator*", name), Finished: true}
		}
		// Wrong guess: drop it and try the next candidate.
		s.Candidates = append(s.Candidates[:0], s.Candidates[1:]...)
		s.Guesses++
		if s.Guesses >= 3 || len(s.Candidates) == 0 {
			delete(akiSessions, s.Key)
			return akiStep{Text: "😅 Não consegui adivinhar dessa vez. Use *.akinator* para tentar de novo com outro personagem.", Finished: true}
		}
		return akiPrompt(s)
	}

	// Find the last asked question to filter with.
	last := -1
	for qi := range s.Asked {
		if qi > last {
			last = qi
		}
	}
	if last == -1 {
		return akiPrompt(s)
	}
	tag := akinatorQuestions[last].Tag
	if ans == 1 || ans == 2 {
		want := ans == 1
		var filtered []int
		for _, ci := range s.Candidates {
			if akinatorChars[ci].Tags[tag] == want {
				filtered = append(filtered, ci)
			}
		}
		s.Candidates = filtered
	}
	s.Deadline = time.Now().Add(akinatorTTL)
	return akiPrompt(s)
}

func akiParseAnswer(body string) (int, bool) {
	switch strings.ToLower(strings.TrimSpace(body)) {
	case "1", "sim", "s", "yes", "y", "true":
		return 1, true
	case "2", "nao", "não", "n", "no", "false":
		return 2, true
	case "3", "nao sei", "não sei", "ns", "idk", "talvez":
		return 3, true
	}
	return 0, false
}

// TryAkinatorAnswer is called by the message handler before normal processing
// so a player can answer with a plain "sim"/"não"/"1"/"2"/"3".
func TryAkinatorAnswer(group, user, body string) (string, bool) {
	ans, ok := akiParseAnswer(body)
	if !ok {
		return "", false
	}
	akiMu.Lock()
	defer akiMu.Unlock()
	akiCleanupLocked(time.Now())
	s := akiSessions[akiKey(group, user)]
	if s == nil {
		return "", false
	}
	step := akiAnswer(s, ans)
	if !step.Finished {
		s.LastPrompt = step.Text
	}
	return step.Text, true
}

func registerAkinator(r *Registry) {
	r.Register(&Command{
		Name: "akinator", Category: "jogos",
		Description: "Jogo de adivinhação de personagens",
		Usage:       ".akinator",
		Cooldown:    2,
		Execute: func(ctx *Context) error {
			group, user := ctx.From.String(), ctx.PermSender.String()
			akiMu.Lock()
			akiCleanupLocked(time.Now())
			s := akiSessions[akiKey(group, user)]
			if s != nil {
				// If args were given, treat them as an answer.
				if ans, ok := akiParseAnswer(ctx.Q); ok {
					step := akiAnswer(s, ans)
					if !step.Finished {
						s.LastPrompt = step.Text
					}
					akiMu.Unlock()
					return ctx.Reply(step.Text)
				}
				akiMu.Unlock()
				return ctx.Reply("🎮 Você já tem uma partida em andamento.\n" + s.LastPrompt)
			}
			s = akiCreate(group, user)
			step := akiPrompt(s)
			if !step.Finished {
				s.LastPrompt = step.Text
				akiSessions[s.Key] = s
			}
			akiMu.Unlock()
			return ctx.Reply("🧞 *Akinator* — pense em um personagem!\n\n" + step.Text)
		},
	})

	r.Register(&Command{
		Name: "resetaki", Aliases: []string{"akireset"}, Category: "jogos",
		Description: "Reinicia a partida do Akinator",
		Execute: func(ctx *Context) error {
			akiMu.Lock()
			_, ok := akiSessions[akiKey(ctx.From.String(), ctx.PermSender.String())]
			delete(akiSessions, akiKey(ctx.From.String(), ctx.PermSender.String()))
			akiMu.Unlock()
			if !ok {
				return ctx.Reply("❗ Você não tinha uma partida ativa.")
			}
			return ctx.Reply("🔄 Partida reiniciada. Comece outra com *" + ctx.Prefix + "akinator*.")
		},
	})
}
