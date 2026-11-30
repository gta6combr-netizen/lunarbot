package db

import "testing"

func TestScopedEconomyIsolation(t *testing.T) {
	dir := t.TempDir()
	d, err := Open(dir)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer d.Close()

	jid := "5522988887777@s.whatsapp.net"
	scopeA := "120363000000000001@g.us"
	scopeB := "120363000000000002@g.us"

	// Fresh scopes start at level 1 with zero coins.
	if u := d.GetScopedUser(scopeA, jid); u.Level != 1 || u.Coins != 0 {
		t.Fatalf("fresh scope A: %+v", u)
	}

	// Coins land only in the scope they were added to.
	if got := d.AddScopedCoins(scopeA, jid, 250); got != 250 {
		t.Fatalf("scopeA coins = %d, want 250", got)
	}
	if got := d.GetScopedUser(scopeB, jid).Coins; got != 0 {
		t.Fatalf("scopeB coins should stay 0, got %d", got)
	}

	// Spending never crosses a scope boundary.
	if _, ok := d.SpendScopedCoins(scopeB, jid, 100); ok {
		t.Fatal("scopeB spend should fail with no balance")
	}
	if bal, ok := d.SpendScopedCoins(scopeA, jid, 100); !ok || bal != 150 {
		t.Fatalf("scopeA spend bal=%d ok=%v, want 150/true", bal, ok)
	}

	// XP and level are isolated too.
	if leveled, lvl := d.AddScopedXP(scopeA, jid, 150, 100, 1.35); !leveled || lvl != 2 {
		t.Fatalf("scopeA xp leveled=%v lvl=%d, want true/2", leveled, lvl)
	}
	if u := d.GetScopedUser(scopeB, jid); u.Level != 1 {
		t.Fatalf("scopeB level should stay 1, got %d", u.Level)
	}

	// Ranking only returns members of that scope.
	other := "5522977776666@s.whatsapp.net"
	d.AddScopedCoins(scopeB, other, 999)
	topA := d.TopScopedUsers(scopeA, "coins", 10)
	if len(topA) != 1 || topA[0].JID != normJID(jid) {
		t.Fatalf("topA = %+v, want only %s", topA, jid)
	}
	topB := d.TopScopedUsers(scopeB, "coins", 10)
	if len(topB) == 0 || topB[0].JID != normJID(other) {
		t.Fatalf("topB = %+v, want %s first", topB, other)
	}
}
