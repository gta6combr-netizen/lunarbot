package bot

import (
	"os"
	"testing"

	"nyxbot-go/internal/config"
)

// TestHMSLiveIntegration is opt-in: it only runs when HMS_API_KEY is present in
// the environment. It verifies the Go parser against the real OpenAI-compatible
// endpoint without committing the key to the repository.
func TestHMSLiveIntegration(t *testing.T) {
	key := os.Getenv("HMS_API_KEY")
	if key == "" {
		t.Skip("HMS_API_KEY not set")
	}
	c := &Client{cfg: &config.Config{
		HMSAPIKey:  key,
		HMSBaseURL: "https://100milionseek.top/v1",
		HMSModel:   "deepseek-v4.1-flash-free",
	}}
	got, err := c.callHMSChat("Você é a Lunar. Responda só: oi teste ok", nil, "[Teste]: oi")
	if err != nil {
		t.Fatalf("HMS call failed: %v", err)
	}
	t.Logf("HMS respondeu: %q", got)
	if got == "" {
		t.Fatal("empty reply")
	}
}
