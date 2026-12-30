package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/clipolicy"
	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/drivers/cli/sandbox"
	"proctor/drivers/cli/terminal"
)

var Version = "0.0.0-dev"

const (
	driverName  = "cli"
	opRun       = "run"
	streamLimit = 1 << 20
	stdinLimit  = 1 << 20
	maxCommands = 200
	maxArgs     = 256
	maxExtra    = 64
	maxTargets  = 16
	maxEnv      = 64
)

var (
	text       = map[string]any{"type": "string"}
	flag       = map[string]any{"type": "boolean"}
	textList   = map[string]any{"type": "array", "items": text}
	commandRef = map[string]any{"type": "string", "pattern": `^[a-z][a-z0-9_-]{0,63}$`}
)

var argsSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"command":      commandRef,
		"args":         textList,
		"stdin":        text,
		"env":          map[string]any{"type": "object", "additionalProperties": text},
		"close_stdout": flag,
		"close_stderr": flag,
	},
	"required":             []string{"command"},
	"additionalProperties": false,
}

var startArgsSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"command":      commandRef,
		"args":         textList,
		"stdin":        text,
		"env":          map[string]any{"type": "object", "additionalProperties": text},
		"close_stdin":  flag,
		"close_stdout": flag,
		"close_stderr": flag,
		"cols":         map[string]any{"type": "integer", "minimum": terminal.MinCols, "maximum": terminal.MaxCols},
		"rows":         map[string]any{"type": "integer", "minimum": terminal.MinRows, "maximum": terminal.MaxRows},
		"background":   map[string]any{"type": "string", "pattern": backgroundColor.String()},
		"answers":      answersSchema,
	},
	"required":             []string{"command"},
	"additionalProperties": false,
}

var factSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"command":           text,
		"exit_code":         map[string]any{"type": "integer", "minimum": -1, "maximum": 255},
		"signal":            text,
		"duration_ms":       map[string]any{"type": "integer", "minimum": 0},
		"timed_out":         flag,
		"killed":            flag,
		"stdout_text":       text,
		"stdout_json":       true,
		"stdout_jsonl":      map[string]any{"type": "array"},
		"stdout_jsonl_tail": text,
		"stdout_truncated":  flag,
		"stderr_text":       text,
		"stderr_truncated":  flag,
		"overflow":          flag,
		"overflow_reason":   text,
		"cpu_user_ms":       count,
		"cpu_system_ms":     count,
		"max_rss_kib":       count,
	},
	"required":             []string{"command", "exit_code", "duration_ms", "timed_out", "killed", "stdout_text", "stdout_truncated", "stderr_text", "stderr_truncated", "overflow"},
	"additionalProperties": false,
}

var startFactSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"command": text,
		"pid":     map[string]any{"type": "integer", "minimum": 1},
		"started": flag,
	},
	"required":             []string{"command", "pid", "started"},
	"additionalProperties": false,
}

var outputFactSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"command":           text,
		"exited":            flag,
		"exit_code":         map[string]any{"type": "integer", "minimum": -1, "maximum": 255},
		"signal":            text,
		"duration_ms":       map[string]any{"type": "integer", "minimum": 0},
		"timed_out":         flag,
		"killed":            flag,
		"stdout_text":       text,
		"stdout_json":       true,
		"stdout_jsonl":      map[string]any{"type": "array"},
		"stdout_jsonl_tail": text,
		"stdout_truncated":  flag,
		"stderr_text":       text,
		"stderr_truncated":  flag,
		"overflow":          flag,
		"overflow_reason":   text,
		"cpu_user_ms":       count,
		"cpu_system_ms":     count,
		"max_rss_kib":       count,
	},
	"required":             []string{"command", "exited", "duration_ms", "timed_out", "killed", "stdout_text", "stdout_truncated", "stderr_text", "stderr_truncated", "overflow"},
	"additionalProperties": false,
}

var signalArgsSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"signal": map[string]any{"type": "string", "enum": signalNames},
		"to":     map[string]any{"type": "string", "enum": signalTargets},
		"when": map[string]any{
			"type":                 "object",
			"properties":           map[string]any{"output": text},
			"required":             []string{"output"},
			"additionalProperties": false,
		},
	},
	"required":             []string{"signal"},
	"additionalProperties": false,
}

