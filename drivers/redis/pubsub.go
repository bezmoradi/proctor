package redis

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/redis/go-redis/v9"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/onejson"
)

const shutWait = 2 * time.Second

type subscribeArgs struct {
	Channels []string `json:"channels"`
	Patterns []string `json:"patterns"`
}

type messagesArgs struct {
	TextContains string `json:"text_contains"`
}

type message struct {
	payload string
	entry   map[string]any
}

type subscription struct {
	ps       *redis.PubSub
	what     string
	where    string
	scrub    func(string) string
	done     chan struct{}
	once     sync.Once
	mu       sync.Mutex
	closing  bool
	messages []message
	bytes    int
	overflow string
	closed   string
}

func (s *subscription) keep(m *redis.Message) {
	entry := map[string]any{"channel": m.Channel}
	if m.Pattern != "" {
		entry["pattern"] = m.Pattern
	}
	if utf8.ValidString(m.Payload) {
		entry["text"] = m.Payload
		if j, err := onejson.Decode([]byte(m.Payload)); err == nil {
			entry["json"] = j
		}
	} else {
		entry["base64"] = base64.StdEncoding.EncodeToString([]byte(m.Payload))
	}
	size := len(m.Payload)
	if b, err := json.Marshal(entry); err != nil {
		size = MaxKept + 1
	} else {
		size = max(size, len(b)+1)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.overflow != "":
	case len(s.messages) >= MaxMessages:
		s.overflow = fmt.Sprintf("more than %d messages arrived, and the subscription keeps the first %d; later messages were left out", MaxMessages, MaxMessages)
	case s.bytes+size > MaxKept:
		s.overflow = fmt.Sprintf("the messages that arrived pass %d MiB, and the subscription keeps the first %d messages, %d bytes in the fact; later messages were left out", MaxKept>>20, len(s.messages), s.bytes)
	default:
		s.messages = append(s.messages, message{payload: m.Payload, entry: entry})
		s.bytes += size
	}
}

func (s *subscription) read() {
	defer close(s.done)
	for {
		msg, err := s.ps.Receive(context.Background())
		s.mu.Lock()
		closing := s.closing
		s.mu.Unlock()
		if closing {
			return
		}
		if err != nil {
			s.lost(fmt.Sprintf("the connection to %s failed (%s)", s.where, s.scrub(err.Error())))
			return
		}
		switch m := msg.(type) {
		case *redis.Message:
			s.keep(m)
		case *redis.Subscription:
			s.lost(fmt.Sprintf("the server sent %s %s again, so the connection to %s was opened again", strings.ToUpper(m.Kind), m.Channel, s.where))
			return
		}
	}
}

func (s *subscription) lost(why string) {
	s.mu.Lock()
	s.closed = why + "; messages published after that weren't received"
	if s.overflow == "" {
		s.overflow = "the subscription stopped receiving: " + s.closed
	}
	s.closing = true
	s.mu.Unlock()
	_ = s.ps.Close()
}

func (s *subscription) shut() {
	s.once.Do(func() {
		s.mu.Lock()
		already := s.closing
		s.closing = true
		s.mu.Unlock()
		if !already {
			_ = s.ps.Close()
		}
		select {
		case <-s.done:
		case <-time.After(shutWait):
		}
	})
}

func (d *Driver) subscribe(ctx context.Context, p protocol.CallParams, start time.Time) (protocol.CallResult, error) {
	var a subscribeArgs
	if err := protocol.Decode(p.Args, &a); err != nil {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "subscribe: %v", err)
	}
	if err := d.checkSubscribe(a); err != nil {
		return protocol.CallResult{}, err
	}
	d.mu.Lock()
	open := len(d.subs)
	d.mu.Unlock()
	if open >= MaxOpen {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%d subscriptions are open, the most the redis driver keeps at once; each closes at the end of its scenario", open)
	}
	var sent []string
	if len(a.Channels) > 0 {
		sent = append(sent, "SUBSCRIBE "+strings.Join(a.Channels, " "))
	}
	if len(a.Patterns) > 0 {
		sent = append(sent, "PSUBSCRIBE "+strings.Join(a.Patterns, " "))
	}
	what := strings.Join(sent, "; ")
	ps := d.client.Subscribe(ctx)
	s := &subscription{ps: ps, what: what, where: d.conn.where(), scrub: d.conn.scrub, done: make(chan struct{})}
	fail := func(err error) (protocol.CallResult, error) {
		_ = ps.Close()
		return protocol.CallResult{}, d.subscribeError(ctx, err, what)
	}
	if len(a.Channels) > 0 {
		if err := ps.Subscribe(ctx, a.Channels...); err != nil {
			return fail(err)
		}
	}
	if len(a.Patterns) > 0 {
		if err := ps.PSubscribe(ctx, a.Patterns...); err != nil {
			return fail(err)
		}
	}
	for confirmed := 0; confirmed < len(a.Channels)+len(a.Patterns); {
		msg, err := ps.Receive(ctx)
		if err != nil {
			return fail(err)
		}
		switch m := msg.(type) {
		case *redis.Subscription:
			confirmed++
		case *redis.Message:
			s.keep(m)
		}
	}
	go s.read()
	d.mu.Lock()
	d.next++
	id := fmt.Sprintf("sub-%d", d.next)
	d.subs[id] = s
	d.mu.Unlock()
	fact := map[string]any{"subscribed": true, "channels": textValues(a.Channels), "patterns": textValues(a.Patterns)}
	return protocol.CallResult{
		Fact:   fact,
		Handle: id,
		Evidence: protocol.Evidence{
			Summary:        fmt.Sprintf("%s on %s -> subscribed as %s", what, d.conn.where(), id),
			RequestExcerpt: strings.Join(sent, "\n"),
			DurationMS:     time.Since(start).Milliseconds(),
		},
	}, nil
}

