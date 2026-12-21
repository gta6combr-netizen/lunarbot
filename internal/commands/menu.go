package commands

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// menuCatOrder is the display order of categories in the text menu.
var menuCatOrder = []string{
	"jogos", "resenha", "rpg", "midias", "downloads", "cmds-aleatorios",
	"utilidades", "ia", "admin", "dono", "extras", "estudo",
	"financas", "saude", "trabalho", "infos", "adulto",
}

type menuCatStyle struct {
	icon  string
	label string
}

var menuCatMeta = map[string]menuCatStyle{
	"jogos":           {"🎮", "JOGOS"},
	"resenha":         {"🎉", "RESENHA E INTERAÇÕES"},
	"rpg":             {"🐴", "CAVALOS E GALOS"},
	"midias":          {"🎨", "FIGURINHAS E MÍDIA"},
	"downloads":       {"📥", "DOWNLOADS"},
	"cmds-aleatorios": {"🖼️", "IMAGENS ALEATÓRIAS"},
	"utilidades":      {"🧰", "UTILIDADES"},
	"ia":              {"🤖", "IA"},
	"admin":           {"🛡️", "GRUPO E PROTEÇÃO"},
	"dono":            {"👑", "DONO"},
	"extras":          {"📚", "EXTRAS"},
	"estudo":          {"🎓", "ESTUDO"},
	"financas":        {"💹", "FINANÇAS"},
	"saude":           {"🏥", "SAÚDE"},
	"trabalho":        {"💼", "TRABALHO"},
	"infos":           {"i️", "INFORMAÇÕES"},
	"adulto":          {"🔞", "ADULTO (+18)"},
}

// menuGroup groups categories into a top-level step so the interactive menu
// stays short and navigable instead of dumping every command at once.
type menuGroup struct {
	key   string
	icon  string
	label string
	cats  []string
}

var menuGroups = []menuGroup{
	{"diversao", "🎮", "Diversão", []string{"jogos", "resenha", "rpg"}},
	{"ferramentas", "🧰", "Ferramentas e Mídia", []string{"utilidades", "midias", "downloads", "cmds-aleatorios"}},
	{"conhecimento", "📚", "Conhecimento e IA", []string{"estudo", "financas", "saude", "trabalho", "infos", "extras", "ia"}},
	{"gestao", "🛡️", "Gestão e Proteção", []string{"admin", "dono"}},
	{"adulto", "🔞", "Adulto (+18)", []string{"adulto"}},
}

// menuCatVisible reports whether the category has commands the caller may see.
func menuCatVisible(ctx *Context, cat string) bool {
	if cat == "dono" && !ctx.IsDono {
		return false
	}
	return len(ctx.Registry.ListByCategory(cat)) > 0
}

// matchMenuCategory resolves a filter to a category key. It accepts the key
// itself, part of the label, or the full button label ("🎮 JOGOS").
func matchMenuCategory(ctx *Context, filter string) string {
	filter = strings.TrimSpace(strings.ToLower(filter))
	if filter == "" {
		return ""
	}
	for _, cat := range menuCatOrder {
		if !menuCatVisible(ctx, cat) {
			continue
		}
		label := strings.ToLower(menuCatMeta[cat].label)
		if filter == cat || strings.Contains(cat, filter) || strings.Contains(label, filter) || strings.Contains(filter, label) {
			return cat
		}
	}
	return ""
}

// menuBannerBytes reads the bot's banner image used as the header of the
// interactive menu card. Missing file just means a headerless card.
func menuBannerBytes(ctx *Context) []byte {
	if ctx.Config == nil {
		return nil
	}
	b, err := os.ReadFile(filepath.Join(ctx.Config.RootDir, "assets", "menu-bg.jpeg"))
	if err != nil {
		return nil
	}
	return b
}

// buildMenuGroupRows builds level 1 of the interactive menu: one row per group.
func buildMenuGroupRows(ctx *Context) []MenuListSection {
	var rows []MenuListRow
	for _, g := range menuGroups {
		total := 0
		for _, cat := range g.cats {
			if menuCatVisible(ctx, cat) {
				total += len(ctx.Registry.ListByCategory(cat))
			}
		}
		if total == 0 {
			continue
		}
		rows = append(rows, MenuListRow{
			Title:       g.icon + " " + g.label,
			Description: fmt.Sprintf("%d comandos", total),
			ID:          ctx.Prefix + "menu g:" + g.key,
		})
	}
	if len(rows) == 0 {
		return nil
	}
	return []MenuListSection{{Title: "📂 Categorias", Rows: rows}}
}

// buildMenuCatRows builds level 2: the categories of one group.
func buildMenuCatRows(ctx *Context, groupKey string) ([]MenuListSection, bool) {
	for _, g := range menuGroups {
		if g.key != strings.ToLower(strings.TrimSpace(groupKey)) {
			continue
		}
		var rows []MenuListRow
		for _, cat := range g.cats {
			if !menuCatVisible(ctx, cat) {
				continue
			}
			meta := menuCatMeta[cat]
			rows = append(rows, MenuListRow{
				Title:       meta.icon + " " + meta.label,
				Description: fmt.Sprintf("%d comandos", len(ctx.Registry.ListByCategory(cat))),
				ID:          ctx.Prefix + "menu " + cat,
			})
		}
		if len(rows) == 0 {
			return nil, false
		}
		return []MenuListSection{{Title: g.icon + " " + g.label, Rows: rows}}, true
	}
	return nil, false
}

// renderMenuText builds the full command menu in the boxed text style. When
// filterCat is set, only that category is rendered.
func renderMenuText(ctx *Context, filterCat string) string {
	u := ctx.DB.GetScopedUser(ctx.ScopeID, ctx.Sender.String())
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("━━━〔 %s 〕━━━⬣\n", strings.ToUpper(ctx.Config.NomeDoBot)))
	sb.WriteString(fmt.Sprintf("┃ 👤 Usuário: %s\n", ctx.PushName))
	sb.WriteString(fmt.Sprintf("┃ ⭐ Nível: %d | %s %s: %d\n", u.Level, ctx.Config.Moeda.Simbolo, ctx.Config.Moeda.Nome, u.Coins))
	sb.WriteString(fmt.Sprintf("┃ 🔣 Prefixo: %s | 🧩 Comandos: %d\n", ctx.Prefix, len(ctx.Registry.AllUnique())))
	sb.WriteString("╰━━━━━━━━━━━━━━━⬣")

	for _, cat := range menuCatOrder {
		if filterCat != "" && cat != filterCat {
			continue
		}
		if !menuCatVisible(ctx, cat) {
			continue
		}
		cmds := ctx.Registry.ListByCategory(cat)
		meta := menuCatMeta[cat]
		sb.WriteString(fmt.Sprintf("\n\n┏[ %s %s ]━━━━⟫\n", meta.icon, meta.label))
		for _, c := range cmds {
			sb.WriteString("┣⟫ " + ctx.Prefix + c.Name + "\n")
		}
		sb.WriteString("┗━━━━━━━━━━━━⟫")
	}

	sb.WriteString(fmt.Sprintf("\n\n💡 Use *%smenu <categoria>* para filtrar.\n🔎 *%smenu <comando>* explica um comando.", ctx.Prefix, ctx.Prefix))
	return sb.String()
}
