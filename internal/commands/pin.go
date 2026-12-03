package commands

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"

	"proctor/internal/gitrepo"
	"proctor/internal/integrity"
	"proctor/internal/strictyaml"
)

const pinToolchain = "go1.27.4"

var (
	pinProgramName = regexp.MustCompile(`^proctor-driver-[a-z][a-z0-9_-]*$`)
	pinPlatform    = regexp.MustCompile(`^[a-z0-9]+/[a-z0-9]+$`)
)

type pinOptions struct {
	common
	check bool
}

type pinFailure struct {
	code int
	msg  string
}

func (f *pinFailure) Error() string { return f.msg }

func pinFail(code int, format string, args ...any) *pinFailure {
	return &pinFailure{code: code, msg: fmt.Sprintf(format, args...)}
}

type pinSlot struct {
	Platform string `json:"platform"`
	Pinned   string `json:"pinned"`
	Built    string `json:"built"`
	Status   string `json:"status"`
	node     *yaml.Node
	start    int
	end      int
}

type pinDriver struct {
	Name      string    `json:"name"`
	Program   string    `json:"program"`
	Source    string    `json:"source"`
	Mod       string    `json:"mod"`
	Platforms []pinSlot `json:"platforms"`
	Installed bool      `json:"installed"`
	program   []byte
}

type pinResult struct {
	Config  string      `json:"config"`
	Check   bool        `json:"check"`
	Drivers []pinDriver `json:"drivers"`
	Written bool        `json:"written"`
	Result  string      `json:"result"`
}

func newDriversCmd(stdout, stderr io.Writer) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "drivers",
		Short: "Work with the repository drivers proctor.yaml pins",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SetOut(stderr)
			_ = cmd.Help()
			return exitCode(exitInvalid)
		},
	}
	cmd.AddCommand(newDriversPinCmd(stdout, stderr))
	return cmd
}

func newDriversPinCmd(stdout, stderr io.Writer) *cobra.Command {
	var o pinOptions
	cmd := &cobra.Command{
		Use:   "pin [NAME...]",
		Short: "Build each repository driver from its source for every platform its sha256 lists, write the checksums there, and install this machine's build",
		Long: `Builds each repository driver (or each one named) from its source folder with the fixed,
reproducible command of docs/guides/repository-drivers.md, once for every platform
drivers.<name>.sha256 lists, and writes the checksums there. The build for this machine's
platform is installed at the driver's program path. The program already there is never read.

With --check it builds and compares instead, writes nothing, and exits 4 (INT-17) when a pin
doesn't match its build. Without --check it is refused when CI or GITHUB_ACTIONS is set.`,
		Example: `  proctor drivers pin
  proctor drivers pin k8s
  proctor drivers pin --check`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return exitWith(driversPin(o, args, stdout, stderr))
		},
	}
	addCommon(cmd, &o.common)
	cmd.Flags().BoolVar(&o.check, "check", false, "build and compare with the pins, writing nothing; exit 4 (INT-17) when one doesn't match")
	return cmd
}

func driversPin(o pinOptions, names []string, stdout, stderr io.Writer) int {
	res := pinResult{Config: o.config, Check: o.check}
	err := pinRun(o, names, &res, stdout, stderr)
	var f *pinFailure
	switch {
	case err == nil:
	case errors.As(err, &f):
		res.Result = resultName(f.code)
		if o.json {
			pinJSON(stdout, res)
		}
		fmt.Fprintln(stderr, "proctor drivers pin: "+safe(f.msg))
		return f.code
	default:
		fmt.Fprintln(stderr, "proctor drivers pin: "+safe(err.Error()))
		return exitError
	}
	code := exitOK
	for _, d := range res.Drivers {
		for _, s := range d.Platforms {
			if s.Status == "mismatch" {
				code = exitIntegrity
			}
		}
	}
	res.Result = resultName(code)
	if o.json {
		pinJSON(stdout, res)
	} else {
		pinText(stdout, res)
	}
	return code
}

