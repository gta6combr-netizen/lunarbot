package db

import (
	"testing"
)

func TestDBLifecycle(t *testing.T) {
	dir := t.TempDir()
	d, err := Open(dir)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer d.Close()

	jid := "5522999999999@s.whatsapp.net"
	u := d.GetUser(jid)
	if u.Level != 1 || u.Coins != 0 {
		t.Fatalf("unexpected initial user: %+v", u)
	}

	leveled, lvl := d.AddXP(jid, 150, 100, 1.35)
	if !leveled || lvl != 2 {
		t.Fatalf("expected level up to 2, got leveled=%v lvl=%d", leveled, lvl)
	}

	coins := d.AddCoins(jid, 250)
	if coins != 250 {
		t.Fatalf("expected 250 coins, got %d", coins)
	}

	// Group features & mutes & warns
	gid := "120363000000000000@g.us"
	_ = d.SetGroupFeature(gid, "antilink", true)
	if !d.GetGroupFeature(gid, "antilink") {
		t.Fatal("expected antilink to be true")
	}

	_ = d.SetMute(gid, jid, 0)
	if !d.IsMuted(gid, jid) {
		t.Fatal("expected user to be muted")
	}
	_ = d.RemoveMute(gid, jid)
	if d.IsMuted(gid, jid) {
		t.Fatal("expected user to be unmuted")
	}

	if c := d.AddWarn(gid, jid, "spam"); c != 1 {
		t.Fatalf("expected warn count 1, got %d", c)
	}
	if c := d.RemoveWarn(gid, jid); c != 0 {
		t.Fatalf("expected warn count 0, got %d", c)
	}

	// Lunar history & long-term memory
	d.AppendLunarHistory(gid, "user", "[Leo]: oi", 3)
	d.AppendLunarHistory(gid, "model", "oi leo", 3)
	d.AppendLunarHistory(gid, "user", "[Leo]: tudo bem?", 3)
	d.AppendLunarHistory(gid, "model", "tudo ótimo", 3)
	hist := d.GetLunarHistory(gid, 10)
	if len(hist) != 3 || hist[0].Content != "oi leo" || hist[2].Content != "tudo ótimo" {
		t.Fatalf("unexpected lunar history: %+v", hist)
	}

	total, chats, err := d.LunarHistoryStats(5)
	if err != nil {
		t.Fatalf("history stats failed: %v", err)
	}
	if total < 3 {
		t.Fatalf("history total = %d, want at least 3", total)
	}
	if len(chats) == 0 || chats[0].ChatID != gid {
		t.Fatalf("history stats must report the chat, got %+v", chats)
	}

	_ = d.AddLunarMemory("user:"+jid, "gosta de rock")
	_ = d.AddLunarMemory("user:"+jid, "mora no RJ")
	mems := d.GetLunarMemories("user:"+jid, 10)
	if len(mems) != 2 {
		t.Fatalf("expected 2 memories, got %d", len(mems))
	}
	if n, err := d.DeleteLunarMemory("user:"+jid, "rock"); err != nil || n != 1 {
		t.Fatalf("expected 1 deleted memory, got %d (err=%v)", n, err)
	}
	if got := d.rebind("SELECT * FROM x WHERE a = ? AND b = ?"); got != "SELECT * FROM x WHERE a = ? AND b = ?" {
		t.Fatalf("sqlite rebind changed query: %s", got)
	}
	d.isPostgres = true
	if got := d.rebind("SELECT * FROM x WHERE a = ? AND b = ?"); got != "SELECT * FROM x WHERE a = $1 AND b = $2" {
		t.Fatalf("postgres rebind failed: %s", got)
	}
}

func TestAntifloodDefaultsOn(t *testing.T) {
	d, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer d.Close()

	gid := "120363000000000000@g.us"
	for _, feature := range []string{"antiflood", "antitodos"} {
		if !d.GetGroupFeature(gid, feature) {
			t.Fatalf("%s must be enabled by default", feature)
		}
		// An explicit off must still be respected.
		_ = d.SetGroupFeature(gid, feature, false)
		if d.GetGroupFeature(gid, feature) {
			t.Fatalf("explicit %s=off must be respected", feature)
		}
	}
}

func TestSimiLearningAndSearch(t *testing.T) {
	d, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer d.Close()

	gid := "120363000000000000@g.us"
	other := "120363000000000001@g.us"

	_ = d.LearnSimiPair(gid, "bom dia", "bom dia, tudo bem?")
	_ = d.LearnSimiPair(gid, "bom dia", "dia bom demais")
	_ = d.LearnSimiPair(gid, "qual a boa", "a boa é dormir")

	// Duplicated pair must not inflate the count.
	_ = d.LearnSimiPair(gid, "bom dia", "bom dia, tudo bem?")
	if n := d.CountSimiPairs(gid); n != 3 {
		t.Fatalf("pairs = %d, want 3", n)
	}

	if got := d.SimiSearch(gid, "BOM DIA"); got == "" {
		t.Fatal("exact match must be case-insensitive")
	}
	if got := d.SimiSearch(gid, "qual a boa"); got != "a boa é dormir" {
		t.Fatalf("exact reply = %q", got)
	}
	// Partial: input contains a known prompt.
	if got := d.SimiSearch(gid, "e ai, bom dia pra voces"); got == "" {
		t.Fatal("partial match must find the known prompt")
	}
	// Keyword fallback needs two useful words.
	if got := d.SimiSearch(gid, "bom dia galera"); got == "" {
		t.Fatal("keyword match must find a reply")
	}
	if got := d.SimiSearch(gid, "assunto aleatorio sem relacao"); got != "" {
		t.Fatalf("unrelated text must not match, got %q", got)
	}

	// Isolation between groups.
	if got := d.SimiSearch(other, "bom dia"); got != "" {
		t.Fatalf("other group must be isolated, got %q", got)
	}

	if err := d.ClearSimi(gid); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if n := d.CountSimiPairs(gid); n != 0 {
		t.Fatalf("after clear pairs = %d", n)
	}
}

func TestBannedWords(t *testing.T) {
	d, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer d.Close()

	gid := "120363000000000000@g.us"
	if got := d.MatchBannedWord(gid, "texto qualquer"); got != "" {
		t.Fatalf("empty filter must not match, got %q", got)
	}

	_ = d.AddBannedWord(gid, "Palavrão")
	_ = d.AddBannedWord(gid, "spam")
	if words := d.ListBannedWords(gid); len(words) != 2 {
		t.Fatalf("words = %v", words)
	}
	if got := d.MatchBannedWord(gid, "isso é um PALAVRÃO mesmo"); got != "palavrão" {
		t.Fatalf("match must be case-insensitive, got %q", got)
	}
	if got := d.MatchBannedWord(gid, "mensagem limpa"); got != "" {
		t.Fatalf("clean text must not match, got %q", got)
	}

	_ = d.RemoveBannedWord(gid, "palavrão")
	if got := d.MatchBannedWord(gid, "PALAVRÃO"); got != "" {
		t.Fatalf("removed word must stop matching, got %q", got)
	}
}
