package commands

import (
	"strings"
	"testing"

	"nyxbot-go/internal/config"
	"nyxbot-go/internal/db"

	"go.mau.fi/whatsmeow/types"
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
