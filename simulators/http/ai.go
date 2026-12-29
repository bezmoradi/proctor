package simhttp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/pattern"
)

const (
	KindAnthropic    = "anthropic"
	KindOpenAI       = "openai"
	KindResponses    = "openai_responses"
	DefaultAIModel   = "proctor-sim"
	maxToolNameBytes = 128
	jsonChunkBytes   = 16
	eventStreamType  = "text/event-stream; charset=utf-8"
)

var (
	anthropicStops   = []string{"end_turn", "max_tokens", "stop_sequence", "tool_use", "pause_turn", "refusal", "model_context_window_exceeded", stopCompaction}
	openaiFinishes   = []string{"stop", "length", "tool_calls", "content_filter"}
	aiMatchKeys      = []string{"tools_exactly", "tools_include", "prompt_matches", "first_prompt_matches", "system_matches", "turn"}
	aiTurns          = []string{"first", "followup"}
	anthropicKeys    = []string{"text", "tool_use", "content", "stop_reason", "stop_sequence", "model", "usage", "stream"}
	anthropicBlock   = []string{"text", "tool_use", blockThinking, blockRedacted, blockCompaction, blockRaw}
	modeledBlocks    = []string{"text", "tool_use", blockThinking, blockRedacted, blockCompaction}
	thinkingKeys     = []string{"text", "signature"}
	compactionKeys   = []string{"content", "encrypted_content", "signature"}
	toolUseKeys      = []string{"id", "name", "input"}
	anthropicUsage   = []string{"input_tokens", "output_tokens", usageIterations, usageCacheCreate, usageCacheRead}
	iterationKeys    = []string{"type", "input_tokens", "output_tokens"}
	iterationTypes   = []string{"compaction", "message"}
	openaiKeys       = []string{"text", "tool_calls", "finish_reason", "model", "usage", "stream"}
	toolCallKeys     = []string{"id", "name", "arguments"}
	openaiUsage      = []string{"prompt_tokens", "completion_tokens", usagePromptDetails}
	responsesKeys    = []string{"text", "function_calls", "model", "usage", "stream"}
	functionCallKeys = []string{"call_id", "name", "arguments"}
	responsesUsage   = []string{"input_tokens", "output_tokens", usageInputDetails, usageOutputDetails}
	inputDetailKeys  = []string{usageCached, usageCacheWrite}
	outputDetailKeys = []string{usageReasoning}
	promptDetailKeys = []string{usageCached}
	toolIDRE         = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	maxTokensCounted = int64(1) << 40
	aiStreamKeys     = []string{"pause", "stop_after", "split", "stall", "error", "drop"}
	aiErrorKeys      = []string{"type", "message"}
	maxStreamEvents  = int64(1000000)
	maxStreamSplit   = int64(64)
	eventEnd         = []byte("\n\n")
)

type aiMatch struct {
	kind         string
	toolsExactly []string
	hasExactly   bool
	toolsInclude []string
	prompt       *regexp.Regexp
	promptSrc    string
	first        *regexp.Regexp
	firstSrc     string
	system       *regexp.Regexp
	systemSrc    string
	turn         string
}

const (
	blockThinking      = "thinking"
	blockRedacted      = "redacted_thinking"
	blockCompaction    = "compaction"
	blockRaw           = "block"
	stopCompaction     = "compaction"
	usageIterations    = "iterations"
	usageCacheRead     = "cache_read_input_tokens"
	usageCacheCreate   = "cache_creation_input_tokens"
	usagePromptDetails = "prompt_tokens_details"
	usageCached        = "cached_tokens"
	usageCacheWrite    = "cache_write_tokens"
	usageReasoning     = "reasoning_tokens"
	usageInputDetails  = "input_tokens_details"
	usageOutputDetails = "output_tokens_details"
	usageOmit          = "omit"
	compactOnDemand    = "on_demand"
	compactAtLimit     = "threshold"
	compactEdit        = "compact_20260112"
)

type aiBlock struct {
	text      string
	isTool    bool
	id        string
	name      string
	input     any
	kind      string
	signature string
	data      string
	content   *string
	encrypted string
	raw       map[string]any
}

type aiAnswer struct {
	kind        string
	blocks      []aiBlock
	stop        string
	stopSeq     *string
	model       string
	in          int64
	out         int64
	cacheCreate *int64
	cacheRead   *int64
	cached      *int64
	reasoning   *int64
	noUsage     bool
	iters       []anthropicIteration
	stream      *aiStream
}

type aiStream struct {
	pause     time.Duration
	split     int
	stopAfter int
	stall     time.Duration
	hasError  bool
	errType   string
	errText   string
	drop      bool
}

func checkKeysIn(m map[string]any, allowed []string, at string) error {
	for _, k := range slices.Sorted(maps.Keys(m)) {
		if !slices.Contains(allowed, k) {
			return fmt.Errorf("%s: unknown key %q (allowed: %s)", at, k, strings.Join(allowed, ", "))
		}
	}
	return nil
}

func toolNames(v any, at string) ([]string, error) {
	list, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("%s must list tool names", at)
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(list))
	for _, e := range list {
		s, ok := e.(string)
		if !ok || s == "" {
			return nil, fmt.Errorf("%s: each entry is a tool's name, as text", at)
		}
		if seen[s] {
			return nil, fmt.Errorf("%s names %s twice", at, s)
		}
		seen[s] = true
		out = append(out, s)
	}
	sort.Strings(out)
	return out, nil
}

func buildAIMatch(kind string, v any) (*aiMatch, error) {
	at := "match." + kind
	m, ok := v.(map[string]any)
	if !ok || len(m) == 0 {
		return nil, fmt.Errorf("%s must be a mapping with one or more of %s", at, strings.Join(aiMatchKeys, ", "))
	}
	if err := checkKeysIn(m, aiMatchKeys, at); err != nil {
		return nil, err
	}
	am := &aiMatch{kind: kind}
	var err error
	if x, ok := m["tools_exactly"]; ok {
		if am.toolsExactly, err = toolNames(x, at+".tools_exactly"); err != nil {
			return nil, err
		}
		am.hasExactly = true
	}
	if x, ok := m["tools_include"]; ok {
		if am.toolsInclude, err = toolNames(x, at+".tools_include"); err != nil {
			return nil, err
		}
		if len(am.toolsInclude) == 0 {
			return nil, fmt.Errorf("%s.tools_include must name at least one tool; for a request without tools write tools_exactly: []", at)
		}
	}
	if am.hasExactly && len(am.toolsInclude) > 0 {
		return nil, fmt.Errorf("%s takes tools_exactly or tools_include, not both", at)
	}
	for _, key := range []string{"prompt_matches", "first_prompt_matches", "system_matches"} {
		x, ok := m[key]
		if !ok {
			continue
		}
		src, isText := x.(string)
		if !isText {
			return nil, fmt.Errorf("%s.%s takes an RE2 pattern as text", at, key)
		}
		re, err := pattern.Whole(src)
		if err != nil {
			return nil, fmt.Errorf("%s.%s: invalid RE2 pattern: %v", at, key, err)
		}
		switch key {
		case "prompt_matches":
			am.prompt, am.promptSrc = re, src
		case "first_prompt_matches":
			am.first, am.firstSrc = re, src
		default:
			am.system, am.systemSrc = re, src
		}
	}
	if x, ok := m["turn"]; ok {
		t, isText := x.(string)
		if !isText || !slices.Contains(aiTurns, t) {
			return nil, fmt.Errorf("%s.turn is first (no assistant message yet) or followup (one or more), got %v", at, x)
		}
		am.turn = t
	}
	return am, nil
}

