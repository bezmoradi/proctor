package desktop

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/schema"
)

var Version = "0.0.0-dev"

//go:embed helper.py
var helperSource []byte

const (
	Name = "desktop"

	OpKeys         = "keys"
	OpType         = "type"
	OpAudio        = "audio"
	OpClipboard    = "clipboard"
	OpSetClipboard = "set_clipboard"
	OpWindow       = "window"
	OpText         = "text"

	ArgRule     = "DESKTOP-01"
	WindowRule  = "DESKTOP-02"
	PolicyRule  = "DESKTOP-03"
	BindingRule = "DESKTOP-04"
	SessionRule = "DESKTOP-05"

	DefaultSink     = "proctor_mic"
	DefaultDelayMS  = 12
	MaxChain        = 64
	MaxWaitMS       = 60000
	MaxTypeChars    = 10000
	MaxClipboard    = 1 << 20
	maxWindows      = 32
	maxWrapperArgs  = 64
	entryPrefix     = "windows: "
	displayTarget   = "display"
	windowTarget    = "display/window/"
	clipboardTarget = "display/clipboard"
	primaryTarget   = "display/primary"
)

var (
	aliasRE = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	comboRE = regexp.MustCompile(`^[A-Za-z0-9_]+(\+[A-Za-z0-9_]+)*$`)
	sinkRE  = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
)

var (
	text      = map[string]any{"type": "string"}
	boolean   = map[string]any{"type": "boolean"}
	integer   = map[string]any{"type": "integer", "minimum": 0}
	selection = map[string]any{"type": "string", "enum": []any{"clipboard", "primary"}}
)

