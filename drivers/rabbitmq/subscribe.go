package rabbitmq

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/bezmoradi/proctor/protocol"
)

type subscribeArgs struct {
	Exchange   string `json:"exchange"`
	RoutingKey string `json:"routing_key"`
}

type messagesArgs struct {
	TextContains string `json:"text_contains"`
}

type message struct {
	body  []byte
	entry map[string]any
}

type subscription struct {
	d        *Driver
	ch       *amqp.Channel
	queue    string
	what     string
	done     chan struct{}
	once     sync.Once
	err      error
	mu       sync.Mutex
	closing  bool
	messages []message
	bytes    int
	overflow string
	closed   string
}

func (d *Driver) subscribe(ctx context.Context, p protocol.CallParams, start time.Time) (protocol.CallResult, error) {
	var a subscribeArgs
	if err := protocol.Decode(p.Args, &a); err != nil {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "subscribe: %v", err)
	}
	refuse := func(format string, args ...any) (protocol.CallResult, error) {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, format, args...)
	}
	switch {
	case a.Exchange == "" || a.Exchange == DefaultName:
		return refuse("%s (%s)", errDefaultBind, ruleArgs)
	case !d.pol.has(d.pol.bindX, a.Exchange):
		return refuse("exchange %q isn't in the policy's %s (%s), so nothing is bound (%s)", a.Exchange, keyBindX, listText(d.pol.bindX), rulePolicy)
	case strings.ContainsFunc(a.RoutingKey, unicode.IsControl) || len(a.RoutingKey) > MaxKey:
		return refuse("routing_key, with the saved values inserted, holds a control character or is longer than %d bytes, so nothing is bound (%s)", MaxKey, ruleArgs)
	}
	d.mu.Lock()
	open := len(d.subs)
	d.mu.Unlock()
	if open >= MaxOpen {
		return refuse("%d subscriptions are open, the most the rabbitmq driver keeps at once; each closes at the end of its scenario", open)
	}
	what := fmt.Sprintf("exchange %s with routing key %q", a.Exchange, a.RoutingKey)
	c, err := d.connection(ctx)
	if err != nil {
		return protocol.CallResult{}, d.conn.classify(ctx, err, "subscribe to "+what+": connecting to "+d.conn.where())
	}
	ch, err := c.Channel()
	if err != nil {
		return protocol.CallResult{}, d.conn.classify(ctx, err, "subscribe to "+what+": opening a channel")
	}
	fail := func(step string, err error) (protocol.CallResult, error) {
		go closeQuietly(ch)
		if code(err) == amqp.AccessRefused {
			return protocol.CallResult{}, protocol.Lastingf(protocol.CauseQueryError, "subscribe to %s: %s: RabbitMQ refused it (%s); user %s needs configure, write and read permission on the queues RabbitMQ names for it (amq.gen-...) and read permission on exchange %s, as %s grants", what, step, d.conn.scrub(err.Error()), d.conn.user, a.Exchange, d.conn.grant)
		}
		if code(err) == amqp.NotFound {
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseQueryError, "subscribe to %s: %s: exchange %s doesn't exist (%s)", what, step, a.Exchange, d.conn.scrub(err.Error()))
		}
		return protocol.CallResult{}, d.conn.classify(ctx, err, "subscribe to "+what+": "+step)
	}
	var q amqp.Queue
	if err := await(ctx, ch, func() error {
		var err error
		q, err = ch.QueueDeclare("", false, true, true, false, amqp.Table{"x-queue-type": "classic"})
		return err
	}); err != nil {
		return fail("declaring its queue", err)
	}
	if err := await(ctx, ch, func() error { return ch.QueueBind(q.Name, a.RoutingKey, a.Exchange, false, nil) }); err != nil {
		return fail("binding queue "+q.Name, err)
	}
	closes := ch.NotifyClose(make(chan *amqp.Error, 1))
	cancels := ch.NotifyCancel(make(chan string, 1))
	var deliveries <-chan amqp.Delivery
	if err := await(ctx, ch, func() error {
		var err error
		deliveries, err = ch.Consume(q.Name, "", true, true, false, false, nil)
		return err
	}); err != nil {
		return fail("consuming queue "+q.Name, err)
	}
	s := &subscription{d: d, ch: ch, queue: q.Name, what: what, done: make(chan struct{})}
	go s.read(deliveries, closes, cancels)
	d.mu.Lock()
	d.next++
	id := fmt.Sprintf("sub-%d", d.next)
	d.subs[id] = s
	d.mu.Unlock()
	fact := map[string]any{"subscribed": true, "exchange": a.Exchange, "routing_key": a.RoutingKey}
	return protocol.CallResult{
		Fact:   fact,
		Handle: id,
		Evidence: protocol.Evidence{
			Summary:        fmt.Sprintf("bound queue %s (exclusive, auto-delete) to %s on %s -> subscribed as %s", q.Name, what, d.conn.where(), id),
			RequestExcerpt: fmt.Sprintf("queue.declare exclusive auto-delete\nqueue.bind %s %q\nbasic.consume no-ack", a.Exchange, a.RoutingKey),
			DurationMS:     time.Since(start).Milliseconds(),
		},
	}, nil
}