func pinJSON(w io.Writer, res pinResult) {
	if res.Drivers == nil {
		res.Drivers = []pinDriver{}
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(res)
}

func pinText(w io.Writer, res pinResult) {
	changed, mismatched := 0, 0
	for _, d := range res.Drivers {
		fmt.Fprintf(w, "driver %s: built %s with %s and GOFLAGS=-mod=%s\n", d.Name, d.Source, pinToolchain, d.Mod)
		for _, s := range d.Platforms {
			was := s.Pinned
			if was == "" {
				was = "nothing"
			}
			switch s.Status {
			case "matches":
				fmt.Fprintf(w, "  %-13s %s  matches its pin\n", s.Platform, s.Built)
			case "mismatch":
				mismatched++
				fmt.Fprintf(w, "  %-13s %s  doesn't match its pin, %s (INT-17)\n", s.Platform, s.Built, safe(was))
			case "unchanged":
				fmt.Fprintf(w, "  %-13s %s  unchanged\n", s.Platform, s.Built)
			default:
				changed++
				fmt.Fprintf(w, "  %-13s %s  pinned, was %s\n", s.Platform, s.Built, safe(was))
			}
		}
		here := runtime.GOOS + "/" + runtime.GOARCH
		switch {
		case res.Check:
		case d.Installed:
			fmt.Fprintf(w, "  installed %s, the %s build\n", d.Program, here)
		default:
			fmt.Fprintf(w, "  %s, this machine's platform, has no pin, so %s wasn't installed; add %s: \"\" to drivers.%s.sha256 to pin and install it\n", here, d.Program, here, d.Name)
		}
	}
	switch {
	case res.Check && mismatched > 0:
		fmt.Fprintf(w, "%d pin(s) don't match a build of the driver's source (INT-17): run proctor drivers pin on a person's machine and have a code owner review the change with the source.\n", mismatched)
	case res.Check:
		fmt.Fprintln(w, "Every pin matches a build of its driver's source.")
	case res.Written:
		fmt.Fprintf(w, "Wrote %d pin(s) to %s. proctor diff lists a changed pin as driver_program_changed: have a code owner review it with the driver's source.\n", changed, res.Config)
	default:
		fmt.Fprintf(w, "Every pin already matches its build; %s is unchanged.\n", res.Config)
	}
}

func pinRun(o pinOptions, names []string, res *pinResult, stdout, stderr io.Writer) error {
	if !o.check {
		for _, name := range []string{"CI", "GITHUB_ACTIONS"} {
			if _, set := os.LookupEnv(name); set {
				return pinFail(exitInvalid, "%s is set: pins are written only on a person's machine, never in CI, since a pin a job writes would accept whatever source the job checked out; a pin counts once a code owner reviews it with the driver's source. Run proctor drivers pin --check to compare the pins with the source", name)
			}
		}
	}
	repoDir := ""
	var repo *gitrepo.Repo
	r, err := gitrepo.Open(o.repo)
	if err != nil {
		var plain *gitrepo.NotRepositoryError
		if !errors.As(err, &plain) {
			return pinFail(exitInvalid, "%v", err)
		}
		repoDir = plain.Dir
	} else {
		repo, repoDir = r, r.Dir()
	}
	config := path.Clean(filepath.ToSlash(o.config))
	if !filepath.IsLocal(filepath.FromSlash(config)) {
		return pinFail(exitInvalid, "--config %q isn't a clean path inside the repository", o.config)
	}
	root, err := os.OpenRoot(repoDir)
	if err != nil {
		return pinFail(exitError, "cannot open the repository %s: %v", repoDir, err)
	}
	defer root.Close()
	if err := plainPath(root, config, false); err != nil {
		return err
	}
	data, err := root.ReadFile(filepath.FromSlash(config))
	if err != nil {
		return pinFail(exitError, "cannot read %s: %v", config, err)
	}
	doc, err := strictyaml.Parse(data)
	if err != nil {
		return pinFail(exitInvalid, "%s: %v", config, err)
	}
	drivers, err := pinDrivers(doc, config, names)
	if err != nil {
		return err
	}
	var index []gitrepo.Entry
	if repo != nil {
		if index, err = repo.Index(); err != nil {
			return pinFail(exitError, "cannot read Git's index to tell whether it tracks a driver's program: %v", err)
		}
	}
	lines := pinLines(data)
	for i := range drivers {
		d := &drivers[i]
		if err := pinSource(root, d); err != nil {
			return err
		}
		if what, found := integrity.TrackedProgram(d.Program, index, "the index"); found {
			return pinFail(exitIntegrity, "driver %s: %s; a repository driver's program is built, never committed, so remove it from Git (INT-21)", d.Name, what)
		}
		for j := range d.Platforms {
			if err := locateValue(lines, &d.Platforms[j], d.Name, config); err != nil {
				return err
			}
		}
	}
	for i := range drivers {
		if err := buildDriver(repoDir, &drivers[i], stderr); err != nil {
			return err
		}
	}
	res.Drivers = drivers
	if o.check {
		for i := range drivers {
			for j := range drivers[i].Platforms {
				s := &drivers[i].Platforms[j]
				s.Status = "matches"
				if s.Pinned != s.Built {
					s.Status = "mismatch"
				}
			}
		}
		return nil
	}
	if err := writePins(root, config, data, doc, drivers); err != nil {
		return err
	}
	for _, d := range drivers {
		for _, s := range d.Platforms {
			if s.Status == "changed" {
				res.Written = true
			}
		}
	}
	for i := range res.Drivers {
		if err := installProgram(root, &res.Drivers[i]); err != nil {
			return err
		}
	}
	return nil
}

func plainPath(root *os.Root, rel string, dir bool) error {
	parts := strings.Split(rel, "/")
	for i := range parts {
		sub := strings.Join(parts[:i+1], "/")
		fi, err := root.Lstat(filepath.FromSlash(sub))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return pinFail(exitInvalid, "%s doesn't exist", sub)
		case err != nil:
			return pinFail(exitError, "cannot read %s: %v", sub, err)
		case fi.Mode()&fs.ModeSymlink != 0:
			return pinFail(exitIntegrity, "%s is a symbolic link; a driver's source, its program's folder and proctor.yaml must be plain files and folders in the repository (INT-21)", sub)
		case i < len(parts)-1 && !fi.IsDir():
			return pinFail(exitInvalid, "%s isn't a folder", sub)
		case i == len(parts)-1 && dir && !fi.IsDir():
			return pinFail(exitInvalid, "%s isn't a folder", sub)
		case i == len(parts)-1 && !dir && !fi.Mode().IsRegular():
			return pinFail(exitInvalid, "%s isn't a regular file", sub)
		}
	}
	return nil
}

