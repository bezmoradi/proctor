package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/control"
	"github.com/bezmoradi/proctor/protocol/onejson"
)

type connectArgs struct {
	Path            string            `json:"path"`
	ProtocolVersion string            `json:"protocol_version"`
	Headers         map[string]string `json:"headers"`
}

type listArgs struct {
	Meta map[string]any `json:"meta"`
}

type readArgs struct {
	URI  string         `json:"uri"`
	Meta map[string]any `json:"meta"`
}

type callArgs struct {
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments"`
	Meta      map[string]any `json:"meta"`
}

type requestArgs struct {
	Method string         `json:"method"`
	Params map[string]any `json:"params"`
}

func (d *Driver) Call(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	if d.client == nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the mcp driver has no connection")
	}
	start := time.Now()
	if p.Op == OpConnect {
		return d.connect(ctx, p, start)
	}
	if p.Handle == "" {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "%s works on a session: name one an earlier mcp.connect opened with as, in on", p.Op)
	}
	d.mu.Lock()
	s := d.sessions[p.Handle]
	d.mu.Unlock()
	if s == nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "no open MCP session %q; its mcp.connect didn't connect, or the scenario ended", p.Handle)
	}
	var (
		res protocol.CallResult
		err error
	)
	switch p.Op {
	case OpListTools:
		res, err = d.list(ctx, s, p, "tools/list", "tools", toolsFact)
	case OpListResources:
		res, err = d.list(ctx, s, p, "resources/list", "resources", resourcesFact)
	case OpListPrompts:
		res, err = d.list(ctx, s, p, "prompts/list", "prompts", promptsFact)
	case OpReadResource:
		res, err = d.readResource(ctx, s, p)
	case OpCallTool:
		res, err = d.callTool(ctx, s, p)
	case OpRequest:
		res, err = d.request(ctx, s, p)
	default:
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "the mcp driver has no operation %q", p.Op)
	}
	if err != nil {
		return res, err
	}
	res.Evidence.DurationMS = time.Since(start).Milliseconds()
	return res, nil
}

func (d *Driver) connect(ctx context.Context, p protocol.CallParams, start time.Time) (protocol.CallResult, error) {
	if p.Handle != "" {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "%s opens a session; it can't run on one", OpConnect)
	}
	var a connectArgs
	if err := protocol.Decode(p.Args, &a); err != nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "%s: the arguments can't be read: %v", ArgRule, err)
	}
	if err := checkPath(a.Path); err != nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "%s: %v", ArgRule, err)
	}
	for name, value := range a.Headers {
		if control.InHeader(value) {
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "%s: header %s holds a line break or control character once its values are filled in; insert a value without one", ArgRule, name)
		}
	}
	s := &session{endpoint: strings.TrimRight(d.base.String(), "/") + a.Path, headers: a.Headers}
	if c := p.Credential; c != nil {
		switch {
		case c.Value == "":
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "identity %q: the credential is empty", c.Identity)
		case control.InHeader(c.Value):
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "identity %q: the credential contains a line break or control character", c.Identity)
		case c.Scheme == protocol.SchemeBearer:
			s.auth = "Bearer " + c.Value
		case c.Scheme == protocol.SchemeHeader:
			s.auth = c.Value
		default:
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "identity %q: unknown credential scheme %q", c.Identity, c.Scheme)
		}
	}
	version := a.ProtocolVersion
	if version == "" {
		version = DefaultVersion
	}
	ans, err := d.send(ctx, s, "initialize", map[string]any{
		"protocolVersion": version,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": clientName, "version": Version},
	})
	if err != nil {
		return protocol.CallResult{}, err
	}
	fact := map[string]any{"status": ans.status, "headers": headersFact(ans.header), "connected": false, "session": ans.sessionID != "", "error": nil}
	ev := protocol.Evidence{
		Summary:         fmt.Sprintf("initialize %s -> %d", s.endpoint, ans.status),
		RequestExcerpt:  excerpt("POST "+s.endpoint+" ", ans.sent),
		ResponseExcerpt: excerpt("", ans.raw),
	}
	done := func() (protocol.CallResult, error) {
		ev.DurationMS = time.Since(start).Milliseconds()
		return protocol.CallResult{Fact: fact, Evidence: ev}, nil
	}
	if ans.response == nil || ans.response.Error != nil || ans.status != http.StatusOK {
		failed(fact, ans)
		ev.Summary += ", not connected"
		return done()
	}
	var init struct {
		ProtocolVersion string         `json:"protocolVersion"`
		ServerInfo      map[string]any `json:"serverInfo"`
		Capabilities    map[string]any `json:"capabilities"`
		Instructions    string         `json:"instructions"`
	}
	if err := json.Unmarshal(ans.response.Result, &init); err != nil || init.ProtocolVersion == "" {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "initialize: the result isn't an InitializeResult with a protocolVersion: %s", excerpt("", ans.response.Result))
	}
	s.id = ans.sessionID
	s.version = init.ProtocolVersion
	status, body, err := d.notify(ctx, s, "notifications/initialized")
	if err != nil {
		d.end(context.WithoutCancel(ctx), s)
		return protocol.CallResult{}, err
	}
	if status != http.StatusAccepted && status != http.StatusOK && status != http.StatusNoContent {
		d.end(context.WithoutCancel(ctx), s)
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnsupportedResult, "notifications/initialized -> %d, where the transport expects 202 Accepted: %s", status, excerpt("", body))
	}
	fact["connected"] = true
	fact["protocol_version"] = init.ProtocolVersion
	fact["server_info"] = orEmpty(init.ServerInfo)
	fact["capabilities"] = orEmpty(init.Capabilities)
	fact["instructions"] = init.Instructions
	d.mu.Lock()
	d.opened++
	handle := fmt.Sprintf("mcp-%d", d.opened)
	d.sessions[handle] = s
	d.mu.Unlock()
	ev.Summary = fmt.Sprintf("initialize %s -> %d, protocol %s, session %s as %s", s.endpoint, ans.status, init.ProtocolVersion, yesNo(s.id != ""), handle)
	res, _ := done()
	res.Handle = handle
	return res, nil
}

