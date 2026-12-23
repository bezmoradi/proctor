package runner

import (
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

var shortEscapes = map[byte]string{'"': `"`, '\'': "'", '\\': `\`, '/': "/", 'b': "\b", 'f': "\f", 'n': "\n", 'r': "\r", 't': "\t"}

var hexEscapes = map[byte]int{'x': 2, 'u': 4, 'U': 8}

func eachUnescaped(t string, visit func(string)) {
	visit(t)
	for strings.Contains(t, `\`) {
		next := unescape(t)
		if next == t {
			return
		}
		t = next
		visit(t)
	}
}

func unescape(t string) string {
	var b strings.Builder
	b.Grow(len(t))
	for {
		i := strings.IndexByte(t, '\\')
		if i < 0 || i+1 == len(t) {
			b.WriteString(t)
			return b.String()
		}
		b.WriteString(t[:i])
		text, size := escapeAt(t[i:])
		b.WriteString(text)
		t = t[i+size:]
	}
}

func escapeAt(t string) (string, int) {
	if text, ok := shortEscapes[t[1]]; ok {
		return text, 2
	}
	r, size, ok := hexEscapeAt(t)
	if !ok {
		return t[:2], 2
	}
	if utf16.IsSurrogate(r) {
		low, lowSize, ok := hexEscapeAt(t[size:])
		if pair := utf16.DecodeRune(r, low); ok && pair != utf8.RuneError {
			return string(pair), size + lowSize
		}
		return t[:size], size
	}
	if t[1] == 'x' {
		return string([]byte{byte(r)}), size
	}
	return string(r), size
}

func hexEscapeAt(t string) (rune, int, bool) {
	if len(t) < 2 || t[0] != '\\' {
		return 0, 0, false
	}
	digits, ok := hexEscapes[t[1]]
	if !ok || len(t) < 2+digits {
		return 0, 0, false
	}
	n, err := strconv.ParseUint(t[2:2+digits], 16, 32)
	if err != nil || n > utf8.MaxRune {
		return 0, 0, false
	}
	return rune(n), 2 + digits, true
}
