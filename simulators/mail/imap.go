package simmail

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol/redact"
)

const (
	IdleLimit    = 30 * time.Minute
	closingTime  = time.Second
	closingBytes = 1 << 20
	internalDate = "_2-Jan-2006 15:04:05 -0700"
)

type imapSession struct {
	s        *Server
	id       uint64
	conn     net.Conn
	r        *bufio.Reader
	out      bytes.Buffer
	tls      bool
	user     *User
	box      *Mailbox
	readOnly bool
	view     []*Message
	closed   bool
}

type result struct {
	status string
	code   string
	text   string
}

var uidCommands = []string{"FETCH", "SEARCH", "STORE", "COPY", "MOVE", "EXPUNGE"}

func ok(text string) result           { return result{status: "OK", text: text} }
func okCode(code, text string) result { return result{status: "OK", code: code, text: text} }
func no(text string) result           { return result{status: "NO", text: text} }
func noCode(code, text string) result { return result{status: "NO", code: code, text: text} }
func bad(format string, a ...any) result {
	return result{status: "BAD", text: fmt.Sprintf(format, a...)}
}

func (x *imapSession) deadline() time.Time { return time.Now().Add(IdleTimeout) }

func (x *imapSession) raw(s string) { x.out.WriteString(s) }

func (x *imapSession) untagged(format string, a ...any) {
	x.out.WriteString("* ")
	fmt.Fprintf(&x.out, format, a...)
	x.out.WriteString("\r\n")
}

func (x *imapSession) flush() error {
	if x.out.Len() == 0 {
		return nil
	}
	_ = x.conn.SetWriteDeadline(time.Now().Add(IdleTimeout))
	_, err := x.conn.Write(x.out.Bytes())
	x.out.Reset()
	return err
}

func (x *imapSession) caps() string {
	c := "IMAP4rev1 LITERAL+ SASL-IR ID IDLE MOVE NAMESPACE SPECIAL-USE UIDPLUS UNSELECT ENABLE CHILDREN"
	if !x.tls {
		return c + " STARTTLS LOGINDISABLED"
	}
	if x.user == nil {
		return c + " AUTH=PLAIN"
	}
	return c
}

func (x *imapSession) userName() string {
	if x.user == nil {
		return ""
	}
	return x.user.Name
}

func (x *imapSession) boxName() string {
	if x.box == nil {
		return ""
	}
	return x.box.Name
}

func (s *Server) serveIMAP(id uint64, c net.Conn, implicit bool) {
	x := &imapSession{s: s, id: id, conn: c, r: readerFor(c), tls: implicit}
	if tc, isTLS := c.(*tls.Conn); isTLS {
		_ = tc.SetDeadline(time.Now().Add(30 * time.Second))
		if err := tc.Handshake(); err != nil {
			s.logf("imaps session %d from %s: TLS handshake failed: %s", id, c.RemoteAddr(), handshakeError(err))
			return
		}
		_ = tc.SetDeadline(time.Time{})
	}
	if f := s.faults.Take("imap", "CONNECT", s.now()); f != nil {
		x.untagged("BYE %s", f.Text)
		_ = x.flush()
		x.record("", "CONNECT", "", result{status: "BYE", text: f.Text}, f)
		return
	}
	x.untagged("OK [CAPABILITY %s] %s %s ready (a test fake)", x.caps(), s.hostname, SimName)
	if x.flush() != nil {
		return
	}
	for !x.closed {
		segs, err := x.readCommand()
		if ce, ok := errors.AsType[*commandError](err); ok {
			if ce.closes {
				x.refuse(ce.start, "BYE", ce.msg)
				x.closeAfterAnswer()
				return
			}
			x.refuse(ce.start, "BAD", ce.msg)
			if x.flush() != nil {
				return
			}
			continue
		}
		if err != nil {
			if x.user != nil {
				s.logf("imap session %d: %s disconnected", id, x.user.Name)
			}
			return
		}
		x.handle(segs)
		if x.flush() != nil {
			return
		}
	}
}

