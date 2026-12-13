package terminal

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	maxParams = 32
	maxParam  = 65535
	stringCap = 4096
)

const (
	stateGround = iota
	stateEscape
	stateEscapeInter
	stateCSI
	stateOSC
	stateString
)

type parser struct {
	state   int
	utf8    []byte
	private byte
	inter   []byte
	params  []int
	colons  []bool
	colon   bool
	cur     int
	has     bool
	buf     []byte
	inEsc   bool
}

func (s *Screen) Write(b []byte) {
	for _, c := range b {
		s.feed(c)
	}
}

func (s *Screen) feed(c byte) {
	p := &s.p
	if p.state == stateOSC || p.state == stateString {
		s.stringByte(c)
		return
	}
	if c >= 0x80 || len(p.utf8) > 0 {
		if p.state != stateGround {
			p.state = stateGround
		}
		s.utf8Byte(c)
		return
	}
	switch {
	case c == 0x1b:
		s.enter(stateEscape)
		return
	case c == 0x18 || c == 0x1a:
		p.state = stateGround
		return
	case c < 0x20:
		s.control(c)
		return
	case c == 0x7f:
		return
	}
	switch p.state {
	case stateGround:
		s.print(rune(c))
	case stateEscape:
		s.escape(c)
	case stateEscapeInter:
		s.escapeInter(c)
	case stateCSI:
		s.csiByte(c)
	}
}

func (s *Screen) enter(state int) {
	p := &s.p
	p.state = state
	p.private, p.inter, p.params, p.colons, p.colon, p.cur, p.has, p.buf, p.inEsc = 0, p.inter[:0], p.params[:0], p.colons[:0], false, 0, false, p.buf[:0], false
}

func (s *Screen) utf8Byte(c byte) {
	p := &s.p
	if len(p.utf8) > 0 && !utf8.RuneStart(c) {
		p.utf8 = append(p.utf8, c)
	} else {
		if len(p.utf8) > 0 {
			s.print(utf8.RuneError)
			p.utf8 = p.utf8[:0]
		}
		if c < 0x80 {
			s.feed(c)
			return
		}
		p.utf8 = append(p.utf8, c)
	}
	if utf8.FullRune(p.utf8) {
		r, _ := utf8.DecodeRune(p.utf8)
		p.utf8 = p.utf8[:0]
		s.print(r)
	}
}

func (s *Screen) control(c byte) {
	switch c {
	case 0x07:
		s.bells++
	case 0x08:
		s.backspace()
	case 0x09:
		s.tab(1)
	case 0x0a, 0x0b, 0x0c:
		s.index()
		s.cur.wrap = false
	case 0x0d:
		s.carriageReturn()
	case 0x0e:
		s.shifted = true
	case 0x0f:
		s.shifted = false
	}
}

func (s *Screen) escape(c byte) {
	p := &s.p
	switch c {
	case '[':
		s.enter(stateCSI)
		return
	case ']':
		s.enter(stateOSC)
		return
	case 'P', 'X', '^', '_':
		s.enter(stateString)
		return
	case '(', ')', '*', '+', '#', ' ', '%':
		p.inter = append(p.inter[:0], c)
		p.state = stateEscapeInter
		return
	}
	p.state = stateGround
	switch c {
	case '7':
		s.save()
	case '8':
		s.restore()
	case 'D':
		s.index()
	case 'E':
		s.carriageReturn()
		s.index()
	case 'M':
		s.reverseIndex()
	case 'H':
		s.tabs[s.cur.col] = true
	case 'c':
		s.reset()
	}
}

func (s *Screen) escapeInter(c byte) {
	p := &s.p
	p.state = stateGround
	switch p.inter[0] {
	case '(', ')':
		s.graphics[boolIndex(p.inter[0] == ')')] = c == '0'
	case '#':
		if c == '8' {
			for r := range s.rows {
				for i := range s.cols {
					s.grid()[r][i] = cell{text: "E"}
				}
			}
		}
	}
}

