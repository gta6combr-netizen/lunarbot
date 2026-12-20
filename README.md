# 🌙 Lunar Bot

Bot de WhatsApp em **Go** (whatsmeow) com economia (LunarCoins), níveis/XP, jogos em grupo, IA (Gemini/HMS), downloads de mídia, proteções de grupo e integração com o site da guild (LATAM Supabase).

## Requisitos

- Go **1.26+** (para desenvolvimento local)
- Docker (para produção) — ou `ffmpeg`, `python3` + `yt-dlp`/`edge-tts` e `deno` no host
- SQLite (embutido, via `modernc.org/sqlite`) ou PostgreSQL (via `DATABASE_URL`)

## Início rápido (Docker)

```bash
cp config/config.example.json config/config.json   # edite as chaves
docker build -t lunarbot .
docker run -d --name lunarbot \
  -p 8080:8080 \
  -v "$PWD/config:/app/config" \
  -v lunarbot-database:/app/database \
  lunarbot
```

> **Importante:** `config/config.json` contém suas API keys e **não entra na imagem** (`.dockerignore`). Monte `./config` como volume ou use variáveis de ambiente.

O QR Code de pareamento aparece em `http://localhost:8080/` (protegido por token, veja abaixo).

## Início rápido (local)

```bash
go test ./...        # roda a suíte completa
go run ./cmd/nyxbot  # modo QR Code
go run ./cmd/nyxbot --code  # modo pairing code
```

## Configuração

Edite `config/config.json` (exemplo em `config/config.example.json`) **ou** exporte variáveis de ambiente (têm precedência sobre o arquivo):

| Variável | Descrição |
|---|---|
| `OWNER_NUMBER`, `OWNER_NAME`, `BOT_NAME` | Identidade do dono/bot |
| `GUILD_API_KEY`, `GUILD_ORIGIN`, `GUILD_WEBHOOK_URL`, `GUILD_WEBHOOK_KEY` | Ponte com o site da guild |
| `LATAM_SUPABASE_URL`, `LATAM_SUPABASE_KEY` | Sync LATAM (warns) |
| `API_GEMINI` / `GEMINI_API_KEY` | IA Gemini |
| `GROQ_API_KEY` | (Opcional) habilita Groq Whisper (o áudio é enviado à Groq); sem ela, usa Gemini |
| `GROQ_TRANSCRIPTION_MODEL` | Modelo Whisper opcional (padrão `whisper-large-v3`; `whisper-large-v3-turbo` é mais rápido) |
| `HMS_API_KEY`, `HMS_BASE_URL`, `HMS_MODEL` | Provedor HMS |
| `TAVILY_API_KEY`, `SERPER_API_KEY`, `RAPIDAPI_KEY` | Busca na web |
| `ELEVENLABS_API_KEY`, `ELEVENLABS_VOICE_ID` | Voz/TTS |
| `TOKENHARBOR_API_KEY`, `TOKENHARBOR_BASE_URL`, `TOKENHARBOR_MODELS` | Provedor TokenHarbor |
| `GIPHY_API_KEY`, `KLIPY_API_KEY` | Stickers/GIFs |
| `QR_TOKEN` | Token de acesso à página/QR (opcional, veja abaixo) |
| `PORT` | Porta HTTP (padrão `8080`) |
| `WARP_ENABLE` | `0` desliga o wireproxy WARP no start |
| `DATABASE_URL` | PostgreSQL em vez de SQLite |

### Endpoints HTTP

| Rota | Proteção |
|---|---|
| `/health` | pública (usada pelo HEALTHCHECK do Docker) |
| `/`, `/public/` | página do QR |
| `/api/qr-status`, `/api/qr-image` | **token obrigatório** (veja abaixo) |
| `/api/guild/*` | `GUILD_API_KEY` (Bearer) |

**Token do QR:** defina `QR_TOKEN` para exigir `?token=...` (ou header `X-QR-Token`) nas rotas de QR. Sem `QR_TOKEN`, as rotas continuam abertas para não quebrar deploys antigos — recomenda-se definir em produção.

## Desenvolvimento

```bash
gofmt -l .          # formatação
go vet ./...        # análise estática
go test ./...       # testes (herméticos, sem rede)
```

A CI (`.github/workflows/ci.yml`) roda `vet` + `testes` + `docker build` a cada push/PR.

### Estrutura

```
cmd/nyxbot/        main: config, DB, HTTP server, agendamentos
internal/bot/      cliente whatsmeow, fila de mensagens, persona (IA), TTS
internal/commands/ registry de comandos (jogos, admin, mídia, economia…)
internal/db/       SQLite/PostgreSQL, economia, identidade
internal/guildapi/ ponte HTTP com o site da guild
internal/latam/    sync Supabase LATAM
docs/              MENU.txt (referência), NOVOS_MODULOS.md
```

## Operação

- **Sessão/dados:** `/app/database` (nunca versionado no git). No Railway, anexe um Volume do serviço neste caminho; localmente, use `-v` no `docker run`.
- **Temporários:** `/app/temp`, limpos automaticamente (`tempCleanupMinutes`).
- **Logs:** coloridos no stdout (Docker logs).
- **Encerramento:** `SIGTERM`/`Ctrl-C` fecha o HTTP server graciosamente.
