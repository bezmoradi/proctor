package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"proctor/internal/github"
	"proctor/internal/integrity"
	"proctor/internal/toolpath"
)

const proctorRepo = "bezmoradi/proctor"

const githubAPI = "https://api.github.com"

const updateWait = 2 * time.Second

const updateCacheFor = 24 * time.Hour

const updateCacheLimit = 4096

var checkedCommands = map[string]bool{"validate": true, "diff": true, "run": true}

type updateCheck struct {
	started time.Time
	result  chan string
	problem string
	config  string
	repo    string
}

func ciVariable() string {
	for _, name := range []string{"CI", "GITHUB_ACTIONS"} {
		if _, set := os.LookupEnv(name); set {
			return name
		}
	}
	return ""
}

func wantsUpdateCheck(cmd *cobra.Command) bool {
	if !checkedCommands[cmd.Name()] || cmd.Parent() == nil || cmd.Parent().Parent() != nil {
		return false
	}
	if a, err := cmd.Flags().GetBool("authoritative"); err == nil && a {
		return false
	}
	if _, off := os.LookupEnv("PROCTOR_NO_UPDATE_CHECK"); off || ciVariable() != "" {
		return false
	}
	_, ok := parseVersion(Version)
	return ok && Version != devVersion
}

func (u *updateCheck) start(cmd *cobra.Command, top string) {
	u.repo = top
	if u.repo == "" {
		u.repo, _ = cmd.Flags().GetString("repo")
	}
	u.config, _ = cmd.Flags().GetString("config")
	u.started = time.Now()
	u.result = make(chan string, 1)
	c := openUpdateCache()
	u.problem = c.problem
	known := c.entry.Latest
	if c.fresh(u.started) {
		u.result <- newerThanRunning(known)
		return
	}
	c.save(u.started, known)
	go func() {
		latest, answered := latestRelease()
		if !answered {
			u.result <- newerThanRunning(known)
			return
		}
		c.save(time.Now(), latest)
		u.result <- newerThanRunning(latest)
	}()
}

func (u *updateCheck) report(w io.Writer) {
	if u.result == nil {
		return
	}
	if u.problem != "" {
		fmt.Fprintf(w, "\nproctor: the update check doesn't keep its answer, so it asks GitHub on each command: %s. Remove it, or set PROCTOR_NO_UPDATE_CHECK=1.\n", safe(u.problem))
	}
	if latest := u.latest(); latest != "" {
		to := integrity.SeriesOf(latest).From
		project, declared := u.declaredSeries()
		switch {
		case declared && to.Before(project):
			return
		case declared && project.Before(to):
			fmt.Fprintf(w, "\nproctor %s is available (you have %s), and it refuses %s, which is written for %s: moving to %s needs the edits listed under Breaking changes in %s, and requires.proctor set to %q. Then update:\n", latest, Version, safe(u.config), project, to, integrity.BreakingNotes(project, to), to.String())
		default:
			fmt.Fprintf(w, "\nproctor %s is available (you have %s). To update:\n", latest, Version)
		}
		fmt.Fprintf(w, "  curl -fsSL https://github.com/%s/releases/latest/download/install.sh | %ssh\nSet PROCTOR_NO_UPDATE_CHECK=1 to stop this check.\n", proctorRepo, installDirPrefix())
	}
}

func (u *updateCheck) latest() string {
	select {
	case latest := <-u.result:
		return latest
	case <-time.After(updateWait - time.Since(u.started)):
	}
	select {
	case latest := <-u.result:
		return latest
	default:
		return ""
	}
}

func (u *updateCheck) declaredSeries() (integrity.Series, bool) {
	if u.config == "" || filepath.IsAbs(u.config) {
		return integrity.Series{}, false
	}
	f, err := os.OpenFile(filepath.Join(u.repo, u.config), os.O_RDONLY|nonBlock, 0)
	if err != nil {
		return integrity.Series{}, false
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return integrity.Series{}, false
	}
	data, err := io.ReadAll(io.LimitReader(f, 1<<20))
	if err != nil {
		return integrity.Series{}, false
	}
	return integrity.DeclaredSeries(data)
}

func updateSource() string {
	return githubAPI + "/repos/" + proctorRepo + "/releases/latest"
}

type updateCache struct {
	path    string
	problem string
	entry   updateEntry
}

type updateEntry struct {
	Source  string    `json:"source"`
	Checked time.Time `json:"checked"`
	Latest  string    `json:"latest"`
}