func (x *imapSession) closeAfterAnswer() {
	if x.flush() != nil {
		return
	}
	if c, ok := x.conn.(interface{ CloseWrite() error }); ok && c.CloseWrite() == nil {
		_ = x.conn.SetReadDeadline(time.Now().Add(closingTime))
		_, _ = io.CopyN(io.Discard, x.r, closingBytes)
	}
}

func (x *imapSession) refuse(start, status, why string) {
	tag, _, _ := strings.Cut(start, " ")
	if status == "BYE" || !validTag(tag) {
		x.untagged("%s %s", status, why)
	} else {
		x.raw(tag + " " + status + " " + why + "\r\n")
	}
	cmd := commandName(start)
	if cmd == "" {
		tag = ""
	}
	x.record(tag, cmd, redact.Mark, result{status: status, text: why}, nil)
}

func commandName(start string) string {
	f := strings.Fields(strings.ToUpper(start))
	switch {
	case len(f) < 2 || !validTag(f[0]):
		return ""
	case f[1] == "UID" && len(f) > 2 && slices.Contains(uidCommands, f[2]):
		return "UID " + f[2]
	case f[1] == "UID" || isCommand(f[1]):
		return f[1]
	}
	return ""
}

func isCommand(name string) bool {
	return name != "CONNECT" && slices.Contains(IMAPCommands, name)
}

func (x *imapSession) record(tag, cmd, args string, res result, fault *Fault) {
	text := res.text
	if res.code != "" {
		text = "[" + res.code + "] " + text
	}
	user := x.userName()
	if user == "" && cmd == "LOGIN" {
		if u, _, found := strings.Cut(args, " "); found {
			user = strings.Trim(u, `"`)
		}
	}
	c := &Command{At: x.s.stamp(), Session: x.id, User: user, TLS: x.tls, Tag: tag, Command: cmd, Args: args, Mailbox: x.boxName(), Status: res.status, Text: text, Fault: fault != nil, FaultID: fault.id()}
	seq := x.s.journal.AddCommand(c)
	if cmd == "" {
		cmd = "a command"
	}
	switch {
	case fault != nil:
		x.s.logf("imap #%d session %d: %s answered %s %s (fault)", seq, x.id, cmd, res.status, res.text)
	case res.status != "OK":
		x.s.logf("imap #%d session %d: %s answered %s %s", seq, x.id, cmd, res.status, text)
	case cmd == "LOGIN" || cmd == "AUTHENTICATE":
		x.s.logf("imap #%d session %d: %s logged in", seq, x.id, user)
	}
}

func (x *imapSession) handle(segs []segment) {
	start := segs[0].text
	tag, _, _ := strings.Cut(start, " ")
	nodes, err := parseNodes(segs)
	if err != nil {
		x.refuse(start, "BAD", err.Error())
		return
	}
	if len(nodes) < 2 || nodes[0].kind != tokAtom || nodes[1].kind != tokAtom || !validTag(tag) {
		x.refuse(start, "BAD", "a command is a tag and a command name")
		return
	}
	cmd := strings.ToUpper(nodes[1].s)
	rest := nodes[2:]
	uid := false
	if cmd == "UID" {
		if len(rest) == 0 || rest[0].kind != tokAtom {
			x.refuse(start, "BAD", "UID needs a command")
			return
		}
		uid = true
		cmd = strings.ToUpper(rest[0].s)
		rest = rest[1:]
		if !slices.Contains(uidCommands, cmd) {
			x.refuse(start, "BAD", "UID goes with "+strings.Join(uidCommands, ", "))
			return
		}
	}
	if !isCommand(cmd) {
		x.refuse(start, "BAD", "unknown command; "+SimName+" speaks IMAP4rev1")
		return
	}
	logged := cmd
	if uid {
		logged = "UID " + cmd
	}
	args := logArgs(segs, cmd, rest)
	if f := x.s.faults.Take("imap", cmd, x.s.now()); f != nil {
		res := result{status: f.Answer, text: f.Text}
		if f.Answer == "BYE" {
			x.untagged("BYE %s", f.Text)
			x.closed = true
		} else {
			x.raw(tag + " " + f.Answer + " " + f.Text + "\r\n")
		}
		x.record(tag, logged, args, res, f)
		return
	}
	var res result
	switch cmd {
	case "AUTHENTICATE":
		res = x.authenticate(rest)
	case "STARTTLS":
		res = x.starttls(tag)
		if res.status == "" {
			x.record(tag, logged, args, ok("Begin TLS negotiation now"), nil)
			return
		}
	case "IDLE":
		res = x.idle()
	default:
		x.s.store.Lock()
		res = x.dispatch(cmd, uid, rest)
		x.sync(!(cmd == "FETCH" || cmd == "STORE" || cmd == "SEARCH") || uid)
		x.s.store.Unlock()
	}
	if res.status == "BYE" {
		x.closed = true
		res.status = "OK"
	}
	line := tag + " " + res.status
	if res.code != "" {
		line += " [" + res.code + "]"
	}
	x.raw(line + " " + res.text + "\r\n")
	x.record(tag, logged, args, res, nil)
}

