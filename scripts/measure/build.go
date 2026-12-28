package main

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

//go:embed measured/main.go
var measuredMain string

//go:embed covered/covered.go
var coveredFile string

func output(ctx context.Context, dir, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s %s: %w\n%s%s", name, strings.Join(args, " "), err, out, stderr.String())
	}
	return strings.TrimSpace(string(out)), nil
}

func repository(ctx context.Context) (string, error) {
	return output(ctx, ".", "git", "rev-parse", "--show-toplevel")
}

func temporary() (string, func(), error) {
	dir, err := os.MkdirTemp("", "measure-")
	if err != nil {
		return "", nil, err
	}
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		return "", nil, err
	}
	return dir, func() {
		if err := os.RemoveAll(dir); err != nil {
			fmt.Fprintf(os.Stderr, "measure: %v\n", err)
		}
	}, nil
}

func copyOf(ctx context.Context, commit, dir string) error {
	root, err := repository(ctx)
	if err != nil {
		return err
	}
	id, err := output(ctx, root, "git", "rev-parse", "--verify", "--end-of-options", commit+"^{commit}")
	if err != nil {
		return err
	}
	if _, err := output(ctx, root, "git", "clone", "--quiet", "--shared", "--no-checkout", root, dir); err != nil {
		return err
	}
	_, err = output(ctx, dir, "git", "checkout", "--quiet", "--detach", id)
	return err
}

func buildCopy(ctx context.Context, dir, bin, flags string) error {
	fmt.Fprintf(os.Stderr, "building into %s\n", bin)
	_, err := output(ctx, dir, "sh", "-c", `GOFLAGS="${GOFLAGS:-} $2" exec scripts/build.sh "$1"`, "build", bin, flags)
	return err
}

func measuredBuild(ctx context.Context, commit, dir string) (bin string, err error) {
	source, bin := filepath.Join(dir, "src"), filepath.Join(dir, "bin")
	if err := copyOf(ctx, commit, source); err != nil {
		return "", err
	}
	if err := write(source, map[string]string{"cmd/proctor/main.go": measuredMain}); err != nil {
		return "", err
	}
	if err := commitAll(ctx, source, "measured"); err != nil {
		return "", err
	}
	return bin, buildCopy(ctx, source, bin, "")
}

func coveredBuild(ctx context.Context, dir, bin, data string) error {
	if err := copyOf(ctx, "HEAD", dir); err != nil {
		return err
	}
	text := strings.Replace(coveredFile, "package covered", "package main", 1)
	text = strings.Replace(text, `"COVERAGE-FOLDER"`, strconv.Quote(data), 1)
	mains, err := output(ctx, dir, "git", "ls-files", "cmd/*/main.go", "*/cmd/*/main.go", ":!examples", ":!proctor")
	if err != nil {
		return err
	}
	files := map[string]string{}
	for main := range strings.Lines(mains) {
		files[filepath.Join(filepath.Dir(strings.TrimSpace(main)), "aa_covered.go")] = text
	}
	if err := write(dir, files); err != nil {
		return err
	}
	if err := commitAll(ctx, dir, "covered"); err != nil {
		return err
	}
	return buildCopy(ctx, dir, bin, "-cover -covermode=atomic -coverpkg=proctor/...,github.com/bezmoradi/proctor/...")
}

func changedSince(ctx context.Context) error {
	root, err := repository(ctx)
	if err != nil {
		return err
	}
	changed, err := output(ctx, root, "git", "status", "--porcelain")
	if err == nil && changed != "" {
		err = errors.New("the checkout has uncommitted changes, and this tool builds commits, so its result names what it tested; commit them first")
	}
	return err
}

func programsFirst(bin string) []string {
	return []string{"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"), "PROCTOR_NO_UPDATE_CHECK=1"}
}
