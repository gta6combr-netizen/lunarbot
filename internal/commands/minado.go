package commands

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"nyxbot-go/internal/db"
)

// minadoBoard is a persisted campo-minado board. Cells store -1 for a mine and
// 0..8 for the number of neighbouring mines.
type minadoBoard struct {
	Size       int    `json:"size"`
	Mines      int    `json:"mines"`
	Cells      []int  `json:"cells"`
	Revealed   []bool `json:"revealed"`
	StartedAt  int64  `json:"started"`
	Difficulty string `json:"difficulty"`
}

type minadoLevel struct {
	Key    string
	Label  string
	Size   int
	Mines  int
	Reward int64
}

var minadoLevels = map[string]minadoLevel{
	"facil":   {Key: "facil", Label: "Fácil", Size: 6, Mines: 6, Reward: 50},
	"medio":   {Key: "medio", Label: "Médio", Size: 8, Mines: 12, Reward: 120},
	"dificil": {Key: "dificil", Label: "Difícil", Size: 10, Mines: 22, Reward: 250},
}

var minaNumberEmoji = []string{"⬜", "1️⃣", "2️⃣", "3️⃣", "4️⃣", "5️⃣", "6️⃣", "7️⃣", "8️⃣"}

func minadoCoordLabel(col int) string {
	return string(rune('A' + col))
}

// minadoNew builds a fresh board with the given size and mine count.
func minadoNew(size, mines int, difficulty string) *minadoBoard {
	if size < 4 {
		size = 4
	}
	total := size * size
	if mines < 1 {
		mines = 1
	}
	if mines >= total {
		mines = total - 1
	}
	b := &minadoBoard{
		Size:       size,
		Mines:      mines,
		Cells:      make([]int, total),
		Revealed:   make([]bool, total),
		StartedAt:  time.Now().UnixMilli(),
		Difficulty: difficulty,
	}
	// Place mines uniformly without repeats.
	placed := 0
	for placed < mines {
		idx := randInt(0, total-1)
		if b.Cells[idx] == -1 {
			continue
		}
		b.Cells[idx] = -1
		placed++
	}
	// Precompute neighbour counts.
	for i := range b.Cells {
		if b.Cells[i] == -1 {
			continue
		}
		count := 0
		for _, n := range minadoNeighbours(b, i) {
			if b.Cells[n] == -1 {
				count++
			}
		}
		b.Cells[i] = count
	}
	return b
}

func minadoNeighbours(b *minadoBoard, idx int) []int {
	row, col := idx/b.Size, idx%b.Size
	var out []int
	for dr := -1; dr <= 1; dr++ {
		for dc := -1; dc <= 1; dc++ {
			if dr == 0 && dc == 0 {
				continue
			}
			r, c := row+dr, col+dc
			if r < 0 || r >= b.Size || c < 0 || c >= b.Size {
				continue
			}
			out = append(out, r*b.Size+c)
		}
	}
	return out
}

// minadoReveal opens a cell. It returns (hitMine, won). Opening a zero floods
// the connected zero region so the board behaves like the classic game.
func minadoReveal(b *minadoBoard, idx int) (bool, bool) {
	if idx < 0 || idx >= len(b.Cells) || b.Revealed[idx] {
		return false, false
	}
	if b.Cells[idx] == -1 {
		b.Revealed[idx] = true
		return true, false
	}
	stack := []int{idx}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if b.Revealed[cur] {
			continue
		}
		b.Revealed[cur] = true
		if b.Cells[cur] != 0 {
			continue
		}
		for _, n := range minadoNeighbours(b, cur) {
			if !b.Revealed[n] && b.Cells[n] != -1 {
				stack = append(stack, n)
			}
		}
	}
	return false, minadoWon(b)
}

func minadoWon(b *minadoBoard) bool {
	for i, c := range b.Cells {
		if c != -1 && !b.Revealed[i] {
			return false
		}
	}
	return true
}

func minadoCounts(b *minadoBoard) (revealed, safe int) {
	for i, c := range b.Cells {
		if c != -1 {
			safe++
			if b.Revealed[i] {
				revealed++
			}
		}
	}
	return revealed, safe
}

func minadoRender(b *minadoBoard) string {
	var sb strings.Builder
	sb.WriteString("    ")
	for c := 0; c < b.Size; c++ {
		sb.WriteString(minadoCoordLabel(c) + " ")
	}
	sb.WriteString("\n")
	for r := 0; r < b.Size; r++ {
		sb.WriteString(fmt.Sprintf("%2d  ", r+1))
		for c := 0; c < b.Size; c++ {
			i := r*b.Size + c
			switch {
			case b.Revealed[i] && b.Cells[i] == -1:
				sb.WriteString("💥")
			case b.Revealed[i]:
				sb.WriteString(minaNumberEmoji[b.Cells[i]])
			default:
				sb.WriteString("🟦")
			}
			sb.WriteString(" ")
		}
		sb.WriteString("\n")
	}
	return sb.String()
}

