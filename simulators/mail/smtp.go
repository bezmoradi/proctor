package simmail

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	maxSMTPLine   = 16 << 10
	MaxRecipients = 100
)

var errLineTooLong = errors.New("line too long")

const legacyGreeting = "H" + "ELO"

type smtpSession struct {
	s       *Server
	id      uint64
	conn    net.Conn
	r       *bufio.Reader
	w       *bufio.Writer
	tls     bool
	greeted bool
	user    *User
	from    string
	hasFrom bool
	rcpts   []string
	attempt string
}

func readLine(r *bufio.Reader, limit int) (string, error) {
	var buf []byte
	tooLong := false
	for {
		chunk, err := r.ReadSlice('\n')
		if err != nil && !errors.Is(err, bufio.ErrBufferFull) {
			return "", err
		}
		tooLong = tooLong || len(buf)+len(chunk) > limit
		if tooLong {
			buf = append(buf[:0], buf[max(0, len(buf)-len("+}\r\n")):]...)
		}
		buf = append(buf, chunk...)
		if err != nil {
			continue
		}
		line := strings.TrimRight(string(buf), "\r\n")
		if tooLong {
			return line, errLineTooLong
		}
		return line, nil
	}
}

func (x *smtpSession) reply(code int, text string) error {
	_ = x.conn.SetWriteDeadline(time.Now().Add(IdleTimeout))
	fmt.Fprintf(x.w, "%d %s\r\n", code, text)
	return x.w.Flush()
}

func (x *smtpSession) replyLines(code int, lines []string) error {
	_ = x.conn.SetWriteDeadline(time.Now().Add(IdleTimeout))
	for i, l := range lines {
		sep := "-"
		if i == len(lines)-1 {
			sep = " "
		}
		fmt.Fprintf(x.w, "%d%s%s\r\n", code, sep, l)
	}
	return x.w.Flush()
}

func (x *smtpSession) read() (string, error) {
	_ = x.conn.SetReadDeadline(time.Now().Add(IdleTimeout))
	return readLine(x.r, maxSMTPLine)
}

func (x *smtpSession) userName() string {
	if x.user == nil {
		return ""
	}
	return x.user.Name
}

func (x *smtpSession) refuse(stage string, code int, text string, f *Fault, subject string) error {
	if f != nil {
		code, text = f.Code, f.Text
	}
	user := x.userName()
	if stage == "auth" && user == "" {
		user = x.attempt
	}
	r := &Refusal{At: x.s.stamp(), Session: x.id, Stage: stage, Code: code, Text: text, Fault: f != nil, FaultID: f.id(), AuthUser: user, TLS: x.tls, EnvelopeFrom: x.from, EnvelopeTo: append([]string{}, x.rcpts...), Subject: subject}
	seq := x.s.journal.AddRefusal(r)
	how := ""
	if f != nil {
		how = " (fault " + f.ID + ")"
	}
	x.s.logf("smtp #%d session %d: %s refused %d %s%s", seq, x.id, stage, code, text, how)
	return x.reply(code, text)
}

