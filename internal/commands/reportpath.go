package commands

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"

	"proctor/internal/gitrepo"
	"proctor/internal/integrity"
)

func reportParts(ph physicalPath, top string) ([]string, bool, error) {
	dir, tail := ph.existing, ph.missing
	if len(tail) == 0 {
		dir, tail = filepath.Dir(dir), []string{filepath.Base(dir)}
	}
	tfi, err := os.Stat(top)
	if err != nil {
		return nil, false, err
	}
	parts, inside := below(dir, tfi)
	if !inside {
		return nil, false, nil
	}
	return append(parts, tail...), true, nil
}

func protectedReport(ph physicalPath, top, root string, extra []string) (string, error) {
	parts, inside, err := reportParts(ph, top)
	if err != nil || !inside {
		return "", err
	}
	exact := 0
	for cur := top; exact < len(parts); exact++ {
		name, found, err := nameOnDisk(cur, parts[exact])
		if err != nil {
			return "", err
		}
		if !found {
			break
		}
		parts[exact] = name
		cur = filepath.Join(cur, name)
	}
	if !integrity.ProtectedParts(parts, exact, root, extra) {
		return "", nil
	}
	return path.Join(parts...), nil
}

func nameOnDisk(dir, name string) (string, bool, error) {
	fi, err := os.Lstat(filepath.Join(dir, name))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", false, nil
	case err != nil:
		return "", false, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", false, err
	}
	for _, e := range entries {
		if e.Name() == name {
			return name, true, nil
		}
	}
	for _, e := range entries {
		if efi, err := os.Lstat(filepath.Join(dir, e.Name())); err == nil && os.SameFile(efi, fi) {
			return e.Name(), true, nil
		}
	}
	return "", false, fmt.Errorf("%s is in %s under no name that folder lists", name, dir)
}

type reportTarget struct {
	given, path, withheld string
}

func (t reportTarget) noteWithheld(who string, stderr io.Writer) {
	if t.withheld != "" {
		fmt.Fprintf(stderr, "%s: no report written to %s: %s\n", who, safe(t.given), safe(t.withheld))
	}
}

type protection struct {
	top, root, config string
	extra             []string
	unknown           string
}

func worktreeProtection(who, repoArg, config string, configKnown bool, report physicalPath, stderr io.Writer) (protection, error) {
	repo, err := gitrepo.Open(repoArg)
	unknown := ""
	if err != nil {
		folder := report.existing
		if len(report.missing) == 0 {
			folder = filepath.Dir(folder)
		}
		if repo, err = gitrepo.Open(folder); err != nil {
			return protection{}, nil
		}
		unknown = "-r " + repoArg + " isn't a folder in a Git repository"
	}
	defer closeRepo(repo, who, stderr)
	top, err := repoRoot(repo.Dir())
	if err != nil {
		return protection{}, fmt.Errorf("the repository's folder: %w", err)
	}
	p := protection{top: top, config: config, unknown: unknown}
	switch {
	case p.unknown != "":
	case !configKnown:
		p.unknown = "Proctor couldn't tell which proctor.yaml to read"
	case integrity.ConfigPathProblem(config) != "":
		p.unknown = "-c " + config + " isn't the path of a proctor.yaml in a folder of its own"
	default:
		p.fromReport(integrity.LoadConfig(integrity.WorkTreeSource{Root: repo.Dir()}, config))
	}
	return p, nil
}

func (p *protection) fromReport(rep *integrity.Report) {
	if rep.ProtectedRoot == "" || rep.Config == nil {
		p.unknown = "the configuration " + p.config + " didn't load"
		return
	}
	p.root, p.extra = rep.ProtectedRoot, rep.Config.ProtectedPaths
}

func (p protection) judge(t *reportTarget, ph physicalPath) string {
	if p.top == "" {
		return ""
	}
	if p.unknown != "" {
		_, inside, err := reportParts(ph, p.top)
		switch {
		case err != nil:
			return "--report " + t.given + ": " + err.Error()
		case inside:
			t.withheld = "it is inside the repository, and Proctor couldn't read the protected paths (" + p.unknown + "), so it can't show that the report would be outside them; give a path outside the repository"
			t.path = ""
		}
		return ""
	}
	rel, err := protectedReport(ph, p.top, p.root, p.extra)
	switch {
	case err != nil:
		return "--report " + t.given + ": " + err.Error()
	case rel == "":
		return ""
	}
	t.path = ""
	where := ""
	if rel != filepath.ToSlash(filepath.Clean(t.given)) {
		where = " (" + rel + " from the repository's top level)"
	}
	return fmt.Sprintf("--report %s%s is inside the protected paths of %s; a report is written outside them, so a run never changes the files it checks and its report can't be committed among them: give a path outside them, such as one outside the repository", t.given, where, p.config)
}

func screenReport(who, given, repoArg, config string, configKnown bool, stderr io.Writer) (reportTarget, string) {
	t := reportTarget{given: given}
	if given == "" {
		return t, ""
	}
	ph, err := resolvePhysical(given)
	if err != nil {
		return t, "--report " + given + ": " + err.Error()
	}
	p, err := worktreeProtection(who, repoArg, config, configKnown, ph, stderr)
	if err != nil {
		return t, "--report " + given + ": " + err.Error()
	}
	if msg := p.judge(&t, ph); msg != "" {
		return t, msg
	}
	target, err := checkReportPath(given, ph)
	if err != nil {
		t.withheld = ""
		return t, "--report " + err.Error()
	}
	if t.withheld == "" {
		t.path = target
	}
	return t, ""
}

func commitReportRefusal(t *reportTarget, repoDir string, rep *integrity.Report) string {
	if t.path == "" || rep == nil {
		return ""
	}
	ph, err := resolvePhysical(t.path)
	if err != nil {
		t.path = ""
		return "--report " + t.given + ": " + err.Error()
	}
	top, err := repoRoot(repoDir)
	if err != nil {
		t.path = ""
		return "--report " + t.given + ": the repository's folder: " + err.Error()
	}
	p := protection{top: top, config: rep.ConfigPath}
	p.fromReport(rep)
	return p.judge(t, ph)
}