var signalFactSchema = map[string]any{
	"type":                 "object",
	"properties":           map[string]any{"command": text, "signal": text, "running": flag, "delay_ms": count},
	"required":             []string{"command", "signal", "running"},
	"additionalProperties": false,
}

var stdinArgsSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"text":  text,
		"close": flag,
		"keys":  map[string]any{"type": "array", "items": text, "maxItems": terminal.MaxKeys},
		"paste": text,
	},
	"additionalProperties": false,
}

var resizeArgsSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"cols": map[string]any{"type": "integer", "minimum": terminal.MinCols, "maximum": terminal.MaxCols},
		"rows": map[string]any{"type": "integer", "minimum": terminal.MinRows, "maximum": terminal.MaxRows},
	},
	"required":             []string{"cols", "rows"},
	"additionalProperties": false,
}

var resizeFactSchema = map[string]any{
	"type":                 "object",
	"properties":           map[string]any{"command": text, "cols": map[string]any{"type": "integer"}, "rows": map[string]any{"type": "integer"}},
	"required":             []string{"command", "cols", "rows"},
	"additionalProperties": false,
}

var count = map[string]any{"type": "integer", "minimum": 0}

var screenColor = map[string]any{"type": []string{"integer", "string"}, "minimum": 0, "maximum": 255, "pattern": "^(default|#[0-9a-f]{6})$"}

var screenSpan = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"row": count, "col": count, "text": text, "fg": screenColor, "bg": screenColor,
		"bold": flag, "italic": flag, "underline": flag, "reverse": flag,
	},
	"required":             []string{"row", "col", "text", "fg", "bg", "bold", "italic", "underline", "reverse"},
	"additionalProperties": false,
}

var screenFactSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"command":    text,
		"cols":       count,
		"rows":       count,
		"lines":      textList,
		"text":       text,
		"spans":      map[string]any{"type": "array", "items": screenSpan},
		"alt_screen": flag,
		"title":      text,
		"bells":      count,
		"scrollback": textList,
		"cursor": map[string]any{
			"type":                 "object",
			"properties":           map[string]any{"row": count, "col": count, "visible": flag},
			"required":             []string{"row", "col", "visible"},
			"additionalProperties": false,
		},
		"modes": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"application_cursor_keys": flag,
				"bracketed_paste":         flag,
				"focus_reporting":         flag,
				"mouse_tracking":          flag,
				"synchronized_output":     flag,
			},
			"required":             []string{"application_cursor_keys", "bracketed_paste", "focus_reporting", "mouse_tracking", "synchronized_output"},
			"additionalProperties": false,
		},
		"scrollback_dropped": count,
		"settled_ms":         count,
		"exited":             flag,
		"overflow":           flag,
		"overflow_reason":    text,
		"exit_code":          map[string]any{"type": "integer", "minimum": -1, "maximum": 255},
		"signal":             text,
		"tty": map[string]any{
			"type":                 "object",
			"properties":           map[string]any{"echo": flag, "canonical": flag},
			"required":             []string{"echo", "canonical"},
			"additionalProperties": false,
		},
	},
	"required":             []string{"command", "cols", "rows", "lines", "text", "spans", "cursor", "alt_screen", "title", "bells", "scrollback", "scrollback_dropped", "settled_ms", "modes", "exited", "overflow"},
	"additionalProperties": false,
}

var stdinFactSchema = map[string]any{
	"type":                 "object",
	"properties":           map[string]any{"command": text, "bytes": map[string]any{"type": "integer", "minimum": 0}, "closed": flag},
	"required":             []string{"command", "bytes", "closed"},
	"additionalProperties": false,
}

var commandSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"program":     text,
		"args":        textList,
		"kind":        map[string]any{"type": "string", "enum": []string{protocol.KindAct, protocol.KindObserve}},
		"targets":     textList,
		"destructive": flag,
		"extra_args":  map[string]any{"type": "integer", "minimum": 0, "maximum": maxExtra},
		"dir":         text,
		"env":         textList,
		"fixed_env":   map[string]any{"type": "object", "additionalProperties": text},
		"step_env":    textList,
		"timeout":     text,
		"file_args":   map[string]any{"type": "array", "items": map[string]any{"type": "integer", "minimum": 1, "maximum": maxArgs}},
		"grace":       text,
		"network":     map[string]any{"type": "string", "enum": []string{networkNone}},
		"start":       flag,
		"terminal":    flag,
		"rpc":         map[string]any{"type": "string", "enum": []string{rpcLines}},
	},
	"required":             []string{"program", "kind"},
	"additionalProperties": false,
}

var defaultsSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"dir":       text,
		"env":       textList,
		"fixed_env": map[string]any{"type": "object", "additionalProperties": text},
		"timeout":   text,
		"grace":     text,
	},
	"additionalProperties": false,
}

var policySchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"commands": map[string]any{"type": "object", "additionalProperties": commandSchema},
		"defaults": defaultsSchema,
	},
	"required":             []string{"commands"},
	"additionalProperties": false,
}

var connectionSchema = map[string]any{
	"type": []string{"object", "null"},
	"properties": map[string]any{
		"repository": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"root":            text,
				"protected_root":  text,
				"protected_paths": textList,
			},
			"required":             []string{"root", "protected_root"},
			"additionalProperties": false,
		},
		"programs": map[string]any{"type": "object", "additionalProperties": text},
		"values":   map[string]any{"type": "object", "additionalProperties": text},
		"wrapper":  textList,
		"container": map[string]any{
			"type":                 "object",
			"properties":           map[string]any{"name": text, "socket": text},
			"required":             []string{"name", "socket"},
			"additionalProperties": false,
		},
	},
	"required":             []string{"repository"},
	"additionalProperties": false,
}

type driver struct {
	commands map[string]*command
	repo     *repository
	env      map[string]string
	wrapper  *wrapper
	target   *containerTarget
	procs    processes
	keeper   keeper
}

func (d *driver) Hello(ctx context.Context, p protocol.HelloParams) (protocol.HelloResult, error) {
	return protocol.HelloResult{
		Name:     driverName,
		Version:  Version,
		Protocol: protocol.Version,
		Operations: []protocol.Operation{{
			Name:       opRun,
			Kind:       protocol.KindByArgs,
			ArgsSchema: argsSchema,
			FactSchema: factSchema,
			Credential: protocol.CredentialNone,
			Data:       []string{"$.args", "$.stdin"},
		}, {
			Name:         opStart,
			Kind:         protocol.KindAct,
			ArgsSchema:   startArgsSchema,
			FactSchema:   startFactSchema,
			OpensHandle:  true,
			StartsSource: true,
			Credential:   protocol.CredentialNone,
			Data:         []string{"$.args", "$.stdin", "$.answers"},
		}, {
			Name:        opOutput,
			Kind:        protocol.KindObserve,
			FactSchema:  outputFactSchema,
			UsesHandle:  true,
			Accumulates: true,
			Credential:  protocol.CredentialNone,
		}, {
			Name:       opSignal,
			Kind:       protocol.KindAct,
			ArgsSchema: signalArgsSchema,
			FactSchema: signalFactSchema,
			UsesHandle: true,
			Credential: protocol.CredentialNone,
		}, {
			Name:       opStdin,
			Kind:       protocol.KindAct,
			ArgsSchema: stdinArgsSchema,
			FactSchema: stdinFactSchema,
			UsesHandle: true,
			Credential: protocol.CredentialNone,
			Data:       []string{"$.text", "$.paste"},
		}, {
			Name:        opScreen,
			Kind:        protocol.KindObserve,
			FactSchema:  screenFactSchema,
			UsesHandle:  true,
			Accumulates: true,
			Credential:  protocol.CredentialNone,
		}, {
			Name:       opResize,
			Kind:       protocol.KindAct,
			ArgsSchema: resizeArgsSchema,
			FactSchema: resizeFactSchema,
			UsesHandle: true,
			Credential: protocol.CredentialNone,
		}, {
			Name:       opRPC,
			Kind:       protocol.KindAct,
			ArgsSchema: rpcArgsSchema,
			FactSchema: rpcFactSchema,
			UsesHandle: true,
			Credential: protocol.CredentialNone,
			Data:       []string{"$.params", "$.result", "$.error"},
		}, {
			Name:        opMessages,
			Kind:        protocol.KindObserve,
			ArgsSchema:  messagesArgsSchema,
			FactSchema:  messagesFactSchema,
			UsesHandle:  true,
			Accumulates: true,
			Credential:  protocol.CredentialNone,
		}},
		PolicySchema:     policySchema,
		ConnectionSchema: connectionSchema,
	}, nil
}