func (s *Server) serveSMTP(id uint64, c net.Conn, implicit bool) {
	x := &smtpSession{s: s, id: id, conn: c, r: bufio.NewReaderSize(c, 4096), w: bufio.NewWriter(c), tls: implicit}
	if tc, ok := c.(*tls.Conn); ok {
		_ = tc.SetDeadline(time.Now().Add(30 * time.Second))
		if err := tc.Handshake(); err != nil {
			s.logf("smtps session %d from %s: TLS handshake failed: %s", id, c.RemoteAddr(), handshakeError(err))
			return
		}
	}
	if f := s.faults.Take("smtp", "connect", s.now()); f != nil {
		_ = x.refuse("connect", 0, "", f, "")
		return
	}
	if err := x.reply(220, s.hostname+" ESMTP "+SimName+" ready (a test fake: nothing is relayed)"); err != nil {
		return
	}
	for {
		line, err := x.read()
		if errors.Is(err, errLineTooLong) {
			if x.reply(500, "5.5.2 Line too long") != nil {
				return
			}
			continue
		}
		if err != nil {
			return
		}
		verb, arg, _ := strings.Cut(line, " ")
		verb = strings.ToUpper(verb)
		arg = strings.TrimSpace(arg)
		var werr error
		switch verb {
		case "EHLO":
			werr = x.ehlo(arg)
		case legacyGreeting:
			x.greeted = true
			x.reset()
			werr = x.reply(250, s.hostname)
		case "STARTTLS":
			if x.starttls() {
				continue
			}
			return
		case "AUTH":
			werr = x.auth(arg)
		case "MAIL":
			werr = x.mail(arg)
		case "RCPT":
			werr = x.rcpt(arg)
		case "DATA":
			werr = x.data()
		case "RSET":
			x.reset()
			werr = x.reply(250, "2.0.0 OK")
		case "NOOP":
			werr = x.reply(250, "2.0.0 OK")
		case "VRFY":
			werr = x.reply(252, "2.5.2 Cannot VRFY user, but will accept message")
		case "HELP":
			werr = x.reply(214, "2.0.0 "+SimName+": EHLO, STARTTLS, AUTH PLAIN or LOGIN, MAIL, RCPT, DATA, RSET, NOOP, QUIT")
		case "QUIT":
			_ = x.reply(221, "2.0.0 Bye")
			return
		case "BDAT":
			werr = x.reply(502, "5.5.1 BDAT is not implemented; send the message with DATA")
		default:
			werr = x.reply(500, "5.5.2 Command not recognized")
		}
		if werr != nil {
			return
		}
	}
}

func (x *smtpSession) reset() {
	x.from, x.hasFrom, x.rcpts = "", false, nil
}

func (x *smtpSession) ehlo(arg string) error {
	if arg == "" {
		return x.reply(501, "5.5.4 EHLO needs a domain")
	}
	x.greeted = true
	x.reset()
	lines := []string{x.s.hostname + " greets " + arg, "SIZE " + strconv.Itoa(MaxMessage), "8BITMIME", "ENHANCEDSTATUSCODES", "SMTPUTF8"}
	if x.tls {
		lines = append(lines, "AUTH PLAIN LOGIN")
	} else {
		lines = append(lines, "STARTTLS")
	}
	return x.replyLines(250, lines)
}

func (x *smtpSession) starttls() bool {
	if x.tls {
		return x.reply(503, "5.5.1 TLS already active") == nil
	}
	if x.r.Buffered() > 0 {
		_ = x.reply(501, "5.5.4 Data after STARTTLS; the connection is closed")
		return false
	}
	if x.reply(220, "2.0.0 Ready to start TLS") != nil {
		return false
	}
	tc := tls.Server(x.conn, x.s.tls)
	_ = tc.SetDeadline(time.Now().Add(30 * time.Second))
	if err := tc.Handshake(); err != nil {
		x.s.logf("smtp session %d from %s: STARTTLS handshake failed: %s", x.id, x.conn.RemoteAddr(), handshakeError(err))
		return false
	}
	_ = tc.SetDeadline(time.Time{})
	x.conn, x.r, x.w = tc, bufio.NewReaderSize(tc, 4096), bufio.NewWriter(tc)
	x.tls, x.greeted, x.user = true, false, nil
	x.reset()
	return true
}