func minadoParseCoord(s string, size int) (int, bool) {
	s = strings.ToUpper(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, " ", "")
	s = strings.ReplaceAll(s, ",", "")
	s = strings.ReplaceAll(s, "-", "")
	if len(s) < 2 {
		return 0, false
	}
	col := int(s[0] - 'A')
	rowPart := s[1:]
	// Allow "A1" and "1A".
	if col < 0 || col >= 26 {
		// Try number-first form like "1A".
		col = int(s[len(s)-1] - 'A')
		rowPart = s[:len(s)-1]
	}
	row, err := strconv.Atoi(rowPart)
	if err != nil {
		return 0, false
	}
	row--
	if row < 0 || row >= size || col < 0 || col >= size {
		return 0, false
	}
	return row*size + col, true
}

func minadoSave(ctx *Context, b *minadoBoard) error {
	cells, _ := json.Marshal(b.Cells)
	rev, _ := json.Marshal(b.Revealed)
	return ctx.DB.SaveMinadoGame(&db.MinadoGame{
		GroupID:    ctx.From.String(),
		UserJID:    ctx.PermSender.String(),
		Board:      string(cells) + "|" + strconv.Itoa(b.Size) + "|" + strconv.Itoa(b.Mines),
		Revealed:   string(rev),
		Difficulty: b.Difficulty,
		CreatedAt:  b.StartedAt,
		UpdatedAt:  time.Now().UnixMilli(),
	})
}

func minadoLoad(ctx *Context) *minadoBoard {
	g := ctx.DB.GetMinadoGame(ctx.From.String(), ctx.PermSender.String())
	if g == nil {
		return nil
	}
	parts := strings.Split(g.Board, "|")
	if len(parts) != 3 {
		return nil
	}
	b := &minadoBoard{Difficulty: g.Difficulty, StartedAt: g.CreatedAt}
	if err := json.Unmarshal([]byte(parts[0]), &b.Cells); err != nil {
		return nil
	}
	b.Size, _ = strconv.Atoi(parts[1])
	b.Mines, _ = strconv.Atoi(parts[2])
	if err := json.Unmarshal([]byte(g.Revealed), &b.Revealed); err != nil {
		return nil
	}
	if b.Size < 4 || len(b.Cells) != b.Size*b.Size {
		return nil
	}
	return b
}

