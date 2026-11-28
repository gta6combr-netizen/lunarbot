package commands

import "testing"

func TestSanitizePlayTerm(t *testing.T) {
	cases := []struct{ in, want string }{
		{"  Matue - Vazio  ", "Matue - Vazio"},
		{"musica; rm -rf /", "musica rm -rf /"},
		{"oi$(whoami)", "oi(whoami)"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := sanitizePlayTerm(tc.in); got != tc.want {
			t.Errorf("sanitizePlayTerm(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
