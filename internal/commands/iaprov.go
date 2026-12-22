package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"nyxbot-go/internal/httpx"
)

var iaHTTP = httpx.Client(45 * time.Second)

// callTokenHarborText queries one OpenAI-compatible model and returns its text
// content. reasoning_content is ignored on purpose.
func callTokenHarborText(baseURL, apiKey, model, prompt string) (string, error) {
	if apiKey == "" {
		return "", fmt.Errorf("TOKENHARBOR_API_KEY não configurada")
	}
	base, err := validatePublicURL(strings.TrimRight(baseURL, "/") + "/chat/completions")
	if err != nil {
		return "", err
	}
	body, err := json.Marshal(map[string]any{
		"model":    model,
		"messages": []map[string]string{{"role": "user", "content": prompt}},
	})
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base.String(), bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := iaHTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		snippet := string(raw[:min(len(raw), 200)])
		if strings.Contains(snippet, "wallet balance") || strings.Contains(snippet, "No active plan") {
			return "", fmt.Errorf("modelo *%s* exige plano/saldo no TokenHarbor", model)
		}
		return "", fmt.Errorf("HTTP %d: %s", resp.StatusCode, snippet)
	}
	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", err
	}
	if len(parsed.Choices) == 0 || strings.TrimSpace(parsed.Choices[0].Message.Content) == "" {
		return "", fmt.Errorf("resposta vazia do modelo")
	}
	return strings.TrimSpace(parsed.Choices[0].Message.Content), nil
}

func registerIAProviders(r *Registry) {
	// Only models that are actually usable on the account are exposed. The
	// others (claude/gpt/mistral/...) need a paid plan and would be dead menu
	// entries.
	r.Register(&Command{
		Name: "deepseek", Category: "ia",
		Description: "Pergunta ao DeepSeek via TokenHarbor",
		Usage:       ".deepseek <pergunta>",
		Cooldown:    5,
		Execute: func(ctx *Context) error {
			prompt := strings.TrimSpace(ctx.Q)
			if prompt == "" {
				return ctx.Reply("❗ Use: *" + ctx.Prefix + "deepseek <pergunta>*")
			}
			model := os.Getenv("IA_MODEL_DEEPSEEK")
			if model == "" {
				model = "deepseek-v4.1-flash:free"
			}
			if ctx.Config.TokenHarborAPIKey == "" {
				return ctx.Reply("⚙️ Configure *TOKENHARBOR_API_KEY* no servidor para usar este comando.")
			}
			ctx.React("⏳")
			reply, err := callTokenHarborText(ctx.Config.TokenHarborBaseURL, ctx.Config.TokenHarborAPIKey, model, prompt)
			if err != nil {
				return ctx.Reply("❌ " + err.Error())
			}
			ctx.React("✅")
			return ctx.Reply(reply)
		},
	})

	r.Register(&Command{
		Name: "iaprov", Aliases: []string{"iaprovedores"}, Category: "ia",
		Description: "Mostra quais provedores de IA estão configurados",
		Execute: func(ctx *Context) error {
			lines := func(on bool, name string) string {
				if on {
					return "✅ " + name + "\n"
				}
				return "❌ " + name + "\n"
			}
			var sb strings.Builder
			sb.WriteString("🤖 *Provedores de IA*\n\n")
			sb.WriteString(lines(ctx.Config.CrowLLMAPIKey != "", "CrowLLM (chat principal)"))
			if ctx.Config.CrowLLMAPIKey != "" {
				textModel := strings.TrimSpace(ctx.Config.CrowLLMModel)
				if textModel == "" {
					textModel = "nemotron-3.5-lightning-30b-a3b:free"
				}
				visionModel := strings.TrimSpace(ctx.Config.CrowLLMVisionModel)
				if visionModel == "" {
					visionModel = "glm-4.6v-flash:free"
				}
				sb.WriteString("   texto: " + textModel + "\n")
				sb.WriteString("   visão: " + visionModel + "\n")
			}
			sb.WriteString(lines(ctx.Config.GeminiAPIKey != "", "Gemini (voz/áudio + .fotoia)"))
			sb.WriteString(lines(ctx.Config.HMSAPIKey != "", "HMS (comando manual)"))
			sb.WriteString(lines(ctx.Config.TokenHarborAPIKey != "", "TokenHarbor (.deepseek)"))
			if ctx.Config.TokenHarborAPIKey != "" {
				models := ctx.Config.TokenHarborModels
				if len(models) == 0 {
					models = []string{"deepseek-v4.1-flash:free"}
				}
				sb.WriteString("   modelos: " + strings.Join(models, ", ") + "\n")
			}
			sb.WriteString("\n*Comandos:* *.deepseek <pergunta>*")
			return ctx.Reply(sb.String())
		},
	})
}
