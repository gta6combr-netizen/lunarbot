package commands

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nyxbot-go/internal/config"
	"nyxbot-go/internal/db"

	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

func menuTestContext(t *testing.T) *Context {
	t.Helper()
	r := NewRegistry()
	RegisterAll(r)
	d, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return &Context{
		DB:       d,
		Registry: r,
		Prefix:   ".",
		PushName: "Tester",
		Sender:   types.NewJID("5511999999999", types.DefaultUserServer),
		Config: &config.Config{
			NomeDoBot: "Lunar Bot",
			Moeda:     config.MoedaConfig{Nome: "LunarCoins", Simbolo: "🌙"},
		},
	}
}

func TestRenderMenuTextFull(t *testing.T) {
	ctx := menuTestContext(t)
	out := renderMenuText(ctx, "")
	for _, want := range []string{
		"━━━〔 LUNAR BOT 〕━━━⬣",
		"👤 Usuário: Tester",
		"┏[ 🎮 JOGOS ]━━━━⟫",
		".minado",
		".akinator",
		".gartic",
		"┏[ 🐴 CAVALOS E GALOS ]━━━━⟫",
		".comprarcavalo",
		"┏[ 🛡️ GRUPO E PROTEÇÃO ]━━━━⟫",
		".antiimg",
		".protecoes",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("menu sem %q", want)
		}
	}
	// Dono-only section must be hidden for a regular member.
	if strings.Contains(out, "👑 DONO") {
		t.Fatal("seção DONO não deve aparecer para membro comum")
	}
}

func TestRenderMenuTextFiltered(t *testing.T) {
	ctx := menuTestContext(t)
	out := renderMenuText(ctx, "jogos")
	if !strings.Contains(out, "┏[ 🎮 JOGOS ]━━━━⟫") {
		t.Fatal("filtro jogos não renderizou a seção")
	}
	for _, absent := range []string{"🛡️ GRUPO E PROTEÇÃO", "🎨 FIGURINHAS E MÍDIA"} {
		if strings.Contains(out, absent) {
			t.Fatalf("filtro jogos vazou a seção %q", absent)
		}
	}
}

// menuFakeBot captures the interactive menu call. Methods not overridden are
// inherited from the nil embedded interface and would panic if called.
type menuFakeBot struct {
	BotAPI
	sentText string
	sections []MenuListSection
	banner   []byte
	err      error
}

func (f *menuFakeBot) React(*events.Message, string) {}

func (f *menuFakeBot) ReplyText(_ *events.Message, text string) error {
	f.sentText = text
	return nil
}

func (f *menuFakeBot) SendInteractiveListMenu(_ types.JID, imgData []byte, _, _, _ string, sections []MenuListSection, _ *events.Message) error {
	if f.err != nil {
		return f.err
	}
	f.banner = imgData
	f.sections = sections
	return nil
}

func TestMenuGroupsCoverAllCategories(t *testing.T) {
	ctx := menuTestContext(t)
	covered := map[string]bool{}
	for _, g := range menuGroups {
		for _, cat := range g.cats {
			covered[cat] = true
		}
	}
	for _, cat := range ctx.Registry.Categories() {
		if len(ctx.Registry.ListByCategory(cat)) == 0 {
			continue
		}
		if !covered[cat] {
			t.Fatalf("categoria %q não está em nenhum grupo do menu", cat)
		}
	}
	for cat := range covered {
		if _, ok := menuCatMeta[cat]; !ok {
			t.Fatalf("categoria %q não tem ícone/label em menuCatMeta", cat)
		}
	}
}

func TestBuildMenuGroupRowsHidesDono(t *testing.T) {
	ctx := menuTestContext(t)
	sections := buildMenuGroupRows(ctx)
	if len(sections) == 0 || len(sections[0].Rows) == 0 {
		t.Fatal("menu de grupos veio vazio")
	}
	for _, row := range sections[0].Rows {
		if strings.HasPrefix(row.ID, ".menu g:gestao") {
			// A gestão ainda aparece (admin), mas sem a categoria dono o grupo
			// continua válido. Só falha se a lista de categorias expuser dono.
			cats, ok := buildMenuCatRows(ctx, "gestao")
			if !ok {
				t.Fatal("grupo gestao deveria existir")
			}
			for _, catRow := range cats[0].Rows {
				if catRow.ID == ".menu dono" {
					t.Fatal("categoria dono não deve aparecer para membro comum")
				}
			}
		}
	}

	ctx.IsDono = true
	cats, ok := buildMenuCatRows(ctx, "gestao")
	if !ok {
		t.Fatal("grupo gestao ausente para o dono")
	}
	found := false
	for _, row := range cats[0].Rows {
		if row.ID == ".menu dono" {
			found = true
		}
	}
	if !found {
		t.Fatal("categoria dono deve aparecer para o dono")
	}
}

