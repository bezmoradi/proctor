package desktop

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/bezmoradi/proctor/protocol"
)

const (
	chainMargin = 500 * time.Millisecond
	soundLimit  = 8 << 20

	treeCutReason  = "the walk stopped at 2,000 nodes, 4 MiB of text or 64 levels deep, before the end of the tree"
	treeUnreadOne  = "1 node of the tree couldn't be read, so it and what it holds are left out"
	treeUnreadMany = "%d nodes of the tree couldn't be read, so they and what they hold are left out"
)

func (d *Driver) Call(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	if d.wrapper == nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the desktop driver has no connection")
	}
	start := time.Now()
	args, _ := p.Args.(map[string]any)
	if args == nil {
		args = map[string]any{}
	}
	var (
		fact    map[string]any
		summary string
		request string
		err     error
	)
	switch p.Op {
	case OpKeys:
		fact, summary, request, err = d.callKeys(ctx, args, p.Files)
	case OpType:
		fact, summary, request, err = d.callType(ctx, args)
	case OpAudio:
		fact, summary, request, err = d.callAudio(ctx, args, p.Files)
	case OpClipboard:
		fact, summary, err = d.callClipboard(ctx, args)
	case OpSetClipboard:
		fact, summary, err = d.callSetClipboard(ctx, args)
	case OpWindow:
		fact, summary, err = d.callWindow(ctx, args)
	case OpText:
		fact, summary, err = d.callText(ctx, args)
	default:
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "the desktop driver has no operation %q", p.Op)
	}
	if err != nil {
		return protocol.CallResult{}, err
	}
	return protocol.CallResult{Fact: fact, Evidence: protocol.Evidence{Summary: summary, RequestExcerpt: request, DurationMS: time.Since(start).Milliseconds()}}, nil
}

func (d *Driver) matcher(alias string) (map[string]any, error) {
	w := d.policy.Windows[alias]
	if w == nil {
		return nil, protocol.Errorf(protocol.CauseInvalidRequest, "window %q isn't an alias in the desktop driver's policy; name one of its windows (%s)", alias, WindowRule)
	}
	m := map[string]any{}
	if w.Title != "" {
		m["title"] = w.Title
	}
	if w.TitlePrefix != "" {
		m["title_prefix"] = w.TitlePrefix
	}
	if w.Class != "" {
		m["class"] = w.Class
	}
	return m, nil
}

func (d *Driver) withWindow(req map[string]any, args map[string]any) (string, error) {
	alias, _ := args["window"].(string)
	if alias == "" {
		return "", nil
	}
	m, err := d.matcher(alias)
	if err != nil {
		return "", err
	}
	req["window"], req["alias"] = m, alias
	return alias, nil
}

func into(alias string) string {
	if alias == "" {
		return "the focused window"
	}
	return "window " + alias
}

