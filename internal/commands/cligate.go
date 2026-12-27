package commands

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/bezmoradi/proctor/protocol/clipolicy"
	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/gitrepo"
	"proctor/internal/integrity"
	"proctor/internal/model"
)

const (
	cliNotUsed   = "not_used"
	cliUnchanged = "unchanged"
	cliApproved  = "approved"
	cliRefused   = "refused"
	cliNotYet    = "not_checked"
	officialCLI  = "cli"
)

const cliApprovedNote = "the tested commit can change what its cli commands run, and they ran because the trusted job gave --approved-head for this head, as approved by a code owner"

func cliDrivers(cfg *model.Config) []string {
	var out []string
	for _, name := range slices.Sorted(maps.Keys(cfg.Drivers)) {
		if d := cfg.Drivers[name]; !d.Repository() && d.Official == officialCLI {
			out = append(out, name)
		}
	}
	return out
}

func gateCLI(repo *gitrepo.Repo, base, tested, head, approved string, rep *integrity.Report, ar *authReport, violate func(rule, format string, args ...any)) {
	drivers := cliDrivers(rep.Config)
	if len(drivers) == 0 {
		ar.Trust.CLICommands = cliNotUsed
		return
	}
	ar.Trust.CLICommands = cliRefused
	if base == "" || tested == "" {
		violate("INT-23", "without both the base and the tested commit, what the cli commands (driver %s) run can't be compared with the base, so no cli command starts; give --pr-head or --base, as the reference workflow does", strings.Join(drivers, ", "))
		return
	}
	switch differs, err := checkoutDiffers(repo, tested); {
	case err != nil:
		violate("INT-08", "comparing the checkout, which the cli commands run in, with the tested commit: %v", err)
		return
	case differs != "":
		violate("INT-23", "the checkout the cli commands (driver %s) run in doesn't hold the tested commit %s: %s; no cli command starts, since what one runs would be judged as that commit's; check out the tested commit, and commit, remove or ignore every other change", strings.Join(drivers, ", "), tested, differs)
		return
	}
	if approved != "" && approved != head {
		return
	}
	var why []string
	switch ch := ar.ProtectedChanges; {
	case ch == nil:
		why = append(why, "the tested commit's protected changes against the base couldn't be read")
	case ch.Count() > 0:
		why = append(why, fmt.Sprintf("the tested commit makes %s, which a cli command may run or read", plural.Count(ch.Count(), "protected change")))
	}
	files, err := cliFilesChanged(repo, base, tested, rep.Config, drivers)
	var unread *policyUnreadable
	switch {
	case errors.As(err, &unread):
		violate("INT-23", "%v, so the files its commands name can't be compared with the base and no cli command starts; fix the cli driver's policy in proctor.yaml so validate accepts it", err)
		return
	case err != nil:
		violate("INT-08", "comparing the files the cli commands name with the base: %v; check that this clone has both commits, and fetch them if not", err)
		return
	}
	for _, f := range files {
		ar.Trust.CLIFilesChanged = append(ar.Trust.CLIFilesChanged, f.String())
	}
	if len(files) > 0 {
		subject := "the tested commit"
		if len(why) > 0 {
			subject = "it"
		}
		why = append(why, fmt.Sprintf("%s changes %s a cli command's program or arguments name (%s)", subject, plural.Count(len(files), "file"), strings.Join(ar.Trust.CLIFilesChanged, ", ")))
	}
	switch {
	case len(why) == 0:
		ar.Trust.CLICommands = cliUnchanged
	case approved != "":
		ar.Trust.CLICommands = cliApproved
	default:
		ar.awaitApproval(head)
		violate("INT-23", "%s; an authoritative run starts no cli command (driver %s) while the tested commit can change what one runs, since Proctor can't prove that the wrapper keeps it off the job's host, until a code owner approves the change; once one has, the trusted job runs again with --approved-head %s", strings.Join(why, ", and "), strings.Join(drivers, ", "), head)
	}
}

type cliFile struct {
	command, path string
}

func (f cliFile) String() string {
	return f.command + ": " + f.path
}