func mappingValue(n *yaml.Node, key string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

func pinDrivers(doc *yaml.Node, config string, names []string) ([]pinDriver, error) {
	var top *yaml.Node
	if len(doc.Content) == 1 {
		top = doc.Content[0]
	}
	all := mappingValue(top, "drivers")
	if all != nil && all.Kind != yaml.MappingNode {
		return nil, pinFail(exitInvalid, "%s: drivers must be a mapping", config)
	}
	var repoNames []string
	byName := map[string]*yaml.Node{}
	if all != nil {
		for i := 0; i+1 < len(all.Content); i += 2 {
			name, d := all.Content[i].Value, all.Content[i+1]
			byName[name] = d
			if mappingValue(d, "program") != nil {
				repoNames = append(repoNames, name)
			}
		}
	}
	if len(repoNames) == 0 {
		return nil, pinFail(exitInvalid, "%s declares no repository driver, a driver with program, so there is nothing to pin", config)
	}
	want := repoNames
	if len(names) > 0 {
		want = nil
		for _, n := range names {
			d, ok := byName[n]
			switch {
			case !ok:
				return nil, pinFail(exitInvalid, "%s declares no driver %q; its repository drivers are %s", config, n, strings.Join(repoNames, ", "))
			case mappingValue(d, "program") == nil:
				return nil, pinFail(exitInvalid, "driver %s has no program: an official driver's checksum is built into proctor, so there is nothing to pin; its repository drivers are %s", n, strings.Join(repoNames, ", "))
			case slices.Contains(want, n):
				return nil, pinFail(exitInvalid, "driver %s is named twice", n)
			}
			want = append(want, n)
		}
	}
	var out []pinDriver
	for _, name := range want {
		d := byName[name]
		prog := mappingValue(d, "program")
		if prog.Kind != yaml.ScalarNode {
			return nil, pinFail(exitInvalid, "drivers.%s.program must be a path (INT-12)", name)
		}
		pd := pinDriver{Name: name, Program: prog.Value}
		sums := mappingValue(d, "sha256")
		if sums == nil || sums.Kind != yaml.MappingNode || len(sums.Content) == 0 {
			return nil, pinFail(exitInvalid, "drivers.%s has no sha256 platforms to pin: list them, such as sha256: { linux/amd64: \"\", darwin/arm64: \"\" }, and run proctor drivers pin again", name)
		}
		for i := 0; i+1 < len(sums.Content); i += 2 {
			k, v := sums.Content[i], sums.Content[i+1]
			if !pinPlatform.MatchString(k.Value) {
				return nil, pinFail(exitInvalid, "drivers.%s.sha256 key %q isn't a platform <os>/<arch>, such as linux/amd64 or darwin/arm64 (INT-12)", name, k.Value)
			}
			if v.Kind != yaml.ScalarNode {
				return nil, pinFail(exitInvalid, "drivers.%s.sha256.%s must be text, the checksum or \"\"", name, k.Value)
			}
			pinned := v.Value
			if v.Tag == "!!null" {
				pinned = ""
			}
			pd.Platforms = append(pd.Platforms, pinSlot{Platform: k.Value, Pinned: pinned, node: v})
		}
		out = append(out, pd)
	}
	return out, nil
}

func pinSource(root *os.Root, d *pinDriver) error {
	p := d.Program
	switch {
	case !filepath.IsLocal(filepath.FromSlash(p)) || path.Clean(p) != p || strings.ContainsAny(p, "\\\x00") || strings.Contains(p, "${"):
		return pinFail(exitInvalid, "driver %s: program %q isn't a clean path inside the repository (INT-12)", d.Name, p)
	case !pinProgramName.MatchString(path.Base(p)):
		return pinFail(exitInvalid, "driver %s: program %q must be a file named proctor-driver-<name> (INT-12)", d.Name, p)
	case path.Base(path.Dir(p)) != "bin" || path.Dir(path.Dir(p)) == ".":
		return pinFail(exitInvalid, "driver %s: program %s isn't in a bin folder inside its source folder, so its source can't be found; keep the source in <folder>/ (go.mod, cmd/%s/) and the program at <folder>/bin/%s, as docs/guides/repository-drivers.md lays it out", d.Name, p, path.Base(p), path.Base(p))
	}
	d.Source = path.Dir(path.Dir(p))
	if err := plainPath(root, d.Source+"/go.mod", false); err != nil {
		var f *pinFailure
		if errors.As(err, &f) && f.code == exitInvalid {
			return pinFail(exitInvalid, "driver %s: its source folder %s needs go.mod, a Go module of its own: %s", d.Name, d.Source, f.msg)
		}
		return err
	}
	cmdDir := d.Source + "/cmd/" + path.Base(p)
	if err := plainPath(root, cmdDir, true); err != nil {
		var f *pinFailure
		if errors.As(err, &f) && f.code == exitInvalid {
			return pinFail(exitInvalid, "driver %s: its program is built from %s, the package with its main function: %s", d.Name, cmdDir, f.msg)
		}
		return err
	}
	if fi, err := root.Lstat(filepath.FromSlash(path.Dir(p))); err == nil && fi.Mode()&fs.ModeSymlink != 0 {
		return pinFail(exitIntegrity, "driver %s: %s is a symbolic link; the program's folder must be a plain folder in the repository (INT-21)", d.Name, path.Dir(p))
	}
	d.Mod = "readonly"
	if fi, err := root.Lstat(filepath.FromSlash(d.Source + "/vendor/modules.txt")); err == nil && fi.Mode().IsRegular() {
		d.Mod = "vendor"
	}
	return nil
}

type pinLine struct {
	start int
	text  string
}

func pinLines(data []byte) []pinLine {
	var out []pinLine
	start := 0
	for i, b := range data {
		if b == '\n' {
			out = append(out, pinLine{start: start, text: string(data[start:i])})
			start = i + 1
		}
	}
	return append(out, pinLine{start: start, text: string(data[start:])})
}

func locateValue(lines []pinLine, s *pinSlot, name, config string) error {
	n := s.node
	where := fmt.Sprintf("%s: drivers.%s.sha256.%s (line %d)", config, name, s.Platform, n.Line)
	var token string
	switch {
	case strings.ContainsAny(n.Value, "\n\r"):
	case n.Style == yaml.DoubleQuotedStyle && !strings.ContainsAny(n.Value, "\"\\"):
		token = "\"" + n.Value + "\""
	case n.Style == yaml.SingleQuotedStyle && !strings.Contains(n.Value, "'"):
		token = "'" + n.Value + "'"
	case n.Style == 0 && n.Value != "":
		token = n.Value
	}
	if token == "" || n.Line < 1 || n.Line > len(lines) || n.Column < 1 {
		return pinFail(exitInvalid, "%s: write the value on its line as the checksum or \"\", such as %s: \"\", so pin can rewrite it", where, s.Platform)
	}
	l := lines[n.Line-1]
	off, col := 0, 1
	for off < len(l.text) && col < n.Column {
		_, size := utf8.DecodeRuneInString(l.text[off:])
		off += size
		col++
	}
	rest := l.text[off:]
	after := strings.TrimPrefix(rest, token)
	if !strings.HasPrefix(rest, token) || after != "" && !strings.ContainsAny(after[:1], " \t,}#") {
		return pinFail(exitInvalid, "%s: write the value on its line as the checksum or \"\", such as %s: \"\", so pin can rewrite it", where, s.Platform)
	}
	s.start, s.end = l.start+off, l.start+off+len(token)
	return nil
}

func buildDriver(repoDir string, d *pinDriver, stderr io.Writer) error {
	goBin, err := exec.LookPath("go")
	if err != nil {
		return pinFail(exitError, "go isn't on PATH: pin builds each driver with the Go command, which fetches %s itself (GOTOOLCHAIN); install Go 1.21 or later", pinToolchain)
	}
	tmp, err := os.MkdirTemp("", "proctor-pin-")
	if err != nil {
		return pinFail(exitError, "cannot make a folder for the builds under TMPDIR: %v", err)
	}
	defer os.RemoveAll(tmp)
	prog := path.Base(d.Program)
	here := runtime.GOOS + "/" + runtime.GOARCH
	for i := range d.Platforms {
		s := &d.Platforms[i]
		goos, goarch, _ := strings.Cut(s.Platform, "/")
		out := filepath.Join(tmp, strings.ReplaceAll(s.Platform, "/", "-"), prog)
		cmd := exec.Command(goBin, "build", "-trimpath", "-buildvcs=false", "-o", out, "./cmd/"+prog)
		cmd.Dir = filepath.Join(repoDir, filepath.FromSlash(d.Source))
		cmd.Env = []string{
			"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"),
			"GOWORK=off", "GOTOOLCHAIN=" + pinToolchain, "CGO_ENABLED=0", "GOFLAGS=-mod=" + d.Mod,
			"GOOS=" + goos, "GOARCH=" + goarch,
		}
		var buf bytes.Buffer
		cmd.Stdout, cmd.Stderr = &buf, &buf
		if err := cmd.Run(); err != nil {
			for _, line := range strings.Split(strings.TrimRight(buf.String(), "\n"), "\n") {
				fmt.Fprintln(stderr, safe(line))
			}
			return pinFail(exitError, "driver %s: building %s for %s failed: %v; nothing was written", d.Name, d.Source, s.Platform, err)
		}
		b, err := os.ReadFile(out)
		if err != nil {
			return pinFail(exitError, "driver %s: cannot read the %s build: %v", d.Name, s.Platform, err)
		}
		sum := sha256.Sum256(b)
		s.Built = hex.EncodeToString(sum[:])
		switch {
		case s.Pinned == s.Built:
			s.Status = "unchanged"
		default:
			s.Status = "changed"
		}
		if s.Platform == here {
			d.program = b
		}
	}
	return nil
}

