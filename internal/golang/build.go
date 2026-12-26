package golang

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

const (
	harnessFolder = "proctorharness"
	mainTest      = "proctor_compare_test.go"
	entryPoint    = "TestMain"
	programName   = "program"
	filePerm      = 0o600
	folderPerm    = 0o700
)

//go:embed harness/serve.go
var harnessSource string

type program struct {
	path, workDir string
	functions     []string
	failed        error
}

func (r *Reader) build(ctx context.Context, s *source) (*program, error) {
	if s.built == nil && s.buildErr == nil {
		s.built, s.buildErr = r.compile(ctx, s)
	}
	return s.built, s.buildErr
}

func (r *Reader) compile(ctx context.Context, s *source) (*program, error) {
	if s.types.Scope().Lookup(entryPoint) != nil {
		return nil, fmt.Errorf("the package in %s declares %s outside its tests, a name Proctor needs for the program that runs the function", s.shown(), entryPoint)
	}
	folder, err := r.newFolder()
	if err != nil {
		return nil, err
	}
	p := &program{path: filepath.Join(folder, programName), workDir: filepath.Join(folder, "work"), functions: slices.Sorted(maps.Keys(s.translated))}
	goWork := filepath.Join(folder, "go")
	for _, d := range []string{p.workDir, goWork} {
		if err := os.Mkdir(d, folderPerm); err != nil {
			return nil, err
		}
	}
	overlay, err := s.overlay(folder, p.functions)
	if err != nil {
		return nil, err
	}
	if _, err := r.goCommand(ctx, s.listed.Dir, []string{"GOTMPDIR=" + goWork}, "test", "-c", "-vet=off", "-overlay", overlay, "-o", p.path, "."); err != nil {
		return nil, fmt.Errorf("the program that runs the function can't be built: %w", err)
	}
	return p, nil
}

func (s *source) overlay(folder string, functions []string) (string, error) {
	harness, err := s.freeFolder()
	if err != nil {
		return "", err
	}
	replace := map[string]string{}
	for _, name := range slices.Concat(s.listed.TestGoFiles, s.listed.XTestGoFiles) {
		replace[filepath.Join(s.listed.Dir, name)] = ""
	}
	for _, f := range []struct{ place, name, text string }{
		{filepath.Join(s.listed.Dir, mainTest), "main.go", s.mainText(harness, functions)},
		{filepath.Join(s.listed.Dir, harness, "serve.go"), "serve.go", harnessSource},
	} {
		written := filepath.Join(folder, f.name)
		if err := os.WriteFile(written, []byte(f.text), filePerm); err != nil {
			return "", err
		}
		replace[f.place] = written
	}
	text, err := json.Marshal(map[string]any{"Replace": replace})
	if err != nil {
		return "", err
	}
	path := filepath.Join(folder, "overlay.json")
	return path, os.WriteFile(path, text, filePerm)
}

func (s *source) freeFolder() (string, error) {
	for name := harnessFolder; ; name += "x" {
		_, err := os.Lstat(filepath.Join(s.listed.Dir, name))
		if errors.Is(err, fs.ErrNotExist) {
			return name, nil
		}
		if err != nil {
			return "", err
		}
	}
}

func (s *source) mainText(harness string, functions []string) string {
	reflect, testing, serve := s.freeName("reflect_"), s.freeName("testing_"), s.freeName("harness_")
	var b strings.Builder
	fmt.Fprintf(&b, "package %s\n\nimport (\n\t%s \"reflect\"\n\t%s \"testing\"\n\n\t%s %q\n)\n\n", s.types.Name(), reflect, testing, serve, s.listed.ImportPath+"/"+harness)
	fmt.Fprintf(&b, "func %s(*%s.M) {\n\t%s.Serve(\n", entryPoint, testing, serve)
	for _, name := range functions {
		f := s.translated[name]
		fmt.Fprintf(&b, "\t\t%s.Function{Call: %s.ValueOf(%s), In: %q, Out: %q},\n", serve, reflect, f.goName, written(f.in), written(f.out))
	}
	b.WriteString("\t)\n}\n")
	return b.String()
}

func written(paths [][]int) string {
	places := make([]string, len(paths))
	for i, path := range paths {
		steps := make([]string, len(path))
		for k, step := range path {
			steps[k] = strconv.Itoa(step)
		}
		places[i] = strings.Join(steps, ".")
	}
	return strings.Join(places, " ")
}

func (s *source) freeName(name string) string {
	for s.types.Scope().Lookup(name) != nil {
		name += "_"
	}
	return name
}
