package simmail

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"mime"
	"mime/quotedprintable"
	"net/mail"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/bezmoradi/proctor/protocol/redact"
)

const maxDepth = 20

var crlf = []byte("\r\n")

type field struct {
	Name  string
	Value string
	Raw   []byte
}

type Part struct {
	Raw         []byte
	Header      []byte
	Body        []byte
	Fields      []field
	Type        string
	Subtype     string
	Params      map[string]string
	ParamOrder  []string
	Encoding    string
	Disposition string
	DispParams  map[string]string
	DispOrder   []string
	Children    []*Part
	Inner       *Part
}

func (p *Part) Get(name string) string {
	for _, f := range p.Fields {
		if strings.EqualFold(f.Name, name) {
			return f.Value
		}
	}
	return ""
}

func (p *Part) Has(name string) bool {
	for _, f := range p.Fields {
		if strings.EqualFold(f.Name, name) {
			return true
		}
	}
	return false
}

func splitHeader(raw []byte) ([]byte, []byte) {
	if bytes.HasPrefix(raw, crlf) {
		return raw[:2], raw[2:]
	}
	if i := bytes.Index(raw, []byte("\r\n\r\n")); i >= 0 {
		return raw[:i+4], raw[i+4:]
	}
	return raw, nil
}

func parseFields(header []byte) []field {
	var out []field
	lines := bytes.SplitAfter(header, crlf)
	for _, line := range lines {
		if len(line) == 0 || bytes.Equal(line, crlf) {
			continue
		}
		if (line[0] == ' ' || line[0] == '\t') && len(out) > 0 {
			last := &out[len(out)-1]
			last.Raw = append(last.Raw, line...)
			last.Value += " " + strings.TrimSpace(string(line))
			continue
		}
		name, value, ok := bytes.Cut(line, []byte(":"))
		if !ok {
			continue
		}
		out = append(out, field{Name: strings.TrimSpace(string(name)), Value: strings.TrimSpace(string(value)), Raw: append([]byte(nil), line...)})
	}
	for i := range out {
		if !bytes.HasSuffix(out[i].Raw, crlf) {
			out[i].Raw = append(out[i].Raw, crlf...)
		}
	}
	return out
}

func ParsePart(raw []byte, depth int, digest bool) *Part {
	p := &Part{Raw: raw}
	p.Header, p.Body = splitHeader(raw)
	p.Fields = parseFields(p.Header)
	p.Type, p.Subtype = "text", "plain"
	if digest {
		p.Type, p.Subtype = "message", "rfc822"
	}
	p.Params = map[string]string{}
	if ct := p.Get("Content-Type"); ct != "" {
		mt, params, err := mime.ParseMediaType(ct)
		if err == nil {
			if t, s, ok := strings.Cut(mt, "/"); ok {
				p.Type, p.Subtype = t, s
			}
			p.Params = params
		}
		p.ParamOrder = paramOrder(ct, p.Params)
	}
	if p.Type == "text" && p.Params["charset"] == "" {
		p.Params["charset"] = "us-ascii"
		p.ParamOrder = append(p.ParamOrder, "charset")
	}
	p.Encoding = strings.ToLower(strings.TrimSpace(p.Get("Content-Transfer-Encoding")))
	if p.Encoding == "" {
		p.Encoding = "7bit"
	}
	if cd := p.Get("Content-Disposition"); cd != "" {
		if d, params, err := mime.ParseMediaType(cd); err == nil {
			p.Disposition, p.DispParams = d, params
			p.DispOrder = paramOrder(cd, params)
		}
	}
	if depth >= maxDepth {
		return p
	}
	switch {
	case p.Type == "multipart" && p.Params["boundary"] != "":
		for _, c := range splitMultipart(p.Body, p.Params["boundary"]) {
			p.Children = append(p.Children, ParsePart(c, depth+1, p.Subtype == "digest"))
		}
	case p.Type == "message" && p.Subtype == "rfc822":
		p.Inner = ParsePart(p.Body, depth+1, false)
	}
	return p
}