func (m *aiMatch) key() []any {
	return []any{m.kind, m.hasExactly, m.toolsExactly, m.toolsInclude, m.promptSrc, m.prompt != nil, m.firstSrc, m.first != nil, m.systemSrc, m.system != nil, m.turn}
}

func (m *aiMatch) unreadable(body any) *refusal {
	if m.kind != KindResponses || m.prompt == nil && m.first == nil && m.system == nil {
		return nil
	}
	req, _ := body.(map[string]any)
	items, _ := req["input"].([]any)
	for i, e := range items {
		item, _ := e.(map[string]any)
		role, _ := item["role"].(string)
		if typ, _ := item["type"].(string); typ != "" && typ != itemMessage || role == roleAssistant || !slices.Contains(responsesRoles, role) {
			continue
		}
		if why := responsesContent(role, item, fmt.Sprintf("input.%d", i)); why != nil {
			return why.because("; the route's prompt_matches, first_prompt_matches or system_matches can't read the prompt from a part the API doesn't document")
		}
	}
	return nil
}

func (m *aiMatch) holds(body any) bool {
	req, ok := body.(map[string]any)
	if !ok {
		return false
	}
	c, ok := m.conversationOf(req)
	if !ok {
		return false
	}
	names := m.requestTools(req)
	if m.hasExactly {
		if len(names) != len(m.toolsExactly) {
			return false
		}
		for i := range names {
			if names[i] != m.toolsExactly[i] {
				return false
			}
		}
	}
	for _, want := range m.toolsInclude {
		i := sort.SearchStrings(names, want)
		if i == len(names) || names[i] != want {
			return false
		}
	}
	if m.prompt != nil && !m.prompt.MatchString(c.last) {
		return false
	}
	if m.first != nil && !m.first.MatchString(c.first) {
		return false
	}
	if m.turn != "" && (m.turn == "followup") != c.followup {
		return false
	}
	if m.system != nil && !m.system.MatchString(c.system) {
		return false
	}
	return true
}

type conversation struct {
	first    string
	last     string
	system   string
	followup bool
}

func (m *aiMatch) conversationOf(req map[string]any) (conversation, bool) {
	if m.kind == KindResponses {
		return responsesConversation(req)
	}
	msgs, ok := req["messages"].([]any)
	if !ok {
		return conversation{}, false
	}
	return conversation{first: firstUserText(msgs), last: lastUserText(msgs), system: m.systemText(req, msgs), followup: hasAssistant(msgs)}, true
}

