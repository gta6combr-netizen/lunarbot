package commands

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"nyxbot-go/internal/db"
)

type animalEntry struct {
	ID         string
	Kind       string
	Name       string
	Price      int64
	Speed      int64
	Strength   int64
	Resistance int64
	Desc       string
}

var horseCatalog = []animalEntry{
	{"pampa", "horse", "Pampa", 800, 12, 6, 10, "Cavalo calmo e resistente, bom para começar."},
	{"mangalarga", "horse", "Mangalarga", 1800, 18, 8, 12, "Equilíbrio entre velocidade e resistência."},
	{"arabe", "horse", "Árabe", 3500, 24, 9, 14, "Veloz e elegante, difícil de cansar."},
	{"mustangue", "horse", "Mustangue", 4200, 20, 12, 16, "Forte e durável, ótimo em provas longas."},
	{"puro-sangue", "horse", "Puro-Sangue", 6000, 30, 10, 12, "O mais rápido do estábulo."},
}

var roosterCatalog = []animalEntry{
	{"caipira", "rooster", "Caipira", 600, 0, 8, 6, "Galo simples, mas cheio de vontade."},
	{"seda", "rooster", "Seda", 900, 0, 5, 10, "Penas macias e canto firme."},
	{"shamo", "rooster", "Shamo", 2200, 0, 14, 8, "Postura imponente e canto potente."},
	{"minorca", "rooster", "Minorca", 2600, 0, 12, 12, "Equilibrado e confiável."},
	{"malay", "rooster", "Malay", 3000, 0, 16, 9, "O mais imponente do galinheiro."},
}

const (
	animalMaxPerKind   = 5
	animalTrainCost    = 100
	animalFeedCost     = 50
	animalCompeteCost  = 100
	animalCompetePrize = 300
)

func animalCatalog(kind string) []animalEntry {
	if kind == "horse" {
		return horseCatalog
	}
	return roosterCatalog
}

func animalFind(kind, id string) (animalEntry, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, e := range animalCatalog(kind) {
		if e.ID == id {
			return e, true
		}
	}
	return animalEntry{}, false
}

func animalKindLabel(kind string) string {
	if kind == "horse" {
		return "cavalo"
	}
	return "galo"
}

func animalShopText(kind, prefix, sym string) string {
	var sb strings.Builder
	sb.WriteString("🏪 *Loja de " + animalKindLabel(kind) + "s*\n\n")
	for _, e := range animalCatalog(kind) {
		sb.WriteString(fmt.Sprintf("• *%s* — %d %s\n  %s\n  Vel: %d | Força: %d | Resist: %d\n\n",
			e.Name, e.Price, sym, e.Desc, e.Speed, e.Strength, e.Resistance))
	}
	sb.WriteString("Compre com *" + prefix + "comprar" + animalKindLabel(kind) + " <id>*")
	return sb.String()
}

func animalLine(a *db.Animal) string {
	stat := fmt.Sprintf("Força: %d | Resist: %d", a.Strength, a.Resistance)
	if a.Kind == "horse" {
		stat = fmt.Sprintf("Vel: %d | %s", a.Speed, stat)
	}
	return fmt.Sprintf("• *#%d %s* (nv %d, xp %d/100)\n  ❤️ %d | ⚡ %d | %s",
		a.ID, a.Name, a.Level, a.XP, a.Health, a.Energy, stat)
}

func animalByID(ctx *Context, kind string) (*db.Animal, bool) {
	arg := strings.TrimSpace(ctx.Q)
	if arg == "" && len(ctx.Args) > 0 {
		arg = ctx.Args[0]
	}
	id, err := strconv.ParseInt(strings.TrimPrefix(arg, "#"), 10, 64)
	if err != nil || id <= 0 {
		logErr("Reply", ctx.Reply("❗ Informe o número do animal. Veja com *." + animalKindLabel(kind) + "s* ou *." + "meu" + animalKindLabel(kind) + "*."))
		return nil, false
	}
	a := ctx.DB.GetAnimal(strconv.FormatInt(id, 10), ctx.PermSender.String())
	if a == nil || a.Kind != kind {
		logErr("Reply", ctx.Reply("❗ Você não tem esse " + animalKindLabel(kind) + "."))
		return nil, false
	}
	return a, true
}

