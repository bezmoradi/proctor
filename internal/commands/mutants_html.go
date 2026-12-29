package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/spf13/cobra"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/gitrepo"
	"proctor/internal/mutate"
	"proctor/internal/mutreport"
)

type mutantsHTMLOptions struct {
	out, coverage string
	force         bool
}

const maxMutateReport = 512 << 20

func newMutantsCmd(stdout, stderr io.Writer) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "mutants",
		Short: "Draw proctor mutate's report as HTML pages",
		Args:  noArgs,
		RunE:  parentHelp(stderr),
	}
	cmd.AddCommand(newMutantsHTMLCmd(stdout, stderr))
	return cmd
}

func newMutantsHTMLCmd(stdout, stderr io.Writer) *cobra.Command {
	var o mutantsHTMLOptions
	cmd := &cobra.Command{
		Use:   "html REPORT --out DIR",
		Short: "Draw proctor mutate's JSON report as HTML pages",
		Long: `Draws the JSON report proctor mutate --report wrote as HTML pages: a summary, and each mutated
file's source with its mutants.`,
		Example: `  proctor mutants html /tmp/mutate.json --out /tmp/mutate-html
  proctor mutants html /tmp/mutate.json --out /tmp/mutate-html --coverage /tmp/cover.txt --force`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return exitWith(mutantsHTMLRun(o, args, stdout, stderr))
		},
	}
	f := cmd.Flags()
	f.StringVar(&o.out, "out", "", "the folder to write the pages to, outside the repository; new or empty unless --force (required)")
	f.StringVar(&o.coverage, "coverage", "", "a Go coverage profile in text form; lines the specifications never ran are greyed")
	f.BoolVar(&o.force, "force", false, "write into a folder that isn't empty, replacing an earlier report's pages in it")
	return cmd
}