var tagRE = regexp.MustCompile(`^[!#$&',\-./0-9:;<=>?@A-Z\[^_` + "`" + `a-z|}~]{1,64}$`)

func validTag(t string) bool { return tagRE.MatchString(t) }

func (x *imapSession) dispatch(cmd string, uid bool, a []node) result {
	switch cmd {
	case "CAPABILITY":
		x.untagged("CAPABILITY %s", x.caps())
		return ok("CAPABILITY completed")
	case "NOOP":
		return ok("NOOP completed")
	case "LOGOUT":
		x.untagged("BYE %s logging out", SimName)
		return result{status: "BYE", text: "LOGOUT completed"}
	case "ID":
		x.untagged(`ID ("name" "%s" "version" "%s")`, SimName, x.s.version)
		return ok("ID completed")
	case "LOGIN":
		return x.login(a)
	}
	if x.user == nil {
		return bad("%s needs a logged-in session; LOGIN or AUTHENTICATE first", cmd)
	}
	switch cmd {
	case "ENABLE":
		x.untagged("ENABLED")
		return ok("ENABLE completed")
	case "NAMESPACE":
		x.untagged(`NAMESPACE (("" "/")) NIL NIL`)
		return ok("NAMESPACE completed")
	case "SELECT", "EXAMINE":
		return x.selectBox(a, cmd == "EXAMINE")
	case "LIST", "LSUB":
		return x.list(cmd, a)
	case "STATUS":
		return x.status(a)
	case "APPEND":
		return x.appendMessage(a)
	case "CREATE":
		if n, isStr := first(a); isStr && x.s.store.BoxLocked(x.user.Name, n) != nil {
			return noCode("ALREADYEXISTS", "the folder exists")
		}
		return noCode("CANNOT", SimName+"'s folders come from its configuration; list the folder there")
	case "DELETE", "RENAME":
		return noCode("CANNOT", SimName+"'s folders come from its configuration and can't be deleted or renamed")
	case "SUBSCRIBE", "UNSUBSCRIBE":
		return ok(cmd + " completed")
	}
	if x.box == nil {
		return bad("%s needs a selected folder; SELECT or EXAMINE first", cmd)
	}
	switch cmd {
	case "CHECK":
		return ok("CHECK completed")
	case "CLOSE":
		if !x.readOnly {
			x.s.store.RemoveLocked(x.box, func(m *Message) bool { return !m.HasFlag(`\Deleted`) })
		}
		x.box, x.view = nil, nil
		return ok("CLOSE completed")
	case "UNSELECT":
		x.box, x.view = nil, nil
		return ok("UNSELECT completed")
	case "EXPUNGE":
		return x.expunge(uid, a)
	case "SEARCH":
		return x.search(uid, a)
	case "FETCH":
		return x.fetch(uid, a)
	case "STORE":
		return x.store(uid, a)
	}
	return x.copyMove(cmd, uid, a)
}

