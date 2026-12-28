package main

import (
	"context"
	"fmt"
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

func commitAll(ctx context.Context, dir, message string) error {
	for _, args := range [][]string{
		{"add", "--all"},
		{"-c", "user.name=measure", "-c", "user.email=measure@example.invalid", "-c", "commit.gpgsign=false", "commit", "--quiet", "--message", message},
	} {
		if _, err := output(ctx, dir, "git", args...); err != nil {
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

func suiteFolder(ctx context.Context, given, tmp string) (string, error) {
	if given != "" {
		return filepath.Abs(given)
	}
	dir := filepath.Join(tmp, "suite")
	return dir, generatedSuite(ctx, dir)
}
