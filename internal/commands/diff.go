package commands

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"proctor/internal/gitrepo"
	"proctor/internal/integrity"
	"proctor/internal/protdiff"
)

type diffOptions struct {
	common
	base, head, prHead string
	baseDir, headDir   string
	workingTree, brief bool
	githubEvent        bool
	set                func(name string) bool
}

func newDiffCmd(stdout, stderr io.Writer) *cobra.Command {
	var o diffOptions
	cmd := &cobra.Command{
		Use:   "diff",
		Short: "List every changed protected file and scenario between two commits, two folders, or the base and the working tree, weakenings first",
		Example: `  proctor diff --base main
  proctor diff --head "$TEST_MERGE" --pr-head "$PR_HEAD" --json
  proctor diff --github-event --json
  proctor diff --base-dir /tmp/before --head-dir /tmp/after
  proctor diff --base origin/main --working-tree --brief`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			o.set = cmd.Flags().Changed
			return exitWith(diff(o, stdout, stderr))
		},
	}
	addCommon(cmd, &o.common)
	cmd.Flags().StringVar(&o.base, "base", "", "the base commit, whose protected files the head's are compared with; instead of --pr-head")
	cmd.Flags().StringVar(&o.head, "head", "", "the head commit, or GitHub's test merge commit when --pr-head is given; HEAD when not given")
	cmd.Flags().StringVar(&o.prHead, "pr-head", "", "the pull request head, instead of --base: --head is then GitHub's test merge of it, whose first parent is the base it is compared with")
	cmd.Flags().StringVar(&o.baseDir, "base-dir", "", "compare two folders instead of two commits: the folder holding the base's files, read without Git")
	cmd.Flags().StringVar(&o.headDir, "head-dir", "", "the folder holding the head's files, given with --base-dir")
	cmd.Flags().BoolVar(&o.workingTree, "working-tree", false, "compare the merge base of --base and HEAD with the working tree: uncommitted changes and untracked files that Git doesn't ignore")
	cmd.Flags().BoolVar(&o.brief, "brief", false, "print one PROCTOR WEAKENING line per weakening, one PROCTOR NOTE line per piece of information and a count line, only the notes when no protected file changed, or nothing when there is neither; for hooks")
	cmd.Flags().BoolVar(&o.githubEvent, "github-event", false, "compare the checked-out commit, or --head, with the base this GitHub Actions job's event gives, as run --github-event reads them; instead of --base and --pr-head")
	return cmd
}

