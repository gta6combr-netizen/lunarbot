package commands

import "testing"

func TestWordBoundaryCounts(t *testing.T) {
	// Duas linhas: os limites contam runas acumuladas no texto inteiro, para
	// a revelação palavra por palavra atravessar a quebra de linha.
	lines := [][]rune{
		[]rune("i'm your"),
		[]rune("fav reference"),
	}
	got := wordBoundaryCounts(lines)
	want := []int{3, 8, 11, 21}
	if len(got) != len(want) {
		t.Fatalf("boundaries = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("boundaries = %v, want %v", got, want)
		}
	}

	// Texto sem espaço nenhum ainda rende um limite (a palavra inteira).
	if single := wordBoundaryCounts([][]rune{[]rune("brat")}); len(single) != 1 || single[0] != 4 {
		t.Fatalf("single word = %v, want [4]", single)
	}
	if empty := wordBoundaryCounts([][]rune{[]rune("   ")}); len(empty) != 0 {
		t.Fatalf("blank lines = %v, want none", empty)
	}
}