func (s *Screen) csiByte(c byte) {
	p := &s.p
	switch {
	case c >= '0' && c <= '9':
		p.cur = min(p.cur*10+int(c-'0'), maxParam)
		p.has = true
	case c == ';' || c == ':':
		s.endParam()
		p.colon = c == ':'
	case c >= '<' && c <= '?':
		if len(p.params) == 0 && !p.has && p.private == 0 {
			p.private = c
		}
	case c >= 0x20 && c <= 0x2f:
		if len(p.inter) < 2 {
			p.inter = append(p.inter, c)
		}
	case c >= 0x40 && c <= 0x7e:
		s.endParam()
		p.state = stateGround
		s.dispatch(c)
	}
}

func (s *Screen) endParam() {
	p := &s.p
	if len(p.params) < maxParams {
		v := -1
		if p.has {
			v = p.cur
		}
		p.params = append(p.params, v)
		p.colons = append(p.colons, p.colon)
	}
	p.cur, p.has, p.colon = 0, false, false
}

func (s *Screen) param(i, def int) int {
	if i < len(s.p.params) && s.p.params[i] > 0 {
		return s.p.params[i]
	}
	if i < len(s.p.params) && s.p.params[i] == 0 && def == 0 {
		return 0
	}
	return def
}

func (s *Screen) dispatch(final byte) {
	p := &s.p
	inter := string(p.inter)
	if p.private != 0 && s.keyboardModes(p.private, inter, final) {
		return
	}
	switch p.private {
	case '?':
		switch {
		case inter == "" && (final == 'h' || final == 'l'):
			for i := range p.params {
				s.privateMode(s.param(i, 0), final == 'h')
			}
		case inter == "$" && final == 'p':
			s.reportMode(s.param(0, 0))
		case inter == "" && final == 'n' && s.param(0, 0) == 6:
			row, col := s.cursorReport()
			s.reply("\x1b[?%d;%dR", row, col)
		}
		return
	case '>':
		if inter == "" && final == 'c' {
			s.reply("\x1b[>1;10;0c")
		}
		return
	case 0:
	default:
		return
	}
	switch inter {
	case "":
	case " ", "!":
		if inter == "!" && final == 'p' {
			s.softReset()
		}
		return
	default:
		return
	}
	n := s.param(0, 1)
	switch final {
	case '@':
		s.insertCells(n)
	case 'A':
		s.moveRows(-n)
	case 'B', 'e':
		s.moveRows(n)
	case 'C', 'a':
		s.moveCols(n)
	case 'D':
		s.moveCols(-n)
	case 'E':
		s.moveRows(n)
		s.cur.col = 0
	case 'F':
		s.moveRows(-n)
		s.cur.col = 0
	case 'G', '`':
		s.cur.col, s.cur.wrap = clamp(n-1, 0, s.cols-1), false
	case 'H', 'f':
		s.moveTo(s.param(0, 1)-1, s.param(1, 1)-1)
	case 'I':
		s.tab(n)
	case 'J':
		s.eraseDisplay(s.param(0, 0))
	case 'K':
		s.eraseLine(s.param(0, 0))
	case 'L':
		s.insertLines(n)
	case 'M':
		s.deleteLines(n)
	case 'P':
		s.deleteCells(n)
	case 'S':
		s.scrollUp(n)
	case 'T':
		s.scrollDown(n)
	case 'X':
		s.eraseCells(s.cur.row, s.cur.col, s.cur.col+n)
	case 'Z':
		s.backTab(n)
	case 'b':
		for range min(n, s.cols*s.rows) {
			if s.last == "" {
				break
			}
			for _, r := range s.last {
				s.print(r)
			}
		}
	case 'c':
		if s.param(0, 0) == 0 {
			s.reply("\x1b[?62;22c")
		}
	case 'd':
		row := n - 1
		if s.origin {
			row += s.top
		}
		s.cur.row, s.cur.wrap = clamp(row, 0, s.rows-1), false
	case 'g':
		switch s.param(0, 0) {
		case 0:
			s.tabs[s.cur.col] = false
		case 3:
			s.tabs = make([]bool, s.cols)
		}
	case 'm':
		s.selectGraphics()
	case 'h', 'l':
		for i := range p.params {
			if s.param(i, 0) == 4 {
				s.insert = final == 'h'
			}
		}
	case 'n':
		switch s.param(0, 0) {
		case 5:
			s.reply("\x1b[0n")
		case 6:
			row, col := s.cursorReport()
			s.reply("\x1b[%d;%dR", row, col)
		}
	case 'r':
		s.setRegion(s.param(0, 1), s.param(1, s.rows))
	case 's':
		s.save()
	case 't':
		if s.param(0, 0) == 18 {
			s.reply("\x1b[8;%d;%dt", s.rows, s.cols)
		}
	case 'u':
		s.restore()
	}
}