func diff(o diffOptions, stdout, stderr io.Writer) int {
	if o.githubEvent {
		if code := diffEvent(&o, stderr); code != exitOK {
			return code
		}
	}
	folders := o.baseDir != "" || o.headDir != ""
	if msg := diffModeProblem(o, folders); msg != "" {
		fmt.Fprintln(stderr, "proctor diff: "+msg)
		return exitInvalid
	}
	if !folders && !o.workingTree && o.head == "" {
		o.head = "HEAD"
	}
	c, base, head, prHead := o.common, o.base, o.head, o.prHead
	if folders && o.set("repo") {
		fmt.Fprintln(stderr, "proctor diff: -r names a Git repository, and --base-dir and --head-dir are read without Git; drop -r, and give --config the configuration's path inside each folder")
		return exitInvalid
	}
	if o.brief && c.json {
		fmt.Fprintln(stderr, "proctor diff: --brief and --json are two output forms; give one")
		return exitInvalid
	}
	if msg := integrity.ConfigPathProblem(c.config); msg != "" {
		fmt.Fprintf(stderr, "proctor diff: MODE-01: %s\n", safe(msg))
		return exitInvalid
	}
	var src protdiff.Source
	if folders {
		dirs := protdiff.NewFolders()
		for _, d := range []string{o.baseDir, o.headDir} {
			if _, err := dirs.ResolveCommit(d); err != nil {
				fmt.Fprintf(stderr, "proctor diff: %s\n", safe(err.Error()))
				return exitInvalid
			}
		}
		src, base, head = dirs, o.baseDir, o.headDir
	} else {
		repo, err := gitrepo.Open(c.repo)
		if err != nil {
			fmt.Fprintf(stderr, "proctor diff: %s, or compare two folders with --base-dir and --head-dir\n", safe(openRefusal(err)))
			return exitInvalid
		}
		defer closeRepo(repo, "proctor diff", stderr)
		switch {
		case o.workingTree:
			if base, err = protdiff.MergeBase(repo, base, "HEAD"); err != nil {
				return diffBaseError(stdout, stderr, c.json, err)
			}
			head = protdiff.WorkingTree
		case prHead != "":
			base, err = protdiff.BaseForTestMerge(repo, head, prHead)
			if err != nil {
				return diffBaseError(stdout, stderr, c.json, err)
			}
		default:
			if err := protdiff.CheckMergeBase(repo, base, head); err != nil {
				return diffBaseError(stdout, stderr, c.json, err)
			}
		}
		src = repo
		if o.workingTree {
			src = protdiff.NewWorktree(repo, c.config)
		}
	}
	res, err := protdiff.Compute(src, base, head, c.config)
	var refused *protdiff.RequiresError
	var missing *protdiff.MissingConfigError
	switch {
	case errors.As(err, &refused):
		return diffRequires(stdout, stderr, c.json, refused)
	case errors.As(err, &missing):
		return diffMissingConfig(stdout, stderr, c.json, missing)
	case err != nil:
		return diffError(stdout, stderr, c.json, folders, err)
	}
	if c.json {
		return writeJSON(stdout, stderr, "proctor diff", map[string]any{"result": resultName(exitOK), "exit_code": exitOK, "protected_changes": res.Count(), "weakenings": len(res.Weakenings), "diff": res}, exitOK)
	}
	if o.brief {
		writeBrief(stdout, res, c.config, o)
		return exitOK
	}
	fmt.Fprintf(stdout, "PROCTOR DIFF\n\nConfiguration: %s\nBase: %s\nHead: %s\n\n", safe(c.config), safe(res.Base), safe(res.Head))
	if res.Count() == 0 {
		writeWeakenings(stdout, res.Weakenings, c.config)
		if len(res.Information) > 0 {
			writeInformation(stdout, res.Information)
			fmt.Fprintln(stdout)
		}
		fmt.Fprintln(stdout, "Protected changes against base: none")
		return exitOK
	}
	writeWeakenings(stdout, res.Weakenings, c.config)
	if len(res.Files) > 0 {
		fmt.Fprintln(stdout, "Changed files:")
	}
	for _, f := range res.Files {
		line := fmt.Sprintf("  %-9s %s", safe(f.Change), safe(f.Path))
		if f.From != "" {
			line += " (from " + safe(f.From) + ")"
		}
		if f.OldMode != "" || f.NewMode != "" {
			line += fmt.Sprintf(" [mode %s -> %s]", safe(orDash(f.OldMode)), safe(orDash(f.NewMode)))
		}
		fmt.Fprintln(stdout, line+"  approval required")
	}
	if len(res.Scenarios) > 0 {
		fmt.Fprintln(stdout, "\nScenarios:")
		for _, s := range res.Scenarios {
			fmt.Fprintln(stdout, "  "+safe(scenarioLine(s)))
		}
	}
	if len(res.Added) > 0 {
		fmt.Fprintln(stdout, "\nAdded steps (read what each one asserts):")
		for _, a := range res.Added {
			fmt.Fprintln(stdout, "  "+safe(addedLine(a)))
		}
	}
	if len(res.Information) > 0 {
		fmt.Fprintln(stdout)
		writeInformation(stdout, res.Information)
	}
	if len(res.Drivers) > 0 {
		fmt.Fprintln(stdout, "\nDrivers:")
		for _, d := range res.Drivers {
			fmt.Fprintf(stdout, "  %-20s driver %s: %s\n", safe(d.Kind), safe(d.Driver), safe(d.Detail))
		}
	}
	if len(res.Expectations) > 0 {
		fmt.Fprintln(stdout, "\nChanged actions and expectations:")
		for _, e := range res.Expectations {
			fmt.Fprintln(stdout, "  "+safe(expectationLine(e)))
		}
	}
	if len(res.Moves) > 0 {
		fmt.Fprintln(stdout, "\nMoved assertions (not lost):")
		for _, m := range res.Moves {
			fmt.Fprintln(stdout, "  "+safe(moveLine(m)))
		}
	}
	fmt.Fprintf(stdout, "\nProtected changes against base: %d (approval required)\n", res.Count())
	return exitOK
}

const diffModes = "--base REV or --pr-head REV, with --head REV (HEAD when not given); --github-event; --base REV --working-tree; or --base-dir DIR --head-dir DIR"

func diffModeProblem(o diffOptions, folders bool) string {
	given := func(names ...string) string {
		var on []string
		for _, n := range names {
			if o.set(n) {
				on = append(on, "--"+n)
			}
		}
		return strings.Join(on, " and ")
	}
	switch {
	case folders && (o.baseDir == "" || o.headDir == ""):
		return "--base-dir and --head-dir compare two folders, so give both"
	case folders:
		if g := given("base", "head", "pr-head", "working-tree"); g != "" {
			return "--base-dir and --head-dir compare two folders, not commits; don't give " + g + " with them"
		}
	case o.workingTree && o.base == "":
		return "--working-tree compares the working tree with the merge base of --base and HEAD, so give --base"
	case o.workingTree:
		if g := given("head", "pr-head"); g != "" {
			return "--working-tree takes the working tree as the head; don't give " + g + " with it"
		}
	case o.base != "" && o.prHead != "":
		return "--base and --pr-head are two ways to find the base; give one"
	case o.base == "" && o.prHead == "":
		return "name what to compare: " + diffModes
	}
	return ""
}

