package simmail

import (
	"errors"
	"fmt"
	"net/mail"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type criterion func(m *Message, seq uint32) bool

type searchParser struct {
	x    *imapSession
	n    []node
	i    int
	uid  bool
	maxS uint32
	maxU uint32
}

var setRE = regexp.MustCompile(`^[0-9*:,]+$`)

func (p *searchParser) next() (node, error) {
	if p.i >= len(p.n) {
		return node{}, errors.New("a search key is missing its value")
	}
	n := p.n[p.i]
	p.i++
	return n, nil
}

func (p *searchParser) text() (string, error) {
	n, err := p.next()
	if err != nil {
		return "", err
	}
	s, isStr := n.str()
	if !isStr {
		return "", errors.New("a search key takes text")
	}
	return s, nil
}

func (p *searchParser) date() (time.Time, error) {
	s, err := p.text()
	if err != nil {
		return time.Time{}, err
	}
	for _, layout := range []string{"2-Jan-2006", "02-Jan-2006"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("%q is not a date such as 1-Feb-2026", s)
}

func (p *searchParser) number() (int, error) {
	s, err := p.text()
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%q is not a number", s)
	}
	return n, nil
}

func sameDay(a, b time.Time) int {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	x := time.Date(ay, am, ad, 0, 0, 0, 0, time.UTC)
	y := time.Date(by, bm, bd, 0, 0, 0, 0, time.UTC)
	return x.Compare(y)
}

func sentDate(m *Message) (time.Time, bool) {
	t, err := mail.ParseDate(m.Part().Get("Date"))
	return t, err == nil
}

func flagKey(flag string, want bool) criterion {
	return func(m *Message, _ uint32) bool { return m.HasFlag(flag) == want }
}

func headerHas(name, s string) criterion {
	s = strings.ToLower(s)
	return func(m *Message, _ uint32) bool {
		for _, f := range m.Part().Fields {
			if strings.EqualFold(f.Name, name) && strings.Contains(strings.ToLower(DecodeHeader(f.Value)), s) {
				return true
			}
		}
		return false
	}
}

func bodyText(p *Part) string {
	var b strings.Builder
	var walk func(q *Part)
	walk = func(q *Part) {
		switch {
		case len(q.Children) > 0:
			for _, c := range q.Children {
				walk(c)
			}
		case q.Inner != nil:
			walk(q.Inner)
		case q.Type == "text":
			b.WriteString(q.Text())
			b.WriteString("\n")
		}
	}
	walk(p)
	return b.String()
}

func (p *searchParser) key() (criterion, error) {
	n, err := p.next()
	if err != nil {
		return nil, err
	}
	if n.kind == tokList {
		sub := &searchParser{x: p.x, n: n.list, uid: p.uid, maxS: p.maxS, maxU: p.maxU}
		return sub.all()
	}
	if n.kind != tokAtom {
		return nil, fmt.Errorf("%q is not a search key", n.s)
	}
	k := strings.ToUpper(n.s)
	switch k {
	case "ALL":
		return func(*Message, uint32) bool { return true }, nil
	case "ANSWERED", "DELETED", "DRAFT", "FLAGGED", "SEEN":
		return flagKey(`\`+strings.ToUpper(k[:1])+strings.ToLower(k[1:]), true), nil
	case "UNANSWERED", "UNDELETED", "UNDRAFT", "UNFLAGGED", "UNSEEN":
		f := k[2:]
		return flagKey(`\`+strings.ToUpper(f[:1])+strings.ToLower(f[1:]), false), nil
	case "RECENT", "NEW":
		return func(*Message, uint32) bool { return false }, nil
	case "OLD":
		return func(*Message, uint32) bool { return true }, nil
	case "KEYWORD", "UNKEYWORD":
		f, err := p.text()
		if err != nil {
			return nil, err
		}
		return flagKey(f, k == "KEYWORD"), nil
	case "FROM", "TO", "CC", "BCC", "SUBJECT":
		s, err := p.text()
		if err != nil {
			return nil, err
		}
		return headerHas(k, s), nil
	case "HEADER":
		name, err := p.text()
		if err != nil {
			return nil, err
		}
		s, err := p.text()
		if err != nil {
			return nil, err
		}
		return headerHas(name, s), nil
	case "BODY", "TEXT":
		s, err := p.text()
		if err != nil {
			return nil, err
		}
		s = strings.ToLower(s)
		whole := k == "TEXT"
		return func(m *Message, _ uint32) bool {
			hay := bodyText(m.Part())
			if whole {
				hay = DecodeHeader(string(m.Part().Header)) + hay
			}
			return strings.Contains(strings.ToLower(hay), s)
		}, nil
	case "BEFORE", "ON", "SINCE", "SENTBEFORE", "SENTON", "SENTSINCE":
		d, err := p.date()
		if err != nil {
			return nil, err
		}
		sent := strings.HasPrefix(k, "SENT")
		cmp := strings.TrimPrefix(k, "SENT")
		return func(m *Message, _ uint32) bool {
			t := m.Internal
			if sent {
				st, found := sentDate(m)
				if !found {
					return false
				}
				t = st
			}
			c := sameDay(t, d)
			switch cmp {
			case "BEFORE":
				return c < 0
			case "ON":
				return c == 0
			}
			return c >= 0
		}, nil
	case "LARGER", "SMALLER":
		size, err := p.number()
		if err != nil {
			return nil, err
		}
		return func(m *Message, _ uint32) bool {
			if k == "LARGER" {
				return len(m.Raw) > size
			}
			return len(m.Raw) < size
		}, nil
	case "NOT":
		c, err := p.key()
		if err != nil {
			return nil, err
		}
		return func(m *Message, seq uint32) bool { return !c(m, seq) }, nil
	case "OR":
		a, err := p.key()
		if err != nil {
			return nil, err
		}
		b, err := p.key()
		if err != nil {
			return nil, err
		}
		return func(m *Message, seq uint32) bool { return a(m, seq) || b(m, seq) }, nil
	case "UID":
		s, err := p.text()
		if err != nil {
			return nil, err
		}
		set, err := parseSet(s)
		if err != nil {
			return nil, err
		}
		return func(m *Message, _ uint32) bool { return inSet(set, m.UID, p.maxU) }, nil
	}
	if setRE.MatchString(n.s) {
		set, err := parseSet(n.s)
		if err != nil {
			return nil, err
		}
		return func(_ *Message, seq uint32) bool { return inSet(set, seq, p.maxS) }, nil
	}
	return nil, fmt.Errorf("unknown search key %s", n.s)
}

func (p *searchParser) all() (criterion, error) {
	var keys []criterion
	for p.i < len(p.n) {
		c, err := p.key()
		if err != nil {
			return nil, err
		}
		keys = append(keys, c)
	}
	if len(keys) == 0 {
		return nil, errors.New("SEARCH needs at least one key, such as ALL")
	}
	return func(m *Message, seq uint32) bool {
		for _, c := range keys {
			if !c(m, seq) {
				return false
			}
		}
		return true
	}, nil
}

func (x *imapSession) search(uid bool, a []node) result {
	if len(a) >= 2 && a[0].isAtom("CHARSET") {
		cs, _ := a[1].str()
		if !strings.EqualFold(cs, "UTF-8") && !strings.EqualFold(cs, "US-ASCII") {
			return noCode("BADCHARSET (UTF-8 US-ASCII)", "the sim searches in UTF-8 and US-ASCII")
		}
		a = a[2:]
	}
	if len(a) > 0 && a[0].isAtom("RETURN") {
		return bad("SEARCH RETURN (ESEARCH) is not supported")
	}
	p := &searchParser{x: x, n: a, uid: uid, maxS: uint32(len(x.view))}
	if len(x.view) > 0 {
		p.maxU = x.view[len(x.view)-1].UID
	}
	c, err := p.all()
	if err != nil {
		return bad("%v", err)
	}
	var hits []string
	for i, m := range x.view {
		if c(m, uint32(i+1)) {
			if uid {
				hits = append(hits, strconv.FormatUint(uint64(m.UID), 10))
			} else {
				hits = append(hits, strconv.Itoa(i+1))
			}
		}
	}
	if len(hits) == 0 {
		x.untagged("SEARCH")
	} else {
		x.untagged("SEARCH %s", strings.Join(hits, " "))
	}
	return ok("SEARCH completed")
}
