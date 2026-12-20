package simhttp

import (
	"fmt"
	"strings"
	"time"
)

const (
	itemMessage        = "message"
	itemFunctionCall   = "function_call"
	itemFunctionOutput = "function_call_output"
	itemReference      = "item_reference"
	partInputText      = "input_text"
	partOutputText     = "output_text"
	statusInProgress   = "in_progress"
	statusCompleted    = "completed"
)

func buildResponses(m map[string]any, at string) (*aiAnswer, error) {
	if err := checkKeysIn(m, responsesKeys, at); err != nil {
		return nil, err
	}
	a := &aiAnswer{kind: KindResponses}
	_, hasText := m["text"]
	_, hasCalls := m["function_calls"]
	if !hasText && !hasCalls {
		return nil, fmt.Errorf("%s needs text, function_calls or both", at)
	}
	if hasText {
		s, err := textValue(m["text"], at+".text")
		if err != nil {
			return nil, err
		}
		a.blocks = append(a.blocks, aiBlock{text: s})
	}
	if hasCalls {
		list, ok := m["function_calls"].([]any)
		if !ok || len(list) == 0 {
			return nil, fmt.Errorf("%s.function_calls must list one or more calls, each { call_id, name, arguments }", at)
		}
		ids := map[string]bool{}
		for i, e := range list {
			where := fmt.Sprintf("%s.function_calls[%d]", at, i)
			c, ok := e.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("%s must be a mapping with name and arguments, and call_id if you choose it", where)
			}
			if err := checkKeysIn(c, functionCallKeys, where); err != nil {
				return nil, err
			}
			x, has := c["call_id"]
			id, err := toolID(x, has, where+".call_id", ids)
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
	if err := a.modelAndUsage(m, at, responsesUsage); err != nil {
		return nil, err
	}
	return a, nil
}

func responsesText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []any:
		var parts []string
		for _, e := range x {
			part, ok := e.(map[string]any)
			if !ok || part["type"] != partInputText && part["type"] != partOutputText {
				continue
			}
			if s, ok := part["text"].(string); ok {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

func responsesConversation(req map[string]any) (conversation, bool) {
	var c conversation
	var system []string
	if s, ok := req["instructions"].(string); ok {
		system = append(system, s)
	}
	if id, ok := req["previous_response_id"].(string); ok && id != "" {
		c.followup = true
	}
	switch input := req["input"].(type) {
	case string:
		c.first, c.last = input, input
	case []any:
		firstSeen := false
		for _, e := range input {
			item, ok := e.(map[string]any)
			if !ok {
				continue
			}
			switch {
			case item["type"] == itemFunctionCall, item["type"] == itemFunctionOutput, item["role"] == roleAssistant:
				c.followup = true
			case item["role"] == roleUser:
				text := responsesText(item["content"])
				if !firstSeen {
					c.first, firstSeen = text, true
				}
				c.last = text
			case item["role"] == roleSystem, item["role"] == "developer":
				system = append(system, responsesText(item["content"]))
			}
		}
	default:
		return conversation{}, false
	}
	c.system = strings.Join(system, "\n")
	return c, true
}

type responsesErrorEvent struct {
	Type           string  `json:"type"`
	Code           string  `json:"code"`
	Message        string  `json:"message"`
	Param          *string `json:"param"`
	SequenceNumber int     `json:"sequence_number"`
}

type responsesPart struct {
	Type        string `json:"type"`
	Text        string `json:"text"`
	Annotations []any  `json:"annotations"`
	Logprobs    []any  `json:"logprobs"`
}

type responsesMessage struct {
	ID      string          `json:"id"`
	Type    string          `json:"type"`
	Status  string          `json:"status"`
	Role    string          `json:"role"`
	Content []responsesPart `json:"content"`
}

type responsesCall struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	Status    string `json:"status"`
	CallID    string `json:"call_id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type responsesInputDetails struct {
	CachedTokens     int64 `json:"cached_tokens"`
	CacheWriteTokens int64 `json:"cache_write_tokens"`
}

type responsesOutputDetails struct {
	ReasoningTokens int64 `json:"reasoning_tokens"`
}

type responsesUsageOut struct {
	InputTokens         int64                  `json:"input_tokens"`
	InputTokensDetails  responsesInputDetails  `json:"input_tokens_details"`
	OutputTokens        int64                  `json:"output_tokens"`
	OutputTokensDetails responsesOutputDetails `json:"output_tokens_details"`
	TotalTokens         int64                  `json:"total_tokens"`
}

type responsesReasoning struct {
	Effort  any `json:"effort"`
	Summary any `json:"summary"`
}

type responsesObject struct {
	ID                 string             `json:"id"`
	Object             string             `json:"object"`
	CreatedAt          int64              `json:"created_at"`
	Status             string             `json:"status"`
	CompletedAt        *int64             `json:"completed_at"`
	Error              any                `json:"error"`
	IncompleteDetails  any                `json:"incomplete_details"`
	Instructions       any                `json:"instructions"`
	MaxOutputTokens    any                `json:"max_output_tokens"`
	Model              string             `json:"model"`
	Output             []any              `json:"output"`
	ParallelToolCalls  any                `json:"parallel_tool_calls"`
	PreviousResponseID any                `json:"previous_response_id"`
	Reasoning          responsesReasoning `json:"reasoning"`
	Store              any                `json:"store"`
	ToolChoice         any                `json:"tool_choice"`
	Tools              any                `json:"tools"`
	Usage              *responsesUsageOut `json:"usage"`
	Metadata           any                `json:"metadata"`
}

func requestValue(req map[string]any, key string, fallback any) any {
	if v, ok := req[key]; ok && v != nil {
		return v
	}
	return fallback
}

func (a *aiAnswer) renderResponses(hdr hdrSetter, in answerInput, model string, blocks []aiBlock) ([]byte, error) {
	req, _ := in.body.(map[string]any)
	created := time.Now().Unix()
	var effort any
	if r, ok := req["reasoning"].(map[string]any); ok {
		effort = r["effort"]
	}
	resp := responsesObject{
		ID: fmt.Sprintf("resp_sim_%d", in.seq), Object: "response", CreatedAt: created, Status: statusInProgress,
		Instructions: requestValue(req, "instructions", nil), MaxOutputTokens: requestValue(req, "max_output_tokens", nil), Model: model, Output: []any{},
		ParallelToolCalls: requestValue(req, "parallel_tool_calls", true), PreviousResponseID: requestValue(req, "previous_response_id", nil),
		Reasoning: responsesReasoning{Effort: effort}, Store: requestValue(req, "store", true), ToolChoice: requestValue(req, "tool_choice", "auto"),
		Tools: requestValue(req, "tools", []any{}), Metadata: requestValue(req, "metadata", map[string]any{}),
	}
	output := make([]any, len(blocks))
	calls := 0
	for i, b := range blocks {
		if !b.isTool {
			output[i] = responsesMessage{ID: fmt.Sprintf("msg_sim_%d", in.seq), Type: itemMessage, Status: statusCompleted, Role: roleAssistant, Content: []responsesPart{{Type: partOutputText, Text: b.text, Annotations: []any{}, Logprobs: []any{}}}}
			continue
		}
		raw, err := inputJSON(b.input)
		if err != nil {
			return nil, err
		}
		output[i] = responsesCall{ID: fmt.Sprintf("fc_sim_%d_%d", in.seq, calls), Type: itemFunctionCall, Status: statusCompleted, CallID: b.id, Name: b.name, Arguments: string(raw)}
		calls++
	}
	var usage *responsesUsageOut
	if !a.noUsage {
		usage = &responsesUsageOut{InputTokens: a.in, OutputTokens: a.out, TotalTokens: a.in + a.out}
		for _, d := range []struct {
			src *int64
			dst *int64
		}{{a.cached, &usage.InputTokensDetails.CachedTokens}, {a.cacheCreate, &usage.InputTokensDetails.CacheWriteTokens}, {a.reasoning, &usage.OutputTokensDetails.ReasoningTokens}} {
			if d.src != nil {
				*d.dst = *d.src
			}
		}
	}
	done := resp
	done.Status, done.CompletedAt, done.Output, done.Usage = statusCompleted, &created, output, usage
	if !in.streamed() {
		hdr.Set("Content-Type", "application/json")
		b, err := compactJSON(done)
		if err != nil {
			return nil, err
		}
		return append(b, '\n'), nil
	}
	hdr.Set("Content-Type", eventStreamType)
	hdr.Set("Cache-Control", "no-cache")
	var s sse
	seq := 0
	event := func(typ string, fields map[string]any) {
		fields["type"] = typ
		fields["sequence_number"] = seq
		seq++
		s.send(typ, fields)
	}
	event("response.created", map[string]any{"response": resp})
	event("response.in_progress", map[string]any{"response": resp})
	for i, b := range blocks {
		switch item := output[i].(type) {
		case responsesMessage:
			open := item
			open.Status, open.Content = statusInProgress, []responsesPart{}
			event("response.output_item.added", map[string]any{"output_index": i, "item": open})
			part := responsesPart{Type: partOutputText, Annotations: []any{}, Logprobs: []any{}}
			event("response.content_part.added", map[string]any{"item_id": item.ID, "output_index": i, "content_index": 0, "part": part})
			for _, piece := range textChunks(b.text) {
				event("response.output_text.delta", map[string]any{"item_id": item.ID, "output_index": i, "content_index": 0, "delta": piece, "logprobs": []any{}})
			}
			event("response.output_text.done", map[string]any{"item_id": item.ID, "output_index": i, "content_index": 0, "text": b.text, "logprobs": []any{}})
			event("response.content_part.done", map[string]any{"item_id": item.ID, "output_index": i, "content_index": 0, "part": item.Content[0]})
			event("response.output_item.done", map[string]any{"output_index": i, "item": item})
		case responsesCall:
			open := item
			open.Status, open.Arguments = statusInProgress, ""
			event("response.output_item.added", map[string]any{"output_index": i, "item": open})
			for _, piece := range byteChunks(item.Arguments, jsonChunkBytes) {
				event("response.function_call_arguments.delta", map[string]any{"item_id": item.ID, "output_index": i, "delta": piece})
			}
			event("response.function_call_arguments.done", map[string]any{"item_id": item.ID, "output_index": i, "arguments": item.Arguments})
			event("response.output_item.done", map[string]any{"output_index": i, "item": item})
		}
	}
	event("response.completed", map[string]any{"response": done})
	return s.buf.Bytes(), s.err
}
