package commands

import (
	"encoding/binary"
	"fmt"
	"strings"
	"unicode"
)

const (
	transcriptionChunkSeconds        = 15
	transcriptionChunkOverlapSeconds = 2
)

// splitPCM16WAV breaks the normalized mono PCM WAV into overlapping windows.
// The overlap gives the speech model context at sentence/word boundaries.
func splitPCM16WAV(wav []byte, chunkSeconds, overlapSeconds int) ([][]byte, error) {
	format, dataOffset, dataLength, err := parsePCM16WAV(wav)
	if err != nil {
		return nil, err
	}
	if chunkSeconds <= 0 || overlapSeconds < 0 || overlapSeconds >= chunkSeconds {
		return nil, fmt.Errorf("invalid transcription chunk sizes")
	}

	blockAlign := int(format.blockAlign)
	dataLength -= dataLength % blockAlign
	if dataLength == 0 {
		return nil, fmt.Errorf("WAV audio data is empty")
	}
	bytesPerSecond := int(format.sampleRate) * blockAlign
	chunkBytes := chunkSeconds * bytesPerSecond
	overlapBytes := overlapSeconds * bytesPerSecond
	stepBytes := chunkBytes - overlapBytes
	chunkBytes -= chunkBytes % blockAlign
	stepBytes -= stepBytes % blockAlign
	if chunkBytes <= 0 || stepBytes <= 0 {
		return nil, fmt.Errorf("transcription chunk is smaller than one audio frame")
	}

	var chunks [][]byte
	for start := 0; start < dataLength; start += stepBytes {
		end := min(start+chunkBytes, dataLength)
		pcm := wav[dataOffset+start : dataOffset+end]
		chunk, err := makePCM16WAV(format, pcm)
		if err != nil {
			return nil, err
		}
		chunks = append(chunks, chunk)
		if end == dataLength {
			break
		}
	}
	return chunks, nil
}

type pcm16WAVFormat struct {
	channels      uint16
	sampleRate    uint32
	blockAlign    uint16
	bitsPerSample uint16
}