func first(a []node) (string, bool) {
	if len(a) == 0 {
		return "", false
	}
	return a[0].str()
}

func (x *imapSession) sync(expunge bool) {
	if x.box == nil {
		return
	}
	present := make(map[uint64]bool, len(x.box.Messages))
	for _, m := range x.box.Messages {
		present[m.ID] = true
	}
	if expunge {
		for i, v := range slices.Backward(x.view) {
			if !present[v.ID] {
				x.untagged("%d EXPUNGE", i+1)
				x.view = append(x.view[:i:i], x.view[i+1:]...)
			}
		}
	}
	in := make(map[uint64]bool, len(x.view))
	for _, m := range x.view {
		in[m.ID] = true
	}
	added := false
	for _, m := range x.box.Messages {
		if !in[m.ID] {
			x.view = append(x.view, m)
			added = true
		}
	}
	if added {
		x.untagged("%d EXISTS", len(x.view))
	}
}

func (x *imapSession) login(a []node) result {
	if x.user != nil {
		return bad("already logged in")
	}
	if !x.tls {
		return noCode("PRIVACYREQUIRED", "LOGIN needs TLS; send STARTTLS first")
	}
	if len(a) != 2 {
		return bad("LOGIN takes a user name and a password")
	}
	name, ok1 := a[0].str()
	pw, ok2 := a[1].str()
	if !ok1 || !ok2 {
		return bad("LOGIN takes a user name and a password")
	}
	u := x.s.authenticate(name, []byte(pw))
	if u == nil {
		return noCode("AUTHENTICATIONFAILED", "Invalid credentials")
	}
	x.user = u
	return okCode("CAPABILITY "+x.caps(), "LOGIN completed")
}

func (x *imapSession) authenticate(a []node) result {
	if x.user != nil {
		return bad("already logged in")
	}
	if !x.tls {
		return noCode("PRIVACYREQUIRED", "AUTHENTICATE needs TLS; send STARTTLS first")
	}
	if len(a) == 0 || len(a) > 2 {
		return bad("AUTHENTICATE takes a mechanism and an optional initial response")
	}
	mech, _ := a[0].str()
	if !strings.EqualFold(mech, "PLAIN") {
		return noCode("CANNOT", "the sim takes AUTHENTICATE PLAIN")
	}
	resp := ""
	if len(a) == 2 {
		resp, _ = a[1].str()
	} else {
		x.raw("+ \r\n")
		if err := x.flush(); err != nil {
			x.closed = true
			return bad("connection lost")
		}
		_ = x.conn.SetReadDeadline(x.deadline())
		line, err := readLine(x.r, maxIMAPLine)
		if err != nil {
			x.closed = true
			return bad("connection lost")
		}
		resp = line
	}
	if resp == "*" {
		return bad("AUTHENTICATE cancelled")
	}
	if resp == "=" {
		resp = ""
	}
	dec, err := base64.StdEncoding.DecodeString(resp)
	if err != nil {
		return bad("the response isn't base64")
	}
	parts := bytes.Split(dec, []byte{0})
	if len(parts) != 3 {
		return bad("PLAIN takes authzid NUL authcid NUL password")
	}
	u := x.s.authenticate(string(parts[1]), parts[2])
	if u == nil {
		x.user = nil
		return noCode("AUTHENTICATIONFAILED", "Invalid credentials")
	}
	x.user = u
	return okCode("CAPABILITY "+x.caps(), "AUTHENTICATE completed")
}

func (x *imapSession) starttls(tag string) result {
	if x.tls {
		return bad("TLS is already active")
	}
	if x.r.Buffered() > 0 {
		x.closed = true
		return bad("data after STARTTLS; the connection is closed")
	}
	x.raw(tag + " OK Begin TLS negotiation now\r\n")
	if x.flush() != nil {
		x.closed = true
		return result{}
	}
	tc := tls.Server(x.conn, x.s.tls)
	_ = tc.SetDeadline(time.Now().Add(30 * time.Second))
	if err := tc.Handshake(); err != nil {
		x.s.logf("imap session %d from %s: STARTTLS handshake failed: %s", x.id, x.conn.RemoteAddr(), handshakeError(err))
		x.closed = true
		return result{}
	}
	_ = tc.SetDeadline(time.Time{})
	x.conn, x.r, x.tls = tc, readerFor(tc), true
	return result{}
}

