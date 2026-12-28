package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/bezmoradi/proctor/protocol"
)

const (
	driverName  = "measure-driver"
	solverName  = "proctor-z3"
	realSolver  = "real-z3"
	editsName   = "edits"
	longMessage = protocol.MaxMessage + 1
)

type edit struct {
	on    string
	do    string
	where int
	with  int
}

func (e edit) String() string { return fmt.Sprintf("%s %s %d %d", e.on, e.do, e.where, e.with) }

func readEdits(path string) ([]edit, error) {
	text, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var edits []edit
	for line := range strings.Lines(string(text)) {
		var e edit
		if n, err := fmt.Sscanf(line, "%s %s %d %d", &e.on, &e.do, &e.where, &e.with); n != 4 {
			return nil, fmt.Errorf("%s: %q: %w", path, line, err)
		}
		edits = append(edits, e)
	}
	return edits, nil
}

func oneOf(name, text string, count uint64) string {
	h := fnv.New64a()
	h.Write([]byte(text))
	return name + "/" + strconv.FormatUint(h.Sum64()%count, 10)
}

func names(name string, count int) []string {
	all := make([]string, count)
	for i := range all {
		all[i] = name + "/" + strconv.Itoa(i)
	}
	return all
}

const (
	stepNames   = 4
	callNames   = 12
	solverNames = 32
	lineName    = "line"
)

var (
	driverAnswers = slices.Concat([]string{
		protocol.MethodHello, protocol.MethodConfigure, protocol.MethodReady, protocol.MethodProve, protocol.MethodClose, protocol.MethodShutdown,
	}, names(protocol.MethodValidate, stepNames), names(protocol.MethodCall, callNames))
	solverAnswers = names(lineName, solverNames)
)

type answered struct {
	text  []byte
	exits bool
}

func (e edit) apply(line []byte) answered {
	at := e.where % max(1, len(line))
	switch e.do {
	case "cut":
		return answered{text: line[:at]}
	case "drop":
		return answered{text: slices.Delete(slices.Clone(line), at, min(len(line), at+1+e.with%40))}
	case "flip":
		changed := slices.Clone(line)
		if len(changed) > 0 {
			changed[at] = byte(e.with)
		}
		return answered{text: bytes.ReplaceAll(changed, []byte("\n"), nil)}
	case "twice":
		return answered{text: slices.Concat(line, []byte("\n"), line)}
	case "before":
		return answered{text: slices.Concat([]byte(nasty[e.with%len(nasty)]), []byte("\n"), line)}
	case "long":
		return answered{text: append(slices.Clone(line), bytes.Repeat([]byte(" "), longMessage)...)}
	case "exit":
		return answered{text: line[:at], exits: true}
	case "number":
		return answered{text: digits.ReplaceAll(line, []byte(numbers[e.with%len(numbers)]))}
	case "say":
		return answered{text: []byte([]string{"sat", "unsat", "unknown", "timeout", ""}[e.with%5])}
	case "value":
		var answer map[string]any
		if json.Unmarshal(line, &answer) != nil {
			return answered{text: line}
		}
		const holds = "result"
		if _, ok := answer[holds]; !ok {
			return answered{text: line}
		}
		answer[holds] = changeJSON(answer[holds], e.where, e.with)
		text, err := json.Marshal(answer)
		if err != nil {
			return answered{text: line}
		}
		return answered{text: text}
	}
	panic("no edit is called " + e.do)
}

var (
	digits      = regexp.MustCompile(`[0-9]+`)
	numbers     = []string{"0", "-1", "9223372036854775808", "340282366920938463463374607431768211456", "00", "1e400"}
	driverEdits = []string{"cut", "drop", "flip", "twice", "before", "long", "exit", "number", "value", "value", "value", "value", "value"}
	solverEdits = []string{"cut", "drop", "flip", "twice", "before", "exit", "number", "say"}
)

