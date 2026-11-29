// Package latam mirrors the bot's moderation events into the guild panel's
// Supabase "advertencias" table so the LATAM admin UI sees them via realtime.
package latam

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"nyxbot-go/internal/logger"
)

// Sync writes discipline events to the guild website's database.
type Sync struct {
	baseURL string
	key     string
	client  *http.Client
}

type warningRow struct {
	ID              string  `json:"id"`
	MemberID        string  `json:"member_id"`
	MemberNick      string  `json:"member_nick"`
	MemberIDConta   *string `json:"member_id_conta"`
	Motivo          string  `json:"motivo"`
	Descricao       *string `json:"descricao"`
	Grau            string  `json:"grau"`
	Pontos          int     `json:"pontos"`
	Data            string  `json:"data"`
	AplicadaPor     string  `json:"aplicada_por"`
	Status          string  `json:"status"`
	DataRevogacao   *string `json:"data_revogacao"`
	MotivoRevogacao *string `json:"motivo_revogacao"`
}

// New returns nil when the integration is not configured. A bad or internal
// Supabase URL fails loudly instead of being used at runtime.
func New(rawURL, key string) (*Sync, error) {
	rawURL, key = strings.TrimSpace(rawURL), strings.TrimSpace(key)
	if rawURL == "" || key == "" {
		return nil, nil
	}
	u, err := validExternalURL(rawURL)
	if err != nil {
		return nil, fmt.Errorf("LATAM_SUPABASE_URL: %w", err)
	}
	base := strings.TrimRight(u.String(), "/")
	return &Sync{
		baseURL: base,
		key:     key,
		client: &http.Client{
			Timeout: 5 * time.Second,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
			Transport: &http.Transport{DialContext: publicDialContext(u)},
		},
	}, nil
}

// Warn records a new warning from the bot. The LATAM scale follows the same
// 3-point rule as the bot: leve=1, media=2, grave=3.
func (s *Sync) Warn(group, user, nick, reason, appliedBy string, count int) {
	if s == nil {
		return
	}
	pontos := 1
	if count >= 3 {
		pontos = 3
	} else if count == 2 {
		pontos = 2
	}
	grau := "leve"
	if pontos == 3 {
		grau = "grave"
	} else if pontos == 2 {
		grau = "media"
	}
	if strings.TrimSpace(reason) == "" {
		reason = "Advertência aplicada pelo Lunar Bot no WhatsApp"
	}
	now := time.Now().Format("2006-01-02 15:04:05")
	row := warningRow{
		ID:          fmt.Sprintf("lunar-%d-%s", time.Now().UnixNano(), digits(user)),
		MemberID:    user,
		MemberNick:  firstNonEmpty(nick, digits(user)),
		Motivo:      reason,
		Grau:        grau,
		Pontos:      pontos,
		Data:        now,
		AplicadaPor: firstNonEmpty(appliedBy, "Lunar Bot"),
		Status:      "ativa",
	}
	s.upsert(row)
}

// Unwarn revokes the bot-issued warnings for a member, newest first.
func (s *Sync) Unwarn(user, reason string) {
	if s == nil {
		return
	}
	rows := s.fetch(user)
	if len(rows) == 0 {
		return
	}
	now := time.Now().Format("2006-01-02 15:04:05")
	// Only one strike is removed by unwarn; revoke the newest bot row.
	row := rows[0]
	row.Status = "revogada"
	row.DataRevogacao = &now
	if strings.TrimSpace(reason) != "" {
		row.MotivoRevogacao = &reason
	}
	s.upsert(row)
}

func (s *Sync) fetch(user string) []warningRow {
	if s == nil {
		return nil
	}
	q := url.Values{}
	q.Set("select", "*")
	q.Set("member_id", "eq."+user)
	q.Set("status", "eq.ativa")
	q.Set("order", "created_at.desc")
	q.Set("limit", "1")
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet,
		s.baseURL+"/rest/v1/advertencias?"+q.Encode(), nil)
	if err != nil {
		return nil
	}
	s.headers(req)
	resp, err := s.client.Do(req)
	if err != nil {
		logger.Yellow("[LATAM] falha ao buscar advertência: %v", err)
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<10))
		logger.Yellow("[LATAM] fetch status %d", resp.StatusCode)
		return nil
	}
	var rows []warningRow
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&rows); err != nil {
		logger.Yellow("[LATAM] fetch JSON inválido: %v", err)
		return nil
	}
	return rows
}

func (s *Sync) upsert(row warningRow) {
	body, err := json.Marshal([]warningRow{row})
	if err != nil {
		return
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost,
		s.baseURL+"/rest/v1/advertencias?on_conflict=id", bytes.NewReader(body))
	if err != nil {
		return
	}
	s.headers(req)
	req.Header.Set("Prefer", "resolution=merge-duplicates,return=minimal")
	resp, err := s.client.Do(req)
	if err != nil {
		logger.Yellow("[LATAM] falha ao sincronizar advertência: %v", err)
		return
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<10))
	if resp.StatusCode >= 400 {
		logger.Yellow("[LATAM] upsert status %d", resp.StatusCode)
	}
}

func (s *Sync) headers(req *http.Request) {
	req.Header.Set("apikey", s.key)
	req.Header.Set("Authorization", "Bearer "+s.key)
	req.Header.Set("Content-Type", "application/json")
}

func firstNonEmpty(parts ...string) string {
	for _, p := range parts {
		if v := strings.TrimSpace(p); v != "" {
			return v
		}
	}
	return ""
}

func digits(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	if b.Len() > 12 {
		return b.String()[:12]
	}
	return b.String()
}

// publicDialContext resolves once and pins every dial to vetted public IPs,
// closing the DNS-rebinding hole after startup validation.
func publicDialContext(u *url.URL) func(context.Context, string, string) (net.Conn, error) {
	port := u.Port()
	if port == "" {
		port = "443"
		if u.Scheme == "http" {
			port = "80"
		}
	}
	host := u.Hostname()
	addrs, err := lookupPublicHost(host)
	if err == nil {
		kept := addrs[:0]
		for _, addr := range addrs {
			if !nonPublicIP(addr.IP) {
				kept = append(kept, addr)
			}
		}
		addrs = kept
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

var lookupPublicHost = func(host string) ([]net.IPAddr, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return net.DefaultResolver.LookupIPAddr(ctx, host)
}