func animalLevelUp(a *db.Animal) bool {
	up := false
	for a.XP >= 100 {
		a.XP -= 100
		a.Level++
		up = true
		if a.Kind == "horse" {
			a.Speed++
		} else {
			a.Strength++
		}
		a.Resistance++
		a.Health = 100
	}
	return up
}

func registerAnimais(r *Registry) {
	// Shared handlers for horses and roosters.
	for _, kind := range []string{"horse", "rooster"} {
		k := kind
		label := animalKindLabel(k)
		singular := label
		plural := label + "s"

		r.Register(&Command{
			Name: plural, Aliases: []string{"loja" + "de" + plural}, Category: "rpg",
			Description: "Mostra a loja de " + plural,
			Execute: func(ctx *Context) error {
				return ctx.Reply(animalShopText(k, ctx.Prefix, ctx.Config.Moeda.Simbolo))
			},
		})

		r.Register(&Command{
			Name: "comprar" + singular, Category: "rpg",
			Description: "Compra um " + singular + " da loja",
			Usage:       ".comprar" + singular + " <id>",
			Cooldown:    3,
			Execute: func(ctx *Context) error {
				entry, ok := animalFind(k, ctx.Q)
				if !ok {
					return ctx.Reply("❗ Modelo inválido. Veja a loja com *." + plural + "*.")
				}
				owned := ctx.DB.ListAnimals(ctx.PermSender.String(), ctx.From.String(), k)
				if len(owned) >= animalMaxPerKind {
					return ctx.Reply(fmt.Sprintf("❗ Você já tem %d %s. Venda algum antes de comprar outro.", animalMaxPerKind, plural))
				}
				bal, ok := ctx.DB.SpendScopedCoins(ctx.ScopeID, ctx.PermSender.String(), entry.Price)
				if !ok {
					return ctx.Reply(fmt.Sprintf("💸 Saldo insuficiente. O %s custa *%d %s*.", singular, entry.Price, ctx.Config.Moeda.Simbolo))
				}
				a := &db.Animal{
					OwnerJID: ctx.PermSender.String(), GroupID: ctx.From.String(), Kind: k,
					Name: entry.Name, Level: 1, Energy: 100, Health: 100,
					Speed: entry.Speed, Strength: entry.Strength, Resistance: entry.Resistance,
					BuyValue: entry.Price, CreatedAt: time.Now().UnixMilli(),
				}
				id, err := ctx.DB.CreateAnimal(a)
				if err != nil {
					// Refund if the insert failed.
					ctx.DB.AddScopedCoins(ctx.ScopeID, ctx.PermSender.String(), entry.Price)
					return ctx.Reply("❌ Não consegui registrar o animal: " + err.Error())
				}
				return ctx.Reply(fmt.Sprintf("🎉 Você comprou *%s* (#%d) por %d %s.\nSaldo: %d %s.\nVeja com *.%s %d*.",
					entry.Name, id, entry.Price, ctx.Config.Moeda.Simbolo, bal, ctx.Config.Moeda.Simbolo, "meu"+singular, id))
			},
		})

		stableName := "estabulo"
		if k == "rooster" {
			stableName = "galinheiro"
		}
		r.Register(&Command{
			Name: stableName, Aliases: []string{plural + "meus"}, Category: "rpg",
			Description: "Lista seus " + plural,
			Execute: func(ctx *Context) error {
				list := ctx.DB.ListAnimals(ctx.PermSender.String(), ctx.From.String(), k)
				if len(list) == 0 {
					return ctx.Reply("📭 Você não tem " + plural + " ainda. Veja a loja com *." + plural + "*.")
				}
				var sb strings.Builder
				sb.WriteString("🏠 *Seu " + stableName + "*\n\n")
				for _, a := range list {
					sb.WriteString(animalLine(a) + "\n")
				}
				return ctx.Reply(sb.String())
			},
		})

		r.Register(&Command{
			Name: "meu" + singular, Category: "rpg",
			Description: "Mostra os detalhes de um " + singular,
			Usage:       ".meu" + singular + " <id>",
			Execute: func(ctx *Context) error {
				a, ok := animalByID(ctx, k)
				if !ok {
					return nil
				}
				stat := fmt.Sprintf("Força: %d | Resist: %d", a.Strength, a.Resistance)
				if k == "horse" {
					stat = fmt.Sprintf("Velocidade: %d | %s", a.Speed, stat)
				}
				return ctx.Reply(fmt.Sprintf("🐴 *#%d %s*\nNível: %d (xp %d/100)\n❤️ Saúde: %d\n⚡ Energia: %d\n%s\n💰 Valor de compra: %d %s",
					a.ID, a.Name, a.Level, a.XP, a.Health, a.Energy, stat, a.BuyValue, ctx.Config.Moeda.Simbolo))
			},
		})

		r.Register(&Command{
			Name: "treinar" + singular, Category: "rpg",
			Description: "Treina um " + singular + " (custa " + strconv.Itoa(animalTrainCost) + ")",
			Usage:       ".treinar" + singular + " <id>",
			Cooldown:    20,
			Execute: func(ctx *Context) error {
				a, ok := animalByID(ctx, k)
				if !ok {
					return nil
				}
				if a.Energy < 15 {
					return ctx.Reply("😴 Seu " + singular + " está sem energia. Alimente com *." + "alimentar" + singular + " " + strconv.FormatInt(a.ID, 10) + "*.")
				}
				if _, ok := ctx.DB.SpendScopedCoins(ctx.ScopeID, ctx.PermSender.String(), animalTrainCost); !ok {
					return ctx.Reply(fmt.Sprintf("💸 Treino custa *%d %s* e seu saldo não cobre.", animalTrainCost, ctx.Config.Moeda.Simbolo))
				}
				a.XP += 25
				a.Energy -= 15
				if a.Energy < 0 {
					a.Energy = 0
				}
				if k == "horse" {
					a.Speed++
				} else {
					a.Strength++
				}
				up := animalLevelUp(a)
				_ = ctx.DB.UpdateAnimal(a)
				msg := fmt.Sprintf("🏋️ *#%d %s* treinou! +25 xp, +1 %s.", a.ID, a.Name, map[string]string{"horse": "velocidade", "rooster": "força"}[k])
				if up {
					msg += fmt.Sprintf("\n⭐ Subiu para o nível *%d*!", a.Level)
				}
				return ctx.Reply(msg)
			},
		})

		r.Register(&Command{
			Name: "alimentar" + singular, Category: "rpg",
			Description: "Alimenta um " + singular + " (custa " + strconv.Itoa(animalFeedCost) + ")",
			Usage:       ".alimentar" + singular + " <id>",
			Cooldown:    10,
			Execute: func(ctx *Context) error {
				a, ok := animalByID(ctx, k)
				if !ok {
					return nil
				}
				if _, ok := ctx.DB.SpendScopedCoins(ctx.ScopeID, ctx.PermSender.String(), animalFeedCost); !ok {
					return ctx.Reply(fmt.Sprintf("💸 Alimentar custa *%d %s* e seu saldo não cobre.", animalFeedCost, ctx.Config.Moeda.Simbolo))
				}
				a.Energy += 30
				if a.Energy > 100 {
					a.Energy = 100
				}
				a.Health += 5
				if a.Health > 100 {
					a.Health = 100
				}
				_ = ctx.DB.UpdateAnimal(a)
				return ctx.Reply(fmt.Sprintf("🍎 *#%d %s* comeu bem! ⚡ %d | ❤️ %d", a.ID, a.Name, a.Energy, a.Health))
			},
		})

		r.Register(&Command{
			Name: "vender" + singular, Category: "rpg",
			Description: "Vende um " + singular + " por 60% do valor",
			Usage:       ".vender" + singular + " <id>",
			Cooldown:    5,
			Execute: func(ctx *Context) error {
				a, ok := animalByID(ctx, k)
				if !ok {
					return nil
				}
				value := a.BuyValue * 60 / 100
				if err := ctx.DB.DeleteAnimal(strconv.FormatInt(a.ID, 10), ctx.PermSender.String()); err != nil {
					return ctx.Reply("❌ Não consegui vender: " + err.Error())
				}
				bal := ctx.DB.AddScopedCoins(ctx.ScopeID, ctx.PermSender.String(), value)
				return ctx.Reply(fmt.Sprintf("💸 Você vendeu *#%d %s* por *%d %s*.\nSaldo: %d %s.",
					a.ID, a.Name, value, ctx.Config.Moeda.Simbolo, bal, ctx.Config.Moeda.Simbolo))
			},
		})

		competeName := "corrida" + singular
		competeLabel := "Corrida de " + plural
		if k == "rooster" {
			competeName = "competir" + singular
			competeLabel = "Concurso de canto"
		}
		r.Register(&Command{
			Name: competeName, Aliases: []string{"competir" + singular}, Category: "rpg",
			Description: competeLabel + " (custa " + strconv.Itoa(animalCompeteCost) + ", prêmio " + strconv.Itoa(animalCompetePrize) + ")",
			Usage:       "." + competeName + " <id>",
			Cooldown:    30,
			Execute: func(ctx *Context) error {
				a, ok := animalByID(ctx, k)
				if !ok {
					return nil
				}
				if a.Energy < 20 {
					return ctx.Reply("😴 Energia baixa. Alimente antes de competir.")
				}
				if _, ok := ctx.DB.SpendScopedCoins(ctx.ScopeID, ctx.PermSender.String(), animalCompeteCost); !ok {
					return ctx.Reply(fmt.Sprintf("💸 A inscrição custa *%d %s*.", animalCompeteCost, ctx.Config.Moeda.Simbolo))
				}
				a.Energy -= 20
				if a.Energy < 0 {
					a.Energy = 0
				}
				primary := a.Speed
				if k == "rooster" {
					primary = a.Strength
				}
				score := primary*4 + a.Resistance*2 + int64(randInt(0, 30))
				threshold := int64(90)
				if k == "rooster" {
					threshold = 70
				}
				_ = ctx.DB.UpdateAnimal(a)
				if score >= threshold {
					bal := ctx.DB.AddScopedCoins(ctx.ScopeID, ctx.PermSender.String(), animalCompetePrize)
					ctx.DB.SetGameRecord("animal_"+k, "competicao", ctx.PermSender.String(), score)
					return ctx.Reply(fmt.Sprintf("🏆 *#%d %s* venceu a competição! Score %d (meta %d).\n+%d %s — saldo: %d %s.",
						a.ID, a.Name, score, threshold, animalCompetePrize, ctx.Config.Moeda.Simbolo, bal, ctx.Config.Moeda.Simbolo))
				}
				return ctx.Reply(fmt.Sprintf("📉 *#%d %s* não foi bem (score %d, meta %d). Treine mais e tente de novo.",
					a.ID, a.Name, score, threshold))
			},
		})

	}

	r.Register(&Command{
		Name: "animalrank", Aliases: []string{"recordesanimais"}, Category: "rpg",
		Description: "Recordes das competições de animais",
		Execute: func(ctx *Context) error {
			lines := ""
			for _, k := range []string{"horse", "rooster"} {
				top := ctx.DB.TopGameRecords("animal_"+k, "competicao", 5)
				if len(top) == 0 {
					continue
				}
				label := animalKindLabel(k)
				lines += "*" + strings.ToUpper(label[:1]) + label[1:] + "s:*\n"
				for i, rec := range top {
					lines += fmt.Sprintf("%d. %s — %d pts\n", i+1, rec.UserJID, rec.Score)
				}
				lines += "\n"
			}
			if lines == "" {
				return ctx.Reply("📭 Nenhum recorde de animais ainda.")
			}
			return ctx.Reply("🏆 *Recordes de animais*\n\n" + lines)
		},
	})
}
