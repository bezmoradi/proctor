package commands

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"proctor/internal/gitrepo"
	"proctor/internal/integrity"
	"proctor/internal/lifecycle"
	"proctor/internal/model"
	"proctor/internal/runner"
)

type envOptions struct {
	repo, config           string
	json                   bool
	instance               int
	upTimeout, downTimeout time.Duration
	unusedFor              time.Duration
	set                    func(name string) bool
	badFlags               string
	notices                io.Writer
}

func newEnvCmd(stdout, stderr io.Writer) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "env",
		Short: "Start, stop and list instances of the environment that stay up between runs",
		Long: `Starts an instance of the environment that proctor.yaml's environment scripts define and leaves
it up, so proctor run --reuse-instance N runs against it as often as needed, and stops it again.
The scripts run exactly as proctor run runs them: the same instance numbers, folders, variables,
logs and recovery of an instance whose last run never ran down. See docs/guides/environments.md.`,
		Args: noArgs,
		RunE: parentHelp(stderr),
	}
	cmd.AddCommand(newEnvUpCmd(stdout, stderr), newEnvDownCmd(stdout, stderr), newEnvStatusCmd(stdout, stderr), newEnvCleanCmd(stdout, stderr))
	return cmd
}

func envFlags(cmd *cobra.Command, o *envOptions) {
	f := cmd.Flags()
	f.StringVarP(&o.repo, "repo", "r", ".", "repository folder")
	addConfigFlag(f, &o.config, "")
	f.BoolVar(&o.json, "json", false, "write machine-readable JSON")
}

type envReport struct {
	Command   string            `json:"command"`
	Result    string            `json:"result"`
	ExitCode  int               `json:"exit_code"`
	Aborted   bool              `json:"aborted,omitempty"`
	Errors    []string          `json:"errors,omitempty"`
	Instances *instancesDoc     `json:"instances,omitempty"`
	Status    *[]envStatusEntry `json:"status,omitempty"`
	Checkouts *[]checkoutEntry  `json:"checkouts,omitempty"`
	Removed   *[]checkoutEntry  `json:"removed,omitempty"`
}

type envStatusEntry struct {
	Index        int    `json:"index"`
	Name         string `json:"name"`
	KeptSince    string `json:"kept_since,omitempty"`
	Checkout     string `json:"checkout,omitempty"`
	ThisCheckout bool   `json:"this_checkout,omitempty"`
	KeptProblem  string `json:"kept_problem,omitempty"`
	LeftUp       bool   `json:"left_up,omitempty"`
	InUse        bool   `json:"in_use,omitempty"`
}

type lineRecorder struct {
	w     io.Writer
	lines []string
	part  []byte
}

func (l *lineRecorder) Write(p []byte) (int, error) {
	l.part = append(l.part, p...)
	for {
		i := bytes.IndexByte(l.part, '\n')
		if i < 0 {
			break
		}
		l.lines = append(l.lines, string(l.part[:i]))
		l.part = l.part[i+1:]
	}
	return l.w.Write(p)
}

func envEmit(command string, asJSON bool, stdout, stderr io.Writer, run func(out, errw io.Writer, rep *envReport) int) int {
	rep := &envReport{Command: command}
	if !asJSON {
		return run(stdout, stderr, rep)
	}
	rec := &lineRecorder{w: stderr}
	code := run(io.Discard, rec, rep)
	rep.ExitCode, rep.Result = code, resultName(code)
	for _, l := range rec.lines {
		rep.Errors = append(rep.Errors, strings.TrimPrefix(l, "proctor "+command+": "))
	}
	if rep.Instances != nil {
		for k := range rep.Instances.Runs {
			if rep.Instances.Runs[k].Specifications == nil {
				rep.Instances.Runs[k].Specifications = []string{}
			}
		}
	}
	return writeJSON(stdout, stderr, "proctor "+command, rep, code)
}

func newEnvUpCmd(stdout, stderr io.Writer) *cobra.Command {
	var o envOptions
	cmd := &cobra.Command{
		Use:   "up",
		Short: "Start one instance of the environment and leave it up",
		Example: `  proctor env up
  proctor env up --instance 2`,
		Args:        noArgs,
		Annotations: map[string]string{refusesFlagValuesItself: "env up"},
		RunE: func(cmd *cobra.Command, args []string) error {
			o.set, o.badFlags, o.notices = cmd.Flags().Changed, badFlagValues(cmd), stderr
			return exitWith(envUp(o, stdout, stderr))
		},
	}
	envFlags(cmd, &o)
	f := cmd.Flags()
	f.IntVar(&o.instance, "instance", 0, "the instance number to start, from 1 to 64 (default: the lowest one no run holds and no instance kept up uses)")
	f.DurationVar(&o.upTimeout, "up-timeout", defaultUpTimeout, "time limit for each of the prepare and up scripts")
	f.DurationVar(&o.downTimeout, "down-timeout", defaultDownTimeout, "time limit for the down script, run when up fails or to recover an instance whose last run never ran down")
	return cmd
}