func mutantsHTMLRun(o mutantsHTMLOptions, args []string, stdout, stderr io.Writer) int {
	refuse := func(code int, msg string) int {
		fmt.Fprintln(stderr, "proctor mutants html: "+safe(msg))
		return code
	}
	if len(args) != 1 || o.out == "" {
		return refuse(exitInvalid, "give the JSON report proctor mutate --report wrote, and --out, the folder for the pages: proctor mutants html REPORT --out DIR")
	}
	from := args[0]
	doc, err := readMutateReport(from)
	if err != nil {
		return refuse(exitInvalid, err.Error())
	}
	ctx, stop := interruptContext(stdout, stderr)
	defer stop()
	repo, err := gitrepo.Open(ctx, doc.Provenance.Repository)
	if err != nil {
		return refuse(openCode(err), fmt.Sprintf("the report's repository %s can't be opened: %v", doc.Provenance.Repository, err))
	}
	defer closeRepo(repo, "proctor mutants html", stderr)
	root, err := filepath.EvalSymlinks(repo.Dir())
	if err != nil {
		return refuse(exitInvalid, err.Error())
	}
	out, err := htmlOutDir(ctx, o.out, root, o.force)
	if err != nil {
		return refuse(openCode(err), "--out "+err.Error())
	}
	files, err := repo.WorkingPaths()
	if err != nil {
		return refuse(exitError, err.Error())
	}
	if ctx.Err() != nil {
		return refuse(exitError, interruptedMsg)
	}
	stop()
	sources, err := readMutatedSources(root, files, doc.Mutants)
	if err != nil {
		return refuse(exitInvalid, err.Error())
	}
	var warnings []string
	var cov mutreport.Coverage
	if o.coverage != "" {
		c, err := mutreport.ReadCoverage(o.coverage, root, files)
		if err != nil {
			return refuse(exitInvalid, err.Error())
		}
		if n := c.Unmatched(); n > 0 {
			warning := fmt.Sprintf("%d files named in the coverage profile aren't files of the repository; they were ignored", n)
			if n == 1 {
				warning = "1 file named in the coverage profile isn't a file of the repository; it was ignored"
			}
			warnings = append(warnings, warning)
		}
		cov = c
	}
	run := mutreport.Run{
		ProctorVersion: doc.Provenance.ProctorVersion, RenderedBy: Version, Repository: root,
		Config: doc.Provenance.Config, MutantsFile: doc.Provenance.Mutants,
		StartedAt: doc.Provenance.StartedAt, EndedAt: doc.Provenance.EndedAt, DurationMS: doc.Provenance.DurationMS,
		Result: doc.Result, ExitCode: doc.ExitCode, Stopped: doc.Stopped, Baseline: resultLine(doc.Baseline) + baselineScope(doc.Selected), Coverage: o.coverage,
		Scenarios: doc.Selected.Scenarios, KilledByOnly: doc.Selected.KilledByOnly,
	}
	pages, err := mutreport.Render(mutreport.Input{Run: run, Mutants: doc.Mutants, Sources: sources, Coverage: cov})
	if err != nil {
		if _, ok := errors.AsType[*mutreport.StaleError](err); ok {
			return refuse(exitError, err.Error())
		}
		return refuse(exitError, "drawing the pages: "+err.Error())
	}
	inputs := []string{from}
	if o.coverage != "" {
		inputs = append(inputs, o.coverage)
	}
	for _, p := range pages {
		target, shown := filepath.Join(out, p.Name), filepath.Join(o.out, p.Name)
		if err := refuseNonRegular(shown, target); err != nil {
			return refuse(exitInvalid, err.Error())
		}
		for _, in := range inputs {
			if sameFile(target, in) {
				return refuse(exitInvalid, fmt.Sprintf("%s would overwrite the input %s; choose another --out", shown, in))
			}
		}
	}
	if err := os.Mkdir(out, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return refuse(exitError, err.Error())
	}
	if fi, err := os.Lstat(out); err != nil || !fi.IsDir() {
		return refuse(exitError, fmt.Sprintf("--out %s isn't a folder any more", o.out))
	}
	if err := removeOldPages(out, pages); err != nil {
		return refuse(exitError, "removing an earlier report's pages: "+err.Error())
	}
	for _, p := range pages {
		if err := writePrivate(filepath.Join(out, p.Name), p.Data); err != nil {
			return refuse(exitError, "writing the pages: "+err.Error())
		}
	}
	for _, w := range warnings {
		fmt.Fprintln(stderr, "proctor mutants html: warning: "+safe(w))
	}
	fmt.Fprintf(stdout, "Wrote %s (%s) to %s; open %s\n", plural.Count(len(pages), "file"), plural.Count(len(pages)-1, "file page"), safe(o.out), safe(filepath.Join(o.out, "index.html")))
	return exitOK
}

var filePage = regexp.MustCompile(`^file-[0-9]{4,}\.html$`)

func removeOldPages(dir string, pages []mutreport.Page) error {
	keep := map[string]bool{}
	for _, p := range pages {
		keep[p.Name] = true
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !e.Type().IsRegular() || !filePage.MatchString(e.Name()) || keep[e.Name()] {
			continue
		}
		if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

func readMutateReport(p string) (*mutateDoc, error) {
	f, err := openReport(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxMutateReport+1))
	if err != nil {
		return nil, fmt.Errorf("%s: %v", p, err)
	}
	if len(data) > maxMutateReport {
		return nil, fmt.Errorf("%s is over %d MiB, too large for a report of proctor mutate", p, maxMutateReport>>20)
	}
	notReport := func(why string) error {
		return fmt.Errorf("%s isn't a report of proctor mutate: %s", p, why)
	}
	var doc mutateDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, notReport(jsonProblem(err))
	}
	if doc.Command != "mutate" || doc.Outcome == nil || doc.Mutants == nil || doc.Counts == nil {
		return nil, notReport("it has no \"command\": \"mutate\" with a mutants list and counts (a refused run's report has only its errors)")
	}
	if doc.Provenance.Repository == "" {
		return nil, fmt.Errorf("%s has no provenance.repository and no edits for its mutants: it was written by a Proctor older than the HTML report; rerun proctor mutate with this build", p)
	}
	if !filepath.IsAbs(doc.Provenance.Repository) {
		return nil, notReport("its provenance.repository isn't an absolute path")
	}
	counts := map[mutate.Verdict]int{}
	for _, m := range doc.Mutants {
		if !mutreport.Known(m.Verdict) {
			return nil, notReport(fmt.Sprintf("mutant %s has the verdict %q, which isn't one proctor mutate gives", m.ID, m.Verdict))
		}
		if len(m.Edits) == 0 {
			return nil, fmt.Errorf("%s: mutant %s has no edits: the report was written by a Proctor older than the HTML report; rerun proctor mutate with this build", p, m.ID)
		}
		for _, e := range m.Edits {
			if !mutreport.CleanPath(e.File) {
				return nil, notReport(fmt.Sprintf("mutant %s edits %q, which isn't a clean repository-relative path", m.ID, e.File))
			}
		}
		counts[m.Verdict]++
	}
	for v, n := range doc.Counts {
		if counts[v] != n {
			return nil, notReport(fmt.Sprintf("its counts say %d %s, but its mutants list has %d", n, v, counts[v]))
		}
	}
	for v, n := range counts {
		if doc.Counts[v] != n {
			return nil, notReport(fmt.Sprintf("its counts say %d %s, but its mutants list has %d", doc.Counts[v], v, n))
		}
	}
	return &doc, nil
}

