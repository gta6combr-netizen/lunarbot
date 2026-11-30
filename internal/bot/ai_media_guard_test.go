package bot

import (
	"testing"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types/events"
)

// A shared song must not turn into a .play. This is the regression that made
// Lunar post a card titled "Áudio do YouTube" right after someone sent music.
func TestAIDownloadBlockedOnSharedAudio(t *testing.T) {
	evt := &events.Message{Message: &waE2E.Message{AudioMessage: &waE2E.AudioMessage{}}}
	if !aiDownloadBlocked(evt, "Essa e predada em", "play") {
		t.Fatal("play should be blocked when the member only shared an audio")
	}
}

func TestAIDownloadAllowedWhenAsked(t *testing.T) {
	evt := &events.Message{Message: &waE2E.Message{AudioMessage: &waE2E.AudioMessage{}}}
	cases := []string{
		"lunar toca essa no youtube",
		"baixa essa pra mim",
		"quero ouvir no fone",
		"olha https://youtu.be/dQw4w9WgXcQ",
	}
	for _, body := range cases {
		if aiDownloadBlocked(evt, body, "play") {
			t.Fatalf("explicit request %q must still play", body)
		}
	}
}

func TestAIDownloadAllowedOnPlainText(t *testing.T) {
	evt := &events.Message{Message: &waE2E.Message{Conversation: strPtr("toca um pagode")}}
	if aiDownloadBlocked(evt, "toca um pagode", "play") {
		t.Fatal("text messages are not media shares")
	}
	if aiDownloadBlocked(evt, "boa noite", "marcar") {
		t.Fatal("non-download commands are never blocked")
	}
}

func strPtr(s string) *string { return &s }