func newEnvDownCmd(stdout, stderr io.Writer) *cobra.Command {
	var o envOptions
	cmd := &cobra.Command{
		Use:   "down",
		Short: "Stop instances that proctor env up left up",
		Example: `  proctor env down
  proctor env down --instance 2`,
		Args:        noArgs,
		Annotations: map[string]string{refusesFlagValuesItself: "env down"},
		RunE: func(cmd *cobra.Command, args []string) error {
			o.set, o.badFlags = cmd.Flags().Changed, badFlagValues(cmd)
			return exitWith(envEmit("env down", o.json, stdout, stderr, func(out, errw io.Writer, rep *envReport) int { return envDown(o, rep, out, errw) }))
		},
	}
	envFlags(cmd, &o)
	f := cmd.Flags()
	f.IntVar(&o.instance, "instance", 0, "the instance to stop (default: every instance this checkout keeps up)")
	f.DurationVar(&o.downTimeout, "down-timeout", defaultDownTimeout, "time limit for each down script")
	return cmd
}

func newEnvStatusCmd(stdout, stderr io.Writer) *cobra.Command {
	var o envOptions
	cmd := &cobra.Command{
		Use:   "status",
		Short: "List the project's instances that are up, and what its checkouts keep on disk",
		Long: `Lists the project's instances that are kept up, left up by a run that never ran its down, or
held by a run, and the folder each checkout of the project keeps under
$TMPDIR/proctor-instances, with its size and when it was last used. proctor env clean removes
the unused ones.`,
		Args:        noArgs,
		Annotations: map[string]string{refusesFlagValuesItself: "env status"},
		RunE: func(cmd *cobra.Command, args []string) error {
			o.badFlags = badFlagValues(cmd)
			return exitWith(envEmit("env status", o.json, stdout, stderr, func(out, errw io.Writer, rep *envReport) int { return envStatus(o, rep, out, errw) }))
		},
	}
	envFlags(cmd, &o)
	return cmd
}

type envSite struct {
	rep     *integrity.Report
	repoDir string
	place   envPlace
	scripts envScripts
}

func openEnvSite(ctx context.Context, o envOptions, what string, stderr io.Writer) (*envSite, int) {
	refuse := func(code int, msg string) (*envSite, int) {
		fmt.Fprintf(stderr, "proctor env %s: %s\n", what, safe(msg))
		return nil, code
	}
	if err := lifecycle.Supported(); err != nil {
		return refuse(exitInvalid, err.Error())
	}
	repo, err := gitrepo.Open(ctx, o.repo)
	if err != nil {
		return refuse(openCode(err), openRefusal(err))
	}
	defer closeRepo(repo, "proctor env "+what, stderr)
	rep := integrity.LoadConfig(integrity.WorkTreeSource{Root: repo.Dir()}, o.config)
	if rep.Config == nil {
		for _, f := range rep.Findings {
			fmt.Fprintf(stderr, "proctor env %s: %s %s\n", what, f.Rule, safe(strings.TrimPrefix(f.Path+": ", ": ")+f.Message))
		}
		return nil, runner.WorseExit(rep.ExitCode(), exitInvalid)
	}
	var bad []string
	for _, f := range rep.Findings {
		if f.Rule == "ENV-01" || f.Rule == "ENV-08" {
			bad = append(bad, f.Rule+": "+strings.TrimPrefix(f.Path+": ", ": ")+f.Message)
		}
	}
	if len(bad) > 0 {
		return refuse(exitInvalid, strings.Join(bad, "; "))
	}
	place, where, err := openEnvPlace(ctx, rep.Config.InstancePrefix(), repo.Dir())
	if err != nil {
		return refuse(pathErrorCode(err), where+err.Error())
	}
	return &envSite{rep: rep, repoDir: repo.Dir(), place: place, scripts: localScripts(rep, repo.Dir())}, exitOK
}