func mailboxArg(a node) (string, bool) {
	s, isStr := a.str()
	if !isStr {
		return "", false
	}
	if strings.EqualFold(s, "INBOX") {
		return "INBOX", true
	}
	return s, true
}

func (x *imapSession) selectBox(a []node, readOnly bool) result {
	x.box, x.view = nil, nil
	if len(a) < 1 {
		return bad("SELECT and EXAMINE take a folder name")
	}
	name, isStr := mailboxArg(a[0])
	if !isStr {
		return bad("SELECT and EXAMINE take a folder name")
	}
	b := x.s.store.BoxLocked(x.user.Name, name)
	if b == nil {
		return noCode("NONEXISTENT", fmt.Sprintf("%s has no folder %q", x.user.Name, name))
	}
	x.box, x.readOnly = b, readOnly
	x.view = append([]*Message(nil), b.Messages...)
	x.untagged(`FLAGS (\Answered \Flagged \Deleted \Seen \Draft)`)
	if readOnly {
		x.untagged(`OK [PERMANENTFLAGS ()] No permanent flags permitted`)
	} else {
		x.untagged(`OK [PERMANENTFLAGS (\Answered \Flagged \Deleted \Seen \Draft \*)] Flags permitted`)
	}
	x.untagged("%d EXISTS", len(x.view))
	x.untagged("0 RECENT")
	for i, m := range x.view {
		if !m.HasFlag(`\Seen`) {
			x.untagged("OK [UNSEEN %d] First unseen", i+1)
			break
		}
	}
	x.untagged("OK [UIDVALIDITY %d] UIDs valid", b.UIDValidity)
	x.untagged("OK [UIDNEXT %d] Predicted next UID", b.UIDNext)
	if readOnly {
		return okCode("READ-ONLY", "EXAMINE completed")
	}
	return okCode("READ-WRITE", "SELECT completed")
}

func listPattern(ref, pat string) *regexp.Regexp {
	full := ref + pat
	var b strings.Builder
	b.WriteString("^")
	for _, r := range full {
		switch r {
		case '*':
			b.WriteString(".*")
		case '%':
			b.WriteString("[^/]*")
		default:
			b.WriteString(regexp.QuoteMeta(string(r)))
		}
	}
	b.WriteString("$")
	return regexp.MustCompile(b.String())
}

func (x *imapSession) list(cmd string, a []node) result {
	specialOnly := false
	if len(a) > 0 && a[0].kind == tokList {
		for _, o := range a[0].list {
			if o.isAtom("SPECIAL-USE") {
				specialOnly = true
			}
		}
		a = a[1:]
	}
	if len(a) < 2 {
		return bad("%s takes a reference and a folder pattern", cmd)
	}
	ref, isStr := a[0].str()
	if !isStr {
		return bad("%s takes a reference and a folder pattern", cmd)
	}
	var pats []string
	if a[1].kind == tokList {
		for _, p := range a[1].list {
			s, _ := p.str()
			pats = append(pats, s)
		}
	} else {
		p, _ := a[1].str()
		pats = []string{p}
	}
	if len(pats) == 1 && pats[0] == "" {
		x.untagged(`%s (\Noselect) "/" ""`, cmd)
		return ok(cmd + " completed")
	}
	boxes := x.s.store.BoxesLocked(x.user.Name)
	for _, b := range boxes {
		matched := false
		for _, p := range pats {
			name := b.Name
			if strings.EqualFold(name, "INBOX") && strings.EqualFold(ref+p, "INBOX") {
				matched = true
			}
			if listPattern(ref, p).MatchString(name) {
				matched = true
			}
		}
		if !matched || specialOnly && b.SpecialUse == "" {
			continue
		}
		attrs := []string{`\HasNoChildren`}
		for _, o := range boxes {
			if strings.HasPrefix(o.Name, b.Name+"/") {
				attrs[0] = `\HasChildren`
			}
		}
		if b.SpecialUse != "" {
			attrs = append(attrs, b.SpecialUse)
		}
		x.untagged(`%s (%s) "/" %s`, cmd, strings.Join(attrs, " "), quote(b.Name))
	}
	return ok(cmd + " completed")
}

