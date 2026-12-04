package integrity

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"proctor/internal/expr"
	"proctor/internal/gitrepo"
	"proctor/internal/model"
	"proctor/internal/strictyaml"
)

var idPattern = model.ID

var driverName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

var imageName = regexp.MustCompile(`^[a-z0-9][A-Za-z0-9._/:-]{0,254}$`)

var imageDigest = regexp.MustCompile(`^[a-z0-9][A-Za-z0-9._/:-]{0,254}@sha256:[0-9a-f]{64}$`)

var headerName = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]+$")

var identityTypes = map[string]bool{"none": true, "bearer": true}

var parkedDrivers = map[string]bool{"temporal": true, "logs": true}

var reservedNames = map[string]bool{"run": true, "secret": true, "row": true, "fill": true, "instance": true, "time": true, "hmac": true, "repeat": true, "fixture": true, "uuid": true}

type limits struct {
	minInterval time.Duration
	maxSamples  int
	maxWindow   time.Duration
	maxCall     time.Duration
}

var defaultLimits = limits{minInterval: 100 * time.Millisecond, maxSamples: 1000, maxWindow: 10 * time.Minute, maxCall: model.DefaultMaxCall}

func LoadConfig(src Source, configPath string) *Report {
	r := &Report{ConfigPath: configPath, Hashes: map[string]string{}, listed: map[string]bool{}, limits: defaultLimits, SpecIDs: map[string]string{}}
	if err := checkRelPath(configPath); err != nil {
		r.add(Invalid, "MODE-01", configPath, "configuration path: %v; give --config the path of proctor.yaml inside a folder of its own, such as proctor/proctor.yaml", err)
		return r
	}
	root := path.Dir(configPath)
	if root == "." {
		r.add(Invalid, "MODE-01", configPath, "proctor.yaml must sit inside a protected root directory, not at the repository root; move it into a folder of its own, such as proctor/proctor.yaml, and give --config that path")
		return r
	}
	r.ProtectedRoot = root

	if data, ok, err := src.ReadFile(configPath); err == nil && ok && !r.checkRunningBuild(configPath, data) {
		return r
	}
	var cfg model.Config
	if !r.decode(src, configPath, &cfg) {
		return r
	}
	r.Config = &cfg
	cfg.SetFiles(protectedFiles{src: src, root: root})
	if data, ok, err := src.ReadFile(configPath); err == nil && ok {
		r.checkNullAppLogs(data)
	}
	r.validateConfig(&cfg)
	if cs, ok := src.(*CommitSource); ok {
		r.checkDriverTree(&cfg, cs)
	}
	return r
}