func (d *driver) Configure(ctx context.Context, p protocol.ConfigureParams) error {
	commands, err := parsePolicy(p.Policy)
	if err != nil {
		return protocol.Lastingf(protocol.CauseInvalidRequest, "%v", err)
	}
	d.commands = commands
	if p.Connection == nil {
		if len(p.Secrets) > 0 {
			return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: secrets were given without a connection (%s)", connectionRule)
		}
		return nil
	}
	repo, env, wrap, target, err := parseConnection(p.Connection, p.Secrets, commands)
	if err != nil {
		return protocol.Lastingf(protocol.CauseInvalidRequest, "%v", err)
	}
	if target != nil {
		d.target = target
		if msgs := d.checkContainerCommands(repo.programs); len(msgs) > 0 {
			d.target = nil
			return protocol.Lastingf(protocol.CauseInvalidRequest, "%s", strings.Join(msgs, "; "))
		}
		target.api = newEngine(target.socket)
		d.repo, d.env = repo, env
		return nil
	}
	var msgs []string
	if wrap != nil {
		if err := repo.checkObserved(wrap.path, "connection: wrapper "+wrap.path, ", since every command, observe ones included, runs through it"); err != nil {
			msgs = append(msgs, err.Error())
		}
		if wrap.sandbox != nil {
			msgs = append(msgs, loaderVariables(commands)...)
		}
	}
	dirsSeen := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(commands)) {
		c := commands[name]
		if _, err := repo.resolve(c); err != nil && !errors.Is(err, errInstanceDir) {
			msgs = append(msgs, fmt.Sprintf("policy: commands.%s: %v", name, err))
			continue
		}
		owner := c.owner(clipolicy.Dir)
		if err := repo.checkCommandDir(c.Dir); err != nil {
			if !dirsSeen[owner] {
				msgs = append(msgs, fmt.Sprintf("policy: %s: dir: %v (%s)", owner, err, policyRule))
			}
			dirsSeen[owner] = true
			continue
		}
		if c.Kind == protocol.KindObserve {
			if err := repo.checkArgFiles(c, c.Args, c.ExtraArgs == 0); err != nil {
				msgs = append(msgs, fmt.Sprintf("policy: commands.%s: %v", name, err))
			}
		}
	}
	if len(msgs) > 0 {
		return protocol.Lastingf(protocol.CauseInvalidRequest, "%s", strings.Join(msgs, "; "))
	}
	if offline := offlineCommands(commands); len(offline) > 0 {
		if err := probeNetwork(ctx); err != nil {
			return protocol.Lastingf(protocol.CauseInvalidRequest, "policy: commands %s have network: none, which the driver can't enforce on this machine: %v; run them where it can (%s)", strings.Join(offline, ", "), err, networkRule)
		}
	}
	d.repo, d.env, d.wrapper = repo, env, wrap
	return nil
}

func loaderVariables(commands map[string]*command) []string {
	var msgs []string
	seen := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(commands)) {
		c := commands[name]
		for _, k := range slices.Sorted(maps.Keys(c.FixedEnv)) {
			at := c.place(clipolicy.FixedEnv + "." + k)
			if sandbox.LoaderName(k) && !seen[at] {
				seen[at] = true
				msgs = append(msgs, fmt.Sprintf("policy: %s would load a library into %s, the binding's wrapper, which runs on the host; the container gets only the variables the wrapper's --env names, never a loader variable; remove it from fixed_env and set it in the container's image instead (%s)", at, sandbox.Program, connectionRule))
			}
		}
	}
	return msgs
}

func offlineCommands(commands map[string]*command) []string {
	var out []string
	for _, name := range slices.Sorted(maps.Keys(commands)) {
		if commands[name].Network == networkNone {
			out = append(out, name)
		}
	}
	return out
}

func (d *driver) PolicyEntries() []protocol.PolicyEntry {
	out := make([]protocol.PolicyEntry, 0, len(d.commands))
	for _, name := range slices.Sorted(maps.Keys(d.commands)) {
		use := fmt.Sprintf("a step that runs it, cli.run with command: %s", name)
		if d.commands[name].Start {
			use = fmt.Sprintf("a step that runs or starts it, cli.run or cli.start with command: %s", name)
		}
		out = append(out, protocol.PolicyEntry{Key: entryKey(name), Rule: policyRule, Use: use})
	}
	for _, name := range startCommands(d.commands) {
		out = append(out, protocol.PolicyEntry{Key: startKey(name), Rule: processRule, Use: fmt.Sprintf("a step that starts it, cli.start with command: %s", name)})
	}
	return out
}

