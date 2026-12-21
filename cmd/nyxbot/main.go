package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"nyxbot-go/internal/bot"
	"nyxbot-go/internal/commands"
	"nyxbot-go/internal/config"
	"nyxbot-go/internal/db"
	"nyxbot-go/internal/guildapi"
	"nyxbot-go/internal/latam"
	"nyxbot-go/internal/logger"
	"nyxbot-go/internal/safego"

	"go.mau.fi/whatsmeow/types"
)

func main() {
	_ = os.Setenv("TZ", "America/Sao_Paulo")
	if loc, err := time.LoadLocation("America/Sao_Paulo"); err == nil {
		time.Local = loc
	}

	rootDir, err := os.Getwd()
	if err != nil {
		logger.Red("Erro ao obter diretório atual: %v", err)
		os.Exit(1)
	}

	_ = os.MkdirAll(filepath.Join(rootDir, "temp"), 0755)
	_ = os.MkdirAll(filepath.Join(rootDir, "database"), 0755)

	cfg, err := config.Load(rootDir)
	if err != nil {
		logger.Red("Erro ao carregar config: %v", err)
		os.Exit(1)
	}

	database, err := db.Open(filepath.Join(rootDir, "database"))
	if err != nil {
		logger.Red("Erro ao abrir SQLite: %v", err)
		os.Exit(1)
	}
	defer database.Close()

	// Cache de mídias view-once persistido em disco (.revela sobrevive a
	// restart/deploys do Railway).
	commands.SetViewOnceDir(filepath.Join(rootDir, "database", "viewonce"))

	reg := commands.NewRegistry()
	commands.RegisterAll(reg)
	logger.Cyan("🩸 %s (Go) iniciando — %d comandos registrados", cfg.NomeDoBot, len(reg.AllUnique()))

	useCode := slices.Contains(os.Args[1:], "--code")
	if useCode {
		logger.Cyan("📱 Modo pairing code ativado.")
	} else {
		logger.Cyan("📷 Modo QR Code ativado.")
	}

	stopCh := make(chan os.Signal, 1)
	signal.Notify(stopCh, os.Interrupt, syscall.SIGTERM)

	client, err := bot.NewClient(cfg, database, reg, useCode, func() {
		stopCh <- syscall.SIGTERM
	})
	if err != nil {
		logger.Red("Erro ao iniciar cliente WhatsApp: %v", err)
		os.Exit(1)
	}
	defer client.Disconnect()

	latamSync, err := latam.New(cfg.SupabaseURL, cfg.SupabaseKey)
	if err != nil {
		logger.Red("Erro ao configurar LATAM Supabase: %v", err)
		os.Exit(1)
	}
	client.SetLATAM(latamSync)
	logger.Green("🔄 LATAM Supabase sync: %t", latamSync != nil)

	// Temp cleanup goroutine
	safego.Go(func() {
		maxAge := time.Duration(cfg.TempCleanupMinutes) * time.Minute
		ticker := time.NewTicker(10 * time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			entries, err := os.ReadDir(filepath.Join(rootDir, "temp"))
			if err != nil {
				continue
			}
			now := time.Now()
			for _, e := range entries {
				if info, err := e.Info(); err == nil {
					if now.Sub(info.ModTime()) > maxAge {
						_ = os.Remove(filepath.Join(rootDir, "temp", e.Name()))
					}
				}
			}
		}
	})

	// Scheduled group close checker
	safego.Go(func() {
		ticker := time.NewTicker(60 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			horario := time.Now().Format("15:04")
			rows := database.GetScheduledCloses(horario)
			for _, row := range rows {
				gid, err := types.ParseJID(row.GroupID)
				if err != nil {
					continue
				}
				logger.Cyan("[Agendamento] Fechando grupo %s (%s)", row.GroupID, horario)
				_ = client.Raw().SetGroupAnnounce(context.Background(), gid, true)
				_ = client.Raw().SetGroupLocked(context.Background(), gid, true)
				_ = client.SendText(gid, fmt.Sprintf("🔒 *GRUPO FECHADO!*\n🕒 Horário agendado: %s\n⏳ Use %sabrir para liberar.", horario, cfg.Prefix))
				_ = database.DeleteScheduledClose(row.GroupID)
			}
		}
	})

	// HTTP server for healthcheck & QR code
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	mux := http.NewServeMux()
	mux.Handle("/public/", http.StripPrefix("/public/", http.FileServer(http.Dir(filepath.Join(rootDir, "public")))))
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","message":"Lunar Bot Go Online"}`))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, filepath.Join(rootDir, "public", "qr.html"))
	})

	// QR endpoints expose the pairing code — anyone with the image can take
	// over the session. QR_TOKEN requires ?token= or X-QR-Token on both.
	qrToken := os.Getenv("QR_TOKEN")
	if qrToken != "" {
		logger.Cyan("🔑 Rotas de QR protegidas com QR_TOKEN.")
	} else {
		logger.Yellow("⚠️ Rotas de QR SEM token — defina QR_TOKEN em produção.")
	}
	requireQR := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if qrToken != "" {
				tok := r.URL.Query().Get("token")
				if tok == "" {
					tok = r.Header.Get("X-QR-Token")
				}
				if subtle.ConstantTimeCompare([]byte(tok), []byte(qrToken)) != 1 {
					http.Error(w, "unauthorized", http.StatusUnauthorized)
					return
				}
			}
			h(w, r)
		}
	}
	mux.HandleFunc("/api/qr-status", requireQR(func(w http.ResponseWriter, r *http.Request) {
		conn, qr := client.QRStatus()
		w.Header().Set("Content-Type", "application/json")
		resp := map[string]any{"status": "waiting", "qr": nil}
		if conn {
			resp["status"] = "connected"
		} else if len(qr) > 0 {
			resp["status"] = "ready"
			resp["qr"] = true
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	mux.HandleFunc("/api/qr-image", requireQR(func(w http.ResponseWriter, r *http.Request) {
		_, qr := client.QRStatus()
		if len(qr) == 0 {
			http.Error(w, "QR Code não disponível", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(qr)
	}))

	// Guild website bridge: warn/unwarn/list/say, behind GUILD_API_KEY.
	guildAPI, err := guildapi.New(
		database, client, latamSync, cfg.GuildAPIKey,
		os.Getenv("GUILD_ORIGIN"),
		os.Getenv("GUILD_WEBHOOK_URL"),
		os.Getenv("GUILD_WEBHOOK_KEY"),
	)
	if err != nil {
		logger.Red("Erro ao configurar Guild API: %v", err)
		os.Exit(1)
	}
	mux.Handle("/api/guild/", guildAPI.Handler())
	logger.Green("🔗 Guild API disponível em /api/guild/ (auth=%t)", cfg.GuildAPIKey != "")

	srv := &http.Server{
		Addr:              "0.0.0.0:" + port,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       20 * time.Second,
		WriteTimeout:      20 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	safego.Go(func() {
		logger.Green("✅ Servidor HTTP rodando na porta %s", port)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Red("HTTP server error: %v", err)
		}
	})

	<-stopCh
	logger.Yellow("🛑 Encerrando Lunar Bot Go...")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
}