func Load(src Source, configPath string) *Report {
	r := LoadConfig(src, configPath)
	if r.Config == nil {
		return r
	}
	cfg := r.Config
	root := r.ProtectedRoot
	if cfg.Manifest == "" {
		return r
	}
	if err := checkRelPath(cfg.Manifest); err != nil {
		r.add(Violation, "INT-01", configPath, "manifest path: %v; give manifest a clean path relative to %s/, such as manifest.yaml", err, root)
		return r
	}
	manifestPath := root + "/" + cfg.Manifest
	var man model.Manifest
	if !r.decode(src, manifestPath, &man) {
		return r
	}
	r.Manifest = &man
	if man.Version != 2 {
		r.add(Invalid, "INT-15", manifestPath, "version must be 2, got %d", man.Version)
	}
	if len(man.Specifications) == 0 {
		r.add(Violation, "INT-04", manifestPath, "the manifest lists no specifications; list at least one under specifications, each with an id and a path")
	}
	r.validatePlacement(&man, manifestPath)

	seenSpecID := map[string]bool{}
	seenScenario := map[string]string{}
	mark := len(r.Findings)
	for i, e := range man.Specifications {
		where := fmt.Sprintf("specifications[%d]", i)
		if !idPattern.MatchString(e.ID) {
			r.add(Invalid, "INT-02", manifestPath, "%s: invalid id %q; an id is a letter or digit, then up to 127 letters, digits, '.', '_' or '-'", where, e.ID)
		} else if seenSpecID[e.ID] {
			r.add(Invalid, "INT-02", manifestPath, "%s: duplicate specification id %q; give each specification an id of its own", where, e.ID)
		}
		seenSpecID[e.ID] = true
		if err := checkRelPath(e.Path); err != nil {
			r.add(Violation, "INT-01", manifestPath, "%s: %v; give the path relative to %s/, in clean form", where, err, root)
			continue
		}
		full := root + "/" + e.Path
		if r.listed[full] {
			r.add(Invalid, "INT-02", manifestPath, "%s: %s is listed twice; list each specification once", where, full)
			continue
		}
		r.listed[full] = true
		r.SpecIDs[full] = e.ID
		data, ok, err := src.ReadFile(full)
		if err != nil {
			r.add(Violation, "INT-07", full, "cannot read: %v; check its permissions, so the user who runs Proctor can read it%s", err, r.setIncomplete(full))
			continue
		}
		if !ok {
			r.add(Violation, "INT-01", full, "listed in the manifest but not found (paths must match byte for byte); fix the path in the manifest, or add the file%s", r.setIncomplete(full))
			continue
		}
		r.Hashes[full] = sha(data)
		var spec model.Spec
		if err := strictyaml.Decode(data, &spec); err != nil {
			r.add(Invalid, "INT-15", full, "%v%s%s", err, yamlFix(err), r.setIncomplete(full))
			continue
		}
		for _, pr := range spec.ExpandTables(strictyaml.Decode) {
			note := ""
			if pr.Rule == "INT-15" {
				note = r.setIncomplete(full)
			}
			r.add(Invalid, pr.Rule, full, "%s%s", pr.Message, note)
		}
		for _, pr := range spec.CanonicalPaths() {
			r.add(Invalid, pr.Rule, full, "%s", pr.Message)
		}
		sf := SpecFile{Path: full, Spec: &spec}
		r.Specs = append(r.Specs, sf)
		r.validateSpec(sf, cfg, seenScenario)
	}
	r.unreadFirst(mark)
	r.loadMutation(src, cfg)
	r.loadEnvironment(src, cfg)
	r.scanScripts(src, cfg)
	r.loadSimFiles(src, cfg)
	r.loadProtoFiles(src, cfg)
	r.checkScopeFilters(cfg)
	r.loadCoverage(src, cfg)
	r.loadApproved(src, cfg)
	r.checkUsedFeatures(cfg)
	return r
}

func (r *Report) decode(src Source, p string, v any) bool {
	data, ok, err := src.ReadFile(p)
	switch {
	case err != nil:
		r.add(Violation, "INT-07", p, "cannot read: %v; check its permissions, so the user who runs Proctor can read it", err)
		return false
	case !ok:
		r.add(Violation, "INT-01", p, "not found; check the path that names it, or add the file")
		return false
	}
	r.Hashes[p] = sha(data)
	if err := strictyaml.Decode(data, v); err != nil {
		r.add(Invalid, "INT-15", p, "%v%s", err, yamlFix(err))
		return false
	}
	return true
}