func parsePCM16WAV(wav []byte) (pcm16WAVFormat, int, int, error) {
	if len(wav) < 12 || string(wav[:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
		return pcm16WAVFormat{}, 0, 0, fmt.Errorf("invalid RIFF/WAVE audio")
	}

	var format pcm16WAVFormat
	var audioFormat uint16
	formatFound := false
	dataOffset, dataLength := 0, 0
	for offset := 12; offset+8 <= len(wav); {
		chunkSize := uint64(binary.LittleEndian.Uint32(wav[offset+4 : offset+8]))
		chunkStart := offset + 8
		if chunkSize > uint64(len(wav)-chunkStart) {
			return pcm16WAVFormat{}, 0, 0, fmt.Errorf("truncated WAV chunk %q", string(wav[offset:offset+4]))
		}
		chunkEnd := chunkStart + int(chunkSize)
		switch string(wav[offset : offset+4]) {
		case "fmt ":
			if chunkSize < 16 {
				return pcm16WAVFormat{}, 0, 0, fmt.Errorf("invalid WAV format chunk")
			}
			audioFormat = binary.LittleEndian.Uint16(wav[chunkStart : chunkStart+2])
			format.channels = binary.LittleEndian.Uint16(wav[chunkStart+2 : chunkStart+4])
			format.sampleRate = binary.LittleEndian.Uint32(wav[chunkStart+4 : chunkStart+8])
			format.blockAlign = binary.LittleEndian.Uint16(wav[chunkStart+12 : chunkStart+14])
			format.bitsPerSample = binary.LittleEndian.Uint16(wav[chunkStart+14 : chunkStart+16])
			formatFound = true
		case "data":
			dataOffset, dataLength = chunkStart, int(chunkSize)
		}
		offset = chunkEnd + int(chunkSize&1)
	}
	if !formatFound || dataOffset == 0 {
		return pcm16WAVFormat{}, 0, 0, fmt.Errorf("WAV is missing fmt/data chunk")
	}
	if audioFormat != 1 || format.bitsPerSample != 16 {
		return pcm16WAVFormat{}, 0, 0, fmt.Errorf("WAV must contain 16-bit PCM audio")
	}
	if format.channels == 0 || format.sampleRate == 0 || format.blockAlign == 0 {
		return pcm16WAVFormat{}, 0, 0, fmt.Errorf("invalid WAV audio format")
	}
	if expected := format.channels * (format.bitsPerSample / 8); format.blockAlign != expected {
		return pcm16WAVFormat{}, 0, 0, fmt.Errorf("invalid WAV block alignment")
	}
	return format, dataOffset, dataLength, nil
}

func makePCM16WAV(format pcm16WAVFormat, pcm []byte) ([]byte, error) {
	if uint64(len(pcm)) > uint64(^uint32(0))-36 {
		return nil, fmt.Errorf("WAV chunk is too large")
	}
	wav := make([]byte, 44+len(pcm))
	copy(wav[0:4], "RIFF")
	binary.LittleEndian.PutUint32(wav[4:8], uint32(len(wav)-8))
	copy(wav[8:12], "WAVE")
	copy(wav[12:16], "fmt ")
	binary.LittleEndian.PutUint32(wav[16:20], 16)
	binary.LittleEndian.PutUint16(wav[20:22], 1) // PCM
	binary.LittleEndian.PutUint16(wav[22:24], format.channels)
	binary.LittleEndian.PutUint32(wav[24:28], format.sampleRate)
	byteRate := format.sampleRate * uint32(format.blockAlign)
	binary.LittleEndian.PutUint32(wav[28:32], byteRate)
	binary.LittleEndian.PutUint16(wav[32:34], format.blockAlign)
	binary.LittleEndian.PutUint16(wav[34:36], format.bitsPerSample)
	copy(wav[36:40], "data")
	binary.LittleEndian.PutUint32(wav[40:44], uint32(len(pcm)))
	copy(wav[44:], pcm)
	return wav, nil
}

// transcribeAudioChunks processes every audio window and deliberately fails the
// whole request if any window fails, so callers never mistake a partial result
// for a complete transcript.
func transcribeAudioChunks(chunks [][]byte, transcribe func([]byte) (string, error)) (string, error) {
	if len(chunks) == 0 {
		return "", fmt.Errorf("no audio chunks to transcribe")
	}
	if transcribe == nil {
		return "", fmt.Errorf("audio transcriber is not configured")
	}

	transcripts := make([]string, 0, len(chunks))
	for i, chunk := range chunks {
		transcript, err := transcribe(chunk)
		if err != nil {
			return "", fmt.Errorf("transcription chunk %d/%d: %w", i+1, len(chunks), err)
		}
		if strings.TrimSpace(transcript) == "" {
			return "", fmt.Errorf("transcription chunk %d/%d returned empty text", i+1, len(chunks))
		}
		transcripts = append(transcripts, transcript)
	}

	transcript := joinTranscriptionChunks(transcripts)
	if strings.TrimSpace(transcript) == "" {
		return "", fmt.Errorf("transcription returned empty text")
	}
	return transcript, nil
}

// joinTranscriptionChunks removes repeated words from the small overlap between
// adjacent audio windows while preserving useful punctuation at the seam.
func joinTranscriptionChunks(chunks []string) string {
	var words []string
	for _, chunk := range chunks {
		next := strings.Fields(strings.TrimSpace(chunk))
		if len(next) == 0 {
			continue
		}
		maxOverlap := min(12, min(len(words), len(next)))
		overlap := 0
		for n := maxOverlap; n >= 2; n-- {
			matches := true
			for i := 0; i < n; i++ {
				left := normalizeTranscriptWord(words[len(words)-n+i])
				right := normalizeTranscriptWord(next[i])
				if left == "" || left != right {
					matches = false
					break
				}
			}
			if matches {
				overlap = n
				break
			}
		}
		for i := 0; i < overlap; i++ {
			wordIndex := len(words) - overlap + i
			words[wordIndex] = mergeTranscriptWordPunctuation(words[wordIndex], next[i])
		}
		words = append(words, next[overlap:]...)
	}
	return strings.Join(words, " ")
}

func mergeTranscriptWordPunctuation(left, right string) string {
	leftPunctuation := trailingTranscriptPunctuation(left)
	rightPunctuation := trailingTranscriptPunctuation(right)
	if transcriptPunctuationWeight(rightPunctuation) <= transcriptPunctuationWeight(leftPunctuation) {
		return left
	}
	return strings.TrimRightFunc(left, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) + rightPunctuation
}

func trailingTranscriptPunctuation(word string) string {
	runes := []rune(word)
	start := len(runes)
	for start > 0 && !unicode.IsLetter(runes[start-1]) && !unicode.IsDigit(runes[start-1]) {
		start--
	}
	return string(runes[start:])
}

func transcriptPunctuationWeight(punctuation string) int {
	if strings.ContainsAny(punctuation, ".!?…") {
		return 3
	}
	if strings.ContainsAny(punctuation, ",;:") {
		return 2
	}
	if punctuation != "" {
		return 1
	}
	return 0
}

func normalizeTranscriptWord(word string) string {
	word = strings.ToLower(strings.NewReplacer(
		"á", "a", "à", "a", "ã", "a", "â", "a", "é", "e", "ê", "e",
		"í", "i", "ó", "o", "ô", "o", "õ", "o", "ú", "u", "ç", "c",
	).Replace(word))
	var normalized strings.Builder
	for _, r := range word {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			normalized.WriteRune(r)
		}
	}
	return normalized.String()
}
