package commands

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"

	"github.com/bezmoradi/proctor/protocol/plural"
	"github.com/bezmoradi/proctor/protocol/urlport"
	"proctor/internal/integrity"
	"proctor/internal/model"
)

const (
	initFolder    = "proctor"
	initBaseURL   = "http://127.0.0.1:8080"
	initReadyPath = "/readyz"
	initSpec      = initFolder + "/specs/health.yaml"
	initUp        = initFolder + "/env/up.sh"
	initDown      = initFolder + "/env/down.sh"
)

type initOptions struct {
	project, baseURL, readyPath string
	projectSet                  bool
}

type initFile struct {
	path string
	data string
	exec bool
}

func newInitCmd(stdout, stderr io.Writer) *cobra.Command {
	var o initOptions
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Write a starting proctor/ folder in the current folder",
		Long: `Writes a starting proctor/ folder in the current folder: proctor.yaml, the manifest, one
specification and the environment scripts up.sh and down.sh.`,
		Example: `  proctor init
  proctor init --project shop-api --base-url http://127.0.0.1:3000 --ready-path /healthz`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			o.projectSet = cmd.Flags().Changed("project")
			return exitWith(initRun(o, stdout, stderr))
		},
	}
	f := cmd.Flags()
	f.StringVar(&o.project, "project", "", "the project name in proctor.yaml (default: the current folder's name, kept to letters, digits, ., _ and -)")
	f.StringVar(&o.baseURL, "base-url", initBaseURL, "where the application runs, written to the binding up.sh writes")
	f.StringVar(&o.readyPath, "ready-path", initReadyPath, "the application's health path: the ready_path of the binding up.sh writes and the path the starting scenario reads")
	return cmd
}

func initRun(o initOptions, stdout, stderr io.Writer) int {
	refuse := func(code int, msg string) int {
		fmt.Fprintln(stderr, "proctor init: "+safe(msg))
		return code
	}
	if o.projectSet && !safeSegment.MatchString(o.project) {
		return refuse(exitInvalid, fmt.Sprintf("--project %q must start with a letter or digit and hold only letters, digits, ., _ and -, at most 128 characters", o.project))
	}
	if err := checkInitBaseURL(o.baseURL); err != nil {
		return refuse(exitInvalid, err.Error())
	}
	if err := checkInitReadyPath(o.readyPath); err != nil {
		return refuse(exitInvalid, err.Error())
	}
	cwd, err := os.Getwd()
	if err != nil {
		return refuse(exitError, err.Error())
	}
	real, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return refuse(exitError, err.Error())
	}
	inGit, outer := gitRootOf(real)
	if outer != "" {
		at := outer
		if rel, err := filepath.Rel(real, outer); err == nil {
			at = rel
		}
		return refuse(exitInvalid, fmt.Sprintf("this folder is inside the Git repository whose top level is %s, and proctor init writes proctor/ only at a repository's top level; run proctor init there", at))
	}
	if !o.projectSet {
		o.project = projectSegment(filepath.Base(real))
	}
	files, requiresNote := withRequires(initFiles(o))
	fresh, err := initPlan(files)
	if err != nil {
		return refuse(exitInvalid, err.Error())
	}
	if fresh {
		err = writeInitFresh(files, stderr)
	} else {
		err = writeInitInto(files, stderr)
	}
	if err != nil {
		return refuse(exitError, "nothing was written: "+err.Error())
	}
	fmt.Fprintln(stdout, "Wrote:")
	for _, f := range files {
		fmt.Fprintln(stdout, "  "+f.path)
	}
	if len(requiresNote) > 0 {
		fmt.Fprintln(stdout, "\n"+strings.Join(requiresNote, "\n"))
	}
	fmt.Fprintln(stdout, "\nNext:")
	steps := []string{
		"Edit " + initSpec + ": its scenario claims GET " + safe(o.readyPath) + " answers 200 with the JSON body {\"status\": \"ok\"}; change that to what the application's health endpoint answers. Then say what else the application must do, and list each new specification in " + initFolder + "/manifest.yaml.",
		"Start the application at " + safe(o.baseURL) + ", where the binding " + initUp + " writes says it runs; a run waits until GET " + safe(o.readyPath) + " answers 2xx. Or make " + initUp + " start it and " + initDown + " stop it, so each proctor run starts and stops it.",
		"proctor validate",
	}
	if !inGit {
		steps = append(steps, "git init: proctor run reads the specifications from Git, so it needs a repository.")
	}
	steps = append(steps, "proctor run")
	for i, s := range steps {
		fmt.Fprintf(stdout, "  %d. %s\n", i+1, s)
	}
	fmt.Fprintln(stdout, "\nFor CI, see "+ciGuide()+".")
	fmt.Fprintln(stdout, "For coding agents, paste the instructions in "+agentsGuide()+" into AGENTS.md or CLAUDE.md.")
	return exitOK
}

