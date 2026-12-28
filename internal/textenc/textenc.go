// Package textenc reads text files that Windows tools saved with a byte
// order mark: Windows PowerShell 5.1 writes `>` and Out-File as UTF-16 and
// `-Encoding utf8` with a UTF-8 BOM, Notepad and Excel add the BOM too.
// encoding/json refuses both, so a report or collection saved that way
// would read as "invalid character".
package textenc

import (
	"bytes"
	"unicode/utf16"
	"unicode/utf8"
)

var (
	bomUTF8    = []byte{0xef, 0xbb, 0xbf}
	bomUTF16LE = []byte{0xff, 0xfe}
	bomUTF16BE = []byte{0xfe, 0xff}
)

// Decode returns b as UTF-8 without a byte order mark: a UTF-8 BOM is
// dropped and UTF-16 text with a BOM (either byte order) is converted.
// Anything else is returned unchanged.
func Decode(b []byte) []byte {
	switch {
	case bytes.HasPrefix(b, bomUTF8):
		return b[len(bomUTF8):]
	case bytes.HasPrefix(b, bomUTF16LE):
		return fromUTF16(b[2:], false)
	case bytes.HasPrefix(b, bomUTF16BE):
		return fromUTF16(b[2:], true)
	}
	return b
}

func fromUTF16(b []byte, bigEndian bool) []byte {
	u := make([]uint16, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		if bigEndian {
			u = append(u, uint16(b[i])<<8|uint16(b[i+1]))
		} else {
			u = append(u, uint16(b[i+1])<<8|uint16(b[i]))
		}
	}
	out := make([]byte, 0, len(u))
	for _, r := range utf16.Decode(u) {
		out = utf8.AppendRune(out, r)
	}
	return out
}
