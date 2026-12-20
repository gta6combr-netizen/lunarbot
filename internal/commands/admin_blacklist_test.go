package commands

import (
	"errors"
	"strings"
	"testing"

	"nyxbot-go/internal/db"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

type blacklistTestBot struct {
	BotAPI
	sentText      string
	mentions      []string
	removeErr     error
	removeCalls   int
	removedGroup  types.JID
	removedMember types.JID
}

func (b *blacklistTestBot) Raw() *whatsmeow.Client { return nil }

func (b *blacklistTestBot) ReplyText(_ *events.Message, text string) error {
	b.sentText = text
	return nil
}

func (b *blacklistTestBot) SendText(_ types.JID, text string, mentions ...string) error {
	b.sentText = text
	b.mentions = append([]string(nil), mentions...)
	return nil
}

func (b *blacklistTestBot) RemoveGroupParticipant(chat, user types.JID) error {
	b.removeCalls++
	b.removedGroup = chat
	b.removedMember = user
	return b.removeErr
}

func TestBlacklistAddStopsIfBlacklistCannotBeSaved(t *testing.T) {
	database, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	if err := database.Close(); err != nil {
		t.Fatalf("db.Close: %v", err)
	}

	registry := NewRegistry()
	registerAdmin(registry)
	bot := &blacklistTestBot{}
	ctx := &Context{
		Bot:        bot,
		DB:         database,
		Registry:   registry,
		From:       types.NewJID("120363000000000000-123456", types.GroupServer),
		Sender:     types.NewJID("5511888888888", types.DefaultUserServer),
		IsGroup:    true,
		IsAdmin:    true,
		IsBotAdmin: true,
		Args:       []string{"add", "5511999999999"},
	}

	if err := registry.Get("blacklist").Execute(ctx); err != nil {
		t.Fatalf("blacklist add: %v", err)
	}
	if bot.removeCalls != 0 {
		t.Fatalf("removal called %d times after database write failed, want 0", bot.removeCalls)
	}
	if !strings.Contains(bot.sentText, "Não consegui salvar") || !strings.Contains(bot.sentText, "não tentei removê-lo") {
		t.Fatalf("unexpected response after database failure: %q", bot.sentText)
	}
}

func TestBlacklistAddReportsRemovalOutcome(t *testing.T) {
	const targetNumber = "5511999999999"
	group := types.NewJID("120363000000000000-123456", types.GroupServer)
	target := types.NewJID(targetNumber, types.DefaultUserServer)

	tests := []struct {
		name          string
		isBotAdmin    bool
		removeErr     error
		wantCalls     int
		wantInMessage []string
	}{
		{
			name:          "removed successfully",
			isBotAdmin:    true,
			wantCalls:     1,
			wantInMessage: []string{"adicionado à blacklist", "removido do grupo"},
		},
		{
			name:          "API rejects removal",
			isBotAdmin:    true,
			removeErr:     errors.New("not-authorized"),
			wantCalls:     1,
			wantInMessage: []string{"adicionado à blacklist", "tentativa de remoção falhou", "not-authorized", "continua registrada"},
		},
		{
			name:          "bot is not admin",
			isBotAdmin:    false,
			wantCalls:     0,
			wantInMessage: []string{"adicionado à blacklist", "não foi removido", "bot não é administrador", "repita `.blacklist add`"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			database, err := db.Open(t.TempDir())
			if err != nil {
				t.Fatalf("db.Open: %v", err)
			}
			t.Cleanup(func() { _ = database.Close() })

			registry := NewRegistry()
			registerAdmin(registry)
			bot := &blacklistTestBot{removeErr: tt.removeErr}
			ctx := &Context{
				Bot:        bot,
				DB:         database,
				Registry:   registry,
				From:       group,
				Sender:     types.NewJID("5511888888888", types.DefaultUserServer),
				IsGroup:    true,
				IsAdmin:    true,
				IsBotAdmin: tt.isBotAdmin,
				Args:       []string{"add", targetNumber},
			}

			cmd := registry.Get("blacklist")
			if cmd == nil {
				t.Fatal("blacklist command was not registered")
			}
			if err := cmd.Execute(ctx); err != nil {
				t.Fatalf("blacklist add: %v", err)
			}

			if got := bot.removeCalls; got != tt.wantCalls {
				t.Fatalf("removal call count = %d, want %d", got, tt.wantCalls)
			}
			if tt.wantCalls > 0 && (bot.removedGroup.String() != group.String() || bot.removedMember.String() != target.String()) {
				t.Fatalf("removal request = (%s, %s), want (%s, %s)", bot.removedGroup, bot.removedMember, group, target)
			}
			if !database.IsBlacklisted(group.String(), target.String()) {
				t.Fatal("target should remain stored in the blacklist regardless of immediate removal outcome")
			}
			for _, want := range tt.wantInMessage {
				if !strings.Contains(bot.sentText, want) {
					t.Errorf("response %q does not contain %q", bot.sentText, want)
				}
			}
			if len(bot.mentions) != 1 || bot.mentions[0] != target.String() {
				t.Errorf("mentions = %v, want [%s]", bot.mentions, target)
			}
		})
	}
}