func paramOrder(value string, params map[string]string) []string {
	var order []string
	seen := map[string]bool{}
	for _, seg := range strings.Split(value, ";")[1:] {
		name, _, _ := strings.Cut(seg, "=")
		name = strings.ToLower(strings.TrimSpace(name))
		if i := strings.IndexByte(name, '*'); i >= 0 {
			name = name[:i]
		}
		if _, ok := params[name]; ok && !seen[name] {
			seen[name] = true
			order = append(order, name)
		}
	}
	for name := range params {
		if !seen[name] {
			order = append(order, name)
		}
	}
	return order
}

func splitMultipart(body []byte, boundary string) [][]byte {
	delim := []byte("--" + boundary)
	var parts [][]byte
	start := -1
	pos := 0
	for pos <= len(body) {
		end := bytes.Index(body[pos:], crlf)
		lineEnd := len(body)
		if end >= 0 {
			lineEnd = pos + end
		}
		line := body[pos:lineEnd]
		if bytes.HasPrefix(line, delim) {
			rest := line[len(delim):]
			closing := bytes.HasPrefix(rest, []byte("--"))
			if closing {
				rest = rest[2:]
			}
			if len(bytes.TrimRight(rest, " \t")) == 0 {
				if start >= 0 {
					partEnd := max(pos-2, start)
					parts = append(parts, body[start:partEnd])
				}
				if closing {
					return parts
				}
				start = min(lineEnd+2, len(body))
			}
		}
		if end < 0 {
			break
		}
		pos = lineEnd + 2
	}
	if start >= 0 && start < len(body) {
		parts = append(parts, body[start:])
	}
	return parts
}

func charsetReader(charset string, input io.Reader) (io.Reader, error) {
	data, err := io.ReadAll(input)
	if err != nil {
		return nil, err
	}
	return strings.NewReader(toUTF8(data, charset)), nil
}

func toUTF8(data []byte, charset string) string {
	switch strings.ToLower(strings.TrimSpace(charset)) {
	case "iso-8859-1", "latin1", "latin-1", "iso8859-1", "windows-1252", "cp1252":
		var b strings.Builder
		for _, c := range data {
			b.WriteRune(rune(c))
		}
		return b.String()
	}
	return strings.ToValidUTF8(string(data), "�")
}

var wordDecoder = &mime.WordDecoder{CharsetReader: charsetReader}

func DecodeHeader(v string) string {
	if d, err := wordDecoder.DecodeHeader(v); err == nil {
		return strings.ToValidUTF8(d, "�")
	}
	return strings.ToValidUTF8(v, "�")
}

var looseAddress = regexp.MustCompile(`[^\s<>(),;:"]+@[^\s<>(),;:"]+`)

func Addresses(v string) []*mail.Address {
	if strings.TrimSpace(v) == "" {
		return nil
	}
	p := mail.AddressParser{WordDecoder: wordDecoder}
	if list, err := p.ParseList(v); err == nil {
		return list
	}
	var out []*mail.Address
	for _, a := range looseAddress.FindAllString(v, -1) {
		out = append(out, &mail.Address{Address: a})
	}
	return out
}

func addressTexts(v string) []string {
	out := []string{}
	for _, a := range Addresses(v) {
		out = append(out, a.Address)
	}
	return out
}

func (p *Part) Decoded() []byte {
	switch p.Encoding {
	case "base64":
		clean := bytes.Map(func(r rune) rune {
			if r == '\r' || r == '\n' || r == ' ' || r == '\t' {
				return -1
			}
			return r
		}, p.Body)
		out := make([]byte, base64.StdEncoding.DecodedLen(len(clean)))
		n, err := base64.StdEncoding.Decode(out, clean)
		if err != nil {
			n2, err2 := base64.RawStdEncoding.Decode(out, bytes.TrimRight(clean, "="))
			if err2 != nil {
				return out[:n]
			}
			n = n2
		}
		return out[:n]
	case "quoted-printable":
		out, err := io.ReadAll(quotedprintable.NewReader(bytes.NewReader(p.Body)))
		if err != nil && len(out) == 0 {
			return p.Body
		}
		return out
	}
	return p.Body
}

