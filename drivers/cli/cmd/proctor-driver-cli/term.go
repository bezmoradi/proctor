package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/drivers/cli/terminal"
)

const (
	opScreen     = "screen"
	opResize     = "resize"
	terminalTERM = "xterm-256color"
	answerQueue  = 16
)

var backgroundColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

type ttySpec struct {
	cols, rows int
	background string
}

type term struct {
	mu       sync.Mutex
	screen   *terminal.Screen
	start    time.Time
	last     time.Time
	wrote    time.Time
	grew     chan struct{}
	out      *io.PipeWriter
	master   *os.File
	settings *os.File
	resize   func(cols, rows int) error

	inMu    sync.Mutex
	in      io.Writer
	answers chan []byte
	done    chan struct{}
	once    sync.Once
}

func newTerm(spec ttySpec, in io.Writer, out *io.PipeWriter) *term {
	t := &term{screen: terminal.New(spec.cols, spec.rows, spec.background), start: time.Now(), grew: make(chan struct{}), out: out, in: in, answers: make(chan []byte, answerQueue), done: make(chan struct{})}
	go t.answer()
	return t
}

func (t *term) answer() {
	for {
		select {
		case b := <-t.answers:
			_, _ = t.input(b)
		case <-t.done:
			return
		}
	}
}

func (t *term) input(b []byte) (int, error) {
	t.inMu.Lock()
	defer t.inMu.Unlock()
	return t.in.Write(b)
}

func (t *term) Write(b []byte) (int, error) {
	t.mu.Lock()
	t.screen.Write(b)
	replies := t.screen.Replies()
	t.last = time.Now()
	t.wrote = t.last
	close(t.grew)
	t.grew = make(chan struct{})
	t.mu.Unlock()
	if len(replies) > 0 {
		select {
		case t.answers <- replies:
		case <-t.done:
		}
	}
	return t.out.Write(b)
}

func (t *term) text() (string, time.Time, <-chan struct{}) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.screen.Text(), t.wrote, t.grew
}

func (t *term) close() {
	t.once.Do(func() { close(t.done) })
	if t.master != nil {
		_ = t.master.Close()
	}
	_ = t.out.Close()
}

type ttyInput struct {
	t *term
}

func (w ttyInput) Write(b []byte) (int, error) {
	return w.t.input(b)
}

func (w ttyInput) Close() error {
	return nil
}

func (t *term) keys(names []string, paste, text *string) ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	var out []byte
	if paste != nil {
		out = append(out, t.screen.Paste(*paste)...)
	}
	if text != nil {
		if err := t.screen.TextAllowed(); err != nil {
			return nil, err
		}
		out = append(out, *text...)
	}
	k, err := t.screen.Keys(names)
	if err != nil {
		return nil, err
	}
	t.last = time.Now()
	return append(out, k...), nil
}

func (t *term) setSize(cols, rows int) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	oldCols, oldRows := t.screen.Size()
	t.screen.Resize(cols, rows)
	if err := t.resize(cols, rows); err != nil {
		t.screen.Resize(oldCols, oldRows)
		return err
	}
	t.last = time.Now()
	return nil
}