func pinToken(s pinSlot) string {
	switch s.node.Style {
	case yaml.DoubleQuotedStyle:
		return "\"" + s.Built + "\""
	case yaml.SingleQuotedStyle:
		return "'" + s.Built + "'"
	}
	var v any
	if yaml.Unmarshal([]byte(s.Built), &v) != nil || v != s.Built {
		return "\"" + s.Built + "\""
	}
	return s.Built
}

func writePins(root *os.Root, config string, data []byte, doc *yaml.Node, drivers []pinDriver) error {
	var edits []pinSlot
	for _, d := range drivers {
		for _, s := range d.Platforms {
			if s.Status == "changed" {
				edits = append(edits, s)
			}
		}
	}
	if len(edits) == 0 {
		return nil
	}
	slices.SortFunc(edits, func(a, b pinSlot) int { return b.start - a.start })
	out := append([]byte(nil), data...)
	for _, e := range edits {
		out = slices.Concat(out[:e.start], []byte(pinToken(e)), out[e.end:])
	}
	var before, after any
	newDoc, err := strictyaml.Parse(out)
	if err == nil {
		err = doc.Decode(&before)
	}
	if err == nil {
		err = newDoc.Decode(&after)
	}
	if err != nil {
		return pinFail(exitError, "the rewritten %s doesn't parse (%v); nothing was written", config, err)
	}
	top, _ := before.(map[string]any)
	all, _ := top["drivers"].(map[string]any)
	for _, d := range drivers {
		entry, _ := all[d.Name].(map[string]any)
		sums, _ := entry["sha256"].(map[string]any)
		for _, s := range d.Platforms {
			if sums != nil {
				sums[s.Platform] = s.Built
			}
		}
	}
	if !reflect.DeepEqual(before, after) {
		return pinFail(exitError, "rewriting the pins in %s would change more than the pins; nothing was written", config)
	}
	now, err := root.ReadFile(filepath.FromSlash(config))
	if err != nil || !bytes.Equal(now, data) {
		return pinFail(exitError, "%s changed while the drivers were built; nothing was written, so run proctor drivers pin again", config)
	}
	return replaceFile(root, config, out, 0)
}