func orEmpty(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

func yesNo(b bool) string {
	if b {
		return "kept"
	}
	return "none"
}

func failed(fact map[string]any, ans answer) {
	if ans.response != nil && ans.response.Error != nil {
		fact["error"] = errorFact(ans.response.Error)
		return
	}
	text := ans.raw
	if !utf8.Valid(text) {
		text = []byte(strings.ToValidUTF8(string(text), "�"))
	}
	fact["body_text"] = cut(string(text), TextBytes)
	if len(text) > TextBytes {
		fact["body_truncated"] = true
	}
}

func errorFact(e *rpcError) map[string]any {
	out := map[string]any{"code": e.Code, "message": e.Message}
	if len(e.Data) > 0 {
		var data any
		if json.Unmarshal(e.Data, &data) == nil {
			out["data"] = data
		}
	}
	return out
}

type shaper func(json.RawMessage, map[string]any) (int, error)

func (d *Driver) list(ctx context.Context, s *session, p protocol.CallParams, method, field string, shape shaper) (protocol.CallResult, error) {
	var a listArgs
	if err := protocol.Decode(p.Args, &a); err != nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "%s: the arguments can't be read: %v", ArgRule, err)
	}
	var items []json.RawMessage
	var notes []any
	var first, last answer
	cursor := ""
	pages := 0
	for {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		if a.Meta != nil {
			params["_meta"] = a.Meta
		}
		ans, err := d.send(ctx, s, method, params)
		if err != nil {
			return protocol.CallResult{}, err
		}
		pages++
		if pages == 1 {
			first = ans
		}
		last = ans
		notes = append(notes, ans.notifications...)
		if ans.response == nil || ans.response.Error != nil || ans.status != http.StatusOK {
			break
		}
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(ans.response.Result, &raw); err != nil {
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "%s: the result isn't an object: %v", method, err)
		}
		list, ok := raw[field]
		if !ok {
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "%s: the result has no %s list", method, field)
		}
		var got []json.RawMessage
		if err := json.Unmarshal(list, &got); err != nil {
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "%s: %s isn't a list: %v", method, field, err)
		}
		items = append(items, got...)
		var next string
		if c, has := raw["nextCursor"]; has && string(c) != "null" {
			if err := json.Unmarshal(c, &next); err != nil {
				return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "%s: nextCursor isn't text: %v", method, err)
			}
		}
		if next == "" {
			break
		}
		if pages >= MaxPages {
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseResponseTooLarge, "%s: the server still gave a nextCursor after %d pages; the driver reads at most %d", method, pages, MaxPages)
		}
		cursor = next
	}
	fact := map[string]any{"status": last.status, "headers": headersFact(last.header), "error": nil}
	addNotes(fact, notes)
	ev := protocol.Evidence{
		RequestExcerpt:  excerpt("POST "+s.endpoint+" ", first.sent),
		ResponseExcerpt: excerpt("", last.raw),
	}
	if last.response == nil || last.response.Error != nil || last.status != http.StatusOK {
		failed(fact, last)
		ev.Summary = fmt.Sprintf("%s -> %d%s", method, last.status, errorSummary(last))
		return protocol.CallResult{Fact: fact, Evidence: ev}, nil
	}
	list, _ := json.Marshal(items)
	n, err := shape(list, fact)
	if err != nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "%s: %v", method, err)
	}
	ev.Summary = fmt.Sprintf("%s -> %d, %d %s", method, last.status, n, field)
	if pages > 1 {
		ev.Summary += fmt.Sprintf(" over %d pages", pages)
	}
	ev.Summary += declinedSummary(last)
	return protocol.CallResult{Fact: fact, Evidence: ev}, nil
}