func TestBuildMenuCatRows(t *testing.T) {
	ctx := menuTestContext(t)
	sections, ok := buildMenuCatRows(ctx, "diversao")
	if !ok {
		t.Fatal("grupo diversao não encontrado")
	}
	got := map[string]bool{}
	for _, row := range sections[0].Rows {
		got[row.ID] = true
	}
	for _, want := range []string{".menu jogos", ".menu resenha", ".menu rpg"} {
		if !got[want] {
			t.Fatalf("rows de diversao sem %q: %v", want, got)
		}
	}
}

func TestMatchMenuCategory(t *testing.T) {
	ctx := menuTestContext(t)
	cases := map[string]string{
		"jogos":      "jogos",
		"🎮 JOGOS":    "jogos",
		"figurinhas": "midias",
		"caVALOS":    "rpg",
	}
	for filter, want := range cases {
		if got := matchMenuCategory(ctx, filter); got != want {
			t.Fatalf("matchMenuCategory(%q) = %q, quer %q", filter, got, want)
		}
	}
	if got := matchMenuCategory(ctx, "dono"); got != "" {
		t.Fatalf("dono não deveria resolver para membro comum, veio %q", got)
	}
}

func TestMenuCommandSendsInteractiveList(t *testing.T) {
	ctx := menuTestContext(t)
	fake := &menuFakeBot{}
	ctx.Bot = fake
	cmd := ctx.Registry.Get("menu")
	if cmd == nil {
		t.Fatal("comando menu não registrado")
	}
	if !cmd.NoCooldown {
		t.Fatal("menu precisa de NoCooldown para a navegação por botão")
	}

	// Banner do bot (assets/menu-bg.jpeg) deve ir como header do card.
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "assets"), 0o755); err != nil {
		t.Fatalf("mkdir assets: %v", err)
	}
	banner := []byte("fake-banner-bytes")
	if err := os.WriteFile(filepath.Join(root, "assets", "menu-bg.jpeg"), banner, 0o644); err != nil {
		t.Fatalf("write banner: %v", err)
	}
	ctx.Config.RootDir = root

	if err := cmd.Execute(ctx); err != nil {
		t.Fatalf("menu: %v", err)
	}
	if len(fake.sections) == 0 {
		t.Fatal("menu sem filtro deveria mandar lista interativa")
	}
	if string(fake.banner) != string(banner) {
		t.Fatalf("banner não foi passado no card: %q", fake.banner)
	}
	if fake.sentText != "" {
		t.Fatal("menu não deve mandar texto quando a lista interativa funciona")
	}

	// Nível 2: clique em um grupo.
	ctx.Q = "g:diversao"
	fake.sections = nil
	fake.banner = nil
	if err := cmd.Execute(ctx); err != nil {
		t.Fatalf("menu g:diversao: %v", err)
	}
	if len(fake.sections) == 0 {
		t.Fatal("navegação de grupo deveria mandar lista de categorias")
	}
	if string(fake.banner) != string(banner) {
		t.Fatalf("banner ausente na navegação de categoria: %q", fake.banner)
	}
}

func TestMenuCommandFallsBackToText(t *testing.T) {
	ctx := menuTestContext(t)
	fake := &menuFakeBot{err: errors.New("interactive não suportado")}
	ctx.Bot = fake
	cmd := ctx.Registry.Get("menu")
	if cmd == nil {
		t.Fatal("comando menu não registrado")
	}
	if err := cmd.Execute(ctx); err != nil {
		t.Fatalf("menu: %v", err)
	}
	if fake.sentText == "" {
		t.Fatal("falha da lista interativa deveria cair no texto")
	}
}
