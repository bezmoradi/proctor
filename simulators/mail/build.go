package simmail

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net/mail"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const MaxMessage = 35 << 20

var SystemFlags = []string{`\Answered`, `\Deleted`, `\Draft`, `\Flagged`, `\Seen`}

var reservedHeaders = map[string]bool{"from": true, "to": true, "cc": true, "subject": true, "date": true, "mime-version": true, "content-type": true, "content-transfer-encoding": true}

type Built struct {
	Raw   []byte
	Date  time.Time
	Flags []string
}

func CheckFlag(f string) string {
	if strings.HasPrefix(f, `\`) {
		if !slices.Contains(SystemFlags, f) {
			return fmt.Sprintf("flag %q is not one of %s; a keyword has no backslash", f, strings.Join(SystemFlags, " "))
		}
		return ""
	}
	if f == "" || len(f) > 100 {
		return "a keyword is 1 to 100 characters"
	}
	for _, r := range f {
		if r <= 0x20 || r > 0x7e || strings.ContainsRune(`(){%*"\]`, r) {
			return fmt.Sprintf("keyword %q may hold only printable ASCII without spaces, (){%%*\"\\ or ]", f)
		}
	}
	return ""
}

func BuildMessage(s MessageSpec, now time.Time) (*Built, error) {
	b := &Built{Date: now.UTC().Truncate(time.Second)}
	if s.Date != "" {
		t, err := time.Parse(time.RFC3339, s.Date)
		if err != nil {
			return nil, fmt.Errorf("date %q is not an RFC 3339 time such as 2026-12-01T09:00:00Z", s.Date)
		}
		b.Date = t
	}
	seen := map[string]bool{}
	for _, f := range s.Flags {
		if why := CheckFlag(f); why != "" {
			return nil, errors.New(why)
		}
		if !seen[strings.ToLower(f)] {
			seen[strings.ToLower(f)] = true
			b.Flags = append(b.Flags, f)
		}
	}
	if s.Raw != nil {
		if s.From != "" || s.To != nil || s.Cc != nil || s.Subject != nil || s.Text != nil || s.HTML != nil || s.Headers != nil {
			return nil, errors.New("raw is the whole message, so it can't come with from, to, cc, subject, text, html or headers")
		}
		raw := normalizeCRLF([]byte(*s.Raw))
		if len(raw) > MaxMessage {
			return nil, fmt.Errorf("raw is larger than %d bytes", MaxMessage)
		}
		if _, err := mail.ReadMessage(bytes.NewReader(raw)); err != nil {
			return nil, fmt.Errorf("raw doesn't read as an RFC 5322 message: %v", err)
		}
		b.Raw = raw
		return b, nil
	}
	if s.Text == nil && s.HTML == nil {
		return nil, errors.New("a message needs text, html or both, or raw")
	}
	var h bytes.Buffer
	if s.From == "" {
		return nil, errors.New("a message needs from, or raw")
	}
	if _, err := mail.ParseAddress(s.From); err != nil {
		return nil, fmt.Errorf("from %q is not an address such as \"Owner <owner@example.test>\": %v", s.From, err)
	}
	header := func(name, value string) {
		if strings.ContainsAny(value, "\r\n") {
			value = strings.NewReplacer("\r", " ", "\n", " ").Replace(value)
		}
		h.WriteString(name + ": " + value + "\r\n")
	}
	header("From", encodeAddress(s.From))
	for _, l := range []struct {
		name string
		list []string
	}{{"To", s.To}, {"Cc", s.Cc}} {
		if len(l.list) == 0 {
			continue
		}
		enc := make([]string, 0, len(l.list))
		for _, a := range l.list {
			if _, err := mail.ParseAddress(a); err != nil {
				return nil, fmt.Errorf("%s %q is not an address: %v", strings.ToLower(l.name), a, err)
			}
			enc = append(enc, encodeAddress(a))
		}
		header(l.name, strings.Join(enc, ", "))
	}
	if s.Subject != nil {
		header("Subject", mime.QEncoding.Encode("utf-8", *s.Subject))
	}
	header("Date", b.Date.Format(time.RFC1123Z))
	names := make([]string, 0, len(s.Headers))
	for n := range s.Headers {
		names = append(names, n)
	}
	sort.Strings(names)
	hasID := false
	for _, n := range names {
		switch {
		case !headerNameRE.MatchString(n):
			return nil, fmt.Errorf("headers: %q is not a header name", n)
		case reservedHeaders[strings.ToLower(n)]:
			return nil, fmt.Errorf("headers: %s is set from the message's own keys; use raw to write it yourself", n)
		}
		if strings.EqualFold(n, "Message-ID") {
			hasID = true
		}
		header(n, mime.QEncoding.Encode("utf-8", s.Headers[n]))
	}
	if !hasID {
		tag := make([]byte, 8)
		_, _ = rand.Read(tag)
		header("Message-ID", "<seed-"+hex.EncodeToString(tag)+"@"+SimName+">")
	}
	header("MIME-Version", "1.0")
	switch {
	case s.Text != nil && s.HTML != nil:
		tag := make([]byte, 12)
		_, _ = rand.Read(tag)
		boundary := "proctor-" + hex.EncodeToString(tag)
		header("Content-Type", `multipart/alternative; boundary="`+boundary+`"`)
		h.WriteString("\r\n")
		for _, p := range []struct{ kind, body string }{{"plain", *s.Text}, {"html", *s.HTML}} {
			h.WriteString("--" + boundary + "\r\n")
			writeTextPart(&h, p.kind, p.body)
		}
		h.WriteString("--" + boundary + "--\r\n")
	case s.Text != nil:
		writeTextPart(&h, "plain", *s.Text)
	default:
		writeTextPart(&h, "html", *s.HTML)
	}
	b.Raw = h.Bytes()
	if len(b.Raw) > MaxMessage {
		return nil, fmt.Errorf("the message is larger than %d bytes", MaxMessage)
	}
	return b, nil
}

