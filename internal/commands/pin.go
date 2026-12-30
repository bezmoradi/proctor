package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"

	"github.com/bezmoradi/proctor/protocol/duration"
	"proctor/internal/gitrepo"
	"proctor/internal/integrity"
	"proctor/internal/model"
	"proctor/internal/runner"
	"proctor/internal/strictyaml"
)

const pinResolveTimeout = 2 * time.Minute

var pinImageName = regexp.MustCompile(`^[a-z0-9][A-Za-z0-9._/:-]{0,254}$`)

type pinOptions struct {
	common
	startTimeout time.Duration
	badFlags     string
}

type pinFailure struct {
	code int
	msg  string
}

func (f *pinFailure) Error() string { return f.msg }

func pinFail(code int, format string, args ...any) *pinFailure {
	return &pinFailure{code: code, msg: fmt.Sprintf(format, args...)}
}

type pinDriver struct {
	Name      string   `json:"name"`
	Was       string   `json:"was"`
	Image     string   `json:"image"`
	Digest    string   `json:"digest"`
	Platforms []string `json:"platforms"`
	Version   string   `json:"version"`
	StartMS   int64    `json:"start_ms"`
	Status    string   `json:"status"`
	reference string
	node      *yaml.Node
	start     int
	end       int
}

type pinResult struct {
	Config   string      `json:"config"`
	Drivers  []pinDriver `json:"drivers"`
	Written  bool        `json:"written"`
	Result   string      `json:"result"`
	ExitCode int         `json:"exit_code"`
	Errors   []string    `json:"errors,omitempty"`
}

func newDriversCmd(stdout, stderr io.Writer) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "drivers",
		Short: "Work with the repository drivers in proctor.yaml",
		Args:  noArgs,
		RunE:  parentHelp(stderr),
	}
	cmd.AddCommand(newDriversPinCmd(stdout, stderr), newDriversCleanCmd(stdout, stderr))
	return cmd
}

func newDriversCleanCmd(stdout, stderr io.Writer) *cobra.Command {
	return &cobra.Command{
		Use:   "clean",
		Short: "Remove the home folders drivers in images keep between local runs",
		Long: `Local runs, validate, mutate, discover, approve and drivers pin keep the home folder of each
repository driver that runs in its image, keyed by the repository, the driver's name and its
image, in this user's cache folder, so the next run starts warm. This removes all of them.
Authoritative runs never use these folders.`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, found, err := runner.CleanHomeCache()
			switch {
			case err != nil:
				fmt.Fprintln(stderr, "proctor drivers clean: "+safe(err.Error()))
				return exitWith(exitError)
			case !found:
				fmt.Fprintf(stdout, "No drivers' home folders to remove: %s doesn't exist.\n", safe(dir))
			default:
				fmt.Fprintf(stdout, "Removed the drivers' home folders in %s.\n", safe(dir))
			}
			return nil
		},
	}
}

func newDriversPinCmd(stdout, stderr io.Writer) *cobra.Command {
	var o pinOptions
	cmd := &cobra.Command{
		Use:   "pin [NAME...]",
		Short: "Pin each repository driver's image tag to its digest",
		Long: `Reads the tag of each repository driver's image (or each one named), such as python:3.13-slim,
from its registry with docker buildx imagetools, and takes the digest of what the tag names now.
It pulls that digest, starts the driver in it as --drivers-in-images does, with the driver's
folder mounted, and checks its hello. Then it writes <name>:<tag>@sha256:<digest> into
drivers.<name>.image, changing nothing else in proctor.yaml. It is refused when CI or
GITHUB_ACTIONS is set.`,
		Example: `  proctor drivers pin
  proctor drivers pin k8s`,
		Annotations: map[string]string{refusesFlagValuesItself: "drivers pin"},
		RunE: func(cmd *cobra.Command, args []string) error {
			o.badFlags = badFlagValues(cmd)
			if o.badFlags == "" {
				o.badFlags = blankArg(args)
			}
			return exitWith(driversPin(o, args, stdout, stderr))
		},
	}
	addCommon(cmd, &o.common)
	cmd.Flags().DurationVar(&o.startTimeout, "start-timeout", runner.DefaultStartTimeout, "how long the driver may take to answer hello when it starts, such as while a compiled driver builds")
	return cmd
}

