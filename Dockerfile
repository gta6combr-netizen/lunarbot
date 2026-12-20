FROM golang:1.27-bookworm AS builder
ENV GOTOOLCHAIN=auto
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o lunarbot ./cmd/nyxbot

FROM debian:bookworm-slim
# Versões fixadas: atualizações entram por revisão, não por build surpresa.
ARG YTDLP_VERSION=2026.12.12
ARG EDGE_TTS_VERSION=7.4.2
RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates \
    curl \
    tzdata \
    ffmpeg \
    python3 \
    python3-pip \
    && pip3 install --no-cache-dir --break-system-packages \
       "yt-dlp==${YTDLP_VERSION}" \
       "edge-tts==${EDGE_TTS_VERSION}" \
    && rm -rf /var/lib/apt/lists/*

# Binários de rede: baixa o checksums.txt do próprio release e confere antes
# de instalar (protege contra download truncado/corrompido).
RUN set -eux; \
    curl -fsSL https://github.com/ViRb3/wgcf/releases/download/v2.2.22/checksums.txt -o /tmp/checksums.txt; \
    curl -fsSL https://github.com/ViRb3/wgcf/releases/download/v2.2.22/wgcf_2.2.22_linux_amd64 -o /tmp/wgcf_2.2.22_linux_amd64; \
    grep -E '[ *]wgcf_2.2.22_linux_amd64$' /tmp/checksums.txt | (cd /tmp && sha256sum -c -); \
    install -m 0755 /tmp/wgcf_2.2.22_linux_amd64 /usr/local/bin/wgcf; \
    curl -fsSL https://github.com/windtf/wireproxy/releases/download/v1.0.9/checksums.txt -o /tmp/checksums.txt; \
    curl -fsSL https://github.com/windtf/wireproxy/releases/download/v1.0.9/wireproxy_linux_amd64.tar.gz -o /tmp/wireproxy_linux_amd64.tar.gz; \
    grep -E '[ *]wireproxy_linux_amd64.tar.gz$' /tmp/checksums.txt | (cd /tmp && sha256sum -c -); \
    tar -xz -C /usr/local/bin -f /tmp/wireproxy_linux_amd64.tar.gz wireproxy; \
    chmod 0755 /usr/local/bin/wireproxy; \
    rm -rf /tmp/checksums.txt /tmp/wgcf_2.2.22_linux_amd64 /tmp/wireproxy_linux_amd64.tar.gz

ENV TZ=America/Sao_Paulo
WORKDIR /app
COPY --from=denoland/deno:bin /deno /usr/local/bin/deno
COPY --from=builder /app/lunarbot /app/lunarbot
COPY start.sh /app/start.sh
RUN chmod +x /app/start.sh
COPY config ./config
COPY assets ./assets
COPY public ./public
# database/ is not versioned (it holds the WhatsApp session and bot data).
# Create it at build time so SQLite has somewhere to write.
RUN mkdir -p /app/database /app/temp \
    && useradd -r -u 10001 -m lunar \
    && chown -R lunar:lunar /app

# Dados em /app/database: anexe um Volume do Railway neste caminho
# (a instrução VOLUME do Docker não é suportada na validação do Railway).
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=15s --retries=3 \
    CMD sh -c 'curl -sf "http://127.0.0.1:${PORT:-8080}/health" || exit 1'

USER lunar
CMD ["/app/start.sh"]
