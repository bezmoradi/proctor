package simmail

import (
	"bytes"
	"errors"
	"fmt"
	"mime"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type byteRange struct{ start, length uint32 }

type fetchItem struct {
	name    string
	section *section
	partial *byteRange
	peek    bool
}

type section struct {
	parts  []uint32
	spec   string
	fields []string
}

func (s *section) String() string {
	var b strings.Builder
	for i, p := range s.parts {
		if i > 0 {
			b.WriteByte('.')
		}
		fmt.Fprint(&b, p)
	}
	if s.spec != "" {
		if len(s.parts) > 0 {
			b.WriteByte('.')
		}
		b.WriteString(s.spec)
	}
	if s.fields != nil {
		b.WriteString(" (" + strings.Join(s.fields, " ") + ")")
	}
	return b.String()
}

var bodyItemRE = regexp.MustCompile(`(?i)^(BODY|BODY\.PEEK|BINARY|BINARY\.PEEK)\[([^\]]*)\](?:<([0-9]+)(?:\.([0-9]+))?>)?$`)

var partNumRE = regexp.MustCompile(`^[0-9]+$`)

func parseSection(text string) (*section, error) {
	s := &section{}
	rest := strings.TrimSpace(text)
	head, fieldsText, hasFields := strings.Cut(rest, " ")
	for head != "" {
		p, after, _ := strings.Cut(head, ".")
		if !partNumRE.MatchString(p) {
			break
		}
		n, err := nonZeroNumber(p)
		if err != nil {
			return nil, fmt.Errorf("a part number in section %q: %w", text, err)
		}
		s.parts = append(s.parts, n)
		head = after
	}
	s.spec = strings.ToUpper(head)
	switch s.spec {
	case "", "HEADER", "TEXT":
	case "MIME":
		if len(s.parts) == 0 {
			return nil, errors.New("MIME needs a part number, such as 1.MIME")
		}
	case "HEADER.FIELDS", "HEADER.FIELDS.NOT":
		if !hasFields {
			return nil, fmt.Errorf("%s needs a list of header names", s.spec)
		}
		ft := strings.TrimSpace(fieldsText)
		if !strings.HasPrefix(ft, "(") || !strings.HasSuffix(ft, ")") {
			return nil, fmt.Errorf("%s needs a list of header names in parentheses", s.spec)
		}
		s.fields = []string{}
		for f := range strings.FieldsSeq(strings.Trim(ft, "()")) {
			s.fields = append(s.fields, strings.ToUpper(strings.Trim(f, `"`)))
		}
		if len(s.fields) == 0 {
			return nil, fmt.Errorf("%s needs at least one header name", s.spec)
		}
		return s, nil
	default:
		return nil, fmt.Errorf("section %q is not HEADER, HEADER.FIELDS, HEADER.FIELDS.NOT, TEXT, MIME or a part number", text)
	}
	if hasFields {
		return nil, fmt.Errorf("section %q has text after %s", text, s.spec)
	}
	return s, nil
}

func parseFetchItems(n []node) ([]fetchItem, error) {
	var atoms []node
	if len(n) == 1 && n[0].kind == tokList {
		atoms = n[0].list
	} else {
		atoms = n
	}
	var out []fetchItem
	for _, a := range atoms {
		if a.kind != tokAtom {
			return nil, errors.New("FETCH takes data item names")
		}
		name := strings.ToUpper(a.s)
		switch name {
		case "ALL":
			out = append(out, fetchItem{name: "FLAGS"}, fetchItem{name: "INTERNALDATE"}, fetchItem{name: "RFC822.SIZE"}, fetchItem{name: "ENVELOPE"})
			continue
		case "FAST":
			out = append(out, fetchItem{name: "FLAGS"}, fetchItem{name: "INTERNALDATE"}, fetchItem{name: "RFC822.SIZE"})
			continue
		case "FULL":
			out = append(out, fetchItem{name: "FLAGS"}, fetchItem{name: "INTERNALDATE"}, fetchItem{name: "RFC822.SIZE"}, fetchItem{name: "ENVELOPE"}, fetchItem{name: "BODY"})
			continue
		case "UID", "FLAGS", "INTERNALDATE", "RFC822.SIZE", "ENVELOPE", "BODY", "BODYSTRUCTURE", "RFC822", "RFC822.HEADER", "RFC822.TEXT":
			out = append(out, fetchItem{name: name})
			continue
		}
		m := bodyItemRE.FindStringSubmatch(a.s)
		if m == nil {
			return nil, fmt.Errorf("unknown FETCH item %s", a.s)
		}
		kind := strings.ToUpper(m[1])
		if strings.HasPrefix(kind, "BINARY") {
			return nil, fmt.Errorf("%s is not supported; fetch BODY[...] and decode it", a.s)
		}
		sec, err := parseSection(m[2])
		if err != nil {
			return nil, err
		}
		it := fetchItem{name: "BODY", section: sec, peek: kind == "BODY.PEEK"}
		if m[3] != "" {
			if m[4] == "" {
				return nil, errors.New("a partial fetch needs <start.length>")
			}
			start, err := number(m[3])
			if err != nil {
				return nil, fmt.Errorf("the start in <%s.%s>: %w", m[3], m[4], err)
			}
			length, err := nonZeroNumber(m[4])
			if err != nil {
				return nil, fmt.Errorf("the length in <%s.%s>: %w", m[3], m[4], err)
			}
			it.partial = &byteRange{start, length}
		}
		out = append(out, it)
	}
	if len(out) == 0 {
		return nil, errors.New("FETCH needs at least one item")
	}
	return out, nil
}

func (x *imapSession) fetch(uid bool, a []node) result {
	if len(a) < 2 || a[0].kind != tokAtom {
		return bad("FETCH takes a set and data items")
	}
	items, err := parseFetchItems(a[1:])
	if err != nil {
		return bad("%v", err)
	}
	idx, err := x.selected(uid, a[0].s)
	if err != nil {
		return bad("%v", err)
	}
	for _, i := range idx {
		m := x.view[i]
		var parts [][]byte
		hasUID, hasFlags, seen := false, false, false
		if uid {
			parts = append(parts, []byte(fmt.Sprintf("UID %d", m.UID)))
			hasUID = true
		}
		for _, it := range items {
			switch it.name {
			case "UID":
				if !hasUID {
					parts = append(parts, []byte(fmt.Sprintf("UID %d", m.UID)))
					hasUID = true
				}
			case "FLAGS":
				hasFlags = true
			case "INTERNALDATE":
				parts = append(parts, []byte(`INTERNALDATE "`+m.Internal.Format(internalDate)+`"`))
			case "RFC822.SIZE":
				parts = append(parts, []byte(fmt.Sprintf("RFC822.SIZE %d", len(m.Raw))))
			case "ENVELOPE":
				parts = append(parts, []byte("ENVELOPE "+envelope(m.Part())))
			case "BODY":
				if it.section == nil {
					parts = append(parts, []byte("BODY "+bodyStructure(m.Part(), false)))
					continue
				}
				data := sectionData(m.Part(), it.section)
				label := "BODY[" + it.section.String() + "]"
				if it.partial != nil {
					data = it.partial.of(data)
					label += fmt.Sprintf("<%d>", it.partial.start)
				}
				parts = append(parts, append([]byte(label+" "), literal(data)...))
				seen = seen || !it.peek
			case "BODYSTRUCTURE":
				parts = append(parts, []byte("BODYSTRUCTURE "+bodyStructure(m.Part(), true)))
			case "RFC822":
				parts = append(parts, append([]byte("RFC822 "), literal(m.Raw)...))
				seen = true
			case "RFC822.HEADER":
				parts = append(parts, append([]byte("RFC822.HEADER "), literal(m.Part().Header)...))
			case "RFC822.TEXT":
				parts = append(parts, append([]byte("RFC822.TEXT "), literal(m.Part().Body)...))
				seen = true
			}
		}
		if seen && !x.readOnly && !m.HasFlag(`\Seen`) {
			m.SetFlag(`\Seen`, true)
			hasFlags = true
		}
		if hasFlags {
			parts = append([][]byte{[]byte("FLAGS (" + strings.Join(m.Flags, " ") + ")")}, parts...)
		}
		fmt.Fprintf(&x.out, "* %d FETCH (", i+1)
		x.out.Write(bytes.Join(parts, []byte(" ")))
		x.out.WriteString(")\r\n")
	}
	return ok("FETCH completed")
}

func (r *byteRange) of(data []byte) []byte {
	rest := data[min(uint64(r.start), uint64(len(data))):]
	return rest[:min(uint64(r.length), uint64(len(rest)))]
}

func resolvePart(root *Part, parts []uint32) *Part {
	p := root
	for _, n := range parts {
		target := p
		if p.Inner != nil {
			target = p.Inner
		}
		switch {
		case len(target.Children) > 0:
			if uint64(n) > uint64(len(target.Children)) {
				return nil
			}
			p = target.Children[n-1]
		case n == 1 && target.Type != "multipart":
			p = target
		default:
			return nil
		}
	}
	return p
}

func sectionData(root *Part, s *section) []byte {
	p := root
	if len(s.parts) > 0 {
		p = resolvePart(root, s.parts)
		if p == nil {
			return []byte{}
		}
	}
	switch s.spec {
	case "":
		if len(s.parts) == 0 {
			return root.Raw
		}
		return p.Body
	case "MIME":
		return p.Header
	}
	if len(s.parts) > 0 {
		if p.Inner == nil {
			return []byte{}
		}
		p = p.Inner
	}
	switch s.spec {
	case "HEADER":
		return p.Header
	case "TEXT":
		return p.Body
	}
	var out bytes.Buffer
	for _, f := range p.Fields {
		in := slices.Contains(s.fields, strings.ToUpper(f.Name))
		if in == (s.spec == "HEADER.FIELDS") {
			out.Write(f.Raw)
		}
	}
	out.Write(crlf)
	return out.Bytes()
}

func envelope(p *Part) string {
	from := addrList(p.Get("From"))
	sender := from
	if p.Has("Sender") {
		sender = addrList(p.Get("Sender"))
	}
	replyTo := from
	if p.Has("Reply-To") {
		replyTo = addrList(p.Get("Reply-To"))
	}
	return "(" + strings.Join([]string{
		nstring(p.Get("Date")), nstring(p.Get("Subject")), from, sender, replyTo,
		addrList(p.Get("To")), addrList(p.Get("Cc")), addrList(p.Get("Bcc")),
		nstring(p.Get("In-Reply-To")), nstring(p.Get("Message-ID")),
	}, " ") + ")"
}

func addrList(v string) string {
	list := Addresses(v)
	if len(list) == 0 {
		return "NIL"
	}
	var b strings.Builder
	b.WriteString("(")
	for _, a := range list {
		name := a.Name
		for i := 0; i < len(name); i++ {
			if name[i] >= 0x80 {
				name = mime.QEncoding.Encode("utf-8", name)
				break
			}
		}
		local, host := a.Address, ""
		if i := strings.LastIndexByte(a.Address, '@'); i >= 0 {
			local, host = a.Address[:i], a.Address[i+1:]
		}
		fmt.Fprintf(&b, "(%s NIL %s %s)", nstring(name), nstring(local), nstring(host))
	}
	b.WriteString(")")
	return b.String()
}

func paramList(params map[string]string, order []string) string {
	if len(order) == 0 {
		return "NIL"
	}
	var items []string
	for _, k := range order {
		items = append(items, quote(strings.ToUpper(k)), quote(params[k]))
	}
	return "(" + strings.Join(items, " ") + ")"
}

func bodyStructure(p *Part, ext bool) string {
	if p.Type == "multipart" {
		if len(p.Children) == 0 {
			return `("TEXT" "PLAIN" ("CHARSET" "us-ascii") NIL NIL "7BIT" 0 0)`
		}
		var b strings.Builder
		b.WriteString("(")
		for _, c := range p.Children {
			b.WriteString(bodyStructure(c, ext))
		}
		b.WriteString(" " + quote(strings.ToUpper(p.Subtype)))
		if ext {
			params := map[string]string{}
			var order []string
			for _, k := range p.ParamOrder {
				params[k] = p.Params[k]
				order = append(order, k)
			}
			b.WriteString(" " + paramList(params, order) + " " + disposition(p) + " NIL NIL")
		}
		b.WriteString(")")
		return b.String()
	}
	fields := []string{
		quote(strings.ToUpper(p.Type)), quote(strings.ToUpper(p.Subtype)), paramList(p.Params, p.ParamOrder),
		nstring(p.Get("Content-ID")), nstring(p.Get("Content-Description")), quote(strings.ToUpper(p.Encoding)),
		strconv.Itoa(len(p.Body)),
	}
	switch {
	case p.Type == "message" && p.Subtype == "rfc822" && p.Inner != nil:
		fields = append(fields, envelope(p.Inner), bodyStructure(p.Inner, ext), strconv.Itoa(bytes.Count(p.Body, crlf)))
	case p.Type == "text":
		fields = append(fields, strconv.Itoa(bytes.Count(p.Body, crlf)))
	}
	if ext {
		fields = append(fields, "NIL", disposition(p), "NIL", "NIL")
	}
	return "(" + strings.Join(fields, " ") + ")"
}

func disposition(p *Part) string {
	if p.Disposition == "" {
		return "NIL"
	}
	return "(" + quote(strings.ToUpper(p.Disposition)) + " " + paramList(p.DispParams, p.DispOrder) + ")"
}
