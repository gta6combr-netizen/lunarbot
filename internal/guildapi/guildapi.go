// Package guildapi exposes a small authenticated bridge so the guild website
// can drive the bot's group moderation actions.
package guildapi

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"nyxbot-go/internal/db"
	"nyxbot-go/internal/latam"
	"nyxbot-go/internal/logger"

	"go.mau.fi/whatsmeow/types"
)

const maxBodyBytes = 8 << 10

// Bot is the slice of the WhatsApp client needed by the guild API.
type Bot interface {
	SendText(to types.JID, text string, mentions ...string) error
	IsGroupAdmin(chat types.JID) bool
	RemoveGroupParticipant(chat, user types.JID) error
}

type Server struct {
	db         *db.DB
	bot        Bot
	latam      *latam.Sync
	key        string
	origin     string
	webhookURL string
	webhookKey string
	client     *http.Client
}

type warnRequest struct {
	Group  string `json:"group"`
	User   string `json:"user"`
	Reason string `json:"reason"`
}

type sayRequest struct {
	Group string `json:"group"`
	Text  string `json:"text"`
}

type webhookPayload struct {
	Event string `json:"event"`
	Group string `json:"group"`
	User  string `json:"user"`
	Count int    `json:"count"`
	At    int64  `json:"at"`
}

// New builds the API server. A configured webhook is validated at startup so a
// bad or internal destination fails loudly instead of being used at runtime.
func New(database *db.DB, b Bot, sync *latam.Sync, key, origin, webhookURL, webhookKey string) (*Server, error) {
	s := &Server{
		db:         database,
		bot:        b,
		latam:      sync,
		key:        strings.TrimSpace(key),
		origin:     strings.TrimSpace(origin),
		webhookURL: strings.TrimSpace(webhookURL),
		webhookKey: strings.TrimSpace(webhookKey),
		client: &http.Client{
			Timeout: 5 * time.Second,
			// Never follow a redirect: it could point back at a private host.
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
	if s.webhookURL != "" {
		u, err := validExternalURL(s.webhookURL)
		if err != nil {
			return nil, fmt.Errorf("GUILD_WEBHOOK_URL: %w", err)
		}
		// Pin DNS at connect time so a rebinding answer cannot redirect the
		// webhook to an internal address after the startup check.
		s.client.Transport = &http.Transport{DialContext: publicDialContext(u)}
	}
	return s, nil
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/guild/warn", s.withAuth(s.handleWarn))
	mux.HandleFunc("/api/guild/unwarn", s.withAuth(s.handleUnwarn))
	mux.HandleFunc("/api/guild/warns", s.withAuth(s.handleWarns))
	mux.HandleFunc("/api/guild/say", s.withAuth(s.handleSay))
	return mux
}

func (s *Server) withAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.cors(w, r)
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if s.key == "" {
			writeError(w, http.StatusServiceUnavailable, "GUILD_API_KEY não configurada no bot")
			return
		}
		token := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer"))
		if token == "" {
			token = strings.TrimSpace(r.Header.Get("X-API-Key"))
		}
		if subtle.ConstantTimeCompare([]byte(token), []byte(s.key)) != 1 {
			writeError(w, http.StatusUnauthorized, "token inválido")
			return
		}
		next(w, r)
	}
}

func (s *Server) cors(w http.ResponseWriter, r *http.Request) {
	if s.origin == "" {
		return
	}
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", s.origin)
	h.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
	h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-API-Key")
	h.Set("Vary", "Origin")
	_ = r
}

func (s *Server) handleWarn(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "use POST")
		return
	}
	var req warnRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	group, err := parseGroup(req.Group)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	user, err := parseUser(req.User)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	count := s.db.AddWarn(group.String(), user.String(), strings.TrimSpace(req.Reason))
	s.latam.Warn(group.String(), user.String(), user.User, req.Reason, "Painel da guilda", count)
	removed := false
	if count >= 3 && s.bot != nil && s.bot.IsGroupAdmin(group) {
		removed = s.bot.RemoveGroupParticipant(group, user) == nil
	}
	if s.bot != nil {
		text := fmt.Sprintf("⚠️ @%s recebeu uma advertência (*%d/3).", user.User, count)
		if removed {
			text = fmt.Sprintf("⚠️ @%s atingiu *3/3 advertências* e foi removido!", user.User)
		}
		_ = s.bot.SendText(group, text, user.String())
	}
	s.notify("warn", group.String(), user.String(), count)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": count, "removed": removed})
}

func (s *Server) handleUnwarn(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "use POST")
		return
	}
	var req warnRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	group, err := parseGroup(req.Group)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	user, err := parseUser(req.User)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	count := s.db.RemoveWarn(group.String(), user.String())
	s.latam.Unwarn(user.String(), req.Reason)
	if s.bot != nil {
		_ = s.bot.SendText(group, fmt.Sprintf("✅ Advertência removida de @%s (*%d/3).", user.User, count), user.String())
	}
	s.notify("unwarn", group.String(), user.String(), count)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": count})
}

func (s *Server) handleWarns(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "use GET")
		return
	}
	group, err := parseGroup(r.URL.Query().Get("group"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "warns": s.db.ListWarns(group.String())})
}