func (x *imapSession) status(a []node) result {
	if len(a) != 2 || a[1].kind != tokList {
		return bad("STATUS takes a folder name and a list of items")
	}
	name, isStr := mailboxArg(a[0])
	if !isStr {
		return bad("STATUS takes a folder name")
	}
	b := x.s.store.BoxLocked(x.user.Name, name)
	if b == nil {
		return noCode("NONEXISTENT", fmt.Sprintf("%s has no folder %q", x.user.Name, name))
	}
	var parts []string
	for _, it := range a[1].list {
		item := strings.ToUpper(it.s)
		switch item {
		case "MESSAGES":
			parts = append(parts, fmt.Sprintf("MESSAGES %d", len(b.Messages)))
		case "RECENT":
			parts = append(parts, "RECENT 0")
		case "UIDNEXT":
			parts = append(parts, fmt.Sprintf("UIDNEXT %d", b.UIDNext))
		case "UIDVALIDITY":
			parts = append(parts, fmt.Sprintf("UIDVALIDITY %d", b.UIDValidity))
		case "UNSEEN":
			parts = append(parts, fmt.Sprintf("UNSEEN %d", b.Unseen()))
		default:
			return bad("STATUS item %s is not MESSAGES, RECENT, UIDNEXT, UIDVALIDITY or UNSEEN", it.s)
		}
	}
	x.untagged("STATUS %s (%s)", quote(b.Name), strings.Join(parts, " "))
	return ok("STATUS completed")
}

func parseFlags(n node) ([]string, error) {
	var list []node
	if n.kind == tokList {
		list = n.list
	} else {
		list = []node{n}
	}
	var out []string
	for _, f := range list {
		if f.kind != tokAtom {
			return nil, errors.New("a flag is an atom")
		}
		name := f.s
		for _, sf := range SystemFlags {
			if strings.EqualFold(sf, name) {
				name = sf
			}
		}
		if strings.EqualFold(name, `\Recent`) {
			continue
		}
		if why := CheckFlag(name); why != "" {
			return nil, errors.New(why)
		}
		out = append(out, name)
	}
	return out, nil
}

func (x *imapSession) appendMessage(a []node) result {
	if len(a) < 2 {
		return bad("APPEND takes a folder name, optional flags and date, and the message as a literal")
	}
	name, isStr := mailboxArg(a[0])
	if !isStr {
		return bad("APPEND takes a folder name")
	}
	msg := a[len(a)-1]
	if msg.kind != tokLiteral {
		return bad("APPEND takes the message as a literal")
	}
	var flags []string
	date := x.s.now().UTC().Truncate(time.Second)
	for _, o := range a[1 : len(a)-1] {
		switch {
		case o.kind == tokList:
			f, err := parseFlags(o)
			if err != nil {
				return bad("%v", err)
			}
			flags = f
		case o.kind == tokQuoted:
			t, err := time.Parse(internalDate, o.s)
			if err != nil {
				return bad("APPEND's date %q isn't dd-Mon-yyyy hh:mm:ss +zzzz", o.s)
			}
			date = t
		default:
			return bad("APPEND takes flags in parentheses and a quoted date")
		}
	}
	b := x.s.store.BoxLocked(x.user.Name, name)
	if b == nil {
		return noCode("TRYCREATE", fmt.Sprintf("%s has no folder %q", x.user.Name, name))
	}
	m, err := x.s.store.AppendLocked(b, normalizeCRLF([]byte(msg.s)), flags, date, "")
	if err != nil {
		return no(err.Error())
	}
	return okCode(fmt.Sprintf("APPENDUID %d %d", b.UIDValidity, m.UID), "APPEND completed")
}