func (d *Driver) callKeys(ctx context.Context, args map[string]any, files map[string]protocol.File) (map[string]any, string, string, error) {
	list, _ := args["keys"].([]any)
	var chain [][]any
	var shown []string
	waits := 0
	for _, raw := range list {
		item, _ := raw.(map[string]any)
		for kind, val := range item {
			if kind == "wait_ms" {
				n, ok := wholeNumber(val)
				if !ok {
					return nil, "", "", protocol.Errorf(protocol.CauseInvalidRequest, "wait_ms %v isn't a whole number (%s)", val, ArgRule)
				}
				waits += n
				chain = append(chain, []any{"wait", n})
				shown = append(shown, fmt.Sprintf("wait %d ms", n))
				continue
			}
			combo, _ := val.(string)
			if !comboRE.MatchString(combo) {
				return nil, "", "", protocol.Errorf(protocol.CauseInvalidRequest, "%q isn't a key or a combination of keys (%s)", combo, ArgRule)
			}
			chain = append(chain, []any{kind, combo})
			shown = append(shown, kind+" "+combo)
		}
	}
	if dl, ok := ctx.Deadline(); ok {
		need := time.Duration(waits)*time.Millisecond + chainMargin
		if left := time.Until(dl); left < need {
			return nil, "", "", protocol.Errorf(protocol.CauseTimeout, "the chain waits %d ms, and this step's deadline is in %d ms, so the driver pressed nothing; give the step a timeout above the chain's waits, such as timeout: %ds (%s)", waits, left.Milliseconds(), int(need.Seconds())+2, ArgRule)
		}
	}
	req := map[string]any{"op": "keys", "chain": chain, "sink": d.sink}
	alias, err := d.withWindow(req, args)
	if err != nil {
		return nil, "", "", err
	}
	request := "keys " + strings.Join(shown, ", ") + " into " + into(alias)
	audioFile := ""
	if audio, ok := args["audio"].(map[string]any); ok {
		data, name, err := sound(files, "$.audio.file", audio["file"])
		if err != nil {
			return nil, "", "", err
		}
		startMS, _ := wholeNumber(audio["start_ms"])
		req["audio"] = map[string]any{"data": base64.StdEncoding.EncodeToString(data), "start_ms": startMS}
		req["file"] = name
		audioFile = name
		request += fmt.Sprintf(", playing %s into %s from %d ms", name, d.sink, startMS)
	}
	res, err := d.request(ctx, req, 0)
	if err != nil {
		return nil, "", request, asProtocol(err, "desktop.keys")
	}
	var out struct {
		DurationMS     int64  `json:"duration_ms"`
		AudioMS        *int64 `json:"audio_ms"`
		AudioStartedMS *int64 `json:"audio_started_ms"`
		AudioFinished  *bool  `json:"audio_finished"`
	}
	if err := decodeAnswer(res, &out); err != nil {
		return nil, "", request, protocol.Errorf(protocol.CauseUnreadableResponse, "desktop.keys: the helper's answer doesn't read: %v (%s)", err, SessionRule)
	}
	fact := map[string]any{"keys": len(chain), "duration_ms": out.DurationMS}
	if alias != "" {
		fact["window"] = alias
	}
	summary := fmt.Sprintf("pressed a chain of %d entries into %s; it ran %d ms in the desktop's session", len(chain), into(alias), out.DurationMS)
	if audioFile != "" {
		fact["audio_ms"], fact["audio_started_ms"], fact["audio_finished"] = deref(out.AudioMS), out.AudioStartedMS, out.AudioFinished != nil && *out.AudioFinished
		state := "cut off when the chain ended"
		if out.AudioFinished != nil && *out.AudioFinished {
			state = "played to its end"
		}
		started := "never started"
		if out.AudioStartedMS != nil {
			started = fmt.Sprintf("started %d ms in", *out.AudioStartedMS)
		}
		summary += fmt.Sprintf("; %s %s, played %d ms and was %s", audioFile, started, deref(out.AudioMS), state)
	}
	return fact, summary, request, nil
}