func (p *process) screenFact() (map[string]any, string) {
	t := p.tty
	t.mu.Lock()
	snap := t.screen.Snapshot()
	since := t.start
	if !t.last.IsZero() {
		since = t.last
	}
	t.mu.Unlock()
	settled := time.Since(since).Milliseconds()
	lines := make([]any, len(snap.Lines))
	for i, l := range snap.Lines {
		lines[i] = l
	}
	back := make([]any, len(snap.Scrollback))
	for i, l := range snap.Scrollback {
		back[i] = l
	}
	spans := make([]any, len(snap.Spans))
	for i, sp := range snap.Spans {
		spans[i] = map[string]any{"row": sp.Row, "col": sp.Col, "text": sp.Text, "fg": sp.Fg, "bg": sp.Bg,
			"bold": sp.Bold, "italic": sp.Italic, "underline": sp.Underline, "reverse": sp.Reverse}
	}
	fact := map[string]any{
		"command":            p.c.Name,
		"cols":               snap.Cols,
		"rows":               snap.Rows,
		"lines":              lines,
		"text":               snap.Text(),
		"spans":              []any{},
		"cursor":             map[string]any{"row": snap.CursorRow, "col": snap.CursorCol, "visible": snap.CursorVisible},
		"alt_screen":         snap.AltScreen,
		"title":              snap.Title,
		"bells":              snap.Bells,
		"scrollback":         []any{},
		"scrollback_dropped": snap.ScrollbackDropped,
		"settled_ms":         settled,
		"modes": map[string]any{
			"application_cursor_keys": snap.Modes.ApplicationCursorKeys,
			"bracketed_paste":         snap.Modes.BracketedPaste,
			"focus_reporting":         snap.Modes.FocusReporting,
			"mouse_tracking":          snap.Modes.MouseTracking,
			"synchronized_output":     snap.Modes.SynchronizedOutput,
		},
	}
	exited := p.exited()
	fact["exited"] = exited
	fact["overflow"] = false
	room := answerBudget - jsonSize(fact) - overflowReasonRoom
	var why []string
	fact["spans"], room, why = fitList(spans, room, "spans", why)
	fact["scrollback"], _, why = fitList(back, room, "scrollback", why)
	if len(why) > 0 {
		fact["overflow"] = true
		fact["overflow_reason"] = strings.Join(why, "; ")
	}
	state := "is running"
	if exited {
		p.mu.Lock()
		code, sig := p.exitCode, p.signal
		p.mu.Unlock()
		fact["exit_code"] = code
		state = fmt.Sprintf("exited %d", code)
		if sig != "" {
			fact["signal"] = sig
			state = "was ended by SIG" + sig
		}
	}
	if t.settings != nil {
		if echo, canonical, err := lineSettings(t.settings); err == nil {
			fact["tty"] = map[string]any{"echo": echo, "canonical": canonical}
		}
	}
	summary := fmt.Sprintf("command %s (pid %d%s) %s; its %d × %d screen last changed, or was typed into or resized, %d ms ago, cursor at row %d, column %d", p.c.Name, p.pid, p.where, state, snap.Cols, snap.Rows, settled, snap.CursorRow, snap.CursorCol)
	if len(why) > 0 {
		summary += " (overflow: " + strings.Join(why, "; ") + ")"
	}
	return fact, summary
}

const overflowReasonRoom = 1 << 10

func fitList(list []any, room int, name string, why []string) ([]any, int, []string) {
	if size := jsonSize(list); size <= room {
		return list, room - size, why
	}
	used := len("[]")
	for i, item := range list {
		size := jsonSize(item) + 1
		if used+size > room {
			kept := fmt.Sprintf("only the first %d fit", i)
			if i == 0 {
				kept = "none fit"
			}
			why = append(why, fmt.Sprintf("%s has %d %s, of which %s in the %d bytes the driver sends beside the rest of the screen; the others are left out", name, len(list), plural.Word(len(list), "entry", "entries"), kept, answerBudget))
			return list[:i], room - used, why
		}
		used += size
	}
	return list, room - used, why
}

func screenExcerpt(fact map[string]any) string {
	text, _ := fact["text"].(string)
	if len(text) > excerptBytes {
		text = text[:excerptBytes]
	}
	return "screen\n" + strings.ToValidUTF8(text, "�")
}

func checkSize(cols, rows int) error {
	switch {
	case cols < terminal.MinCols || cols > terminal.MaxCols:
		return fmt.Errorf("cols must be %d to %d, not %d", terminal.MinCols, terminal.MaxCols, cols)
	case rows < terminal.MinRows || rows > terminal.MaxRows:
		return fmt.Errorf("rows must be %d to %d, not %d", terminal.MinRows, terminal.MaxRows, rows)
	}
	return nil
}

