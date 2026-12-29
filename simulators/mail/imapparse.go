package simmail

import (
	"bufio"
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/bezmoradi/proctor/protocol/redact"
)

const (
	maxIMAPLine     = 64 << 10
	maxLiteral      = 64 << 10
	maxIMAPLiterals = 1000
	maxIMAPCommand  = 36 << 20
)

const (
	tokAtom = iota
	tokQuoted
	tokLiteral
	tokList
)

type node struct {
	kind int
	s    string
	list []node
}

func (n node) isAtom(s string) bool { return n.kind == tokAtom && strings.EqualFold(n.s, s) }

func (n node) str() (string, bool) {
	switch n.kind {
	case tokAtom, tokQuoted, tokLiteral:
		return n.s, true
	}
	return "", false
}

type segment struct {
	text    string
	literal []byte
	hasLit  bool
}

var literalRE = regexp.MustCompile(`\{([0-9]+)(\+?)\}$`)

func number(s string) (uint32, error) {
	n, err := strconv.ParseUint(s, 10, 32)
	if err != nil {
		return 0, fmt.Errorf("%q is not a whole number from 0 to %d", s, uint32(math.MaxUint32))
	}
	return uint32(n), nil
}

func nonZeroNumber(s string) (uint32, error) {
	n, err := number(s)
	if err != nil || s[0] == '0' {
		return 0, fmt.Errorf("%q is not a whole number from 1 to %d without leading zeros", s, uint32(math.MaxUint32))
	}
	return n, nil
}

type commandError struct {
	start  string
	msg    string
	closes bool
}

func (e *commandError) Error() string { return e.msg }

func (x *imapSession) readCommand() ([]segment, error) {
	var segs []segment
	var start string
	var refused *commandError
	size := 0
	for lines := 0; ; lines++ {
		_ = x.conn.SetReadDeadline(x.deadline())
		line, err := readLine(x.r, maxIMAPLine)
		if errors.Is(err, errLineTooLong) {
			if strings.HasSuffix(line, "+}") {
				return nil, &commandError{start: start, msg: "line too long, and it ends in a literal, so where the next command starts is unknown", closes: true}
			}
			return nil, cmp.Or(refused, &commandError{start: start, msg: "line too long"})
		}
		if err != nil {
			return nil, err
		}
		text, n, plus := line, uint32(0), false
		m := literalRE.FindStringSubmatch(line)
		if m != nil {
			text = line[:len(line)-len(m[0])]
			plus = m[2] == "+"
		}
		if lines == 0 {
			start = text
		}
		if m != nil {
			if n, err = number(m[1]); err != nil {
				msg := fmt.Sprintf("the size of a literal: %v", err)
				if plus {
					msg += ", so where the next command starts is unknown"
				}
				return nil, &commandError{start: start, msg: msg, closes: plus}
			}
		}
		if refused == nil {
			limit := uint32(maxLiteral)
			if isAppend(start) {
				limit = MaxMessage
			}
			size += len(line)
			switch {
			case n > limit:
				refused = &commandError{start: start, msg: fmt.Sprintf("literal of %d bytes is larger than %d", n, limit)}
			case m != nil && len(segs) >= maxIMAPLiterals:
				refused = &commandError{start: start, msg: fmt.Sprintf("a command takes at most %d literals", maxIMAPLiterals)}
			case size+int(n) > maxIMAPCommand:
				refused = &commandError{start: start, msg: fmt.Sprintf("a command is at most %d bytes, its literals included", maxIMAPCommand)}
			}
			size += int(n)
		}
		switch {
		case refused != nil && plus:
			_ = x.conn.SetReadDeadline(x.deadline())
			if _, err := io.CopyN(io.Discard, x.r, int64(n)); err != nil {
				return nil, err
			}
			segs = nil
			continue
		case refused != nil:
			return nil, refused
		case m == nil:
			return append(segs, segment{text: text}), nil
		case !plus:
			x.raw("+ Ready for literal data\r\n")
			if err := x.flush(); err != nil {
				return nil, err
			}
		}
		buf := make([]byte, n)
		_ = x.conn.SetReadDeadline(x.deadline())
		if _, err := io.ReadFull(x.r, buf); err != nil {
			return nil, err
		}
		segs = append(segs, segment{text: text, literal: buf, hasLit: true})
	}
}

func isAppend(text string) bool {
	f := strings.Fields(text)
	return len(f) >= 2 && strings.EqualFold(f[1], "APPEND")
}

type tokenizer struct {
	segs []segment
	si   int
	pos  int
}

