// Package importer turns things people already have (a curl command, a
// browser HAR file, an OpenAPI spec) into brench run configs.
package importer

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// SplitCommand splits a pasted command line into arguments the way the shell
// it was written for would. Commands copied as "cURL (cmd)" from Chrome,
// Edge or Firefox (carets before quotes, " ^" line continuations) are read
// with cmd.exe and MS C runtime rules; everything else with POSIX shell rules
// (single quotes, double quotes, $'...', backslash escapes and line
// continuations). Variables such as $TOKEN or %TOKEN% are not expanded.
func SplitCommand(s string) ([]string, error) {
	if looksLikeCmd(s) {
		return splitCmd(s)
	}
	return splitPOSIX(s)
}

// looksLikeCmd reports whether s was written for Windows cmd.exe: browsers
// escape every quote as ^" and end continued lines with " ^".
func looksLikeCmd(s string) bool {
	if strings.Contains(s, `^"`) {
		return true
	}
	for _, line := range strings.Split(s, "\n") {
		if strings.HasSuffix(strings.TrimRight(line, "\r \t"), " ^") {
			return true
		}
	}
	return false
}

// splitPOSIX implements the quoting subset of the POSIX shell that pasted
// commands use.
func splitPOSIX(s string) ([]string, error) {
	var args []string
	var cur strings.Builder
	inArg := false
	flush := func() {
		if inArg {
			args = append(args, cur.String())
		}
		cur.Reset()
		inArg = false
	}
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			flush()
			i++
		case c == '#' && !inArg:
			// A comment runs to the end of the line.
			for i < len(s) && s[i] != '\n' {
				i++
			}
		case c == '\\':
			inArg = true
			if i+1 >= len(s) {
				i++
				continue
			}
			if s[i+1] == '\n' {
				i += 2 // line continuation
				if !inArgNonEmpty(&cur) {
					inArg = false
				}
				continue
			}
			if s[i+1] == '\r' && i+2 < len(s) && s[i+2] == '\n' {
				i += 3
				if !inArgNonEmpty(&cur) {
					inArg = false
				}
				continue
			}
			cur.WriteByte(s[i+1])
			i += 2
		case c == '\'':
			inArg = true
			end := strings.IndexByte(s[i+1:], '\'')
			if end < 0 {
				return nil, fmt.Errorf("unterminated single quote in the command")
			}
			cur.WriteString(s[i+1 : i+1+end])
			i += end + 2
		case c == '$' && i+1 < len(s) && s[i+1] == '\'':
			inArg = true
			n, err := ansiC(s[i+2:], &cur)
			if err != nil {
				return nil, err
			}
			i += 2 + n
		case c == '"':
			inArg = true
			i++
			closed := false
			for i < len(s) {
				d := s[i]
				if d == '"' {
					closed = true
					i++
					break
				}
				if d == '\\' && i+1 < len(s) {
					switch s[i+1] {
					case '"', '\\', '$', '`':
						cur.WriteByte(s[i+1])
						i += 2
						continue
					case '\n':
						i += 2
						continue
					}
				}
				cur.WriteByte(d)
				i++
			}
			if !closed {
				return nil, fmt.Errorf("unterminated double quote in the command")
			}
		default:
			inArg = true
			cur.WriteByte(c)
			i++
		}
	}
	flush()
	return args, nil
}

func inArgNonEmpty(b *strings.Builder) bool { return b.Len() > 0 }