func driversPin(o pinOptions, names []string, stdout, stderr io.Writer) int {
	res := pinResult{Config: o.config}
	rec := &lineRecorder{w: stderr}
	err := pinRun(o, names, &res, rec)
	var f *pinFailure
	code := exitOK
	switch {
	case err == nil:
	case errors.As(err, &f):
		code = f.code
		fmt.Fprintln(rec, "proctor drivers pin: "+safe(f.msg))
	default:
		code = exitError
		fmt.Fprintln(rec, "proctor drivers pin: "+safe(err.Error()))
	}
	for _, l := range rec.lines {
		res.Errors = append(res.Errors, strings.TrimPrefix(l, "proctor drivers pin: "))
	}
	res.Result, res.ExitCode = resultName(code), code
	if res.Drivers == nil {
		res.Drivers = []pinDriver{}
	}
	if o.json {
		return writeJSON(stdout, stderr, "proctor drivers pin", res, code)
	}
	if code == exitOK {
		pinText(stdout, res)
	}
	return code
}

func pinText(w io.Writer, res pinResult) {
	for _, d := range res.Drivers {
		fmt.Fprintf(w, "driver %s: %s\n", safe(d.Name), safe(d.Image))
		if len(d.Platforms) > 0 {
			fmt.Fprintf(w, "  platforms %s\n", safe(strings.Join(d.Platforms, ", ")))
		}
		fmt.Fprintf(w, "  started in it and answered hello in %s (version %s)\n", seconds(d.StartMS), safe(orDash(d.Version)))
		if d.Status == "unchanged" {
			fmt.Fprintln(w, "  unchanged")
		} else {
			fmt.Fprintf(w, "  pinned, was %s\n", safe(d.Was))
		}
	}
	if res.Written {
		fmt.Fprintf(w, "Wrote the digests to %s. proctor diff lists a changed image as driver_image_changed: have a code owner review it.\n", safe(res.Config))
	} else {
		fmt.Fprintln(w, "Every image already names its tag's digest; nothing was written.")
	}
}