func entryKey(name string) string {
	return "commands." + name
}

func startKey(name string) string {
	return "commands." + name + ".start"
}

func (d *driver) Prove(ctx context.Context) (protocol.ProveResult, error) {
	observe := 0
	for _, c := range d.commands {
		if c.Kind == protocol.KindObserve {
			observe++
		}
	}
	if d.target != nil {
		return protocol.ProveResult{Proofs: d.containerProofs(observe)}, nil
	}
	proofs := []protocol.Proof{{
		Name:   "observe_files",
		Status: protocol.ProofProven,
		Detail: fmt.Sprintf("each of the %d observe commands runs a program file, and is given argument files and folders, and files and folders a step's env values name, that the tested commit can't change: outside %s or under a protected folder, with no symbolic link inside the repository on the path and no folder that holds the repository; a runner, such as make, npm, go or python -m, finds the project files it reads from its working folder, such as a Makefile, package.json or go.mod, only in protected folders; the driver checks it again before every run (%s). It doesn't prove what the program reads or runs beyond those files, such as a file or program named inside an argument's text (sh -c), a runner started through another program (env make), a module a protected script loads from elsewhere, such as node_modules, or a program a protected script starts", observe, d.repo.root, locationRule),
	}}
	if w := d.wrapper; w != nil {
		proofs = append(proofs, protocol.Proof{
			Name:   "wrapper",
			Status: protocol.ProofProven,
			Detail: fmt.Sprintf("every command runs as the binding's wrapper %s, followed by its program's path and arguments; the wrapper's program %s has sha256 %s, which the driver checks again before every run. The binding, which the environment's up script writes, chose it; what it isolates is the job's to prove, and sandbox says what the driver itself can't", w.describe(), w.path, w.sha256),
		})
	}
	isolated := protocol.Proof{Name: "sandbox", Status: protocol.ProofUnproven, Detail: "a command runs as Proctor's user, with that user's files and network; the driver runs only declared programs, without a shell, in the repository or the folder its dir names, with only PATH, HOME, TMPDIR and the variables the command's env, fixed_env and step_env give, and stops its process group at the deadline, with SIGTERM its grace before it and SIGKILL at it, but it can't limit what the program does"}
	switch w := d.wrapper; {
	case w != nil && w.sandbox != nil:
		isolated.Status = protocol.ProofProven
		isolated.Detail = fmt.Sprintf("every command runs through %s, the program this cli driver was built with (sha256 %s), which runs it in %s. Each command's program and arguments, and its folder, which must be inside a mounted one, are passed on unchanged; the sandbox reaches Docker only through the docker program at a fixed path, with none of the command's variables but those named, and refuses a mount with a symbolic link on its path or inside a writable one (%s). It proves what the driver asks Docker for, not Docker's own isolation: the container shares the host's kernel, and the image's contents and what the mounted folders hold are the job's", sandbox.Program, w.sha256, w.sandbox.Describe(), connectionRule)
	case w != nil:
		isolated.Detail = "every command runs through the binding's wrapper, as Proctor's user, with only PATH, HOME, TMPDIR and the variables the command's env, fixed_env and step_env give, and the wrapper's process group is stopped at the deadline, with SIGTERM its grace before it and SIGKILL at it; the driver can't tell what the wrapper isolates, such as a container without network, so a command runs with that user's files and network unless the wrapper takes them away"
		if sandboxSHA256 != "" {
			isolated.Detail += fmt.Sprintf("; with %s, the program this driver was built with (sha256 %s), as the wrapper, the driver proves what the container takes away", sandbox.Program, sandboxSHA256)
		}
	}
	offline := offlineCommands(d.commands)
	if len(offline) > 0 {
		isolated.Detail += fmt.Sprintf("; network_none says how the commands with network: none (%s) are cut off", strings.Join(offline, ", "))
	}
	proofs = append(proofs, isolated)
	if started := startCommands(d.commands); len(started) > 0 {
		detail := fmt.Sprintf("each process a step starts with cli.start (commands %s) runs in a process group of its own, and a keeper process outside the group, which no signal a step sends the group reaches, kills the whole group as soon as the driver ends, however it ends; when its handle closes at the end of the scenario, the driver sends the group SIGTERM, then SIGCONT, waits up to the command's grace for the program, then kills the group with SIGKILL and waits for the program to end, so nothing in the group outlives the scenario. It doesn't prove that nothing left the group: a process that makes a group or session of its own, as setsid and daemons that detach do, isn't stopped, though the driver reports one that still holds the output open (%s)", strings.Join(started, ", "), processRule)
		if tty := terminalCommands(d.commands); len(tty) > 0 {
			detail += fmt.Sprintf("; a command with terminal: true (%s) leads a session of its own on the terminal the driver opened, and its process group, the session's first, is the group the keeper and the close stop; a process the program moves to another group of the session, as a shell's job control does, isn't stopped, though closing the terminal sends the session SIGHUP", strings.Join(tty, ", "))
		}
		proofs = append(proofs, protocol.Proof{Name: "processes", Status: protocol.ProofProven, Detail: detail})
	}
	if len(offline) > 0 {
		around := ""
		if d.wrapper != nil {
			around = "; the wrapper runs inside the restriction too, since the driver starts it there"
		}
		proofs = append(proofs, protocol.Proof{
			Name:   "network_none",
			Status: protocol.ProofProven,
			Detail: fmt.Sprintf("%s with network: none (%s) runs without network, enforced by %s. A probe the driver started the same way couldn't connect to a listener the driver opened on 127.0.0.1, which the driver itself reached%s (%s)", plural.Word(len(offline), "the command", fmt.Sprintf("each of the %d commands", len(offline))), strings.Join(offline, ", "), networkMechanism(), around, networkRule),
		})
	}
	return protocol.ProveResult{Proofs: proofs}, nil
}

