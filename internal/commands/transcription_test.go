package commands

import (
	"encoding/binary"
	"errors"
	"strings"
	"testing"
)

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

func TestSplitPCM16WAVCoversFullAudioWithOverlap(t *testing.T) {
	const sampleRate = 10
	const sampleCount = 49 * sampleRate
	samples := make([]int16, sampleCount)
	for i := range samples {
		samples[i] = int16(i)
	}
	wav := makeTestPCM16WAV(t, samples, sampleRate)

	chunks, err := splitPCM16WAV(wav, 15, 2)
	if err != nil {
		t.Fatalf("splitPCM16WAV returned error: %v", err)
	}
	if len(chunks) != 4 {
		t.Fatalf("got %d chunks, want 4", len(chunks))
	}

	wantStarts := []int{0, 130, 260, 390}
	wantEnds := []int{150, 280, 410, 490}
	for i, chunk := range chunks {
		_, dataOffset, dataLength, err := parsePCM16WAV(chunk)
		if err != nil {
			t.Fatalf("chunk %d is not a valid WAV: %v", i+1, err)
		}
		if got, want := dataLength/2, wantEnds[i]-wantStarts[i]; got != want {
			t.Fatalf("chunk %d has %d samples, want %d", i+1, got, want)
		}
		for sampleIndex := 0; sampleIndex < dataLength/2; sampleIndex++ {
			got := int16(binary.LittleEndian.Uint16(chunk[dataOffset+sampleIndex*2 : dataOffset+(sampleIndex+1)*2]))
			want := samples[wantStarts[i]+sampleIndex]
			if got != want {
				t.Fatalf("chunk %d sample %d = %d, want original sample %d", i+1, sampleIndex, got, want)
			}
		}
	}
}

func TestSplitPCM16WAVKeepsShortAudioAsOneChunk(t *testing.T) {
	samples := make([]int16, 12*10)
	wav := makeTestPCM16WAV(t, samples, 10)

	chunks, err := splitPCM16WAV(wav, 15, 2)
	if err != nil {
		t.Fatalf("splitPCM16WAV returned error: %v", err)
	}
	if len(chunks) != 1 {
		t.Fatalf("got %d chunks, want one", len(chunks))
	}
	_, _, dataLength, err := parsePCM16WAV(chunks[0])
	if err != nil {
		t.Fatalf("short chunk is not a valid WAV: %v", err)
	}
	if got, want := dataLength, len(samples)*2; got != want {
		t.Fatalf("chunk has %d audio bytes, want %d", got, want)
	}
}

func TestSplitPCM16WAVRejectsInvalidInput(t *testing.T) {
	if _, err := splitPCM16WAV([]byte("not a wave"), 15, 2); err == nil {
		t.Fatal("expected invalid WAV to be rejected")
	}
	if _, err := splitPCM16WAV(makeTestPCM16WAV(t, []int16{1}, 10), 15, 15); err == nil {
		t.Fatal("expected invalid chunk overlap to be rejected")
	}
}

func TestJoinTranscriptionChunksRemovesOverlapAndKeepsPunctuation(t *testing.T) {
	got := joinTranscriptionChunks([]string{
		"Olha, vamos almoçar eu peguei",
		"eu peguei, eu dormi e acordei.",
		"e acordei. Depois fui embora.",
	})
	want := "Olha, vamos almoçar eu peguei, eu dormi e acordei. Depois fui embora."
	if got != want {
		t.Fatalf("joined transcript = %q, want %q", got, want)
	}
}

func TestTranscribeAudioChunksUsesEveryChunk(t *testing.T) {
	chunks := [][]byte{{1}, {2}, {3}}
	var calls int
	got, err := transcribeAudioChunks(chunks, func(chunk []byte) (string, error) {
		calls++
		switch chunk[0] {
		case 1:
			return "Primeira parte, começo do trecho", nil
		case 2:
			return "do trecho e seguimos", nil
		case 3:
			return "e seguimos até o fim.", nil
		default:
			return "", errors.New("unexpected chunk")
		}
	})
	if err != nil {
		t.Fatalf("transcribeAudioChunks returned error: %v", err)
	}
	if calls != len(chunks) {
		t.Fatalf("transcriber was called %d times, want %d", calls, len(chunks))
	}
	if want := "Primeira parte, começo do trecho e seguimos até o fim."; got != want {
		t.Fatalf("joined transcript = %q, want %q", got, want)
	}
}

func TestTranscribeAudioChunksNeverReturnsPartialResult(t *testing.T) {
	chunks := [][]byte{{1}, {2}, {3}}
	calls := 0
	got, err := transcribeAudioChunks(chunks, func([]byte) (string, error) {
		calls++
		if calls == 2 {
			return "", errors.New("provider offline")
		}
		return "partial words", nil
	})
	if err == nil || !strings.Contains(err.Error(), "chunk 2/3") {
		t.Fatalf("error = %v, want failure for chunk 2/3", err)
	}
	if got != "" {
		t.Fatalf("partial transcript = %q, want empty result", got)
	}
	if calls != 2 {
		t.Fatalf("transcriber was called %d times, want to stop after failed second chunk", calls)
	}
}

func makeTestPCM16WAV(t *testing.T, samples []int16, sampleRate uint32) []byte {
	t.Helper()
	pcm := make([]byte, len(samples)*2)
	for i, sample := range samples {
		binary.LittleEndian.PutUint16(pcm[i*2:i*2+2], uint16(sample))
	}
	wav := make([]byte, 44+len(pcm))
	copy(wav[0:4], "RIFF")
	binary.LittleEndian.PutUint32(wav[4:8], uint32(len(wav)-8))
	copy(wav[8:12], "WAVE")
	copy(wav[12:16], "fmt ")
	binary.LittleEndian.PutUint32(wav[16:20], 16)
	binary.LittleEndian.PutUint16(wav[20:22], 1)
	binary.LittleEndian.PutUint16(wav[22:24], 1)
	binary.LittleEndian.PutUint32(wav[24:28], sampleRate)
	binary.LittleEndian.PutUint32(wav[28:32], sampleRate*2)
	binary.LittleEndian.PutUint16(wav[32:34], 2)
	binary.LittleEndian.PutUint16(wav[34:36], 16)
	copy(wav[36:40], "data")
	binary.LittleEndian.PutUint32(wav[40:44], uint32(len(pcm)))
	copy(wav[44:], pcm)
	return wav
}
