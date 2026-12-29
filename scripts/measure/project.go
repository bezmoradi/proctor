package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

var project = details{
	programs: []string{"cmd/proctor", "cmd/proctor-*", "drivers/*/cmd/*", "simulators/cmd/*"},
	start:    buildProctor,
	work:     proctorCommand,
	race: slices.Concat(
		[]string{"SELF-019", "SELF-029", "RPR-009", "DSC-035", "RPR-014", "RPR-017", "RPR-019"},
		[]string{"RST-018", "RST-021", "RST-022", "RST-023", "RPR-012", "RPC-010", "REV-004", "RPR-015", "RPR-016", "RPR-023", "RPR-024", "RPR-025", "RPD-009"},
		[]string{"DRV-014", "DRV-032", "RPD-004", "RPD-007", "RPD-016"},
		[]string{"CHK-001", "CHK-004", "DIF-001"},
		[]string{"PRV-014", "PRV-050", "PRV-079", "PRV-089"},
	),
	longer: longerRun,
	keeps:  map[string][]string{"proctor": keptInReport, "proctor-sim": keptInJournal},
	comeAndGo: slices.Concat(
		[]string{"proctor-spy", "proctor-sandbox", "proctor-driver-golang"},
		[]string{"proctor-driver-browser", "proctor-driver-compose", "proctor-driver-desktop", "proctor-driver-docker", "proctor-driver-fake", "proctor-driver-fs"},
		[]string{"proctor-driver-grpc", "proctor-driver-lambda", "proctor-driver-mcp", "proctor-driver-otel", "proctor-driver-totp", "proctor-driver-ws"},
		[]string{"proctor-driver-cassandra", "proctor-driver-dynamodb", "proctor-driver-mongodb", "proctor-driver-mysql", "proctor-driver-postgres", "proctor-driver-redis", "proctor-driver-sqlite"},
		[]string{"proctor-driver-kafka", "proctor-driver-rabbitmq", "proctor-driver-sqs"},
	),
	withoutRace: []string{"proctor-sandbox", "proctor-spy", "proctor-driver-golang"},
	broken:      &proctorInputs,
	recorded:    "proctor",
}

func build(ctx context.Context, dir, flags string, args ...string) error {
	_, err := output(ctx, dir, "sh", append([]string{"-c", `GOFLAGS="${GOFLAGS:-} $0" exec scripts/build.sh "$@"`, flags}, args...)...)
	return err
}

func placeSolver(ctx context.Context, dir, bin string) error {
	_, err := output(ctx, dir, "sh", "scripts/place-z3.sh", bin)
	return err
}

func buildProctor(ctx context.Context, c *copied) error {
	switch c.tool {
	case raceTool:
		if err := build(ctx, c.source, "", "--race", c.bin); err != nil {
			return err
		}
		return placeSolver(ctx, c.source, c.bin)
	case coverTool:
		return buildForCoverage(ctx, c)
	}
	if err := build(ctx, c.source, c.flags, c.bin); err != nil {
		return err
	}
	if c.tool == leakTool {
		return growingSuite(ctx, ownSuiteFolder(c), holdFolder(c))
	}
	return generatedSuite(ctx, ownSuiteFolder(c))
}

func longerRun(ctx context.Context, c *copied, units int, look func() error) (ended, error) {
	var only []string
	for unit := range units {
		only = append(only, unitName(unit))
	}
	only = append(only, holdScenario)
	type result struct {
		e   ended
		err error
	}
	over := make(chan result, 1)
	go func() {
		e, err := proctorCommand(ctx, c, []string{"run", "--no-progress", "--instances", "1", "--report", c.said + ".json", "--only", strings.Join(only, ",")})
		over <- result{e, err}
	}()
	held := filepath.Join(holdFolder(c), "held")
	for !exists(held) {
		select {
		case early := <-over:
			return early.e, early.err
		case <-time.After(betweenLooks):
		}
	}
	err := errors.Join(look(), os.Remove(held))
	last := <-over
	return last.e, errors.Join(err, last.err)
}

func buildForCoverage(ctx context.Context, c *copied) error {
	if c.built {
		return nil
	}
	root, err := repository(ctx)
	if err != nil {
		return err
	}
	plain := plainBuild(c)
	if err := build(ctx, root, "", plain); err != nil {
		return err
	}
	if err := placeSolver(ctx, root, plain); err != nil {
		return err
	}
	if err := build(ctx, c.source, c.flags, c.bin); err != nil {
		return err
	}
	return copyProgram(filepath.Join(plain, solverName), filepath.Join(c.bin, solverName))
}

func ownSuiteFolder(c *copied) string { return c.bin + "-suite" }

func holdFolder(c *copied) string { return c.bin + "-hold" }

func plainBuild(c *copied) string { return c.bin + "-plain" }

func proctorCommand(ctx context.Context, c *copied, args []string) (ended, error) {
	root, err := repository(ctx)
	if err != nil {
		return ended{}, err
	}
	proctor, folder, selfCheck := filepath.Join(c.bin, "proctor"), root, []string{"run", "--no-progress", "--report", c.said + ".json"}
	found := false
	switch c.tool {
	case raceTool:
		args = slices.Concat(selfCheck, []string{"--instances", "2"}, args)
	case coverTool:
		proctor, args = filepath.Join(plainBuild(c), "proctor"), append(selfCheck, args...)
	default:
		folder, found = ownSuiteFolder(c), len(args) > 0 && slices.Contains([]string{"prove", "mutate", "discover"}, args[0])
	}
	p := program{args: append([]string{proctor}, args...), dir: folder, env: programsFirst(c.bin), out: c.said + ".out", err: c.said + ".err", patient: true}
	e, err := p.run(ctx)
	e.found = found && e.code == 1
	return e, err
}

func programsFirst(bin string) []string {
	return []string{"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"), "PROCTOR_NO_UPDATE_CHECK=1"}
}