func (r *Report) validateConfig(c *model.Config) {
	r.validateInvariants(c)
	p := r.ConfigPath
	if c.Version != 2 {
		r.add(Invalid, "INT-15", p, "version must be 2, got %d", c.Version)
	}
	if c.Manifest == "" {
		r.add(Invalid, "INT-15", p, "manifest is required; name the manifest file, such as manifest: manifest.yaml")
	}
	for _, name := range sortedKeys(c.Drivers) {
		d := c.Drivers[name]
		if !driverName.MatchString(name) {
			r.add(Invalid, "INT-12", p, "invalid driver name %q (a lower-case letter, then lower-case letters, digits or _)", name)
		}
		switch {
		case d.Official != "" && d.Repository():
			r.add(Invalid, "INT-12", p, "driver %q has both official and command or image; give official for a driver that ships with Proctor, or command and image for one whose source is in %s/", name, model.DriverFolder(r.ProtectedRoot, name))
		case d.Repository():
			r.validateRepository(name, d)
		case d.Official == "":
			r.add(Invalid, "INT-12", p, "driver %q must name its official driver (official: <name>), or give command and image for a repository driver whose source is in %s/", name, model.DriverFolder(r.ProtectedRoot, name))
		case !driverName.MatchString(d.Official):
			r.add(Invalid, "INT-12", p, "driver %q: invalid official driver name %q (a lower-case letter, then lower-case letters, digits or _)", name, d.Official)
		}
		if d.Official != "" && !d.Repository() && d.Operations != nil {
			r.add(Invalid, "INT-12", p, "driver %q: operations is only for a repository driver; an official driver lists its own, so remove it", name)
		}
		switch {
		case name == "logs" || d.Official == "logs":
			r.add(Invalid, "INT-12", p, "driver %q isn't available: the logs driver (Phase 5) is parked; to fail scenarios on errors in the application's log, use app_logs in proctor.yaml (EXE-10) instead", name)
		case parkedDrivers[name] || parkedDrivers[d.Official]:
			r.add(Invalid, "INT-12", p, "driver %q isn't available: Temporal and log evidence (Phase 5) is parked; remove the driver", name)
		}
		if _, err := c.PolicyOf(name); err != nil {
			r.add(Invalid, "INT-18", p, "%v", err)
		}
	}
	for _, name := range sortedKeys(c.Identities) {
		if !idPattern.MatchString(name) {
			r.add(Invalid, "INT-12", p, "invalid identity name %q; a name is a letter or digit, then up to 127 letters, digits, '.', '_' or '-'", name)
		} else if reservedNames[name] {
			r.add(Invalid, "INT-12", p, "identity name %q is reserved, because ${%s.<name>} has another meaning; give the identity another name", name, name)
		}
		id := c.Identities[name]
		if !identityTypes[id.Type] {
			r.add(Invalid, "AUTH-01", p, "identity %q has type %q, which isn't supported: use none or bearer", name, id.Type)
		}
		r.checkMintedIdentity(p, name, id)
		if id.Type == "none" && len(id.Variants) > 0 {
			r.add(Invalid, "AUTH-06", p, "identity %q has type none, so it has no credential to vary; remove its variants, or give it type bearer", name)
		}
		seen := map[string]bool{}
		if id.Type == "none" && len(id.AcceptedVariants) > 0 {
			r.add(Invalid, "AUTH-06", p, "identity %q has type none, so it has no credential to vary; remove its variants, or give it type bearer", name)
		}
		for _, v := range append(append([]string{}, id.Variants...), id.AcceptedVariants...) {
			if !idPattern.MatchString(v) {
				r.add(Invalid, "AUTH-06", p, "identity %q: invalid credential variant name %q; a name is a letter or digit, then up to 127 letters, digits, '.', '_' or '-'", name, v)
			} else if seen[v] {
				r.add(Invalid, "AUTH-06", p, "identity %q: credential variant %q is listed twice; list it once, under variants or accepted_variants", name, v)
			}
			seen[v] = true
		}
	}
	seenSecret := map[string]bool{}
	for _, s := range c.Secrets {
		if !expr.VarName(s) || seenSecret[s] {
			r.add(Invalid, "AUTH-07", p, "secrets: invalid or repeated name %q; list each secret once, by a name of letters, digits and _, not starting with a digit", s)
		}
		seenSecret[s] = true
	}
	for _, e := range c.ProtectedPaths {
		if err := checkRelPath(strings.TrimSuffix(e, "/")); err != nil {
			r.add(Invalid, "INT-13", p, "protected_paths: %v; give a clean path relative to the repository root, such as deploy/ or config/app.yaml", err)
		}
	}
	if c.Redaction != nil {
		for i, jp := range c.Redaction.JSONPaths {
			if _, err := expr.ParsePattern(jp); err != nil {
				r.add(Invalid, "REP-06", p, "redaction.json_paths[%d]: %v; give a path into the JSON, such as $.token", i, err)
			}
		}
		seenHeader := map[string]int{}
		for i, h := range c.Redaction.Headers {
			if !headerName.MatchString(h) {
				r.add(Invalid, "REP-06", p, "redaction.headers[%d]: %q is not a header name (one or more letters, digits and !#$%%&'*+-.^_`|~)", i, h)
				continue
			}
			if j, dup := seenHeader[strings.ToLower(h)]; dup {
				r.add(Invalid, "REP-06", p, "redaction.headers[%d]: %q repeats redaction.headers[%d]; header names ignore letter case, so list it once", i, h, j)
				continue
			}
			seenHeader[strings.ToLower(h)] = i
		}
	}
	r.validateTimeLimits(c)
	r.validateAppLogs(c)
	r.validateApprovedLogs(c)
	r.validateTranscripts(c)
	r.validateRelations(c)
	r.validateIdentityCheck(c)
	r.validateEnvironment(c)
	r.validateFixtures(c)
}

