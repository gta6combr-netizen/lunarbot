package commands

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"nyxbot-go/internal/httpx"
)

const geminiImageBase = "https://generativelanguage.googleapis.com/v1beta/models/"

// imageHTTP uses a longer timeout than the shared client: image generation is
// slow and must not block other messages for 20s only.
var imageHTTP = httpx.Client(100 * time.Second)

// extractGeminiImage pulls the first inline image out of a generateContent
// response. Reasoning/text parts are ignored.
func extractGeminiImage(raw []byte) ([]byte, string, error) {
	var parsed struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					InlineData *struct {
						MimeType string `json:"mimeType"`
						Data     string `json:"data"`
					} `json:"inlineData"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, "", fmt.Errorf("resposta inválida: %w", err)
	}
	for _, c := range parsed.Candidates {
		for _, p := range c.Content.Parts {
			if p.InlineData == nil || p.InlineData.Data == "" {
				continue
			}
			data, err := base64.StdEncoding.DecodeString(p.InlineData.Data)
			if err != nil || len(data) == 0 {
				continue
			}
			mime := p.InlineData.MimeType
			if mime == "" {
				mime = "image/png"
			}
			return data, mime, nil
		}
	}
	return nil, "", fmt.Errorf("o modelo não devolveu imagem")
}

func geminiImageError(status int, raw []byte) error {
	snippet := string(raw[:min(len(raw), 180)])
	switch status {
	case http.StatusTooManyRequests:
		return fmt.Errorf("cota de geração de imagem esgotada (429). Tente mais tarde")
	case http.StatusNotFound:
		return fmt.Errorf("modelo de imagem indisponível (404)")
	case http.StatusBadRequest:
		return fmt.Errorf("prompt rejeitado (400): %s", snippet)
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Errorf("chave Gemini sem permissão para imagem (%d)", status)
	}
	return fmt.Errorf("Gemini imagem HTTP %d: %s", status, snippet)
}

func generateGeminiImage(apiKey, model, prompt string) ([]byte, string, error) {
	if apiKey == "" {
		return nil, "", fmt.Errorf("chave Gemini não configurada")
	}
	endpoint := geminiImageBase + model + ":generateContent"
	if _, err := validatePublicURL(endpoint); err != nil {
		return nil, "", err
	}
	body, err := json.Marshal(map[string]any{
		"contents": []map[string]any{{
			"role":  "user",
			"parts": []map[string]any{{"text": prompt}},
		}},
		"generationConfig": map[string]any{
			"responseModalities": []string{"TEXT", "IMAGE"},
		},
	})
	if err != nil {
		return nil, "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", apiKey)
	resp, err := imageHTTP.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 20<<20))
	if err != nil {
		return nil, "", err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, "", geminiImageError(resp.StatusCode, raw)
	}
	return extractGeminiImage(raw)
}

func registerFotoIA(r *Registry) {
	specs := []struct {
		Name   string
		Label  string
		Models []string
	}{
		{"fotoia", "geração de imagem realista", []string{"gemini-2.5-flash-image", "gemini-3.1-flash-image"}},
		{"fotoia2", "geração de imagem alternativa", []string{"gemini-3.1-flash-image", "gemini-2.5-flash-image"}},
	}
	for _, spec := range specs {
		s := spec
		r.Register(&Command{
			Name: s.Name, Category: "midias",
			Description: "Gera uma imagem por IA a partir de uma descrição",
			Usage:       "." + s.Name + " <descrição>",
			Cooldown:    60,
			Execute: func(ctx *Context) error {
				prompt := strings.TrimSpace(ctx.Q)
				if len([]rune(prompt)) < 3 {
					return ctx.Reply("❗ Descreva a imagem com pelo menos 3 caracteres. Ex: *" + ctx.Prefix + "fotoia um gato astronauta*")
				}
				if len([]rune(prompt)) > 500 {
					return ctx.Reply("❗ Descrição muito longa (máx. 500 caracteres).")
				}
				if ctx.Config.GeminiAPIKey == "" {
					return ctx.Reply("⚙️ A geração de imagem precisa de *GEMINI_API_KEY* configurada no servidor.")
				}
				logErr("Reply", ctx.Reply("🎨 Gerando imagem... isso pode levar alguns segundos."))
				var lastErr error
				for _, model := range s.Models {
					data, _, err := generateGeminiImage(ctx.Config.GeminiAPIKey, model, prompt)
					if err == nil && len(data) > 0 {
						cap := "🎨 *" + prompt + "*"
						return ctx.SendImage(data, cap)
					}
					lastErr = err
				}
				if lastErr == nil {
					lastErr = fmt.Errorf("nenhum modelo retornou imagem")
				}
				return ctx.Reply("❌ Não consegui gerar a imagem: " + lastErr.Error())
			},
		})
	}
}
