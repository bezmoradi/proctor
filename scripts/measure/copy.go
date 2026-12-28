package main

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	agentFile    = "aa_measure.go"
	originalMain = "measureOriginalMain"
	reportsTo    = "MEASURE_DIR"
	buildEnd     = 30 * time.Second
)

//go:embed agent/agent.go
var agentSource string

type copied struct {
	tool     string
	flags    string
	source   string
	data     string
	bin      string
	said     string
	built    bool
	begun    bool
	up       bool
	instance string
	programs []string
	number   int
	gone     map[string]int
}

func output(ctx context.Context, dir, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		signalGroup(cmd.Process.Pid, syscall.SIGTERM)
		return nil
	}
	cmd.WaitDelay = buildEnd
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s %s: %w\n%s%s", name, strings.Join(args, " "), err, out, stderr.String())
	}
	return strings.TrimSpace(string(out)), nil
}

func absolute(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("-keep %s: give an absolute path, since go run -C changed the folder it would count from", path)
	}
	return filepath.Clean(path), nil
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

func copyOf(ctx context.Context, commit, dir string) error {
	root, err := repository(ctx)
	if err != nil {
		return err
	}
	id, err := idOf(ctx, commit)
	if err != nil {
		return err
	}
	if _, err := output(ctx, root, "git", "clone", "--quiet", "--shared", "--no-checkout", root, dir); err != nil {
		return err
	}
	_, err = output(ctx, dir, "git", "checkout", "--quiet", "--detach", id)
	return err
}

func idOf(ctx context.Context, commit string) (string, error) {
	return output(ctx, ".", "git", "rev-parse", "--verify", "--end-of-options", commit+"^{commit}")
}

func newCopy(ctx context.Context, tool, commit, scenarios, folder, data string, programs []string) (*copied, error) {
	c := &copied{
		tool: tool, source: filepath.Join(folder, "src"), data: data, bin: filepath.Join(folder, "bin"),
		said: filepath.Join(folder, "said"), gone: map[string]int{},
	}
	if err := copyOf(ctx, commit, c.source); err != nil {
		return nil, err
	}
	if err := c.useScenarios(ctx, commit, scenarios); err != nil {
		return nil, err
	}
	return c, c.addAgent(ctx, programs)
}

func (c *copied) useScenarios(ctx context.Context, commit, from string) error {
	if project.config == "" || commit == from {
		return nil
	}
	id, err := idOf(ctx, from)
	if err != nil {
		return err
	}
	const suites = "proctor"
	folder := filepath.Dir(project.config)
	for filepath.Base(folder) != suites {
		if folder == filepath.Dir(folder) {
			return fmt.Errorf("config in project.go is %s, which is in no folder called %s, so the other commit can't be given the same scenarios; move the suite into one", project.config, suites)
		}
		folder = filepath.Dir(folder)
	}
	_, err = output(ctx, c.source, "git", "checkout", "--quiet", "--no-overlay", id, "--", folder)
	return err
}

func (c *copied) addAgent(ctx context.Context, programs []string) error {
	if err := os.MkdirAll(c.data, 0o755); err != nil {
		return err
	}
	for _, pattern := range programs {
		folders, err := filepath.Glob(filepath.Join(c.source, pattern))
		if err != nil {
			return err
		}
		for _, folder := range folders {
			if err := c.addAgentTo(folder); err != nil {
				return err
			}
		}
	}
	if len(c.programs) == 0 {
		return fmt.Errorf("no folder holds a program to measure: %s", strings.Join(programs, ", "))
	}
	if err := errors.Join(c.passOverEarlier(), c.nextAsk(idle)); err != nil {
		return err
	}
	return commitAll(ctx, c.source, "measured")
}

func (c *copied) addAgentTo(folder string) error {
	name := filepath.Base(folder)
	if c.tool == raceTool && slices.Contains(project.withoutRace, name) {
		return nil
	}
	files, err := filepath.Glob(filepath.Join(folder, "*.go"))
	if err != nil {
		return err
	}
	isProgram := false
	for _, path := range files {
		text, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		changed, holdsMain, err := throughAgent(path, text)
		if err != nil {
			return err
		}
		isProgram = isProgram || holdsMain
		if err := os.WriteFile(path, changed, 0o644); err != nil {
			return err
		}
	}
	if !isProgram {
		return nil
	}
	if slices.Contains(c.programs, name) {
		return fmt.Errorf("two of the programs to measure are called %s, so their results would mix", name)
	}
	c.programs = append(c.programs, name)
	for _, needed := range []string{"exits", "snapshots", ""} {
		if err := openFolder(filepath.Join(c.data, name, needed)); err != nil {
			return err
		}
	}
	text := strings.Replace(agentSource, `"MEASURE-FOLDER"`, strconv.Quote(c.data), 1)
	text = strings.Replace(text, `"MEASURE-PROGRAM"`, strconv.Quote(name), 1)
	return os.WriteFile(filepath.Join(folder, agentFile), []byte(text), 0o644)
}

func openFolder(path string) error {
	if err := os.MkdirAll(path, 0o755); err != nil {
		return err
	}
	return os.Chmod(path, 0o777)
}

func throughAgent(path string, text []byte) (changed []byte, holdsMain bool, err error) {
	files := token.NewFileSet()
	file, err := parser.ParseFile(files, path, text, parser.SkipObjectResolution)
	if err != nil {
		return nil, false, err
	}
	if file.Name.Name != "main" {
		return text, false, nil
	}
	through := map[string]string{}
	for _, imported := range file.Imports {
		packageName, exits := strings.Trim(imported.Path.Value, `"`), []string{"Fatal", "Fatalf", "Fatalln"}
		if packageName == "os" {
			exits = []string{"Exit"}
		} else if packageName != "log" {
			continue
		}
		local := packageName
		if imported.Name != nil {
			local = imported.Name.Name
		}
		for _, name := range exits {
			through[local+"."+name] = "measure" + name
		}
	}
	type edit struct {
		from, to int
		text     string
	}
	var edits []edit
	replace := func(n ast.Node, with string) {
		whole := files.File(n.Pos())
		edits = append(edits, edit{whole.Offset(n.Pos()), whole.Offset(n.End()), with})
	}
	still := map[string]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncDecl:
			if n.Recv == nil && n.Name.Name == "main" {
				holdsMain = true
				replace(n.Name, originalMain)
			}
		case *ast.SelectorExpr:
			if of, ok := n.X.(*ast.Ident); ok && through[of.Name+"."+n.Sel.Name] != "" {
				replace(n, through[of.Name+"."+n.Sel.Name])
				still[of.Name+"."+n.Sel.Name] = true
			}
		}
		return true
	})
	at := 0
	for _, e := range edits {
		changed = append(append(changed, text[at:e.from]...), e.text...)
		at = e.to
	}
	changed = append(changed, text[at:]...)
	for _, name := range slices.Sorted(maps.Keys(still)) {
		changed = append(changed, "\nvar _ = "+name+"\n"...)
	}
	return changed, holdsMain, nil
}
