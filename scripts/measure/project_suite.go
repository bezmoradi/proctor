package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
)

const (
	suiteScenarios = 600
	suitePerFile   = 25
	suiteReads     = 5
	suiteProofs    = 4
	suiteBase      = "base"
)

func write(dir string, files map[string]string) error {
	for name, text := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if strings.HasSuffix(name, ".sh") {
			mode = 0o755
		}
		if err := os.WriteFile(path, []byte(text), mode); err != nil {
			return err
		}
	}
	return nil
}

func newRepository(ctx context.Context, dir string, files map[string]string) error {
	if err := write(dir, files); err != nil {
		return err
	}
	if _, err := output(ctx, dir, "git", "init", "--quiet"); err != nil {
		return err
	}
	return commitAll(ctx, dir, "base")
}

func generatedSuite(ctx context.Context, dir string) error {
	if err := newRepository(ctx, dir, suiteFiles("ok")); err != nil {
		return err
	}
	if _, err := output(ctx, dir, "git", "tag", suiteBase); err != nil {
		return err
	}
	if err := write(dir, suiteFiles("fine")); err != nil {
		return err
	}
	return commitAll(ctx, dir, "head")
}

func suiteFiles(answer string) map[string]string {
	var manifest, proofs, code strings.Builder
	files := map[string]string{
		"go.mod":              "module example.invalid/measured\n\ngo 1.24\n",
		"proctor/env/up.sh":   "#!/bin/sh\nset -eu\nprintf 'environment: local\\ndrivers:\\n  cli: {}\\n' >\"$PROCTOR_INSTANCE_DIR/binding.yaml\"\n",
		"proctor/env/down.sh": "#!/bin/sh\nexit 0\n",
		"proctor/proctor.yaml": `project: measured
manifest: manifest.yaml
drivers:
  cli:
    official: cli
    policy:
      commands:
        say: { program: echo, args: [` + answer + `], kind: observe }
environment:
  up: env/up.sh
  down: env/down.sh
  instances: { max: 4 }
`,
	}
	manifest.WriteString("specifications:\n")
	for first := 0; first < suiteScenarios; first += suitePerFile {
		name := fmt.Sprintf("specs/part-%04d.yaml", first)
		fmt.Fprintf(&manifest, "  - { id: part-%04d, path: %s }\n", first, name)
		var specification strings.Builder
		specification.WriteString("scenarios:\n")
		for n := first; n < first+suitePerFile; n++ {
			fmt.Fprintf(&specification, "  - id: S-%04d\n    name: command %d answers\n    steps:\n", n, n)
			for read := range suiteReads {
				fmt.Fprintf(&specification, "      - { id: say-%d, do: cli.run, with: { command: say }, expect: { equal: { $.exit_code: 0, $.stdout_text: \"%s\\n\" } } }\n", read, answer)
			}
		}
		files["proctor/"+name] = specification.String()
	}
	manifest.WriteString("proofs:\n  - { id: rules, path: proofs/rules.yaml }\n")
	proofs.WriteString("proofs:\n")
	code.WriteString("package calc\n")
	for n := range suiteProofs {
		fmt.Fprintf(&proofs, "  - { id: P-%02d, name: charge %d stays under its limit, function: calc.Charge%d, requires: [\"spent >= 0\", \"limit >= spent\", \"limit <= 1000000\", \"amount <= 1000000\"], ensures: [\"result <= limit\", \"result >= spent\"] }\n", n, n, n)
		fmt.Fprintf(&code, "\nfunc Charge%d(spent, limit, amount int64) int64 {\n\tif amount <= 0 || amount > limit-spent {\n\t\treturn spent\n\t}\n\tif amount%%%d == 0 && spent > %d {\n\t\treturn spent + amount/2\n\t}\n\treturn spent + amount\n}\n", n, n+2, n*7)
	}
	files["proctor/manifest.yaml"] = manifest.String()
	files["proctor/proofs/rules.yaml"] = proofs.String()
	files["calc/calc.go"] = code.String()
	return files
}

