package commands

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/lifecycle"
	"proctor/internal/workcopy"
)

const (
	littleSpace       = 5 << 30
	cleanUnusedFor    = 72 * time.Hour
	removalUnfinished = "whose removal hasn't finished"
	checkoutsRemain   = "proctor env clean removes those unused for 72h, and proctor env status lists them"
)

type checkoutEntry struct {
	Checkout     string `json:"checkout,omitempty"`
	Folder       string `json:"folder"`
	Bytes        int64  `json:"bytes"`
	LastUsed     string `json:"last_used,omitempty"`
	ThisCheckout bool   `json:"this_checkout,omitempty"`
	Gone         bool   `json:"gone,omitempty"`
	Problem      string `json:"problem,omitempty"`
}

func (e checkoutEntry) text() string {
	out := cmp.Or(e.Checkout, e.Folder)
	if e.LastUsed != "" {
		out += ", last used " + e.LastUsed
	}
	if e.Gone {
		out += ", which no longer exists"
	}
	if e.ThisCheckout {
		out += ", this checkout"
	}
	if e.Problem != "" {
		out += ", " + e.Problem
	}
	return out
}

func sizeText(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30))
	case n < 100<<10:
		return "under 0.1 MiB"
	}
	return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
}

func folderBytes(dir string) (int64, string) {
	var total int64
	problem := ""
	_ = filepath.WalkDir(dir, func(_ string, e fs.DirEntry, err error) error {
		if err == nil && e.Type().IsRegular() {
			var fi fs.FileInfo
			if fi, err = e.Info(); err == nil {
				total += fi.Size()
			}
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) && problem == "" {
			problem = "larger than that by what can't be read: " + err.Error()
		}
		if err != nil && e != nil && e.IsDir() {
			return fs.SkipDir
		}
		return nil
	})
	return total, problem
}

func checkoutAt(here, repoDir string) checkoutEntry {
	size, problem := folderBytes(here)
	if removingName.MatchString(filepath.Base(here)) {
		return checkoutEntry{Folder: lifecycle.ShownPath(here), Bytes: size, Problem: removalUnfinished}
	}
	path, err := recordedCheckout(here)
	if err != nil {
		return checkoutEntry{Folder: lifecycle.ShownPath(here), Bytes: size, Problem: "whose checkout can't be told, so Proctor never removes it: " + err.Error()}
	}
	_, gone := os.Lstat(path)
	e := checkoutEntry{Checkout: lifecycle.ShownPath(path), Folder: lifecycle.ShownPath(here), Bytes: size, Gone: errors.Is(gone, fs.ErrNotExist), Problem: problem}
	if root, err := repoRoot(repoDir); err == nil {
		e.ThisCheckout = path == root
	}
	if used, err := recordedLine(filepath.Join(here, checkoutLastUsed)); err == nil {
		e.LastUsed = used
	}
	return e
}

func checkoutEntries(base, repoDir string, warn func(string, error)) []checkoutEntry {
	list := []checkoutEntry{}
	dir := filepath.Join(base, checkoutsDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			warn(dir, err)
		}
		return list
	}
	for _, e := range entries {
		here := filepath.Join(dir, e.Name())
		if !e.IsDir() {
			continue
		}
		list = append(list, checkoutAt(here, repoDir))
	}
	return list
}

func warnLittleSpace(base string, notices io.Writer) {
	free, err := freeSpace(base)
	if err != nil || free >= littleSpace {
		return
	}
	var held int64
	folders := checkoutEntries(base, "", func(string, error) {})
	for _, e := range folders {
		held += e.Bytes
	}
	fmt.Fprintf(notices, "proctor: only %s is free on the disk of %s, where %s of this project %s %s: %s\n", sizeText(free), safe(lifecycle.ShownPath(base)),
		plural.Count(len(folders), "checkout"), plural.Word(len(folders), "keeps", "keep"), sizeText(held), checkoutsRemain)
}

func newEnvCleanCmd(stdout, stderr io.Writer) *cobra.Command {
	var o envOptions
	cmd := &cobra.Command{
		Use:   "clean",
		Short: "Remove what the project's unused checkouts keep in the temporary folder",
		Long: `Removes the folder that each other checkout of the project, such as a Git worktree, keeps
under $TMPDIR/proctor-instances for its prepare script, when that checkout is gone or nothing
used the folder for --unused-for. Its next run prepares afresh. A folder stays while a run uses
it or an instance still up belongs to it. proctor env status lists the folders with their sizes.`,
		Example: `  proctor env clean
  proctor env clean --unused-for 24h`,
		Args:        noArgs,
		Annotations: map[string]string{refusesFlagValuesItself: "env clean"},
		RunE: func(cmd *cobra.Command, args []string) error {
			o.badFlags = badFlagValues(cmd)
			return exitWith(envEmit("env clean", o.json, stdout, stderr, func(out, errw io.Writer, rep *envReport) int { return envClean(o, rep, out, errw) }))
		},
	}
	envFlags(cmd, &o)
	cmd.Flags().DurationVar(&o.unusedFor, "unused-for", cleanUnusedFor, "how long nothing used a checkout's folder before it is removed")
	return cmd
}

func envClean(o envOptions, rep *envReport, stdout, stderr io.Writer) int {
	ctx, stop := interruptContext(stdout, stderr)
	defer stop()
	if o.badFlags != "" {
		fmt.Fprintln(stderr, "proctor env clean: "+safe(o.badFlags))
		return exitInvalid
	}
	site, code := openEnvSite(ctx, o, "clean", stderr)
	if site == nil {
		return code
	}
	rep.Removed = &[]checkoutEntry{}
	warn := func(path string, err error) {
		code = exitError
		fmt.Fprintf(stderr, "proctor env clean: %s: %s\n", safe(lifecycle.ShownPath(path)), safe(err.Error()))
	}
	var freed int64
	for _, u := range unneededCheckouts(ctx, site.place.base, checkoutRule{unusedFor: o.unusedFor, sparesGoneIfUp: true}, warn) {
		size, problem := folderBytes(u.aside)
		u.entry.Bytes, u.entry.Problem = size, cmp.Or(u.entry.Problem, problem)
		if err := workcopy.RemoveTree(u.aside); err != nil {
			warn(u.aside, fmt.Errorf("%w; no run uses this folder, so remove it by hand", err))
			continue
		}
		freed += size
		*rep.Removed = append(*rep.Removed, u.entry)
		fmt.Fprintf(stdout, "Removed:         %s of %s\n", sizeText(size), safe(u.entry.text()))
	}
	if ctx.Err() != nil {
		rep.Aborted = true
		fmt.Fprintln(stderr, "proctor env clean: interrupted")
		return exitError
	}
	if n := len(*rep.Removed); n > 0 {
		fmt.Fprintf(stdout, "Freed %s from %s.\n", sizeText(freed), plural.Count(n, "checkout"))
	} else if code == exitOK {
		fmt.Fprintf(stdout, "Nothing to remove: no checkout's folder that could go was unused for %s.\n", duration.Format(o.unusedFor))
	}
	return code
}