func (m *aiMatch) requestTools(req map[string]any) []string {
	list, _ := req["tools"].([]any)
	var names []string
	for _, t := range list {
		tool, ok := t.(map[string]any)
		if !ok {
			continue
		}
		if m.kind == KindOpenAI {
			tool, _ = tool["function"].(map[string]any)
		}
		if name, ok := tool["name"].(string); ok {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

func contentText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []any:
		var parts []string
		for _, e := range x {
			block, ok := e.(map[string]any)
			if !ok || block["type"] != "text" {
				continue
			}
			if s, ok := block["text"].(string); ok {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

func lastUserText(msgs []any) string {
	for _, msg := range slices.Backward(msgs) {
		msg, ok := msg.(map[string]any)
		if ok && msg["role"] == "user" {
			return contentText(msg["content"])
		}
	}
	return ""
}

func firstUserText(msgs []any) string {
	for _, e := range msgs {
		msg, ok := e.(map[string]any)
		if ok && msg["role"] == "user" {
			return contentText(msg["content"])
		}
	}
	return ""
}

func hasAssistant(msgs []any) bool {
	for _, e := range msgs {
		msg, ok := e.(map[string]any)
		if ok && msg["role"] == "assistant" {
			return true
		}
	}
	return false
}

func (m *aiMatch) systemText(req map[string]any, msgs []any) string {
	if m.kind == KindAnthropic {
		return contentText(req["system"])
	}
	var parts []string
	for _, e := range msgs {
		msg, ok := e.(map[string]any)
		if ok && (msg["role"] == "system" || msg["role"] == "developer") {
			parts = append(parts, contentText(msg["content"]))
		}
	}
	return strings.Join(parts, "\n")
}

func toolName(v any, at string) (string, error) {
	s, ok := v.(string)
	switch {
	case !ok || s == "":
		return "", fmt.Errorf("%s.name is required: the tool's name, as text", at)
	case len(s) > maxToolNameBytes:
		return "", fmt.Errorf("%s.name is longer than %d bytes", at, maxToolNameBytes)
	case strings.IndexFunc(s, func(r rune) bool {
		return !(r == '_' || r == '-' || r < utf8.RuneSelf && (unicode.IsLetter(r) || unicode.IsDigit(r)))
	}) >= 0:
		return "", fmt.Errorf("%s.name %q may hold only letters, digits, _ and -", at, s)
	}
	return s, nil
}

func toolID(v any, has bool, at string, seen map[string]bool) (string, error) {
	if !has {
		return "", nil
	}
	s, ok := v.(string)
	if !ok || s == "" {
		return "", fmt.Errorf("%s must be text: the id the call is sent with, of letters, digits, _ and -", at)
	}
	parts, err := splitTemplate(s)
	if err != nil {
		return "", fmt.Errorf("%s: %v", at, err)
	}
	for _, p := range parts {
		if p.text != "" && !toolIDRE.MatchString(p.text) {
			return "", fmt.Errorf("%s %q may hold only letters, digits, _ and -, and templates", at, s)
		}
	}
	if seen[s] {
		return "", fmt.Errorf("%s %q is another call's id in this answer; give each call its own", at, s)
	}
	seen[s] = true
	return s, nil
}

func toolInput(v any, has bool, at string) (any, error) {
	if !has {
		return map[string]any{}, nil
	}
	switch v.(type) {
	case map[string]any, string:
		return v, nil
	}
	return nil, fmt.Errorf("%s must be a mapping, the JSON object the tool is called with, or text, sent as it is, such as JSON cut short", at)
}

func inputJSON(v any) ([]byte, error) {
	if s, ok := v.(string); ok {
		return []byte(s), nil
	}
	return compactJSON(v)
}

func tokenCount(m map[string]any, key, at string) (int64, error) {
	x, ok := m[key]
	if !ok {
		return 0, nil
	}
	n, isNum := x.(json.Number)
	if !isNum {
		return 0, fmt.Errorf("%s.%s must be a whole number", at, key)
	}
	i, err := n.Int64()
	if err != nil || i < 0 || i > maxTokensCounted {
		return 0, fmt.Errorf("%s.%s must be a whole number from 0 to %d", at, key, maxTokensCounted)
	}
	return i, nil
}

func textValue(v any, at string) (string, error) {
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("%s must be text", at)
	}
	return s, nil
}

func buildAIAnswer(kind string, v any, at string) (*aiAnswer, error) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s must be a mapping", at)
	}
	build := buildOpenAI
	switch kind {
	case KindAnthropic:
		build = buildAnthropic
	case KindResponses:
		build = buildResponses
	}
	a, err := build(m, at)
	if err != nil {
		return nil, err
	}
	if x, ok := m["stream"]; ok {
		if a.stream, err = buildAIStream(x, at+".stream"); err != nil {
			return nil, err
		}
	}
	return a, nil
}

func buildAIStream(v any, at string) (*aiStream, error) {
	m, ok := v.(map[string]any)
	if !ok || len(m) == 0 {
		return nil, fmt.Errorf("%s must be a mapping with one or more of %s", at, strings.Join(aiStreamKeys, ", "))
	}
	if err := checkKeysIn(m, aiStreamKeys, at); err != nil {
		return nil, err
	}
	s := &aiStream{stopAfter: -1}
	if x, ok := m["pause"]; ok {
		t, isText := x.(string)
		d, err := duration.Parse(t)
		if !isText || err != nil || d < MinDelay || d > MaxDelay {
			return nil, fmt.Errorf("%s.pause must be a duration from 1ms to 10m, such as 200ms", at)
		}
		s.pause = d
	}
	if x, ok := m["stop_after"]; ok {
		n, isNum := x.(json.Number)
		i, err := n.Int64()
		if !isNum || err != nil || i < 0 || i > maxStreamEvents {
			return nil, fmt.Errorf("%s.stop_after must be a whole number from 0 to %d, the events sent before the stream stops", at, maxStreamEvents)
		}
		s.stopAfter = int(i)
	}
	if x, ok := m["stall"]; ok {
		t, isText := x.(string)
		d, err := duration.Parse(t)
		if !isText || err != nil || d < MinDelay || d > MaxDelay {
			return nil, fmt.Errorf("%s.stall must be a duration from 1ms to 10m, such as 30s", at)
		}
		s.stall = d
	}
	if x, ok := m["split"]; ok {
		n, isNum := x.(json.Number)
		i, err := n.Int64()
		if !isNum || err != nil || i < 1 || i > maxStreamSplit {
			return nil, fmt.Errorf("%s.split must be a whole number from 1 to %d, the most bytes of an event sent in one write", at, maxStreamSplit)
		}
		s.split = int(i)
	}
	if x, ok := m["error"]; ok {
		e, isMap := x.(map[string]any)
		if !isMap {
			return nil, fmt.Errorf("%s.error must be a mapping with type and message", at)
		}
		if err := checkKeysIn(e, aiErrorKeys, at+".error"); err != nil {
			return nil, err
		}
		typ, isText := e["type"].(string)
		if !isText || typ == "" {
			return nil, fmt.Errorf("%s.error.type is required: the error's type, such as overloaded_error", at)
		}
		msg, isText := e["message"].(string)
		if !isText || msg == "" {
			return nil, fmt.Errorf("%s.error.message is required: the error's message, as text", at)
		}
		s.hasError, s.errType, s.errText = true, typ, msg
	}
	if x, ok := m["drop"]; ok {
		if x != true {
			return nil, fmt.Errorf("%s.drop takes true: the connection closes without ending the body", at)
		}
		s.drop = true
	}
	switch {
	case s.hasError && s.drop:
		return nil, fmt.Errorf("%s takes error or drop, not both", at)
	case (s.hasError || s.drop) && s.stopAfter < 0:
		return nil, fmt.Errorf("%s: error and drop need stop_after, the number of events sent before them", at)
	case s.stall > 0 && s.stopAfter < 0:
		return nil, fmt.Errorf("%s: stall needs stop_after, the number of events sent before the stream stalls", at)
	}
	return s, nil
}

func (s *aiStream) describe() string {
	var parts []string
	switch {
	case s.stopAfter == 1:
		parts = append(parts, "stopped after 1 event")
	case s.stopAfter >= 0:
		parts = append(parts, fmt.Sprintf("stopped after %d events", s.stopAfter))
	}
	if s.stall > 0 {
		parts = append(parts, "then stalled "+duration.Format(s.stall))
	}
	switch {
	case s.hasError:
		parts = append(parts, "then error "+s.errType)
	case s.drop:
		parts = append(parts, "then the connection dropped")
	}
	if s.pause > 0 {
		parts = append(parts, "paused "+duration.Format(s.pause)+" between events")
	}
	if s.split > 0 {
		parts = append(parts, fmt.Sprintf("split into writes of 1 to %d bytes per event", s.split))
	}
	return "stream " + strings.Join(parts, ", ")
}

type splitSizes struct {
	most  int
	state uint32
}

const (
	splitMultiplier = 1103515245
	splitIncrement  = 12345
	splitSeed       = 1
	splitShift      = 16
)

func newSplitSizes(most int) *splitSizes {
	return &splitSizes{most: most, state: splitSeed}
}

func (z *splitSizes) next() int {
	z.state = z.state*splitMultiplier + splitIncrement
	return 1 + int(z.state>>splitShift)%z.most
}

func (s *aiStream) cut(kind string, payload []byte, in answerInput) ([]byte, error) {
	if !in.streamed() {
		return nil, fmt.Errorf("its stream changes a streamed answer, and the request's JSON body has no stream: true")
	}
	if s.stopAfter < 0 {
		return payload, nil
	}
	events := streamEvents(payload)
	if s.stopAfter >= len(events) {
		return nil, fmt.Errorf("stream.stop_after is %d, and this stream has %d events; give a number below %d", s.stopAfter, len(events), len(events))
	}
	out := sse{}
	out.buf.Write(bytes.Join(events[:s.stopAfter], nil))
	if s.hasError {
		msg := in.expand(s.errText)
		switch kind {
		case KindAnthropic:
			out.send("error", anthropicError{Type: "error", Error: anthropicErrorBody{Type: s.errType, Message: msg}})
		case KindResponses:
			out.send("error", responsesErrorEvent{Type: "error", Code: s.errType, Message: msg, SequenceNumber: s.stopAfter})
		default:
			out.send("", openaiError{Error: openaiErrorBody{Message: msg, Type: s.errType}})
		}
	}
	return out.buf.Bytes(), out.err
}

func streamEvents(payload []byte) [][]byte {
	var out [][]byte
	for _, e := range bytes.SplitAfter(payload, eventEnd) {
		if len(e) > 0 {
			out = append(out, e)
		}
	}
	return out
}

type anthropicErrorBody struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

type anthropicError struct {
	Type  string             `json:"type"`
	Error anthropicErrorBody `json:"error"`
}

type openaiErrorBody struct {
	Message string  `json:"message"`
	Type    string  `json:"type"`
	Param   *string `json:"param"`
	Code    *string `json:"code"`
}

type openaiError struct {
	Error openaiErrorBody `json:"error"`
}

func buildAnthropic(m map[string]any, at string) (*aiAnswer, error) {
	if err := checkKeysIn(m, anthropicKeys, at); err != nil {
		return nil, err
	}
	a := &aiAnswer{kind: KindAnthropic}
	_, hasContent := m["content"]
	_, hasText := m["text"]
	_, hasTool := m["tool_use"]
	switch {
	case hasContent && (hasText || hasTool):
		return nil, fmt.Errorf("%s takes content, a list of blocks, or text and tool_use, not both", at)
	case !hasContent && !hasText && !hasTool:
		return nil, fmt.Errorf("%s needs text, tool_use or content", at)
	}
	var blocks []map[string]any
	if hasContent {
		list, ok := m["content"].([]any)
		if !ok || len(list) == 0 {
			return nil, fmt.Errorf("%s.content must list one or more blocks, each { text: ... }, { tool_use: { id, name, input } }, { thinking: { text, signature } }, { redacted_thinking: ... }, { compaction: { content, encrypted_content, signature } } or { block: { type, ... } }", at)
		}
		for i, e := range list {
			b, ok := e.(map[string]any)
			if !ok || len(b) != 1 {
				return nil, fmt.Errorf("%s.content[%d] must be one block: { text: ... }, { tool_use: { id, name, input } }, { thinking: { text, signature } }, { redacted_thinking: ... }, { compaction: { content, encrypted_content, signature } } or { block: { type, ... } }", at, i)
			}
			if err := checkKeysIn(b, anthropicBlock, fmt.Sprintf("%s.content[%d]", at, i)); err != nil {
				return nil, err
			}
			blocks = append(blocks, b)
		}
	} else {
		if hasText {
			blocks = append(blocks, map[string]any{"text": m["text"]})
		}
		if hasTool {
			blocks = append(blocks, map[string]any{"tool_use": m["tool_use"]})
		}
	}
	tools, others := 0, 0
	ids := map[string]bool{}
	for i, b := range blocks {
		where := at
		if hasContent {
			where = fmt.Sprintf("%s.content[%d]", at, i)
		}
		if special, ok, err := specialBlock(b, where); ok || err != nil {
			if err != nil {
				return nil, err
			}
			if special.kind == blockCompaction && i != 0 {
				return nil, fmt.Errorf("%s: a compaction block comes first in the answer, as the API sends it", where)
			}
			if special.kind != blockCompaction {
				others++
			}
			a.blocks = append(a.blocks, special)
			continue
		}
		others++
		if t, ok := b["text"]; ok {
			s, err := textValue(t, where+".text")
			if err != nil {
				return nil, err
			}
			a.blocks = append(a.blocks, aiBlock{text: s})
			continue
		}
		tu, ok := b["tool_use"].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s.tool_use must be a mapping with name and input, and id if you choose it", where)
		}
		if err := checkKeysIn(tu, toolUseKeys, where+".tool_use"); err != nil {
			return nil, err
		}
		x, has := tu["id"]
		id, err := toolID(x, has, where+".tool_use.id", ids)
		if err != nil {
			return nil, err
		}
		name, err := toolName(tu["name"], where+".tool_use")
		if err != nil {
			return nil, err
		}
		x, has = tu["input"]
		input, err := toolInput(x, has, where+".tool_use.input")
		if err != nil {
			return nil, err
		}
		a.blocks = append(a.blocks, aiBlock{isTool: true, id: id, name: name, input: input})
		tools++
	}
	compacts := len(a.blocks) > 0 && a.blocks[0].kind == blockCompaction
	a.stop = "end_turn"
	switch {
	case tools > 0:
		a.stop = "tool_use"
	case compacts && others == 0:
		a.stop = stopCompaction
	}
	if x, ok := m["stop_reason"]; ok {
		s, isText := x.(string)
		if !isText || !slices.Contains(anthropicStops, s) {
			return nil, fmt.Errorf("%s.stop_reason must be one of %s", at, strings.Join(anthropicStops, ", "))
		}
		if s == "tool_use" && tools == 0 {
			return nil, fmt.Errorf("%s.stop_reason is tool_use, and the answer has no tool_use block", at)
		}
		if s == stopCompaction && !compacts {
			return nil, fmt.Errorf("%s.stop_reason is compaction, and the answer has no compaction block", at)
		}
		a.stop = s
	}
	if x, ok := m["stop_sequence"]; ok {
		s, isText := x.(string)
		if !isText || s == "" || a.stop != "stop_sequence" {
			return nil, fmt.Errorf("%s.stop_sequence is the text that stopped the answer, given only with stop_reason: stop_sequence", at)
		}
		a.stopSeq = &s
	} else if a.stop == "stop_sequence" {
		return nil, fmt.Errorf("%s: stop_reason: stop_sequence needs stop_sequence, the text that stopped the answer", at)
	}
	if err := a.modelAndUsage(m, at, anthropicUsage); err != nil {
		return nil, err
	}
	return a, nil
}

func rawBlock(v any, at string) (aiBlock, error) {
	m, isMap := v.(map[string]any)
	if !isMap {
		return aiBlock{}, fmt.Errorf("%s must be a mapping: the block as the API sends it, with its type", at)
	}
	kind, isText := m["type"].(string)
	switch {
	case !isText || kind == "":
		return aiBlock{}, fmt.Errorf("%s.type is required: the block's type, as text", at)
	case slices.Contains(modeledBlocks, kind):
		return aiBlock{}, fmt.Errorf("%s.type is %s, which the sim builds itself; write it as { %s: ... }", at, kind, kind)
	}
	return aiBlock{kind: blockRaw, raw: m}, nil
}

func specialBlock(b map[string]any, where string) (aiBlock, bool, error) {
	if v, ok := b[blockRaw]; ok {
		blk, err := rawBlock(v, where+"."+blockRaw)
		return blk, true, err
	}
	if v, ok := b[blockThinking]; ok {
		at := where + "." + blockThinking
		m, isMap := v.(map[string]any)
		if !isMap {
			return aiBlock{}, true, fmt.Errorf("%s must be a mapping with text and, if you choose it, signature", at)
		}
		if err := checkKeysIn(m, thinkingKeys, at); err != nil {
			return aiBlock{}, true, err
		}
		text, isText := m["text"].(string)
		if !isText {
			return aiBlock{}, true, fmt.Errorf("%s.text must be text; give \"\" for thinking whose display is omitted", at)
		}
		blk := aiBlock{kind: blockThinking, text: text}
		if s, has := m["signature"]; has {
			sig, err := opaqueText(s, at+".signature")
			if err != nil {
				return aiBlock{}, true, err
			}
			blk.signature = sig
		}
		return blk, true, nil
	}
	if v, ok := b[blockRedacted]; ok {
		data, err := opaqueText(v, where+"."+blockRedacted)
		if err != nil {
			return aiBlock{}, true, err
		}
		return aiBlock{kind: blockRedacted, data: data}, true, nil
	}
	if v, ok := b[blockCompaction]; ok {
		at := where + "." + blockCompaction
		m, isMap := v.(map[string]any)
		if !isMap {
			return aiBlock{}, true, fmt.Errorf("%s must be a mapping with content and, if you choose them, encrypted_content and signature", at)
		}
		if err := checkKeysIn(m, compactionKeys, at); err != nil {
			return aiBlock{}, true, err
		}
		c, has := m["content"]
		if !has {
			return aiBlock{}, true, fmt.Errorf("%s needs content: the summary, or null for a compaction that wrote none", at)
		}
		blk := aiBlock{kind: blockCompaction}
		if c != nil {
			s, isText := c.(string)
			if !isText {
				return aiBlock{}, true, fmt.Errorf("%s.content must be text, or null for a compaction that wrote no summary", at)
			}
			blk.content = &s
		}
		for _, opaque := range []struct {
			key string
			dst *string
		}{{"encrypted_content", &blk.encrypted}, {"signature", &blk.signature}} {
			if s, has := m[opaque.key]; has {
				val, err := opaqueText(s, at+"."+opaque.key)
				if err != nil {
					return aiBlock{}, true, err
				}
				*opaque.dst = val
			}
		}
		return blk, true, nil
	}
	return aiBlock{}, false, nil
}

func opaqueText(v any, at string) (string, error) {
	s, ok := v.(string)
	if !ok || s == "" {
		return "", fmt.Errorf("%s must be text that isn't empty, sent as it is", at)
	}
	return s, nil
}

func buildOpenAI(m map[string]any, at string) (*aiAnswer, error) {
	if err := checkKeysIn(m, openaiKeys, at); err != nil {
		return nil, err
	}
	a := &aiAnswer{kind: KindOpenAI}
	_, hasText := m["text"]
	_, hasCalls := m["tool_calls"]
	if !hasText && !hasCalls {
		return nil, fmt.Errorf("%s needs text, tool_calls or both", at)
	}
	if hasText {
		s, err := textValue(m["text"], at+".text")
		if err != nil {
			return nil, err
		}
		a.blocks = append(a.blocks, aiBlock{text: s})
	}
	if hasCalls {
		list, ok := m["tool_calls"].([]any)
		if !ok || len(list) == 0 {
			return nil, fmt.Errorf("%s.tool_calls must list one or more calls, each { id, name, arguments }", at)
		}
		ids := map[string]bool{}
		for i, e := range list {
			where := fmt.Sprintf("%s.tool_calls[%d]", at, i)
			c, ok := e.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("%s must be a mapping with name and arguments, and id if you choose it", where)
			}
			if err := checkKeysIn(c, toolCallKeys, where); err != nil {
				return nil, err
			}
			x, has := c["id"]
			id, err := toolID(x, has, where+".id", ids)
			if err != nil {
				return nil, err
			}
			name, err := toolName(c["name"], where)
			if err != nil {
				return nil, err
			}
			x, has = c["arguments"]
			args, err := toolInput(x, has, where+".arguments")
			if err != nil {
				return nil, err
			}
			a.blocks = append(a.blocks, aiBlock{isTool: true, id: id, name: name, input: args})
		}
	}
	a.stop = "stop"
	if hasCalls {
		a.stop = "tool_calls"
	}
	if x, ok := m["finish_reason"]; ok {
		s, isText := x.(string)
		if !isText || !slices.Contains(openaiFinishes, s) {
			return nil, fmt.Errorf("%s.finish_reason must be one of %s", at, strings.Join(openaiFinishes, ", "))
		}
		if s == "tool_calls" && !hasCalls {
			return nil, fmt.Errorf("%s.finish_reason is tool_calls, and the answer has no tool_calls", at)
		}
		a.stop = s
	}
	if err := a.modelAndUsage(m, at, openaiUsage); err != nil {
		return nil, err
	}
	return a, nil
}

