package commands

import (
	"strings"
	"testing"
)

func TestHasActiveForca_EmptyState(t *testing.T) {
	// Use a unique chat ID so tests don't interfere with each other
	chatID := "test-empty-" + t.Name()

	// Ensure no game exists for this chat
	delete(forcaState, chatID)

	got := HasActiveForca(chatID)
	if got {
		t.Errorf("HasActiveForca(%q) = true; want false (no game exists)", chatID)
	}
}

func TestHasActiveForca_ActiveGame(t *testing.T) {
	chatID := "test-active-" + t.Name()

	// Simulate an active forca game for this chat
	forcaState[chatID] = struct {
		Word    string
		Guessed map[rune]bool
		Errors  int
	}{
		Word:    "TESTE",
		Guessed: make(map[rune]bool),
		Errors:  0,
	}

	// Verify the game exists in the map
	if _, ok := forcaState[chatID]; !ok {
		t.Fatal("failed to set up forcaState before test")
	}

	got := HasActiveForca(chatID)
	if !got {
		t.Errorf("HasActiveForca(%q) = false; want true (game exists)", chatID)
	}
}

func TestHasActiveForca_CleanupResets(t *testing.T) {
	chatID := "test-cleanup-" + t.Name()

	// Set up a game
	forcaState[chatID] = struct {
		Word    string
		Guessed map[rune]bool
		Errors  int
	}{
		Word:    "BRASIL",
		Guessed: make(map[rune]bool),
		Errors:  1,
	}

	// Confirm game is active
	if !HasActiveForca(chatID) {
		t.Fatal("game should be active before cleanup")
	}

	// Simulate end of game (game removed)
	delete(forcaState, chatID)

	got := HasActiveForca(chatID)
	if got {
		t.Errorf("HasActiveForca(%q) = true after delete; want false", chatID)
	}
}

func TestHasActiveForca_DifferentChatsAreIndependent(t *testing.T) {
	chatA := "test-ind-a-" + t.Name()
	chatB := "test-ind-b-" + t.Name()

	// Only chatA has an active game
	forcaState[chatA] = struct {
		Word    string
		Guessed map[rune]bool
		Errors  int
	}{
		Word:    "GO",
		Guessed: make(map[rune]bool),
		Errors:  0,
	}

	if !HasActiveForca(chatA) {
		t.Errorf("HasActiveForca(%q) = false; want true", chatA)
	}
	if HasActiveForca(chatB) {
		t.Errorf("HasActiveForca(%q) = true; want false (no game in this chat)", chatB)
	}
}

func TestHasActiveForca_CaseSensitiveChatID(t *testing.T) {
	chatID := "test-case-" + strings.ToLower(t.Name())
	chatID2 := "test-case-" + strings.ToUpper(t.Name())

	// These are different keys even if they look similar
	if chatID == chatID2 {
		t.Skip("test names produce same key, skipping")
	}

	forcaState[chatID] = struct {
		Word    string
		Guessed map[rune]bool
		Errors  int
	}{
		Word:    "X",
		Guessed: make(map[rune]bool),
		Errors:  0,
	}

	if !HasActiveForca(chatID) {
		t.Errorf("HasActiveForca(%q) = false; want true", chatID)
	}
	if HasActiveForca(chatID2) {
		t.Errorf("HasActiveForca(%q) = true; want false (different chat ID)", chatID2)
	}
}
