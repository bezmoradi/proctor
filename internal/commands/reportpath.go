package commands

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"proctor/internal/gitrepo"
	"proctor/internal/integrity"
	"proctor/internal/lifecycle"
)

type outputKind int

const (
	reportFile outputKind = iota
	reportInFolderPlace
	writtenFolder
	tempRoot
)

func (k outputKind) protectedBy() func(parts []string, root string, extra []string, same integrity.SameName) bool {
	switch k {
	case writtenFolder:
		return integrity.FolderMeetsProtected
	case reportInFolderPlace:
		return integrity.HoldsProtected
	}
	return integrity.ProtectedParts
}

func outputParts(ph physicalPath, top string, kind outputKind) ([]string, bool, error) {
	dir, tail := ph.existing, ph.missing
	if len(tail) == 0 && (kind == reportFile || kind == reportInFolderPlace) {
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

func protectedOutput(ph physicalPath, top, root string, extra []string, kind outputKind) (string, bool, error) {
	parts, inside, err := outputParts(ph, top, kind)
	if err != nil || !inside {
		return "", false, err
	}
	names := &namesOnDisk{top: top, parts: parts}
	for cur := top; names.exact < len(parts); names.exact++ {
		name, found, err := nameOnDisk(cur, parts[names.exact])
		if err != nil {
			return "", false, err
		}
		if !found {
			break
		}
		parts[names.exact] = name
		cur = filepath.Join(cur, name)
	}
	protected := kind.protectedBy()(parts, root, extra, names.same)
	if names.err != nil {
		return "", false, names.err
	}
	if !protected {
		return "", false, nil
	}
	return path.Join(parts...), true, nil
}

type namesOnDisk struct {
	top   string
	parts []string
	exact int
	err   error
}

func (n *namesOnDisk) same(i int, part string, entry []string) bool {
	w := entry[i]
	if part == w || n.err != nil {
		return true
	}
	if i < n.exact {
		name, found, err := nameOnDisk(filepath.Join(append([]string{n.top}, n.parts[:i]...)...), w)
		if hl, ok := errors.AsType[*hardLinkError](err); ok {
			return slices.Contains(hl.names, part)
		}
		if err != nil {
			n.err = err
			return true
		}
		return found && name == part
	}
	if strings.EqualFold(part, w) {
		return true
	}
	_, err := os.Lstat(filepath.Join(append([]string{n.top}, entry...)...))
	switch {
	case err == nil:
		return false
	case errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR):
		return mayBeOtherForm(part, w)
	}
	n.err = err
	return true
}

func mayBeOtherForm(a, b string) bool {
	switch aASCII, bASCII := isASCII(a), isASCII(b); {
	case aASCII && bASCII:
		return false
	case aASCII:
		return foldsToASCII(b, a)
	case bASCII:
		return foldsToASCII(a, b)
	}
	return true
}

func isASCII(s string) bool {
	for i := range len(s) {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

var asciiForms = map[rune]string{
	'\u0130': "i",
	'\u0131': "i",
	'\u017F': "s",
	'\u00DF': "ss",
	'\u1E9E': "ss",
	'\u212A': "k",
	'\uFB00': "ff",
	'\uFB01': "fi",
	'\uFB02': "fl",
	'\uFB03': "ffi",
	'\uFB04': "ffl",
	'\uFB05': "st",
	'\uFB06': "st",
	'\u037E': ";",
	'\u1FEF': "`",
}

var neverIgnorable = &unicode.RangeTable{
	R16: []unicode.Range16{{Lo: 0xFFF9, Hi: 0xFFFB, Stride: 1}},
	R32: []unicode.Range32{{Lo: 0x13430, Hi: 0x13440, Stride: 1}},
}

func defaultIgnorable(r rune) bool {
	return unicode.In(r, unicode.Cf, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point) &&
		!unicode.In(r, unicode.White_Space, unicode.Prepended_Concatenation_Mark, neverIgnorable)
}

func foldsToASCII(mixed, ascii string) bool {
	var folded strings.Builder
	for _, r := range mixed {
		if r < utf8.RuneSelf {
			folded.WriteRune(unicode.ToLower(r))
			continue
		}
		if defaultIgnorable(r) {
			continue
		}
		form, ok := asciiForms[r]
		if !ok {
			return false
		}
		folded.WriteString(form)
	}
	return folded.String() == strings.ToLower(ascii)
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
	var same []string
	for _, e := range entries {
		efi, err := os.Lstat(filepath.Join(dir, e.Name()))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			continue
		case err != nil:
			return "", false, err
		}
		if os.SameFile(efi, fi) {
			same = append(same, e.Name())
		}
	}
	switch len(same) {
	case 0:
		return "", false, fmt.Errorf("%s is in %s under no name that folder lists", name, dir)
	case 1:
		return same[0], true, nil
	}
	return "", false, &hardLinkError{name: name, dir: dir, names: same}
}

type hardLinkError struct {
	name, dir string
	names     []string
}

func (e *hardLinkError) Error() string {
	return fmt.Sprintf("%s is a file that %s lists under %d names, %s, hard links to one file, so Proctor can't tell which of them it is; give it as the folder lists it", e.name, e.dir, len(e.names), strings.Join(e.names, ", "))
}

func configSpellingProblem(config string, err error) string {
	if hl, ok := errors.AsType[*hardLinkError](err); ok {
		return fmt.Sprintf("-c %s names a file that %s lists under %d names (%s: hard links to one file), so Proctor can't tell which proctor.yaml it is; give -c as the folder lists it", config, hl.dir, len(hl.names), strings.Join(hl.names, ", "))
	}
	return "-c " + config + " can't be read: " + pathCause(err).Error()
}

func spelledOnDisk(top, rel string) (string, error) {
	parts := strings.Split(filepath.ToSlash(rel), "/")
	cur := top
	for i, part := range parts {
		if part == "." {
			continue
		}
		name, found, err := nameOnDisk(cur, part)
		if err != nil || !found {
			return path.Join(parts...), err
		}
		parts[i] = name
		cur = filepath.Join(cur, name)
	}
	return path.Join(parts...), nil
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
	unknown, gitDir   string
	gitErr            error
}

func reportProtections(ctx context.Context, who, repoArg, config string, configKnown bool, report physicalPath, stderr io.Writer) ([]protection, error) {
	var out []protection
	repo, err := gitrepo.Open(ctx, repoArg)
	unknown := ""
	switch _, plain := errors.AsType[*gitrepo.NotRepositoryError](err); {
	case plain:
		unknown = "-r " + repoArg + " isn't a folder in a Git repository"
	case gitrepo.Stopped(err):
		return nil, err
	case err != nil:
		unknown = "-r " + repoArg + ": " + err.Error()
	default:
		p, err := runProtection(who, repo, config, configKnown, stderr)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	holders, err := holderProtections(ctx, report.folder(reportFile), unknown)
	for _, h := range holders {
		if h.gitErr == nil && h.gitDir == "" && len(out) > 0 && sameFolder(out[0].top, h.top) {
			continue
		}
		out = append(out, h)
	}
	return out, err
}

func holderProtections(ctx context.Context, folder, unknown string) ([]protection, error) {
	var out []protection
	for {
		judged, inside, gitErr := gitrepo.GitDirAt(ctx, folder)
		switch {
		case gitrepo.Stopped(gitErr):
			return nil, gitErr
		case inside && len(out) == 0:
			return []protection{{gitDir: judged}}, nil
		case !inside:
			top, found := gitrepo.NearestGitHolder(folder)
			if !found && gitErr != nil {
				return append(out, protection{gitDir: folder, gitErr: gitErr}), nil
			}
			if !found {
				return out, nil
			}
			p, err := holderProtection(ctx, folder, top, unknown, gitErr)
			if err != nil {
				return out, err
			}
			out = append(out, p)
			judged = top
		}
		up := filepath.Dir(judged)
		if up == judged {
			return out, nil
		}
		folder = up
	}
}

func sameFolder(a, b string) bool {
	afi, aerr := os.Stat(a)
	bfi, berr := os.Stat(b)
	return aerr == nil && berr == nil && os.SameFile(afi, bfi)
}

func runProtection(who string, repo *gitrepo.Repo, config string, configKnown bool, stderr io.Writer) (protection, error) {
	defer closeRepo(repo, who, stderr)
	top, err := repoRoot(repo.Dir())
	if err != nil {
		return protection{}, fmt.Errorf("the repository's folder: %w", err)
	}
	p := protection{top: top, config: config}
	switch {
	case !configKnown:
		p.unknown = "Proctor couldn't tell which proctor.yaml to read"
	case integrity.ConfigPathProblem(config) != "":
		p.unknown = "-c " + config + " isn't the path of a proctor.yaml in a folder of its own"
	default:
		spelled, err := spelledOnDisk(top, config)
		if err != nil {
			p.unknown = configSpellingProblem(config, err)
			break
		}
		p.config = spelled
		p.fromReport(integrity.LoadConfig(integrity.WorkTreeSource{Root: repo.Dir()}, spelled))
	}
	return p, nil
}

func holderProtection(ctx context.Context, folder, holder, unknown string, gitErr error) (p protection, err error) {
	var repo *gitrepo.Repo
	if gitErr == nil {
		repo, gitErr = gitrepo.Open(ctx, folder)
	}
	if gitrepo.Stopped(gitErr) {
		return protection{}, gitErr
	}
	if gitErr != nil {
		if unknown == "" {
			unknown = "Git can't open the repository that holds it: " + gitErr.Error()
		}
		return protection{top: holder, config: "the repository " + holder, unknown: unknown, gitErr: gitErr}, nil
	}
	defer func() {
		if cerr := repo.Close(); cerr != nil {
			err = errors.Join(err, fmt.Errorf("closing the repository that holds it: %w", cerr))
		}
	}()
	top, err := repoRoot(repo.Dir())
	if err != nil {
		return protection{}, fmt.Errorf("the folder of its repository: %w", err)
	}
	p = protection{top: top, config: "the repository " + top, unknown: unknown}
	if p.unknown != "" {
		return p, nil
	}
	rel, err := nearestConfig(top, folder)
	switch {
	case err != nil:
		p.unknown = err.Error()
	case rel != "":
		p.config = rel + " in the repository " + top
		p.fromReport(integrity.LoadConfig(integrity.WorkTreeSource{Root: repo.Dir()}, rel))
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

func (p protection) find(ph physicalPath, kind outputKind) (rel string, protected, unreadable bool, err error) {
	if p.top == "" {
		return "", false, false, nil
	}
	if p.unknown != "" {
		_, inside, err := outputParts(ph, p.top, kind)
		return "", false, inside, err
	}
	rel, protected, err = protectedOutput(ph, p.top, p.root, p.extra, kind)
	return rel, protected, false, err
}

func fromTop(rel, given string) string {
	switch rel {
	case filepath.ToSlash(filepath.Clean(given)):
		return ""
	case "":
		return " (the repository's top level)"
	}
	return " (" + rel + " from the repository's top level)"
}

func (p protection) judge(t *reportTarget, ph physicalPath) string {
	refused := func(msg string) string {
		t.path, t.withheld = "", ""
		return msg
	}
	if p.gitDir != "" {
		return refused(p.gitDirRefusal("--report "+t.given, "give a path outside it"))
	}
	rel, protected, unreadable, err := p.find(ph, reportFile)
	switch {
	case err != nil:
		return refused("--report " + t.given + ": " + err.Error())
	case unreadable:
		t.withheld = "it is inside the repository, and Proctor couldn't read the protected paths (" + p.unknown + "), so it can't show that the report would be outside them; give a path outside the repository"
		t.path = ""
		return ""
	case !protected:
		rel, holds, _, err := p.find(ph, reportInFolderPlace)
		switch {
		case err != nil:
			return refused("--report " + t.given + ": " + err.Error())
		case holds:
			return refused(fmt.Sprintf("--report %s%s would be a file in the place of a folder that holds protected paths of %s; give a path outside them, such as one outside the repository", t.given, fromTop(rel, t.given), p.config))
		}
		return ""
	}
	return refused(fmt.Sprintf("--report %s%s is inside the protected paths of %s; a report is written outside them, so a run never changes the files it checks and its report can't be committed among them: give a path outside them, such as one outside the repository", t.given, fromTop(rel, t.given), p.config))
}

func (p protection) gitDirRefusal(what, fix string) string {
	if p.gitErr != nil {
		return fmt.Sprintf("%s is inside %s, and Git couldn't tell whether that is a Git directory, where Git keeps the repository's own files (%v); Proctor writes nothing there: %s", what, p.gitDir, p.gitErr, fix)
	}
	return fmt.Sprintf("%s is inside %s, a Git directory, where Git keeps the repository's own files; Proctor writes nothing there: %s", what, p.gitDir, fix)
}

func gitDirPart(ph physicalPath) (string, bool) {
	sep := string(filepath.Separator)
	parts := strings.Split(ph.path(), sep)
	for i, part := range parts {
		if foldsToASCII(part, ".git") {
			return strings.Join(parts[:i+1], sep), true
		}
	}
	return "", false
}

func screenFolder(ctx context.Context, given string, ph physicalPath, kind outputKind, fromTMPDIR bool, also ...protection) error {
	outside := "give a folder outside "
	if fromTMPDIR {
		outside = "set TMPDIR to a folder outside "
	}
	if dir, ok := gitDirPart(ph); ok {
		return invalidPath("%s", protection{gitDir: dir}.gitDirRefusal(given, outside+"it"))
	}
	holders, err := holderProtections(ctx, ph.folder(kind), "")
	if gitrepo.Stopped(err) {
		return fmt.Errorf("%s: %w", given, err)
	}
	if err != nil {
		return invalidPath("%s: %v", given, err)
	}
	for _, h := range append(holders, also...) {
		if h.gitDir != "" {
			return invalidPath("%s", h.gitDirRefusal(given, outside+"it"))
		}
		rel, protected, unreadable, err := h.find(ph, kind)
		switch {
		case err != nil:
			return invalidPath("%s: %v", given, err)
		case unreadable:
			return invalidPath("%s is inside the repository %s, and Proctor couldn't read its protected paths (%s), so it can't show that the folder is outside them: %sthat repository", given, h.top, h.unknown, outside)
		case protected && kind == tempRoot:
			return invalidPath("%s%s is inside the protected paths of %s; Proctor writes nothing among them, so no run changes the files another run checks: %sthem", given, fromTop(rel, given), h.config, outside)
		case protected:
			return invalidPath("%s%s is inside the protected paths of %s, or holds some of them; Proctor writes nothing among them, so no run changes the files another run checks: %sthem, such as one outside that repository", given, fromTop(rel, given), h.config, outside)
		}
	}
	return nil
}

func screenOutputFolder(ctx context.Context, shown string, ph physicalPath, root string, fromTMPDIR bool) (bool, error) {
	if insideRepo(ph.existing, ph.path(), root) {
		return true, nil
	}
	return false, screenFolder(ctx, shown, ph, writtenFolder, fromTMPDIR)
}

func screenTempFolder(ctx context.Context, base, root, kept string) error {
	shown := lifecycle.ShownPath(base)
	ph, err := resolvePhysical(base)
	if err != nil {
		return invalidPath("the temporary folder %s: %v", shown, err)
	}
	inside, err := screenOutputFolder(ctx, shown, ph, root, true)
	switch {
	case gitrepo.Stopped(err):
		return fmt.Errorf("the temporary folder %w", err)
	case err != nil:
		return invalidPath("the temporary folder %v", err)
	case inside:
		return invalidPath("the temporary folder %s is inside the repository %s, and %s: set TMPDIR to a folder outside that repository", shown, root, kept)
	}
	return nil
}

func screenTMPDIR(ctx context.Context, cmd *cobra.Command, top string, stderr io.Writer) error {
	if comparesFolders(cmd) {
		return nil
	}
	if _, err := gitrepo.Program(ctx); err != nil {
		if _, ok := errors.AsType[*gitrepo.VersionError](err); ok || gitrepo.Stopped(err) {
			return err
		}
		return fmt.Errorf("git can't be run: %w; this command reads Git, so install it in a folder on PATH", err)
	}
	const remedy = "; set TMPDIR to a folder that exists"
	given, real, err := lifecycle.TempFolder()
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("TMPDIR %s doesn't exist%s", given, remedy)
	case errors.Is(err, syscall.ENOTDIR):
		return fmt.Errorf("TMPDIR %s is inside a file, not a folder%s", given, remedy)
	case err != nil:
		return fmt.Errorf("TMPDIR %s can't be read: %w%s", given, pathCause(err), remedy)
	}
	fi, err := os.Stat(real)
	switch {
	case err != nil:
		return fmt.Errorf("TMPDIR %s can't be read: %w%s", given, pathCause(err), remedy)
	case !fi.IsDir():
		return fmt.Errorf("TMPDIR %s isn't a folder%s", given, remedy)
	}
	if _, err := os.Lstat(filepath.Join(real, ".git")); errors.Is(err, fs.ErrPermission) {
		return fmt.Errorf("TMPDIR %s can't be read: %w; set TMPDIR to a folder you can read and write", given, pathCause(err))
	}
	ph, err := resolvePhysical(real)
	if err != nil {
		return fmt.Errorf("TMPDIR %s: %w", given, err)
	}
	own, err := commandProtection(ctx, cmd, top, stderr)
	if err != nil {
		return err
	}
	return screenFolder(ctx, "TMPDIR "+given, ph, tempRoot, true, own...)
}

func commandProtection(ctx context.Context, cmd *cobra.Command, top string, stderr io.Writer) ([]protection, error) {
	config := cmd.Flags().Lookup("config")
	if top == "" || config == nil {
		return nil, nil
	}
	if !config.Changed {
		_, err := os.Lstat(filepath.Join(top, filepath.FromSlash(config.Value.String())))
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
	}
	repo, err := gitrepo.Open(ctx, cmd.Flags().Lookup("repo").Value.String())
	if err != nil {
		return nil, fmt.Errorf("-r: %w", err)
	}
	p, err := runProtection(cmd.CommandPath(), repo, config.Value.String(), true, stderr)
	if err != nil {
		return nil, err
	}
	return []protection{p}, nil
}

func screenReport(ctx context.Context, who, given, repoArg, config string, configKnown bool, stderr io.Writer) (reportTarget, error) {
	t := reportTarget{given: given}
	if given == "" {
		return t, nil
	}
	if last, _ := utf8.DecodeLastRuneInString(given); isSeparator(last) {
		return t, fmt.Errorf("--report %s ends in a separator, so it names a folder; give the path of the report file", given)
	}
	if base := given[strings.LastIndexFunc(given, isSeparator)+1:]; base == "." || base == ".." {
		return t, fmt.Errorf("--report %s ends in %q, so it names a folder; give the path of the report file", given, base)
	}
	ph, err := resolvePhysical(given)
	if err != nil {
		return t, fmt.Errorf("--report %s: %w", given, err)
	}
	if dir, ok := gitDirPart(ph); ok {
		return t, errors.New(protection{gitDir: dir}.gitDirRefusal("--report "+given, "give a path outside it"))
	}
	ps, err := reportProtections(ctx, who, repoArg, config, configKnown, ph, stderr)
	if err != nil {
		return t, fmt.Errorf("--report %s: %w", given, err)
	}
	for _, p := range ps {
		if msg := p.judge(&t, ph); msg != "" {
			return t, errors.New(msg)
		}
	}
	target, err := checkReportPath(given, ph)
	if err != nil {
		t.withheld = ""
		return t, fmt.Errorf("--report %w", err)
	}
	if t.withheld == "" {
		t.path = target
	}
	return t, nil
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
