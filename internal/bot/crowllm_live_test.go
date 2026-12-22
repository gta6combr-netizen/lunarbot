package bot

import (
	"os"
	"testing"

	"nyxbot-go/internal/config"
)

// TestCrowLLMLiveIntegration is opt-in: it only runs when CROWLLM_API_KEY is
// present in the environment. It verifies the Go parser against the real
// OpenAI-compatible endpoint without committing the key to the repository.
func TestCrowLLMLiveIntegration(t *testing.T) {
	key := os.Getenv("CROWLLM_API_KEY")
	if key == "" {
		t.Skip("CROWLLM_API_KEY not set")
	}
	c := &Client{cfg: &config.Config{
		CrowLLMAPIKey:  key,
		CrowLLMBaseURL: "https://crowllm.com/v1",
		CrowLLMModel:   "nemotron-3.5-lightning-30b-a3b:free",
	}}
	got, err := c.callCrowLLMChat("Você é a Lunar. Responda só: oi teste ok", nil, "[Teste]: oi", nil, "")
	if err != nil {
		t.Fatalf("CrowLLM call failed: %v", err)
	}
	t.Logf("CrowLLM respondeu: %q", got)
	if got == "" {
		t.Fatal("empty reply")
	}
}
