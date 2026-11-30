package commands

import "testing"

func TestParseGiveAmount(t *testing.T) {
	cases := []struct {
		args []string
		want int64
		ok   bool
	}{
		{[]string{"1000"}, 1000, true},
		{[]string{"1.000"}, 1000, true},
		{[]string{"50", "@5511999999999"}, 50, true},
		{[]string{"@5511999999999", "25"}, 25, true},
		{[]string{"5511999999999", "80"}, 80, true},
		{[]string{"abc"}, 0, false},
		{nil, 0, false},
	}
	for _, c := range cases {
		got, ok := parseGiveAmount(&Context{Args: c.args})
		if ok != c.ok || got != c.want {
			t.Fatalf("parseGiveAmount(%v) = (%d, %v), quer (%d, %v)", c.args, got, ok, c.want, c.ok)
		}
	}
}