const MaxDriverFolder = 256 << 20

func (r *Report) validateRepository(name string, d model.DriverConfig) {
	p := r.ConfigPath
	folder := model.DriverFolder(r.ProtectedRoot, name)
	if d.Command != nil && len(d.Command) == 0 {
		r.add(Invalid, "INT-12", p, "driver %q: command is empty; list the program and its arguments, such as command: [python3, driver.py], run in %s/", name, folder)
	}
	for i, a := range d.Command {
		switch {
		case a == "" || strings.ContainsRune(a, 0):
			r.add(Invalid, "INT-12", p, "driver %q: command[%d] is empty or holds a NUL byte; remove it, or write the argument out", name, i)
		case strings.Contains(a, "${"):
			r.add(Invalid, "INT-12", p, "driver %q: command[%d] %q can't use ${...}; the command is run as written, with no shell, so write the value out", name, i, a)
		case i == 0 && strings.Contains(a, "/") && checkRelPath(strings.TrimPrefix(a, "./")) != nil:
			r.add(Invalid, "INT-12", p, "driver %q: command[0] %q must be a program on PATH, such as python3, or a clean path inside the driver's folder %s/, such as bin/proctor-driver-%s", name, a, folder, name)
		}
	}
	switch {
	case d.Image == "":
	case imageDigest.MatchString(d.Image):
	case imageName.MatchString(d.Image):
		r.add(Invalid, "INT-12", p, "driver %q: image %q isn't pinned by digest; run proctor drivers pin %s, which resolves its tag and writes <name>:<tag>@sha256:<digest>", name, d.Image, name)
	default:
		r.add(Invalid, "INT-12", p, "driver %q: image %q must be an image pinned by digest, <name>[:<tag>]@sha256:<64 lower-case hex digits>, such as python:3.13-slim@sha256:...", name, d.Image)
	}
	if len(d.Operations) == 0 {
		r.add(Invalid, "INT-12", p, "driver %q: operations must list every operation of the driver, each act, observe or compute, such as operations: { read: observe }", name)
	}
	for _, op := range slices.Sorted(maps.Keys(d.Operations)) {
		if !driverName.MatchString(op) {
			r.add(Invalid, "INT-12", p, "driver %q: invalid operation name %q (a lower-case letter, then lower-case letters, digits or _)", name, op)
		}
		switch d.Operations[op] {
		case kindAct, kindObserve, kindCompute:
		default:
			r.add(Invalid, "INT-12", p, "driver %q: operation %q is %q; a repository driver's operation is act, observe or compute", name, op, d.Operations[op])
		}
	}
}

func (r *Report) checkDriverTree(c *model.Config, cs *CommitSource) {
	for _, name := range sortedKeys(c.Drivers) {
		if !c.Drivers[name].Repository() || !driverName.MatchString(name) {
			continue
		}
		for _, msg := range DriverTreeProblems(cs.tree, model.DriverFolder(r.ProtectedRoot, name), "the commit") {
			r.add(Violation, "INT-21", r.ConfigPath, "driver %q: %s", name, msg)
		}
	}
}