func cliFilesChanged(repo *gitrepo.Repo, base, tested string, cfg *model.Config, drivers []string) ([]cliFile, error) {
	bt, err := repo.Tree(base)
	if err != nil {
		return nil, err
	}
	ht, err := repo.Tree(tested)
	if err != nil {
		return nil, err
	}
	trees := []map[string]gitrepo.Entry{bt, ht}
	out := []cliFile{}
	seen := map[cliFile]bool{}
	for _, name := range drivers {
		commands, err := cliCommands(cfg, name)
		if err != nil {
			return nil, err
		}
		for _, cmd := range slices.Sorted(maps.Keys(commands)) {
			c := commands[cmd]
			names, attached := namedFiles(repo.Dir(), c)
			for _, tails := range attached {
				f, ok, err := firstFile(repo, trees, tails)
				if err != nil {
					return nil, err
				}
				if ok {
					names = append(names, f)
				}
			}
			for _, tree := range trees {
				for _, f := range names {
					followed, err := throughLinks(repo, tree, f)
					if err != nil {
						return nil, err
					}
					names = append(slices.Clip(names), followed...)
				}
			}
			for _, f := range names {
				was, inBase := bt[f]
				now, inHead := ht[f]
				if (inBase || inHead) && (inBase != inHead || was.OID != now.OID || was.Mode != now.Mode) {
					key := cliFile{command: name + "." + cmd, path: f}
					if !seen[key] {
						seen[key] = true
						out = append(out, key)
					}
				}
			}
		}
	}
	return out, nil
}

const (
	linkMode = "120000"
	maxLinks = 40
)

func throughLinks(repo *gitrepo.Repo, tree map[string]gitrepo.Entry, name string) ([]string, error) {
	var out []string
	rest, at := strings.Split(name, "/"), ""
	for len(rest) > 0 {
		at, rest = path.Join(at, rest[0]), rest[1:]
		e, ok := tree[at]
		if !ok || e.Mode != linkMode {
			continue
		}
		if out = append(out, at); len(out) > maxLinks {
			return nil, fmt.Errorf("%s leads through more than %d symbolic links", name, maxLinks)
		}
		target, err := repo.Blob(e.OID)
		if err != nil {
			return nil, err
		}
		to := string(target)
		if path.IsAbs(to) {
			rel, inside := repoRel(repo.Dir(), to)
			if !inside {
				return out, nil
			}
			to = rel
		} else {
			to = path.Join(path.Dir(at), to)
		}
		if !filepath.IsLocal(to) {
			return out, nil
		}
		rest, at = append(strings.Split(to, "/"), rest...), ""
	}
	if len(out) == 0 {
		return nil, nil
	}
	return append(out, at), nil
}

func checkoutDiffers(repo *gitrepo.Repo, tested string) (string, error) {
	head, err := repo.ResolveCommit("HEAD")
	if err != nil {
		return "", err
	}
	if head != tested {
		return "HEAD is " + head, nil
	}
	d, err := repo.Compare(tested)
	if err != nil || d == nil {
		return "", err
	}
	return d.What, nil
}

type policyUnreadable struct {
	driver, why string
}

func (e *policyUnreadable) Error() string {
	return "the policy of the cli driver " + e.driver + " can't be read: " + e.why
}

func cliCommands(cfg *model.Config, name string) (map[string]map[string]any, error) {
	bad := func(format string, args ...any) error {
		return &policyUnreadable{driver: name, why: fmt.Sprintf(format, args...)}
	}
	policy, err := cfg.PolicyOf(name)
	if err != nil {
		return nil, bad("%v", err)
	}
	expanded, err := clipolicy.Expand(policy)
	if err != nil {
		return nil, bad("%v", err)
	}
	out := map[string]map[string]any{}
	for cmd, e := range expanded {
		c := e.Fields
		if prog, has := c["program"]; has && prog != nil {
			if _, ok := prog.(string); !ok {
				return nil, bad("commands.%s.program isn't text", cmd)
			}
		}
		if dir, has := c[clipolicy.Dir]; has && dir != nil {
			if _, ok := dir.(string); !ok {
				return nil, bad("%s isn't text", e.From[clipolicy.Dir])
			}
		}
		if args, has := c["args"]; has && args != nil {
			items, ok := args.([]any)
			if !ok {
				return nil, bad("commands.%s.args isn't a list", cmd)
			}
			for i, a := range items {
				if _, ok := a.(string); !ok {
					return nil, bad("commands.%s.args[%d] isn't text", cmd, i)
				}
			}
		}
		out[cmd] = c
	}
	return out, nil
}