func jsonValue(n int) any {
	values := []any{nil, true, -1, 1.5, 1e300, "", []any{}, map[string]any{}, []any{nil}, map[string]any{"": nil}, "object", "act", "compute"}
	if n %= len(values) + len(nasty); n < len(values) {
		return values[n]
	}
	return nasty[n-len(values)]
}

func changeJSON(v any, where, with int) any {
	action, rest := where%6, where/6
	switch in := v.(type) {
	case map[string]any:
		if len(in) == 0 || action == 0 {
			break
		}
		key := slices.Sorted(maps.Keys(in))[rest%len(in)]
		if action == 1 {
			delete(in, key)
			return in
		}
		in[key] = changeJSON(in[key], rest/len(in), with)
		return in
	case []any:
		if len(in) == 0 || action == 0 {
			break
		}
		at := rest % len(in)
		if action == 1 {
			return slices.Delete(in, at, at+1)
		}
		in[at] = changeJSON(in[at], rest/len(in), with)
		return in
	}
	return jsonValue(with)
}

var errMeantToEnd = errors.New("the edited answer ends the program")

func send(out io.Writer, line []byte, edits []edit, name string) error {
	a := answered{text: line}
	for _, e := range edits {
		if name == e.on && !a.exits {
			a = e.apply(a.text)
		}
	}
	if !a.exits {
		a.text = append(slices.Clone(a.text), '\n')
	}
	if _, err := out.Write(a.text); err != nil {
		return err
	}
	if a.exits {
		return errMeantToEnd
	}
	return nil
}

type stored struct {
	items  map[string]string
	events []any
	opened int
}

var (
	runName   = regexp.MustCompile(`[0-9a-f]{12}`)
	steadyRun = []byte("ONE-RUN-NAME")
)

func serveDriver() error {
	edits, err := readEdits(filepath.Join(os.Getenv("HOME"), editsName))
	if err != nil {
		return err
	}
	in := bufio.NewReader(os.Stdin)
	s := &stored{items: map[string]string{}, events: []any{}}
	for calls := 0; ; {
		line, err := in.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		var request protocol.Request
		if err := json.Unmarshal(line, &request); err != nil {
			return err
		}
		name := request.Method
		switch name {
		case protocol.MethodValidate:
			name = oneOf(name, string(request.Params), stepNames)
		case protocol.MethodCall:
			name += "/" + strconv.Itoa(calls%callNames)
			calls++
		}
		result, refused := s.answer(request)
		response := protocol.Response{JSONRPC: protocol.JSONRPC, ID: request.ID, Error: refused}
		if refused == nil {
			if response.Result, err = json.Marshal(result); err != nil {
				return err
			}
		}
		text, err := json.Marshal(response)
		if err != nil {
			return err
		}
		run := runName.Find(text)
		if run == nil {
			run = steadyRun
		}
		var changed bytes.Buffer
		sendErr := send(&changed, bytes.ReplaceAll(text, run, steadyRun), edits, name)
		if _, err := os.Stdout.Write(bytes.ReplaceAll(changed.Bytes(), steadyRun, run)); err != nil {
			return err
		}
		if sendErr != nil {
			return sendErr
		}
		if request.Method == protocol.MethodShutdown {
			return nil
		}
	}
}

type object = map[string]any

func shape(properties object, required ...string) object {
	return object{"type": "object", "properties": properties, "required": required, "additionalProperties": false}
}