func DriverTreeProblems(tree map[string]gitrepo.Entry, folder, where string) []string {
	var out []string
	var gitFiles []string
	for _, p := range sortedKeys(tree) {
		e := tree[p]
		if !strings.HasPrefix(p+"/", folder+"/") {
			continue
		}
		if !e.Regular() {
			out = append(out, fmt.Sprintf("%s has %s at %s (Git mode %s); a repository driver's folder holds only regular files and folders, since its files are what runs: put the file itself there, or remove it", where, kindOf(e), p, e.Mode))
		}
		if gitFileProblem(p) != "" {
			gitFiles = append(gitFiles, p)
		}
	}
	if msg := gitFilesProblem(folder, gitFiles, where); msg != "" {
		out = append(out, msg)
	}
	return out
}

func (r *Report) CheckDriverFolders(repoDir string) {
	if r.Config == nil || r.ProtectedRoot == "" {
		return
	}
	for _, name := range sortedKeys(r.Config.Drivers) {
		if !r.Config.Drivers[name].Repository() || !driverName.MatchString(name) {
			continue
		}
		folder := model.DriverFolder(r.ProtectedRoot, name)
		for _, msg := range folderProblems(filepath.Join(repoDir, filepath.FromSlash(folder)), folder) {
			r.add(Violation, "INT-21", folder, "driver %q: %s", name, msg)
		}
	}
}

func folderProblems(abs, rel string) []string {
	fi, err := os.Lstat(abs)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return []string{fmt.Sprintf("cannot read %s: %v; check its permissions, so the user who runs Proctor can read it", rel, err)}
	case !fi.IsDir():
		return []string{fmt.Sprintf("%s isn't a folder; a repository driver's folder holds only regular files and folders, so make it a folder holding the driver's source", rel)}
	}
	var total int64
	var problems, gitFiles []string
	var tooLarge string
	err = filepath.WalkDir(abs, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		sub := rel
		if p != abs {
			sub = rel + "/" + filepath.ToSlash(strings.TrimPrefix(p, abs+string(filepath.Separator)))
		}
		switch {
		case e.Type()&fs.ModeSymlink != 0:
			problems = append(problems, fmt.Sprintf("%s is a symbolic link; a repository driver's folder holds only regular files and folders, since its files are what runs: put the file or folder the link points to there instead", sub))
			return nil
		case e.IsDir():
			return nil
		case gitFileProblem(sub) != "":
			gitFiles = append(gitFiles, sub)
			return nil
		case !e.Type().IsRegular():
			problems = append(problems, fmt.Sprintf("%s isn't a regular file; a repository driver's folder holds only regular files and folders, so remove it", sub))
			return nil
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		total += info.Size()
		if total > MaxDriverFolder {
			tooLarge = fmt.Sprintf("%s holds more than 256 MiB, the most Proctor runs from a driver's folder; remove what the driver doesn't need to run, such as build output and caches", rel)
			return fs.SkipAll
		}
		return nil
	})
	if err != nil {
		return []string{fmt.Sprintf("cannot read %s: %v; check its permissions, so the user who runs Proctor can read it", rel, err)}
	}
	if len(problems) > rowsShown {
		problems = append(problems[:rowsShown], fmt.Sprintf("and %d more symbolic links or files that aren't regular in %s", len(problems)-rowsShown, rel))
	}
	if tooLarge != "" {
		problems = append(problems, tooLarge)
	}
	if msg := gitFilesProblem(rel, gitFiles, ""); msg != "" {
		problems = append(problems, msg)
	}
	return problems
}

