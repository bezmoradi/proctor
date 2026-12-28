package main

import (
	"context"
	"os"
	"path/filepath"
)

var project = details{
	programs: []string{"cmd/*", "drivers/*/cmd/*", "simulators/cmd/*"},
	start:    buildProctor,
	work:     proctorCommand,
	stop:     nothingToStop,
	broken:   &proctorInputs,
	recorded: "proctor",
}

func buildCopy(ctx context.Context, dir, bin, flags string) error {
	_, err := output(ctx, dir, "sh", "-c", `GOFLAGS="${GOFLAGS:-} $2" exec scripts/build.sh "$1"`, "build", bin, flags)
	return err
}

func buildProctor(ctx context.Context, c *copied) error {
	if c.tool != coverTool {
		if err := buildCopy(ctx, c.source, c.bin, c.flags); err != nil {
			return err
		}
		c.suite = c.bin + "-suite"
		return generatedSuite(ctx, c.suite)
	}
	root, err := repository(ctx)
	if err != nil {
		return err
	}
	c.suite = root
	if c.built {
		return nil
	}
	plain := plainBuild(c)
	if err := buildCopy(ctx, root, plain, ""); err != nil {
		return err
	}
	if _, err := output(ctx, root, "sh", "scripts/place-z3.sh", plain); err != nil {
		return err
	}
	if err := buildCopy(ctx, c.source, c.bin, c.flags); err != nil {
		return err
	}
	return copyProgram(filepath.Join(plain, solverName), filepath.Join(c.bin, solverName))
}

func plainBuild(c *copied) string { return c.bin + "-plain" }

func proctorCommand(ctx context.Context, c *copied, args []string) (ended, error) {
	command := append([]string{filepath.Join(c.bin, "proctor")}, args...)
	if c.tool == coverTool {
		command = append([]string{filepath.Join(plainBuild(c), "proctor"), "run", "--no-progress", "--report", c.said + ".json"}, args...)
	}
	p := program{args: command, dir: c.suite, env: programsFirst(c.bin), out: c.said + ".out", err: c.said + ".err"}
	return p.run(ctx)
}

func nothingToStop(context.Context, *copied) error { return nil }

func programsFirst(bin string) []string {
	return []string{"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"), "PROCTOR_NO_UPDATE_CHECK=1"}
}