func (d *driver) Ready(ctx context.Context) (protocol.ReadyResult, error) {
	if d.repo == nil {
		return protocol.ReadyResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the cli driver has no connection")
	}
	if d.target != nil {
		return d.readyContainer(ctx), nil
	}
	for _, name := range slices.Sorted(maps.Keys(d.commands)) {
		c := d.commands[name]
		if _, err := d.repo.resolve(c); err != nil {
			return protocol.ReadyResult{Detail: fmt.Sprintf("command %s: %v", name, err), Lasting: c.Kind == protocol.KindObserve}, nil
		}
	}
	through := ""
	if d.wrapper != nil {
		through = ", through the wrapper " + d.wrapper.path
	}
	return protocol.ReadyResult{Ready: true, Detail: fmt.Sprintf("%s in %s%s", plural.Word(len(d.commands), "1 command resolves to a program; it runs", fmt.Sprintf("%d commands resolve to programs; they run", len(d.commands))), d.repo.root, through)}, nil
}

func (d *driver) Close(ctx context.Context, p protocol.CloseParams) error {
	proc := d.procs.take(p.Handle)
	if proc == nil {
		return protocol.Errorf(protocol.CauseInvalidRequest, "no process the driver started has handle %q; give on the handle that a cli.start earlier in this scenario opened with as (%s)", p.Handle, processRule)
	}
	done := make(chan error, 1)
	go func() { done <- proc.stop(proc.c.grace) }()
	t := time.NewTimer(closeBudget)
	defer t.Stop()
	select {
	case err := <-done:
		return err
	case <-t.C:
	}
	what, since := proc.phase()
	return protocol.Errorf(protocol.CauseTimeout, "command %s: closing it didn't finish within %s, the most the driver takes so it answers before Proctor stops it: it was %s, for %d ms; the driver goes on stopping it, and its keeper kills the group when the driver ends (%s)", proc.c.Name, duration.Format(closeBudget), what, since.Milliseconds(), processRule)
}

func main() {
	if len(os.Args) == 3 && os.Args[1] == probeArg {
		os.Exit(probeChild(os.Args[2]))
	}
	if len(os.Args) == 2 && os.Args[1] == keeperArg {
		os.Exit(keeperChild())
	}
	if len(os.Args) == 4 && os.Args[1] == containerKeeperArg {
		os.Exit(containerKeeperChild(os.Args[2], os.Args[3]))
	}
	d := &driver{keeper: keeper{args: []string{keeperArg}}}
	err := protocol.Serve(d)
	d.procs.stopAll()
	if d.target != nil {
		d.target.stopLateStarts()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