func htmlOutDir(ctx context.Context, p, root string, force bool) (string, error) {
	real, inside, err := outsideFolder(ctx, p, root, force, "or --force to replace an earlier report's pages in it")
	if err != nil {
		return "", err
	}
	if inside {
		return "", fmt.Errorf("%s is inside the repository the report names (%s); the pages hold its source code, which shouldn't land in a commit, so write them outside it", p, root)
	}
	return real, nil
}

func outsideFolder(ctx context.Context, p, root string, force bool, forceHint string) (string, bool, error) {
	ph, err := resolvePhysical(p)
	if err != nil {
		return "", false, fmt.Errorf("%s: %w", p, err)
	}
	target, _, err := ph.target(p)
	if err != nil {
		return "", false, fmt.Errorf("%s: %w", p, err)
	}
	fi, err := os.Lstat(target)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return "", false, fmt.Errorf("%s: %w", p, pathCause(err))
	case fi.Mode()&fs.ModeSymlink != 0:
		return "", false, fmt.Errorf("%s is a symbolic link; give a real folder, new or empty", p)
	case !fi.IsDir():
		return "", false, fmt.Errorf("%s isn't a folder", p)
	default:
		entries, err := os.ReadDir(target)
		if err != nil {
			return "", false, fmt.Errorf("%s: %w", p, pathCause(err))
		}
		if len(entries) > 0 && !force {
			hint := ""
			if forceHint != "" {
				hint = ", " + forceHint
			}
			return "", false, fmt.Errorf("%s isn't empty (%s); give a new or empty folder%s", p, entryCount(len(entries)), hint)
		}
	}
	inside, err := screenOutputFolder(ctx, p, ph, root, false)
	return target, inside, err
}

func readMutatedSources(root string, files []string, ms []mutate.Result) (map[string]string, error) {
	listed := map[string]bool{}
	for _, f := range files {
		listed[f] = true
	}
	out := map[string]string{}
	for _, f := range mutreport.Files(ms) {
		if !listed[f] {
			continue
		}
		full := filepath.Join(root, filepath.FromSlash(f))
		fi, err := os.Lstat(full)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		real, err := filepath.EvalSymlinks(full)
		if err != nil {
			return nil, err
		}
		if r, err := filepath.Rel(root, real); err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
			return nil, fmt.Errorf("%s resolves to %s, outside the repository; Proctor reads only the repository's own files", f, real)
		}
		data, err := os.ReadFile(full)
		if err != nil {
			return nil, err
		}
		out[f] = string(data)
	}
	return out, nil
}

func sameFile(a, b string) bool {
	fa, err := os.Stat(a)
	if err != nil {
		return false
	}
	fb, err := os.Stat(b)
	if err != nil {
		return false
	}
	return os.SameFile(fa, fb)
}