func (s *Server) handleSay(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "use POST")
		return
	}
	var req sayRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	group, err := parseGroup(req.Group)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	text := strings.TrimSpace(req.Text)
	if text == "" || len(text) > 2000 {
		writeError(w, http.StatusBadRequest, "text deve ter entre 1 e 2000 caracteres")
		return
	}
	if s.bot == nil {
		writeError(w, http.StatusServiceUnavailable, "bot indisponível")
		return
	}
	if err := s.bot.SendText(group, text); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// notify mirrors a moderation event to the guild site when a webhook is set.
func (s *Server) notify(event, group, user string, count int) {
	if s.webhookURL == "" {
		return
	}
	body, err := json.Marshal(webhookPayload{Event: event, Group: group, User: user, Count: count, At: time.Now().Unix()})
	if err != nil {
		return
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, s.webhookURL, strings.NewReader(string(body)))
	if err != nil {
		logger.Yellow("[Guild API] webhook request failed: %v", err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	if s.webhookKey != "" {
		req.Header.Set("Authorization", "Bearer "+s.webhookKey)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		logger.Yellow("[Guild API] webhook failed: %v", err)
		return
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<10))
	if resp.StatusCode >= 400 {
		logger.Yellow("[Guild API] webhook status %d", resp.StatusCode)
	}
}

func readJSON(r *http.Request, dst any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, maxBodyBytes))
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("JSON inválido: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"ok": false, "error": msg})
}

func parseGroup(raw string) (types.JID, error) {
	raw = strings.TrimSpace(raw)
	j, err := types.ParseJID(raw)
	if err != nil || j.Server != types.GroupServer || j.User == "" {
		return types.EmptyJID, fmt.Errorf("group inválido (esperado 120363...@g.us)")
	}
	return j, nil
}

func parseUser(raw string) (types.JID, error) {
	raw = strings.TrimSpace(raw)
	if strings.Contains(raw, "@") {
		if j, err := types.ParseJID(raw); err == nil && j.User != "" {
			return j.ToNonAD(), nil
		}
	}
	var digits strings.Builder
	for _, r := range raw {
		if r >= '0' && r <= '9' {
			digits.WriteRune(r)
		}
	}
	if digits.Len() < 8 {
		return types.EmptyJID, fmt.Errorf("user inválido (número ou JID)")
	}
	return types.NewJID(digits.String(), types.DefaultUserServer), nil
}

// publicDialContext resolves the host once, validates every answer, and dials
// only those vetted addresses with a fixed port.
func publicDialContext(u *url.URL) func(context.Context, string, string) (net.Conn, error) {
	port := u.Port()
	if port == "" {
		port = "443"
		if u.Scheme == "http" {
			port = "80"
		}
	}
	host := u.Hostname()
	var addrs []net.IPAddr
	resolved, err := lookupPublicHost(host)
	if err == nil {
		for _, addr := range resolved {
			if !nonPublicIP(addr.IP) {
				addrs = append(addrs, addr)
			}
		}
	}
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	return func(ctx context.Context, _, _ string) (net.Conn, error) {
		if err != nil {
			return nil, err
		}
		if len(addrs) == 0 {
			return nil, fmt.Errorf("host %s sem endereços públicos", host)
		}
		var lastErr error
		for _, addr := range addrs {
			conn, e := dialer.DialContext(ctx, "tcp", net.JoinHostPort(addr.IP.String(), port))
			if e == nil {
				return conn, nil
			}
			lastErr = e
		}
		return nil, lastErr
	}
}

func nonPublicIP(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsInterfaceLocalMulticast()
}

// validExternalURL allows only http/https and rejects hosts that resolve to
// loopback, private, link-local, multicast or otherwise reserved addresses.
func validExternalURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, fmt.Errorf("URL inválida: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("scheme %q não permitido", u.Scheme)
	}
	host := u.Hostname()
	if host == "" {
		return nil, fmt.Errorf("host ausente")
	}
	lower := strings.ToLower(host)
	if lower == "localhost" || strings.HasSuffix(lower, ".localhost") || strings.HasSuffix(lower, ".local") {
		return nil, fmt.Errorf("host local não permitido: %s", host)
	}
	if ip := net.ParseIP(host); ip != nil {
		if nonPublicIP(ip) {
			return nil, fmt.Errorf("endereço não público não permitido: %s", host)
		}
		return u, nil
	}
	addrs, err := lookupPublicHost(host)
	if err != nil {
		return nil, fmt.Errorf("resolver host %s: %w", host, err)
	}
	if len(addrs) == 0 {
		return nil, fmt.Errorf("host %s sem endereços", host)
	}
	for _, addr := range addrs {
		if nonPublicIP(addr.IP) {
			return nil, fmt.Errorf("host %s resolve para endereço não público %s", host, addr.IP)
		}
	}
	return u, nil
}

// lookupPublicHost is a variable so tests can inject a deterministic resolver.
var lookupPublicHost = func(host string) ([]net.IPAddr, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return net.DefaultResolver.LookupIPAddr(ctx, host)
}
