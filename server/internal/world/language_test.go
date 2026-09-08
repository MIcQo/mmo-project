package world

import (
	"testing"
)

func TestLanguageScrambleMessage(t *testing.T) {
	orig := "Attack the red dragon at noon!"
	scrambled1 := ScrambleMessage(orig, 1) // Shinsoo
	scrambled2 := ScrambleMessage(orig, 2) // Chunjo
	scrambled3 := ScrambleMessage(orig, 3) // Jinno

	if scrambled1 == orig {
		t.Fatalf("Shinsoo scramble failed to obscure message: got %q", scrambled1)
	}
	if scrambled2 == orig {
		t.Fatalf("Chunjo scramble failed to obscure message: got %q", scrambled2)
	}
	if scrambled3 == orig {
		t.Fatalf("Jinno scramble failed to obscure message: got %q", scrambled3)
	}

	// Distinct dialects
	if scrambled1 == scrambled2 || scrambled2 == scrambled3 || scrambled1 == scrambled3 {
		t.Fatalf("Empire dialects should be distinct: %q vs %q vs %q", scrambled1, scrambled2, scrambled3)
	}

	// Length and punctuation preserved
	if len(scrambled1) != len(orig) {
		t.Fatalf("Length mismatch: got %d want %d", len(scrambled1), len(orig))
	}
	if scrambled1[len(scrambled1)-1] != '!' {
		t.Fatalf("Punctuation '!' was not preserved, got %c", scrambled1[len(scrambled1)-1])
	}
	if scrambled1[6] != ' ' {
		t.Fatalf("Whitespace was not preserved at index 6")
	}

	// Empty message
	if ScrambleMessage("", 1) != "" {
		t.Fatalf("Empty message should return empty")
	}
}

func TestLanguageShouldScramble(t *testing.T) {
	// Same empire: no scramble
	if ShouldScramble(1, 1, false, false) {
		t.Errorf("Same empire should not scramble")
	}
	if ShouldScramble(2, 2, false, false) {
		t.Errorf("Same empire should not scramble")
	}

	// Cross empire: scramble
	if !ShouldScramble(1, 2, false, false) {
		t.Errorf("Cross empire (1 vs 2) should scramble")
	}
	if !ShouldScramble(2, 3, false, false) {
		t.Errorf("Cross empire (2 vs 3) should scramble")
	}

	// Neutral / 0 empire: no scramble
	if ShouldScramble(0, 1, false, false) || ShouldScramble(1, 0, false, false) {
		t.Errorf("Zero empire should not scramble")
	}

	// GM bypass: sender or receiver GM avoids scramble
	if ShouldScramble(1, 2, true, false) {
		t.Errorf("Sender GM should bypass scramble")
	}
	if ShouldScramble(1, 2, false, true) {
		t.Errorf("Receiver GM should bypass scramble")
	}
	if ShouldScramble(1, 2, true, true) {
		t.Errorf("Both GM should bypass scramble")
	}
}