func gitFilesProblem(folder string, files []string, where string) string {
	switch len(files) {
	case 0:
		return ""
	case 1:
		if where != "" {
			return where + " has " + gitFileProblem(files[0])
		}
		return gitFileProblem(files[0])
	}
	holder := folder
	if where != "" {
		holder = where + "'s " + folder
	}
	var attributes, ignores bool
	for _, f := range files {
		switch path.Base(f) {
		case ".gitattributes":
			attributes = true
		case ".gitignore":
			ignores = true
		}
	}
	var why []string
	if attributes {
		why = append(why, "a .gitattributes file can hide the driver's files' diffs from review (INT-14)")
	}
	if ignores {
		why = append(why, "a .gitignore file can keep a file the driver needs out of Git, so the base commit's folder an authoritative run starts differs from the one local runs use")
	}
	msg := fmt.Sprintf("%s holds %d Git files: %s; %s. Vendoring tools copy them from third-party modules, so delete them all, from the repository's root: find %s \\( -name .gitattributes -o -name .gitignore \\) -delete", holder, len(files), someRows(files), strings.Join(why, ", and "), shellWord(folder))
	if ignores {
		msg += "; and ignore build output from a .gitignore outside the driver's folder"
	}
	return msg
}

var plainWord = regexp.MustCompile(`^[A-Za-z0-9_./-]+$`)

