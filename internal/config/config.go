package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

type MoedaConfig struct {
	Nome          string `json:"nome"`
	Simbolo       string `json:"simbolo"`
	DailyMin      int64  `json:"dailyMin"`
	DailyMax      int64  `json:"dailyMax"`
	XpPorMensagem int64  `json:"xpPorMensagem"`
	XpPorComando  int64  `json:"xpPorComando"`
}

type NiveisConfig struct {
	XpBase        int64   `json:"xpBase"`
	Multiplicador float64 `json:"multiplicador"`
}

type Config struct {
	Prefix             string       `json:"prefix"`
	NomeDoBot          string       `json:"NomeDoBot"`
	NomeDoDono         string       `json:"NomeDoDono"`
	NumeroDoDono       string       `json:"NumeroDoDono"`
	Packname           string       `json:"packname"`
	Author             string       `json:"author"`
	CooldownPadrao     int          `json:"cooldownPadrao"`
	TempCleanupMinutes int          `json:"tempCleanupMinutes"`
	GuildAPIKey        string       `json:"guildApiKey"`
	SupabaseURL        string       `json:"supabaseUrl"`
	SupabaseKey        string       `json:"supabaseKey"`
	GeminiAPIKey       string       `json:"geminiApiKey"`
	HMSAPIKey          string       `json:"hmsApiKey"`
	HMSBaseURL         string       `json:"hmsBaseUrl"`
	HMSModel           string       `json:"hmsModel"`
	CrowLLMAPIKey      string       `json:"crowllmApiKey"`
	CrowLLMBaseURL     string       `json:"crowllmBaseUrl"`
	CrowLLMModel       string       `json:"crowllmModel"`
	CrowLLMVisionModel string       `json:"crowllmVisionModel"`
	TavilyAPIKey       string       `json:"tavilyApiKey"`
	SerperAPIKey       string       `json:"serperApiKey"`
	RapidAPIKey        string       `json:"rapidApiKey"`
	ElevenLabsAPIKey   string       `json:"elevenLabsApiKey"`
	ElevenLabsVoiceID  string       `json:"elevenLabsVoiceId"`
	TokenHarborAPIKey  string       `json:"tokenHarborApiKey"`
	TokenHarborBaseURL string       `json:"tokenHarborBaseUrl"`
	TokenHarborModels  []string     `json:"tokenHarborModels"`
	GiphyAPIKey        string       `json:"giphyApiKey"`
	KlipyAPIKey        string       `json:"klipyApiKey"`
	Moeda              MoedaConfig  `json:"moeda"`
	Niveis             NiveisConfig `json:"niveis"`
	RootDir            string       `json:"-"`
}

