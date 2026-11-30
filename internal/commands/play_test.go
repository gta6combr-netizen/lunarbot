package commands

import (
	"fmt"
	"testing"
)

func TestFormatViews(t *testing.T) {
	cases := map[int64]string{
		0:       "0",
		917:     "917",
		1000:    "1.000",
		232917:  "232.917",
		1234567: "1.234.567",
	}
	for in, want := range cases {
		if got := formatViews(in); got != want {
			t.Fatalf("formatViews(%d) = %q, quer %q", in, got, want)
		}
	}
}

func TestPlayCacheBounded(t *testing.T) {
	playCacheMu.Lock()
	playCacheBuf = map[string][]byte{}
	playCacheKeys = nil
	playCacheSize = 0
	playCacheMu.Unlock()

	for i := 0; i < playCacheMaxItems+5; i++ {
		playCachePut(fmt.Sprintf("k%d", i), []byte("x"))
	}
	playCacheMu.Lock()
	n := len(playCacheBuf)
	playCacheMu.Unlock()
	if n > playCacheMaxItems {
		t.Fatalf("cache passou do limite: %d itens", n)
	}
	if got := playCacheGet("k0"); got != nil {
		t.Fatal("chave antiga deveria ter sido evictada")
	}
	if got := playCacheGet(fmt.Sprintf("k%d", playCacheMaxItems+4)); got == nil {
		t.Fatal("chave recente deveria existir")
	}
}