func toolsFact(raw json.RawMessage, fact map[string]any) (int, error) {
	var list []struct {
		Name         string         `json:"name"`
		Title        *string        `json:"title"`
		Description  *string        `json:"description"`
		InputSchema  map[string]any `json:"inputSchema"`
		OutputSchema map[string]any `json:"outputSchema"`
		Annotations  map[string]any `json:"annotations"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return 0, fmt.Errorf("a tool isn't a Tool object: %v", err)
	}
	names := make([]string, 0, len(list))
	tools := make([]any, 0, len(list))
	for _, t := range list {
		names = append(names, t.Name)
		m := map[string]any{"name": t.Name}
		setText(m, "title", t.Title)
		setText(m, "description", t.Description)
		setObject(m, "input_schema", t.InputSchema)
		setObject(m, "output_schema", t.OutputSchema)
		setObject(m, "annotations", t.Annotations)
		tools = append(tools, m)
	}
	fact["count"], fact["names"], fact["tools"] = len(tools), names, tools
	return len(tools), nil
}

func resourcesFact(raw json.RawMessage, fact map[string]any) (int, error) {
	var list []struct {
		URI         string  `json:"uri"`
		Name        *string `json:"name"`
		Title       *string `json:"title"`
		Description *string `json:"description"`
		MimeType    *string `json:"mimeType"`
		Size        *int64  `json:"size"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return 0, fmt.Errorf("a resource isn't a Resource object: %v", err)
	}
	uris := make([]string, 0, len(list))
	out := make([]any, 0, len(list))
	for _, r := range list {
		uris = append(uris, r.URI)
		m := map[string]any{"uri": r.URI}
		setText(m, "name", r.Name)
		setText(m, "title", r.Title)
		setText(m, "description", r.Description)
		setText(m, "mime_type", r.MimeType)
		if r.Size != nil {
			m["size"] = *r.Size
		}
		out = append(out, m)
	}
	fact["count"], fact["uris"], fact["resources"] = len(out), uris, out
	return len(out), nil
}