func (a *aiAnswer) modelAndUsage(m map[string]any, at string, usageKeys []string) error {
	if x, ok := m["model"]; ok {
		s, isText := x.(string)
		if !isText || s == "" {
			return fmt.Errorf("%s.model must be text", at)
		}
		a.model = s
	}
	x, ok := m["usage"]
	if !ok {
		return nil
	}
	if x == usageOmit {
		a.noUsage = true
		return nil
	}
	u, isMap := x.(map[string]any)
	if !isMap {
		return fmt.Errorf("%s.usage must be %s, for an answer without usage, or a mapping with %s", at, usageOmit, strings.Join(usageKeys, ", "))
	}
	if err := checkKeysIn(u, usageKeys, at+".usage"); err != nil {
		return err
	}
	var err error
	if a.in, err = tokenCount(u, usageKeys[0], at+".usage"); err != nil {
		return err
	}
	if a.out, err = tokenCount(u, usageKeys[1], at+".usage"); err != nil {
		return err
	}
	for _, cache := range []struct {
		key string
		dst **int64
	}{{usageCacheCreate, &a.cacheCreate}, {usageCacheRead, &a.cacheRead}} {
		if _, has := u[cache.key]; has {
			n, err := tokenCount(u, cache.key, at+".usage")
			if err != nil {
				return err
			}
			*cache.dst = &n
		}
	}
	for _, d := range []struct {
		key  string
		keys []string
		dst  []**int64
	}{
		{usageInputDetails, inputDetailKeys, []**int64{&a.cached, &a.cacheCreate}},
		{usageOutputDetails, outputDetailKeys, []**int64{&a.reasoning}},
	} {
		x, has := u[d.key]
		if !has {
			continue
		}
		dm, isMap := x.(map[string]any)
		if !isMap || len(dm) == 0 {
			return fmt.Errorf("%s.usage.%s must be a mapping with one or more of %s", at, d.key, strings.Join(d.keys, ", "))
		}
		if err := checkKeysIn(dm, d.keys, at+".usage."+d.key); err != nil {
			return err
		}
		for i, key := range d.keys {
			if _, has := dm[key]; has {
				n, err := tokenCount(dm, key, at+".usage."+d.key)
				if err != nil {
					return err
				}
				*d.dst[i] = &n
			}
		}
	}
	if x, has := u[usagePromptDetails]; has {
		d, isMap := x.(map[string]any)
		if !isMap || len(d) == 0 {
			return fmt.Errorf("%s.usage.%s must be a mapping with %s", at, usagePromptDetails, usageCached)
		}
		if err := checkKeysIn(d, promptDetailKeys, at+".usage."+usagePromptDetails); err != nil {
			return err
		}
		n, err := tokenCount(d, usageCached, at+".usage."+usagePromptDetails)
		if err != nil {
			return err
		}
		a.cached = &n
	}
	if x, has := u[usageIterations]; has {
		a.iters, err = iterations(x, at+".usage."+usageIterations)
	}
	return err
}

