package commands

import (
	"encoding/base64"
	"testing"
)

func TestValidatePublicURL(t *testing.T) {
	ok := []string{
		"https://generativelanguage.googleapis.com/v1beta/models/x:generateContent",
		"http://tokenharbor.ai/v1/chat/completions",
	}
	for _, u := range ok {
		if _, err := validatePublicURL(u); err != nil {
			t.Fatalf("%s should be allowed: %v", u, err)
		}
	}
	bad := []string{
		"http://127.0.0.1:8080/x",
		"http://localhost/x",
		"http://10.0.0.1/x",
		"http://192.168.1.1/x",
		"http://169.254.169.254/latest/meta-data/",
		"ftp://example.com/x",
		"http://foo.local/x",
	}
	for _, u := range bad {
		if _, err := validatePublicURL(u); err == nil {
			t.Fatalf("%s must be rejected", u)
		}
	}
}

func TestExtractGeminiImage(t *testing.T) {
	payload := []byte(`{"candidates":[{"content":{"parts":[
		{"text":"thinking out loud"},
		{"inlineData":{"mimeType":"image/png","data":"` + base64.StdEncoding.EncodeToString([]byte("PNGDATA")) + `"}}
	]}}]}`)
	data, mime, err := extractGeminiImage(payload)
	if err != nil {
		t.Fatalf("extract failed: %v", err)
	}
	if string(data) != "PNGDATA" || mime != "image/png" {
		t.Fatalf("got data=%q mime=%q", data, mime)
	}
}

func TestExtractGeminiImageNoImage(t *testing.T) {
	payload := []byte(`{"candidates":[{"content":{"parts":[{"text":"only text"}]}}]}`)
	if _, _, err := extractGeminiImage(payload); err == nil {
		t.Fatal("response without inline image must error")
	}
}
