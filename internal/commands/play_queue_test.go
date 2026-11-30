package commands

import (
	"strings"
	"sync"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/types/events"
)

// queueFakeBot only records the reply text; waitPlaySlot uses nothing else.
type queueFakeBot struct {
	BotAPI
	mu   sync.Mutex
	text string
}

func (f *queueFakeBot) ReplyText(_ *events.Message, text string) error {
	f.mu.Lock()
	f.text = text
	f.mu.Unlock()
	return nil
}

func (f *queueFakeBot) reply() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.text
}

func TestPlaySlotQueue(t *testing.T) {
	// Leave the global slot and counter clean no matter what ran before.
	for len(playSlot) > 0 {
		<-playSlot
	}
	playWaiting.Store(0)

	fake := &queueFakeBot{}
	ctx := &Context{Bot: fake}

	// First caller takes the slot immediately and gets no queue note.
	release, err := waitPlaySlot(ctx)
	if err != nil {
		t.Fatalf("primeiro slot: %v", err)
	}
	if got := fake.reply(); got != "" {
		t.Fatalf("primeiro pedido não deveria avisar fila: %q", got)
	}

	// Second caller queues and must post a heads-up with its position.
	type slotResult struct{ release func() }
	second := make(chan slotResult, 1)
	go func() {
		rel, err := waitPlaySlot(ctx)
		if err != nil {
			t.Errorf("segundo slot: %v", err)
			second <- slotResult{}
			return
		}
		second <- slotResult{release: rel}
	}()

	deadline := time.Now().Add(2 * time.Second)
	for fake.reply() == "" {
		if time.Now().After(deadline) {
			t.Fatal("pedido enfileirado não avisou a fila")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := fake.reply(); !strings.Contains(got, "1º da fila") {
		t.Fatalf("aviso de fila inesperado: %q", got)
	}

	// Freeing the slot lets the queued caller through.
	release()
	var res slotResult
	select {
	case res = <-second:
	case <-time.After(2 * time.Second):
		t.Fatal("pedido enfileirado não recebeu o slot")
	}
	if res.release == nil {
		t.Fatal("pedido enfileirado falhou")
	}
	res.release()

	if n := playWaiting.Load(); n != 0 {
		t.Fatalf("contador da fila = %d, quer 0", n)
	}
	if len(playSlot) != 0 {
		t.Fatalf("slot ficou preso: %d", len(playSlot))
	}
}

func TestPlayCacheKey(t *testing.T) {
	if got := playCacheKey("abc12345678", "qualquer coisa"); got != "v:abc12345678" {
		t.Fatalf("chave com video id = %q", got)
	}
	if got := playCacheKey("", "back to black"); got != "q:back to black" {
		t.Fatalf("chave por busca = %q", got)
	}
}
