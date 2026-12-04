package compose

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/bezmoradi/proctor/protocol"
)

const answerBudget = 14 << 20

func addStreams(fact map[string]any, out []byte, outTotal int64, errOut []byte, errTotal int64, whole bool) {
	stdout, stdoutCut := keep(out, outTotal, whole)
	stderr, stderrCut := keep(errOut, errTotal, whole)
	var stdoutJSON any
	hasJSON := false
	if !stdoutCut && whole {
		stdoutJSON, hasJSON = oneJSON(out)
	}
	room := answerBudget - jsonSize(stdout)
	if hasJSON {
		room -= jsonSize(stdoutJSON)
	}
	stderrFitted := jsonSize(stderr) > room
	if stderrFitted {
		stderr, stderrCut = fitJSON(stderr, room), true
	}
	fact["stdout_text"] = stdout
	fact["stdout_truncated"] = stdoutCut
	fact["stderr_text"] = stderr
	fact["stderr_truncated"] = stderrCut
	fact["overflow"] = stdoutCut || stderrCut
	var why []string
	if stdoutCut {
		why = append(why, fmt.Sprintf("stdout wrote %d bytes, past the %d kept", outTotal, streamLimit))
	}
	switch {
	case stderrFitted:
		why = append(why, fmt.Sprintf("stderr wrote %d bytes, of which only the first %d are kept, since JSON escaping would make the answer larger than the driver protocol's %d-byte message", errTotal, len(stderr), protocol.MaxMessage))
	case stderrCut:
		why = append(why, fmt.Sprintf("stderr wrote %d bytes, past the %d kept", errTotal, streamLimit))
	}
	if len(why) > 0 {
		fact["overflow_reason"] = strings.Join(why, "; ")
	}
	if hasJSON {
		fact["stdout_json"] = stdoutJSON
	}
}

func jsonSize(v any) int {
	b, err := json.Marshal(v)
	if err != nil {
		return answerBudget + 1
	}
	return len(b)
}

func fitJSON(s string, room int) string {
	used := len(`""`)
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if used += escapedSize(r, size); used > room {
			return s[:i]
		}
		i += size
	}
	return s
}

func escapedSize(r rune, size int) int {
	switch {
	case r == utf8.RuneError && size == 1:
		return 6
	case r == '\n', r == '\r', r == '\t', r == '"', r == '\\':
		return 2
	case r < 0x20, r == '<', r == '>', r == '&', r == ' ', r == ' ':
		return 6
	}
	return size
}

func keep(b []byte, total int64, whole bool) (string, bool) {
	cut := total > int64(len(b))
	if cut || !whole {
		for i := 0; i < utf8.UTFMax-1 && len(b) > 0; i++ {
			if r, size := utf8.DecodeLastRune(b); r != utf8.RuneError || size != 1 {
				break
			}
			b = b[:len(b)-1]
		}
	}
	return string(b), cut
}

func oneJSON(b []byte) (any, bool) {
	if len(bytes.TrimSpace(b)) == 0 {
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, false
	}
	return v, true
}

type logWriter struct {
	mu      sync.Mutex
	path    string
	level   string
	service string
	pending []byte
	failed  bool
}

type logLine struct {
	Level   string `json:"level"`
	Msg     string `json:"msg"`
	Service string `json:"service"`
	Stream  string `json:"stream"`
}

func (w *logWriter) Write(b []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.pending = append(w.pending, b...)
	for {
		i := bytes.IndexByte(w.pending, '\n')
		if i < 0 {
			break
		}
		w.line(w.pending[:i])
		w.pending = w.pending[i+1:]
	}
	if len(w.pending) >= streamLimit {
		w.line(w.pending)
		w.pending = nil
	}
	return len(b), nil
}

func (w *logWriter) flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.pending) > 0 {
		w.line(w.pending)
		w.pending = nil
	}
}

func (w *logWriter) line(b []byte) {
	b = bytes.TrimSuffix(b, []byte("\r"))
	if len(bytes.TrimSpace(b)) == 0 || w.failed {
		return
	}
	var out []byte
	trimmed := bytes.TrimSpace(b)
	if trimmed[0] == '{' && json.Valid(trimmed) {
		out = append([]byte(nil), trimmed...)
	} else {
		enc, err := json.Marshal(logLine{Level: w.level, Msg: strings.ToValidUTF8(string(b), "�"), Service: w.service, Stream: "stderr"})
		if err != nil {
			return
		}
		out = enc
	}
	out = append(out, '\n')
	if err := appendFile(w.path, out); err != nil {
		w.failed = true
		fmt.Fprintf(os.Stderr, "compose: cannot append the job's stderr to the app log %s: %v\n", w.path, err)
	}
}
