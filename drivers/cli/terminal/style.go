package terminal

import "fmt"

type colorKind uint8

const (
	colorDefault colorKind = iota
	colorPalette
	colorRGB
)

type color struct {
	kind  colorKind
	value uint32
}

func (c color) fact() any {
	switch c.kind {
	case colorPalette:
		return int(c.value)
	case colorRGB:
		return fmt.Sprintf("#%06x", c.value)
	}
	return "default"
}

type style struct {
	fg, bg    color
	bold      bool
	italic    bool
	underline bool
	reverse   bool
}

func (st style) showsOnBlank() bool {
	return st.bg.kind != colorDefault || st.reverse || st.underline
}

type Span struct {
	Row, Col  int
	Text      string
	Fg, Bg    any
	Bold      bool
	Italic    bool
	Underline bool
	Reverse   bool
}

const (
	sgrExtendedPalette = 5
	sgrExtendedRGB     = 2
	paletteSize        = 256
	channelMax         = 255
	baseColors         = 8
	brightOffset       = 8
)

type sgrParam struct {
	value int
	sub   []int
}

func (s *Screen) sgrParams() []sgrParam {
	var out []sgrParam
	for i, v := range s.p.params {
		if i > 0 && s.p.colons[i] && len(out) > 0 {
			out[len(out)-1].sub = append(out[len(out)-1].sub, v)
			continue
		}
		out = append(out, sgrParam{value: v})
	}
	if len(out) == 0 {
		out = []sgrParam{{value: 0}}
	}
	return out
}

func (s *Screen) selectGraphics() {
	params := s.sgrParams()
	for i := 0; i < len(params); i++ {
		p := params[i]
		switch v := p.value; {
		case v <= 0:
			s.pen = style{}
		case v == 1:
			s.pen.bold = true
		case v == 3:
			s.pen.italic = true
		case v == 4:
			s.pen.underline = len(p.sub) == 0 || p.sub[0] != 0
		case v == 7:
			s.pen.reverse = true
		case v == 21:
			s.pen.underline = true
		case v == 22:
			s.pen.bold = false
		case v == 23:
			s.pen.italic = false
		case v == 24:
			s.pen.underline = false
		case v == 27:
			s.pen.reverse = false
		case v >= 30 && v < 30+baseColors:
			s.pen.fg = color{kind: colorPalette, value: uint32(v - 30)}
		case v == 39:
			s.pen.fg = color{}
		case v >= 40 && v < 40+baseColors:
			s.pen.bg = color{kind: colorPalette, value: uint32(v - 40)}
		case v == 49:
			s.pen.bg = color{}
		case v >= 90 && v < 90+baseColors:
			s.pen.fg = color{kind: colorPalette, value: uint32(v - 90 + brightOffset)}
		case v >= 100 && v < 100+baseColors:
			s.pen.bg = color{kind: colorPalette, value: uint32(v - 100 + brightOffset)}
		case v == 38 || v == 48 || v == 58:
			c, ok, used := extendedColor(p.sub, params[i+1:])
			i += used
			switch {
			case !ok:
			case v == 38:
				s.pen.fg = c
			case v == 48:
				s.pen.bg = c
			}
		}
	}
}

func extendedColor(sub []int, rest []sgrParam) (color, bool, int) {
	if len(sub) > 0 {
		c, ok, _ := colorFrom(sub[0], sub[1:], true)
		return c, ok, 0
	}
	if len(rest) == 0 {
		return color{}, false, 0
	}
	args := make([]int, 0, 4)
	for _, p := range rest[1:] {
		if len(args) == 4 {
			break
		}
		args = append(args, p.value)
	}
	c, ok, used := colorFrom(rest[0].value, args, false)
	return c, ok, used + 1
}

func colorFrom(mode int, args []int, colon bool) (color, bool, int) {
	switch mode {
	case sgrExtendedPalette:
		if len(args) < 1 {
			return color{}, false, len(args)
		}
		n := max(args[0], 0)
		if n >= paletteSize {
			return color{}, false, 1
		}
		return color{kind: colorPalette, value: uint32(n)}, true, 1
	case sgrExtendedRGB:
		if colon && len(args) >= 4 {
			args = args[1:]
		}
		if len(args) < 3 {
			return color{}, false, len(args)
		}
		var rgb uint32
		for _, ch := range args[:3] {
			ch = max(ch, 0)
			if ch > channelMax {
				return color{}, false, 3
			}
			rgb = rgb<<8 | uint32(ch)
		}
		return color{kind: colorRGB, value: rgb}, true, 3
	}
	return color{}, false, 0
}

func rowSpans(r int, row []cell) []Span {
	end := len(row)
	for end > 0 {
		c := row[end-1]
		if c.cont || (c.text != "" && c.text != " ") || c.st.showsOnBlank() {
			break
		}
		end--
	}
	var out []Span
	var text []byte
	start, have := 0, false
	var cur style
	flush := func() {
		if have {
			out = append(out, Span{Row: r, Col: start, Text: string(text), Fg: cur.fg.fact(), Bg: cur.bg.fact(),
				Bold: cur.bold, Italic: cur.italic, Underline: cur.underline, Reverse: cur.reverse})
		}
	}
	for i, c := range row[:end] {
		if c.cont {
			continue
		}
		if !have || c.st != cur {
			flush()
			start, cur, have, text = i, c.st, true, text[:0]
		}
		if c.text == "" {
			text = append(text, ' ')
		} else {
			text = append(text, c.text...)
		}
	}
	flush()
	return out
}
