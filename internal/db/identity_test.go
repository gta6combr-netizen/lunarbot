package db

import (
	"testing"
)

func TestLearnIdentityTracksChanges(t *testing.T) {
	d, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer d.Close()

	lid := "8049490182258@lid"
	pn := "559491639497@s.whatsapp.net"

	if got := d.PNForLID(lid); got != "" {
		t.Fatalf("unknown lid resolved to %q", got)
	}
	if !d.LearnIdentity(lid, pn) {
		t.Fatal("first learn should report a change")
	}
	if d.LearnIdentity(lid, pn) {
		t.Fatal("repeating the same pair should not report a change")
	}
	if got := d.PNForLID(lid); got != pn {
		t.Fatalf("PNForLID = %q, want %q", got, pn)
	}
	// Junk addresses never enter the map.
	if d.LearnIdentity(pn, lid) || d.LearnIdentity("", "") {
		t.Fatal("invalid pairs must be rejected")
	}
	if pairs := d.IdentityPairs(); len(pairs) != 1 {
		t.Fatalf("pairs = %+v, want 1", pairs)
	}
}

func TestMergeIdentityFoldsDuplicateRankRows(t *testing.T) {
	d, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer d.Close()

	lid := "8049490182258@lid"
	pn := "559491639497@s.whatsapp.net"
	scope := "120363000000000001@g.us"

	// Same person split across two addresses: the LID accumulated the XP.
	lidUser := d.GetScopedUser(scope, lid)
	lidUser.Nome = "Ryanderson"
	lidUser.Coins = 400
	lidUser.XP = 30
	lidUser.Level = 200
	lidUser.Wins = 3
	_ = d.SaveScopedUser(scope, lidUser)

	pnUser := d.GetScopedUser(scope, pn)
	pnUser.Nome = "Ryanderson"
	pnUser.Coins = 100
	pnUser.Level = 2
	_ = d.SaveScopedUser(scope, pnUser)

	if top := d.TopScopedUsers(scope, "level", 10); len(top) != 2 {
		t.Fatalf("precondition: want 2 duplicated rows, got %d", len(top))
	}

	if err := d.MergeIdentity(lid, pn); err != nil {
		t.Fatalf("MergeIdentity failed: %v", err)
	}

	top := d.TopScopedUsers(scope, "level", 10)
	if len(top) != 1 {
		t.Fatalf("after merge want 1 row, got %d (%+v)", len(top), top)
	}
	got := top[0]
	if got.JID != pn {
		t.Fatalf("merged row is %s, want %s", got.JID, pn)
	}
	if got.Coins != 500 || got.Level != 200 || got.Wins != 3 || got.XP != 30 {
		t.Fatalf("merged values = %+v, want coins=500 level=200 wins=3 xp=30", got)
	}
	if n := d.PNForLID(lid); n != pn {
		t.Fatalf("PNForLID after merge = %q", n)
	}

	// Idempotent: a second pass changes nothing.
	if err := d.MergeIdentity(lid, pn); err != nil {
		t.Fatalf("second MergeIdentity failed: %v", err)
	}
	if after := d.GetScopedUser(scope, pn); after.Coins != 500 || after.Level != 200 {
		t.Fatalf("merge is not idempotent: %+v", after)
	}
}

func TestScopedCoinsFollowLearnedIdentity(t *testing.T) {
	d, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer d.Close()

	lid := "8049490182258@lid"
	pn := "559491639497@s.whatsapp.net"
	scope := "120363000000000001@g.us"

	// A menção chega como LID: o crédito tem de cair na linha do telefone,
	// senão o alvo vê saldo zero ao comprar na loja.
	d.LearnIdentity(lid, pn)
	if got := d.AddScopedCoins(scope, lid, 1000000); got != 1000000 {
		t.Fatalf("coin credit = %d, want 1000000", got)
	}
	if bal := d.GetScopedUser(scope, pn).Coins; bal != 1000000 {
		t.Fatalf("balance seen via PN = %d, want 1000000", bal)
	}
	if bal, ok := d.SpendScopedCoins(scope, pn, 2000); !ok || bal != 998000 {
		t.Fatalf("purchase via PN bal=%d ok=%v, want 998000/true", bal, ok)
	}
	// E o LID, por tabela, enxerga o mesmo saldo.
	if bal := d.GetScopedUser(scope, lid).Coins; bal != 998000 {
		t.Fatalf("balance seen via LID = %d, want 998000", bal)
	}
}

func TestMergeIdentityMergesSideTables(t *testing.T) {
	d, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer d.Close()

	lid := "8049490182258@lid"
	pn := "559491639497@s.whatsapp.net"
	scope := "120363000000000001@g.us"

	// A mute exists only on the LID row: it must follow the person.
	_ = d.SetMute(scope, lid, 0)
	// Warns exist on both: counts add up.
	_ = d.AddWarn(scope, lid, "flood")
	_ = d.AddWarn(scope, pn, "link")
	// Only the LID is allowed to be a dono.
	_ = d.AddDono(lid)

	if err := d.MergeIdentity(lid, pn); err != nil {
		t.Fatalf("MergeIdentity failed: %v", err)
	}

	if !d.IsMuted(scope, pn) {
		t.Fatal("mute did not follow the identity")
	}
	if c := d.ListWarns(scope)[pn].Count; c != 2 {
		t.Fatalf("warns = %d, want 2", c)
	}
	if !d.IsDonoExtra(pn) {
		t.Fatal("dono flag did not follow the identity")
	}
	// O LID continua sendo aceito como apelido do telefone, mas a linha real
	// passou a ser a única gravada.
	if donos := d.ListDonos(); len(donos) != 1 || donos[0] != pn {
		t.Fatalf("donos = %v, want only %s", donos, pn)
	}
	if got := d.LIDsWithRecords(); len(got) != 0 {
		t.Fatalf("LIDsWithRecords = %v, want none", got)
	}
}
