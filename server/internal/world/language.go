package world

import (
	"unicode"
)

var (
	lowerVowels     = []rune{'a', 'e', 'i', 'o', 'u', 'y'}
	upperVowels     = []rune{'A', 'E', 'I', 'O', 'U', 'Y'}
	lowerConsonants = []rune{'b', 'c', 'd', 'f', 'g', 'h', 'j', 'k', 'l', 'm', 'n', 'p', 'q', 'r', 's', 't', 'v', 'w', 'x', 'z'}
	upperConsonants = []rune{'B', 'C', 'D', 'F', 'G', 'H', 'J', 'K', 'L', 'M', 'N', 'P', 'Q', 'R', 'S', 'T', 'V', 'W', 'X', 'Z'}
)

func vowelIndex(r rune) int {
	for i, v := range lowerVowels {
		if r == v {
			return i
		}
	}
	for i, v := range upperVowels {
		if r == v {
			return i
		}
	}
	return -1
}

func consonantIndex(r rune) int {
	for i, c := range lowerConsonants {
		if r == c {
			return i
		}
	}
	for i, c := range upperConsonants {
		if r == c {
			return i
		}
	}
	return -1
}

// ScrambleMessage scrambles text into a pseudo-foreign phonetic dialect of the
// sender's empire. Punctuation, whitespace, and letter casing are preserved.
func ScrambleMessage(msg string, senderEmpire int) string {
	if msg == "" {
		return ""
	}

	var cShift, vShift int
	switch senderEmpire {
	case 1: // Shinsoo
		cShift, vShift = 3, 1
	case 2: // Chunjo
		cShift, vShift = 7, 2
	case 3: // Jinno
		cShift, vShift = 11, 3
	default:
		cShift, vShift = 5, 1
	}

	runes := []rune(msg)
	out := make([]rune, len(runes))

	for i, r := range runes {
		if vi := vowelIndex(r); vi >= 0 {
			nextIdx := (vi + vShift) % len(lowerVowels)
			if unicode.IsUpper(r) {
				out[i] = upperVowels[nextIdx]
			} else {
				out[i] = lowerVowels[nextIdx]
			}
		} else if ci := consonantIndex(r); ci >= 0 {
			nextIdx := (ci + cShift) % len(lowerConsonants)
			if unicode.IsUpper(r) {
				out[i] = upperConsonants[nextIdx]
			} else {
				out[i] = lowerConsonants[nextIdx]
			}
		} else if unicode.IsDigit(r) {
			out[i] = '0' + (r-'0'+rune(cShift))%10
		} else {
			out[i] = r
		}
	}

	return string(out)
}

// ShouldScramble reports whether text sent from senderEmpire to receiverEmpire
// must be scrambled by the language barrier.
func ShouldScramble(senderEmpire, receiverEmpire int, senderIsGM, receiverIsGM bool) bool {
	// Game Masters understand and speak all tongues.
	if senderIsGM || receiverIsGM {
		return false
	}
	// Characters with no empire (or neutral) are not barred.
	if senderEmpire <= 0 || receiverEmpire <= 0 {
		return false
	}
	// Same empire speaks the same language.
	if senderEmpire == receiverEmpire {
		return false
	}
	// Foreign empire language barrier applies.
	return true
}
