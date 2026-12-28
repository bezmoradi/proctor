package runlog

import (
	"bytes"
	"encoding/json"
	"errors"
)

var errOpenText = errors.New("a text in it has no end")

func cleanLine(line []byte, clean func(string) string) ([]byte, error) {
	out := make([]byte, 0, len(line))
	for i := 0; i < len(line); {
		switch c := line[i]; {
		case c == '"':
			n := textEnd(line[i:])
			if n < 0 {
				return nil, errOpenText
			}
			kept, err := cleanText(line[i:i+n], clean)
			if err != nil {
				return nil, err
			}
			out = append(out, kept...)
			i += n
		case c == '-' || c >= '0' && c <= '9':
			n := numberEnd(line[i:])
			out = append(out, cleanNumber(line[i:i+n], clean)...)
			i += n
		default:
			out = append(out, c)
			i++
		}
	}
	return out, nil
}

func textEnd(text []byte) int {
	for i := 1; i < len(text); i++ {
		switch text[i] {
		case '\\':
			i++
		case '"':
			return i + 1
		}
	}
	return -1
}

func numberEnd(text []byte) int {
	n := bytes.IndexFunc(text, func(c rune) bool {
		return (c < '0' || c > '9') && c != '-' && c != '+' && c != '.' && c != 'e' && c != 'E'
	})
	if n < 0 {
		return len(text)
	}
	return n
}

func cleanText(quoted []byte, clean func(string) string) ([]byte, error) {
	if bytes.IndexByte(quoted, '\\') < 0 {
		text := string(quoted[1 : len(quoted)-1])
		if kept := clean(text); kept != text {
			return quote(kept), nil
		}
		return quoted, nil
	}
	var text string
	if err := json.Unmarshal(quoted, &text); err != nil {
		return nil, err
	}
	return quote(clean(text)), nil
}

func cleanNumber(number []byte, clean func(string) string) []byte {
	text := string(number)
	if kept := clean(text); kept != text {
		return quote(kept)
	}
	return number
}