func (s *subscription) read(deliveries <-chan amqp.Delivery, closes chan *amqp.Error, cancels chan string) {
	defer close(s.done)
	for {
		select {
		case m, ok := <-deliveries:
			if !ok {
				s.lost(closes, "")
				return
			}
			s.keep(m)
		case _, ok := <-cancels:
			if ok {
				s.drain(deliveries)
				s.lost(closes, "RabbitMQ cancelled the consumer, as it does when the queue is deleted")
				return
			}
			cancels = nil
		}
	}
}

func (s *subscription) drain(deliveries <-chan amqp.Delivery) {
	for {
		select {
		case m, ok := <-deliveries:
			if !ok {
				return
			}
			s.keep(m)
		default:
			return
		}
	}
}

func (s *subscription) lost(closes chan *amqp.Error, why string) {
	if why == "" {
		why = "the channel closed"
		select {
		case e, ok := <-closes:
			if ok && e != nil {
				why = fmt.Sprintf("the channel closed (%d %s)", e.Code, s.d.conn.scrub(e.Reason))
			}
		case <-time.After(100 * time.Millisecond):
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return
	}
	s.closed = why + "; messages published after that weren't received"
	if s.overflow == "" {
		s.overflow = "the subscription stopped receiving: " + s.closed
	}
	s.closing = true
}

func (s *subscription) shut() error {
	s.once.Do(func() {
		s.mu.Lock()
		already := s.closing
		s.closing = true
		s.mu.Unlock()
		if already || s.ch.IsClosed() {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), shutWait)
		defer cancel()
		err := await(ctx, s.ch, func() error {
			_, err := s.ch.QueueDelete(s.queue, false, false, false)
			return err
		})
		if cerr := await(ctx, s.ch, s.ch.Close); err == nil && cerr != nil && !errors.Is(cerr, amqp.ErrClosed) {
			err = cerr
		}
		if err != nil && !errors.Is(err, amqp.ErrClosed) && !s.d.connClosed() {
			s.err = protocol.Errorf(protocol.CauseQueryError, "couldn't delete the subscription's queue %s: %s; it is exclusive, so RabbitMQ deletes it when the driver's connection closes", s.queue, s.d.conn.scrub(err.Error()))
		}
		select {
		case <-s.done:
		case <-time.After(shutWait):
		}
	})
	return s.err
}

func (d *Driver) connClosed() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.amqp == nil || d.amqp.IsClosed()
}

func (s *subscription) keep(m amqp.Delivery) {
	entry := map[string]any{
		"exchange":    m.Exchange,
		"routing_key": m.RoutingKey,
		"redelivered": m.Redelivered,
		"properties":  properties(m),
	}
	if utf8.Valid(m.Body) {
		entry["text"] = string(m.Body)
		if j, ok := parseJSON(m.Body); ok {
			entry["json"] = j
		}
	} else {
		entry["base64"] = base64.StdEncoding.EncodeToString(m.Body)
	}
	size := len(m.Body)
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
		s.messages = append(s.messages, message{body: m.Body, entry: entry})
		s.bytes += size
	}
}