func (p *Part) Text() string {
	s := toUTF8(p.Decoded(), p.Params["charset"])
	return strings.ReplaceAll(s, "\r\n", "\n")
}

func (p *Part) Filename() string {
	if n := p.DispParams["filename"]; n != "" {
		return DecodeHeader(n)
	}
	if n := p.Params["name"]; n != "" {
		return DecodeHeader(n)
	}
	return ""
}

func (p *Part) attachment() bool {
	return p.Disposition == "attachment" || p.Filename() != ""
}

type Attachment struct {
	Filename      string  `json:"filename"`
	ContentType   string  `json:"content_type"`
	Bytes         int     `json:"bytes"`
	Text          *string `json:"text,omitempty"`
	TextTruncated bool    `json:"text_truncated,omitempty"`
}

type Summary struct {
	From        []string
	To          []string
	Cc          []string
	ReplyTo     []string
	Subject     string
	MessageID   string
	Date        string
	Text        *string
	HTML        *string
	Attachments []Attachment
	Headers     map[string][]string
	TextCut     bool
	HTMLCut     bool
}

func cutString(s string, limit int) (string, bool) {
	if len(s) <= limit {
		return s, false
	}
	end := limit
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end], true
}

func Summarize(raw []byte, hide func(string) bool, limit int) Summary {
	p := ParsePart(raw, 0, false)
	s := Summary{Headers: map[string][]string{}, Attachments: []Attachment{}}
	s.From = addressTexts(p.Get("From"))
	s.To = addressTexts(p.Get("To"))
	s.Cc = addressTexts(p.Get("Cc"))
	s.ReplyTo = addressTexts(p.Get("Reply-To"))
	s.Subject = DecodeHeader(p.Get("Subject"))
	s.MessageID = p.Get("Message-ID")
	s.Date = p.Get("Date")
	for _, f := range p.Fields {
		name := strings.ToLower(f.Name)
		v := DecodeHeader(f.Value)
		if hide(name) {
			v = redact.Mark
		}
		s.Headers[name] = append(s.Headers[name], v)
	}
	for name, kept := range map[string]*[]string{"from": &s.From, "to": &s.To, "cc": &s.Cc, "reply-to": &s.ReplyTo} {
		if hide(name) && len(*kept) > 0 {
			*kept = []string{redact.Mark}
		}
	}
	for name, kept := range map[string]*string{"subject": &s.Subject, "message-id": &s.MessageID, "date": &s.Date} {
		if hide(name) && *kept != "" {
			*kept = redact.Mark
		}
	}
	var walk func(q *Part)
	walk = func(q *Part) {
		switch {
		case len(q.Children) > 0:
			for _, c := range q.Children {
				walk(c)
			}
			return
		case q.Type == "multipart":
			return
		}
		mt := q.Type + "/" + q.Subtype
		if !q.attachment() && q.Type == "text" && (q.Subtype == "plain" || q.Subtype == "html") {
			t, cut := cutString(q.Text(), limit)
			if q.Subtype == "plain" && s.Text == nil {
				s.Text, s.TextCut = &t, cut
				return
			}
			if q.Subtype == "html" && s.HTML == nil {
				s.HTML, s.HTMLCut = &t, cut
				return
			}
		}
		decoded := q.Decoded()
		a := Attachment{Filename: q.Filename(), ContentType: mt, Bytes: len(decoded)}
		if q.Type == "text" {
			t, cut := cutString(q.Text(), limit)
			a.Text, a.TextTruncated = &t, cut
		}
		s.Attachments = append(s.Attachments, a)
	}
	walk(p)
	return s
}

func describeSize(n int) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d bytes", n)
}
