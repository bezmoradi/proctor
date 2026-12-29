package simhttp

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/bezmoradi/proctor/protocol/redact"
)

const (
	MaxRemembered     = 10000
	blockToolUse      = "tool_use"
	blockToolResult   = "tool_result"
	roleUser          = "user"
	roleAssistant     = "assistant"
	roleSystem        = "system"
	roleTool          = "tool"
	thinkingRefusal   = "`thinking` or `redacted_thinking` blocks in the latest assistant message cannot be modified. These blocks must remain as they were in the original response."
	missingToolResult = "tool_use ids were found without tool_result blocks immediately after"
)

var (
	anthropicRoles = []string{roleUser, roleAssistant, roleSystem}
	openaiRoles    = []string{"developer", roleSystem, roleUser, roleAssistant, roleTool, "function"}
	responsesRoles = []string{roleUser, roleAssistant, roleSystem, "developer"}
	responsesItems = []string{itemMessage, "file_search_call", "computer_call", "computer_call_output", "web_search_call", itemFunctionCall, itemFunctionOutput,
		"tool_search_call", "tool_search_output", "additional_tools", "configuration_update", "reasoning", "reasoning_deadline", "current_time_reminder",
		"clock_call", "clock_call_output", "compaction", "image_generation_call", "code_interpreter_call", "shell_call", "shell_call_output",
		"apply_patch_call", "apply_patch_call_output", "mcp_list_tools", "mcp_approval_request", "mcp_approval_response", "mcp_call",
		"custom_tool_call_output", "custom_tool_call", "compaction_trigger", itemReference, "program", "program_output",
		"video_metadata_call", "video_metadata_call_output", "video_read_call", "video_read_call_output"}
	responsesInputParts  = []string{partInputText, "input_image", "input_file"}
	responsesUserParts   = []string{partInputText, "input_image", "input_file", "input_audio", "input_video_reference"}
	responsesOutputParts = []string{partOutputText, "refusal"}
)

type servedThinking struct {
	redacted  bool
	text      string
	signature string
	data      string
}

type servedAnswer struct {
	toolIDs  []string
	thinking []servedThinking
}

type remembered struct {
	answer *servedAnswer
	stamp  uint64
}

type rememberedID struct {
	id    string
	stamp uint64
}

type Memory struct {
	mu    sync.Mutex
	byID  map[string]remembered
	order []rememberedID
	stamp uint64
}

func (m *Memory) remember(a *servedAnswer) {
	if a == nil || len(a.toolIDs) == 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.byID == nil {
		m.byID = map[string]remembered{}
	}
	m.stamp++
	for _, id := range a.toolIDs {
		m.byID[id] = remembered{answer: a, stamp: m.stamp}
		m.order = append(m.order, rememberedID{id: id, stamp: m.stamp})
	}
	drop := 0
	for len(m.byID) > MaxRemembered {
		old := m.order[drop]
		drop++
		if m.byID[old.id].stamp == old.stamp {
			delete(m.byID, old.id)
		}
	}
	m.order = m.order[drop:]
	if len(m.order) > 2*MaxRemembered {
		kept := make([]rememberedID, 0, len(m.byID))
		for _, r := range m.order {
			if m.byID[r.id].stamp == r.stamp {
				kept = append(kept, r)
			}
		}
		m.order = kept
	}
}

func (m *Memory) lookup(id string) *servedAnswer {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.byID[id].answer
}

type refusal struct {
	place    string
	text     string
	unquoted string
}

type sent struct{ value any }

func (s sent) String() string { return fmt.Sprint(s.value) }

func (r *refusal) Error() string { return r.at(r.text) }

func (r *refusal) at(text string) string {
	if r.place == "" {
		return text
	}
	return r.place + ": " + text
}

func (r *refusal) because(more string) *refusal {
	return &refusal{place: r.place, text: r.text + more, unquoted: r.unquoted + more}
}

func refuse(place, format string, args ...any) *refusal {
	r := &refusal{place: place, text: fmt.Sprintf(format, args...)}
	unquoted := slices.Clone(args)
	for i, a := range unquoted {
		if _, quoted := a.(sent); quoted {
			unquoted[i] = redact.Mark
		}
	}
	r.unquoted = fmt.Sprintf(format, unquoted...)
	return r
}