func shellWord(s string) string {
	if plainWord.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func gitFileProblem(p string) string {
	switch path.Base(p) {
	case ".gitattributes":
		return p + ", a .gitattributes file: Git attributes in a driver's folder can hide its files' diffs from review (INT-14); vendoring tools copy them from third-party modules, so delete it"
	case ".gitignore":
		return p + ", a .gitignore file: it can keep a file the driver needs out of Git, so the base commit's folder an authoritative run starts differs from the one local runs use; vendoring tools copy them from third-party modules, so delete it, and ignore build output from a .gitignore outside the driver's folder"
	}
	return ""
}

func yamlFix(err error) string {
	msg := err.Error()
	if strings.HasPrefix(msg, "yaml: ") && !strings.Contains(msg, "quote it") {
		return "; correct the YAML on that line, such as its indentation, a missing colon or an unclosed quote or bracket"
	}
	return ""
}

func (r *Report) DriverPathFindings() bool {
	for _, f := range r.Findings {
		if f.Rule == "INT-12" || f.Rule == "INT-21" {
			return true
		}
	}
	return false
}

func (r *Report) validateIdentityCheck(c *model.Config) {
	ic := c.IdentityCheck
	if ic == nil {
		return
	}
	p := r.ConfigPath
	if _, err := c.IdentityCheckDriver(); err != nil {
		r.add(Invalid, "AUTH-04", p, "%v", err)
	}
	switch {
	case ic.Path == "":
		r.add(Invalid, "AUTH-04", p, "identity_check.path is required: the path that answers with the calling user, such as /api/me")
	case strings.Contains(ic.Path, "${"):
		r.add(Invalid, "AUTH-04", p, "identity_check.path %q can't use ${...}: the check runs before any scenario, with nothing to insert, so write the path out", ic.Path)
	default:
		if err := identityCheckPath(ic.Path); err != nil {
			r.add(Invalid, "AUTH-04", p, "identity_check.path: %v; give the path alone, such as /api/me", err)
		}
	}
	if ic.UserID == "" {
		r.add(Invalid, "AUTH-04", p, "identity_check.user_id is required: the path in the response body that holds the user's ID, such as $.id")
	} else if _, err := expr.ParsePath(ic.UserID); err != nil {
		r.add(Invalid, "AUTH-04", p, "identity_check.user_id: %v; give the path in the response body that holds the user's ID, such as $.id", err)
	}
}

func identityCheckPath(p string) error {
	switch {
	case !strings.HasPrefix(p, "/"):
		return fmt.Errorf("%q must start with /", p)
	case strings.HasPrefix(p, "//"):
		return fmt.Errorf("%q starts with //, which names a host", p)
	case strings.ContainsAny(p, "?#\\"):
		return fmt.Errorf("%q contains ?, # or \\; the check sends no query", p)
	}
	for _, c := range p {
		if c <= ' ' || c == 0x7f {
			return fmt.Errorf("%q contains a space or control character", p)
		}
	}
	for _, seg := range strings.Split(p[1:], "/") {
		if seg == "." || seg == ".." {
			return fmt.Errorf("%q contains a . or .. segment", p)
		}
	}
	return nil
}

func (r *Report) validateAppLogs(c *model.Config) {
	a := c.AppLogs
	if a == nil {
		return
	}
	p := r.ConfigPath
	if a.Levels != nil && len(a.Levels) == 0 {
		r.add(Invalid, "EXE-10", p, "app_logs.levels lists no levels, so no log line could fail a scenario; leave levels out for the default (%s)", strings.Join(model.DefaultAppLogLevels, ", "))
	}
	seen := map[string]bool{}
	for i, l := range a.Levels {
		u := strings.ToUpper(l)
		switch {
		case strings.TrimSpace(l) == "":
			r.add(Invalid, "EXE-10", p, "app_logs.levels[%d] is empty; name a level or remove the entry", i)
		case seen[u]:
			r.add(Invalid, "EXE-10", p, "app_logs.levels lists %s twice (levels are compared ignoring case); list it once", l)
		}
		seen[u] = true
	}
	for _, f := range []struct{ key, value string }{{"level_field", a.LevelField}, {"message_field", a.MessageField}} {
		if f.value != "" && strings.TrimSpace(f.value) != f.value {
			r.add(Invalid, "EXE-10", p, "app_logs.%s %q has leading or trailing spaces; remove them", f.key, f.value)
		}
	}
	if a.LevelKey() == a.MessageKey() {
		r.add(Invalid, "EXE-10", p, "app_logs.level_field and app_logs.message_field both name %q; name the field that holds each", a.LevelKey())
	}
	switch a.Format {
	case "", model.AppLogFormatJSON, model.AppLogFormatLogfmt:
	default:
		r.add(Invalid, "EXE-10", p, "app_logs.format %q isn't json or logfmt; give one of them, or leave it out for json", a.Format)
	}
	switch a.Unparsed {
	case "", model.AppLogUnparsedStrict, model.AppLogUnparsedAllow:
	default:
		r.add(Invalid, "EXE-10", p, "app_logs.unparsed %q isn't strict or allow; give one of them, or leave it out for strict", a.Unparsed)
	}
	if a.FlushWait != "" {
		d, err := time.ParseDuration(a.FlushWait)
		switch {
		case err != nil || d <= 0:
			r.add(Invalid, "EXE-10", p, "app_logs.flush_wait %q isn't a positive duration, such as 300ms or 1.5s", a.FlushWait)
		case d > model.MaxFlushWait:
			r.add(Invalid, "EXE-10", p, "app_logs.flush_wait %s is longer than %s, the most a scenario waits for the application's last log lines; give a shorter one", d, model.MaxFlushWait)
		}
	}
	if a.LevelNumbers != nil && len(a.LevelNumbers) == 0 {
		r.add(Invalid, "EXE-10", p, "app_logs.level_numbers lists no numbers; leave it out if the log's levels are names")
	}
	for _, k := range slices.Sorted(maps.Keys(a.LevelNumbers)) {
		v := a.LevelNumbers[k]
		if _, ok := model.LevelNumber(k); !ok {
			r.add(Invalid, "EXE-10", p, "app_logs.level_numbers key %q isn't a whole number in decimal, such as 50 or -4, without a plus sign or leading zeros", k)
		}
		switch {
		case strings.TrimSpace(v) == "":
			r.add(Invalid, "EXE-10", p, "app_logs.level_numbers %s maps to no level; give the level's name, such as ERROR", k)
		case strings.TrimSpace(v) != v:
			r.add(Invalid, "EXE-10", p, "app_logs.level_numbers %s: %q has leading or trailing spaces; remove them", k, v)
		}
	}
}

func (r *Report) checkNullAppLogs(data []byte) {
	doc, err := strictyaml.Parse(data)
	if err != nil || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return
	}
	m := doc.Content[0]
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == "app_logs" && m.Content[i+1].ShortTag() == "!!null" {
			r.add(Invalid, "EXE-10", r.ConfigPath, "line %d: app_logs has no value; write app_logs: {} to check the application's log with the default settings, or remove the key", m.Content[i].Line)
		}
		if v := m.Content[i+1]; m.Content[i].Value == "app_logs" && v.Kind == yaml.MappingNode {
			for j := 0; j+1 < len(v.Content); j += 2 {
				if v.Content[j].Value == "approved" && v.Content[j+1].ShortTag() == "!!null" {
					r.add(Invalid, "ALG-02", r.ConfigPath, "line %d: app_logs.approved has no value; give its fields, or remove the key", v.Content[j].Line)
				}
			}
		}
		if v := m.Content[i+1]; m.Content[i].Value == "dimensions" && (v.ShortTag() == "!!null" || (v.Kind == yaml.ScalarNode && v.Value == "")) {
			r.add(Invalid, model.CoverageRule, r.ConfigPath, "line %d: dimensions has no value; name the dimensions file, such as dimensions: dimensions.yaml, or remove the key", m.Content[i].Line)
		}
		if m.Content[i].Value == "transcripts" && m.Content[i+1].ShortTag() == "!!null" {
			r.add(Invalid, "TRN-03", r.ConfigPath, "line %d: transcripts has no value; give max_bytes or scrub, or remove the key for the defaults", m.Content[i].Line)
		}
		if m.Content[i].Value == "identity_check" && m.Content[i+1].ShortTag() == "!!null" {
			r.add(Invalid, "AUTH-04", r.ConfigPath, "line %d: identity_check has no value; give path and user_id, or remove the key", m.Content[i].Line)
		}
		if m.Content[i].Value == "mutation" && m.Content[i+1].ShortTag() == "!!null" {
			r.add(Invalid, "MUT-01", r.ConfigPath, "line %d: mutation has no value; give mutants, up, down and binding, or remove the key", m.Content[i].Line)
		}
	}
}