func (t *tokenizer) parse(closeOn byte) ([]node, error) {
	var out []node
	for t.si < len(t.segs) {
		seg := t.segs[t.si]
		if t.pos >= len(seg.text) {
			if seg.hasLit {
				out = append(out, node{kind: tokLiteral, s: string(seg.literal)})
			}
			t.si++
			t.pos = 0
			continue
		}
		c := seg.text[t.pos]
		switch {
		case c == ' ':
			t.pos++
		case c == '(':
			t.pos++
			inner, err := t.parse(')')
			if err != nil {
				return nil, err
			}
			out = append(out, node{kind: tokList, list: inner})
		case c == ')':
			if closeOn != ')' {
				return nil, errors.New("unexpected )")
			}
			t.pos++
			return out, nil
		case c == '"':
			s, err := t.quoted()
			if err != nil {
				return nil, err
			}
			out = append(out, node{kind: tokQuoted, s: s})
		default:
			start := t.pos
			depth := 0
			for t.pos < len(seg.text) {
				ch := seg.text[t.pos]
				if ch == '[' {
					depth++
				} else if ch == ']' && depth > 0 {
					depth--
				} else if depth == 0 && (ch == ' ' || ch == '(' || ch == ')' || ch == '"') {
					break
				}
				t.pos++
			}
			if depth > 0 {
				return nil, errors.New("unclosed [")
			}
			out = append(out, node{kind: tokAtom, s: seg.text[start:t.pos]})
		}
	}
	if closeOn == ')' {
		return nil, errors.New("unclosed (")
	}
	return out, nil
}

func (t *tokenizer) quoted() (string, error) {
	seg := t.segs[t.si].text
	var b strings.Builder
	t.pos++
	for t.pos < len(seg) {
		c := seg[t.pos]
		switch c {
		case '\\':
			if t.pos+1 >= len(seg) {
				return "", errors.New("bad escape in a quoted string")
			}
			b.WriteByte(seg[t.pos+1])
			t.pos += 2
		case '"':
			t.pos++
			return b.String(), nil
		default:
			b.WriteByte(c)
			t.pos++
		}
	}
	return "", errors.New("unclosed quoted string")
}

func parseNodes(segs []segment) ([]node, error) {
	t := &tokenizer{segs: segs}
	return t.parse(0)
}

func quote(s string) string {
	if len(s) > 1000 || strings.ContainsAny(s, "\r\n\x00") {
		return fmt.Sprintf("{%d}\r\n%s", len(s), s)
	}
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return fmt.Sprintf("{%d}\r\n%s", len(s), s)
		}
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

func nstring(s string) string {
	if s == "" {
		return "NIL"
	}
	return quote(s)
}

func literal(b []byte) []byte {
	var out bytes.Buffer
	fmt.Fprintf(&out, "{%d}\r\n", len(b))
	out.Write(b)
	return out.Bytes()
}

func logArgs(segs []segment, cmd string, rest []node) string {
	switch cmd {
	case "LOGIN":
		if len(rest) >= 1 {
			if u, ok := rest[0].str(); ok {
				return quote(u) + " " + redact.Mark
			}
		}
		return redact.Mark
	case "AUTHENTICATE":
		if len(rest) == 0 {
			return ""
		}
		mechanism, _ := rest[0].str()
		switch {
		case !strings.EqualFold(mechanism, "PLAIN"):
			return redact.Mark
		case len(rest) == 1:
			return mechanism
		}
		return mechanism + " " + redact.Mark
	}
	var b strings.Builder
	for i, seg := range segs {
		text := seg.text
		if i == 0 {
			skip := 2
			if f := strings.SplitN(text, " ", 3); len(f) > 1 && strings.EqualFold(f[1], "UID") {
				skip = 3
			}
			text = safeIndex(strings.SplitN(text, " ", skip+1), skip)
		}
		b.WriteString(text)
		if seg.hasLit {
			switch {
			case cmd == "APPEND" && (i > 0 || len(strings.Fields(seg.text)) > 2):
				fmt.Fprintf(&b, "[message of %d bytes]", len(seg.literal))
			case len(seg.literal) <= 200 && printable(seg.literal):
				b.WriteString(quote(string(seg.literal)))
			default:
				fmt.Fprintf(&b, "[literal of %d bytes]", len(seg.literal))
			}
		}
		if b.Len() > 2000 {
			s, _ := cutString(b.String(), 2000)
			return s + "..."
		}
	}
	return b.String()
}

func safeIndex(f []string, i int) string {
	if i < len(f) {
		return f[i]
	}
	return ""
}

func printable(b []byte) bool {
	for _, c := range b {
		if c < 0x20 || c >= 0x7f {
			return false
		}
	}
	return true
}

func readerFor(c io.Reader) *bufio.Reader { return bufio.NewReaderSize(c, 8192) }