func namedFiles(root string, c map[string]any) (out []string, attached [][]string) {
	program, _ := c["program"].(string)
	resolved := ""
	switch {
	case program == "":
	case filepath.IsAbs(program):
		resolved = program
	case strings.Contains(program, "/"):
		if rel := path.Clean(program); filepath.IsLocal(rel) {
			out = append(out, rel)
		}
		resolved = filepath.Join(root, filepath.FromSlash(program))
	default:
		if found, err := exec.LookPath(program); err == nil && filepath.IsAbs(found) {
			resolved = found
		}
	}
	if resolved != "" {
		candidates := []string{resolved}
		if real, err := filepath.EvalSymlinks(resolved); err == nil {
			candidates = append(candidates, real)
		}
		for _, p := range candidates {
			if rel, ok := repoRel(root, p); ok {
				out = append(out, rel)
			}
		}
	}
	dir, _ := c["dir"].(string)
	args, _ := c["args"].([]any)
	for _, a := range args {
		s, _ := a.(string)
		if !strings.HasPrefix(s, "-") {
			if rel, ok := argFile(root, dir, s); ok {
				out = append(out, rel)
			}
			continue
		}
		if _, value, has := strings.Cut(s, "="); has {
			if rel, ok := argFile(root, dir, value); ok {
				out = append(out, rel)
			}
		}
		if strings.HasPrefix(s, "--") {
			continue
		}
		var tails []string
		for i := 2; i < len(s); i++ {
			if rel, ok := argFile(root, dir, s[i:]); ok {
				tails = append(tails, rel)
			}
		}
		attached = append(attached, tails)
	}
	return out, attached
}

func argFile(root, dir, s string) (string, bool) {
	if s == "" {
		return "", false
	}
	if filepath.IsAbs(s) {
		return repoRel(root, s)
	}
	rel := path.Clean(path.Join(dir, s))
	return rel, filepath.IsLocal(rel)
}

func firstFile(repo *gitrepo.Repo, trees []map[string]gitrepo.Entry, tails []string) (string, bool, error) {
	for _, f := range tails {
		for _, tree := range trees {
			if _, ok := tree[f]; ok {
				return f, true, nil
			}
			followed, err := throughLinks(repo, tree, f)
			if err != nil {
				return "", false, err
			}
			if len(followed) > 0 {
				return f, true, nil
			}
		}
	}
	return "", false, nil
}

func repoRel(root, p string) (string, bool) {
	bases := []string{root}
	if real, err := filepath.EvalSymlinks(root); err == nil && real != root {
		bases = append(bases, real)
	}
	for _, b := range bases {
		if rel, err := filepath.Rel(b, filepath.Clean(p)); err == nil && rel != "." && filepath.IsLocal(rel) {
			return filepath.ToSlash(rel), true
		}
	}
	return "", false
}

func gateLines(ar *authReport) [][2]string {
	return slices.Concat(checkoutLines(ar), cliGateLines(ar.Trust), suppressionGateLines(ar))
}

func cliGateLines(t authTrust) [][2]string {
	var out [][2]string
	if t.CLICommands == cliApproved && t.ApprovedHead != nil {
		out = append(out, [2]string{"APPROVED", "cli commands of " + *t.ApprovedHead + ": " + cliApprovedNote})
	}
	for _, f := range t.CLIFilesChanged {
		out = append(out, [2]string{"CLI FILE CHANGED", f + " (" + cliFileNote + ")"})
	}
	return out
}

const cliFileNote = "a cli command names it, and the tested commit changes it"

type privatePlace struct {
	what, path string
	folder     bool
	rwOnly     bool
	risk, fix  string
}

const (
	keptRisk = "read or change what Proctor keeps there, such as the environment's down script it runs on the job's host, the drivers' copies or the report"
	keptFix  = "in authoritative mode give Proctor a TMPDIR, --report and --received outside every folder the wrapper mounts"
)

