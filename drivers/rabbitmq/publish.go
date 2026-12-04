package rabbitmq

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/bezmoradi/proctor/protocol"
)

const excerptBytes = 4096

type publishProperties struct {
	ContentType     string         `json:"content_type,omitempty"`
	ContentEncoding string         `json:"content_encoding,omitempty"`
	CorrelationID   string         `json:"correlation_id,omitempty"`
	MessageID       string         `json:"message_id,omitempty"`
	ReplyTo         string         `json:"reply_to,omitempty"`
	Type            string         `json:"type,omitempty"`
	AppID           string         `json:"app_id,omitempty"`
	Expiration      string         `json:"expiration,omitempty"`
	DeliveryMode    *int           `json:"delivery_mode,omitempty"`
	Priority        *int           `json:"priority,omitempty"`
	Headers         map[string]any `json:"headers,omitempty"`
}

type publishArgs struct {
	Exchange   string             `json:"exchange"`
	RoutingKey string             `json:"routing_key"`
	Body       any                `json:"body"`
	BodyBase64 *string            `json:"body_base64"`
	Mandatory  *bool              `json:"mandatory"`
	Properties *publishProperties `json:"properties"`
}

func (d *Driver) Call(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	start := time.Now()
	switch p.Op {
	case OpPublish, OpSubscribe, OpMessages, OpQueue:
	default:
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "unknown operation %q", p.Op)
	}
	if d.conn == nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the rabbitmq driver has no connection")
	}
	if p.Credential != nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "rabbitmq operations take no credential")
	}
	ctx, cancel := callContext(ctx)
	defer cancel()
	switch p.Op {
	case OpPublish:
		return d.publish(ctx, p, start)
	case OpSubscribe:
		return d.subscribe(ctx, p, start)
	case OpQueue:
		return d.queue(ctx, p, start)
	}
	return d.messages(p, start)
}

func (d *Driver) target(a publishArgs) (string, error) {
	refuse := func(format string, args ...any) (string, error) {
		return "", protocol.Lastingf(protocol.CauseInvalidRequest, format, args...)
	}
	switch {
	case strings.ContainsFunc(a.RoutingKey, unicode.IsControl):
		return refuse("routing_key, with the saved values inserted, holds a control character, so nothing is published (%s)", ruleArgs)
	case len(a.RoutingKey) > MaxKey:
		return refuse("routing_key, with the saved values inserted, is %d bytes, more than the %d RabbitMQ takes, so nothing is published (%s)", len(a.RoutingKey), MaxKey, ruleArgs)
	case a.Exchange == "" && !d.pol.has(d.pol.publishQ, a.RoutingKey):
		return refuse("queue %q isn't in the policy's %s (%s), so nothing is published (%s)", a.RoutingKey, keyPublishQ, listText(d.pol.publishQ), rulePolicy)
	case a.Exchange == "":
		return fmt.Sprintf("queue %s through the default exchange", a.RoutingKey), nil
	case !d.pol.has(d.pol.publishX, a.Exchange):
		return refuse("exchange %q isn't in the policy's %s (%s), so nothing is published (%s)", a.Exchange, keyPublishX, listText(d.pol.publishX), rulePolicy)
	}
	return fmt.Sprintf("exchange %s with routing key %q", a.Exchange, a.RoutingKey), nil
}

