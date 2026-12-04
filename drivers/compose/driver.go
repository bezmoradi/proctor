package compose

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/bezmoradi/proctor/protocol"
)

var Version = "0.0.0-dev"

const (
	Name  = "compose"
	OpRun = "run"

	policyRule     = "COMPOSE-01"
	connectionRule = "COMPOSE-02"
	serviceRule    = "COMPOSE-03"
	argsRule       = "COMPOSE-04"

	streamLimit = 1 << 20
	stdinLimit  = 1 << 20
	maxJobs     = 100
	maxArgs     = 256
	maxExtra    = 64
	maxTargets  = 16
)

var (
	text     = map[string]any{"type": "string"}
	flag     = map[string]any{"type": "boolean"}
	textList = map[string]any{"type": "array", "items": text}
	textMap  = map[string]any{"type": "object", "additionalProperties": text}
)

var argsSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"job":   map[string]any{"type": "string", "pattern": `^[a-z][a-z0-9_-]{0,63}$`},
		"args":  textList,
		"stdin": text,
	},
	"required":             []string{"job"},
	"additionalProperties": false,
}

var factSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"job":              text,
		"service":          text,
		"image":            text,
		"exit_code":        map[string]any{"type": "integer", "minimum": -1, "maximum": 255},
		"duration_ms":      map[string]any{"type": "integer", "minimum": 0},
		"timed_out":        flag,
		"killed":           flag,
		"oom_killed":       flag,
		"stdout_text":      text,
		"stdout_json":      true,
		"stdout_truncated": flag,
		"stderr_text":      text,
		"stderr_truncated": flag,
		"overflow":         flag,
		"overflow_reason":  text,
	},
	"required":             []string{"job", "service", "image", "exit_code", "duration_ms", "timed_out", "killed", "oom_killed", "stdout_text", "stdout_truncated", "stderr_text", "stderr_truncated", "overflow"},
	"additionalProperties": false,
}

var jobSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"service":     text,
		"args":        textList,
		"kind":        text,
		"targets":     textList,
		"destructive": flag,
		"extra_args":  map[string]any{"type": "integer", "minimum": 0, "maximum": maxExtra},
		"timeout":     text,
		"grace":       text,
		"log_level":   text,
	},
	"required":             []string{"service", "kind"},
	"additionalProperties": false,
}

var policySchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"jobs": map[string]any{"type": "object", "additionalProperties": jobSchema},
	},
	"required":             []string{"jobs"},
	"additionalProperties": false,
}

var connectionSchema = map[string]any{
	"type": []string{"object", "null"},
	"properties": map[string]any{
		"project":           text,
		"files":             textList,
		"project_directory": text,
		"values":            textMap,
		"images":            textMap,
		"app_log":           text,
	},
	"required":             []string{"project", "files"},
	"additionalProperties": false,
}

type Driver struct {
	jobs     map[string]*job
	conn     *connection
	docker   string
	services map[string]*service
	watchMu  sync.Mutex
	watcher  *watcher
}

func New() *Driver {
	return &Driver{}
}

func (d *Driver) Hello(ctx context.Context, p protocol.HelloParams) (protocol.HelloResult, error) {
	return protocol.HelloResult{
		Name:     Name,
		Version:  Version,
		Protocol: protocol.Version,
		Operations: []protocol.Operation{{
			Name:       OpRun,
			Kind:       protocol.KindAct,
			ArgsSchema: argsSchema,
			FactSchema: factSchema,
			Credential: protocol.CredentialNone,
			Data:       []string{"$.args", "$.stdin"},
		}},
		PolicySchema:     policySchema,
		ConnectionSchema: connectionSchema,
	}, nil
}

