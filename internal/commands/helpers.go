package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"nyxbot-go/internal/httpx"
	"nyxbot-go/internal/logger"
)

var httpClient = httpx.Client(20 * time.Second)

// logErr registers best-effort failures (replies, sends, deletes) in the log
// instead of silently dropping them with `_ =`.
func logErr(op string, err error) {
	if err != nil {
		logger.Yellow("[ignored] %s: %v", op, err)
	}
}

func cleanDigits(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func toUserJID(s string) types.JID {
	s = strings.TrimSpace(s)
	if s == "" {
		return types.EmptyJID
	}
	if strings.Contains(s, "@") {
		j, err := types.ParseJID(s)
		if err == nil {
			return j.ToNonAD()
		}
	}
	d := cleanDigits(s)
	if d == "" {
		return types.EmptyJID
	}
	return types.NewJID(d, types.DefaultUserServer)
}

func getContextInfo(m *waE2E.Message) *waE2E.ContextInfo {
	if m == nil {
		return nil
	}
	switch {
	case m.ExtendedTextMessage != nil:
		return m.ExtendedTextMessage.ContextInfo
	case m.ImageMessage != nil:
		return m.ImageMessage.ContextInfo
	case m.VideoMessage != nil:
		return m.VideoMessage.ContextInfo
	case m.AudioMessage != nil:
		return m.AudioMessage.ContextInfo
	case m.StickerMessage != nil:
		return m.StickerMessage.ContextInfo
	case m.DocumentMessage != nil:
		return m.DocumentMessage.ContextInfo
	}
	return nil
}

func resolveTarget(ctx *Context) types.JID {
	return canonicalTarget(ctx, resolveTargetRaw(ctx))
}

func resolveTargetRaw(ctx *Context) types.JID {
	ci := getContextInfo(ctx.Message)
	if ci != nil {
		if len(ci.MentionedJID) > 0 {
			if j, err := types.ParseJID(ci.MentionedJID[0]); err == nil {
				return j.ToNonAD()
			}
		}
		if ci.Participant != nil && *ci.Participant != "" {
			if j, err := types.ParseJID(*ci.Participant); err == nil {
				return j.ToNonAD()
			}
		}
	}
	if len(ctx.Args) > 0 {
		d := cleanDigits(ctx.Args[0])
		if len(d) >= 8 {
			return types.NewJID(d, types.DefaultUserServer)
		}
	}
	return types.EmptyJID
}

// canonicalTarget troca uma menção em LID pelo telefone da mesma pessoa, para
// créditos, transferências e compras caírem sempre na mesma linha de economia.
// Pede ao bot que resolva (e aprenda o par), caindo no próprio JID se não der.
func canonicalTarget(ctx *Context, j types.JID) types.JID {
	j = j.ToNonAD()
	if j.IsEmpty() || j.Server != types.HiddenUserServer {
		return j
	}
	resolver, ok := ctx.Bot.(interface {
		CanonicalizeSender(types.JID, []types.GroupParticipant) types.JID
	})
	if !ok {
		return j
	}
	var participants []types.GroupParticipant
	if ctx.GroupInfo != nil {
		participants = ctx.GroupInfo.Participants
	}
	if resolved := resolver.CanonicalizeSender(j, participants); !resolved.IsEmpty() {
		return resolved.ToNonAD()
	}
	return j
}

func getQuotedMessage(ctx *Context) *waE2E.Message {
	ci := getContextInfo(ctx.Message)
	if ci == nil {
		return nil
	}
	return ci.QuotedMessage
}

func mentionTag(j types.JID) string {
	return "@" + j.User
}

func httpGetBytes(url string) ([]byte, error) {
	return httpGetWithHeaders(url, nil)
}

// httpGetWithHeaders faz GET com até 3 tentativas em falhas transitórias
// (erro de rede, 429, 5xx) — a saída de dados do Railway oscila.
func httpGetWithHeaders(url string, headers map[string]string) ([]byte, error) {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Duration(attempt) * 700 * time.Millisecond)
		}
		data, retryable, err := httpGetAttempt(url, headers)
		if err == nil {
			return data, nil
		}
		lastErr = err
		if !retryable {
			return nil, err
		}
	}
	return nil, lastErr
}

// httpGetAttempt performs one GET. retryable marca falhas que valem outra
// tentativa; 4xx (exceto 429) são repassadas como estão para o chamador.
func httpGetAttempt(url string, headers map[string]string) ([]byte, bool, error) {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, true, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		return nil, true, fmt.Errorf("HTTP %d em %s", resp.StatusCode, url)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 30<<20))
	if err != nil {
		return nil, true, err
	}
	return data, false, nil
}

func jsonUnmarshal(b []byte, dst any) error {
	return json.Unmarshal(b, dst)
}

func httpGetJSON(url string, dst any) error {
	b, err := httpGetBytes(url)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, dst)
}

func httpPostJSON(url string, body any, headers map[string]string, dst any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "NyxBot/2.0 (Go)")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 10<<20))
	if err != nil {
		return err
	}
	return json.Unmarshal(data, dst)
}

var linkRegex = regexp.MustCompile(`(?i)(https?://[^\s]+)|(www\.[^\s]+)|(wa\.me/[^\s]+)|(chat\.whatsapp\.com/[^\s]+)`)
