package commands

import "testing"

func TestNormalizeAudioMIME(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"audio/ogg; codecs=opus", "audio/ogg"},
		{"audio/mp3", "audio/mpeg"},
		{"audio/x-m4a", "audio/mp4"},
		{"audio/wav", "audio/wav"},
		{"audio/webm", "audio/webm"},
		{"", "audio/ogg"},
	}
	for _, test := range tests {
		if got := normalizeAudioMIME(test.input); got != test.want {
			t.Errorf("normalizeAudioMIME(%q) = %q, want %q", test.input, got, test.want)
		}
	}
}