func (s *stored) answer(request protocol.Request) (any, *protocol.Error) {
	text := object{"type": "string"}
	var p struct {
		Op     string            `json:"op"`
		Args   map[string]string `json:"args"`
		Handle string            `json:"handle"`
	}
	if request.Method == protocol.MethodValidate || request.Method == protocol.MethodCall {
		if err := json.Unmarshal(request.Params, &p); err != nil {
			return nil, protocol.Errorf(protocol.CauseInvalidRequest, "%v", err)
		}
	}
	switch request.Method {
	case protocol.MethodHello:
		item := object{"type": []string{"string", "null"}}
		return protocol.HelloResult{Name: "store", Version: "1", Protocol: protocol.Version, PolicySchema: shape(object{"area": text}, "area"), Operations: []protocol.Operation{
			{Name: "put", Kind: protocol.KindAct, Credential: protocol.CredentialNone, ArgsSchema: shape(object{"key": text, "value": text}, "key", "value"), FactSchema: shape(object{"stored": object{"type": "boolean"}}, "stored"), Data: []string{"$.value"}},
			{Name: "get", Kind: protocol.KindObserve, Credential: protocol.CredentialNone, ArgsSchema: shape(object{"key": text}, "key"), FactSchema: shape(object{"found": object{"type": "boolean"}, "value": item}, "found", "value")},
			{Name: "watch", Kind: protocol.KindObserve, Credential: protocol.CredentialNone, ArgsSchema: shape(object{"key": text}, "key"), FactSchema: shape(object{"open": object{"type": "boolean"}}, "open"), OpensHandle: true},
			{Name: "seen", Kind: protocol.KindObserve, Credential: protocol.CredentialNone, ArgsSchema: shape(object{"key": text}, "key"), FactSchema: shape(object{"events": object{"type": "array", "items": shape(object{"seq": object{"type": "integer"}, "value": text}, "seq", "value")}}, "events"), UsesHandle: true, Accumulates: true, Scan: []string{"$.events[*].value"}},
		}}, nil
	case protocol.MethodConfigure:
		return object{"entries": []any{object{"key": "area", "rule": "STORE-01", "use": "every step"}}}, nil
	case protocol.MethodValidate:
		target := "item/" + p.Args["key"]
		return object{"problems": []any{}, "uses": []string{"area"}, "targets": []string{reference.ReplaceAllString(target, "{}")}, "exact_targets": []string{target}, "destructive": p.Op == "put"}, nil
	case protocol.MethodReady:
		return object{"ready": true, "detail": "it keeps its items in memory", "lasting": false}, nil
	case protocol.MethodProve:
		return object{"proofs": []any{object{"name": "kept_apart", "status": protocol.ProofProven, "detail": "nothing else reads its memory"}}}, nil
	case protocol.MethodClose, protocol.MethodShutdown:
		return object{}, nil
	case protocol.MethodCall:
		fact, handle := s.call(p.Op, p.Args)
		return object{"fact": fact, "handle": handle, "evidence": object{"summary": p.Op, "request_excerpt": p.Args["key"], "duration_ms": 1}}, nil
	}
	return nil, &protocol.Error{Code: protocol.CodeUnknownMethod, Message: request.Method, Data: protocol.ErrorData{Cause: protocol.CauseInvalidRequest}}
}

var reference = regexp.MustCompile(`\$+\{[^}]*\}`)

func (s *stored) call(op string, args map[string]string) (fact object, handle string) {
	switch op {
	case "put":
		s.items[args["key"]] = args["value"]
		s.events = append(s.events, object{"seq": len(s.events), "value": args["value"]})
		return object{"stored": true}, ""
	case "get":
		if value, ok := s.items[args["key"]]; ok {
			return object{"found": true, "value": value}, ""
		}
		return object{"found": false, "value": nil}, ""
	case "watch":
		s.opened++
		s.events = []any{}
		return object{"open": true}, "watch-" + strconv.Itoa(s.opened)
	}
	return object{"events": s.events}, ""
}

func serveSolver() error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	edits, err := readEdits(editsName)
	if err != nil {
		return err
	}
	cmd := exec.Command(filepath.Join(filepath.Dir(self), realSolver), os.Args[1:]...)
	cmd.Stdin, cmd.Stderr = os.Stdin, struct{ io.Writer }{os.Stderr}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	lines := bufio.NewReader(out)
	for n := 0; ; n++ {
		line, err := lines.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			return cmd.Wait()
		}
		if err != nil {
			return err
		}
		line = bytes.TrimSuffix(line, []byte("\n"))
		if err := send(os.Stdout, line, edits, oneOf(lineName, strconv.Itoa(n)+string(line), solverNames)); err != nil {
			return errors.Join(err, cmd.Process.Kill(), out.Close())
		}
	}
}