func (d *Driver) publish(ctx context.Context, p protocol.CallParams, start time.Time) (protocol.CallResult, error) {
	var a publishArgs
	if err := protocol.Decode(p.Args, &a); err != nil {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "publish: %v", err)
	}
	where, err := d.target(a)
	if err != nil {
		return protocol.CallResult{}, err
	}
	body, shown, err := messageBody(p.Args, a)
	if err != nil {
		return protocol.CallResult{}, err
	}
	msg, propsShown, err := publishing(a.Properties)
	if err != nil {
		return protocol.CallResult{}, err
	}
	msg.Body = body
	mandatory := a.Mandatory == nil || *a.Mandatory
	d.pubMu.Lock()
	defer d.pubMu.Unlock()
	c, err := d.connection(ctx)
	if err != nil {
		return protocol.CallResult{}, d.conn.classify(ctx, err, "publish to "+where+": connecting to "+d.conn.where())
	}
	ch, err := c.Channel()
	if err != nil {
		return protocol.CallResult{}, d.conn.classify(ctx, err, "publish to "+where+": opening a channel")
	}
	defer closeQuietly(ch)
	closes := ch.NotifyClose(make(chan *amqp.Error, 1))
	returns := ch.NotifyReturn(make(chan amqp.Return, 1))
	if err := await(ctx, ch, func() error { return ch.Confirm(false) }); err != nil {
		return protocol.CallResult{}, d.conn.classify(ctx, err, "publish to "+where+": turning on publisher confirms")
	}
	conf, err := ch.PublishWithDeferredConfirmWithContext(ctx, a.Exchange, a.RoutingKey, mandatory, false, msg)
	if err != nil {
		return protocol.CallResult{}, d.conn.classify(ctx, err, "publish to "+where)
	}
	acked, err := conf.WaitContext(ctx)
	if err != nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseTimeout, "publish to %s: the broker didn't confirm the message by the step's deadline; it may or may not have been routed; give the step a longer timeout, or check that the broker is healthy (%s)", where, rulePublish)
	}
	if !acked {
		select {
		case e, ok := <-closes:
			if ok && e != nil {
				return protocol.CallResult{}, d.publishClosed(ctx, e, where, a)
			}
		default:
		}
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseQueryError, "publish to %s: the broker nacked the message, so it may not have reached any queue; check the broker's log for why, such as a queue length limit or a disk alarm (%s)", where, rulePublish)
	}
	select {
	case r, ok := <-returns:
		if ok {
			return protocol.CallResult{}, d.unroutable(r, where, a)
		}
	default:
	}
	request := propsShown + shown
	summary := fmt.Sprintf("publish to %s -> confirmed", where)
	if mandatory {
		summary += " and routed to at least one queue"
	} else {
		summary += " (not mandatory, so it may have reached no queue)"
	}
	fact := map[string]any{"confirmed": true, "mandatory": mandatory, "exchange": a.Exchange, "routing_key": a.RoutingKey}
	return protocol.CallResult{Fact: fact, Evidence: protocol.Evidence{
		Summary:        summary,
		RequestExcerpt: d.conn.scrub(request),
		DurationMS:     time.Since(start).Milliseconds(),
	}}, nil
}

func (d *Driver) unroutable(r amqp.Return, where string, a publishArgs) *protocol.Error {
	if a.Exchange == "" {
		return protocol.Errorf(protocol.CauseQueryError, "publish to %s: the broker returned the message as unroutable (%d %s): queue %s doesn't exist, so the message reached no queue; publish once the application has declared the queue (%s)", where, r.ReplyCode, d.conn.scrub(r.ReplyText), a.RoutingKey, rulePublish)
	}
	return protocol.Errorf(protocol.CauseQueryError, "publish to %s: the broker returned the message as unroutable (%d %s): no queue is bound to exchange %s with a binding that matches routing key %q, so the message reached no queue; publish once the application has bound its queue, or give mandatory: false to accept a message no queue receives (%s)", where, r.ReplyCode, d.conn.scrub(r.ReplyText), a.Exchange, a.RoutingKey, rulePublish)
}

func (d *Driver) publishClosed(ctx context.Context, e *amqp.Error, where string, a publishArgs) *protocol.Error {
	switch e.Code {
	case amqp.NotFound:
		return protocol.Errorf(protocol.CauseQueryError, "publish to %s: exchange %s doesn't exist (404 %s), so nothing was published; publish once the application has declared the exchange (%s)", where, a.Exchange, d.conn.scrub(e.Reason), rulePublish)
	case amqp.AccessRefused:
		return protocol.Lastingf(protocol.CauseQueryError, "publish to %s: RabbitMQ refused it (403 %s); user %s needs write permission on exchange %s, as %s grants", where, d.conn.scrub(e.Reason), d.conn.user, exchangeName(a.Exchange), d.conn.grant)
	}
	return d.conn.classify(ctx, e, "publish to "+where)
}

func exchangeName(ex string) string {
	if ex == "" {
		return DefaultName
	}
	return ex
}

func messageBody(raw any, a publishArgs) ([]byte, string, error) {
	var body []byte
	var shown string
	m, _ := raw.(map[string]any)
	_, hasBody := m["body"]
	switch {
	case hasBody == (a.BodyBase64 != nil):
		return nil, "", protocol.Lastingf(protocol.CauseInvalidRequest, "publish: give exactly one of body and body_base64 (%s)", ruleArgs)
	case a.BodyBase64 != nil:
		b, err := base64.StdEncoding.DecodeString(*a.BodyBase64)
		if err != nil {
			return nil, "", protocol.Lastingf(protocol.CauseInvalidRequest, "publish: body_base64, with the saved values inserted, isn't standard base64 with padding, so nothing is published (%s)", ruleArgs)
		}
		body = b
		shown = fmt.Sprintf("[%d bytes from body_base64]", len(b))
	default:
		text, err := bodyText(a.Body)
		if err != nil {
			return nil, "", protocol.Lastingf(protocol.CauseInvalidRequest, "publish: body: %v (%s)", err, ruleArgs)
		}
		body = []byte(text)
		shown = cut(text, excerptBytes)
	}
	if len(body) > MaxBody {
		return nil, "", protocol.Lastingf(protocol.CauseInvalidRequest, "publish: the body is %d bytes; the driver publishes at most %d (%s)", len(body), MaxBody, ruleArgs)
	}
	return body, shown, nil
}