func (d *Driver) Configure(ctx context.Context, p protocol.ConfigureParams) error {
	jobs, err := parsePolicy(p.Policy)
	if err != nil {
		return protocol.Lastingf(protocol.CauseInvalidRequest, "%v", err)
	}
	d.jobs = jobs
	if p.Connection == nil {
		if len(p.Secrets) > 0 {
			return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: secrets were given without a connection (%s)", connectionRule)
		}
		return nil
	}
	conn, err := parseConnection(p.Connection, p.Secrets)
	if err != nil {
		return protocol.Lastingf(protocol.CauseInvalidRequest, "%v", err)
	}
	docker, err := findDocker()
	if err != nil {
		return protocol.Lastingf(protocol.CauseInvalidRequest, "%v (%s)", err, connectionRule)
	}
	services, err := resolve(ctx, docker, conn, jobs)
	if err != nil {
		return protocol.Lastingf(protocol.CauseInvalidRequest, "%v", err)
	}
	d.conn, d.docker, d.services = conn, docker, services
	return nil
}

func (d *Driver) PolicyEntries() []protocol.PolicyEntry {
	out := make([]protocol.PolicyEntry, 0, len(d.jobs))
	for _, name := range sortedKeys(d.jobs) {
		out = append(out, protocol.PolicyEntry{Key: entryKey(name), Rule: policyRule, Use: fmt.Sprintf("a step that runs it, %s with job: %s", OpRun, name)})
	}
	return out
}

func entryKey(name string) string {
	return "jobs." + name
}

func (d *Driver) Prove(ctx context.Context) (protocol.ProveResult, error) {
	var described, pinned, unpinned []string
	for _, name := range sortedKeys(d.services) {
		s := d.services[name]
		described = append(described, s.describe())
		if s.pin != "" {
			pinned = append(pinned, fmt.Sprintf("%s as %s", name, s.pin))
		} else {
			unpinned = append(unpinned, name)
		}
	}
	proofs := []protocol.Proof{{
		Name:   "job_container",
		Status: protocol.ProofProven,
		Detail: fmt.Sprintf("the driver resolved each job's service from the Compose files the binding names (project %s), refused any setting outside its allowlist, and runs each job itself with docker compose run --no-deps, so a job gets no privileges, host namespace, device, added capability, Docker socket, bind mount but a read-only regular file, or volume backed by a host folder; it gets no-new-privileges, and memory and process limits when its service sets none (%s): %s. It proves what the driver asks Docker for, not Docker's own isolation: the container shares the host's kernel, and what the image holds and where its networks reach are the environment's", d.conn.project, serviceRule, strings.Join(described, "; ")),
	}}
	pin := protocol.Proof{Name: "pinned_image", Status: protocol.ProofProven}
	switch {
	case len(unpinned) == 0:
		pin.Detail = fmt.Sprintf("each job runs the image ID the binding's images.<service>.built_digest names, which the driver writes into the service in place of its image, and checks again on the exited container: %s", strings.Join(pinned, ", "))
	default:
		pin.Status = protocol.ProofUnproven
		pin.Detail = fmt.Sprintf("the binding gives no images.<service>.built_digest for %s, so those jobs run whatever image the Compose files resolve to, which the fact's image names; an authoritative run requires the pin, so give images.<service>.built_digest in the binding (REP-11)", strings.Join(unpinned, ", "))
	}
	proofs = append(proofs, pin)
	return protocol.ProveResult{Proofs: proofs}, nil
}

func (d *Driver) Ready(ctx context.Context) (protocol.ReadyResult, error) {
	if d.conn == nil {
		return protocol.ReadyResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the compose driver has no connection")
	}
	for _, name := range sortedKeys(d.services) {
		if detail := d.services[name].networksMissing(ctx, d.docker, d.conn.project); detail != "" {
			return protocol.ReadyResult{Detail: detail}, nil
		}
	}
	return protocol.ReadyResult{Ready: true, Detail: fmt.Sprintf("the Compose project %s has the networks of services %s", d.conn.project, strings.Join(sortedKeys(d.services), ", "))}, nil
}

func (d *Driver) Close(ctx context.Context, p protocol.CloseParams) error {
	return protocol.Errorf(protocol.CauseInvalidRequest, "the compose driver opens no handles, so there is no %q to close", p.Handle)
}

func (d *Driver) Shutdown() {
	d.watchMu.Lock()
	defer d.watchMu.Unlock()
	if d.watcher != nil {
		d.watcher.close()
	}
}