func iterations(x any, at string) ([]anthropicIteration, error) {
	list, isList := x.([]any)
	if !isList || len(list) == 0 {
		return nil, fmt.Errorf("%s must list one or more iterations, each { type, input_tokens, output_tokens }", at)
	}
	out := make([]anthropicIteration, len(list))
	for i, e := range list {
		where := fmt.Sprintf("%s[%d]", at, i)
		m, isMap := e.(map[string]any)
		if !isMap {
			return nil, fmt.Errorf("%s must be a mapping with type, input_tokens and output_tokens", where)
		}
		if err := checkKeysIn(m, iterationKeys, where); err != nil {
			return nil, err
		}
		kind, _ := m["type"].(string)
		if !slices.Contains(iterationTypes, kind) {
			return nil, fmt.Errorf("%s.type must be one of %s", where, strings.Join(iterationTypes, ", "))
		}
		in, err := tokenCount(m, "input_tokens", where)
		if err != nil {
			return nil, err
		}
		o, err := tokenCount(m, "output_tokens", where)
		if err != nil {
			return nil, err
		}
		out[i] = anthropicIteration{Type: kind, InputTokens: in, OutputTokens: o}
	}
	return out, nil
}

func (a *aiAnswer) templated() []any {
	var out []any
	for _, b := range a.blocks {
		switch {
		case b.isTool:
			out = append(out, b.input)
			if b.id != "" {
				out = append(out, b.id)
			}
		case b.kind == blockRaw:
			out = append(out, b.raw)
		case b.kind == blockRedacted:
		case b.kind == blockCompaction:
			if b.content != nil {
				out = append(out, *b.content)
			}
		default:
			out = append(out, b.text)
		}
	}
	if a.model != "" {
		out = append(out, a.model)
	}
	if a.stream != nil && a.stream.hasError {
		out = append(out, a.stream.errText)
	}
	return out
}

func (in answerInput) streamed() bool {
	m, ok := in.body.(map[string]any)
	return ok && in.hasJSON && m["stream"] == true
}