func replaceFile(root *os.Root, rel string, data []byte, mode fs.FileMode) error {
	native := filepath.FromSlash(rel)
	if mode == 0 {
		mode = 0o644
		if fi, err := root.Lstat(native); err == nil {
			mode = fi.Mode().Perm()
		}
	}
	tmp := filepath.Join(filepath.Dir(native), "."+filepath.Base(native)+".pin-tmp")
	_ = root.Remove(tmp)
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return pinFail(exitError, "cannot write %s: %v", rel, err)
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = root.Chmod(tmp, mode)
	}
	if err == nil {
		err = root.Rename(tmp, native)
	}
	if err != nil {
		_ = root.Remove(tmp)
		return pinFail(exitError, "cannot write %s: %v", rel, err)
	}
	return nil
}

func installProgram(root *os.Root, d *pinDriver) error {
	if d.program == nil {
		return nil
	}
	dir := path.Dir(d.Program)
	if err := root.MkdirAll(filepath.FromSlash(dir), 0o755); err != nil {
		return pinFail(exitError, "driver %s: cannot make %s: %v", d.Name, dir, err)
	}
	if err := plainPath(root, dir, true); err != nil {
		return err
	}
	if fi, err := root.Lstat(filepath.FromSlash(d.Program)); err == nil && !fi.Mode().IsRegular() {
		return pinFail(exitIntegrity, "driver %s: %s isn't a regular file, so it wasn't replaced (INT-21)", d.Name, d.Program)
	}
	if err := replaceFile(root, d.Program, d.program, 0o755); err != nil {
		return err
	}
	d.Installed = true
	return nil
}
