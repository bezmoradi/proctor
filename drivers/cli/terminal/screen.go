package terminal

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/width"
)

const (
	MinCols         = 2
	MaxCols         = 500
	MinRows         = 2
	MaxRows         = 200
	DefaultCols     = 80
	DefaultRows     = 24
	ScrollbackLimit = 1000
	titleLimit      = 1024
	marksLimit      = 16
	tabWidth        = 8
)

type cell struct {
	text string
	wide bool
	cont bool
	st   style
}

type grid [][]cell

func newGrid(cols, rows int) grid {
	g := make(grid, rows)
	for i := range g {
		g[i] = make([]cell, cols)
	}
	return g
}

type cursor struct {
	row, col int
	wrap     bool
}

type saved struct {
	cur      cursor
	pen      style
	graphics [2]bool
	shifted  bool
	origin   bool
}

type Modes struct {
	ApplicationCursorKeys bool
	BracketedPaste        bool
	FocusReporting        bool
	MouseTracking         bool
	SynchronizedOutput    bool
}

type Screen struct {
	cols, rows int
	main, alt  grid
	onAlt      bool
	cur        cursor
	savedMain  saved
	savedAlt   saved
	top        int
	bottom     int
	tabs       []bool

	modes    Modes
	kb       keyboard
	mouse    map[int]bool
	autowrap bool
	visible  bool
	insert   bool
	origin   bool

	graphics [2]bool
	shifted  bool
	last     string
	pen      style

	title      string
	bells      int
	scrollback []string
	dropped    int

	background string
	replies    []byte

	p parser
}

func New(cols, rows int, background string) *Screen {
	s := &Screen{cols: cols, rows: rows, background: background}
	s.reset()
	return s
}

func (s *Screen) reset() {
	s.main, s.alt = newGrid(s.cols, s.rows), newGrid(s.cols, s.rows)
	s.onAlt = false
	s.cur = cursor{}
	s.savedMain, s.savedAlt = saved{}, saved{}
	s.top, s.bottom = 0, s.rows-1
	s.tabs = defaultTabs(s.cols)
	s.modes = Modes{}
	s.kb = keyboard{}
	s.mouse = map[int]bool{}
	s.autowrap, s.visible, s.insert, s.origin = true, true, false, false
	s.graphics, s.shifted, s.last, s.pen = [2]bool{}, false, "", style{}
	s.title = ""
}

func defaultTabs(cols int) []bool {
	t := make([]bool, cols)
	for i := tabWidth; i < cols; i += tabWidth {
		t[i] = true
	}
	return t
}

func (s *Screen) Size() (int, int) { return s.cols, s.rows }

func (s *Screen) blank() cell {
	return cell{st: style{bg: s.pen.bg}}
}

func (s *Screen) blankRow() []cell {
	row := make([]cell, s.cols)
	b := s.blank()
	for i := range row {
		row[i] = b
	}
	return row
}

func (s *Screen) grid() grid {
	if s.onAlt {
		return s.alt
	}
	return s.main
}

func (s *Screen) Replies() []byte {
	r := s.replies
	s.replies = nil
	return r
}

func (s *Screen) reply(format string, args ...any) {
	s.replies = append(s.replies, fmt.Sprintf(format, args...)...)
}

func runeWidth(r rune) int {
	switch {
	case r == 0x200d, r >= 0xfe00 && r <= 0xfe0f, r >= 0xe0100 && r <= 0xe01ef:
		return 0
	case unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf):
		return 0
	}
	switch width.LookupRune(r).Kind() {
	case width.EastAsianWide, width.EastAsianFullwidth:
		return 2
	}
	return 1
}

var decGraphics = map[rune]rune{
	'`': '◆', 'a': '▒', 'f': '°', 'g': '±', 'j': '┘', 'k': '┐', 'l': '┌', 'm': '└', 'n': '┼',
	'o': '⎺', 'p': '⎻', 'q': '─', 'r': '⎼', 's': '⎽', 't': '├', 'u': '┤', 'v': '┴', 'w': '┬',
	'x': '│', 'y': '≤', 'z': '≥', '{': 'π', '|': '≠', '}': '£', '~': '·',
}

