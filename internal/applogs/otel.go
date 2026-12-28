package applogs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol/plural"
	"github.com/bezmoradi/proctor/protocol/urlport"
)

const (
	OTelReceiver   = "proctor-sim otel"
	otelStatsPath  = "/__proctor/stats"
	otelLogsPath   = "/__proctor/logs"
	otelAttributes = "attributes"

	unreadableRecord = "POST %s answered a log record that can't be read: %w"
)

type readLimit struct {
	bytes int64
	time  time.Duration
}

var (
	otelWindow = readLimit{64 << 20, 10 * time.Second}
	otelWhole  = readLimit{1 << 30, time.Minute}
)

var otelReserved = map[string]bool{"time": true, "level": true, "msg": true, "service": true, "trace_id": true, "span_id": true, otelAttributes: true}

type OTel struct {
	Endpoint string
}

var (
	otelClient     = newOTelClient()
	errInterrupted = errors.New("the run was interrupted while Proctor waited for the receiver's answer")
)

func newOTelClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

type otelRefused struct {
	Records  *uint64 `json:"logs"`
	Requests *uint64 `json:"logs_requests"`
}

type otelStats struct {
	Receiver   string      `json:"receiver"`
	NextLogSeq uint64      `json:"next_log_seq"`
	Refused    otelRefused `json:"refused"`
}

type otelRecord struct {
	Time         string         `json:"time"`
	ObservedTime string         `json:"observed_time"`
	Severity     string         `json:"severity"`
	Body         any            `json:"body"`
	Service      string         `json:"service"`
	TraceID      string         `json:"trace_id"`
	SpanID       string         `json:"span_id"`
	Attributes   map[string]any `json:"attributes"`
}

type otelAnswer struct {
	Matched *int              `json:"matched"`
	Records []json.RawMessage `json:"records"`
	Stats   *otelStats        `json:"stats"`
}

func CheckOTelEndpoint(endpoint string) error {
	u, err := url.Parse(endpoint)
	switch {
	case err != nil:
		return err
	case u.Scheme != "http" && u.Scheme != "https":
		return errors.New("must be an http or https URL, such as http://127.0.0.1:4318")
	case u.Host == "":
		return errors.New("has no host")
	case urlport.Check(u) != nil:
		return fmt.Errorf("has an invalid %v", urlport.Check(u))
	case u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery:
		return errors.New("can't contain credentials, a query or a fragment")
	}
	return nil
}

func (o OTel) url(p string) string {
	return strings.TrimSuffix(o.Endpoint, "/") + p
}

func (o OTel) do(ctx context.Context, method, p string, body []byte, most readLimit, out any) error {
	ctx, cancel := context.WithTimeout(ctx, most.time)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, o.url(p), bytes.NewReader(body))
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := otelClient.Do(req)
	if errors.Is(err, context.Canceled) {
		return errInterrupted
	}
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, most.bytes+1))
	if errors.Is(err, context.Canceled) {
		return errInterrupted
	}
	if err != nil {
		return err
	}
	if int64(len(data)) > most.bytes {
		return fmt.Errorf("%s %s answered more than %d bytes", method, p, most.bytes)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s %s answered HTTP %d; is %s a %s receiver?", method, p, resp.StatusCode, o.Endpoint, OTelReceiver)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(out); err != nil {
		return fmt.Errorf("%s %s answered something that isn't the receiver's JSON: %v", method, p, err)
	}
	return nil
}

func (o OTel) stats(ctx context.Context) (otelStats, error) {
	var st otelStats
	if err := o.do(ctx, http.MethodGet, otelStatsPath, nil, otelWindow, &st); err != nil {
		return st, err
	}
	if st.Receiver != OTelReceiver || st.NextLogSeq == 0 {
		return st, fmt.Errorf("%s isn't a %s receiver (GET %s answered receiver %q)", o.Endpoint, OTelReceiver, otelStatsPath, st.Receiver)
	}
	return st, st.Refused.check(otelStatsPath)
}

func (r otelRefused) check(path string) error {
	if r.Records == nil || r.Requests == nil {
		return fmt.Errorf("%s doesn't say how many log records and log exports the receiver refused; run the %s of this release", path, OTelReceiver)
	}
	return nil
}

func (o OTel) Mark(ctx context.Context) (Mark, error) {
	st, err := o.stats(ctx)
	if err != nil {
		return Mark{}, err
	}
	return Mark{seq: st.NextLogSeq, refused: st.Refused}, nil
}