const (
	unitScenarios = 100
	holdScenario  = "S-HOLD"
	hold          = `#!/bin/sh
set -eu
touch "$1/held"
while [ -e "$1/held" ]; do sleep 0.05; done
echo looked at
`
	simUp = `#!/bin/sh
set -eu
cd "$(dirname "$0")/../environments"
proctor-sim http --file sim.yaml --addr 127.0.0.1:PORT </dev/null >"$PROCTOR_INSTANCE_DIR/sim.log" 2>&1 &
echo $! >"$PROCTOR_INSTANCE_DIR/sim.pid"
curl -fsS --noproxy '*' --retry 30 --retry-connrefused --retry-delay 1 -o /dev/null http://127.0.0.1:PORT/state || {
	cat "$PROCTOR_INSTANCE_DIR/sim.log" >&2
	exit 1
}
printf 'environment: local\ndrivers:\n  cli: {}\n  sim: { base_url: "http://127.0.0.1:PORT", user_agent: measured/1 }\n' >"$PROCTOR_INSTANCE_DIR/binding.yaml"
`
	simDown = `#!/bin/sh
set -eu
[ -f "$PROCTOR_INSTANCE_DIR/sim.pid" ] || exit 0
pid=$(cat "$PROCTOR_INSTANCE_DIR/sim.pid")
kill "$pid"
while kill -0 "$pid" 2>/dev/null; do sleep 0.1; done
`
)

func unitName(unit int) string { return fmt.Sprintf("unit-%d", unit) }

var (
	keptInReport = []string{
		"proctor/internal/commands.selectScenarios",
		"proctor/internal/runner.(*session).describe", "proctor/internal/runner.(*session).validateStep",
		"proctor/internal/runner.(*Runner).Run", "proctor/internal/runner.(*Runner).scenario.func1", "proctor/internal/runner.(*Runner).once",
		"proctor/internal/runner.(*Runner).record", "proctor/internal/runner.(*Outcome).add", "proctor/internal/runner.normalizeJSON",
		"proctor/internal/expr.Vars.Value", "github.com/bezmoradi/proctor/protocol/refs.Resolve", "github.com/bezmoradi/proctor/protocol/refs.Scan",
		"github.com/bezmoradi/proctor/protocol.decodeStrict",
	}
	keptInJournal = []string{
		"proctor/simulators/http.(*Routes).entry", "proctor/simulators/http.(*Journal).add",
		"net/textproto.readMIMEHeader", "net/textproto.(*Reader).ReadLine",
	}
)

func growingSuite(ctx context.Context, dir, holdDir string) error {
	if err := os.Mkdir(holdDir, 0o750); err != nil {
		return err
	}
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	_, port, err := net.SplitHostPort(free.Addr().String())
	if err := errors.Join(err, free.Close()); err != nil {
		return err
	}
	files := map[string]string{
		"proctor/env/up.sh":             strings.ReplaceAll(simUp, "PORT", port),
		"proctor/checks/hold.sh":        hold,
		"proctor/env/down.sh":           simDown,
		"proctor/environments/sim.yaml": "version: 1\nroutes:\n  - id: state\n    match: { method: GET, path: /state }\n    respond: { json: { state: ok } }\n",
		"proctor/proctor.yaml": `project: growing
manifest: manifest.yaml
drivers:
  cli:
    official: cli
    policy:
      commands:
        say: { program: echo, args: [ok], kind: observe }
        hold: { program: sh, args: [proctor/checks/hold.sh, "` + holdDir + `"], kind: observe, timeout: 1m }
  sim: { official: http, policy: { sim_target: true } }
identities:
  anonymous: { type: none }
environment: { up: env/up.sh, down: env/down.sh }
`,
		"proctor/specs/hold.yaml": `scenarios:
  - id: ` + holdScenario + `
    name: everything stays as it is while it is looked at
    steps:
      - { id: hold, do: cli.run, with: { command: hold }, expect: { equal: { $.exit_code: 0, $.stdout_text: "looked at\n" } } }
`,
	}
	var manifest strings.Builder
	manifest.WriteString("specifications:\n")
	for unit := range manyUnits {
		var specification strings.Builder
		specification.WriteString("scenarios:\n")
		for n := unit * unitScenarios; n < (unit+1)*unitScenarios; n++ {
			fmt.Fprintf(&specification, `  - id: S-%04d
    name: command and simulator %d answer
    steps:
      - { id: say, do: cli.run, with: { command: say }, expect: { equal: { $.exit_code: 0, $.stdout_text: "ok\n" } } }
      - { id: ask, do: sim.request, identity: anonymous, with: { method: GET, path: /state }, expect: { equal: { $.status: 200, $.body.state: ok } } }
`, n, n)
		}
		files["proctor/specs/"+unitName(unit)+".yaml"] = specification.String()
		fmt.Fprintf(&manifest, "  - { id: %[1]s, path: specs/%[1]s.yaml }\n", unitName(unit))
	}
	manifest.WriteString("  - { id: hold, path: specs/hold.yaml }\n")
	files["proctor/manifest.yaml"] = manifest.String()
	return newRepository(ctx, dir, files)
}
