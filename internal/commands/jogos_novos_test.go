package commands

import "testing"

func TestMinadoNewAndReveal(t *testing.T) {
	b := minadoNew(8, 12, "medio")
	if b.Size != 8 || len(b.Cells) != 64 {
		t.Fatalf("board = %dx%d", b.Size, len(b.Cells))
	}
	mines := 0
	for _, c := range b.Cells {
		if c == -1 {
			mines++
		}
	}
	if mines != 12 {
		t.Fatalf("mines = %d, want 12", mines)
	}
	// Every non-mine number must equal its neighbour mine count.
	for i, c := range b.Cells {
		if c == -1 {
			continue
		}
		want := 0
		for _, n := range minadoNeighbours(b, i) {
			if b.Cells[n] == -1 {
				want++
			}
		}
		if c != want {
			t.Fatalf("cell %d = %d, want %d", i, c, want)
		}
	}
	// Opening a safe cell must not blow up and must reveal at least itself.
	safe := -1
	for i, c := range b.Cells {
		if c != -1 {
			safe = i
			break
		}
	}
	hit, _ := minadoReveal(b, safe)
	if hit {
		t.Fatal("safe cell reported a mine")
	}
	if !b.Revealed[safe] {
		t.Fatal("safe cell was not revealed")
	}
}

func TestMinadoParseCoord(t *testing.T) {
	cases := []struct {
		in   string
		size int
		want int
		ok   bool
	}{
		{"A1", 8, 0, true},
		{"H8", 8, 63, true},
		{"1A", 8, 0, true},
		{"b2", 8, 9, true},
		{"Z9", 8, 0, false},
		{"", 8, 0, false},
	}
	for _, c := range cases {
		got, ok := minadoParseCoord(c.in, c.size)
		if ok != c.ok || (ok && got != c.want) {
			t.Fatalf("parse(%q) = %d,%v want %d,%v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestMinadoWonWhenAllSafeRevealed(t *testing.T) {
	b := minadoNew(4, 2, "facil")
	for i, c := range b.Cells {
		if c != -1 {
			b.Revealed[i] = true
		}
	}
	if !minadoWon(b) {
		t.Fatal("board with all safe cells revealed must count as won")
	}
}

func TestAkinatorFiltersByAnswer(t *testing.T) {
	s := akiCreate("g", "u")
	// Ask a question and answer "yes" to "is it anime?".
	s.Asked[0] = true // first question in the list is the anime trait
	step := akiAnswer(s, 1)
	if step.Finished {
		t.Fatalf("unexpected finish after first answer: %s", step.Text)
	}
	if len(s.Candidates) == 0 || len(s.Candidates) >= len(akinatorChars) {
		t.Fatalf("candidates not filtered: %d", len(s.Candidates))
	}
	for _, ci := range s.Candidates {
		if !akinatorChars[ci].Tags["anime"] {
			t.Fatalf("%s is not anime but survived the filter", akinatorChars[ci].Name)
		}
	}
}

func TestAkinatorWrongGuessDropsCandidate(t *testing.T) {
	s := akiCreate("g", "u")
	s.Candidates = []int{0, 1}
	s.Pending = 0
	before := len(s.Candidates)
	step := akiAnswer(s, 2)
	if step.Finished {
		t.Fatalf("should keep trying, got finish: %s", step.Text)
	}
	if len(s.Candidates) >= before {
		t.Fatalf("wrong guess did not drop a candidate: %d", len(s.Candidates))
	}
}

func TestGarticMatchIgnoresAccentsAndCase(t *testing.T) {
	if !garticMatch("LÂMPADA", "lampada") {
		t.Fatal("accented guess must match")
	}
	if !garticMatch("  Pizza ", "pizza") {
		t.Fatal("spaces/case must not block a match")
	}
	if garticMatch("pizza", "banana") {
		t.Fatal("different words must not match")
	}
}

func TestGarticStartRoundGivesDrawerAWord(t *testing.T) {
	g := garticRooms()
	g.Active = true
	g.Players["a@s"] = "Ana"
	g.Players["b@s"] = "Bia"
	g.Order = []string{"a@s", "b@s"}
	g.MaxRounds = 4
	msg := garticStartRound(g, nil)
	if g.Word == "" || g.Drawer == "" {
		t.Fatalf("round not initialised: word=%q drawer=%q", g.Word, g.Drawer)
	}
	if len([]rune(g.Word)) < 3 {
		t.Fatalf("word too short: %q", g.Word)
	}
	if msg == "" {
		t.Fatal("round announcement is empty")
	}
}