func (o OTel) after(ctx context.Context, seq uint64, most readLimit) (otelAnswer, error) {
	body, err := json.Marshal(map[string]any{"after": seq, "all": true})
	if err != nil {
		return otelAnswer{}, err
	}
	var ans otelAnswer
	if err := o.do(ctx, http.MethodPost, otelLogsPath, body, most, &ans); err != nil {
		return ans, err
	}
	switch {
	case ans.Stats == nil || ans.Matched == nil:
		return ans, fmt.Errorf("POST %s answered without matched and stats; is %s a %s receiver?", otelLogsPath, o.Endpoint, OTelReceiver)
	case ans.Stats.Refused.check(otelLogsPath) != nil:
		return ans, ans.Stats.Refused.check(otelLogsPath)
	case *ans.Matched != len(ans.Records):
		return ans, fmt.Errorf("the receiver matched %s but returned %d", plural.Count(*ans.Matched, "log record"), len(ans.Records))
	}
	return ans, nil
}

func (o OTel) All(ctx context.Context, start Mark) (records []json.RawMessage, missing bool, err error) {
	ans, err := o.after(ctx, 0, otelWhole)
	if err != nil {
		return nil, false, err
	}
	now := *ans.Stats
	missing = now.NextLogSeq < start.seq || *now.Refused.Requests > *start.refused.Requests || *now.Refused.Records > *start.refused.Records
	return ans.Records, missing, nil
}

func (o OTel) Since(ctx context.Context, m Mark) (Window, error) {
	if m.seq == 0 {
		return Window{}, errors.New("the scenario has no start position in the receiver's logs")
	}
	ans, err := o.after(ctx, m.seq-1, otelWindow)
	if err != nil {
		return Window{}, err
	}
	switch {
	case ans.Stats.NextLogSeq < m.seq:
		return Window{}, fmt.Errorf("the receiver's next log sequence number went from %d back to %d while the scenario ran, so it was restarted and log records may be missing", m.seq, ans.Stats.NextLogSeq)
	case *ans.Stats.Refused.Requests > *m.refused.Requests:
		return Window{}, fmt.Errorf("the receiver refused %s while the scenario ran (OTLP/gRPC, another encoding, data it can't read, or too much of it; its own output says which), and a refused record could be an error", plural.Count(int(*ans.Stats.Refused.Requests-*m.refused.Requests), "log export"))
	case *ans.Stats.Refused.Records > *m.refused.Records:
		return Window{}, fmt.Errorf("the receiver refused %s while the scenario ran, because it was full, and a refused record could be an error", plural.Count(int(*ans.Stats.Refused.Records-*m.refused.Records), "log record"))
	}
	var w Window
	for _, raw := range ans.Records {
		line, err := ReadRecord(raw)
		if err != nil {
			return Window{}, err
		}
		w.Lines = append(w.Lines, line)
	}
	return w, nil
}

func ReadRecord(raw json.RawMessage) (Line, error) {
	var rec otelRecord
	var all any
	for _, out := range []any{&rec, &all} {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if err := dec.Decode(out); err != nil {
			return Line{}, fmt.Errorf(unreadableRecord, otelLogsPath, err)
		}
	}
	text, err := otelLine(rec)
	if err != nil {
		return Line{}, fmt.Errorf(unreadableRecord, otelLogsPath, err)
	}
	return Line{Text: text, Hidden: texts(all)}, nil
}

func texts(v any) []string {
	var out []string
	switch x := v.(type) {
	case string:
		out = append(out, x)
	case []any:
		for _, e := range x {
			out = append(out, texts(e)...)
		}
	case map[string]any:
		for k, e := range x {
			out = append(append(out, k), texts(e)...)
		}
	}
	return out
}

func otelLine(rec otelRecord) (string, error) {
	var b bytes.Buffer
	first := true
	put := func(k string, v any) error {
		if !first {
			b.WriteByte(',')
		}
		first = false
		b.Write(encodeKey(k))
		b.WriteByte(':')
		var vb bytes.Buffer
		enc := json.NewEncoder(&vb)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(v); err != nil {
			return err
		}
		b.Write(bytes.TrimSuffix(vb.Bytes(), []byte("\n")))
		return nil
	}
	at := rec.Time
	if at == "" {
		at = rec.ObservedTime
	}
	var body any = ""
	if rec.Body != nil {
		body = rec.Body
	}
	b.WriteByte('{')
	fields := []struct {
		k string
		v any
	}{{"time", at}, {"level", rec.Severity}, {"msg", body}, {"service", rec.Service}, {"trace_id", rec.TraceID}, {"span_id", rec.SpanID}}
	for _, f := range fields {
		if f.k == "level" && rec.Severity == "" {
			continue
		}
		if err := put(f.k, f.v); err != nil {
			return "", err
		}
	}
	keys := make([]string, 0, len(rec.Attributes))
	for k := range rec.Attributes {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	clashing := map[string]any{}
	for _, k := range keys {
		if otelReserved[k] {
			clashing[k] = rec.Attributes[k]
			continue
		}
		if err := put(k, rec.Attributes[k]); err != nil {
			return "", err
		}
	}
	if len(clashing) > 0 {
		if err := put(otelAttributes, clashing); err != nil {
			return "", err
		}
	}
	b.WriteByte('}')
	return b.String(), nil
}
