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

func protectedReport(report, top, root string, extra []string) (string, error) {
	abs, err := filepath.Abs(report)
	if err != nil {
		return "", err
	}
	tail := []string{filepath.Base(abs)}
	dir := filepath.Dir(abs)
	for {
		_, err := os.Lstat(dir)
		if err == nil {
			break
		}
		up := filepath.Dir(dir)
		if !errors.Is(err, fs.ErrNotExist) || up == dir {
			return "", err
		}
		tail = append([]string{filepath.Base(dir)}, tail...)
		dir = up
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	tfi, err := os.Stat(top)
	if err != nil {
		return "", err
	}
	parts, inside := below(real, tfi)
	if !inside {
		return "", nil
	}
	parts = append(parts, tail...)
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

func screenReport(who, report, repoArg, config string, stderr io.Writer) (string, string) {
	if report == "" {
		return "", ""
	}
	if err := checkReportPath(report); err != nil {
		return "", "--report " + err.Error()
	}
	if integrity.ConfigPathProblem(config) != "" {
		return "", ""
	}
	repo, err := gitrepo.Open(repoArg)
	if err != nil {
		return "", ""
	}
	defer closeRepo(repo, who, stderr)
	if msg := reportInProtected(report, repo.Dir(), path.Dir(config), config, nil); msg != "" {
		return "", msg
	}
	return report, ""
}

func reportInProtected(report, repoDir, root, config string, extra []string) string {
	top, err := repoRoot(repoDir)
	if err != nil {
		return "--report " + report + ": the repository's folder: " + err.Error()
	}
	rel, err := protectedReport(report, top, root, extra)
	switch {
	case err != nil:
		return "--report " + report + ": " + err.Error()
	case rel == "":
		return ""
	}
	where := ""
	if rel != filepath.ToSlash(filepath.Clean(report)) {
		where = " (" + rel + " from the repository's top level)"
	}
	return fmt.Sprintf("--report %s%s is inside the protected paths of %s; a report is written outside them, so a run never changes the files it checks and its report can't be committed among them: give a path outside them, such as one outside the repository", report, where, config)
}

func loadedReportRefusal(report, repoDir string, rep *integrity.Report) string {
	if report == "" || rep == nil || rep.ProtectedRoot == "" {
		return ""
	}
	var extra []string
	if rep.Config != nil {
		extra = rep.Config.ProtectedPaths
	}
	return reportInProtected(report, repoDir, rep.ProtectedRoot, rep.ConfigPath, extra)
}