func (x *smtpSession) auth(arg string) error {
	switch {
	case !x.tls:
		return x.refuse("auth", 530, "5.7.0 Must issue a STARTTLS command first", nil, "")
	case x.user != nil:
		return x.reply(503, "5.5.1 Already authenticated")
	case x.hasFrom:
		return x.reply(503, "5.5.1 AUTH isn't allowed during a mail transaction")
	}
	mech, initial, _ := strings.Cut(arg, " ")
	mech = strings.ToUpper(mech)
	var name string
	var password []byte
	switch mech {
	case "PLAIN":
		resp := strings.TrimSpace(initial)
		if resp == "" {
			if x.reply(334, "") != nil {
				return io.EOF
			}
			line, err := x.read()
			if err != nil {
				return err
			}
			resp = line
		}
		if resp == "*" {
			return x.reply(501, "5.7.0 Authentication cancelled")
		}
		dec, err := base64.StdEncoding.DecodeString(resp)
		if err != nil {
			return x.reply(501, "5.5.2 Cannot decode the response")
		}
		parts := bytes.Split(dec, []byte{0})
		if len(parts) != 3 {
			return x.reply(501, "5.5.2 AUTH PLAIN takes authzid NUL authcid NUL password")
		}
		name, password = string(parts[1]), parts[2]
	case "LOGIN":
		user := strings.TrimSpace(initial)
		if user == "" {
			if x.reply(334, "VXNlcm5hbWU6") != nil {
				return io.EOF
			}
			line, err := x.read()
			if err != nil {
				return err
			}
			user = line
		}
		if user == "*" {
			return x.reply(501, "5.7.0 Authentication cancelled")
		}
		u, err := base64.StdEncoding.DecodeString(user)
		if err != nil {
			return x.reply(501, "5.5.2 Cannot decode the response")
		}
		if x.reply(334, "UGFzc3dvcmQ6") != nil {
			return io.EOF
		}
		line, err := x.read()
		if err != nil {
			return err
		}
		if line == "*" {
			return x.reply(501, "5.7.0 Authentication cancelled")
		}
		p, err := base64.StdEncoding.DecodeString(line)
		if err != nil {
			return x.reply(501, "5.5.2 Cannot decode the response")
		}
		name, password = string(u), p
	default:
		return x.reply(504, "5.5.4 Unrecognized authentication type; the sim takes PLAIN and LOGIN")
	}
	x.attempt = name
	if f := x.s.faults.Take("smtp", "auth", x.s.now()); f != nil {
		return x.refuse("auth", 0, "", f, "")
	}
	u := x.s.authenticate(name, password)
	if u == nil {
		r := &Refusal{At: x.s.stamp(), Session: x.id, Stage: "auth", Code: 535, Text: "5.7.8 Authentication credentials invalid", AuthUser: name, TLS: x.tls, EnvelopeTo: []string{}}
		seq := x.s.journal.AddRefusal(r)
		x.s.logf("smtp #%d session %d: auth refused 535 for %q: wrong user name or password", seq, x.id, name)
		return x.reply(535, r.Text)
	}
	x.user = u
	return x.reply(235, "2.7.0 Authentication successful")
}

func pathArg(arg, keyword string) (string, string, bool) {
	if len(arg) < len(keyword) || !strings.EqualFold(arg[:len(keyword)], keyword) {
		return "", "", false
	}
	rest := strings.TrimSpace(arg[len(keyword):])
	if !strings.HasPrefix(rest, "<") {
		addr, params, _ := strings.Cut(rest, " ")
		if addr == "" {
			return "", "", false
		}
		return addr, params, true
	}
	end := strings.IndexByte(rest, '>')
	if end < 0 {
		return "", "", false
	}
	addr := rest[1:end]
	if i := strings.LastIndexByte(addr, ':'); i >= 0 && strings.HasPrefix(addr, "@") {
		addr = addr[i+1:]
	}
	return addr, strings.TrimSpace(rest[end+1:]), true
}

func (x *smtpSession) mail(arg string) error {
	switch {
	case !x.greeted:
		return x.reply(503, "5.5.1 Send EHLO first")
	case !x.tls:
		return x.refuse("mail", 530, "5.7.0 Must issue a STARTTLS command first", nil, "")
	case x.user == nil:
		return x.refuse("mail", 530, "5.7.0 Authentication required", nil, "")
	case x.hasFrom:
		return x.reply(503, "5.5.1 Nested MAIL command")
	}
	addr, params, ok := pathArg(arg, "FROM:")
	if !ok {
		return x.reply(501, "5.5.4 Syntax: MAIL FROM:<address>")
	}
	for p := range strings.FieldsSeq(params) {
		k, v, _ := strings.Cut(p, "=")
		if strings.EqualFold(k, "SIZE") {
			n, err := strconv.ParseUint(v, 10, 64)
			if err != nil && !errors.Is(err, strconv.ErrRange) {
				return x.reply(501, "5.5.4 SIZE takes a whole number of bytes")
			}
			if n > MaxMessage {
				x.from = addr
				err := x.refuse("mail", 552, "5.3.4 Message size exceeds the fixed limit", nil, "")
				x.from = ""
				return err
			}
		}
	}
	x.from = addr
	if f := x.s.faults.Take("smtp", "mail", x.s.now()); f != nil {
		err := x.refuse("mail", 0, "", f, "")
		x.from = ""
		return err
	}
	x.hasFrom = true
	return x.reply(250, "2.1.0 OK")
}