func bodyText(body any) (string, error) {
	if s, ok := body.(string); ok {
		return s, nil
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(body); err != nil {
		return "", err
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}

func publishing(p *publishProperties) (amqp.Publishing, string, error) {
	var msg amqp.Publishing
	if p == nil {
		return msg, "", nil
	}
	refuse := func(format string, args ...any) (amqp.Publishing, string, error) {
		return amqp.Publishing{}, "", protocol.Lastingf(protocol.CauseInvalidRequest, "publish: properties."+format+" (%s)", append(args, ruleArgs)...)
	}
	for name, v := range map[string]string{"content_type": p.ContentType, "content_encoding": p.ContentEncoding, "correlation_id": p.CorrelationID, "message_id": p.MessageID, "reply_to": p.ReplyTo, "type": p.Type, "app_id": p.AppID, "expiration": p.Expiration} {
		switch {
		case len(v) > 255:
			return refuse("%s, with the saved values inserted, is longer than 255 bytes", name)
		case strings.ContainsFunc(v, unicode.IsControl):
			return refuse("%s, with the saved values inserted, holds a control character", name)
		}
	}
	if p.Expiration != "" {
		if _, err := strconv.ParseUint(p.Expiration, 10, 32); err != nil {
			return refuse("expiration must be a whole number of milliseconds, as text, not %q", p.Expiration)
		}
	}
	msg = amqp.Publishing{
		ContentType:     p.ContentType,
		ContentEncoding: p.ContentEncoding,
		CorrelationId:   p.CorrelationID,
		MessageId:       p.MessageID,
		ReplyTo:         p.ReplyTo,
		Type:            p.Type,
		AppId:           p.AppID,
		Expiration:      p.Expiration,
	}
	if p.DeliveryMode != nil {
		if *p.DeliveryMode != 1 && *p.DeliveryMode != 2 {
			return refuse("delivery_mode must be 1 (transient) or 2 (persistent)")
		}
		msg.DeliveryMode = uint8(*p.DeliveryMode)
	}
	if p.Priority != nil {
		if *p.Priority < 0 || *p.Priority > 255 {
			return refuse("priority must be from 0 to 255")
		}
		msg.Priority = uint8(*p.Priority)
	}
	if p.Headers != nil {
		t, err := headerTable(p.Headers, 0)
		if err != nil {
			return refuse("headers: %v", err)
		}
		if err := t.Validate(); err != nil {
			return refuse("headers: %v", err)
		}
		msg.Headers = t
	}
	b, err := json.Marshal(p)
	if err != nil {
		return refuse("%v", err)
	}
	return msg, "properties " + string(b) + "\n", nil
}

func headerTable(in map[string]any, depth int) (amqp.Table, error) {
	if depth > 8 {
		return nil, fmt.Errorf("nests deeper than 8 levels")
	}
	t := amqp.Table{}
	for k, v := range in {
		if k == "" || len(k) > 255 || strings.ContainsFunc(k, unicode.IsControl) {
			return nil, fmt.Errorf("header name %q must be 1 to 255 bytes without a control character", k)
		}
		hv, err := headerValue(v, depth)
		if err != nil {
			return nil, fmt.Errorf("%s: %v", k, err)
		}
		t[k] = hv
	}
	return t, nil
}

func headerValue(v any, depth int) (any, error) {
	switch x := v.(type) {
	case nil:
		return nil, nil
	case string, bool:
		return x, nil
	case json.Number:
		if i, err := x.Int64(); err == nil {
			return i, nil
		}
		f, err := x.Float64()
		if err != nil || math.IsInf(f, 0) {
			return nil, fmt.Errorf("%s isn't a number RabbitMQ can carry", x)
		}
		return f, nil
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1<<53 {
			return int64(x), nil
		}
		return x, nil
	case map[string]any:
		return headerTable(x, depth+1)
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			hv, err := headerValue(e, depth+1)
			if err != nil {
				return nil, err
			}
			out[i] = hv
		}
		return out, nil
	}
	return nil, fmt.Errorf("a %T can't be a header value", v)
}

func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + "..."
}
