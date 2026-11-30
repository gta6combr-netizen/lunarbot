package commands

import (
	"fmt"
	"strings"
	"testing"
	"time"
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

func TestPlayInfoCard(t *testing.T) {
	meta := ytMeta{
		Title:       "Carolina Deslandes - FEIA - Unplugged",
		Published:   "há 1 ano",
		Duration:    "2:48",
		Views:       "1.473.211",
		Description: "Vídeo Oficial",
	}
	card := playInfoCard("𝐁𝐎𝐀 𝐓𝐀𝐑𝐃𝐄", "R7", meta)
	for _, want := range []string{
		"𝐁𝐎𝐀 𝐓𝐀𝐑𝐃𝐄",
		"↳ 『 @R7 』 - ♪",
		"𝚒𝚗𝚏𝚘𝚛𝚖𝚊çõ𝚎𝚜",
		"⋮ ⌗ ┆🎯 Título › Carolina Deslandes - FEIA - Unplugged",
		"⋮ ⌗ ┆📅 Postado › há 1 ano",
		"⋮ ⌗ ┆⏱️ Duração › 2:48",
		"⋮ ⌗ ┆🧩 Views › 1.473.211 visualizações",
		"⋮ ⌗ ┆📝 Descrição › Vídeo Oficial",
	} {
		if !strings.Contains(card, want) {
			t.Fatalf("card sem %q:\n%s", want, card)
		}
	}
	if strings.Contains(card, "Canal:") {
		t.Fatalf("card não deve usar o layout antigo:\n%s", card)
	}
	if strings.HasSuffix(card, "\n") {
		t.Fatal("card não deve terminar com quebra de linha")
	}
}

func TestHumanAge(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	cases := map[string]string{
		"2026-11-30": "hoje",
		"2026-11-29": "há 1 dia",
		"2026-11-25": "há 5 dias",
		"2026-11-16": "há 2 semanas",
		"2026-10-10": "há 1 mês",
		"2025-11-30": "há 1 ano",
		"2024-01-01": "há 2 anos",
		"":           "",
		"lixo":       "",
	}
	for in, want := range cases {
		if got := humanAge(in, now); got != want {
			t.Fatalf("humanAge(%q) = %q, quer %q", in, got, want)
		}
	}
}

func TestPlayGreeting(t *testing.T) {
	cases := map[int]string{
		6:  "𝐁𝐎𝐌 𝐃𝐈𝐀",
		13: "𝐁𝐎𝐀 𝐓𝐀𝐑𝐃𝐄",
		20: "𝐁𝐎𝐀 𝐍𝐎𝐈𝐓𝐄",
		2:  "𝐁𝐎𝐀 𝐍𝐎𝐈𝐓𝐄",
	}
	for hour, want := range cases {
		got := playGreeting(time.Date(2026, 11, 30, hour, 0, 0, 0, time.UTC))
		if got != want {
			t.Fatalf("playGreeting(%dh) = %q, quer %q", hour, got, want)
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
