package commands

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"proctor/internal/gitrepo"
	"proctor/internal/protdiff"
)

type diffOptions struct {
	common
	base, head, prHead string
	baseDir, headDir   string
	kind, kindSource   string
	workingTree, brief bool
	githubEvent        bool
	failOnWeakening    bool
	set                func(name string) bool
}

func newDiffCmd(stdout, stderr io.Writer) *cobra.Command {
	var o diffOptions
	cmd := &cobra.Command{
		Use:   "diff",
		Short: "List every changed protected file and scenario between two commits, two folders, or the base and the working tree, weakenings first",
		Example: `  proctor diff --base main --head HEAD
  proctor diff --head "$TEST_MERGE" --pr-head "$PR_HEAD" --json
  proctor diff --github-event --json
  proctor diff --base main --head HEAD --change-kind fix
  proctor diff --base-dir /tmp/before --head-dir /tmp/after
  proctor diff --base origin/main --working-tree --brief`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			o.set = cmd.Flags().Changed
			return exitWith(diff(o, stdout, stderr))
		},
	}
	addCommon(cmd, &o.common)
	cmd.Flags().StringVar(&o.base, "base", "", "base commit")
	cmd.Flags().StringVar(&o.head, "head", "", "head commit, or the test merge commit when --pr-head is given")
	cmd.Flags().StringVar(&o.prHead, "pr-head", "", "pull request head; makes --head a test merge whose first parent is the base")
	cmd.Flags().StringVar(&o.baseDir, "base-dir", "", "compare two folders instead of two commits: the folder holding the base's files, read without Git")
	cmd.Flags().StringVar(&o.headDir, "head-dir", "", "the folder holding the head's files, given with --base-dir")
	cmd.Flags().BoolVar(&o.workingTree, "working-tree", false, "compare the merge base of --base and HEAD with the working tree: uncommitted changes and untracked files that Git doesn't ignore")
	cmd.Flags().BoolVar(&o.brief, "brief", false, "print one PROCTOR WEAKENING line per weakening and a count line, or nothing when no protected file changed; for hooks")
	cmd.Flags().BoolVar(&o.failOnWeakening, "fail-on-weakening", false, "exit 1 when the comparison finds a weakening")
	cmd.Flags().BoolVar(&o.githubEvent, "github-event", false, "compare the checked-out commit, or --head, with the base this GitHub Actions job's event gives, with the change kind from a proctor: label, as proctor ci base and run --github-event read them; instead of --base, --pr-head, --change-kind and --change-kind-source")
	addChangeKind(cmd, &o.kind, &o.kindSource)
	return cmd
}