const lastNumber = uint64(math.MaxUint32) + 1

type seqRange struct{ lo, hi uint64 }

func parseSet(s string) ([]seqRange, error) {
	var out []seqRange
	if s == "" {
		return nil, errors.New("an empty set")
	}
	for part := range strings.SplitSeq(s, ",") {
		lo, hi, isRange := strings.Cut(part, ":")
		a, err := setNumber(lo)
		if err != nil {
			return nil, err
		}
		b := a
		if isRange {
			if b, err = setNumber(hi); err != nil {
				return nil, err
			}
		}
		if a > b {
			a, b = b, a
		}
		out = append(out, seqRange{a, b})
	}
	return out, nil
}

func setNumber(s string) (uint64, error) {
	if s == "*" {
		return lastNumber, nil
	}
	n, err := nonZeroNumber(s)
	if err != nil {
		return 0, fmt.Errorf("%q is not a message number or *", s)
	}
	return uint64(n), nil
}

func inSet(set []seqRange, n, max uint32) bool {
	for _, r := range set {
		lo, hi := r.lo, r.hi
		if lo == lastNumber {
			lo = uint64(max)
		}
		if hi == lastNumber {
			hi = uint64(max)
		}
		if lo > hi {
			lo, hi = hi, lo
		}
		if uint64(n) >= lo && uint64(n) <= hi {
			return true
		}
	}
	return false
}

func (x *imapSession) selected(uid bool, setText string) ([]int, error) {
	set, err := parseSet(setText)
	if err != nil {
		return nil, err
	}
	var out []int
	var max uint32
	if len(x.view) > 0 {
		if uid {
			max = x.view[len(x.view)-1].UID
		} else {
			max = uint32(len(x.view))
		}
	}
	for i, m := range x.view {
		n := uint32(i + 1)
		if uid {
			n = m.UID
		}
		if inSet(set, n, max) {
			out = append(out, i)
		}
	}
	return out, nil
}

func uidSet(uids []uint32) string {
	slices.Sort(uids)
	var parts []string
	for i := 0; i < len(uids); {
		j := i
		for j+1 < len(uids) && uids[j+1] == uids[j]+1 {
			j++
		}
		if i == j {
			parts = append(parts, strconv.FormatUint(uint64(uids[i]), 10))
		} else {
			parts = append(parts, fmt.Sprintf("%d:%d", uids[i], uids[j]))
		}
		i = j + 1
	}
	return strings.Join(parts, ",")
}

func (x *imapSession) expunge(uid bool, a []node) result {
	if x.readOnly {
		return noCode("READ-ONLY", "the folder was opened with EXAMINE")
	}
	var only map[uint64]bool
	if uid {
		if len(a) != 1 || a[0].kind != tokAtom {
			return bad("UID EXPUNGE takes a UID set")
		}
		idx, err := x.selected(true, a[0].s)
		if err != nil {
			return bad("%v", err)
		}
		only = map[uint64]bool{}
		for _, i := range idx {
			only[x.view[i].ID] = true
		}
	}
	x.s.store.RemoveLocked(x.box, func(m *Message) bool {
		return !m.HasFlag(`\Deleted`) || only != nil && !only[m.ID]
	})
	return ok("EXPUNGE completed")
}

