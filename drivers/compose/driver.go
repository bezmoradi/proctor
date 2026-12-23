package compose

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/duration"
)

var Version = "0.0.0-dev"

const (
	Name     = "compose"
	OpRun    = "run"
	OpStart  = "start"
	OpOutput = "output"
	OpSignal = "signal"

	policyRule     = "COMPOSE-01"
	connectionRule = "COMPOSE-02"
	serviceRule    = "COMPOSE-03"
	argsRule       = "COMPOSE-04"
	processRule    = "COMPOSE-05"
	closeBudget    = 10 * time.Second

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

var (
	count      = map[string]any{"type": "integer", "minimum": 0}
	outputList = map[string]any{"type": "array", "items": map[string]any{
		"type": "object",
		"properties": map[string]any{
			"path":    text,
			"exists":  flag,
			"files":   count,
			"bytes":   count,
			"skipped": count,
			"reason":  text,
		},
		"required":             []string{"path", "exists", "files", "bytes", "skipped"},
		"additionalProperties": false,
	}}
)

var factSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"job":              text,
		"service":          text,
		"image":            text,
		"exit_code":        map[string]any{"type": "integer", "minimum": -1, "maximum": 255},
		"duration_ms":      count,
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
		"outputs_folder":   text,
		"outputs":          outputList,
	},
	"required":             []string{"job", "service", "image", "exit_code", "duration_ms", "timed_out", "killed", "oom_killed", "stdout_text", "stdout_truncated", "stderr_text", "stderr_truncated", "overflow"},
	"additionalProperties": false,
}

var startFactSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"job":     text,
		"service": text,
		"image":   text,
		"started": flag,
	},
	"required":             []string{"job", "service", "image", "started"},
	"additionalProperties": false,
}

var outputFactSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"job":              text,
		"service":          text,
		"image":            text,
		"exited":           flag,
		"exit_code":        map[string]any{"type": "integer", "minimum": -1, "maximum": 255},
		"duration_ms":      count,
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
		"outputs_folder":   text,
		"outputs":          outputList,
	},
	"required":             []string{"job", "service", "image", "exited", "duration_ms", "timed_out", "killed", "stdout_text", "stdout_truncated", "stderr_text", "stderr_truncated", "overflow"},
	"additionalProperties": false,
}

var signalArgsSchema = map[string]any{
	"type":                 "object",
	"properties":           map[string]any{"signal": map[string]any{"type": "string", "enum": signalNames}},
	"required":             []string{"signal"},
	"additionalProperties": false,
}

var signalFactSchema = map[string]any{
	"type":                 "object",
	"properties":           map[string]any{"job": text, "signal": text, "running": flag},
	"required":             []string{"job", "signal", "running"},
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
		"start":       flag,
		"outputs":     textList,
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
		"outputs_dir":       text,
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
	procs    processes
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
		}, {
			Name:        OpStart,
			Kind:        protocol.KindAct,
			ArgsSchema:  argsSchema,
			FactSchema:  startFactSchema,
			OpensHandle: true,
			Credential:  protocol.CredentialNone,
			Data:        []string{"$.args", "$.stdin"},
		}, {
			Name:        OpOutput,
			Kind:        protocol.KindObserve,
			FactSchema:  outputFactSchema,
			UsesHandle:  true,
			Accumulates: true,
			Credential:  protocol.CredentialNone,
		}, {
			Name:       OpSignal,
			Kind:       protocol.KindAct,
			ArgsSchema: signalArgsSchema,
			FactSchema: signalFactSchema,
			UsesHandle: true,
			Credential: protocol.CredentialNone,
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
	conn, err := parseConnection(p.Connection, p.Secrets, jobs)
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
	for _, name := range slices.Sorted(maps.Keys(d.jobs)) {
		use := fmt.Sprintf("a step that runs it, %s with job: %s", OpRun, name)
		if d.jobs[name].Start {
			use = fmt.Sprintf("a step that runs or starts it, %s or %s with job: %s", OpRun, OpStart, name)
		}
		out = append(out, protocol.PolicyEntry{Key: entryKey(name), Rule: policyRule, Use: use})
	}
	for _, name := range slices.Sorted(maps.Keys(d.jobs)) {
		if d.jobs[name].Start {
			out = append(out, protocol.PolicyEntry{Key: startKey(name), Rule: processRule, Use: fmt.Sprintf("a step that starts it, a %s step with job: %s", OpStart, name)})
		}
	}
	return out
}