func diff(o diffOptions, stdout, stderr io.Writer) int {
	kindGiven, sourceGiven := o.set("change-kind"), o.set("change-kind-source")
	if o.githubEvent {
		code := diffEvent(&o, stderr)
		if code != exitOK {
			return code
		}
		kindGiven, sourceGiven = o.kind != "", o.kind != ""
	}
	c, base, head, prHead := o.common, o.base, o.head, o.prHead
	folders := o.baseDir != "" || o.headDir != ""
	if folders && (o.baseDir == "" || o.headDir == "" || head != "" || base != "" || prHead != "" || o.workingTree) ||
		o.workingTree && (base == "" || head != "" || prHead != "") ||
		!folders && !o.workingTree && (head == "" || (base == "") == (prHead == "")) {
		fmt.Fprintln(stderr, "proctor diff: give --head and exactly one of --base or --pr-head, or --base-dir and --head-dir without them, or --base and --working-tree without the others")
		return exitInvalid
	}
	if o.brief && c.json {
		fmt.Fprintln(stderr, "proctor diff: --brief and --json are two output forms; give one")
		return exitInvalid
	}
	kind, err := protdiff.ParseKind(o.kind, kindGiven, o.kindSource, sourceGiven)
	if err != nil {
		fmt.Fprintf(stderr, "proctor diff: CHG-01: %s\n", safe(err.Error()))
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
			fmt.Fprintf(stderr, "proctor: %s\n", safe(err.Error()))
			return exitInvalid
		}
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
	if err != nil {
		return diffError(stdout, stderr, c.json, err)
	}
	if err := kind.Check(src, res, c.config); err != nil {
		return diffError(stdout, stderr, c.json, err)
	}
	code := exitOK
	switch {
	case len(kind.Mismatches) > 0:
		code = exitIntegrity
	case o.failOnWeakening && len(res.Weakenings) > 0:
		code = exitFailed
	}
	if c.json {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{"result": resultName(code), "exit_code": code, "protected_changes": res.Count(), "weakenings": len(res.Weakenings), "change_kind": kind, "diff": res})
		return code
	}
	if o.brief {
		writeBrief(stdout, res, kind, c.config, o)
		return code
	}
	fmt.Fprintf(stdout, "PROCTOR DIFF\n\nBase: %s\nHead: %s\nChange kind: %s\n\n", safe(res.Base), safe(res.Head), changeKindLine(kind))
	if res.Count() == 0 {
		fmt.Fprintln(stdout, "Protected changes against base: none")
		return code
	}
	if len(res.Weakenings) > 0 {
		fmt.Fprintln(stdout, "Weakenings (review these first):")
		for _, wk := range res.Weakenings {
			line := fmt.Sprintf("  %-20s %s: %s", safe(wk.Kind), safe(weakeningPlace(wk, c.config)), safe(wk.Detail))
			if wk.AssertionsLost > 0 {
				line += fmt.Sprintf(" (%d assertion(s) lost)", wk.AssertionsLost)
			}
			fmt.Fprintln(stdout, line)
			for _, ch := range wk.Changes {
				fmt.Fprintln(stdout, "      "+safe(ch))
			}
		}
		fmt.Fprintln(stdout)
	}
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
			line := fmt.Sprintf("  %-9s %s  %s", safe(s.Change), safe(s.ID), safe(s.File))
			if s.FromFile != "" {
				line += " (from " + safe(s.FromFile) + ")"
				if s.Modified {
					line += ", modified"
				}
			}
			fmt.Fprintln(stdout, line)
		}
	}
	if len(res.Added) > 0 {
		fmt.Fprintln(stdout, "\nAdded steps (read what each one asserts):")
		for _, a := range res.Added {
			fmt.Fprintln(stdout, "  "+safe(addedLine(a)))
		}
	}
	if len(res.Information) > 0 {
		fmt.Fprintln(stdout, "\nInformation (not weakenings):")
		for _, in := range res.Information {
			fmt.Fprintf(stdout, "  %-24s %s: %s\n", safe(in.Kind), safe(in.Scenario), safe(in.Detail))
		}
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
			fmt.Fprintf(stdout, "  %s %s %s: %s -> %s\n", safe(e.Scenario), safe(e.Step), safe(e.What), safe(e.From), safe(e.To))
		}
	}
	if len(res.Moves) > 0 {
		fmt.Fprintln(stdout, "\nMoved assertions (not lost):")
		for _, m := range res.Moves {
			line := fmt.Sprintf("  assertion_moved %s %s -> %s: %s", safe(m.Scenario), safe(m.FromStep), safe(m.ToStep), safe(m.Assertion))
			if m.Value != "" {
				line += " " + safe(m.Value)
			}
			fmt.Fprintln(stdout, line)
		}
	}
	for _, u := range res.Unparsed {
		fmt.Fprintf(stdout, "  scenarios not compared (file doesn't parse on one side): %s\n", safe(u))
	}
	fmt.Fprintf(stdout, "\nProtected changes against base: %d (approval required)\n", res.Count())
	writeKindMismatches(stdout, kind)
	return code
}

const briefDetailLimit = 160