type block struct {
	place string
	value map[string]any
}

type turn struct {
	role   string
	first  int
	blocks []block
}

func validateRequest(kind string, in *incoming, mem *Memory) *refusal {
	req, ok := in.body.(map[string]any)
	if !in.hasJSON || !ok {
		return refuse("", "the request body must be a JSON object")
	}
	if kind == KindResponses {
		return validateResponses(req)
	}
	if s, isText := req["model"].(string); !isText || s == "" {
		return refuse("model", "must be the model's name, as text")
	}
	if kind == KindOpenAI {
		return validateOpenAI(req)
	}
	if n, isNum := req["max_tokens"].(json.Number); !isNum || !wholeAtLeastZero(n) {
		return refuse("max_tokens", "must be a whole number of at least 0")
	}
	msgs, isList := req["messages"].([]any)
	if !isList {
		return refuse("messages", "must be a list of messages")
	}
	turns, r := anthropicTurns(msgs)
	if r != nil {
		return r
	}
	if r := checkToolResults(turns); r != nil {
		return r
	}
	return checkThinking(turns, mem)
}

func wholeAtLeastZero(n json.Number) bool {
	i, err := n.Int64()
	return err == nil && i >= 0
}

func anthropicTurns(msgs []any) ([]turn, *refusal) {
	var turns []turn
	for i, e := range msgs {
		at := fmt.Sprintf("messages.%d", i)
		msg, isMap := e.(map[string]any)
		if !isMap {
			return nil, refuse(at, "must be an object with role and content")
		}
		role, _ := msg["role"].(string)
		if !slices.Contains(anthropicRoles, role) {
			return nil, refuse(at+".role", "must be one of %s", strings.Join(anthropicRoles, ", "))
		}
		var blocks []block
		switch c := msg["content"].(type) {
		case string:
			blocks = append(blocks, block{place: at + ".content", value: map[string]any{"type": "text", "text": c}})
		case []any:
			for j, x := range c {
				place := fmt.Sprintf("%s.content.%d", at, j)
				b, isMap := x.(map[string]any)
				if !isMap {
					return nil, refuse(place, "must be an object with a type")
				}
				if t, isText := b["type"].(string); !isText || t == "" {
					return nil, refuse(place+".type", "must be the block's type, as text")
				}
				blocks = append(blocks, block{place: place, value: b})
			}
		default:
			return nil, refuse(at+".content", "must be text or a list of content blocks")
		}
		if n := len(turns); n > 0 && turns[n-1].role == role {
			turns[n-1].blocks = append(turns[n-1].blocks, blocks...)
			continue
		}
		turns = append(turns, turn{role: role, first: i, blocks: blocks})
	}
	return turns, nil
}

func blockType(b block) string {
	t, _ := b.value["type"].(string)
	return t
}

func checkToolResults(turns []turn) *refusal {
	used := map[string]bool{}
	for ti, t := range turns {
		if t.role == roleUser {
			other := ""
			for _, b := range t.blocks {
				if blockType(b) != blockToolResult {
					if other == "" {
						other = blockType(b)
					}
					continue
				}
				if other != "" {
					return refuse(b.place, "tool_result blocks must come first in a user turn, before any other block, and this one comes after a %s block", sent{other})
				}
				id, isText := b.value["tool_use_id"].(string)
				if !isText || !used[id] {
					return refuse(b.place+".tool_use_id", "tool_use_id %v names no tool_use block of an earlier assistant turn", sent{b.value["tool_use_id"]})
				}
			}
		}
		if t.role != roleAssistant {
			continue
		}
		var ids []string
		for _, b := range t.blocks {
			if blockType(b) != blockToolUse {
				continue
			}
			if id, isText := b.value["id"].(string); isText {
				ids = append(ids, id)
				used[id] = true
			}
		}
		if len(ids) == 0 || ti+1 == len(turns) {
			continue
		}
		next := turns[ti+1]
		at := fmt.Sprintf("messages.%d", next.first)
		if next.role != roleUser {
			return refuse(at, "%s: %s; the next message must be a user message that starts with them", missingToolResult, sent{strings.Join(ids, ", ")})
		}
		answered := map[string]bool{}
		for _, b := range next.blocks {
			if blockType(b) != blockToolResult {
				break
			}
			if id, isText := b.value["tool_use_id"].(string); isText {
				answered[id] = true
			}
		}
		var missing []string
		for _, id := range ids {
			if !answered[id] {
				missing = append(missing, id)
			}
		}
		if len(missing) > 0 {
			return refuse(at+".content", "%s: %s", missingToolResult, sent{strings.Join(missing, ", ")})
		}
	}
	return nil
}