func entryKey(name string) string {
	return "jobs." + name
}

func startKey(name string) string {
	return "jobs." + name + ".start"
}

func (d *Driver) Prove(ctx context.Context) (protocol.ProveResult, error) {
	var described, pinned, unpinned []string
	for _, name := range slices.Sorted(maps.Keys(d.services)) {
		s := d.services[name]
		described = append(described, s.describe())
		if s.pin != "" {
			pinned = append(pinned, fmt.Sprintf("%s as %s", name, s.pin))
		} else {
			unpinned = append(unpinned, name)
		}
	}
	var copied, started []string
	for _, name := range slices.Sorted(maps.Keys(d.jobs)) {
		if j := d.jobs[name]; len(j.Outputs) > 0 {
			copied = append(copied, fmt.Sprintf("%s's %s", name, strings.Join(j.Outputs, ", ")))
		}
		if d.jobs[name].Start {
			started = append(started, name)
		}
	}
	outputs := ""
	if len(copied) > 0 {
		outputs = fmt.Sprintf(". After a job exits, the driver copies its outputs (%s) out of the container with docker cp into a new folder under the binding's outputs_dir %s, writing each regular file and folder itself, never a link, device or other entry, and at most %d files and %d MiB a run", strings.Join(copied, "; "), d.conn.outputs, maxCopiedFiles, maxCopiedBytes>>20)
	}
	proofs := []protocol.Proof{{
		Name:   "job_container",
		Status: protocol.ProofProven,
		Detail: fmt.Sprintf("the driver resolved each job's service from the Compose files the binding names (project %s), refused any setting outside its allowlist, and runs each job itself with docker compose run --no-deps, so a job gets no privileges, host namespace, device, added capability, Docker socket, bind mount but a read-only regular file, or volume backed by a host folder; it gets no-new-privileges, and memory and process limits when its service sets none (%s): %s%s. It proves what the driver asks Docker for, not Docker's own isolation: the container shares the host's kernel, and what the image holds and where its networks reach are the environment's", d.conn.project, serviceRule, strings.Join(described, "; "), outputs),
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
	if len(started) > 0 {
		proofs = append(proofs, protocol.Proof{
			Name:   "processes",
			Status: protocol.ProofProven,
			Detail: fmt.Sprintf("each job a step starts (jobs %s) runs in a container the driver names and removes: when its handle closes at the end of the scenario, the driver sends the container the service's stop signal, waits up to the job's grace, kills it and removes it, and a watcher removes it as soon as the driver ends, however it ends, so no job container outlives the scenario (%s)", strings.Join(started, ", "), processRule),
		})
	}
	return protocol.ProveResult{Proofs: proofs}, nil
}

func (d *Driver) Ready(ctx context.Context) (protocol.ReadyResult, error) {
	if d.conn == nil {
		return protocol.ReadyResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the compose driver has no connection")
	}
	for _, name := range slices.Sorted(maps.Keys(d.services)) {
		if detail := d.services[name].networksMissing(ctx, d.docker, d.conn.project); detail != "" {
			return protocol.ReadyResult{Detail: detail}, nil
		}
	}
	return protocol.ReadyResult{Ready: true, Detail: fmt.Sprintf("the Compose project %s has the networks of services %s", d.conn.project, strings.Join(slices.Sorted(maps.Keys(d.services)), ", "))}, nil
}

func (d *Driver) Close(ctx context.Context, p protocol.CloseParams) error {
	proc := d.procs.take(p.Handle)
	if proc == nil {
		return protocol.Errorf(protocol.CauseInvalidRequest, "no job the driver started has handle %q; name the as of an earlier start step with on (%s)", p.Handle, processRule)
	}
	done := make(chan error, 1)
	go func() { done <- proc.close(proc.j.grace) }()
	t := time.NewTimer(closeBudget)
	defer t.Stop()
	select {
	case err := <-done:
		return err
	case <-t.C:
	}
	return protocol.Errorf(protocol.CauseTimeout, "job %s: closing it didn't finish within %s, the most the driver takes so it answers before Proctor stops it, since Docker was slow to stop or remove its container %s; the driver goes on removing it, and its watcher removes it when the driver ends (%s)", proc.j.Name, duration.Format(closeBudget), proc.name, processRule)
}

func (d *Driver) Shutdown() {
	d.procs.stopAll()
	d.watchMu.Lock()
	defer d.watchMu.Unlock()
	if d.watcher != nil {
		d.watcher.close()
	}
}