func privatePlaces(o authOptions) []privatePlace {
	out := []privatePlace{
		{"Proctor's temporary folder, TMPDIR,", os.TempDir(), true, false, keptRisk, keptFix},
		{"--report", o.report, false, false, keptRisk, keptFix},
	}
	if o.received != "" {
		out = append(out, privatePlace{"--received", o.received, true, false, keptRisk, keptFix})
	}
	if base, err := os.UserCacheDir(); err == nil && filepath.IsAbs(base) {
		out = append(out, privatePlace{"Proctor's cache folder", filepath.Join(base, "proctor"), true, false,
			"change the drivers' kept homes and the simulators Proctor keeps there", "mount no folder that holds Proctor's cache folder or is inside it"})
	}
	if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) {
		out = append(out, privatePlace{"HOME", home, false, false,
			"read or change the job's own settings and credentials, such as its Git and Docker configuration", "mount folders inside HOME, never HOME or a folder that holds it"})
	}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if filepath.IsAbs(dir) && !slices.ContainsFunc(out, func(p privatePlace) bool { return p.what == pathPlace && p.path == dir }) {
			out = append(out, privatePlace{pathPlace, dir, false, true, "", ""})
		}
	}
	return out
}

const pathPlace = "PATH"

func resolvedPath(p string) string {
	ph, err := resolvePhysical(p)
	if err != nil {
		if abs, err := filepath.Abs(p); err == nil {
			return abs
		}
		return filepath.Clean(p)
	}
	if real, err := filepath.EvalSymlinks(ph.path()); err == nil {
		return real
	}
	return ph.path()
}

func pathWithin(p, dir string) bool {
	if p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, string(filepath.Separator))+string(filepath.Separator)) {
		return true
	}
	d, err := os.Stat(dir)
	if err != nil {
		return false
	}
	for a := p; ; a = filepath.Dir(a) {
		if fi, err := os.Stat(a); err == nil && os.SameFile(fi, d) {
			return true
		}
		if filepath.Dir(a) == a {
			return false
		}
	}
}

func checkWrapperMounts(cfg *model.Config, b *model.Binding, private []privatePlace, invalid func(format string, args ...any)) {
	if cfg == nil {
		return
	}
	for _, name := range cliDrivers(cfg) {
		list, _ := b.Drivers[name]["wrapper"].([]any)
		for i := 1; i+1 < len(list); i++ {
			flag, _ := list[i].(string)
			if flag == "--" {
				break
			}
			if flag != "--ro" && flag != "--rw" {
				continue
			}
			i++
			mount, _ := list[i].(string)
			if mount == "" {
				continue
			}
			m := resolvedPath(mount)
			var onPath []string
			for _, p := range private {
				if p.path == "" || (p.rwOnly && flag != "--rw") {
					continue
				}
				r := resolvedPath(p.path)
				switch {
				case !pathWithin(r, m) && !(p.folder && pathWithin(m, r)):
				case p.what == pathPlace:
					onPath = append(onPath, p.path)
				default:
					invalid("MODE-06: %s %s and the binding's drivers.%s.wrapper %s %s overlap, so a command in the wrapper could %s; %s", p.what, p.path, name, flag, mount, p.risk, p.fix)
				}
			}
			if len(onPath) > 0 {
				invalid("MODE-06: the binding's drivers.%s.wrapper %s %s holds %s on PATH (%s), so a command in the wrapper could put a program there that the job's host then runs; mount no folder on PATH, or one that holds it, with --rw", name, flag, mount, plural.Count(len(onPath), "folder"), strings.Join(firstN(onPath, 5), ", "))
			}
		}
	}
}

func requireCLIWrapper(cfg *model.Config, b *model.Binding, invalid func(format string, args ...any)) {
	if cfg == nil {
		return
	}
	for _, name := range cliDrivers(cfg) {
		if list, ok := b.Drivers[name]["wrapper"].([]any); ok && len(list) > 0 {
			continue
		}
		if _, ok := b.Drivers[name]["container"].(map[string]any); ok {
			continue
		}
		invalid("MODE-06: the binding gives the cli driver %s neither a wrapper nor a container, so its commands would run on the job's host, where a command can read the job's tokens and rewrite the report; in authoritative mode give drivers.%s.container, the environment's running container to run each command in, or drivers.%s.wrapper, a program outside the checkout that runs each command isolated from the host, such as proctor-sandbox", name, name, name)
	}
}