func registerMinado(r *Registry) {
	r.Register(&Command{
		Name: "minado", Aliases: []string{"campominado"}, Category: "jogos",
		Description: "Inicia um Campo Minado (facil/medio/dificil)",
		Usage:       ".minado [facil|medio|dificil]",
		Cooldown:    3,
		Execute: func(ctx *Context) error {
			if existing := minadoLoad(ctx); existing != nil {
				return ctx.Reply("💣 Você já tem um jogo em andamento. Use *" + ctx.Prefix + "mina <casa>* ou *" + ctx.Prefix + "minareset* para recomeçar.\n\n" + minadoRender(existing))
			}
			key := strings.ToLower(strings.TrimSpace(ctx.Q))
			level, ok := minadoLevels[key]
			if !ok {
				level = minadoLevels["medio"]
			}
			b := minadoNew(level.Size, level.Mines, level.Key)
			if err := minadoSave(ctx, b); err != nil {
				return ctx.Reply("❌ Não consegui salvar o tabuleiro: " + err.Error())
			}
			return ctx.Reply(fmt.Sprintf("💣 *Campo Minado — %s*\n%d minas em %dx%d.\nAbra casas com *%smina A1* (coluna+linha).\n\n%s\nUse *%sminatips* para dicas.",
				level.Label, level.Mines, level.Size, level.Size, ctx.Prefix, minadoRender(b), ctx.Prefix))
		},
	})

	r.Register(&Command{
		Name: "mina", Aliases: []string{"abrir"}, Category: "jogos",
		Description: "Revela uma casa do Campo Minado",
		Usage:       ".mina A1",
		Execute: func(ctx *Context) error {
			b := minadoLoad(ctx)
			if b == nil {
				return ctx.Reply("❗ Nenhum jogo ativo. Comece com *" + ctx.Prefix + "minado*.")
			}
			arg := strings.TrimSpace(ctx.Q)
			if arg == "" && len(ctx.Args) >= 2 {
				arg = ctx.Args[0] + ctx.Args[1]
			}
			idx, ok := minadoParseCoord(arg, b.Size)
			if !ok {
				return ctx.Reply("❗ Coordenada inválida. Use *" + ctx.Prefix + "mina A1* (coluna A-" + minadoCoordLabel(b.Size-1) + ", linha 1-" + strconv.Itoa(b.Size) + ").")
			}
			if b.Revealed[idx] {
				return ctx.Reply("🔁 Essa casa já foi aberta. Escolha outra.")
			}
			hit, won := minadoReveal(b, idx)
			if hit {
				_ = ctx.DB.DeleteMinadoGame(ctx.From.String(), ctx.PermSender.String())
				u := ctx.DB.GetScopedUser(ctx.ScopeID, ctx.PermSender.String())
				u.Losses++
				_ = ctx.DB.SaveScopedUser(ctx.ScopeID, u)
				return ctx.Reply("💥 *BOOM!* Você pisou numa mina.\n\n" + minadoRender(b) + "\nUse *" + ctx.Prefix + "minado* para jogar de novo.")
			}
			if won {
				_ = ctx.DB.DeleteMinadoGame(ctx.From.String(), ctx.PermSender.String())
				level := minadoLevels[b.Difficulty]
				coins := ctx.DB.AddScopedCoins(ctx.ScopeID, ctx.PermSender.String(), level.Reward)
				u := ctx.DB.GetScopedUser(ctx.ScopeID, ctx.PermSender.String())
				u.Wins++
				_ = ctx.DB.SaveScopedUser(ctx.ScopeID, u)
				revealed, safe := minadoCounts(b)
				ctx.DB.SetGameRecord("minado", b.Difficulty, ctx.PermSender.String(), int64(revealed))
				return ctx.Reply(fmt.Sprintf("🏆 *VITÓRIA!* Você limpou o tabuleiro %s.\n+%d %s (saldo: %d)\nCasas seguras: %d/%d\n\n%s",
					level.Label, level.Reward, ctx.Config.Moeda.Simbolo, coins, revealed, safe, minadoRender(b)))
			}
			if err := minadoSave(ctx, b); err != nil {
				return ctx.Reply("⚠️ Jogada aplicada, mas não consegui salvar: " + err.Error())
			}
			revealed, safe := minadoCounts(b)
			return ctx.Reply(fmt.Sprintf("✅ Casa aberta.\nProgresso: %d/%d seguras.\n\n%s", revealed, safe, minadoRender(b)))
		},
	})

	r.Register(&Command{
		Name: "minatips", Aliases: []string{"minadica"}, Category: "jogos",
		Description: "Mostra o tabuleiro atual e dicas",
		Execute: func(ctx *Context) error {
			b := minadoLoad(ctx)
			if b == nil {
				return ctx.Reply("❗ Nenhum jogo ativo. Comece com *" + ctx.Prefix + "minado*.")
			}
			revealed, safe := minadoCounts(b)
			remaining := safe - revealed
			return ctx.Reply(fmt.Sprintf("💣 *Dicas do Campo Minado*\nMinas: %d\nSeguras restantes: %d\nCasas abertas: %d/%d\n\n%s",
				b.Mines, remaining, revealed, safe, minadoRender(b)))
		},
	})

	r.Register(&Command{
		Name: "mineshelp", Aliases: []string{"minadohelp"}, Category: "jogos",
		Description: "Explica como jogar Campo Minado",
		Execute: func(ctx *Context) error {
			return ctx.Reply("💣 *Campo Minado*\n\n*" + ctx.Prefix + "minado [facil|medio|dificil]* — começa um tabuleiro.\n*" + ctx.Prefix + "mina A1* — abre a casa da coluna A, linha 1.\n*" + ctx.Prefix + "minatips* — mostra o tabuleiro e quantas seguras faltam.\n*" + ctx.Prefix + "minareset* — apaga o jogo atual.\n\nOs números indicam quantas minas existem nas 8 casas ao redor. Casas vazias abrem sozinhas em cadeia. Revele todas as seguras para vencer.")
		},
	})

	r.Register(&Command{
		Name: "minareset", Aliases: []string{"minadoreset"}, Category: "jogos",
		Description: "Apaga o Campo Minado atual",
		Execute: func(ctx *Context) error {
			if minadoLoad(ctx) == nil {
				return ctx.Reply("❗ Você não tem um jogo ativo.")
			}
			_ = ctx.DB.DeleteMinadoGame(ctx.From.String(), ctx.PermSender.String())
			return ctx.Reply("🧹 Jogo apagado. Comece outro com *" + ctx.Prefix + "minado*.")
		},
	})
}