func (x *imapSession) store(uid bool, a []node) result {
	if len(a) < 3 || a[0].kind != tokAtom || a[1].kind != tokAtom {
		return bad("STORE takes a set, an item such as +FLAGS and flags")
	}
	if x.readOnly {
		return noCode("READ-ONLY", "the folder was opened with EXAMINE")
	}
	item := strings.ToUpper(a[1].s)
	silent := strings.HasSuffix(item, ".SILENT")
	item = strings.TrimSuffix(item, ".SILENT")
	mode := ""
	switch item {
	case "FLAGS":
	case "+FLAGS":
		mode = "+"
	case "-FLAGS":
		mode = "-"
	default:
		return bad("STORE item %s is not FLAGS, +FLAGS or -FLAGS", a[1].s)
	}
	flagNode := a[2]
	if len(a) > 3 {
		flagNode = node{kind: tokList, list: a[2:]}
	}
	flags, err := parseFlags(flagNode)
	if err != nil {
		return bad("%v", err)
	}
	idx, err := x.selected(uid, a[0].s)
	if err != nil {
		return bad("%v", err)
	}
	for _, i := range idx {
		m := x.view[i]
		switch mode {
		case "":
			m.Flags = nil
			for _, f := range flags {
				m.SetFlag(f, true)
			}
		case "+":
			for _, f := range flags {
				m.SetFlag(f, true)
			}
		case "-":
			for _, f := range flags {
				m.SetFlag(f, false)
			}
		}
		if silent {
			continue
		}
		extra := ""
		if uid {
			extra = fmt.Sprintf(" UID %d", m.UID)
		}
		x.untagged("%d FETCH (FLAGS (%s)%s)", i+1, strings.Join(m.Flags, " "), extra)
	}
	return ok("STORE completed")
}

func (x *imapSession) copyMove(cmd string, uid bool, a []node) result {
	if len(a) != 2 || a[0].kind != tokAtom {
		return bad("%s takes a set and a folder name", cmd)
	}
	if cmd == "MOVE" && x.readOnly {
		return noCode("READ-ONLY", "the folder was opened with EXAMINE")
	}
	name, isStr := mailboxArg(a[1])
	if !isStr {
		return bad("%s takes a folder name", cmd)
	}
	dst := x.s.store.BoxLocked(x.user.Name, name)
	if dst == nil {
		return noCode("TRYCREATE", fmt.Sprintf("%s has no folder %q", x.user.Name, name))
	}
	idx, err := x.selected(uid, a[0].s)
	if err != nil {
		return bad("%v", err)
	}
	if len(idx) == 0 {
		return ok(cmd + " completed (no messages)")
	}
	var src, dstUIDs []uint32
	moved := map[uint64]bool{}
	for _, i := range idx {
		m := x.view[i]
		n, err := x.s.store.AppendLocked(dst, m.Raw, m.Flags, m.Internal, m.Seed)
		if err != nil {
			return no(err.Error())
		}
		src = append(src, m.UID)
		dstUIDs = append(dstUIDs, n.UID)
		moved[m.ID] = true
	}
	code := fmt.Sprintf("COPYUID %d %s %s", dst.UIDValidity, uidSet(src), uidSet(dstUIDs))
	if cmd == "COPY" {
		return okCode(code, "COPY completed")
	}
	x.untagged("OK [%s] Moved", code)
	x.s.store.RemoveLocked(x.box, func(m *Message) bool { return !moved[m.ID] })
	return ok("MOVE completed")
}

func (x *imapSession) idle() result {
	if x.user == nil {
		return bad("IDLE needs a logged-in session")
	}
	x.s.store.Lock()
	x.sync(true)
	changed := x.s.store.changed
	x.s.store.Unlock()
	x.raw("+ idling\r\n")
	if x.flush() != nil {
		x.closed = true
		return bad("connection lost")
	}
	done := make(chan error, 1)
	go func() {
		_ = x.conn.SetReadDeadline(time.Now().Add(IdleLimit))
		line, err := readLine(x.r, maxIMAPLine)
		if err == nil && !strings.EqualFold(strings.TrimSpace(line), "DONE") {
			err = errors.New("the client sent another line")
		}
		done <- err
	}()
	for {
		select {
		case err := <-done:
			if err != nil {
				x.closed = true
				return bad("IDLE ended without DONE: %v", err)
			}
			return ok("IDLE terminated")
		case <-changed:
			x.s.store.Lock()
			x.sync(true)
			changed = x.s.store.changed
			x.s.store.Unlock()
			if x.flush() != nil {
				x.closed = true
				return bad("connection lost")
			}
		}
	}
}
