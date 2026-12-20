package commands

import (
	"fmt"
	"testing"

	"go.mau.fi/whatsmeow/proto/waE2E"
)

func viewOnceImg() *waE2E.Message {
	return &waE2E.Message{ImageMessage: &waE2E.ImageMessage{}}
}

func TestUnwrapViewOnceAnyOrder(t *testing.T) {
	cases := map[string]*waE2E.Message{
		"plain": viewOnceImg(),
		"vo":    {ViewOnceMessageV2: &waE2E.FutureProofMessage{Message: viewOnceImg()}},
		"vo_ephemeral": {ViewOnceMessageV2: &waE2E.FutureProofMessage{
			Message: &waE2E.Message{EphemeralMessage: &waE2E.FutureProofMessage{Message: viewOnceImg()}},
		}},
		"ephemeral_vo": {EphemeralMessage: &waE2E.FutureProofMessage{
			Message: &waE2E.Message{ViewOnceMessage: &waE2E.FutureProofMessage{Message: viewOnceImg()}},
		}},
		"vo_voext": {ViewOnceMessage: &waE2E.FutureProofMessage{
			Message: &waE2E.Message{ViewOnceMessageV2Extension: &waE2E.FutureProofMessage{Message: viewOnceImg()}},
		}},
	}
	for name, msg := range cases {
		t.Run(name, func(t *testing.T) {
			inner := unwrapViewOnce(msg)
			if inner.GetImageMessage() == nil {
				t.Fatalf("esperava ImageMessage após unwrap, veio: %#v", inner)
			}
		})
	}
}

func TestUnwrapViewOnceNil(t *testing.T) {
	inner := unwrapViewOnce(nil)
	if inner == nil || inner.GetImageMessage() != nil {
		t.Fatalf("nil deve virar mensagem vazia sem panic, veio %#v", inner)
	}
}

func resetViewOnceCache(t *testing.T) {
	t.Helper()
	viewOnceCacheMu.Lock()
	viewOnceCache = map[string]*waE2E.Message{}
	viewOnceOrder = nil
	viewOnceCacheMu.Unlock()
	t.Cleanup(func() {
		viewOnceCacheMu.Lock()
		viewOnceCache = map[string]*waE2E.Message{}
		viewOnceOrder = nil
		viewOnceCacheMu.Unlock()
	})
}

func TestCacheViewOnceFiltersCommonMessages(t *testing.T) {
	resetViewOnceCache(t)
	// mensagem comum (sem wrapper view-once) não deve entrar no cache
	CacheViewOnce("plain", &waE2E.Message{ImageMessage: &waE2E.ImageMessage{}})
	viewOnceCacheMu.Lock()
	_, ok := viewOnceCache["plain"]
	n := len(viewOnceCache)
	viewOnceCacheMu.Unlock()
	if ok || n != 0 {
		t.Fatalf("mensagem não-view-once não deve ser cacheada (ok=%v n=%d)", ok, n)
	}

	// view-once com mídia deve entrar
	CacheViewOnce("vo1", &waE2E.Message{
		ViewOnceMessageV2: &waE2E.FutureProofMessage{Message: viewOnceImg()},
	})
	if GetCachedViewOnce("vo1") == nil {
		t.Fatal("view-once com mídia deveria ser cacheada")
	}
	// view-once também chega às vezes só com a flag na mídia (sem envelope)
	voFlag := true
	CacheViewOnce("flag", &waE2E.Message{ImageMessage: &waE2E.ImageMessage{ViewOnce: &voFlag}})
	if GetCachedViewOnce("flag") == nil {
		t.Fatal("mídia com flag viewOnce deveria ser cacheada")
	}
	if GetCachedViewOnce("") != nil {
		t.Fatal("id vazio não deve retornar nada")
	}
}

func TestCacheViewOnceEvictsOldestNotAll(t *testing.T) {
	resetViewOnceCache(t)
	vo := func() *waE2E.Message {
		return &waE2E.Message{
			ViewOnceMessageV2: &waE2E.FutureProofMessage{Message: viewOnceImg()},
		}
	}
	CacheViewOnce("vo1", vo())
	for i := 0; i < viewOnceCacheMax+10; i++ {
		CacheViewOnce(fmt.Sprintf("id%04d", i), vo())
	}
	viewOnceCacheMu.Lock()
	total := len(viewOnceCache)
	orderLen := len(viewOnceOrder)
	viewOnceCacheMu.Unlock()
	if total != viewOnceCacheMax || orderLen != viewOnceCacheMax {
		t.Fatalf("cache deveria ter %d entradas, tem %d (order %d)", viewOnceCacheMax, total, orderLen)
	}
	if GetCachedViewOnce("id0000") != nil {
		t.Fatal("entrada mais antiga deveria ter sido evictada individualmente")
	}
	if GetCachedViewOnce(fmt.Sprintf("id%04d", viewOnceCacheMax+9)) == nil {
		t.Fatal("entrada mais nova deveria permanecer")
	}
}

func TestQuotedOrCachedViewOncePrefersCache(t *testing.T) {
	resetViewOnceCache(t)
	quoted := &waE2E.Message{ImageMessage: &waE2E.ImageMessage{}}
	stanzaID := "abc"
	ctx := &Context{
		Message: &waE2E.Message{
			ExtendedTextMessage: &waE2E.ExtendedTextMessage{
				ContextInfo: &waE2E.ContextInfo{
					StanzaID:      &stanzaID,
					QuotedMessage: quoted,
				},
			},
		},
	}
	// sem cache: usa a citada
	if got, _ := quotedOrCachedViewOnce(ctx); got != quoted {
		t.Fatal("sem cache deveria usar a mensagem citada")
	}
	// com cache: o cache tem prioridade (a citada do view-once costuma vir vazia)
	cached := &waE2E.Message{
		ViewOnceMessageV2: &waE2E.FutureProofMessage{Message: viewOnceImg()},
	}
	CacheViewOnce("abc", cached)
	got, fromCache := quotedOrCachedViewOnce(ctx)
	if got == nil || got.GetViewOnceMessageV2() == nil || !fromCache {
		t.Fatalf("cache deveria ter prioridade sobre a citada (fromCache=%v), veio %#v", fromCache, got)
	}
}