func (s *Screen) print(r rune) {
	if s.graphics[boolIndex(s.shifted)] {
		if g, ok := decGraphics[r]; ok {
			r = g
		}
	}
	w := runeWidth(r)
	g := s.grid()
	if w == 0 {
		row, col := s.cur.row, s.cur.col-1
		if s.cur.wrap {
			col = s.cur.col
		}
		if col >= 0 && g[row][col].cont && col > 0 {
			col--
		}
		if col >= 0 && g[row][col].text != "" && utf8.RuneCountInString(g[row][col].text) <= marksLimit {
			g[row][col].text += string(r)
			s.last = g[row][col].text
		}
		return
	}
	if s.cur.wrap && s.autowrap {
		s.cur.col = 0
		s.index()
	}
	s.cur.wrap = false
	if w == 2 && s.cur.col == s.cols-1 {
		if s.autowrap {
			g[s.cur.row][s.cur.col] = s.blank()
			s.fixWide(s.cur.row)
			s.cur.col = 0
			s.index()
		} else {
			s.cur.col = s.cols - 2
		}
	}
	row := g[s.cur.row]
	if s.insert {
		copy(row[s.cur.col+w:], row[s.cur.col:])
	}
	row[s.cur.col] = cell{text: string(r), wide: w == 2, st: s.pen}
	if w == 2 {
		row[s.cur.col+1] = cell{cont: true, st: s.pen}
	}
	if s.insert {
		s.fixWide(s.cur.row)
	} else {
		s.fixWideSpan(s.cur.row, s.cur.col, s.cur.col+w)
	}
	s.last = string(r)
	if s.cur.col+w >= s.cols {
		s.cur.col = s.cols - 1
		s.cur.wrap = s.autowrap
		return
	}
	s.cur.col += w
}