func envUp(o envOptions, stdout, stderr io.Writer) int {
	ctx, stop := interruptContext(stdout, stderr)
	defer stop()
	kept := 0
	code := envEmit("env up", o.json, stdout, stderr, func(out, errw io.Writer, rep *envReport) int {
		code := envUpIn(ctx, o, rep, out, errw)
		if rep.Instances != nil && rep.Instances.Runs[0].Kept {
			kept = rep.Instances.Runs[0].Index
			return code
		}
		if ctx.Err() == nil {
			return code
		}
		rep.Aborted = true
		fmt.Fprint(out, "ABORTED          proctor env up was interrupted (SIGINT, SIGTERM, SIGHUP or SIGPIPE), so the instance isn't kept up\n")
		return runner.WorseExit(code, exitError)
	})
	if kept == 0 || !unwritten(stdout, stderr) {
		return code
	}
	fmt.Fprintf(stderr, "proctor env up: its output can't be written, so instance %d isn't kept up\n", kept)
	down := envOptions{repo: o.repo, config: o.config, instance: kept, downTimeout: o.downTimeout, set: func(name string) bool { return name == "instance" }}
	return runner.WorseExit(exitError, envDownIn(context.WithoutCancel(ctx), down, &envReport{}, io.Discard, stderr))
}

func envUpIn(ctx context.Context, o envOptions, rep *envReport, stdout, stderr io.Writer) int {
	if o.badFlags != "" {
		fmt.Fprintln(stderr, "proctor env up: "+safe(o.badFlags))
		return exitInvalid
	}
	if o.set("instance") {
		if msg := instanceFlagRefusal("instance", o.instance); msg != "" {
			fmt.Fprintln(stderr, "proctor env up: "+msg)
			return exitInvalid
		}
	}
	site, code := openEnvSite(ctx, o, "up", stderr)
	if site == nil {
		return code
	}
	base := site.place.base
	limit := site.rep.Config.Environment.MaxInstances()
	var slots *lifecycle.Slots
	var err error
	if o.set("instance") && o.instance > limit {
		fmt.Fprintln(stderr, "proctor env up: "+instanceLimitRefusal(fmt.Sprintf("--instance %d is out of range", o.instance), safe(site.rep.ConfigPath), limit, fmt.Sprintf(", so its numbers are 1 to %d", limit), "give one of them"))
		return exitInvalid
	}
	if o.set("instance") {
		var busy bool
		slots, busy, err = acquireSlot(ctx, base, o.instance, o.notices)
		switch {
		case err != nil:
			fmt.Fprintf(stderr, "proctor env up: instance slots: %s\n", safe(err.Error()))
			return exitError
		case busy:
			fmt.Fprintf(stderr, "proctor env up: instance %d is in use by a run of this project; wait for it, or start another number\n", o.instance)
			return exitError
		}
		if keptAt(base)(o.instance) {
			slots.Release()
			fmt.Fprintf(stderr, "proctor env up: instance %d is already up; run against it with proctor run --reuse-instance %d, or stop it with proctor env down --instance %d (%s)\n", o.instance, o.instance, o.instance, keptRule)
			return exitInvalid
		}
	} else {
		var code int
		var msg string
		if slots, code, msg = takeSlots(ctx, base, slotRequest{who: "proctor env up", need: "an instance kept up needs a free instance number", config: site.rep.ConfigPath, limit: limit, count: exactly(1)}, o.notices); slots == nil {
			fmt.Fprintln(stderr, "proctor env up: "+safe(msg))
			return code
		}
	}
	defer slots.Release()
	if err := site.place.startRun(slots); err != nil {
		fmt.Fprintf(stderr, "proctor env up: the run's folder: %s\n", safe(err.Error()))
		return pathErrorCode(err)
	}
	doc := &instancesDoc{Runs: make([]instanceRun, 1)}
	rep.Instances = doc
	l := site.place.life(site.scripts, slots.Indexes[0], 1, &doc.Runs[0])
	hidden := runner.SensitiveValues(os.Environ())
	scrub := runner.NewSharedScrub()
	show := func(code int) int {
		doc.finish(scrub)
		writeInstanceLines(stdout, doc)
		return code
	}
	if leftUp(l.home) {
		if err := l.recoverDown(ctx, o.downTimeout, hidden); err != nil {
			fmt.Fprintf(stderr, "proctor env up: instance folder: %s\n", safe(err.Error()))
			return pathErrorCode(err)
		}
	} else if err := homeFolder(l.home, l.in.Dir, ""); err != nil {
		fmt.Fprintf(stderr, "proctor env up: instance folder: %s\n", safe(err.Error()))
		return pathErrorCode(err)
	}
	doc.Prepare, _, doc.PrepareProblem = site.place.prepare(ctx, site.scripts, 1, o.upTimeout, hidden, waitingForPrepare("proctor env up", o.notices))
	if doc.PrepareProblem != "" {
		l.run.Problem = "not started, because the prepare script failed"
		return show(exitError)
	}
	code, why := l.startUp(ctx, o.upTimeout, hidden)
	down := func(code int, why string) int {
		l.run.Problem, l.run.code = why, code
		if dwhy := l.stopDown(ctx, o.downTimeout, hidden); dwhy != "" {
			l.run.Problem += "; " + dwhy
			code = runner.WorseExit(code, exitError)
		}
		return show(code)
	}
	if l.run.Up == nil {
		l.run.Problem, l.run.code = why, code
		return show(code)
	}
	if why != "" {
		return down(code, why)
	}
	if _, err := lifecycle.ReadEnvFile(l.envFile); err != nil {
		return down(exitError, "PROCTOR_ENV_FILE, as the up script left it: "+err.Error())
	}
	b, err := readBinding(l.in.Text(site.scripts.binding))
	if err != nil {
		return down(exitInvalid, err.Error())
	}
	l.run.Target = b.Environment
	if err := l.keepUp(site.rep.ConfigPath); err != nil {
		return down(exitError, err.Error())
	}
	doc.finish(scrub)
	writeInstanceLines(stdout, doc)
	cflag := configFlag(o.config)
	fmt.Fprintf(stdout, "Configuration:   %s\n", safe(site.rep.ConfigPath))
	fmt.Fprintf(stdout, "Folder:          %s (its logs and state)\n", safe(lifecycle.ShownPath(l.home)))
	fmt.Fprintf(stdout, "Binding:         %s\n", safe(lifecycle.ShownPath(l.in.Text(site.scripts.binding))))
	fmt.Fprintf(stdout, "Validate:        proctor validate --reuse-instance %d%s\n", l.in.Index, cflag)
	fmt.Fprintf(stdout, "Run:             proctor run --reuse-instance %d%s\n", l.in.Index, cflag)
	fmt.Fprintf(stdout, "Stop:            proctor env down --instance %d%s\n", l.in.Index, cflag)
	return exitOK
}

