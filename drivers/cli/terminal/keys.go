package terminal

import (
	"fmt"
	"strings"
)

const (
	MaxKeys    = 256
	pasteStart = "\x1b[200~"
	pasteEnd   = "\x1b[201~"
)

var plainKeys = map[string]string{
	"Enter":     "\r",
	"Tab":       "\t",
	"Shift+Tab": "\x1b[Z",
	"Backspace": "\x7f",
	"Esc":       "\x1b",
	"Space":     " ",
	"Insert":    "\x1b[2~",
	"Delete":    "\x1b[3~",
	"PageUp":    "\x1b[5~",
	"PageDown":  "\x1b[6~",
	"F1":        "\x1bOP",
	"F2":        "\x1bOQ",
	"F3":        "\x1bOR",
	"F4":        "\x1bOS",
	"F5":        "\x1b[15~",
	"F6":        "\x1b[17~",
	"F7":        "\x1b[18~",
	"F8":        "\x1b[19~",
	"F9":        "\x1b[20~",
	"F10":       "\x1b[21~",
	"F11":       "\x1b[23~",
	"F12":       "\x1b[24~",
}

var cursorKeys = map[string]byte{"Up": 'A', "Down": 'B', "Right": 'C', "Left": 'D', "Home": 'H', "End": 'F'}

func KeyCheck(name string) error {
	_, err := encodeKey(name, false)
	return err
}

func KeyNames() string {
	return "Enter, Tab, Shift+Tab, Backspace, Esc, Space, Up, Down, Left, Right, Home, End, Insert, Delete, PageUp, PageDown, F1 to F12, Ctrl+A to Ctrl+Z, and Alt+ followed by one printable ASCII character"
}

func encodeKey(name string, app bool) (string, error) {
	if s, ok := plainKeys[name]; ok {
		return s, nil
	}
	if c, ok := cursorKeys[name]; ok {
		if app {
			return "\x1bO" + string(c), nil
		}
		return "\x1b[" + string(c), nil
	}
	if rest, ok := strings.CutPrefix(name, "Ctrl+"); ok && len(rest) == 1 && rest[0] >= 'A' && rest[0] <= 'Z' {
		return string(rest[0] - 'A' + 1), nil
	}
	if rest, ok := strings.CutPrefix(name, "Alt+"); ok && len(rest) == 1 && rest[0] >= 0x21 && rest[0] <= 0x7e {
		return "\x1b" + rest, nil
	}
	return "", fmt.Errorf("unknown key %q; the keys are %s", name, KeyNames())
}

func (s *Screen) Keys(names []string) ([]byte, error) {
	var out []byte
	for _, name := range names {
		k, err := encodeKey(name, s.modes.ApplicationCursorKeys)
		if err != nil {
			return nil, err
		}
		out = append(out, k...)
	}
	return out, nil
}

func (s *Screen) Paste(text string) []byte {
	if !s.modes.BracketedPaste {
		return []byte(text)
	}
	for strings.Contains(text, pasteEnd) {
		text = strings.ReplaceAll(text, pasteEnd, "")
	}
	return []byte(pasteStart + text + pasteEnd)
}