func (s *Screen) cursorReport() (int, int) {
	row := s.cur.row + 1
	if s.origin {
		row -= s.top
	}
	return row, s.cur.col + 1
}

func (s *Screen) softReset() {
	s.visible, s.insert, s.origin, s.autowrap = true, false, false, true
	s.modes.ApplicationCursorKeys = false
	s.top, s.bottom = 0, s.rows-1
	s.graphics, s.shifted = [2]bool{}, false
	s.savedMain, s.savedAlt = saved{}, saved{}
	s.pen = style{}
}

func (s *Screen) privateMode(mode int, on bool) {
	switch mode {
	case 1:
		s.modes.ApplicationCursorKeys = on
	case 6:
		s.origin = on
		s.moveTo(0, 0)
	case 7:
		s.autowrap = on
		if !on {
			s.cur.wrap = false
		}
	case 25:
		s.visible = on
	case 47:
		s.useAlt(on, false, false)
	case 1047:
		if on {
			s.useAlt(true, true, false)
		} else {
			s.useAlt(false, false, false)
		}
	case 1048:
		if on {
			s.save()
		} else {
			s.restore()
		}
	case 1049:
		s.useAlt(on, true, true)
	case 9, 1000, 1001, 1002, 1003:
		if on {
			s.mouse[mode] = true
		} else {
			delete(s.mouse, mode)
		}
	case 1004:
		s.modes.FocusReporting = on
	case 2004:
		s.modes.BracketedPaste = on
	case 2026:
		s.modes.SynchronizedOutput = on
	}
}

func (s *Screen) reportMode(mode int) {
	state := 0
	set := func(on bool) {
		state = 2
		if on {
			state = 1
		}
	}
	switch mode {
	case 1:
		set(s.modes.ApplicationCursorKeys)
	case 6:
		set(s.origin)
	case 7:
		set(s.autowrap)
	case 25:
		set(s.visible)
	case 47, 1047, 1049:
		set(s.onAlt)
	case 9, 1000, 1001, 1002, 1003:
		set(s.mouse[mode])
	case 1004:
		set(s.modes.FocusReporting)
	case 2004:
		set(s.modes.BracketedPaste)
	case 2026:
		set(s.modes.SynchronizedOutput)
	}
	s.reply("\x1b[?%d;%d$y", mode, state)
}

func (s *Screen) stringByte(c byte) {
	p := &s.p
	if p.inEsc {
		p.inEsc = false
		if c == '\\' {
			s.endString(false)
			return
		}
		s.endString(false)
		s.feed(0x1b)
		s.feed(c)
		return
	}
	switch c {
	case 0x1b:
		p.inEsc = true
	case 0x07:
		s.endString(true)
	case 0x18, 0x1a:
		p.state = stateGround
	default:
		if len(p.buf) < stringCap {
			p.buf = append(p.buf, c)
		}
	}
}

func (s *Screen) endString(bell bool) {
	p := &s.p
	osc := p.state == stateOSC
	p.state = stateGround
	if !osc {
		return
	}
	cmd, arg, _ := strings.Cut(string(p.buf), ";")
	end := "\x1b\\"
	if bell {
		end = "\x07"
	}
	switch cmd {
	case "0", "2":
		s.title = cleanTitle([]byte(arg))
	case "11":
		if arg == "?" && s.background != "" {
			s.reply("\x1b]11;%s%s", xrgb(s.background), end)
		}
	}
}

func xrgb(hex string) string {
	part := func(i int) string {
		v, _ := strconv.ParseUint(hex[i:i+2], 16, 8)
		return strconv.FormatUint(v*0x101, 16)
	}
	return "rgb:" + pad4(part(1)) + "/" + pad4(part(3)) + "/" + pad4(part(5))
}

func pad4(s string) string {
	return strings.Repeat("0", 4-len(s)) + s
}