func Load(rootDir string) (*Config, error) {
	cfg := &Config{
		Prefix:             ".",
		NomeDoBot:          "Lunar Bot",
		NomeDoDono:         "LCSX",
		Packname:           "BY LCSX",
		Author:             "BY LCSX",
		CooldownPadrao:     3,
		TempCleanupMinutes: 30,
		TokenHarborBaseURL: "https://tokenharbor.ai/v1",
		CrowLLMBaseURL:     "https://crowllm.com/v1",
		CrowLLMModel:       "nemotron-3.5-lightning-30b-a3b:free",
		CrowLLMVisionModel: "glm-4.6v-flash:free",
		TokenHarborModels:  []string{"deepseek-v4.1-flash:free"},
		Moeda: MoedaConfig{
			Nome:          "LunarCoins",
			Simbolo:       "🌙",
			DailyMin:      50,
			DailyMax:      150,
			XpPorMensagem: 5,
			XpPorComando:  10,
		},
		Niveis: NiveisConfig{
			XpBase:        100,
			Multiplicador: 1.35,
		},
		RootDir: rootDir,
	}

	cfgPath := filepath.Join(rootDir, "config", "config.json")
	if data, err := os.ReadFile(cfgPath); err == nil {
		if err := json.Unmarshal(data, cfg); err != nil {
			return nil, err
		}
	}

	if v := os.Getenv("OWNER_NUMBER"); v != "" {
		cfg.NumeroDoDono = v
	}
	if v := os.Getenv("BOT_NAME"); v != "" {
		cfg.NomeDoBot = v
	}
	if v := os.Getenv("OWNER_NAME"); v != "" {
		cfg.NomeDoDono = v
	}
	if v := os.Getenv("GUILD_API_KEY"); v != "" {
		cfg.GuildAPIKey = v
	}
	if v := os.Getenv("LATAM_SUPABASE_URL"); v != "" {
		cfg.SupabaseURL = v
	}
	if v := os.Getenv("LATAM_SUPABASE_KEY"); v != "" {
		cfg.SupabaseKey = v
	}
	if v := os.Getenv("API_GEMINI"); v != "" {
		cfg.GeminiAPIKey = v
	} else if v := os.Getenv("GEMINI_API_KEY"); v != "" {
		cfg.GeminiAPIKey = v
	}
	if v := os.Getenv("HMS_API_KEY"); v != "" {
		cfg.HMSAPIKey = v
	}
	if v := os.Getenv("HMS_BASE_URL"); v != "" {
		cfg.HMSBaseURL = v
	}
	if cfg.HMSBaseURL == "" {
		cfg.HMSBaseURL = "https://100milionseek.top/v1"
	}
	if v := os.Getenv("HMS_MODEL"); v != "" {
		cfg.HMSModel = v
	}
	if cfg.HMSModel == "" {
		cfg.HMSModel = "deepseek-v4.1-flash-free"
	}
	if v := os.Getenv("CROWLLM_API_KEY"); v != "" {
		cfg.CrowLLMAPIKey = v
	}
	if v := os.Getenv("CROWLLM_BASE_URL"); v != "" {
		cfg.CrowLLMBaseURL = v
	}
	if v := os.Getenv("CROWLLM_MODEL"); v != "" {
		cfg.CrowLLMModel = v
	}
	if v := os.Getenv("CROWLLM_VISION_MODEL"); v != "" {
		cfg.CrowLLMVisionModel = v
	}
	if cfg.CrowLLMBaseURL == "" {
		cfg.CrowLLMBaseURL = "https://crowllm.com/v1"
	}
	if cfg.CrowLLMModel == "" {
		cfg.CrowLLMModel = "nemotron-3.5-lightning-30b-a3b:free"
	}
	if cfg.CrowLLMVisionModel == "" {
		cfg.CrowLLMVisionModel = "glm-4.6v-flash:free"
	}
	if v := os.Getenv("TAVILY_API_KEY"); v != "" {
		cfg.TavilyAPIKey = v
	}
	if v := os.Getenv("SERPER_API_KEY"); v != "" {
		cfg.SerperAPIKey = v
	}
	if v := os.Getenv("RAPIDAPI_KEY"); v != "" {
		cfg.RapidAPIKey = v
	}
	if v := os.Getenv("ELEVENLABS_API_KEY"); v != "" {
		cfg.ElevenLabsAPIKey = v
	}
	if v := os.Getenv("ELEVENLABS_VOICE_ID"); v != "" {
		cfg.ElevenLabsVoiceID = v
	}
	if cfg.ElevenLabsVoiceID == "" {
		cfg.ElevenLabsVoiceID = "cgSgspJ2msm6clMCkdW9"
	}
	if v := os.Getenv("TOKENHARBOR_API_KEY"); v != "" {
		cfg.TokenHarborAPIKey = v
	}
	if v := os.Getenv("TOKENHARBOR_BASE_URL"); v != "" {
		cfg.TokenHarborBaseURL = v
	}
	if v := os.Getenv("TOKENHARBOR_MODELS"); v != "" {
		var models []string
		for _, part := range strings.Split(v, ",") {
			if s := strings.TrimSpace(part); s != "" {
				models = append(models, s)
			}
		}
		if len(models) > 0 {
			cfg.TokenHarborModels = models
		}
	}
	if v := os.Getenv("GIPHY_API_KEY"); v != "" {
		cfg.GiphyAPIKey = v
	}
	if v := os.Getenv("KLIPY_API_KEY"); v != "" {
		cfg.KlipyAPIKey = v
	}

	if cfg.Prefix == "" {
		cfg.Prefix = "."
	}
	if cfg.CooldownPadrao <= 0 {
		cfg.CooldownPadrao = 3
	}
	if cfg.TempCleanupMinutes <= 0 {
		cfg.TempCleanupMinutes = 30
	}
	if cfg.Niveis.XpBase <= 0 {
		cfg.Niveis.XpBase = 100
	}
	if cfg.Niveis.Multiplicador <= 1.0 {
		cfg.Niveis.Multiplicador = 1.35
	}

	return cfg, nil
}

func CleanNumber(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}
