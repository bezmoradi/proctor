package kafka

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/plural"
)

const (
	shutWait      = 2 * time.Second
	fetchMaxBytes = 8 << 20
)

type subscribeArgs struct {
	Topics []string `json:"topics"`
	From   *struct {
		Timestamp any `json:"timestamp"`
	} `json:"from"`
}

func fromTime(v any) (time.Time, error) {
	switch x := v.(type) {
	case string:
		t, err := time.Parse(time.RFC3339Nano, x)
		if err != nil {
			return time.Time{}, fmt.Errorf("from.timestamp %q isn't an RFC 3339 time, such as 2026-01-02T15:04:05Z or ${time.now-5m}, or a whole number of milliseconds since 1970", x)
		}
		return t, nil
	case json.Number:
		ms, err := x.Int64()
		if err != nil || ms < 0 {
			return time.Time{}, fmt.Errorf("from.timestamp %s isn't a whole number of milliseconds since 1970", x)
		}
		return time.UnixMilli(ms), nil
	}
	return time.Time{}, fmt.Errorf("from.timestamp must be an RFC 3339 time or a whole number of milliseconds since 1970")
}

type messagesArgs struct {
	TextContains string  `json:"text_contains"`
	Key          *string `json:"key"`
}

type message struct {
	value []byte
	key   []byte
	entry map[string]any
}

type subscription struct {
	cl       *kgo.Client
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

func parseJSON(b []byte) (any, bool) {
	t := bytes.TrimSpace(b)
	if len(t) == 0 || !json.Valid(t) {
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(t))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, false
	}
	return v, true
}

func entryOf(r *kgo.Record) map[string]any {
	entry := map[string]any{
		"topic":     r.Topic,
		"partition": r.Partition,
		"offset":    r.Offset,
		"timestamp": r.Timestamp.UTC().Format("2006-01-02T15:04:05.000Z07:00"),
	}
	if r.Key != nil {
		if utf8.Valid(r.Key) {
			entry["key"] = string(r.Key)
		} else {
			entry["key_base64"] = base64.StdEncoding.EncodeToString(r.Key)
		}
	}
	headers := map[string]any{}
	binary := map[string]any{}
	for _, h := range r.Headers {
		if utf8.Valid(h.Value) {
			headers[h.Key] = string(h.Value)
			delete(binary, h.Key)
		} else {
			binary[h.Key] = base64.StdEncoding.EncodeToString(h.Value)
			delete(headers, h.Key)
		}
	}
	entry["headers"] = headers
	if len(binary) > 0 {
		entry["headers_base64"] = binary
	}
	switch {
	case r.Value == nil:
		entry["tombstone"] = true
	case utf8.Valid(r.Value):
		entry["text"] = string(r.Value)
		if j, ok := parseJSON(r.Value); ok {
			entry["json"] = j
		}
	default:
		entry["base64"] = base64.StdEncoding.EncodeToString(r.Value)
	}
	return entry
}

func (s *subscription) keep(r *kgo.Record) {
	entry := entryOf(r)
	size := len(r.Value) + len(r.Key)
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
		s.messages = append(s.messages, message{value: r.Value, key: r.Key, entry: entry})
		s.bytes += size
	}
}

func (s *subscription) isClosing() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closing
}

func (s *subscription) read() {
	defer close(s.done)
	for {
		fetches := s.cl.PollFetches(context.Background())
		if s.isClosing() || fetches.IsClientClosed() {
			return
		}
		var lost []string
		fetches.EachError(func(topic string, partition int32, err error) {
			if errors.Is(err, kgo.ErrClientClosed) || errors.Is(err, context.Canceled) || passing(err) {
				return
			}
			lost = append(lost, fmt.Sprintf("topic %s partition %d: %s", topic, partition, s.scrub(err.Error())))
		})
		fetches.EachRecord(s.keep)
		if len(lost) > 0 {
			s.lost(fmt.Sprintf("reading from %s failed (%s)", s.where, strings.Join(lost, "; ")))
			return
		}
	}
}

func passing(err error) bool {
	var ke *kerr.Error
	return errors.As(err, &ke) && ke.Retriable && ke != kerr.UnknownTopicOrPartition && ke != kerr.UnknownTopicID
}

func (s *subscription) lost(why string) {
	s.mu.Lock()
	s.closed = why + "; messages produced after that weren't received"
	if s.overflow == "" {
		s.overflow = "the subscription stopped receiving: " + s.closed
	}
	s.closing = true
	s.mu.Unlock()
	go s.cl.Close()
}

func (s *subscription) shut() {
	s.once.Do(func() {
		s.mu.Lock()
		already := s.closing
		s.closing = true
		s.mu.Unlock()
		if !already {
			go s.cl.Close()
		}
		select {
		case <-s.done:
		case <-time.After(shutWait):
		}
	})
}

func (d *Driver) checkSubscribe(a subscribeArgs) error {
	refuse := func(format string, args ...any) error {
		return protocol.Lastingf(protocol.CauseInvalidRequest, format, args...)
	}
	if len(a.Topics) == 0 || len(a.Topics) > MaxTopics {
		return refuse("subscribe takes 1 to %d topics, and got %d, so nothing is subscribed (%s)", MaxTopics, len(a.Topics), ruleArgs)
	}
	seen := map[string]int{}
	for i, t := range a.Topics {
		if j, dup := seen[t]; dup {
			return refuse("topics[%d] repeats topics[%d] (%s), so nothing is subscribed (%s)", i, j, t, ruleArgs)
		}
		seen[t] = i
		if !has(d.reads, t) {
			return refuse("topic %q isn't in the policy's %s (%s), so nothing is subscribed (%s)", t, readTopicsKey, listText(d.reads), rulePolicy)
		}
	}
	return nil
}