const briefDetailLimit = 160

func writeWeakenings(w io.Writer, ws []protdiff.Weakening, config string) {
	if len(ws) == 0 {
		return
	}
	fmt.Fprintln(w, "Weakenings (review these first):")
	for _, wk := range ws {
		line := fmt.Sprintf("  %-20s %s: %s", safe(wk.Kind), safe(weakeningPlace(wk, config)), safe(wk.Detail))
		if wk.AssertionsLost > 0 {
			line += fmt.Sprintf(" (%d assertion(s) lost)", wk.AssertionsLost)
		}
		fmt.Fprintln(w, line)
		for _, ch := range wk.Changes {
			fmt.Fprintln(w, "      "+safe(ch))
		}
	}
	fmt.Fprintln(w)
}

func writeInformation(w io.Writer, info []protdiff.Information) {
	fmt.Fprintln(w, "Information (not weakenings):")
	for _, in := range info {
		fmt.Fprintf(w, "  %-24s %s: %s\n", safe(in.Kind), safe(in.Place()), safe(in.Detail))
	}
}

func writeBrief(w io.Writer, res *protdiff.Result, config string, o diffOptions) {
	if res.Count() == 0 && len(res.Weakenings) == 0 {
		writeNotes(w, res.Information)
		return
	}
	for _, wk := range res.Weakenings {
		line := "PROCTOR WEAKENING: " + wk.Place(config) + ": " + wk.Kind
		if wk.AssertionsLost > 0 {
			line += fmt.Sprintf(" (%d assertion(s) lost)", wk.AssertionsLost)
		}
		detail := []rune(strings.TrimRight(wk.Detail, ". "))
		if len(detail) > briefDetailLimit {
			detail = append(detail[:briefDetailLimit], []rune("…")...)
		}
		line += ": " + string(detail) + ". If the change wasn't meant, restore it; if it was, say why in the pull request: a code owner must approve it."
		fmt.Fprintln(w, safe(line))
	}
	writeNotes(w, res.Information)
	var where string
	switch {
	case o.workingTree:
		where = fmt.Sprintf("in the working tree since %s (merge base %s)", o.base, shortID(res.Base))
	case o.baseDir != "":
		where = fmt.Sprintf("in %s against %s", res.Head, res.Base)
	default:
		where = fmt.Sprintf("in %s against %s", shortID(res.Head), shortID(res.Base))
	}
	fmt.Fprintln(w, safe(fmt.Sprintf("PROCTOR: %d weakening(s), %d changed action(s) or expectation(s), %d added step(s), %d protected file(s) changed %s; a code owner must approve each, and proctor diff without --brief lists every change.", len(res.Weakenings), len(res.Expectations), len(res.Added), res.Count(), where)))
}

func writeNotes(w io.Writer, info []protdiff.Information) {
	for _, in := range info {
		fmt.Fprintln(w, safe(fmt.Sprintf("PROCTOR NOTE: %s: %s: %s.", in.Place(), in.Kind, in.Detail)))
	}
}

func shortID(oid string) string {
	if len(oid) > 12 {
		return oid[:12]
	}
	return oid
}

const gitReadFix = "; check that this clone holds both commits whole, and in CI check out with fetch-depth: 0"

func diffError(stdout, stderr io.Writer, asJSON, folders bool, err error) int {
	msg := err.Error()
	if !folders {
		msg += gitReadFix
	}
	if asJSON {
		return writeJSON(stdout, stderr, "proctor diff", map[string]any{"result": "integrity_violation", "exit_code": exitIntegrity, "error": "INT-08: " + msg}, exitIntegrity)
	}
	fmt.Fprintf(stderr, "proctor diff: INT-08: %s\n", safe(msg))
	return exitIntegrity
}

func diffMissingConfig(stdout, stderr io.Writer, asJSON bool, e *protdiff.MissingConfigError) int {
	if asJSON {
		return writeJSON(stdout, stderr, "proctor diff", map[string]any{"result": "integrity_violation", "exit_code": exitIntegrity, "error": "INT-01: " + e.Error()}, exitIntegrity)
	}
	fmt.Fprintf(stderr, "proctor diff: INT-01: %s\n", safe(e.Error()))
	return exitIntegrity
}