func checkThinking(turns []turn, mem *Memory) *refusal {
	last := -1
	for i, t := range turns {
		if t.role == roleAssistant {
			last = i
		}
	}
	if last < 0 {
		return nil
	}
	t := turns[last]
	var want []servedThinking
	seen := map[*servedAnswer]bool{}
	for _, b := range t.blocks {
		if blockType(b) != blockToolUse {
			continue
		}
		id, _ := b.value["id"].(string)
		a := mem.lookup(id)
		if a == nil || seen[a] {
			continue
		}
		seen[a] = true
		want = append(want, a.thinking...)
	}
	if len(seen) == 0 {
		return nil
	}
	n := 0
	for _, b := range t.blocks {
		kind := blockType(b)
		if kind != blockThinking && kind != blockRedacted {
			continue
		}
		if n == len(want) {
			return refuse(b.place, "%s (the sim sent %d such blocks with these tool_use blocks, and this is one more)", thinkingRefusal, len(want))
		}
		if why := thinkingDiffers(want[n], kind, b.value); why != "" {
			return refuse(b.place, "%s (%s)", thinkingRefusal, why)
		}
		n++
	}
	if n < len(want) {
		return refuse(fmt.Sprintf("messages.%d.content", t.first), "%s (the sim sent %d such blocks with these tool_use blocks, and the turn holds %d)", thinkingRefusal, len(want), n)
	}
	return nil
}

func thinkingDiffers(w servedThinking, kind string, b map[string]any) string {
	switch {
	case w.redacted && kind != blockRedacted:
		return "the sim sent a redacted_thinking block here"
	case !w.redacted && kind != blockThinking:
		return "the sim sent a thinking block here"
	case w.redacted:
		if b["data"] != w.data {
			return "its data differs from what the sim sent"
		}
	default:
		if b["signature"] != w.signature {
			return "its signature differs from what the sim sent"
		}
		if w.text != "" && b["thinking"] != w.text {
			return "its thinking differs from what the sim sent"
		}
	}
	return ""
}

func validateOpenAI(req map[string]any) *refusal {
	msgs, isList := req["messages"].([]any)
	if !isList || len(msgs) == 0 {
		return refuse("messages", "must be a list of one or more messages")
	}
	for i, e := range msgs {
		at := fmt.Sprintf("messages.%d", i)
		msg, isMap := e.(map[string]any)
		if !isMap {
			return refuse(at, "must be an object with a role")
		}
		role, _ := msg["role"].(string)
		if !slices.Contains(openaiRoles, role) {
			return refuse(at+".role", "must be one of %s", strings.Join(openaiRoles, ", "))
		}
		if id, isText := msg["tool_call_id"].(string); role == roleTool && (!isText || id == "") {
			return refuse(at+".tool_call_id", "a tool message needs tool_call_id, the id of the tool call it answers")
		}
	}
	return nil
}