func textValues(list []string) []any {
	out := make([]any, len(list))
	for i, s := range list {
		out[i] = s
	}
	return out
}

func (d *Driver) checkSubscribe(a subscribeArgs) error {
	refuse := func(format string, args ...any) error {
		return protocol.Lastingf(protocol.CauseInvalidRequest, format, args...)
	}
	total := len(a.Channels) + len(a.Patterns)
	if total == 0 || total > MaxChannels {
		return refuse("subscribe takes 1 to %d channels and patterns together, and got %d, so nothing is subscribed (%s)", MaxChannels, total, ruleArgs)
	}
	check := func(name string, list []string, isGlob bool) error {
		seen := map[string]int{}
		for i, s := range list {
			at := fmt.Sprintf("%s[%d]", name, i)
			if j, dup := seen[s]; dup {
				return refuse("%s, with the saved values inserted, is %s[%d] (%s), so nothing is subscribed (%s)", at, name, j, s, ruleArgs)
			}
			seen[s] = i
			if s == "" || strings.ContainsFunc(s, unicode.IsControl) {
				return refuse("%s, with the saved values inserted, is empty or holds a control character, so nothing is subscribed (%s)", at, ruleArgs)
			}
			if !isGlob {
				if !allows(d.channels, s) {
					return refuse("channel %q, with the saved values inserted, isn't inside the policy's channel patterns (%s), so nothing is subscribed; insert values that keep it inside them (%s)", s, d.channelText(), rulePolicy)
				}
				continue
			}
			g, err := parseGlob(s)
			if err != nil {
				return refuse("pattern %q, with the saved values inserted, isn't a valid pattern: every [ needs its ], so nothing is subscribed; insert values without [ or ] (%s)", s, ruleArgs)
			}
			if len(covering(d.channels, g)) == 0 {
				return refuse("pattern %q, with the saved values inserted, can match channels outside the policy's channel patterns (%s), so nothing is subscribed; insert values that keep it inside them (%s)", s, d.channelText(), rulePolicy)
			}
		}
		return nil
	}
	if err := check("channels", a.Channels, false); err != nil {
		return err
	}
	return check("patterns", a.Patterns, true)
}

func (d *Driver) subscribeError(ctx context.Context, err error, what string) *protocol.Error {
	if msg, ok := serverError(err); ok && strings.HasPrefix(msg, "NOPERM") {
		return protocol.Lastingf(protocol.CauseQueryError, "%s on %s: the user may not subscribe there: %s. Grant it +subscribe for channels and +psubscribe for patterns, and the channels with &<pattern> (Redis 6.2 or later); a PSUBSCRIBE pattern must be one of the user's & patterns as written, such as ACL SETUSER <name> resetchannels &orders.* +subscribe +psubscribe", what, d.conn.where(), d.conn.scrub(msg))
	}
	return d.conn.classify(ctx, err, what+" on "+d.conn.where())
}

func (d *Driver) messages(p protocol.CallParams, start time.Time) (protocol.CallResult, error) {
	if p.Handle == "" {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "messages needs a handle from %s.%s", Name, OpSubscribe)
	}
	d.mu.Lock()
	s, ok := d.subs[p.Handle]
	d.mu.Unlock()
	if !ok {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "the redis driver has no open subscription %q", p.Handle)
	}
	var a messagesArgs
	if p.Args != nil {
		if err := protocol.Decode(p.Args, &a); err != nil {
			return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "messages: %v", err)
		}
	}
	s.mu.Lock()
	kept := append([]message(nil), s.messages...)
	overflow, closed := s.overflow, s.closed
	s.mu.Unlock()
	list := make([]any, 0, len(kept))
	var sb strings.Builder
	for _, m := range kept {
		if a.TextContains != "" && !strings.Contains(m.payload, a.TextContains) {
			continue
		}
		if sb.Len() < excerptBytes {
			text, isText := m.entry["text"].(string)
			if !isText {
				text = "[" + fmt.Sprint(len(m.payload)) + " bytes that aren't UTF-8 text]"
			}
			fmt.Fprintf(&sb, "%s: %s\n", m.entry["channel"], text)
		}
		list = append(list, m.entry)
	}
	fact := map[string]any{"count": len(list), "messages": list, "overflow": overflow != "", "closed": closed != ""}
	if overflow != "" {
		fact["overflow_reason"] = overflow
	}
	if closed != "" {
		fact["close_reason"] = closed
	}
	got := "received"
	if overflow != "" {
		got = "kept"
	}
	summary := fmt.Sprintf("messages on %s (%s): %d %s", p.Handle, s.what, len(kept), got)
	if a.TextContains != "" {
		summary += fmt.Sprintf(", %d holding %q", len(list), a.TextContains)
	}
	if closed != "" {
		summary += ", closed"
	}
	if overflow != "" {
		summary += " (overflow)"
	}
	excerpt := sb.String()
	if len(excerpt) > excerptBytes {
		excerpt = strings.ToValidUTF8(excerpt[:excerptBytes], "") + "..."
	}
	return protocol.CallResult{Fact: fact, Evidence: protocol.Evidence{
		Summary:         summary,
		ResponseExcerpt: excerpt,
		DurationMS:      time.Since(start).Milliseconds(),
	}}, nil
}