func diffRequires(stdout, stderr io.Writer, asJSON bool, e *protdiff.RequiresError) int {
	if asJSON {
		return writeJSON(stdout, stderr, "proctor diff", map[string]any{"result": resultName(exitInvalid), "exit_code": exitInvalid, "error": e.Error()}, exitInvalid)
	}
	for _, f := range e.Findings {
		fmt.Fprintf(stderr, "proctor diff: %s: %s: %s\n", f.Rule, safe(f.Path), safe(f.Message))
	}
	return exitInvalid
}

func diffBaseError(stdout, stderr io.Writer, asJSON bool, err error) int {
	rule := commitRule(err)
	if asJSON {
		return writeJSON(stdout, stderr, "proctor diff", map[string]any{"result": "integrity_violation", "exit_code": exitIntegrity, "error": rule + ": " + err.Error()}, exitIntegrity)
	}
	fmt.Fprintf(stderr, "proctor diff: %s: %s\n", rule, safe(err.Error()))
	return exitIntegrity
}

func weakeningPlace(wk protdiff.Weakening, config string) string {
	return wk.Place(config)
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

const shownWithLimit = 240

func addedLine(a protdiff.AddedStep) string {
	var line string
	switch {
	case a.Table != "" && a.Scenario == "":
		line = "table " + a.Table + " " + a.Phase + " " + a.Step
	case a.Table != "":
		line = "table " + a.Table + " case " + a.Scenario
	case a.Phase != "verification":
		line = a.Scenario + " " + a.Phase + " " + a.Step
	default:
		line = a.Scenario + " " + a.Step
	}
	line += ": " + a.Do
	if a.Identity != "" {
		who := a.Identity
		if a.Variant != "" {
			who += " variant " + a.Variant
		}
		line += " [" + who + "]"
	}
	if a.With != "" {
		with := []rune(a.With)
		if len(with) > shownWithLimit {
			with = append(with[:shownWithLimit], []rune("…")...)
		}
		line += " " + string(with)
	}
	if a.Timing != "" {
		line += ", " + a.Timing
	}
	if a.UnlessPassed != "" {
		line += ", unless_passed " + a.UnlessPassed
	}
	if len(a.Expect) == 0 {
		return line + " -> (no expectation)"
	}
	return line + " -> " + strings.Join(a.Expect, "; ")
}

func diffEvent(o *diffOptions, stderr io.Writer) int {
	for _, name := range []string{"base", "pr-head", "base-dir", "head-dir", "working-tree"} {
		if o.set(name) {
			fmt.Fprintf(stderr, "proctor diff: MODE-07: --github-event takes the commits from the event; don't give --%s with it\n", name)
			return exitInvalid
		}
	}
	ev, err := readGitHubEvent()
	if err != nil {
		fmt.Fprintf(stderr, "proctor diff: %s\n", safe(err.Error()))
		return eventExit(err)
	}
	repo, err := gitrepo.Open(o.repo)
	if err != nil {
		fmt.Fprintf(stderr, "proctor diff: %s\n", safe(openRefusal(err)))
		return exitInvalid
	}
	defer closeRepo(repo, "proctor diff", stderr)
	if o.head == "" {
		o.head = "HEAD"
	}
	head, err := repo.ResolveCommit(o.head)
	if err == nil {
		o.head = head
		headFlag := checkedOut
		if o.set("head") {
			headFlag = "--head"
		}
		o.base, o.prHead, err = ev.commits(repo, head, headFlag)
		if o.prHead != "" {
			o.base = ""
		}
	} else {
		err = eventFail(commitRule(err), "--head: %v", err)
	}
	if err != nil {
		fmt.Fprintf(stderr, "proctor diff: %s\n", safe(err.Error()))
		return eventExit(err)
	}
	return exitOK
}

func scenarioLine(s protdiff.ScenarioChange) string {
	line := fmt.Sprintf("%-9s %s  %s", s.Change, s.ID, s.File)
	if s.FromID != "" && s.Kept != nil && s.NotKept != nil {
		line += fmt.Sprintf(" (from %s: %d assertion(s) kept as they were, %d changed, moved or lost)", s.FromID, *s.Kept, *s.NotKept)
	}
	if s.FromFile != "" {
		line += " (from " + s.FromFile + ")"
		if s.Modified {
			line += ", modified"
		}
	}
	return line
}

func expectationLine(e protdiff.ExpectationChange) string {
	return fmt.Sprintf("%s %s: %s -> %s", strings.TrimSpace(e.Scenario+" "+e.Step), e.What, e.From, e.To)
}

func moveLine(m protdiff.AssertionMove) string {
	line := fmt.Sprintf("assertion_moved %s %s -> %s: %s", m.Scenario, m.FromStep, m.ToStep, m.Assertion)
	if m.Value != "" {
		line += " " + m.Value
	}
	return line
}
