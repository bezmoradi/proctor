package terminal

import "fmt"

const (
	kittyStackLimit   = 16
	kittyAllFlags     = 31
	kittyDisambiguate = 1
	kittyTextFlags    = 8 | 16
	otherKeysAll      = 2
)

type keyboard struct {
	kitty     [2][]int
	otherKeys int
}

func (s *Screen) kittyStack() *[]int {
	if s.onAlt {
		return &s.kb.kitty[1]
	}
	return &s.kb.kitty[0]
}

func (s *Screen) kittyFlags() int {
	st := *s.kittyStack()
	if len(st) == 0 {
		return 0
	}
	return st[len(st)-1]
}

func (s *Screen) pushKitty(flags int) {
	st := s.kittyStack()
	if len(*st) == kittyStackLimit {
		*st = (*st)[1:]
	}
	*st = append(*st, flags&kittyAllFlags)
}

func (s *Screen) popKitty(n int) {
	st := s.kittyStack()
	*st = (*st)[:len(*st)-min(n, len(*st))]
}

func (s *Screen) setKitty(flags, mode int) {
	flags &= kittyAllFlags
	cur := s.kittyFlags()
	switch mode {
	case 1:
		cur = flags
	case 2:
		cur |= flags
	case 3:
		cur &^= flags
	default:
		return
	}
	st := s.kittyStack()
	if len(*st) == 0 {
		*st = append(*st, cur)
		return
	}
	(*st)[len(*st)-1] = cur
}

func (s *Screen) keyboardModes(private byte, inter string, final byte) bool {
	if inter != "" {
		return false
	}
	switch {
	case private == '>' && final == 'u':
		s.pushKitty(s.param(0, 0))
	case private == '<' && final == 'u':
		s.popKitty(s.param(0, 1))
	case private == '=' && final == 'u':
		s.setKitty(s.param(0, 0), s.param(1, 1))
	case private == '?' && final == 'u':
		s.reply("\x1b[?%du", s.kittyFlags())
	case private == '>' && final == 'm' && s.param(0, -1) == 4:
		s.kb.otherKeys = s.param(1, 0)
	default:
		return false
	}
	return true
}

func (s *Screen) TextAllowed() error {
	switch f := s.kittyFlags(); {
	case f&kittyTextFlags != 0:
		return fmt.Errorf("the program turned on the kitty keyboard protocol's flags %d, which send typed text as escape codes too, and the driver types text and keys only as a terminal does without flags 8 and 16", f)
	case s.kb.otherKeys > otherKeysAll:
		return fmt.Errorf("the program turned on xterm's modifyOtherKeys level %d, which sends keys without modifiers as escape codes too, and the driver types text and keys only as a terminal does at levels 0 to 2", s.kb.otherKeys)
	}
	return nil
}