func object(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

var KeysArgs = object(map[string]any{
	"keys": map[string]any{
		"type":     "array",
		"minItems": 1,
		"maxItems": MaxChain,
		"items": object(map[string]any{
			"press":   text,
			"down":    text,
			"up":      text,
			"wait_ms": map[string]any{"type": "integer", "minimum": 1, "maximum": MaxWaitMS},
		}),
	},
	"window": text,
	"audio": object(map[string]any{
		"file":     text,
		"start_ms": map[string]any{"type": "integer", "minimum": 0, "maximum": MaxWaitMS},
	}, "file"),
}, "keys")

var KeysFact = object(map[string]any{
	"window":           text,
	"keys":             integer,
	"duration_ms":      integer,
	"audio_ms":         integer,
	"audio_started_ms": map[string]any{"type": []any{"integer", "null"}},
	"audio_finished":   boolean,
}, "keys", "duration_ms")

var TypeArgs = object(map[string]any{
	"text":     map[string]any{"type": "string", "minLength": 1, "maxLength": MaxTypeChars},
	"window":   text,
	"delay_ms": map[string]any{"type": "integer", "minimum": 0, "maximum": 1000},
}, "text")

var TypeFact = object(map[string]any{
	"window":      text,
	"chars":       integer,
	"duration_ms": integer,
}, "chars", "duration_ms")

var AudioArgs = object(map[string]any{"file": text}, "file")

var AudioFact = object(map[string]any{
	"file":        text,
	"sound_ms":    integer,
	"duration_ms": integer,
}, "file", "sound_ms", "duration_ms")

var ClipboardArgs = object(map[string]any{"selection": selection})

var ClipboardFact = object(map[string]any{
	"selection":      text,
	"text":           text,
	"empty":          boolean,
	"owned":          boolean,
	"text_truncated": boolean,
}, "selection", "text", "empty", "owned", "text_truncated")

var SetClipboardArgs = object(map[string]any{
	"text":      map[string]any{"type": "string", "maxLength": MaxClipboard},
	"selection": selection,
}, "text")

var SetClipboardFact = object(map[string]any{
	"selection": text,
	"chars":     integer,
}, "selection", "chars")

var WindowArgs = object(map[string]any{"window": text}, "window")

var WindowFact = object(map[string]any{
	"window":   text,
	"found":    boolean,
	"count":    integer,
	"title":    text,
	"class":    text,
	"instance": text,
	"x":        map[string]any{"type": "integer"},
	"y":        map[string]any{"type": "integer"},
	"width":    integer,
	"height":   integer,
	"focused":  boolean,
}, "window", "found", "count")

var nodeSchema = object(map[string]any{
	"role":           text,
	"name":           text,
	"text":           text,
	"text_truncated": boolean,
	"focused":        boolean,
	"editable":       boolean,
	"checked":        boolean,
	"showing":        boolean,
}, "role", "name", "focused", "editable", "checked", "showing")

var TextFact = object(map[string]any{
	"window":          text,
	"found":           boolean,
	"title":           text,
	"nodes":           map[string]any{"type": "array", "items": nodeSchema},
	"text":            text,
	"text_truncated":  boolean,
	"focused":         map[string]any{"type": []any{"object", "null"}},
	"overflow":        boolean,
	"overflow_reason": text,
}, "window", "found", "nodes", "text", "text_truncated", "overflow")

var PolicySchema = object(map[string]any{
	"windows": map[string]any{
		"type": "object",
		"additionalProperties": object(map[string]any{
			"title":        map[string]any{"type": "string", "minLength": 1},
			"title_prefix": map[string]any{"type": "string", "minLength": 1},
			"class":        map[string]any{"type": "string", "minLength": 1},
		}),
	},
})

var ConnectionSchema = map[string]any{
	"type": []string{"object", "null"},
	"properties": map[string]any{
		"wrapper":    map[string]any{"type": "array", "items": text},
		"audio_sink": text,
		"repository": object(map[string]any{
			"root":            text,
			"protected_root":  text,
			"protected_paths": map[string]any{"type": "array", "items": text},
		}, "root", "protected_root"),
	},
	"required":             []string{"wrapper", "repository"},
	"additionalProperties": false,
}

type window struct {
	Title       string `json:"title,omitempty"`
	TitlePrefix string `json:"title_prefix,omitempty"`
	Class       string `json:"class,omitempty"`
}

func (w window) describe() string {
	var parts []string
	if w.Title != "" {
		parts = append(parts, fmt.Sprintf("title %q", w.Title))
	}
	if w.TitlePrefix != "" {
		parts = append(parts, fmt.Sprintf("a title starting %q", w.TitlePrefix))
	}
	if w.Class != "" {
		parts = append(parts, fmt.Sprintf("class %q", w.Class))
	}
	return strings.Join(parts, " and ")
}

type policy struct {
	Windows map[string]*window `json:"windows"`
}

type binding struct {
	Wrapper    []string `json:"wrapper"`
	AudioSink  string   `json:"audio_sink"`
	Repository struct {
		Root           string   `json:"root"`
		ProtectedRoot  string   `json:"protected_root"`
		ProtectedPaths []string `json:"protected_paths"`
	} `json:"repository"`
}

type Driver struct {
	policy  policy
	aliases []string
	wrapper *wrapper
	sink    string

	mu     sync.Mutex
	sess   *session
	helper string
}

func New() *Driver {
	sum := sha256.Sum256(helperSource)
	return &Driver{helper: hex.EncodeToString(sum[:])}
}

func (d *Driver) Hello(ctx context.Context, p protocol.HelloParams) (protocol.HelloResult, error) {
	return protocol.HelloResult{
		Name:     Name,
		Version:  Version,
		Protocol: protocol.Version,
		Operations: []protocol.Operation{{
			Name:       OpKeys,
			Kind:       protocol.KindAct,
			ArgsSchema: KeysArgs,
			FactSchema: KeysFact,
			Credential: protocol.CredentialNone,
			Data:       []string{"$.keys"},
			Files:      []string{"$.audio.file"},
		}, {
			Name:       OpType,
			Kind:       protocol.KindAct,
			ArgsSchema: TypeArgs,
			FactSchema: TypeFact,
			Credential: protocol.CredentialNone,
			Data:       []string{"$.text"},
			SecretArgs: []string{"$.text"},
		}, {
			Name:       OpAudio,
			Kind:       protocol.KindAct,
			ArgsSchema: AudioArgs,
			FactSchema: AudioFact,
			Credential: protocol.CredentialNone,
			Files:      []string{"$.file"},
		}, {
			Name:       OpClipboard,
			Kind:       protocol.KindObserve,
			ArgsSchema: ClipboardArgs,
			FactSchema: ClipboardFact,
			Credential: protocol.CredentialNone,
		}, {
			Name:       OpSetClipboard,
			Kind:       protocol.KindAct,
			ArgsSchema: SetClipboardArgs,
			FactSchema: SetClipboardFact,
			Credential: protocol.CredentialNone,
			Data:       []string{"$.text"},
			SecretArgs: []string{"$.text"},
		}, {
			Name:       OpWindow,
			Kind:       protocol.KindObserve,
			ArgsSchema: WindowArgs,
			FactSchema: WindowFact,
			Credential: protocol.CredentialNone,
		}, {
			Name:       OpText,
			Kind:       protocol.KindObserve,
			ArgsSchema: WindowArgs,
			FactSchema: TextFact,
			Credential: protocol.CredentialNone,
		}},
		PolicySchema:     PolicySchema,
		ConnectionSchema: ConnectionSchema,
	}, nil
}

func (d *Driver) Configure(ctx context.Context, p protocol.ConfigureParams) error {
	if len(p.Secrets) > 0 {
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: the desktop driver takes no secrets from the binding, so no key may end in _env; a secret a step types reaches it as a declared secret in desktop.type's text (%s)", BindingRule)
	}
	if err := d.parsePolicy(p.Policy); err != nil {
		return err
	}
	if p.Connection == nil {
		return nil
	}
	return d.parseBinding(p.Connection)
}

func (d *Driver) parsePolicy(raw any) error {
	var msgs []string
	bad := func(format string, args ...any) {
		msgs = append(msgs, "policy: "+fmt.Sprintf(format, args...))
	}
	if raw == nil {
		d.policy = policy{Windows: map[string]*window{}}
		return nil
	}
	if found := schema.Check(PolicySchema, raw); len(found) > 0 {
		for _, m := range found {
			bad("%s", m)
		}
		return ruleError(msgs, PolicyRule)
	}
	var pol policy
	if err := protocol.Decode(raw, &pol); err != nil {
		return ruleError([]string{"policy: " + err.Error()}, PolicyRule)
	}
	if pol.Windows == nil {
		pol.Windows = map[string]*window{}
	}
	if len(pol.Windows) > maxWindows {
		bad("windows names %d windows; at most %d are allowed", len(pol.Windows), maxWindows)
	}
	aliases := sortedKeys(pol.Windows)
	for _, alias := range aliases {
		w := pol.Windows[alias]
		if !aliasRE.MatchString(alias) {
			bad("window alias %q must match %s", alias, aliasRE)
		}
		if w == nil || (w.Title == "" && w.TitlePrefix == "" && w.Class == "") {
			bad("windows.%s needs at least one of title, title_prefix and class, which say which window on the display it is", alias)
			continue
		}
		if w.Title != "" && w.TitlePrefix != "" {
			bad("windows.%s has both title and title_prefix; give one", alias)
		}
		for k, v := range map[string]string{"title": w.Title, "title_prefix": w.TitlePrefix, "class": w.Class} {
			if hasControl(v) {
				bad("windows.%s.%s can't hold a control character", alias, k)
			}
		}
	}
	if len(msgs) > 0 {
		sort.Strings(msgs)
		return ruleError(msgs, PolicyRule)
	}
	d.policy, d.aliases = pol, aliases
	return nil
}

func (d *Driver) parseBinding(raw any) error {
	var b binding
	if err := protocol.Decode(raw, &b); err != nil {
		return ruleError([]string{"connection: " + err.Error() + "; the desktop binding has wrapper: [<absolute path>, <args>...] and an optional audio_sink"}, BindingRule)
	}
	repo := &repository{root: b.Repository.Root, protectedRoot: b.Repository.ProtectedRoot, protectedPaths: b.Repository.ProtectedPaths}
	repo.resolveReal()
	var msgs []string
	w, problems := parseWrapper(b.Wrapper)
	for _, m := range problems {
		msgs = append(msgs, "connection: wrapper "+m)
	}
	if w != nil {
		if err := repo.checkOutside(w.path); err != nil {
			msgs = append(msgs, "connection: wrapper "+err.Error())
		}
	}
	sink := b.AudioSink
	switch {
	case sink == "":
		sink = DefaultSink
	case !sinkRE.MatchString(sink):
		msgs = append(msgs, fmt.Sprintf("connection: audio_sink %q must be a PulseAudio sink name of letters, digits, _, . and -, such as %s", sink, DefaultSink))
	}
	if len(msgs) > 0 {
		return ruleError(msgs, BindingRule)
	}
	d.wrapper, d.sink = w, sink
	return nil
}

func (d *Driver) PolicyEntries() []protocol.PolicyEntry {
	out := make([]protocol.PolicyEntry, 0, len(d.aliases))
	for _, a := range d.aliases {
		out = append(out, protocol.PolicyEntry{Key: entryPrefix + a, Rule: WindowRule, Use: fmt.Sprintf("a desktop step with window: %s", a)})
	}
	return out
}

func (d *Driver) Prove(ctx context.Context) (protocol.ProveResult, error) {
	if d.wrapper == nil {
		return protocol.ProveResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the desktop driver has no connection")
	}
	w := d.wrapper
	return protocol.ProveResult{Proofs: []protocol.Proof{{
		Name:   "wrapper",
		Status: protocol.ProofProven,
		Detail: fmt.Sprintf("the driver reaches the desktop only through the binding's wrapper %s, followed by python3 -u -c and a short loader; the wrapper's program %s has sha256 %s, which the driver checks again each time it starts a session. The binding, which the environment's up script writes, chose it; what the wrapper reaches, such as a container, is the job's to prove", w.describe(), w.path, w.sha256),
	}, {
		Name:   "helper",
		Status: protocol.ProofProven,
		Detail: fmt.Sprintf("every call goes over one long-lived session to a helper the driver sends through the wrapper's stdin when the session starts, never a program from the repository or the image: the helper built into this driver, sha256 %s, which runs xdotool, xclip and paplay and reads AT-SPI where the wrapper leads; the session starts again only after it ended or overran a step's deadline", d.helper),
	}}}, nil
}

func (d *Driver) Ready(ctx context.Context) (protocol.ReadyResult, error) {
	if d.wrapper == nil {
		return protocol.ReadyResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the desktop driver has no connection")
	}
	rctx, cancel := context.WithTimeout(ctx, startTimeout+pingTimeout)
	defer cancel()
	res, err := d.request(rctx, map[string]any{"op": "ping"}, pingTimeout)
	if err != nil {
		return protocol.ReadyResult{Ready: false, Detail: err.Error()}, nil
	}
	var ping struct {
		Display      string          `json:"display"`
		Tools        map[string]bool `json:"tools"`
		ATSPIMissing *string         `json:"atspi_missing"`
	}
	if err := decodeAnswer(res, &ping); err != nil {
		return protocol.ReadyResult{Ready: false, Detail: fmt.Sprintf("the helper's answer to ping doesn't read: %v (%s)", err, SessionRule)}, nil
	}
	if ping.ATSPIMissing == nil {
		return protocol.ReadyResult{Ready: false, Detail: fmt.Sprintf("the helper's answer to ping doesn't say whether AT-SPI is available (%s)", SessionRule)}, nil
	}
	if !ping.Tools["xdotool"] {
		return protocol.ReadyResult{Ready: false, Detail: fmt.Sprintf("the X display %s answers, but xdotool isn't installed where the wrapper leads; the driver's image recipe installs it (%s)", ping.Display, SessionRule)}, nil
	}
	var missing []string
	for _, t := range []string{"xclip", "paplay"} {
		if !ping.Tools[t] {
			missing = append(missing, t)
		}
	}
	if *ping.ATSPIMissing != "" {
		missing = append(missing, fmt.Sprintf("AT-SPI (python3-gi with gir1.2-atspi-2.0: %s)", *ping.ATSPIMissing))
	}
	detail := fmt.Sprintf("the helper answers through the wrapper %s, and the X display %s and xdotool work", d.wrapper.path, ping.Display)
	if len(missing) > 0 {
		detail += "; missing, so the steps that need them fail: " + strings.Join(missing, ", ")
	}
	return protocol.ReadyResult{Ready: true, Detail: detail}, nil
}

func (d *Driver) Close(ctx context.Context, p protocol.CloseParams) error {
	return protocol.Errorf(protocol.CauseInvalidRequest, "the desktop driver opens no handles, so it has no %q to close", p.Handle)
}

func (d *Driver) Stop() {
	d.mu.Lock()
	s := d.sess
	d.sess = nil
	d.mu.Unlock()
	if s != nil {
		s.stop(stopGrace)
	}
}

func ruleError(msgs []string, rule string) error {
	return protocol.Lastingf(protocol.CauseInvalidRequest, "%s (%s)", strings.Join(msgs, "; "), rule)
}

func hasControl(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