func pinRun(o pinOptions, names []string, res *pinResult, stderr io.Writer) error {
	if name := ciVariable(); name != "" {
		return pinFail(exitInvalid, "%s is set: digests are written only on a person's machine, never in CI, since a pin a job writes would accept whatever the tag named when the job ran; a pin counts once a code owner reviews it", name)
	}
	if o.badFlags != "" {
		return pinFail(exitInvalid, "%s", o.badFlags)
	}
	repoDir := ""
	opening, opened := interruptContext(stderr)
	defer opened()
	r, err := gitrepo.Open(opening, o.repo)
	if opening.Err() != nil {
		return pinFail(exitError, "%v", interruptError(err))
	}
	opened()
	if err != nil {
		var plain *gitrepo.NotRepositoryError
		if !errors.As(err, &plain) {
			return pinFail(exitInvalid, "-r: %v", err)
		}
		repoDir = plain.Dir
	} else {
		defer closeRepo(r, "proctor drivers pin", stderr)
		repoDir = r.Dir()
	}
	config := o.config
	if msg := integrity.ConfigPathProblem(config); msg != "" {
		return pinFail(exitInvalid, "MODE-01: %s", msg)
	}
	root, err := os.OpenRoot(repoDir)
	if err != nil {
		return pinFail(exitError, "cannot open the repository %s: %v", repoDir, err)
	}
	defer root.Close()
	if fi, err := root.Lstat(filepath.FromSlash(config)); err != nil || !fi.Mode().IsRegular() {
		return pinFail(exitInvalid, "%s isn't a regular file in the repository", config)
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
	lines := pinLines(data)
	for i := range drivers {
		if err := locateImage(lines, &drivers[i], config); err != nil {
			return err
		}
	}
	rep := integrity.LoadConfig(integrity.WorkTreeSource{Root: repoDir}, config)
	if rep.Config == nil {
		for _, f := range rep.Findings {
			fmt.Fprintf(stderr, "proctor drivers pin: %s: %s\n", safe(f.Rule), safe(strings.TrimPrefix(f.Path+": ", ": ")+f.Message))
		}
		return pinFail(exitInvalid, "%s doesn't decode, so its drivers can't be started", config)
	}
	rep.CheckDriverFolders(repoDir)
	for _, f := range rep.Findings {
		if f.Rule == "INT-21" {
			return pinFail(exitIntegrity, "%s: %s (INT-21)", f.Path, f.Message)
		}
	}
	ctx, stop := interruptContext(stderr)
	defer stop()
	docker, err := exec.LookPath("docker")
	if err != nil {
		return pinFail(exitError, "docker isn't on PATH: pin reads each image's tag with docker buildx imagetools and starts the driver in it")
	}
	for i := range drivers {
		d := &drivers[i]
		if err := resolveTag(ctx, docker, d); err != nil {
			return err
		}
		cfg := *rep.Config
		dc := cfg.Drivers[d.Name]
		dc.Image = d.Image
		cfg.Drivers = map[string]model.DriverConfig{d.Name: dc}
		info, err := runner.CheckDriver(ctx, &cfg, d.Name, runner.Options{RepoDir: repoDir, ProtectedRoot: rep.ProtectedRoot, InImages: true, Homes: runner.NewDriverHomes(true), StartTimeout: o.startTimeout})
		if err != nil {
			code := exitError
			if se, ok := errors.AsType[*runner.SetupError](err); ok {
				code = se.ExitCode
				err = errors.New(strings.Join(se.Msgs, "; "))
			}
			return pinFail(code, "driver %s in %s: %v; nothing was written", d.Name, d.Image, err)
		}
		d.Version, d.StartMS = info.Version, info.StartMS
		d.Status = "changed"
		if d.Image == d.Was {
			d.Status = "unchanged"
		}
	}
	res.Drivers = drivers
	if err := writeImages(root, config, data, doc, drivers); err != nil {
		return err
	}
	for _, d := range drivers {
		if d.Status == "changed" {
			res.Written = true
		}
	}
	return nil
}

func resolveTag(interrupted context.Context, docker string, d *pinDriver) error {
	ctx, cancel := context.WithTimeout(interrupted, pinResolveTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, docker, "buildx", "imagetools", "inspect", "--raw", d.reference)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		switch {
		case interrupted.Err() != nil:
			return pinFail(exitError, "%s while docker buildx imagetools inspect read %s from its registry; nothing was written", interruptedMsg, d.reference)
		case ctx.Err() != nil:
			return pinFail(exitError, "driver %s: docker buildx imagetools inspect didn't read %s from its registry within %s; nothing was written", d.Name, d.reference, duration.Format(pinResolveTimeout))
		}
		msg := strings.TrimSpace(errOut.String())
		if i := strings.LastIndexByte(msg, '\n'); i >= 0 {
			msg = msg[i+1:]
		}
		return pinFail(exitError, "driver %s: cannot read %s from its registry with docker buildx imagetools inspect: %v %s; nothing was written", d.Name, d.reference, err, msg)
	}
	d.Digest = "sha256:" + hexSum(out.Bytes())
	d.Image = d.reference + "@" + d.Digest
	d.Platforms = []string{}
	var m struct {
		Manifests []struct {
			Platform *struct {
				OS           string `json:"os"`
				Architecture string `json:"architecture"`
				Variant      string `json:"variant"`
			} `json:"platform"`
		} `json:"manifests"`
	}
	if err := json.Unmarshal(out.Bytes(), &m); err != nil {
		return pinFail(exitError, "driver %s: the manifest docker buildx imagetools inspect --raw read for %s doesn't decode: %s; nothing was written", d.Name, d.reference, jsonProblem(err))
	}
	for _, e := range m.Manifests {
		if e.Platform == nil || e.Platform.OS == "unknown" {
			continue
		}
		p := e.Platform.OS + "/" + e.Platform.Architecture
		if e.Platform.Variant != "" {
			p += "/" + e.Platform.Variant
		}
		if !slices.Contains(d.Platforms, p) {
			d.Platforms = append(d.Platforms, p)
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
	var imageNames []string
	byName := map[string]*yaml.Node{}
	if all != nil {
		for i := 0; i+1 < len(all.Content); i += 2 {
			name, d := all.Content[i].Value, all.Content[i+1]
			byName[name] = d
			if mappingValue(d, "image") != nil {
				imageNames = append(imageNames, name)
			}
		}
	}
	withImages := func() string {
		if len(imageNames) == 0 {
			return "no repository driver it declares has an image"
		}
		return "its repository drivers with an image are " + strings.Join(imageNames, ", ")
	}
	want := imageNames
	if len(names) > 0 {
		want = nil
		for _, n := range names {
			d, ok := byName[n]
			switch {
			case !ok:
				return nil, pinFail(exitInvalid, "%s declares no driver %q; %s", config, n, withImages())
			case mappingValue(d, "official") != nil:
				return nil, pinFail(exitInvalid, "driver %s is an official driver, which comes with Proctor and has no image; drivers pin pins repository drivers' images; %s", n, withImages())
			case mappingValue(d, "image") == nil:
				return nil, pinFail(exitInvalid, "driver %s has no image to pin; %s", n, withImages())
			case slices.Contains(want, n):
				return nil, pinFail(exitInvalid, "driver %s is named twice", n)
			}
			want = append(want, n)
		}
	}
	if len(want) == 0 {
		return nil, pinFail(exitInvalid, "%s declares no repository driver with an image, so there is nothing to pin; give one image: <name>:<tag>, such as python:3.13-slim, and run proctor drivers pin again", config)
	}
	var out []pinDriver
	for _, name := range want {
		img := mappingValue(byName[name], "image")
		if img.Kind != yaml.ScalarNode || img.Value == "" {
			return nil, pinFail(exitInvalid, "drivers.%s.image must be an image reference, such as python:3.13-slim (INT-12)", name)
		}
		ref, _, _ := strings.Cut(img.Value, "@")
		slash := strings.LastIndex(ref, "/")
		if !pinImageName.MatchString(ref) || !strings.Contains(ref[slash+1:], ":") {
			return nil, pinFail(exitInvalid, "drivers.%s.image %q names no tag to follow; write <name>:<tag>, such as python:3.13-slim or ghcr.io/acme/driver:main, and pin reads the tag's digest", name, img.Value)
		}
		out = append(out, pinDriver{Name: name, Was: img.Value, reference: ref, node: img})
	}
	return out, nil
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

func locateImage(lines []pinLine, d *pinDriver, config string) error {
	n := d.node
	where := fmt.Sprintf("%s: drivers.%s.image (line %d)", config, d.Name, n.Line)
	var token string
	switch {
	case strings.ContainsAny(n.Value, "\n\r"):
	case n.Style == yaml.DoubleQuotedStyle && !strings.ContainsAny(n.Value, "\"\\"):
		token = "\"" + n.Value + "\""
	case n.Style == yaml.SingleQuotedStyle && !strings.Contains(n.Value, "'"):
		token = "'" + n.Value + "'"
	case n.Style == 0:
		token = n.Value
	}
	if token == "" || n.Line < 1 || n.Line > len(lines) || n.Column < 1 {
		return pinFail(exitInvalid, "%s: write the image on its line, such as image: python:3.13-slim, so pin can rewrite it", where)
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
		return pinFail(exitInvalid, "%s: write the image on its line, such as image: python:3.13-slim, so pin can rewrite it", where)
	}
	d.start, d.end = l.start+off, l.start+off+len(token)
	return nil
}

func imageToken(d pinDriver) string {
	switch d.node.Style {
	case yaml.DoubleQuotedStyle:
		return "\"" + d.Image + "\""
	case yaml.SingleQuotedStyle:
		return "'" + d.Image + "'"
	}
	var v any
	if yaml.Unmarshal([]byte(d.Image), &v) != nil || v != d.Image {
		return "\"" + d.Image + "\""
	}
	return d.Image
}

func writeImages(root *os.Root, config string, data []byte, doc *yaml.Node, drivers []pinDriver) error {
	var edits []pinDriver
	for _, d := range drivers {
		if d.Status == "changed" {
			edits = append(edits, d)
		}
	}
	if len(edits) == 0 {
		return nil
	}
	slices.SortFunc(edits, func(a, b pinDriver) int { return b.start - a.start })
	out := append([]byte(nil), data...)
	for _, e := range edits {
		out = slices.Concat(out[:e.start], []byte(imageToken(e)), out[e.end:])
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
		if entry, ok := all[d.Name].(map[string]any); ok {
			entry["image"] = d.Image
		}
	}
	if !reflect.DeepEqual(before, after) {
		return pinFail(exitError, "rewriting the images in %s would change more than the images; nothing was written", config)
	}
	now, err := root.ReadFile(filepath.FromSlash(config))
	if err != nil || !bytes.Equal(now, data) {
		return pinFail(exitError, "%s changed while the drivers were checked; nothing was written, so run proctor drivers pin again", config)
	}
	return replaceFile(root, config, out)
}

func replaceFile(root *os.Root, rel string, data []byte) error {
	native := filepath.FromSlash(rel)
	mode := fs.FileMode(0o644)
	if fi, err := root.Lstat(native); err == nil {
		mode = fi.Mode().Perm()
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