func writeTextPart(h *bytes.Buffer, kind, body string) {
	if !utf8.ValidString(body) {
		body = strings.ToValidUTF8(body, "�")
	}
	ascii := true
	long := false
	for line := range strings.SplitSeq(body, "\n") {
		if len(line) > 900 {
			long = true
		}
	}
	for i := 0; i < len(body); i++ {
		if body[i] >= 0x80 {
			ascii = false
			break
		}
	}
	h.WriteString("Content-Type: text/" + kind + "; charset=utf-8\r\n")
	if ascii && !long {
		h.WriteString("Content-Transfer-Encoding: 7bit\r\n\r\n")
		h.Write(normalizeCRLF([]byte(body)))
	} else {
		h.WriteString("Content-Transfer-Encoding: quoted-printable\r\n\r\n")
		var q bytes.Buffer
		w := quotedprintable.NewWriter(&q)
		_, _ = w.Write([]byte(strings.ReplaceAll(body, "\r\n", "\n")))
		_ = w.Close()
		h.Write(normalizeCRLF(q.Bytes()))
	}
	if !bytes.HasSuffix(h.Bytes(), []byte("\r\n")) {
		h.WriteString("\r\n")
	}
}

func encodeAddress(a string) string {
	addr, err := mail.ParseAddress(a)
	if err != nil {
		return a
	}
	if addr.Name == "" {
		return addr.Address
	}
	return addr.String()
}

func normalizeCRLF(b []byte) []byte {
	if !bytes.Contains(b, []byte("\n")) {
		return b
	}
	out := make([]byte, 0, len(b)+len(b)/40)
	for i := 0; i < len(b); i++ {
		switch {
		case b[i] == '\r' && i+1 < len(b) && b[i+1] == '\n':
			out = append(out, '\r', '\n')
			i++
		case b[i] == '\n':
			out = append(out, '\r', '\n')
		default:
			out = append(out, b[i])
		}
	}
	return out
}
