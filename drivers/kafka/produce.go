package kafka

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/plural"
)

type produceArgs struct {
	Topic   string            `json:"topic"`
	Key     *string           `json:"key"`
	Value   any               `json:"value"`
	Headers map[string]string `json:"headers"`
}

func encodeValue(v any) ([]byte, bool, error) {
	switch x := v.(type) {
	case nil:
		return nil, false, errors.New("value is null; give text or JSON, since a null value is a tombstone that deletes the key from a compacted topic, which the driver never sends")
	case string:
		return []byte(x), false, nil
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, false, fmt.Errorf("value can't be written as JSON: %v", err)
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), true, nil
}

func recordSize(key *string, value []byte, headers map[string]string) int {
	n := len(value)
	if key != nil {
		n += len(*key)
	}
	for k, v := range headers {
		n += len(k) + len(v)
	}
	return n
}

func headerProblem(headers map[string]string) string {
	if len(headers) > MaxHeaders {
		return fmt.Sprintf("headers has %d entries; at most %d are allowed", len(headers), MaxHeaders)
	}
	for k := range headers {
		if k == "" || !utf8.ValidString(k) {
			return "a header name must be non-empty UTF-8 text"
		}
	}
	return ""
}

func (d *Driver) produce(ctx context.Context, p protocol.CallParams, start time.Time) (protocol.CallResult, error) {
	var a produceArgs
	if err := protocol.Decode(p.Args, &a); err != nil {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "produce: %v", err)
	}
	refuse := func(format string, args ...any) (protocol.CallResult, error) {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, format, args...)
	}
	if !slices.Contains(d.produces, a.Topic) {
		return refuse("topic %q isn't in the policy's %s (%s), so nothing is produced (%s)", a.Topic, produceKey, listText(d.produces), rulePolicy)
	}
	if a.Key != nil && *a.Key == "" {
		return refuse("key, with the saved values inserted, is empty, so nothing is produced; leave key out to send a message without one (%s)", ruleArgs)
	}
	if why := headerProblem(a.Headers); why != "" {
		return refuse("%s, so nothing is produced (%s)", why, ruleArgs)
	}
	value, isJSON, err := encodeValue(a.Value)
	if err != nil {
		return refuse("%v, so nothing is produced (%s)", err, ruleArgs)
	}
	if n := recordSize(a.Key, value, a.Headers); n > MaxRecord {
		return refuse("the message's key, value and headers, with the saved values inserted, hold %d bytes, over the %d bytes the driver sends in one message, so nothing is produced; insert smaller values (%s)", n, MaxRecord, ruleArgs)
	}
	rec := &kgo.Record{Topic: a.Topic, Value: value}
	if a.Key != nil {
		rec.Key = []byte(*a.Key)
	}
	names := make([]string, 0, len(a.Headers))
	for k := range a.Headers {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		rec.Headers = append(rec.Headers, kgo.RecordHeader{Key: k, Value: []byte(a.Headers[k])})
	}
	what := fmt.Sprintf("produce to %s", a.Topic)
	type outcome struct {
		r   *kgo.Record
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		r, err := d.client.ProduceSync(ctx, rec).First()
		done <- outcome{r, err}
	}()
	var got outcome
	select {
	case got = <-done:
	case <-ctx.Done():
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseTimeout, "%s on %s: no acknowledgement came before the step's deadline, so the message may or may not have been written", what, d.conn.where())
	}
	if got.err != nil {
		e := d.conn.classify(ctx, got.err, what+" on "+d.conn.where())
		if errors.Is(got.err, context.DeadlineExceeded) || errors.Is(got.err, context.Canceled) {
			e.Message += ", so the message may or may not have been written"
		}
		return protocol.CallResult{}, e
	}
	var req strings.Builder
	fmt.Fprintf(&req, "topic: %s\n", a.Topic)
	if a.Key != nil {
		fmt.Fprintf(&req, "key: %s\n", *a.Key)
	}
	for _, k := range names {
		fmt.Fprintf(&req, "header %s: %s\n", k, a.Headers[k])
	}
	shown := string(value)
	if len(shown) > excerptBytes {
		shown = strings.ToValidUTF8(shown[:excerptBytes], "") + "..."
	}
	req.WriteString(shown)
	kind := "text"
	if isJSON {
		kind = "JSON"
	}
	summary := fmt.Sprintf("%s (%d %s of %s", what, len(value), plural.Word(len(value), "byte", "bytes"), kind)
	if a.Key != nil {
		summary += ", key " + *a.Key
	}
	summary += fmt.Sprintf(") -> partition %d, offset %d", got.r.Partition, got.r.Offset)
	return protocol.CallResult{
		Fact: map[string]any{"partition": got.r.Partition, "offset": got.r.Offset},
		Evidence: protocol.Evidence{
			Summary:        summary,
			RequestExcerpt: req.String(),
			DurationMS:     time.Since(start).Milliseconds(),
		},
	}, nil
}