func (x *smtpSession) rcpt(arg string) error {
	if !x.hasFrom {
		return x.reply(503, "5.5.1 Send MAIL first")
	}
	addr, _, ok := pathArg(arg, "TO:")
	if !ok || addr == "" {
		return x.reply(501, "5.5.4 Syntax: RCPT TO:<address>")
	}
	if len(x.rcpts) >= MaxRecipients {
		return x.reply(452, "4.5.3 Too many recipients")
	}
	if f := x.s.faults.Take("smtp", "rcpt", x.s.now()); f != nil {
		saved := x.rcpts
		x.rcpts = append(append([]string{}, x.rcpts...), addr)
		err := x.refuse("rcpt", 0, "", f, "")
		x.rcpts = saved
		return err
	}
	x.rcpts = append(x.rcpts, addr)
	return x.reply(250, "2.1.5 OK")
}

func (x *smtpSession) data() error {
	switch {
	case !x.hasFrom:
		return x.reply(503, "5.5.1 Send MAIL first")
	case len(x.rcpts) == 0:
		return x.reply(554, "5.5.1 No valid recipients")
	}
	if err := x.reply(354, "End data with <CR><LF>.<CR><LF>"); err != nil {
		return err
	}
	var buf bytes.Buffer
	tooBig := false
	midLine := false
	keep := func(b []byte) {
		if tooBig {
			return
		}
		buf.Write(b)
		if buf.Len() > MaxMessage {
			tooBig = true
			buf.Reset()
		}
	}
	for {
		_ = x.conn.SetReadDeadline(time.Now().Add(IdleTimeout))
		line, err := x.r.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			if !midLine && bytes.HasPrefix(line, []byte(".")) {
				line = line[1:]
			}
			keep(line)
			midLine = true
			continue
		}
		if err != nil {
			return err
		}
		if !midLine {
			if bytes.Equal(line, []byte(".\r\n")) || bytes.Equal(line, []byte(".\n")) {
				break
			}
			if bytes.HasPrefix(line, []byte(".")) {
				line = line[1:]
			}
		}
		midLine = false
		keep(line)
	}
	defer x.reset()
	if tooBig {
		return x.refuse("data", 552, "5.3.4 Message size exceeds the fixed limit", nil, "")
	}
	raw := normalizeCRLF(buf.Bytes())
	sum := Summarize(raw, x.s.config.Redacted, MaxTextKept)
	if f := x.s.faults.Take("smtp", "data", x.s.now()); f != nil {
		return x.refuse("data", 0, "", f, sum.Subject)
	}
	e := &Email{
		At: x.s.stamp(), Session: x.id, AuthUser: x.userName(), TLS: x.tls,
		EnvelopeFrom: x.from, EnvelopeTo: append([]string{}, x.rcpts...),
		From: sum.From, To: sum.To, Cc: sum.Cc, ReplyTo: sum.ReplyTo, Subject: sum.Subject, MessageID: sum.MessageID, Date: sum.Date,
		Text: sum.Text, HTML: sum.HTML, Attachments: sum.Attachments, Headers: sum.Headers, Size: len(raw), TextTruncated: sum.TextCut, HTMLTruncated: sum.HTMLCut,
		Delivered: []string{},
	}
	now := x.s.now()
	for _, rc := range x.rcpts {
		for _, u := range x.s.config.Users {
			if slices.Contains(u.Addresses, strings.ToLower(rc)) {
				if err := x.s.store.Deliver(u.Name, "", raw, now); err != nil {
					return x.refuse("data", 452, "4.3.1 "+err.Error(), nil, sum.Subject)
				}
				e.Delivered = append(e.Delivered, u.Name+"/INBOX")
			}
		}
	}
	if x.user != nil && x.user.SaveSent {
		if err := x.s.store.Deliver(x.user.Name, `\Sent`, raw, now); err != nil {
			return x.refuse("data", 452, "4.3.1 "+err.Error(), nil, sum.Subject)
		}
		e.Delivered = append(e.Delivered, x.user.Name+"/"+x.user.SentFolder())
	}
	seq := x.s.journal.AddEmail(e)
	x.s.logf("smtp #%d session %d: accepted %s from %s for %d recipients as %s (subject %d bytes)", seq, x.id, describeSize(len(raw)), x.from, len(x.rcpts), x.userName(), len(sum.Subject))
	return x.reply(250, fmt.Sprintf("2.0.0 OK: queued as %d", seq))
}