func (in answerInput) requestModel() string {
	if m, ok := in.body.(map[string]any); ok && in.hasJSON {
		if s, ok := m["model"].(string); ok && s != "" {
			return s
		}
	}
	return DefaultAIModel
}

func (in answerInput) compaction() string {
	m, ok := in.body.(map[string]any)
	if !ok || !in.hasJSON {
		return ""
	}
	if _, has := m["compaction"]; has {
		return compactOnDemand
	}
	cm, _ := m["context_management"].(map[string]any)
	edits, _ := cm["edits"].([]any)
	for _, e := range edits {
		if edit, isMap := e.(map[string]any); isMap && edit["type"] == compactEdit {
			return compactAtLimit
		}
	}
	return ""
}

func (in answerInput) includeUsage() bool {
	m, ok := in.body.(map[string]any)
	if !ok || !in.hasJSON {
		return false
	}
	opts, ok := m["stream_options"].(map[string]any)
	return ok && opts["include_usage"] == true
}

type sse struct {
	buf bytes.Buffer
	err error
}

func (s *sse) send(event string, v any) {
	if s.err != nil {
		return
	}
	b, err := compactJSON(v)
	if err != nil {
		s.err = err
		return
	}
	if event != "" {
		s.buf.WriteString("event: " + event + "\n")
	}
	s.buf.WriteString("data: ")
	s.buf.Write(b)
	s.buf.WriteString("\n\n")
}

type anthropicText struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type anthropicToolUse struct {
	Type  string `json:"type"`
	ID    string `json:"id"`
	Name  string `json:"name"`
	Input any    `json:"input"`
}

type anthropicThinking struct {
	Type      string `json:"type"`
	Thinking  string `json:"thinking"`
	Signature string `json:"signature"`
}

type anthropicRedacted struct {
	Type string `json:"type"`
	Data string `json:"data"`
}

type anthropicCompaction struct {
	Type             string  `json:"type"`
	Content          *string `json:"content"`
	EncryptedContent string  `json:"encrypted_content"`
	Signature        *string `json:"signature"`
}

type anthropicUsageOut struct {
	InputTokens              int64                `json:"input_tokens"`
	CacheCreationInputTokens *int64               `json:"cache_creation_input_tokens,omitempty"`
	CacheReadInputTokens     *int64               `json:"cache_read_input_tokens,omitempty"`
	OutputTokens             int64                `json:"output_tokens"`
	Iterations               []anthropicIteration `json:"iterations,omitempty"`
}

func (a *aiAnswer) anthropicUsage(whole bool) *anthropicUsageOut {
	if a.noUsage {
		return nil
	}
	u := &anthropicUsageOut{InputTokens: a.in, CacheCreationInputTokens: a.cacheCreate, CacheReadInputTokens: a.cacheRead}
	if whole {
		u.OutputTokens, u.Iterations = a.out, a.iters
	}
	return u
}

func (a *aiAnswer) deltaUsage() *anthropicDeltaUsage {
	if a.noUsage {
		return nil
	}
	u := &anthropicDeltaUsage{CacheCreationInputTokens: a.cacheCreate, CacheReadInputTokens: a.cacheRead, OutputTokens: a.out, Iterations: a.iters}
	if a.cacheCreate != nil || a.cacheRead != nil {
		in := a.in
		u.InputTokens = &in
	}
	return u
}