func openUpdateCache() *updateCache {
	base, err := os.UserCacheDir()
	if err != nil || !filepath.IsAbs(base) {
		return &updateCache{}
	}
	dir := filepath.Join(base, "proctor")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return &updateCache{}
	}
	if fi, err := os.Stat(dir); err != nil {
		return &updateCache{}
	} else if p := foreignEntry(dir, fi, true); p != "" {
		return &updateCache{problem: p}
	}
	c := &updateCache{path: filepath.Join(dir, "update-check.json")}
	fi, err := os.Lstat(c.path)
	if errors.Is(err, fs.ErrNotExist) {
		return c
	}
	if err != nil {
		return &updateCache{}
	}
	if p := foreignEntry(c.path, fi, false); p != "" {
		return &updateCache{problem: p}
	}
	f, err := os.OpenFile(c.path, os.O_RDONLY|noFollow|nonBlock, 0)
	if err != nil {
		return &updateCache{}
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !os.SameFile(fi, st) {
		return &updateCache{}
	}
	data, err := io.ReadAll(io.LimitReader(f, updateCacheLimit+1))
	if err != nil || len(data) > updateCacheLimit {
		return c
	}
	var e updateEntry
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(&e) != nil || e.Source != updateSource() || !validTag(e.Latest) {
		return c
	}
	c.entry = e
	return c
}

func foreignEntry(path string, fi fs.FileInfo, dir bool) string {
	switch {
	case fi.Mode()&fs.ModeSymlink != 0:
		return path + " is a symbolic link"
	case dir && !fi.IsDir():
		return path + " isn't a folder"
	case !dir && !fi.Mode().IsRegular():
		return path + " isn't a regular file"
	case !ownedByMe(fi):
		return path + " belongs to another user"
	}
	return ""
}

func validTag(tag string) bool {
	return tag == "" || strings.HasPrefix(tag, "v") && versionPattern.MatchString(tag)
}

func (c *updateCache) fresh(now time.Time) bool {
	if c.entry.Source == "" || c.entry.Checked.After(now) {
		return false
	}
	return now.Sub(c.entry.Checked) < updateCacheFor
}

func (c *updateCache) save(checked time.Time, latest string) {
	if c.path == "" {
		return
	}
	data, err := json.Marshal(updateEntry{Source: updateSource(), Checked: checked.UTC(), Latest: latest})
	if err != nil {
		return
	}
	_ = writePrivate(c.path, append(data, '\n'))
}

func newerThanRunning(tag string) string {
	if tag == "" || !isNewer(tag, Version) {
		return ""
	}
	return strings.TrimPrefix(tag, "v")
}

func installDirPrefix() string {
	dir, err := toolpath.OwnFolder()
	if err != nil {
		return ""
	}
	if !filepath.IsAbs(dir) || safe(dir) != dir {
		return ""
	}
	return "PROCTOR_INSTALL_DIR='" + strings.ReplaceAll(dir, "'", `'\''`) + "' "
}

func latestRelease() (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), updateWait)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, updateSource(), nil)
	if err != nil {
		return "", false
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "proctor/"+Version)
	res, err := github.Client(updateWait).Do(req)
	if err != nil {
		return "", false
	}
	defer func() { _ = res.Body.Close() }()
	switch res.StatusCode {
	case http.StatusNotFound:
		return "", true
	case http.StatusOK:
	default:
		return "", false
	}
	var info struct {
		TagName    string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&info); err != nil {
		return "", false
	}
	if info.Draft || info.Prerelease || info.TagName == "" || !validTag(info.TagName) {
		return "", true
	}
	return info.TagName, true
}

var versionPattern = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)(-[0-9A-Za-z.-]+)?$`)

type version struct {
	core [3]int
	pre  string
}

func parseVersion(s string) (version, bool) {
	m := versionPattern.FindStringSubmatch(s)
	if m == nil {
		return version{}, false
	}
	var v version
	for i := range 3 {
		n, err := strconv.Atoi(m[i+1])
		if err != nil {
			return version{}, false
		}
		v.core[i] = n
	}
	v.pre = strings.TrimPrefix(m[4], "-")
	return v, true
}

func isNewer(a, b string) bool {
	va, okA := parseVersion(a)
	vb, okB := parseVersion(b)
	if !okA || !okB || va.pre != "" {
		return false
	}
	for i := range 3 {
		if va.core[i] != vb.core[i] {
			return va.core[i] > vb.core[i]
		}
	}
	return vb.pre != "" && !integrity.BuiltAfterItsRelease(b)
}
