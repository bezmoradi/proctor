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
	"strings"

	"proctor/internal/proof"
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
	failed        map[string]error
}

func (r *Reader) build(ctx context.Context, s *source) (*program, error) {
	if s.built != nil || s.buildErr != nil {
		return s.built, s.buildErr
	}
	p, err := r.compile(ctx, s)
	if lasting(ctx, err) {
		s.built, s.buildErr = p, err
	}
	return p, err
}

func (r *Reader) compile(ctx context.Context, s *source) (*program, error) {
	if s.types.Scope().Lookup(entryPoint) != nil {
		return nil, fmt.Errorf("the package in %s declares %s outside its tests, a name Proctor needs for the program that runs the function", s.shown(), entryPoint)
	}
	folder, err := r.newFolder()
	if err != nil {
		return nil, err
	}
	p := &program{path: filepath.Join(folder, programName), workDir: filepath.Join(folder, "work"), failed: map[string]error{}, functions: slices.Sorted(maps.Keys(s.translated))}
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
	mark := s.unusedMark()
	files := s.copies(functions, mark)
	files[filepath.Join(s.listed.Dir, mainTest)] = s.mainText(harness, functions, mark)
	files[filepath.Join(s.listed.Dir, harness, "serve.go")] = harnessSource
	for i, at := range slices.Sorted(maps.Keys(files)) {
		written := filepath.Join(folder, fmt.Sprintf("file%d.go", i))
		if err := os.WriteFile(written, []byte(files[at]), filePerm); err != nil {
			return "", err
		}
		replace[at] = written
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

func (s *source) mainText(harness string, functions []string, mark string) string {
	reflect, testing, serve := s.freeName("reflect_"), s.freeName("testing_"), s.freeName("harness_")
	var b strings.Builder
	fmt.Fprintf(&b, "package %s\n\nimport (\n\t%s \"reflect\"\n\t%s \"testing\"\n\n\t%s %q\n)\n\n", s.types.Name(), reflect, testing, serve, s.listed.ImportPath+"/"+harness)
	fmt.Fprintf(&b, "var %sTurn = %s.Turn\n\n%s\n", mark, serve, watchFunctions(mark, serve))
	fmt.Fprintf(&b, "func %s(*%s.M) {\n\t%s.Serve(%s.Most{Turns: %d, Watched: %d},\n", entryPoint, testing, serve, serve, proof.MostTurns, proof.MostWatched)
	for i, name := range functions {
		f := s.translated[name]
		fmt.Fprintf(&b, "\t\t%s.Function{Call: %s.ValueOf(%s), In: %q, Out: %q, Lists: %q, Cells: %q", serve, reflect, goName(f.decl, f.decl.Name.Name), written(f.in), written(f.out), written(f.lists), written(f.cells))
		if f.copied() {
			fmt.Fprintf(&b, ", Copy: %s.ValueOf(%s), Loops: []%s.Loop{", reflect, goName(f.decl, copyPrefix(mark, i)+f.decl.Name.Name), serve)
			for _, l := range f.loops {
				fmt.Fprintf(&b, "{Number: %d, Variables: %q, Lists: %q}, ", l.Number, written(l.variables), written(l.lists))
			}
			b.WriteString("}")
		}
		b.WriteString("},\n")
	}
	b.WriteString("\t)\n}\n")
	return b.String()
}

func (s *source) freeName(name string) string {
	for s.types.Scope().Lookup(name) != nil {
		name += "_"
	}
	return name
}
