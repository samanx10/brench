package importer

import (
	"math/rand/v2"
	"regexp"
	"regexp/syntax"
	"strings"
	"unicode"
)

// maxPatternRepeat caps how often *, + and open {n,} repeat in a generated
// string, so ^[a-z]+$ gives a word, not a page.
const maxPatternRepeat = 4

// fromPattern generates a string that matches pattern (a JSON Schema
// pattern: ECMA-262, unanchored), with a length inside [minLen, maxLen]
// when it can (maxLen < 0: no limit). It returns false when the pattern
// does not parse as RE2 syntax (lookarounds, backreferences) or no attempt
// matched; the caller falls back and says so.
func fromPattern(rng *rand.Rand, pattern string, minLen, maxLen int) (string, bool) {
	re, err := regexp.Compile(pattern)
	if err != nil {
		return "", false
	}
	tree, err := syntax.Parse(pattern, syntax.Perl)
	if err != nil {
		return "", false
	}
	tree = tree.Simplify()
	var fallback string
	found := false
	for range 30 {
		var b strings.Builder
		if !genRegexp(rng, tree, &b, maxPatternRepeat+minLen) {
			return "", false
		}
		s := b.String()
		if !re.MatchString(s) {
			continue
		}
		n := len([]rune(s))
		if n >= minLen && (maxLen < 0 || n <= maxLen) {
			return s, true
		}
		if !found {
			fallback, found = s, true
		}
	}
	return fallback, found
}

// genRegexp writes a string matching re; open repeats (*, +, {n,}) run at
// most open times past their minimum.
func genRegexp(rng *rand.Rand, re *syntax.Regexp, b *strings.Builder, open int) bool {
	switch re.Op {
	case syntax.OpNoMatch:
		return false
	case syntax.OpEmptyMatch, syntax.OpBeginLine, syntax.OpEndLine, syntax.OpBeginText, syntax.OpEndText,
		syntax.OpWordBoundary, syntax.OpNoWordBoundary:
		return true
	case syntax.OpLiteral:
		b.WriteString(string(re.Rune))
		return true
	case syntax.OpCharClass:
		r, ok := pickRune(rng, re.Rune)
		if ok {
			b.WriteRune(r)
		}
		return ok
	case syntax.OpAnyChar, syntax.OpAnyCharNotNL:
		b.WriteByte("abcdefghijklmnopqrstuvwxyz0123456789"[rng.IntN(36)])
		return true
	case syntax.OpCapture:
		return genRegexp(rng, re.Sub[0], b, open)
	case syntax.OpConcat:
		for _, s := range re.Sub {
			if !genRegexp(rng, s, b, open) {
				return false
			}
		}
		return true
	case syntax.OpAlternate:
		return genRegexp(rng, re.Sub[rng.IntN(len(re.Sub))], b, open)
	case syntax.OpStar, syntax.OpPlus, syntax.OpQuest, syntax.OpRepeat:
		lo, hi := 0, open
		switch re.Op {
		case syntax.OpPlus:
			lo, hi = 1, 1+open
		case syntax.OpQuest:
			hi = 1
		case syntax.OpRepeat:
			lo, hi = re.Min, re.Max
			if hi < 0 {
				hi = lo + open
			}
		}
		n := lo
		if hi > lo {
			n += rng.IntN(hi - lo + 1)
		}
		for range n {
			if !genRegexp(rng, re.Sub[0], b, open) {
				return false
			}
		}
		return true
	}
	return false
}

// pickRune picks a rune from a character class (pairs of lo, hi), preferring
// letters and digits, then other printable ASCII, so [^/] gives "a", not a
// control character.
func pickRune(rng *rand.Rand, ranges []rune) (rune, bool) {
	var nice, ascii []rune
	for i := 0; i+1 < len(ranges); i += 2 {
		for r := max(ranges[i], 0x20); r <= min(ranges[i+1], 0x7e); r++ {
			ascii = append(ascii, r)
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				nice = append(nice, r)
			}
		}
	}
	switch {
	case len(nice) > 0:
		return nice[rng.IntN(len(nice))], true
	case len(ascii) > 0:
		return ascii[rng.IntN(len(ascii))], true
	case len(ranges) >= 2:
		return ranges[0], true
	}
	return 0, false
}
