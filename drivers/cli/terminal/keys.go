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

type key struct {
	name             string
	base             string
	char             byte
	ctrl, alt, shift bool
}

func (k key) modifier() int {
	m := 1
	if k.shift {
		m++
	}
	if k.alt {
		m += 2
	}
	if k.ctrl {
		m += 4
	}
	return m
}

func KeyCheck(name string) error {
	_, err := parseKey(name)
	return err
}

func KeyNames() string {
	return "Enter, Tab, Shift+Tab, Backspace, Esc, Space, Up, Down, Left, Right, Home, End, Insert, Delete, PageUp, PageDown, F1 to F12, Ctrl+A to Ctrl+Z, Ctrl+Space (NUL), Alt+ followed by one printable ASCII character, and Enter, Up, Down, Left, Right, Home and End after one or more of Ctrl+, Alt+ and Shift+, in that order, such as Shift+Enter or Ctrl+Shift+Left"
}

func parseKey(name string) (key, error) {
	k := key{name: name}
	if _, ok := plainKeys[name]; ok {
		k.base = name
		return k, nil
	}
	if _, ok := cursorKeys[name]; ok {
		k.base = name
		return k, nil
	}
	rest := name
	rest, k.ctrl = strings.CutPrefix(rest, "Ctrl+")
	rest, k.alt = strings.CutPrefix(rest, "Alt+")
	rest, k.shift = strings.CutPrefix(rest, "Shift+")
	_, cursor := cursorKeys[rest]
	switch {
	case !k.ctrl && !k.alt && !k.shift:
	case rest == "Enter" || cursor:
		k.base = rest
		return k, nil
	case rest == "Space" && k.ctrl && !k.alt && !k.shift:
		k.base = rest
		return k, nil
	case len(rest) == 1 && k.ctrl && !k.alt && !k.shift && rest[0] >= 'A' && rest[0] <= 'Z':
		k.char = rest[0]
		return k, nil
	case len(rest) == 1 && k.alt && !k.ctrl && !k.shift && rest[0] >= 0x21 && rest[0] <= 0x7e:
		k.char = rest[0]
		return k, nil
	}
	return key{}, fmt.Errorf("unknown key %q; the keys are %s", name, KeyNames())
}

func (s *Screen) encode(k key) (string, error) {
	kitty := s.kittyFlags()&kittyDisambiguate != 0
	other := s.kb.otherKeys >= otherKeysAll
	m := k.modifier()
	if c, ok := cursorKeys[k.base]; ok {
		switch {
		case m > 1:
			return fmt.Sprintf("\x1b[1;%d%c", m, c), nil
		case s.modes.ApplicationCursorKeys:
			return "\x1bO" + string(c), nil
		}
		return "\x1b[" + string(c), nil
	}
	switch {
	case k.base == "Esc" && kitty:
		return "\x1b[27u", nil
	case k.base == "Enter" && m > 1:
		switch {
		case kitty:
			return fmt.Sprintf("\x1b[13;%du", m), nil
		case other:
			return fmt.Sprintf("\x1b[27;%d;13~", m), nil
		case k.alt:
			return "\x1b\r", nil
		}
		return "\r", nil
	case k.base == "Space" && k.ctrl:
		switch {
		case kitty:
			return "\x1b[32;5u", nil
		case other:
			return "\x1b[27;5;32~", nil
		}
		return "\x00", nil
	case k.base != "":
		return plainKeys[k.base], nil
	case k.ctrl:
		lower := k.char - 'A' + 'a'
		switch {
		case kitty:
			return fmt.Sprintf("\x1b[%d;5u", lower), nil
		case other:
			return fmt.Sprintf("\x1b[27;5;%d~", lower), nil
		}
		return string(k.char - 'A' + 1), nil
	}
	upper := k.char >= 'A' && k.char <= 'Z'
	switch {
	case kitty && upper:
		return fmt.Sprintf("\x1b[%d;4u", k.char-'A'+'a'), nil
	case kitty && (k.char >= 'a' && k.char <= 'z' || k.char >= '0' && k.char <= '9'):
		return fmt.Sprintf("\x1b[%d;3u", k.char), nil
	case kitty:
		return "", fmt.Errorf("%s: with the kitty keyboard protocol on, a terminal sends a key by its place on the keyboard, which depends on the layout, so the driver sends Alt only with a letter or a digit then", k.name)
	case other && upper:
		return fmt.Sprintf("\x1b[27;4;%d~", k.char), nil
	case other:
		return fmt.Sprintf("\x1b[27;3;%d~", k.char), nil
	}
	return "\x1b" + string(k.char), nil
}

func (s *Screen) Keys(names []string) ([]byte, error) {
	if len(names) == 0 {
		return nil, nil
	}
	if err := s.TextAllowed(); err != nil {
		return nil, err
	}
	var out []byte
	for _, name := range names {
		k, err := parseKey(name)
		if err != nil {
			return nil, err
		}
		b, err := s.encode(k)
		if err != nil {
			return nil, err
		}
		out = append(out, b...)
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