func envDown(o envOptions, rep *envReport, stdout, stderr io.Writer) int {
	ctx, stop := interruptContext()
	defer stop()
	return envDownIn(ctx, o, rep, stdout, stderr)
}

func envDownIn(ctx context.Context, o envOptions, rep *envReport, stdout, stderr io.Writer) int {
	if o.badFlags != "" {
		fmt.Fprintln(stderr, "proctor env down: "+safe(o.badFlags))
		return exitInvalid
	}
	if o.set("instance") {
		if msg := instanceFlagRefusal("instance", o.instance); msg != "" {
			fmt.Fprintln(stderr, "proctor env down: "+msg)
			return exitInvalid
		}
	}
	site, code := openEnvSite(ctx, o, "down", stderr)
	if site == nil {
		return code
	}
	base := site.place.base
	rep.Instances = &instancesDoc{Runs: []instanceRun{}}
	var targets, unread []int
	if o.set("instance") {
		home := slotHome(base, o.instance)
		if !keptAt(base)(o.instance) && !leftUp(home) {
			fmt.Fprintf(stderr, "proctor env down: instance %d isn't up; proctor env status lists the instances that are (%s)\n", o.instance, keptRule)
			return exitInvalid
		}
		targets = []int{o.instance}
	} else {
		for i := 1; i <= model.MaxSlots; i++ {
			k, err := readKept(slotHome(base, i))
			switch {
			case err == nil && k.Checkout == site.repoDir:
				targets = append(targets, i)
			case err != nil && !errors.Is(err, fs.ErrNotExist):
				unread = append(unread, i)
				fmt.Fprintf(stderr, "proctor env down: instance %d is kept up, but its record can't be read, so whether this checkout started it is unknown: %s; if it did, stop it with proctor env down --instance %d%s\n", i, safe(err.Error()), i, configFlag(o.config))
			}
		}
		if len(targets) == 0 && len(unread) > 0 {
			return exitError
		}
		if len(targets) == 0 {
			fmt.Fprintln(stdout, "No instance of this checkout is kept up.")
			return exitOK
		}
	}
	worst := exitOK
	if len(unread) > 0 {
		worst = exitError
	}
	hidden := runner.SensitiveValues(os.Environ())
	scrub := runner.NewSharedScrub()
	for _, i := range targets {
		slots, busy, err := lifecycle.AcquireSlot(ctx, base, i)
		switch {
		case err != nil:
			fmt.Fprintf(stderr, "proctor env down: instance slots: %s\n", safe(err.Error()))
			worst = runner.WorseExit(worst, exitError)
			continue
		case busy:
			fmt.Fprintf(stderr, "proctor env down: instance %d is in use by a run of this project; wait for it to finish\n", i)
			worst = runner.WorseExit(worst, exitError)
			continue
		}
		home := slotHome(base, i)
		doc := &instancesDoc{Runs: make([]instanceRun, 1)}
		l := site.place.life(site.scripts, i, 1, &doc.Runs[0])
		group, err := lifecycle.HoldGroup()
		if err != nil {
			slots.Release()
			fmt.Fprintf(stderr, "proctor env down: %s\n", safe(err.Error()))
			worst = runner.WorseExit(worst, exitError)
			continue
		}
		l.group = group
		dropped := dropKept(home)
		why := l.stopDown(ctx, o.downTimeout, hidden)
		if dropped != nil {
			why = strings.TrimPrefix(why+"; "+dropped.Error(), "; ")
		}
		if why != "" {
			l.run.Problem = why
			worst = runner.WorseExit(worst, exitError)
		}
		slots.Release()
		doc.finish(scrub)
		writeInstanceLines(stdout, doc)
		rep.Instances.Runs = append(rep.Instances.Runs, doc.Runs...)
	}
	return worst
}