func validateResponses(req map[string]any) *refusal {
	for _, key := range []string{"model", "instructions", "previous_response_id"} {
		if v, has := req[key]; has && v != nil {
			if s, isText := v.(string); !isText || key == "model" && s == "" {
				return refuse(key, "must be text")
			}
		}
	}
	for _, key := range []string{"store", "stream", "parallel_tool_calls"} {
		if v, has := req[key]; has && v != nil {
			if _, isBool := v.(bool); !isBool {
				return refuse(key, "must be true or false")
			}
		}
	}
	if v, has := req["tools"]; has && v != nil {
		list, isList := v.([]any)
		if !isList {
			return refuse("tools", "must be a list of tools")
		}
		for i, e := range list {
			tool, isMap := e.(map[string]any)
			if typ, isText := tool["type"].(string); !isMap || !isText || typ == "" {
				return refuse(fmt.Sprintf("tools.%d.type", i), "each tool is an object with a type")
			}
			if name, isText := tool["name"].(string); tool["type"] == "function" && (!isText || name == "") {
				return refuse(fmt.Sprintf("tools.%d.name", i), "a function tool needs name, as text")
			}
		}
	}
	input, has := req["input"]
	if !has || input == nil {
		return nil
	}
	if _, isText := input.(string); isText {
		return nil
	}
	items, isList := input.([]any)
	if !isList {
		return refuse("input", "must be text or a list of input items")
	}
	for i, e := range items {
		at := fmt.Sprintf("input.%d", i)
		item, isMap := e.(map[string]any)
		if !isMap {
			return refuse(at, "must be an object")
		}
		typ, isText := item["type"].(string)
		if t, has := item["type"]; has && t != nil && (!isText || !slices.Contains(responsesItems, typ)) {
			return refuse(at+".type", "must be one of the input item types the API documents: %s", strings.Join(responsesItems, ", "))
		}
		_, hasRole := item["role"]
		if typ == "" && !hasRole && item["id"] != nil {
			typ = itemReference
		}
		switch {
		case typ == itemReference:
			if id, isText := item["id"].(string); !isText || id == "" {
				return refuse(at+".id", "an item_reference item needs id, the ID of the item it references, as text")
			}
		case typ == itemFunctionOutput:
			if id, isText := item["call_id"].(string); !isText || id == "" {
				return refuse(at+".call_id", "a function_call_output item needs call_id, the call_id of the function call it answers")
			}
		case typ == itemFunctionCall:
			for _, key := range []string{"call_id", "name", "arguments"} {
				if _, isText := item[key].(string); !isText {
					return refuse(at+"."+key, "a function_call item needs %s, as text", key)
				}
			}
		case typ == "" || typ == itemMessage:
			role, _ := item["role"].(string)
			if !slices.Contains(responsesRoles, role) {
				return refuse(at+".role", "must be one of %s", strings.Join(responsesRoles, ", "))
			}
			if why := responsesContent(role, item, at); why != nil {
				return why
			}
		}
	}
	return nil
}

func responsesContent(role string, item map[string]any, at string) *refusal {
	content, has := item["content"]
	if !has || content == nil {
		return refuse(at+".content", "a message needs content, as text or a list of content parts")
	}
	if _, isText := content.(string); isText {
		return nil
	}
	parts, isList := content.([]any)
	if !isList {
		return refuse(at+".content", "must be text or a list of content parts")
	}
	allowed := responsesInputParts
	switch role {
	case roleUser:
		allowed = responsesUserParts
	case roleAssistant:
		allowed = slices.Concat(responsesInputParts, responsesOutputParts)
	}
	first := ""
	for j, e := range parts {
		where := fmt.Sprintf("%s.content.%d.type", at, j)
		part, isMap := e.(map[string]any)
		if !isMap {
			return refuse(fmt.Sprintf("%s.content.%d", at, j), "must be an object with a type")
		}
		typ, _ := part["type"].(string)
		if !slices.Contains(allowed, typ) {
			return refuse(where, "a %s message's content part is one of %s, got %s", sent{role}, strings.Join(allowed, ", "), sent{describeType(part["type"])})
		}
		if j == 0 {
			first = typ
		} else if role == roleAssistant && slices.Contains(responsesOutputParts, first) != slices.Contains(responsesOutputParts, typ) {
			return refuse(where, "an assistant message's content parts are all %s, or all %s, got %s after %s", strings.Join(responsesOutputParts, " and "), strings.Join(responsesInputParts, ", "), sent{typ}, sent{first})
		}
	}
	return nil
}

func describeType(v any) string {
	if s, isText := v.(string); isText {
		return fmt.Sprintf("%q", s)
	}
	if v == nil {
		return "no type"
	}
	return fmt.Sprintf("a type that isn't text (%v)", v)
}

type anthropicRefusal struct {
	Type      string             `json:"type"`
	Error     anthropicErrorBody `json:"error"`
	RequestID string             `json:"request_id"`
}

func refusalBody(kind string, r *refusal, seq uint64) any {
	if kind == KindAnthropic {
		return anthropicRefusal{Type: "error", Error: anthropicErrorBody{Type: "invalid_request_error", Message: r.Error()}, RequestID: fmt.Sprintf("req_sim_%d", seq)}
	}
	return openaiError{Error: openaiErrorBody{Message: r.Error(), Type: "invalid_request_error"}}
}
