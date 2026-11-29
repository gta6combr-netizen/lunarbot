package latam

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func decodeBody(r *http.Request, dst any) error {
	return json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(dst)
}

func TestNewDisabledWithoutConfig(t *testing.T) {
	for _, tc := range []struct{ url, key string }{
		{"", "key"}, {"https://x.supabase.co", ""},
	} {
		s, err := New(tc.url, tc.key)
		if err != nil || s != nil {
			t.Fatalf("New(%q,%q): s=%v err=%v", tc.url, tc.key, s, err)
		}
	}
}

func TestValidExternalURL(t *testing.T) {
	orig := lookupPublicHost
	lookupPublicHost = func(host string) ([]net.IPAddr, error) {
		switch host {
		case "public.example.com":
			return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
		case "internal.example.com":
			return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
		}
		return nil, fmt.Errorf("no such host")
	}
	defer func() { lookupPublicHost = orig }()

	tests := []struct {
		raw  string
		want bool
	}{
		{"https://public.example.com", true},
		{"http://internal.example.com", false},
		{"http://127.0.0.1", false},
		{"http://localhost", false},
		{"http://10.0.0.5", false},
		{"http://169.254.169.254", false},
		{"ftp://public.example.com", false},
		{"", false},
	}
	for _, tt := range tests {
		_, err := validExternalURL(tt.raw)
		if (err == nil) != tt.want {
			t.Errorf("%q: err=%v want=%t", tt.raw, err, tt.want)
		}
	}
}

func TestWarnPostsCorrectRow(t *testing.T) {
	var got []warningRow
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/rest/v1/advertencias" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("missing bearer key")
		}
		if err := decodeBody(r, &got); err != nil {
			t.Errorf("decode: %v", err)
		}
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()

	// httptest uses a loopback URL; inject a direct client for this test.
	s := &Sync{baseURL: srv.URL, key: "test-key", client: srv.Client()}
	s.Warn("120363@g.us", "5511999999999", "YG", "spam", "Lunar", 2)
	if len(got) != 1 {
		t.Fatalf("rows = %d, want 1", len(got))
	}
	row := got[0]
	if row.Grau != "media" || row.Pontos != 2 || row.Status != "ativa" {
		t.Fatalf("bad row: %+v", row)
	}
	if row.MemberNick != "YG" || row.AplicadaPor != "Lunar" || row.Motivo != "spam" {
		t.Fatalf("bad fields: %+v", row)
	}
	if !strings.HasPrefix(row.ID, "lunar-") {
		t.Fatalf("bad id: %s", row.ID)
	}
}

func TestUnwarnRevokesActiveRow(t *testing.T) {
	var upserted []warningRow
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`[{"id":"lunar-1","member_id":"5511999999999","member_nick":"YG","motivo":"spam","grau":"leve","pontos":1,"data":"hoje","aplicada_por":"Lunar","status":"ativa"}]`))
			return
		}
		if err := decodeBody(r, &upserted); err != nil {
			t.Errorf("decode: %v", err)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	s := &Sync{baseURL: srv.URL, key: "test-key", client: srv.Client()}
	s.Unwarn("5511999999999", "perdoado")
	if len(upserted) != 1 || upserted[0].Status != "revogada" {
		t.Fatalf("upserted = %+v", upserted)
	}
	if upserted[0].MotivoRevogacao == nil || *upserted[0].MotivoRevogacao != "perdoado" {
		t.Fatalf("reason not set: %+v", upserted[0])
	}
}
