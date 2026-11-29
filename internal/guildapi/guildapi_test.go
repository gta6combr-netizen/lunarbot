package guildapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"nyxbot-go/internal/db"

	"go.mau.fi/whatsmeow/types"
)

type fakeBot struct {
	sent   []string
	admin  bool
	remove error
}

func (f *fakeBot) SendText(_ types.JID, text string, _ ...string) error {
	f.sent = append(f.sent, text)
	return nil
}
func (f *fakeBot) IsGroupAdmin(_ types.JID) bool { return f.admin }
func (f *fakeBot) RemoveGroupParticipant(_, _ types.JID) error {
	return f.remove
}

func newTestServer(t *testing.T) (*Server, *db.DB, *fakeBot) {
	t.Helper()
	d, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatalf("db open: %v", err)
	}
	t.Cleanup(func() { _ = d.Close() })
	bot := &fakeBot{admin: true}
	s, err := New(d, bot, nil, "chave-secreta", "", "", "")
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	return s, d, bot
}

func doJSON(t *testing.T, h http.Handler, method, path, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		reader = bytes.NewReader(b)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestGuildAPIAuth(t *testing.T) {
	s, _, _ := newTestServer(t)
	h := s.Handler()

	rec := doJSON(t, h, http.MethodGet, "/api/guild/warns?group=120363000000000000@g.us", "", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing token: got %d, want 401", rec.Code)
	}
	rec = doJSON(t, h, http.MethodGet, "/api/guild/warns?group=120363000000000000@g.us", "errada", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad token: got %d, want 401", rec.Code)
	}
	rec = doJSON(t, h, http.MethodGet, "/api/guild/warns?group=120363000000000000@g.us", "chave-secreta", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("good token: got %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
}

func TestGuildAPIWarnLifecycle(t *testing.T) {
	s, _, bot := newTestServer(t)
	h := s.Handler()
	group := "120363000000000000@g.us"
	user := "5511999999999"

	body := map[string]any{"group": group, "user": user, "reason": "spam no grupo"}
	rec := doJSON(t, h, http.MethodPost, "/api/guild/warn", "chave-secreta", body)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"count":1`) {
		t.Fatalf("warn: %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodPost, "/api/guild/warn", "chave-secreta", body)
	if !strings.Contains(rec.Body.String(), `"count":2`) {
		t.Fatalf("second warn: %s", rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodPost, "/api/guild/warn", "chave-secreta", body)
	if !strings.Contains(rec.Body.String(), `"removed":true`) {
		t.Fatalf("third warn should remove: %s", rec.Body.String())
	}
	if len(bot.sent) != 3 {
		t.Fatalf("expected 3 notifications, got %d", len(bot.sent))
	}
	rec = doJSON(t, h, http.MethodGet, "/api/guild/warns?group="+group, "chave-secreta", nil)
	if !strings.Contains(rec.Body.String(), `"count":3`) {
		t.Fatalf("list warns: %s", rec.Body.String())
	}

	rec = doJSON(t, h, http.MethodPost, "/api/guild/unwarn", "chave-secreta", body)
	if !strings.Contains(rec.Body.String(), `"count":2`) {
		t.Fatalf("unwarn: %s", rec.Body.String())
	}
}

func TestGuildAPIRejectsInvalidGroup(t *testing.T) {
	s, _, _ := newTestServer(t)
	rec := doJSON(t, s.Handler(), http.MethodPost, "/api/guild/warn", "chave-secreta",
		map[string]any{"group": "5511999999999@s.whatsapp.net", "user": "5511999999999"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("user JID as group: got %d, want 400", rec.Code)
	}
}

func TestGuildAPIValidExternalURL(t *testing.T) {
	orig := lookupPublicHost
	lookupPublicHost = func(host string) ([]net.IPAddr, error) {
		if host == "site.example.com" {
			return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
		}
		if host == "internal.example.com" {
			return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
		}
		return nil, fmt.Errorf("no such host")
	}
	defer func() { lookupPublicHost = orig }()

	tests := []struct {
		raw  string
		want bool
	}{
		{"https://site.example.com/hook", true},
		{"http://internal.example.com/hook", false},
		{"http://127.0.0.1:8080/hook", false},
		{"http://localhost/hook", false},
		{"http://10.0.0.5/hook", false},
		{"ftp://site.example.com/hook", false},
		{"http://169.254.169.254/latest/meta-data/", false},
		{"", false},
	}
	for _, tt := range tests {
		_, err := validExternalURL(tt.raw)
		if (err == nil) != tt.want {
			t.Errorf("%q: err=%v, want valid=%t", tt.raw, err, tt.want)
		}
	}
}