func (d *Driver) subscribe(ctx context.Context, p protocol.CallParams, start time.Time) (protocol.CallResult, error) {
	var a subscribeArgs
	if err := protocol.Decode(p.Args, &a); err != nil {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "subscribe: %v", err)
	}
	if err := d.checkSubscribe(a); err != nil {
		return protocol.CallResult{}, err
	}
	var since time.Time
	if a.From != nil {
		t, err := fromTime(a.From.Timestamp)
		if err != nil {
			return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%v, so nothing is subscribed (%s)", err, ruleArgs)
		}
		since = t
	}
	d.mu.Lock()
	open := len(d.subs)
	d.mu.Unlock()
	if open >= MaxOpen {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%d subscriptions are open, the most the kafka driver keeps at once; each closes at the end of its scenario", open)
	}
	what := "subscribe to " + strings.Join(a.Topics, ", ")
	adm := kadm.NewClient(d.client)
	listing := "listing each partition's end"
	var listed kadm.ListedOffsets
	var err error
	if since.IsZero() {
		listed, err = adm.ListCommittedOffsets(ctx, a.Topics...)
	} else {
		listing = "listing each partition's first offset at or after " + since.UTC().Format(time.RFC3339Nano)
		listed, err = adm.ListOffsetsAfterMilli(ctx, since.UnixMilli(), a.Topics...)
	}
	if err != nil {
		return protocol.CallResult{}, d.conn.classify(ctx, err, what+" on "+d.conn.where()+": "+listing)
	}
	offsets := map[string]map[int32]kgo.Offset{}
	var starts []string
	partitions := 0
	for _, t := range a.Topics {
		parts, ok := listed[t]
		if !ok || len(parts) == 0 {
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseQueryError, "%s on %s: topic %s has no partitions; the driver never creates topics", what, d.conn.where(), t)
		}
		ids := make([]int32, 0, len(parts))
		for id, o := range parts {
			if o.Err != nil {
				return protocol.CallResult{}, d.conn.classify(ctx, o.Err, fmt.Sprintf("%s on %s: topic %s partition %d", what, d.conn.where(), t, id))
			}
			ids = append(ids, id)
		}
		slices.Sort(ids)
		offsets[t] = map[int32]kgo.Offset{}
		for _, id := range ids {
			off := parts[id].Offset
			offsets[t][id] = kgo.NewOffset().At(off)
			starts = append(starts, fmt.Sprintf("%s[%d] from offset %d", t, id, off))
			partitions++
		}
	}
	cl, err := kgo.NewClient(d.conn.options(
		kgo.ConsumePartitions(offsets),
		kgo.ConsumeResetOffset(kgo.NoResetOffset()),
		kgo.KeepRetryableFetchErrors(),
		kgo.FetchIsolationLevel(kgo.ReadCommitted()),
		kgo.FetchMaxBytes(fetchMaxBytes),
		kgo.FetchMaxWait(500*time.Millisecond),
	)...)
	if err != nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseDriverFailed, "%s: %s", what, d.conn.scrub(err.Error()))
	}
	s := &subscription{cl: cl, what: what, where: d.conn.where(), scrub: d.conn.scrub, done: make(chan struct{})}
	go s.read()
	d.mu.Lock()
	d.next++
	id := fmt.Sprintf("sub-%d", d.next)
	d.subs[id] = s
	d.mu.Unlock()
	topics := make([]any, len(a.Topics))
	for i, t := range a.Topics {
		topics[i] = t
	}
	return protocol.CallResult{
		Fact:   map[string]any{"subscribed": true, "topics": topics, "partitions": partitions},
		Handle: id,
		Evidence: protocol.Evidence{
			Summary:        fmt.Sprintf("%s on %s -> reading %d %s from %s as %s, in no consumer group", what, d.conn.where(), partitions, plural.Word(partitions, "partition", "partitions"), startText(since), id),
			RequestExcerpt: strings.Join(starts, "\n"),
			DurationMS:     time.Since(start).Milliseconds(),
		},
	}, nil
}

func startText(since time.Time) string {
	if since.IsZero() {
		return "their ends"
	}
	return "the first message at or after " + since.UTC().Format(time.RFC3339Nano)
}

func (d *Driver) messages(p protocol.CallParams, start time.Time) (protocol.CallResult, error) {
	if p.Handle == "" {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "messages needs a handle from %s.%s", Name, OpSubscribe)
	}
	d.mu.Lock()
	s, ok := d.subs[p.Handle]
	d.mu.Unlock()
	if !ok {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "the kafka driver has no open subscription %q", p.Handle)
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
		if a.TextContains != "" && !bytes.Contains(m.value, []byte(a.TextContains)) {
			continue
		}
		if a.Key != nil && (m.key == nil || string(m.key) != *a.Key) {
			continue
		}
		if sb.Len() < excerptBytes {
			shown, isText := m.entry["text"].(string)
			if !isText {
				shown = "[" + fmt.Sprint(len(m.value)) + " bytes that aren't UTF-8 text]"
			}
			fmt.Fprintf(&sb, "%s[%d]@%d: %s\n", m.entry["topic"], m.entry["partition"], m.entry["offset"], shown)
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
	var filters []string
	if a.TextContains != "" {
		filters = append(filters, fmt.Sprintf("holding %q", a.TextContains))
	}
	if a.Key != nil {
		filters = append(filters, fmt.Sprintf("with key %q", *a.Key))
	}
	if len(filters) > 0 {
		summary += fmt.Sprintf(", %d %s", len(list), strings.Join(filters, " and "))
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