func agentsGuide() string {
	if UpdateRepo == "" {
		return "docs/guides/agents.md in Proctor's repository"
	}
	return "https://github.com/" + UpdateRepo + "/blob/" + docsRef() + "/docs/guides/agents.md#instructions-for-agentsmd-and-claudemd"
}

func ciGuide() string {
	if UpdateRepo == "" {
		return "examples/github/README.md in Proctor's repository"
	}
	return "https://github.com/" + UpdateRepo + "/blob/" + docsRef() + "/examples/github/README.md"
}

func docsRef() string {
	if b := integrity.RunningSeries(); b.Known && !b.Development {
		return "v" + Version
	}
	return "main"
}

func checkInitBaseURL(s string) error {
	if !printable(s) {
		return errors.New("--base-url holds a control, line-break or invisible character")
	}
	if !strings.HasPrefix(s, "http://") && !strings.HasPrefix(s, "https://") {
		return errors.New("--base-url must start with http:// or https://, such as " + initBaseURL)
	}
	u, err := url.Parse(s)
	var ue *url.Error
	switch {
	case errors.As(err, &ue):
		return fmt.Errorf("--base-url isn't a URL: %v", ue.Err)
	case err != nil:
		return errors.New("--base-url isn't a URL")
	case u.Host == "":
		return errors.New("--base-url has no host")
	case urlport.Check(u) != nil:
		return fmt.Errorf("--base-url has an invalid %v", urlport.Check(u))
	case u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery:
		return errors.New("--base-url can't contain credentials, a query or a fragment")
	}
	return nil
}

func checkInitReadyPath(p string) error {
	bad := func(why string) error { return fmt.Errorf("--ready-path %q %s", p, why) }
	switch {
	case !printable(p):
		return bad("holds a control, line-break or invisible character")
	case !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//"):
		return bad("must be a path starting with a single /, such as " + initReadyPath)
	case strings.ContainsAny(p, "?#\\ "):
		return bad("can't hold ?, #, \\ or a space; give the path alone")
	case strings.Contains(p, "${"):
		return bad("can't hold ${, which a specification reads as a reference")
	case strings.Contains(strings.ToLower(p), "%2f"), strings.Contains(strings.ToLower(p), "%5c"):
		return bad("can't hold a percent-encoded / or \\")
	}
	for seg := range strings.SplitSeq(p[1:], "/") {
		dec, err := url.PathUnescape(seg)
		if err != nil {
			return bad("has a broken percent-encoding")
		}
		if dec == "." || dec == ".." {
			return bad("can't hold a . or .. segment")
		}
	}
	return nil
}

func printable(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if model.HiddenRune(r) {
			return false
		}
	}
	return true
}

func gitRootOf(dir string) (inGit bool, outer string) {
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Lstat(filepath.Join(d, ".git")); !errors.Is(err, fs.ErrNotExist) {
			if d == dir {
				return true, ""
			}
			return true, d
		}
		if filepath.Dir(d) == d {
			return false, ""
		}
	}
}

func yamlScalar(s string) string {
	out, err := yaml.Marshal(s)
	if err != nil {
		return fmt.Sprintf("%q", s)
	}
	return strings.TrimSuffix(string(out), "\n")
}

func initFiles(o initOptions) []initFile {
	return []initFile{
		{initFolder + "/proctor.yaml", `project: ` + yamlScalar(o.project) + `
manifest: manifest.yaml
drivers:
  http: { official: http }
identities:
  anonymous: { type: none }
environment:
  up: env/up.sh
  down: env/down.sh
`, false},
		{initFolder + "/manifest.yaml", `specifications:
  - id: health
    path: specs/health.yaml
`, false},
		{initSpec, `scenarios:
  - id: HLT-001
    name: The application answers its health check
    steps:
      - id: ready
        do: http.request
        identity: anonymous
        with:
          method: GET
          path: ` + yamlScalar(o.readyPath) + `
        expect:
          equal:
            $.status: 200
            $.body.status: ok
`, false},
		{initUp, `#!/bin/sh
set -eu
cat >"$PROCTOR_INSTANCE_DIR/binding.yaml" <<'EOF'
environment: local
drivers:
  http:
    base_url: ` + yamlScalar(o.baseURL) + `
    user_agent: proctor-local/0
    ready_path: ` + yamlScalar(o.readyPath) + `
EOF
`, true},
		{initDown, `#!/bin/sh
`, true},
	}
}

type initSource map[string]string

func (s initSource) ReadFile(p string) ([]byte, bool, error) {
	data, ok := s[p]
	return []byte(data), ok, nil
}