func writeBrief(w io.Writer, res *protdiff.Result, kind *protdiff.KindCheck, config string, o diffOptions) {
	if res.Count() == 0 && len(kind.Mismatches) == 0 {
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
		line += ": " + string(detail) + ". Restore it, or say why in the pull request: a code owner must approve it."
		fmt.Fprintln(w, safe(line))
	}
	for _, m := range kind.Mismatches {
		fmt.Fprintln(w, safe(fmt.Sprintf("PROCTOR CHANGE KIND: %s: %s; take it out of the change, or claim the kind that fits it (CHG-02)", m.Place, m.Reason)))
	}
	for _, in := range res.Information {
		fmt.Fprintln(w, safe(fmt.Sprintf("PROCTOR NOTE: %s: %s: %s.", in.Scenario, in.Kind, in.Detail)))
	}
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

func shortID(oid string) string {
	if len(oid) > 12 {
		return oid[:12]
	}
	return oid
}

func addChangeKind(cmd *cobra.Command, kind, source *string) {
	cmd.Flags().StringVar(kind, "change-kind", "", "the kind of change the author claims: refactor, docs, fix or feature; a refactor or docs change fails on any protected change and a fix on anything but added scenarios and assertions (CHG-02)")
	cmd.Flags().StringVar(source, "change-kind-source", protdiff.KindFromFlag, "where --change-kind came from, recorded in the report: flag, or label when the workflow mapped a proctor:<kind> pull request label")
}

func changeKindLine(k *protdiff.KindCheck) string {
	if k.Source == protdiff.KindFromNone {
		return k.Kind
	}
	return safe(k.Kind) + " (" + safe(k.SourceText()) + ")"
}

func writeKindMismatches(w io.Writer, k *protdiff.KindCheck) {
	if len(k.Mismatches) == 0 {
		return
	}
	fmt.Fprintf(w, "\nChange kind %s doesn't match the protected changes (CHG-02: %s): %d mismatch(es); take each out of the change, or, if the change really is of another kind, claim that kind\n", safe(k.Kind), safe(k.Rule), len(k.Mismatches))
	for _, m := range k.Mismatches {
		fmt.Fprintf(w, "  %s: %s\n", safe(m.Place), safe(m.Reason))
	}
}

const int08Fix = "; check that this clone has both commits (fetch-depth: 0 in CI), and that the folders compared hold only files, folders and links"

func diffError(stdout, stderr io.Writer, asJSON bool, err error) int {
	if asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{"result": "integrity_violation", "exit_code": exitIntegrity, "error": err.Error() + int08Fix})
	} else {
		fmt.Fprintf(stderr, "proctor diff: integrity violation (INT-08): %s%s\n", safe(err.Error()), int08Fix)
	}
	return exitIntegrity
}

func diffBaseError(stdout, stderr io.Writer, asJSON bool, err error) int {
	if asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{"result": "integrity_violation", "exit_code": exitIntegrity, "error": "INT-09: " + err.Error()})
	} else {
		fmt.Fprintf(stderr, "proctor diff: integrity violation (INT-09): %s\n", safe(err.Error()))
	}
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
	for _, name := range []string{"base", "pr-head", "base-dir", "head-dir", "working-tree", "change-kind", "change-kind-source"} {
		if o.set(name) {
			fmt.Fprintf(stderr, "proctor diff: MODE-07: --github-event takes the commits and the change kind from the event; don't give --%s with it\n", name)
			return exitInvalid
		}
	}
	ev, err := readGitHubEvent()
	if err == nil {
		o.kind, err = ev.changeKind()
		o.kindSource = protdiff.KindFromLabel
	}
	if err != nil {
		fmt.Fprintf(stderr, "proctor diff: %s\n", safe(err.Error()))
		return eventExit(err)
	}
	repo, err := gitrepo.Open(o.repo)
	if err != nil {
		fmt.Fprintf(stderr, "proctor: %s\n", safe(err.Error()))
		return exitInvalid
	}
	if o.head == "" {
		o.head = "HEAD"
	}
	head, err := repo.ResolveCommit(o.head)
	if err == nil {
		o.head = head
		o.base, o.prHead, err = ev.commits(repo, head)
		if o.prHead != "" {
			o.base = ""
		}
	} else {
		err = eventFail("INT-09", "%v", err)
	}
	if err != nil {
		fmt.Fprintf(stderr, "proctor diff: %s\n", safe(err.Error()))
		return eventExit(err)
	}
	return exitOK
}