// ansiC decodes the body of a $'...' string (after the opening quote) into
// out and returns how many bytes of s it consumed, closing quote included.
func ansiC(s string, out *strings.Builder) (int, error) {
	for i := 0; i < len(s); {
		c := s[i]
		if c == '\'' {
			return i + 1, nil
		}
		if c != '\\' || i+1 >= len(s) {
			out.WriteByte(c)
			i++
			continue
		}
		e := s[i+1]
		i += 2
		switch e {
		case 'n':
			out.WriteByte('\n')
		case 't':
			out.WriteByte('\t')
		case 'r':
			out.WriteByte('\r')
		case 'a':
			out.WriteByte('\a')
		case 'b':
			out.WriteByte('\b')
		case 'e', 'E':
			out.WriteByte(0x1b)
		case 'f':
			out.WriteByte('\f')
		case 'v':
			out.WriteByte('\v')
		case '\\', '\'', '"', '?':
			out.WriteByte(e)
		case 'x', 'u', 'U':
			max := map[byte]int{'x': 2, 'u': 4, 'U': 8}[e]
			j := 0
			for j < max && i+j < len(s) && isHex(s[i+j]) {
				j++
			}
			if j == 0 {
				out.WriteByte('\\')
				out.WriteByte(e)
				continue
			}
			v, _ := strconv.ParseUint(s[i:i+j], 16, 32)
			if e == 'x' {
				out.WriteByte(byte(v))
			} else {
				out.WriteRune(rune(v))
			}
			i += j
		case '0', '1', '2', '3', '4', '5', '6', '7':
			j := 1
			for j < 3 && i-1+j < len(s) && s[i-1+j] >= '0' && s[i-1+j] <= '7' {
				j++
			}
			v, _ := strconv.ParseUint(s[i-1:i-1+j], 8, 8)
			out.WriteByte(byte(v))
			i += j - 1
		default:
			out.WriteByte('\\')
			out.WriteByte(e)
		}
	}
	return 0, fmt.Errorf("unterminated $'...' string in the command")
}

func isHex(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

// splitCmd reads a cmd.exe command line: first cmd.exe removes carets (a
// caret takes the next character literally; a caret at the end of a line
// joins the next line), then the MS C runtime splits arguments (double
// quotes group, backslashes only matter before a quote).
func splitCmd(s string) ([]string, error) {
	var b strings.Builder
	for i := 0; i < len(s); {
		c := s[i]
		if c != '^' {
			b.WriteByte(c)
			i++
			continue
		}
		i++
		switch {
		case i >= len(s):
		case s[i] == '\r' && i+1 < len(s) && s[i+1] == '\n':
			i += 2
			i = takeLiteralAfterContinuation(s, i, &b)
		case s[i] == '\n':
			i++
			i = takeLiteralAfterContinuation(s, i, &b)
		default:
			_, size := utf8.DecodeRuneInString(s[i:])
			b.WriteString(s[i : i+size])
			i += size
		}
	}
	return splitCRT(b.String())
}

// takeLiteralAfterContinuation copies the first character of a continued
// line as-is (cmd.exe escapes it), which is how a "^<newline><newline>"
// sequence becomes one literal newline.
func takeLiteralAfterContinuation(s string, i int, b *strings.Builder) int {
	if i >= len(s) {
		return i
	}
	if s[i] == '\r' && i+1 < len(s) && s[i+1] == '\n' {
		b.WriteByte('\n')
		return i + 2
	}
	b.WriteByte(s[i])
	return i + 1
}

// splitCRT splits arguments with the MS C runtime rules. A newline that is
// not inside quotes separates arguments too (a pasted multi-line command).
func splitCRT(s string) ([]string, error) {
	var args []string
	var cur strings.Builder
	inArg, inQuote := false, false
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case !inQuote && (c == ' ' || c == '\t' || c == '\n' || c == '\r'):
			if inArg {
				args = append(args, cur.String())
				cur.Reset()
				inArg = false
			}
			i++
		case c == '\\':
			inArg = true
			n := 0
			for i < len(s) && s[i] == '\\' {
				n++
				i++
			}
			if i < len(s) && s[i] == '"' {
				cur.WriteString(strings.Repeat(`\`, n/2))
				if n%2 == 1 {
					cur.WriteByte('"')
					i++
				}
				continue
			}
			cur.WriteString(strings.Repeat(`\`, n))
		case c == '"':
			inArg = true
			if inQuote && i+1 < len(s) && s[i+1] == '"' {
				// "" inside quotes is a literal quote.
				cur.WriteByte('"')
				i += 2
				continue
			}
			inQuote = !inQuote
			i++
		default:
			inArg = true
			cur.WriteByte(c)
			i++
		}
	}
	if inQuote {
		return nil, fmt.Errorf("unterminated double quote in the command")
	}
	if inArg {
		args = append(args, cur.String())
	}
	return args, nil
}
