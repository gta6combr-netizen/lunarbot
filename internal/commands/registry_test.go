package commands

import (
	"testing"

	"nyxbot-go/internal/config"
)

func TestRegistryAndPermissions(t *testing.T) {
	reg := NewRegistry()
	RegisterAll(reg)

	if len(reg.AllUnique()) < 80 {
		t.Fatalf("expected >=80 commands, got %d", len(reg.AllUnique()))
	}

	if reg.Get("menu") == nil || reg.Get("ajuda") == nil {
		t.Fatal("expected menu and alias ajuda to resolve")
	}
	if reg.Get("s") == nil || reg.Get("sticker") == nil {
		t.Fatal("expected sticker and alias s to resolve")
	}
	if reg.Get("limparcontexto") == nil || reg.Get("resetcontexto") != reg.Get("limparcontexto") {
		t.Fatal("expected group-context reset command and alias to resolve")
	}

	cfg := &config.Config{CooldownPadrao: 3}
	resetCtx := &Context{Config: cfg, IsGroup: true}
	resetCommand := reg.Get("limparcontexto")
	if ok, _ := reg.CanRun(resetCommand, resetCtx); ok {
		t.Fatal("non-admin should not clear the group's Lunar context")
	}
	resetCtx.IsAdmin = true
	resetCtx.IsGroup = false
	if ok, _ := reg.CanRun(resetCommand, resetCtx); ok {
		t.Fatal("the context reset must be group-only")
	}
	resetCtx.IsGroup = true
	if ok, reason := reg.CanRun(resetCommand, resetCtx); !ok {
		t.Fatalf("group admin should be allowed to clear context, got: %s", reason)
	}

	ctx := &Context{Config: cfg, IsGroup: true, IsDono: false, IsAdmin: false}
	if ok, _ := reg.CanRun(reg.Get("ban"), ctx); ok {
		t.Fatal("non-admin should not run ban")
	}
	ctx.IsAdmin = true
	ctx.IsBotAdmin = true
	if ok, reason := reg.CanRun(reg.Get("ban"), ctx); !ok {
		t.Fatalf("admin should run ban, got: %s", reason)
	}

	ban := reg.Get("ban")
	if ban.OnlyGroup || ban.NeedBotAdmin {
		t.Fatal("ban must perform its group/private checks in the handler so it can retain group use and support the owner's explicit private route")
	}
	privateOwner := &Context{Config: cfg, IsDono: true}
	if ok, reason := reg.CanRun(ban, privateOwner); !ok {
		t.Fatalf("bot owner should be allowed to reach the private-ban validation, got: %s", reason)
	}
	privateNonOwner := &Context{Config: cfg}
	if ok, _ := reg.CanRun(ban, privateNonOwner); ok {
		t.Fatal("a non-owner must not reach the private-ban action")
	}
}