type anthropicIteration struct {
	Type         string `json:"type"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
}

type anthropicMessage struct {
	ID           string             `json:"id"`
	Type         string             `json:"type"`
	Role         string             `json:"role"`
	Model        string             `json:"model"`
	Content      []any              `json:"content"`
	StopReason   *string            `json:"stop_reason"`
	StopSequence *string            `json:"stop_sequence"`
	Usage        *anthropicUsageOut `json:"usage,omitempty"`
}

type anthropicStopDelta struct {
	StopReason   string  `json:"stop_reason"`
	StopSequence *string `json:"stop_sequence"`
}

type anthropicDeltaUsage struct {
	InputTokens              *int64               `json:"input_tokens,omitempty"`
	CacheCreationInputTokens *int64               `json:"cache_creation_input_tokens,omitempty"`
	CacheReadInputTokens     *int64               `json:"cache_read_input_tokens,omitempty"`
	OutputTokens             int64                `json:"output_tokens"`
	Iterations               []anthropicIteration `json:"iterations,omitempty"`
}

type anthropicMessageDelta struct {
	Type  string               `json:"type"`
	Delta anthropicStopDelta   `json:"delta"`
	Usage *anthropicDeltaUsage `json:"usage,omitempty"`
}

func textChunks(s string) []string {
	var out []string
	start := 0
	for i := 1; i < len(s); i++ {
		if s[i] == ' ' && s[i-1] != ' ' {
			out = append(out, s[start:i])
			start = i
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}

func byteChunks(s string, size int) []string {
	var out []string
	for len(s) > size {
		cut := size
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		if cut == 0 {
			cut = size
		}
		out = append(out, s[:cut])
		s = s[cut:]
	}
	if s != "" {
		out = append(out, s)
	}
	return out
}

func (a *aiAnswer) render(hdr hdrSetter, in answerInput) ([]byte, *servedAnswer, error) {
	model := a.model
	if model == "" {
		model = in.requestModel()
	} else {
		model = in.expand(model)
	}
	blocks := make([]aiBlock, len(a.blocks))
	ids := map[string]bool{}
	calls := 0
	for i, b := range a.blocks {
		blocks[i] = b
		switch {
		case b.isTool:
			if text, ok := b.input.(string); ok {
				blocks[i].input = in.expand(text)
			} else {
				blocks[i].input = in.fill(b.input)
			}
			id := in.expand(b.id)
			switch {
			case b.id == "" && a.kind == KindAnthropic:
				id = fmt.Sprintf("toolu_sim_%d_%d", in.seq, i)
			case b.id == "":
				id = fmt.Sprintf("call_sim_%d_%d", in.seq, calls)
			}
			calls++
			switch {
			case !toolIDRE.MatchString(id):
				return nil, nil, badCallID{call: b.name, id: id, from: b.id, why: "may hold only letters, digits, _ and -"}
			case ids[id]:
				return nil, nil, badCallID{call: b.name, id: id, from: b.id, why: "is another call's id in this answer"}
			}
			ids[id] = true
			blocks[i].id = id
		case b.kind == blockRaw:
			raw, isMap := in.fill(b.raw).(map[string]any)
			if !isMap {
				return nil, nil, fmt.Errorf("block %v didn't stay a mapping once its templates were filled", b.raw["type"])
			}
			blocks[i].raw = raw
		case b.kind == blockCompaction:
			if b.content != nil {
				c := in.expand(*b.content)
				blocks[i].content = &c
			}
		case b.kind == blockThinking:
			blocks[i].text = in.expand(b.text)
			if b.signature == "" {
				blocks[i].signature = fmt.Sprintf("sig_sim_%d_%d", in.seq, i)
			}
		case b.kind != blockRedacted:
			blocks[i].text = in.expand(b.text)
		}
	}
	render := a.renderOpenAI
	switch a.kind {
	case KindAnthropic:
		render = a.renderAnthropic
	case KindResponses:
		render = a.renderResponses
	}
	payload, err := render(hdr, in, model, blocks)
	if err != nil {
		return nil, nil, err
	}
	var served *servedAnswer
	if a.kind == KindAnthropic {
		served = servedOf(blocks)
	}
	if a.stream == nil {
		return payload, served, nil
	}
	payload, err = a.stream.cut(a.kind, payload, in)
	if err != nil {
		return nil, nil, err
	}
	return payload, served, nil
}

func servedOf(blocks []aiBlock) *servedAnswer {
	var sa servedAnswer
	for _, b := range blocks {
		switch {
		case b.isTool:
			sa.toolIDs = append(sa.toolIDs, b.id)
		case b.kind == blockThinking:
			sa.thinking = append(sa.thinking, servedThinking{text: b.text, signature: b.signature})
		case b.kind == blockRedacted:
			sa.thinking = append(sa.thinking, servedThinking{redacted: true, data: b.data})
		}
	}
	return &sa
}

type hdrSetter interface {
	Get(string) string
	Set(string, string)
}

type badCallID struct{ call, id, from, why string }

func (b badCallID) Error() string {
	return fmt.Sprintf("tool call %s's id %q, from %q, %s", b.call, b.id, b.from, b.why)
}

func (b badCallID) hidden() string {
	return fmt.Sprintf("tool call %s's id, from %q, %s", b.call, b.from, b.why)
}

func (a *aiAnswer) renderAnthropic(hdr hdrSetter, in answerInput, model string, blocks []aiBlock) ([]byte, error) {
	id := fmt.Sprintf("msg_sim_%d", in.seq)
	mode := in.compaction()
	content := make([]any, len(blocks))
	for i, b := range blocks {
		switch {
		case b.isTool:
			content[i] = anthropicToolUse{Type: "tool_use", ID: b.id, Name: b.name, Input: b.input}
		case b.kind == blockThinking:
			content[i] = anthropicThinking{Type: blockThinking, Thinking: b.text, Signature: b.signature}
		case b.kind == blockRaw:
			content[i] = b.raw
		case b.kind == blockRedacted:
			content[i] = anthropicRedacted{Type: blockRedacted, Data: b.data}
		case b.kind == blockCompaction:
			switch {
			case mode == "":
				return nil, errors.New("the answer has a compaction block, and the request asks for no compaction: it has neither a top-level compaction parameter nor a compact_20260112 edit in context_management")
			case mode == compactOnDemand && len(blocks) > 1:
				return nil, errors.New("the request asks for compaction on demand (a top-level compaction parameter), whose answer is the compaction block alone, and the answer has other blocks after it")
			}
			enc, sig := b.encrypted, b.signature
			if enc == "" {
				enc = fmt.Sprintf("enc_sim_%d_%d", in.seq, i)
			}
			if sig == "" {
				sig = fmt.Sprintf("sig_sim_%d_%d", in.seq, i)
			}
			content[i] = anthropicCompaction{Type: blockCompaction, Content: b.content, EncryptedContent: enc, Signature: &sig}
		default:
			content[i] = anthropicText{Type: "text", Text: b.text}
		}
	}
	stop := a.stop
	if !in.streamed() {
		for _, b := range blocks {
			if _, text := b.input.(string); b.isTool && text {
				return nil, fmt.Errorf("tool_use %s gives its input as text, which Anthropic's API sends only in a stream, and the request's JSON body has no stream: true", b.name)
			}
		}
		hdr.Set("Content-Type", "application/json")
		b, err := compactJSON(anthropicMessage{ID: id, Type: "message", Role: "assistant", Model: model, Content: content, StopReason: &stop, StopSequence: a.stopSeq, Usage: a.anthropicUsage(true)})
		if err != nil {
			return nil, err
		}
		return append(b, '\n'), nil
	}
	hdr.Set("Content-Type", eventStreamType)
	hdr.Set("Cache-Control", "no-cache")
	var s sse
	s.send("message_start", struct {
		Type    string           `json:"type"`
		Message anthropicMessage `json:"message"`
	}{"message_start", anthropicMessage{ID: id, Type: "message", Role: "assistant", Model: model, Content: []any{}, Usage: a.anthropicUsage(false)}})
	type blockEvent struct {
		Type         string `json:"type"`
		Index        int    `json:"index"`
		ContentBlock any    `json:"content_block,omitempty"`
		Delta        any    `json:"delta,omitempty"`
	}
	type textDelta struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	type jsonDelta struct {
		Type        string `json:"type"`
		PartialJSON string `json:"partial_json"`
	}
	type thinkingDelta struct {
		Type     string `json:"type"`
		Thinking string `json:"thinking"`
	}
	type signatureDelta struct {
		Type      string `json:"type"`
		Signature string `json:"signature"`
	}
	type compactionDelta struct {
		Type             string  `json:"type"`
		Content          *string `json:"content"`
		EncryptedContent string  `json:"encrypted_content"`
	}
	type bare struct {
		Type string `json:"type"`
	}
	for i, b := range blocks {
		switch {
		case b.isTool:
			tu := content[i].(anthropicToolUse)
			tu.Input = map[string]any{}
			s.send("content_block_start", blockEvent{Type: "content_block_start", Index: i, ContentBlock: tu})
		case b.kind == blockThinking:
			s.send("content_block_start", blockEvent{Type: "content_block_start", Index: i, ContentBlock: anthropicThinking{Type: blockThinking}})
		case b.kind == blockCompaction && mode == compactAtLimit:
			whole := content[i].(anthropicCompaction)
			empty := ""
			s.send("content_block_start", blockEvent{Type: "content_block_start", Index: i, ContentBlock: anthropicCompaction{Type: blockCompaction, Content: &empty, Signature: whole.Signature}})
		case b.kind == blockRedacted, b.kind == blockCompaction, b.kind == blockRaw:
			s.send("content_block_start", blockEvent{Type: "content_block_start", Index: i, ContentBlock: content[i]})
		default:
			s.send("content_block_start", blockEvent{Type: "content_block_start", Index: i, ContentBlock: anthropicText{Type: "text", Text: ""}})
		}
		if i == 0 {
			s.send("ping", bare{"ping"})
		}
		switch {
		case b.kind == blockThinking:
			parts := textChunks(b.text)
			if len(parts) == 0 {
				parts = []string{""}
			}
			for _, part := range parts {
				s.send("content_block_delta", blockEvent{Type: "content_block_delta", Index: i, Delta: thinkingDelta{"thinking_delta", part}})
			}
			s.send("content_block_delta", blockEvent{Type: "content_block_delta", Index: i, Delta: signatureDelta{"signature_delta", content[i].(anthropicThinking).Signature}})
		case b.kind == blockCompaction && mode == compactAtLimit:
			whole := content[i].(anthropicCompaction)
			s.send("content_block_delta", blockEvent{Type: "content_block_delta", Index: i, Delta: compactionDelta{"compaction_delta", whole.Content, whole.EncryptedContent}})
		case b.kind == blockRedacted, b.kind == blockCompaction, b.kind == blockRaw:
		case b.isTool:
			raw, err := inputJSON(b.input)
			if err != nil {
				return nil, err
			}
			s.send("content_block_delta", blockEvent{Type: "content_block_delta", Index: i, Delta: jsonDelta{"input_json_delta", ""}})
			for _, part := range byteChunks(string(raw), jsonChunkBytes) {
				s.send("content_block_delta", blockEvent{Type: "content_block_delta", Index: i, Delta: jsonDelta{"input_json_delta", part}})
			}
		default:
			for _, part := range textChunks(b.text) {
				s.send("content_block_delta", blockEvent{Type: "content_block_delta", Index: i, Delta: textDelta{"text_delta", part}})
			}
		}
		s.send("content_block_stop", blockEvent{Type: "content_block_stop", Index: i})
	}
	s.send("message_delta", anthropicMessageDelta{Type: "message_delta", Delta: anthropicStopDelta{StopReason: stop, StopSequence: a.stopSeq}, Usage: a.deltaUsage()})
	s.send("message_stop", bare{"message_stop"})
	return s.buf.Bytes(), s.err
}

type openaiFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type openaiToolCall struct {
	ID       string         `json:"id"`
	Type     string         `json:"type"`
	Function openaiFunction `json:"function"`
}

type openaiMessage struct {
	Role        string           `json:"role"`
	Content     *string          `json:"content"`
	Refusal     *string          `json:"refusal"`
	ToolCalls   []openaiToolCall `json:"tool_calls,omitempty"`
	Annotations []any            `json:"annotations"`
}

type openaiChoice struct {
	Index        int           `json:"index"`
	Message      openaiMessage `json:"message"`
	Logprobs     any           `json:"logprobs"`
	FinishReason string        `json:"finish_reason"`
}

type openaiUsageOut struct {
	PromptTokens        int64                `json:"prompt_tokens"`
	CompletionTokens    int64                `json:"completion_tokens"`
	TotalTokens         int64                `json:"total_tokens"`
	PromptTokensDetails *openaiPromptDetails `json:"prompt_tokens_details,omitempty"`
}

type openaiPromptDetails struct {
	CachedTokens int64 `json:"cached_tokens"`
}

type openaiCompletion struct {
	ID      string          `json:"id"`
	Object  string          `json:"object"`
	Created int64           `json:"created"`
	Model   string          `json:"model"`
	Choices []openaiChoice  `json:"choices"`
	Usage   *openaiUsageOut `json:"usage,omitempty"`
}

type openaiChunkChoice struct {
	Index        int     `json:"index"`
	Delta        any     `json:"delta"`
	Logprobs     any     `json:"logprobs"`
	FinishReason *string `json:"finish_reason"`
}

type openaiChunk struct {
	ID      string              `json:"id"`
	Object  string              `json:"object"`
	Created int64               `json:"created"`
	Model   string              `json:"model"`
	Choices []openaiChunkChoice `json:"choices"`
}

type openaiChunkWithUsage struct {
	ID      string              `json:"id"`
	Object  string              `json:"object"`
	Created int64               `json:"created"`
	Model   string              `json:"model"`
	Choices []openaiChunkChoice `json:"choices"`
	Usage   *openaiUsageOut     `json:"usage"`
}

func (a *aiAnswer) renderOpenAI(hdr hdrSetter, in answerInput, model string, blocks []aiBlock) ([]byte, error) {
	id := fmt.Sprintf("chatcmpl-sim-%d", in.seq)
	created := time.Now().Unix()
	var text *string
	var calls []openaiToolCall
	for _, b := range blocks {
		if !b.isTool {
			t := b.text
			text = &t
			continue
		}
		raw, err := inputJSON(b.input)
		if err != nil {
			return nil, err
		}
		calls = append(calls, openaiToolCall{ID: b.id, Type: "function", Function: openaiFunction{Name: b.name, Arguments: string(raw)}})
	}
	var usage *openaiUsageOut
	if !a.noUsage {
		usage = &openaiUsageOut{PromptTokens: a.in, CompletionTokens: a.out, TotalTokens: a.in + a.out}
		if a.cached != nil {
			usage.PromptTokensDetails = &openaiPromptDetails{CachedTokens: *a.cached}
		}
	}
	if !in.streamed() {
		hdr.Set("Content-Type", "application/json")
		b, err := compactJSON(openaiCompletion{ID: id, Object: "chat.completion", Created: created, Model: model, Choices: []openaiChoice{{Index: 0, Message: openaiMessage{Role: "assistant", Content: text, ToolCalls: calls, Annotations: []any{}}, FinishReason: a.stop}}, Usage: usage})
		if err != nil {
			return nil, err
		}
		return append(b, '\n'), nil
	}
	hdr.Set("Content-Type", eventStreamType)
	hdr.Set("Cache-Control", "no-cache")
	withUsage := in.includeUsage() && usage != nil
	var s sse
	chunk := func(delta any, finish *string) {
		choices := []openaiChunkChoice{{Index: 0, Delta: delta, FinishReason: finish}}
		if withUsage {
			s.send("", openaiChunkWithUsage{ID: id, Object: "chat.completion.chunk", Created: created, Model: model, Choices: choices})
			return
		}
		s.send("", openaiChunk{ID: id, Object: "chat.completion.chunk", Created: created, Model: model, Choices: choices})
	}
	type firstDelta struct {
		Role    string  `json:"role"`
		Content *string `json:"content"`
		Refusal *string `json:"refusal"`
	}
	type contentDelta struct {
		Content string `json:"content"`
	}
	type functionDelta struct {
		Name      string `json:"name,omitempty"`
		Arguments string `json:"arguments"`
	}
	type callDelta struct {
		Index    int           `json:"index"`
		ID       string        `json:"id,omitempty"`
		Type     string        `json:"type,omitempty"`
		Function functionDelta `json:"function"`
	}
	type callsDelta struct {
		ToolCalls []callDelta `json:"tool_calls"`
	}
	first := firstDelta{Role: "assistant"}
	if text != nil {
		empty := ""
		first.Content = &empty
	}
	chunk(first, nil)
	if text != nil {
		for _, part := range textChunks(*text) {
			chunk(contentDelta{part}, nil)
		}
	}
	for i, c := range calls {
		chunk(callsDelta{[]callDelta{{Index: i, ID: c.ID, Type: "function", Function: functionDelta{Name: c.Function.Name}}}}, nil)
		for _, part := range byteChunks(c.Function.Arguments, jsonChunkBytes) {
			chunk(callsDelta{[]callDelta{{Index: i, Function: functionDelta{Arguments: part}}}}, nil)
		}
	}
	stop := a.stop
	chunk(struct{}{}, &stop)
	if withUsage {
		s.send("", openaiChunkWithUsage{ID: id, Object: "chat.completion.chunk", Created: created, Model: model, Choices: []openaiChunkChoice{}, Usage: usage})
	}
	if s.err != nil {
		return nil, s.err
	}
	s.buf.WriteString("data: [DONE]\n\n")
	return s.buf.Bytes(), nil
}

var aiKinds = []string{KindAnthropic, KindOpenAI, KindResponses}

const (
	errAIStatus       = "an anthropic, openai or openai_responses answer is a model's reply, status 200; answer an error with status and json"
	errOwnContentType = "an anthropic, openai or openai_responses answer, which is JSON or, for a request with stream: true, text/event-stream, or an error, which is JSON"
	errErrorStatus    = "an error answer takes its status from the catalog; remove status"
)

func aiKindsText(last string) string {
	return strings.Join(aiKinds[:len(aiKinds)-1], ", ") + " " + last + " " + aiKinds[len(aiKinds)-1]
}

func answerBodiesText(conj string, extra ...string) string {
	bodies := append(append(append([]string{"json", "text"}, extra...), aiKinds...), "error")
	return strings.Join(bodies[:len(bodies)-1], ", ") + " " + conj + " " + bodies[len(bodies)-1]
}