func (r *Report) validateTimeLimits(c *model.Config) {
	tl := c.TimeLimits
	if tl == nil {
		return
	}
	p := r.ConfigPath
	if tl.MinInterval != "" {
		if d, err := parseDuration(tl.MinInterval); err != nil {
			r.add(Invalid, "TIME-07", p, "time_limits.min_interval: %v", err)
		} else {
			r.limits.minInterval = d
		}
	}
	switch {
	case tl.MaxSamples < 0:
		r.add(Invalid, "TIME-07", p, "time_limits.max_samples can't be negative, got %d; give a positive number, or leave it out for the default", tl.MaxSamples)
	case tl.MaxSamples > 0:
		r.limits.maxSamples = tl.MaxSamples
	}
	if tl.MaxWindow != "" {
		if d, err := parseDuration(tl.MaxWindow); err != nil {
			r.add(Invalid, "TIME-07", p, "time_limits.max_window: %v", err)
		} else {
			r.limits.maxWindow = d
		}
	}
	if r.limits.minInterval > r.limits.maxWindow {
		r.add(Invalid, "TIME-07", p, "time_limits.min_interval (%s) is longer than time_limits.max_window (%s); lower min_interval or raise max_window", r.limits.minInterval, r.limits.maxWindow)
	}
	if tl.MaxCall != "" {
		if d, err := parseDuration(tl.MaxCall); err != nil {
			r.add(Invalid, "TIME-13", p, "time_limits.max_call: %v", err)
		} else {
			r.limits.maxCall = d
		}
	}
}

var durationPattern = regexp.MustCompile(`^([0-9]+(\.[0-9]+)?(ms|s|m))+$`)

func parseDuration(s string) (time.Duration, error) {
	if !durationPattern.MatchString(s) {
		return 0, fmt.Errorf("%q is not a duration with a unit (ms, s or m), such as 500ms or 10s", s)
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("%q is not a duration: %v", s, err)
	}
	if d <= 0 {
		return 0, fmt.Errorf("%q must be longer than zero", s)
	}
	return d, nil
}

func sha(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