func deref(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

func sound(files map[string]protocol.File, at string, raw any) ([]byte, string, error) {
	name, _ := raw.(string)
	f, ok := files[at]
	if !ok {
		return nil, "", protocol.Errorf(protocol.CauseInvalidRequest, "Proctor sent no file for %s (%q) (%s)", strings.TrimPrefix(at, "$."), name, ArgRule)
	}
	switch {
	case len(f.Data) > soundLimit:
		return nil, "", protocol.Errorf(protocol.CauseInvalidRequest, "%s is %d bytes; a sound may be at most %d bytes (%s)", name, len(f.Data), soundLimit, ArgRule)
	case len(f.Data) < 44 || !bytes.Equal(f.Data[0:4], []byte("RIFF")) || !bytes.Equal(f.Data[8:12], []byte("WAVE")):
		return nil, "", protocol.Errorf(protocol.CauseInvalidRequest, "%s isn't a WAV file: it doesn't start with a RIFF WAVE header; convert the sound to WAV (%s)", name, ArgRule)
	}
	return f.Data, name, nil
}

func (d *Driver) callType(ctx context.Context, args map[string]any) (map[string]any, string, string, error) {
	s, _ := args["text"].(string)
	if strings.ContainsRune(s, 0) {
		return nil, "", "", protocol.Errorf(protocol.CauseInvalidRequest, "text holds a NUL character, which can't be typed (%s)", ArgRule)
	}
	delay := DefaultDelayMS
	if raw, set := args["delay_ms"]; set {
		n, ok := wholeNumber(raw)
		if !ok {
			return nil, "", "", protocol.Errorf(protocol.CauseInvalidRequest, "delay_ms %v isn't a whole number (%s)", raw, ArgRule)
		}
		delay = n
	}
	chars := utf8.RuneCountInString(s)
	req := map[string]any{"op": "type", "text": s, "delay_ms": delay}
	alias, err := d.withWindow(req, args)
	if err != nil {
		return nil, "", "", err
	}
	request := fmt.Sprintf("type %d characters into %s, %d ms apart", chars, into(alias), delay)
	res, err := d.request(ctx, req, 0)
	if err != nil {
		return nil, "", request, asProtocol(err, "desktop.type")
	}
	var out struct {
		DurationMS int64 `json:"duration_ms"`
	}
	if err := decodeAnswer(res, &out); err != nil {
		return nil, "", request, protocol.Errorf(protocol.CauseUnreadableResponse, "desktop.type: the helper's answer doesn't read: %v (%s)", err, SessionRule)
	}
	fact := map[string]any{"chars": chars, "duration_ms": out.DurationMS}
	if alias != "" {
		fact["window"] = alias
	}
	return fact, fmt.Sprintf("typed %d characters into %s in %d ms", chars, into(alias), out.DurationMS), request, nil
}

func (d *Driver) callAudio(ctx context.Context, args map[string]any, files map[string]protocol.File) (map[string]any, string, string, error) {
	data, name, err := sound(files, "$.file", args["file"])
	if err != nil {
		return nil, "", "", err
	}
	request := fmt.Sprintf("play %s into %s", name, d.sink)
	res, err := d.request(ctx, map[string]any{"op": "audio", "data": base64.StdEncoding.EncodeToString(data), "sink": d.sink, "file": name}, 0)
	if err != nil {
		return nil, "", request, asProtocol(err, "desktop.audio")
	}
	var out struct {
		DurationMS int64 `json:"duration_ms"`
		SoundMS    int64 `json:"sound_ms"`
	}
	if err := decodeAnswer(res, &out); err != nil {
		return nil, "", request, protocol.Errorf(protocol.CauseUnreadableResponse, "desktop.audio: the helper's answer doesn't read: %v (%s)", err, SessionRule)
	}
	fact := map[string]any{"file": name, "sound_ms": out.SoundMS, "duration_ms": out.DurationMS}
	return fact, fmt.Sprintf("played %s (%d ms of sound) into %s in %d ms", name, out.SoundMS, d.sink, out.DurationMS), request, nil
}

func selectionOf(args map[string]any) string {
	if s, _ := args["selection"].(string); s == "primary" {
		return "primary"
	}
	return "clipboard"
}

func (d *Driver) callClipboard(ctx context.Context, args map[string]any) (map[string]any, string, error) {
	sel := selectionOf(args)
	res, err := d.request(ctx, map[string]any{"op": "clipboard_get", "selection": sel}, 0)
	if err != nil {
		return nil, "", asProtocol(err, "desktop.clipboard")
	}
	var out struct {
		Text      string `json:"text"`
		Owned     bool   `json:"owned"`
		Truncated bool   `json:"truncated"`
	}
	if err := decodeAnswer(res, &out); err != nil {
		return nil, "", protocol.Errorf(protocol.CauseUnreadableResponse, "desktop.clipboard: the helper's answer doesn't read: %v (%s)", err, SessionRule)
	}
	fact := map[string]any{"selection": sel, "text": out.Text, "empty": out.Text == "", "owned": out.Owned, "text_truncated": out.Truncated}
	summary := fmt.Sprintf("the %s selection holds %d characters", sel, utf8.RuneCountInString(out.Text))
	if !out.Owned {
		summary = fmt.Sprintf("no program holds the %s selection, or it offers no text", sel)
	}
	return fact, summary, nil
}

func (d *Driver) callSetClipboard(ctx context.Context, args map[string]any) (map[string]any, string, error) {
	sel := selectionOf(args)
	s, _ := args["text"].(string)
	if strings.ContainsRune(s, 0) {
		return nil, "", protocol.Errorf(protocol.CauseInvalidRequest, "text holds a NUL character (%s)", ArgRule)
	}
	if _, err := d.request(ctx, map[string]any{"op": "clipboard_set", "selection": sel, "text": s}, 0); err != nil {
		return nil, "", asProtocol(err, "desktop.set_clipboard")
	}
	chars := utf8.RuneCountInString(s)
	return map[string]any{"selection": sel, "chars": chars}, fmt.Sprintf("put %d characters on the %s selection", chars, sel), nil
}

type windowInfo struct {
	ID       int64  `json:"id"`
	Title    string `json:"title"`
	Instance string `json:"instance"`
	Class    string `json:"class"`
	X        int64  `json:"x"`
	Y        int64  `json:"y"`
	Width    int64  `json:"width"`
	Height   int64  `json:"height"`
	Focused  bool   `json:"focused"`
	PID      *int64 `json:"pid"`
}

func (d *Driver) callWindow(ctx context.Context, args map[string]any) (map[string]any, string, error) {
	alias, _ := args["window"].(string)
	m, err := d.matcher(alias)
	if err != nil {
		return nil, "", err
	}
	res, err := d.request(ctx, map[string]any{"op": "window", "window": m}, 0)
	if err != nil {
		return nil, "", asProtocol(err, "desktop.window")
	}
	var out struct {
		Windows []windowInfo `json:"windows"`
		Count   int          `json:"count"`
	}
	if err := decodeAnswer(res, &out); err != nil {
		return nil, "", protocol.Errorf(protocol.CauseUnreadableResponse, "desktop.window: the helper's answer doesn't read: %v (%s)", err, SessionRule)
	}
	fact := map[string]any{"window": alias, "found": out.Count > 0, "count": out.Count}
	if out.Count == 0 || len(out.Windows) == 0 {
		return fact, fmt.Sprintf("no window on the display matches window %s (%s)", alias, d.policy.Windows[alias].describe()), nil
	}
	w := out.Windows[0]
	fact["title"], fact["class"], fact["instance"] = w.Title, w.Class, w.Instance
	fact["x"], fact["y"], fact["width"], fact["height"], fact["focused"] = w.X, w.Y, w.Width, w.Height, w.Focused
	focus := "not focused"
	if w.Focused {
		focus = "focused"
	}
	summary := fmt.Sprintf("window %s is %q (class %s), %dx%d at %d,%d, %s", alias, w.Title, w.Class, w.Width, w.Height, w.X, w.Y, focus)
	if out.Count > 1 {
		summary += fmt.Sprintf("; %d windows match, and the fact describes the first", out.Count)
	}
	return fact, summary, nil
}

type node struct {
	Role          string `json:"role"`
	Name          string `json:"name"`
	Text          string `json:"text"`
	HasText       bool   `json:"has_text"`
	TextTruncated bool   `json:"text_truncated"`
	Focused       bool   `json:"focused"`
	Editable      bool   `json:"editable"`
	Checked       bool   `json:"checked"`
	Showing       bool   `json:"showing"`
}

func (n node) fact() map[string]any {
	e := map[string]any{"role": n.Role, "name": n.Name, "focused": n.Focused, "editable": n.Editable, "checked": n.Checked, "showing": n.Showing}
	if n.HasText {
		e["text"], e["text_truncated"] = n.Text, n.TextTruncated
	}
	return e
}

func (d *Driver) callText(ctx context.Context, args map[string]any) (map[string]any, string, error) {
	alias, _ := args["window"].(string)
	m, err := d.matcher(alias)
	if err != nil {
		return nil, "", err
	}
	res, err := d.request(ctx, map[string]any{"op": "text", "window": m, "alias": alias}, 0)
	if err != nil {
		return nil, "", asProtocol(err, "desktop.text")
	}
	var out struct {
		Found     bool   `json:"found"`
		Title     string `json:"title"`
		PID       *int64 `json:"pid"`
		Nodes     []node `json:"nodes"`
		Truncated bool   `json:"truncated"`
		Unread    int    `json:"unread"`
		Focus     *node  `json:"focus"`
	}
	if err := decodeAnswer(res, &out); err != nil {
		return nil, "", protocol.Errorf(protocol.CauseUnreadableResponse, "desktop.text: the helper's answer doesn't read: %v (%s)", err, SessionRule)
	}
	nodes := []any{}
	var texts []string
	var focused any
	overflow, reason := treeCut(out.Truncated, out.Unread)
	textCut := overflow
	for _, n := range out.Nodes {
		e := n.fact()
		if n.HasText {
			if n.Showing && n.Text != "" {
				texts = append(texts, n.Text)
				textCut = textCut || n.TextTruncated
			}
		}
		if n.Focused && focused == nil {
			focused = e
		}
		nodes = append(nodes, e)
	}
	if focused == nil && out.Focus != nil {
		focused = out.Focus.fact()
	}
	fact := map[string]any{"window": alias, "found": out.Found, "title": out.Title, "nodes": nodes, "text": strings.Join(texts, "\n"), "text_truncated": textCut, "focused": focused, "overflow": overflow}
	if overflow {
		fact["overflow_reason"] = reason
	}
	if !out.Found {
		who := ""
		if out.PID != nil {
			who = fmt.Sprintf(" from process %d", *out.PID)
		}
		return fact, fmt.Sprintf("window %s (%q) is on the display, but no accessible frame with that name%s is on the AT-SPI bus: check that the application's accessibility is on (GTK 3 needs the session bus; Qt needs QT_LINUX_ACCESSIBILITY_ALWAYS_ON=1)", alias, out.Title, who), nil
	}
	summary := fmt.Sprintf("window %s (%q) has %d accessible nodes, %d of them showing text", alias, out.Title, len(nodes), len(texts))
	if overflow {
		summary += "; " + reason
	}
	return fact, summary, nil
}

func treeCut(stopped bool, unread int) (bool, string) {
	var why []string
	if stopped {
		why = append(why, treeCutReason)
	}
	switch {
	case unread == 1:
		why = append(why, treeUnreadOne)
	case unread > 1:
		why = append(why, fmt.Sprintf(treeUnreadMany, unread))
	}
	return len(why) > 0, strings.Join(why, "; ")
}