func withRequires(files []initFile) ([]initFile, []string) {
	src := initSource{}
	for _, f := range files {
		src[f.path] = f.data
	}
	config := initFolder + "/proctor.yaml"
	r := integrity.Load(src, config)
	v, _ := r.MissingRequires()
	block := ""
	if v != "" {
		block = "requires:\n  proctor: " + strconv.Quote(v) + "\n"
	}
	var note []string
	switch b := integrity.RunningSeries(); {
	case !b.Known:
		note = []string{fmt.Sprintf("%s has no requires: this proctor (%s) was built from a clone without Proctor's release tags, so it doesn't know its release series. Add requires.proctor with the series of the release you run, as proctor version prints it, such as \"X.Y\".", config, safe(Version))}
	case b.Development:
		note = []string{fmt.Sprintf("%s requires proctor %s, the series this development build (%s) follows.", config, strconv.Quote(v), safe(Version))}
	}
	out := make([]initFile, len(files))
	for i, f := range files {
		if f.path == config {
			f.data = strings.Replace(f.data, "manifest: manifest.yaml\n", "manifest: manifest.yaml\n"+block, 1)
		}
		out[i] = f
	}
	return out, note
}

func initPlan(files []initFile) (fresh bool, err error) {
	fi, err := os.Lstat(initFolder)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return true, nil
	case err != nil:
		return false, err
	case fi.Mode()&fs.ModeSymlink != 0:
		return false, errors.New(initFolder + " is a symbolic link; init never writes through a link, so remove it or replace it with a folder")
	case !fi.IsDir():
		return false, fmt.Errorf("%s is %s, not a folder; move it away, then run proctor init again", initFolder, notFolder(fi.Mode()))
	}
	var exist []string
	seen := map[string]bool{}
	for _, f := range files {
		dir := filepath.ToSlash(filepath.Dir(f.path))
		if dir != initFolder && !seen[dir] {
			seen[dir] = true
			fi, err := os.Lstat(dir)
			switch {
			case errors.Is(err, fs.ErrNotExist):
				continue
			case err != nil:
				return false, err
			case fi.Mode()&fs.ModeSymlink != 0:
				return false, errors.New(dir + " is a symbolic link; init never writes through a link, so remove it or replace it with a folder")
			case !fi.IsDir():
				return false, fmt.Errorf("%s is %s, not a folder; move it away, then run proctor init again", dir, notFolder(fi.Mode()))
			}
		}
		if _, err := os.Lstat(f.path); !errors.Is(err, fs.ErrNotExist) {
			if err != nil {
				return false, err
			}
			exist = append(exist, f.path)
		}
	}
	if len(exist) > 0 {
		n := len(exist)
		return false, fmt.Errorf("%s already %s, and init never overwrites a file; move %s away, or edit the folder yourself", strings.Join(exist, ", "), plural.Word(n, "exists", "exist"), plural.Word(n, "it", "them"))
	}
	return false, nil
}

func notFolder(m fs.FileMode) string {
	if m.IsRegular() {
		return "a file"
	}
	return "a " + describeMode(m)
}

func writeInitFresh(files []initFile, stderr io.Writer) error {
	tmp, err := os.MkdirTemp(".", ".proctor-init-")
	if err != nil {
		return err
	}
	defer func() { sayIfLeft(stderr, "proctor init", tmp, os.RemoveAll(tmp)) }()
	stage := filepath.Join(tmp, initFolder)
	if err := os.Mkdir(stage, 0o755); err != nil {
		return err
	}
	for _, f := range files {
		p := filepath.Join(tmp, filepath.FromSlash(f.path))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := createInitFile(p, f); err != nil {
			return err
		}
	}
	return os.Rename(stage, initFolder)
}

func writeInitInto(files []initFile, stderr io.Writer) (err error) {
	var made []string
	defer func() {
		if err == nil {
			return
		}
		for _, m := range slices.Backward(made) {
			sayIfLeft(stderr, "proctor init", m, os.Remove(m))
		}
	}()
	for _, f := range files {
		p := filepath.FromSlash(f.path)
		if dir := filepath.Dir(p); dir != initFolder {
			switch err := os.Mkdir(dir, 0o755); {
			case err == nil:
				made = append(made, dir)
			case !errors.Is(err, fs.ErrExist):
				return err
			}
			if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
				return fmt.Errorf("%s isn't a folder any more", filepath.ToSlash(dir))
			}
		}
		if err := createInitFile(p, f); err != nil {
			return err
		}
		made = append(made, p)
	}
	return nil
}

func createInitFile(p string, file initFile) (err error) {
	mode := os.FileMode(0o644)
	if file.exec {
		mode = 0o755
	}
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL|noFollow, mode)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			err = withLeft(err, os.Remove(p))
		}
	}()
	if _, err = f.WriteString(file.data); err != nil {
		return err
	}
	return f.Sync()
}