func promptsFact(raw json.RawMessage, fact map[string]any) (int, error) {
	var list []struct {
		Name        string  `json:"name"`
		Title       *string `json:"title"`
		Description *string `json:"description"`
		Arguments   []struct {
			Name        string  `json:"name"`
			Description *string `json:"description"`
			Required    *bool   `json:"required"`
		} `json:"arguments"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return 0, fmt.Errorf("a prompt isn't a Prompt object: %v", err)
	}
	names := make([]string, 0, len(list))
	out := make([]any, 0, len(list))
	for _, p := range list {
		names = append(names, p.Name)
		m := map[string]any{"name": p.Name}
		setText(m, "title", p.Title)
		setText(m, "description", p.Description)
		args := make([]any, 0, len(p.Arguments))
		for _, a := range p.Arguments {
			am := map[string]any{"name": a.Name}
			setText(am, "description", a.Description)
			if a.Required != nil {
				am["required"] = *a.Required
			}
			args = append(args, am)
		}
		m["arguments"] = args
		out = append(out, m)
	}
	fact["count"], fact["names"], fact["prompts"] = len(out), names, out
	return len(out), nil
}

func setText(m map[string]any, key string, v *string) {
	if v != nil {
		m[key] = *v
	}
}

func setObject(m map[string]any, key string, v map[string]any) {
	if v != nil {
		m[key] = v
	}
}

func (d *Driver) readResource(ctx context.Context, s *session, p protocol.CallParams) (protocol.CallResult, error) {
	var a readArgs
	if err := protocol.Decode(p.Args, &a); err != nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "%s: the arguments can't be read: %v", ArgRule, err)
	}
	params := map[string]any{"uri": a.URI}
	if a.Meta != nil {
		params["_meta"] = a.Meta
	}
	ans, err := d.send(ctx, s, "resources/read", params)
	if err != nil {
		return protocol.CallResult{}, err
	}
	fact, ev, ok := d.answered(s, ans)
	if !ok {
		return protocol.CallResult{Fact: fact, Evidence: ev}, nil
	}
	var res struct {
		Contents []map[string]any `json:"contents"`
	}
	if err := json.Unmarshal(ans.response.Result, &res); err != nil || res.Contents == nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "resources/read: the result isn't a ReadResourceResult with contents: %s", excerpt("", ans.response.Result))
	}
	var texts []string
	contents := make([]any, 0, len(res.Contents))
	for _, c := range res.Contents {
		contents = append(contents, c)
		if t, ok := c["text"].(string); ok {
			texts = append(texts, t)
		}
	}
	fact["contents"] = contents
	text := strings.Join(texts, "\n")
	fact["text"] = text
	addJSON(fact, texts)
	ev.Summary = fmt.Sprintf("resources/read %s -> %d, %d contents%s", a.URI, ans.status, len(contents), declinedSummary(ans))
	return protocol.CallResult{Fact: fact, Evidence: ev}, nil
}

func (d *Driver) callTool(ctx context.Context, s *session, p protocol.CallParams) (protocol.CallResult, error) {
	var a callArgs
	if err := protocol.Decode(p.Args, &a); err != nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "%s: the arguments can't be read: %v", ArgRule, err)
	}
	args := a.Arguments
	if args == nil {
		args = map[string]any{}
	}
	params := map[string]any{"name": a.Name, "arguments": args}
	if a.Meta != nil {
		params["_meta"] = a.Meta
	}
	ans, err := d.send(ctx, s, "tools/call", params)
	if err != nil {
		return protocol.CallResult{}, err
	}
	fact, ev, ok := d.answered(s, ans)
	if !ok {
		ev.Summary = fmt.Sprintf("tools/call %s -> %d%s", a.Name, ans.status, errorSummary(ans))
		return protocol.CallResult{Fact: fact, Evidence: ev}, nil
	}
	var res struct {
		Content           []map[string]any `json:"content"`
		IsError           bool             `json:"isError"`
		StructuredContent any              `json:"structuredContent"`
		Meta              map[string]any   `json:"_meta"`
	}
	if err := json.Unmarshal(ans.response.Result, &res); err != nil || res.Content == nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "tools/call: the result isn't a CallToolResult with content: %s", excerpt("", ans.response.Result))
	}
	var texts []string
	content := make([]any, 0, len(res.Content))
	for _, c := range res.Content {
		content = append(content, c)
		if t, ok := c["text"].(string); ok && c["type"] == "text" {
			texts = append(texts, t)
		}
	}
	fact["is_error"] = res.IsError
	fact["text"] = strings.Join(texts, "\n")
	fact["content"] = content
	addJSON(fact, texts)
	if res.StructuredContent != nil {
		fact["structured"] = res.StructuredContent
	}
	if res.Meta != nil {
		fact["meta"] = res.Meta
	}
	outcome := "ok"
	if res.IsError {
		outcome = "isError"
	}
	ev.Summary = fmt.Sprintf("tools/call %s -> %d, %s%s", a.Name, ans.status, outcome, declinedSummary(ans))
	return protocol.CallResult{Fact: fact, Evidence: ev}, nil
}

func (d *Driver) request(ctx context.Context, s *session, p protocol.CallParams) (protocol.CallResult, error) {
	var a requestArgs
	if err := protocol.Decode(p.Args, &a); err != nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "%s: the arguments can't be read: %v", ArgRule, err)
	}
	var params any
	if a.Params != nil {
		params = a.Params
	}
	ans, err := d.send(ctx, s, a.Method, params)
	if err != nil {
		return protocol.CallResult{}, err
	}
	fact, ev, ok := d.answered(s, ans)
	if !ok {
		ev.Summary = fmt.Sprintf("%s -> %d%s", a.Method, ans.status, errorSummary(ans))
		return protocol.CallResult{Fact: fact, Evidence: ev}, nil
	}
	var result any
	if err := json.Unmarshal(ans.response.Result, &result); err != nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "%s: the result isn't JSON: %v", a.Method, err)
	}
	fact["result"] = result
	ev.Summary = fmt.Sprintf("%s -> %d%s", a.Method, ans.status, declinedSummary(ans))
	return protocol.CallResult{Fact: fact, Evidence: ev}, nil
}

func (d *Driver) answered(s *session, ans answer) (map[string]any, protocol.Evidence, bool) {
	fact := map[string]any{"status": ans.status, "headers": headersFact(ans.header), "error": nil}
	addNotes(fact, ans.notifications)
	ev := protocol.Evidence{
		RequestExcerpt:  excerpt("POST "+s.endpoint+" ", ans.sent),
		ResponseExcerpt: excerpt("", ans.raw),
		Summary:         fmt.Sprintf("%s -> %d%s", ans.method, ans.status, errorSummary(ans)),
	}
	if ans.response == nil || ans.response.Error != nil || ans.status != http.StatusOK {
		failed(fact, ans)
		return fact, ev, false
	}
	return fact, ev, true
}

func headersFact(h http.Header) map[string][]string {
	out := map[string][]string{}
	for _, name := range slices.Sorted(maps.Keys(h)) {
		lower := strings.ToLower(name)
		if lower == sessionHeader {
			continue
		}
		out[lower] = append(out[lower], h[name]...)
	}
	return out
}

func addNotes(fact map[string]any, notes []any) {
	if len(notes) > 0 {
		fact["notifications"] = notes
	}
}

func addJSON(fact map[string]any, texts []string) {
	if len(texts) != 1 {
		return
	}
	var parsed any
	if onejson.Unmarshal([]byte(texts[0]), &parsed) == nil {
		fact["json"] = parsed
	}
}

func errorSummary(ans answer) string {
	if ans.response != nil && ans.response.Error != nil {
		return fmt.Sprintf(", JSON-RPC error %d", ans.response.Error.Code)
	}
	if ans.response == nil {
		return ", no JSON-RPC answer"
	}
	return ""
}

func declinedSummary(ans answer) string {
	out := ""
	if len(ans.declined) > 0 {
		out += fmt.Sprintf("; answered the server's %s", strings.Join(ans.declined, ", "))
	}
	if ans.dropped > 0 {
		out += fmt.Sprintf("; kept the first %d notifications and dropped %d", MaxNotifications, ans.dropped)
	}
	return out
}

func (d *Driver) Close(ctx context.Context, p protocol.CloseParams) error {
	d.mu.Lock()
	s, ok := d.sessions[p.Handle]
	delete(d.sessions, p.Handle)
	d.mu.Unlock()
	if !ok {
		return nil
	}
	d.end(ctx, s)
	return nil
}

func excerpt(prefix string, b []byte) string {
	text := string(b)
	if len(text) > ExcerptBytes {
		text = cut(text, ExcerptBytes) + "…"
	}
	if !utf8.ValidString(text) {
		text = strings.ToValidUTF8(text, "�")
	}
	return prefix + text
}

func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}