func boolIndex(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (s *Screen) fixWide(r int) {
	s.fixWideSpan(r, 0, s.cols)
}

func (s *Screen) fixWideSpan(r, from, to int) {
	row := s.grid()[r]
	for i := max(from-1, 0); i <= min(to, len(row)-1); i++ {
		switch {
		case row[i].cont && (i == 0 || !row[i-1].wide):
			row[i] = cell{}
		case row[i].wide && (i+1 >= len(row) || !row[i+1].cont):
			row[i] = cell{}
		}
	}
}

func (s *Screen) index() {
	switch {
	case s.cur.row == s.bottom:
		s.scrollUp(1)
	case s.cur.row < s.rows-1:
		s.cur.row++
	}
}

func (s *Screen) reverseIndex() {
	switch {
	case s.cur.row == s.top:
		s.scrollDown(1)
	case s.cur.row > 0:
		s.cur.row--
	}
}

func (s *Screen) scrollUp(n int) {
	g := s.grid()
	n = min(n, s.bottom-s.top+1)
	if s.top == 0 && !s.onAlt {
		for i := range n {
			s.keep(lineText(g[i]))
		}
	}
	copy(g[s.top:], g[s.top+n:s.bottom+1])
	for i := s.bottom - n + 1; i <= s.bottom; i++ {
		g[i] = s.blankRow()
	}
}

func (s *Screen) scrollDown(n int) {
	g := s.grid()
	n = min(n, s.bottom-s.top+1)
	copy(g[s.top+n:s.bottom+1], g[s.top:s.bottom+1-n])
	for i := s.top; i < s.top+n; i++ {
		g[i] = s.blankRow()
	}
}

func (s *Screen) keep(line string) {
	s.scrollback = append(s.scrollback, line)
	if over := len(s.scrollback) - ScrollbackLimit; over > 0 {
		s.scrollback = append([]string(nil), s.scrollback[over:]...)
		s.dropped += over
	}
}

func lineText(row []cell) string {
	var b strings.Builder
	for _, c := range row {
		switch {
		case c.cont:
		case c.text == "":
			b.WriteByte(' ')
		default:
			b.WriteString(c.text)
		}
	}
	return strings.TrimRight(b.String(), " ")
}

func (s *Screen) carriageReturn() {
	s.cur.col, s.cur.wrap = 0, false
}

func (s *Screen) backspace() {
	if s.cur.wrap {
		s.cur.wrap = false
		return
	}
	if s.cur.col > 0 {
		s.cur.col--
	}
}

func (s *Screen) tab(n int) {
	s.cur.wrap = false
	for ; n > 0 && s.cur.col < s.cols-1; n-- {
		s.cur.col++
		for s.cur.col < s.cols-1 && !s.tabs[s.cur.col] {
			s.cur.col++
		}
	}
}

func (s *Screen) backTab(n int) {
	s.cur.wrap = false
	for ; n > 0 && s.cur.col > 0; n-- {
		s.cur.col--
		for s.cur.col > 0 && !s.tabs[s.cur.col] {
			s.cur.col--
		}
	}
}

func (s *Screen) moveTo(row, col int) {
	lo, hi := 0, s.rows-1
	if s.origin {
		lo, hi = s.top, s.bottom
		row += s.top
	}
	s.cur = cursor{row: clamp(row, lo, hi), col: clamp(col, 0, s.cols-1)}
}

func (s *Screen) moveRows(n int) {
	lo, hi := 0, s.rows-1
	if s.cur.row >= s.top && s.cur.row <= s.bottom {
		lo, hi = s.top, s.bottom
	}
	s.cur.row, s.cur.wrap = clamp(s.cur.row+n, lo, hi), false
}

func (s *Screen) moveCols(n int) {
	s.cur.col, s.cur.wrap = clamp(s.cur.col+n, 0, s.cols-1), false
}

func clamp(v, lo, hi int) int {
	return max(lo, min(v, hi))
}

func (s *Screen) eraseCells(row, from, to int) {
	r := s.grid()[row]
	b := s.blank()
	for i := max(from, 0); i < min(to, s.cols); i++ {
		r[i] = b
	}
	s.fixWide(row)
}

func (s *Screen) eraseDisplay(mode int) {
	switch mode {
	case 0:
		s.eraseCells(s.cur.row, s.cur.col, s.cols)
		for r := s.cur.row + 1; r < s.rows; r++ {
			s.eraseCells(r, 0, s.cols)
		}
	case 1:
		s.eraseCells(s.cur.row, 0, s.cur.col+1)
		for r := range s.cur.row {
			s.eraseCells(r, 0, s.cols)
		}
	case 2:
		for r := range s.rows {
			s.eraseCells(r, 0, s.cols)
		}
	case 3:
		s.scrollback, s.dropped = nil, 0
	}
}

func (s *Screen) eraseLine(mode int) {
	switch mode {
	case 0:
		s.eraseCells(s.cur.row, s.cur.col, s.cols)
	case 1:
		s.eraseCells(s.cur.row, 0, s.cur.col+1)
	case 2:
		s.eraseCells(s.cur.row, 0, s.cols)
	}
}

func (s *Screen) insertCells(n int) {
	r := s.grid()[s.cur.row]
	n = min(n, s.cols-s.cur.col)
	copy(r[s.cur.col+n:], r[s.cur.col:])
	for i := s.cur.col; i < s.cur.col+n; i++ {
		r[i] = s.blank()
	}
	s.fixWide(s.cur.row)
	s.cur.wrap = false
}

func (s *Screen) deleteCells(n int) {
	r := s.grid()[s.cur.row]
	n = min(n, s.cols-s.cur.col)
	copy(r[s.cur.col:], r[s.cur.col+n:])
	for i := s.cols - n; i < s.cols; i++ {
		r[i] = s.blank()
	}
	s.fixWide(s.cur.row)
	s.cur.wrap = false
}

func (s *Screen) insertLines(n int) {
	if s.cur.row < s.top || s.cur.row > s.bottom {
		return
	}
	top := s.top
	s.top = s.cur.row
	s.scrollDown(n)
	s.top = top
	s.cur.col, s.cur.wrap = 0, false
}

func (s *Screen) deleteLines(n int) {
	if s.cur.row < s.top || s.cur.row > s.bottom {
		return
	}
	top := s.top
	s.top = s.cur.row
	g := s.grid()
	n = min(n, s.bottom-s.top+1)
	copy(g[s.top:], g[s.top+n:s.bottom+1])
	for i := s.bottom - n + 1; i <= s.bottom; i++ {
		g[i] = s.blankRow()
	}
	s.top = top
	s.cur.col, s.cur.wrap = 0, false
}

func (s *Screen) setRegion(top, bottom int) {
	if bottom <= 0 || bottom > s.rows {
		bottom = s.rows
	}
	if top < 1 {
		top = 1
	}
	if top >= bottom {
		return
	}
	s.top, s.bottom = top-1, bottom-1
	s.moveTo(0, 0)
}

func (s *Screen) save() {
	sv := saved{cur: s.cur, pen: s.pen, graphics: s.graphics, shifted: s.shifted, origin: s.origin}
	if s.onAlt {
		s.savedAlt = sv
	} else {
		s.savedMain = sv
	}
}

func (s *Screen) restore() {
	sv := s.savedMain
	if s.onAlt {
		sv = s.savedAlt
	}
	s.cur, s.pen, s.graphics, s.shifted, s.origin = sv.cur, sv.pen, sv.graphics, sv.shifted, sv.origin
	s.cur.row, s.cur.col = clamp(s.cur.row, 0, s.rows-1), clamp(s.cur.col, 0, s.cols-1)
}

func (s *Screen) useAlt(on, clear, keepCursor bool) {
	if on == s.onAlt {
		return
	}
	if on {
		if keepCursor {
			s.save()
		}
		s.onAlt = true
		s.kb.kitty[1] = nil
		if clear {
			s.alt = make(grid, s.rows)
			for i := range s.alt {
				s.alt[i] = s.blankRow()
			}
		}
		return
	}
	s.onAlt = false
	if keepCursor {
		s.restore()
	}
}

func (s *Screen) Resize(cols, rows int) {
	if s.cur.row >= rows && !s.onAlt {
		s.scrollUpAll(s.cur.row - rows + 1)
	}
	resize := func(g grid, pushed int) grid {
		out := newGrid(cols, rows)
		for r := range min(rows, len(g)-pushed) {
			copy(out[r], g[r+pushed])
		}
		return out
	}
	pushedAlt := 0
	if s.onAlt && s.cur.row >= rows {
		pushedAlt = s.cur.row - rows + 1
	}
	s.main = resize(s.main, 0)
	s.alt = resize(s.alt, pushedAlt)
	s.cols, s.rows = cols, rows
	for _, g := range []grid{s.main, s.alt} {
		for r := range g {
			row := g[r]
			for i := range row {
				if row[i].wide && (i+1 >= len(row) || !row[i+1].cont) {
					row[i] = cell{}
				}
			}
		}
	}
	s.top, s.bottom = 0, rows-1
	tabs := defaultTabs(cols)
	copy(tabs, s.tabs)
	s.tabs = tabs
	s.cur.row, s.cur.col, s.cur.wrap = clamp(s.cur.row, 0, rows-1), clamp(s.cur.col, 0, cols-1), false
	for _, sv := range []*saved{&s.savedMain, &s.savedAlt} {
		sv.cur.row, sv.cur.col = clamp(sv.cur.row, 0, rows-1), clamp(sv.cur.col, 0, cols-1)
	}
}

func (s *Screen) scrollUpAll(n int) {
	for i := range n {
		s.keep(lineText(s.main[i]))
	}
	copy(s.main, s.main[n:])
	for i := len(s.main) - n; i < len(s.main); i++ {
		s.main[i] = make([]cell, s.cols)
	}
	s.cur.row -= n
	s.savedMain.cur.row = max(s.savedMain.cur.row-n, 0)
}

type Snapshot struct {
	Cols, Rows        int
	Lines             []string
	CursorRow         int
	CursorCol         int
	CursorVisible     bool
	AltScreen         bool
	Title             string
	Modes             Modes
	Bells             int
	Scrollback        []string
	ScrollbackDropped int
	Spans             []Span
}

func (s *Screen) Snapshot() Snapshot {
	g := s.grid()
	lines := make([]string, len(g))
	var spans []Span
	for i, row := range g {
		lines[i] = lineText(row)
		spans = append(spans, rowSpans(i, row)...)
	}
	m := s.modes
	m.MouseTracking = len(s.mouse) > 0
	return Snapshot{
		Cols: s.cols, Rows: s.rows, Lines: lines,
		CursorRow: s.cur.row, CursorCol: s.cur.col, CursorVisible: s.visible,
		AltScreen: s.onAlt, Title: s.title, Modes: m, Bells: s.bells,
		Scrollback: append([]string(nil), s.scrollback...), ScrollbackDropped: s.dropped,
		Spans: spans,
	}
}

func (snap Snapshot) Text() string {
	return joinLines(snap.Lines)
}

func (s *Screen) Text() string {
	g := s.grid()
	lines := make([]string, len(g))
	for i, row := range g {
		lines[i] = lineText(row)
	}
	return joinLines(lines)
}

func joinLines(lines []string) string {
	end := len(lines)
	for end > 0 && lines[end-1] == "" {
		end--
	}
	return strings.Join(lines[:end], "\n")
}

func cleanTitle(b []byte) string {
	var out strings.Builder
	for len(b) > 0 && out.Len() < titleLimit {
		r, size := utf8.DecodeRune(b)
		b = b[size:]
		if unicode.IsControl(r) {
			continue
		}
		out.WriteRune(r)
	}
	return out.String()
}
