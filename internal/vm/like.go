package vm

import (
	"strings"
	"unicode/utf8"
)

// matchLike implements LIKE as in SQLite: '%' matches any number of characters
// and '_' exactly one. Upper and lower case are equal for ASCII letters only.
//
// A mismatch only goes back to the latest '%', so the time is at most
// len(text) * len(pattern) for any pattern, which may come from a user.
func matchLike(text, pattern string) bool {
	t, p := 0, 0
	afterPercent, resume := -1, 0 // where to go back to
	for t < len(text) {
		switch {
		case p < len(pattern) && pattern[p] == '%':
			p++
			afterPercent, resume = p, t
		case p < len(pattern) && pattern[p] == '_':
			p++
			t += charLen(text[t:])
		case p < len(pattern) && lowerASCII(pattern[p]) == lowerASCII(text[t]):
			p++
			t++
		case afterPercent >= 0:
			resume += charLen(text[resume:]) // let '%' take one more
			p, t = afterPercent, resume
		default:
			return false
		}
	}
	return strings.Trim(pattern[p:], "%") == ""
}

func charLen(s string) int {
	_, n := utf8.DecodeRuneInString(s)
	return n
}

func lowerASCII(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}