func envStatus(o envOptions, rep *envReport, stdout, stderr io.Writer) int {
	ctx, stop := interruptContext(stdout, stderr)
	defer stop()
	if o.badFlags != "" {
		fmt.Fprintln(stderr, "proctor env status: "+safe(o.badFlags))
		return exitInvalid
	}
	site, code := openEnvSite(ctx, o, "status", stderr)
	if site == nil {
		return code
	}
	rep.Status = &[]envStatusEntry{}
	base := site.place.base
	n := 0
	for i := 1; i <= model.MaxSlots; i++ {
		home := slotHome(base, i)
		if _, err := os.Lstat(home); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		var parts []string
		entry := envStatusEntry{Index: i, Name: model.NewInstance(site.scripts.prefix, i).Name}
		k, kerr := readKept(home)
		switch {
		case kerr == nil:
			here := ""
			if k.Checkout == site.repoDir {
				here = ", this checkout"
			}
			entry.KeptSince, entry.Checkout, entry.ThisCheckout = k.Since, lifecycle.ShownPath(k.Checkout), k.Checkout == site.repoDir
			parts = append(parts, fmt.Sprintf("kept up since %s, started from %s%s; run against it with proctor run --reuse-instance %d", k.Since, entry.Checkout, here, i))
		case !errors.Is(kerr, fs.ErrNotExist):
			entry.KeptProblem = kerr.Error()
			parts = append(parts, "kept up, but its record can't be read: "+kerr.Error())
		case leftUp(home):
			entry.LeftUp = true
			parts = append(parts, fmt.Sprintf("left up by a run or proctor env up that never ran down; the next one to take number %d runs down first, or proctor env down --instance %d does", i, i))
		}
		busy, err := lifecycle.SlotHeld(ctx, base, i)
		switch {
		case err != nil:
			fmt.Fprintf(stderr, "proctor env status: instance slots: %s\n", safe(err.Error()))
			code = exitError
		case busy:
			entry.InUse = true
			parts = append(parts, "in use by a run now")
		}
		if len(parts) == 0 {
			continue
		}
		n++
		*rep.Status = append(*rep.Status, entry)
		fmt.Fprintf(stdout, "Instance:        instance %d (%s); %s\n", i, safe(entry.Name), safe(strings.Join(parts, "; ")))
	}
	if n == 0 && code == exitOK {
		fmt.Fprintf(stdout, "No instance of %s is up.\n", safe(site.scripts.prefix))
	}
	folders := checkoutEntries(base, site.repoDir, func(path string, err error) {
		code = exitError
		fmt.Fprintf(stderr, "proctor env status: %s: %s\n", safe(lifecycle.ShownPath(path)), safe(err.Error()))
	})
	rep.Checkouts = &folders
	for _, e := range folders {
		fmt.Fprintf(stdout, "Checkout:        %s of %s\n", sizeText(e.Bytes), safe(e.text()))
	}
	return code
}