func properties(m amqp.Delivery) map[string]any {
	out := map[string]any{}
	for name, v := range map[string]string{
		"content_type": m.ContentType, "content_encoding": m.ContentEncoding, "correlation_id": m.CorrelationId,
		"message_id": m.MessageId, "reply_to": m.ReplyTo, "type": m.Type, "app_id": m.AppId, "user_id": m.UserId, "expiration": m.Expiration,
	} {
		if v != "" {
			out[name] = v
		}
	}
	if m.DeliveryMode != 0 {
		out["delivery_mode"] = int64(m.DeliveryMode)
	}
	if m.Priority != 0 {
		out["priority"] = int64(m.Priority)
	}
	if !m.Timestamp.IsZero() {
		out["timestamp"] = m.Timestamp.UTC().Format(time.RFC3339)
	}
	if m.Headers != nil {
		out["headers"] = tableJSON(m.Headers, 0)
	}
	return out
}

func tableJSON(t amqp.Table, depth int) map[string]any {
	out := make(map[string]any, len(t))
	for k, v := range t {
		out[k] = valueJSON(v, depth+1)
	}
	return out
}

func valueJSON(v any, depth int) any {
	if depth > 16 {
		return "[nested too deep]"
	}
	switch x := v.(type) {
	case nil, bool, string:
		return x
	case int8:
		return json.Number(strconv.FormatInt(int64(x), 10))
	case int16:
		return json.Number(strconv.FormatInt(int64(x), 10))
	case int32:
		return json.Number(strconv.FormatInt(int64(x), 10))
	case int64:
		return json.Number(strconv.FormatInt(x, 10))
	case int:
		return json.Number(strconv.FormatInt(int64(x), 10))
	case uint8:
		return json.Number(strconv.FormatUint(uint64(x), 10))
	case uint16:
		return json.Number(strconv.FormatUint(uint64(x), 10))
	case uint32:
		return json.Number(strconv.FormatUint(uint64(x), 10))
	case uint64:
		return json.Number(strconv.FormatUint(x, 10))
	case float32:
		return floatJSON(float64(x), 32)
	case float64:
		return floatJSON(x, 64)
	case amqp.Decimal:
		r := strconv.FormatInt(int64(x.Value), 10)
		if x.Scale == 0 {
			return json.Number(r)
		}
		neg := strings.HasPrefix(r, "-")
		r = strings.TrimPrefix(r, "-")
		for len(r) <= int(x.Scale) {
			r = "0" + r
		}
		r = r[:len(r)-int(x.Scale)] + "." + r[len(r)-int(x.Scale):]
		if neg {
			r = "-" + r
		}
		return json.Number(r)
	case time.Time:
		return x.UTC().Format(time.RFC3339)
	case []byte:
		if utf8.Valid(x) {
			return string(x)
		}
		return base64.StdEncoding.EncodeToString(x)
	case amqp.Table:
		return tableJSON(x, depth)
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = valueJSON(e, depth+1)
		}
		return out
	}
	return fmt.Sprint(v)
}

func floatJSON(f float64, bits int) any {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "inf"
	case math.IsInf(f, -1):
		return "-inf"
	}
	return json.Number(strconv.FormatFloat(f, 'g', -1, bits))
}

func parseJSON(b []byte) (any, bool) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, false
	}
	return v, true
}

func (d *Driver) messages(p protocol.CallParams, start time.Time) (protocol.CallResult, error) {
	if p.Handle == "" {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "messages needs a handle from %s.%s", Name, OpSubscribe)
	}
	d.mu.Lock()
	s, ok := d.subs[p.Handle]
	d.mu.Unlock()
	if !ok {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "the rabbitmq driver has no open subscription %q", p.Handle)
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
		if a.TextContains != "" && !bytes.Contains(m.body, []byte(a.TextContains)) {
			continue
		}
		if sb.Len() < excerptBytes {
			text, isText := m.entry["text"].(string)
			if !isText {
				text = fmt.Sprintf("[%d bytes that aren't UTF-8 text]", len(m.body))
			}
			fmt.Fprintf(&sb, "%s %s: %s\n", exchangeName(m.entry["exchange"].(string)), m.entry["routing_key"], text)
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
	return protocol.CallResult{Fact: fact, Evidence: protocol.Evidence{
		Summary:         summary,
		ResponseExcerpt: cut(sb.String(), excerptBytes),
		DurationMS:      time.Since(start).Milliseconds(),
	}}, nil
}