func terminalSpec(c *command, a callArgs, op string) (*ttySpec, error) {
	if !c.Terminal {
		if a.Cols != nil || a.Rows != nil || a.Background != nil {
			return nil, protocol.Lastingf(protocol.CauseInvalidRequest, "cols, rows and background are for a command with terminal: true; command %s runs with pipes (%s)", c.Name, processRule)
		}
		return nil, nil
	}
	switch {
	case op != opStart:
		return nil, protocol.Lastingf(protocol.CauseInvalidRequest, "command %s runs on a terminal, so a step starts it with cli.start, types into it with cli.stdin and reads its screen with cli.screen; cli.run can't run it (%s)", c.Name, processRule)
	case a.Stdin != nil || a.CloseStdin:
		return nil, protocol.Lastingf(protocol.CauseInvalidRequest, "command %s runs on a terminal, which has no stdin to fill or close when it starts; type into it with cli.stdin once it runs (%s)", c.Name, processRule)
	}
	spec := ttySpec{cols: terminal.DefaultCols, rows: terminal.DefaultRows}
	if a.Cols != nil {
		spec.cols = *a.Cols
	}
	if a.Rows != nil {
		spec.rows = *a.Rows
	}
	if err := checkSize(spec.cols, spec.rows); err != nil {
		return nil, protocol.Lastingf(protocol.CauseInvalidRequest, "command %s: %v (%s)", c.Name, err, processRule)
	}
	if a.Background != nil {
		if !backgroundColor.MatchString(*a.Background) {
			return nil, protocol.Lastingf(protocol.CauseInvalidRequest, "command %s: background must be a color written #rrggbb, such as #ffffff, not %q (%s)", c.Name, *a.Background, processRule)
		}
		spec.background = strings.ToLower(*a.Background)
	}
	return &spec, nil
}

func (d *driver) typeKeys(ctx context.Context, proc *process, a stdinArgs, began time.Time) (protocol.CallResult, error) {
	bad := func(format string, args ...any) (protocol.CallResult, error) {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: command %s runs on a terminal: %s (%s)", opStdin, proc.c.Name, fmt.Sprintf(format, args...), processRule)
	}
	switch {
	case a.Close:
		return bad("a terminal has no stdin to close; type Ctrl+D with keys: [Ctrl+D] to end its input")
	case a.Text == nil && a.Keys == nil && a.Paste == nil:
		return bad("give text to type, keys to press, paste, or more than one of them")
	case len(a.Keys) > terminal.MaxKeys:
		return bad("keys lists %d keys; at most %d are allowed", len(a.Keys), terminal.MaxKeys)
	}
	for _, k := range a.Keys {
		if err := terminal.KeyCheck(k); err != nil {
			return bad("%v", err)
		}
	}
	for _, f := range []struct {
		name string
		v    *string
	}{{"text", a.Text}, {"paste", a.Paste}} {
		switch {
		case f.v == nil:
		case len(*f.v) > stdinLimit:
			return bad("%s holds %d bytes; at most %d are allowed", f.name, len(*f.v), stdinLimit)
		case strings.ContainsRune(*f.v, 0):
			return bad("%s holds a NUL character", f.name)
		}
	}
	b, err := proc.tty.keys(a.Keys, a.Paste, a.Text)
	if err != nil {
		return bad("%v", err)
	}
	n, err := proc.write(ctx, string(b), false)
	if err != nil {
		return protocol.CallResult{}, err
	}
	var parts []string
	if a.Paste != nil {
		parts = append(parts, "pasted "+plural.Count(len(*a.Paste), "byte"))
	}
	if a.Text != nil {
		parts = append(parts, "typed "+plural.Count(len(*a.Text), "byte"))
	}
	if len(a.Keys) > 0 {
		parts = append(parts, "pressed "+strings.Join(a.Keys, ", "))
	}
	what := strings.Join(parts, ", then ")
	return protocol.CallResult{
		Fact: map[string]any{"command": proc.c.Name, "bytes": n, "closed": false},
		Evidence: protocol.Evidence{
			Summary:        fmt.Sprintf("%s into the terminal of command %s (pid %d%s), %s", what, proc.c.Name, proc.pid, proc.where, plural.Count(n, "byte")),
			RequestExcerpt: what,
			DurationMS:     time.Since(began).Milliseconds(),
		},
	}, nil
}
