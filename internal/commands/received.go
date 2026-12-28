package commands

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/gitrepo"
	"proctor/internal/integrity"
	"proctor/internal/lifecycle"
	"proctor/internal/model"
	"proctor/internal/runner"
)

const (
	receivedFormat   = "proctor-received/1"
	receivedManifest = "manifest.json"
	receivedBase     = "proctor-received"
)

var safeSegment = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

type receivedEntry struct {
	Specification  string `json:"specification"`
	Scenario       string `json:"scenario"`
	File           string `json:"file"`
	SHA256         string `json:"sha256"`
	Approved       string `json:"approved"`
	ApprovedSHA256 string `json:"approved_sha256,omitempty"`
	Result         string `json:"result"`
	ScenarioResult string `json:"scenario_result"`
}

type receivedDoc struct {
	Format         string            `json:"format"`
	RunID          string            `json:"run_id"`
	Mode           string            `json:"mode"`
	ProctorVersion string            `json:"proctor_version"`
	Repository     string            `json:"repository"`
	Commit         string            `json:"commit,omitempty"`
	Config         string            `json:"config"`
	Inputs         map[string]string `json:"sha256"`
	ScrubSHA256    string            `json:"scrub_sha256"`
	AppLogsSHA256  string            `json:"app_logs_sha256"`
	WrittenAt      string            `json:"written_at"`
	Transcripts    []receivedEntry   `json:"transcripts"`
	Logs           []receivedEntry   `json:"logs"`
}

type receivedDir struct {
	dir  string
	repo string
}

type pathError struct {
	code int
	msg  string
}

func (e *pathError) Error() string { return e.msg }

func invalidPath(format string, args ...any) error {
	return &pathError{code: exitInvalid, msg: fmt.Sprintf(format, args...)}
}

func pathErrorCode(err error) int {
	if pe, ok := errors.AsType[*pathError](err); ok {
		return pe.code
	}
	return exitError
}

func wantsTranscripts(rep *integrity.Report) bool {
	for _, s := range rep.Specs {
		for i := range s.Spec.Scenarios {
			if s.Spec.Scenarios[i].TranscriptWanted() || s.Spec.Scenarios[i].ApprovedLogWanted() {
				return true
			}
		}
	}
	return false
}

func scrubSHA(cfg *model.Config) string {
	data, _ := json.Marshal(cfg.Transcripts)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func appLogsSHA(cfg *model.Config) string {
	data, _ := json.Marshal(cfg.AppLogs)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func inputHashes(rep *integrity.Report) map[string]string {
	out := map[string]string{}
	for k, v := range rep.Hashes {
		if !rep.IsApproved(k) {
			out[k] = v
		}
	}
	return out
}

func projectSegment(name string) string {
	if safeSegment.MatchString(name) {
		return name
	}
	var b strings.Builder
	for _, r := range name {
		if r < 0x80 && (r == '-' || r == '_' || r == '.' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	s := strings.TrimLeft(b.String(), "._-")
	if len(s) > 64 {
		s = s[:64]
	}
	if s == "" {
		return "project"
	}
	return s
}

func repoRoot(dir string) (string, error) {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	return filepath.Abs(real)
}

func insideRepo(existing, real, root string) bool {
	if r, err := filepath.Rel(root, real); err == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return true
	}
	rfi, err := os.Stat(root)
	if err != nil {
		return true
	}
	_, inside := below(existing, rfi)
	return inside
}

func below(d string, top fs.FileInfo) ([]string, bool) {
	var parts []string
	for {
		if dfi, err := os.Stat(d); err == nil && os.SameFile(dfi, top) {
			return parts, true
		}
		up := filepath.Dir(d)
		if up == d {
			return nil, false
		}
		parts = append([]string{filepath.Base(d)}, parts...)
		d = up
	}
}

const receivedOutside = "received transcripts are written outside it, so a run never changes the checkout and they can't be committed by mistake"

func privateFolder(p string) error {
	shown := lifecycle.ShownPath(p)
	fi, err := os.Lstat(p)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if err := os.Mkdir(p, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("%s: %w", shown, pathCause(err))
		}
		if fi, err = os.Lstat(p); err != nil {
			return fmt.Errorf("%s: %w", shown, pathCause(err))
		}
	case err != nil:
		return fmt.Errorf("%s: %w", shown, pathCause(err))
	}
	switch {
	case fi.Mode()&fs.ModeSymlink != 0:
		return invalidPath("%s is a symbolic link; Proctor writes only into real folders", shown)
	case !fi.IsDir():
		return invalidPath("%s isn't a folder", shown)
	case !ownedByMe(fi):
		return invalidPath("%s belongs to another user; Proctor writes only into folders of your own", shown)
	case fi.Mode().Perm()&0o022 != 0:
		return invalidPath("%s can be written by other users (mode %s); Proctor writes only into folders only you can write", shown, fi.Mode().Perm())
	}
	return nil
}

func checkReceivedFlag(ctx context.Context, flag, root string) (string, bool, error) {
	ph, err := resolvePhysical(flag)
	if err != nil {
		return "", false, invalidPath("--received %s: %v", flag, err)
	}
	target, _, err := ph.target(flag)
	if err != nil {
		return "", false, invalidPath("--received %s: %v", flag, err)
	}
	screen := func() error {
		inside, err := screenOutputFolder(ctx, flag, ph, root, false)
		switch {
		case gitrepo.Stopped(err):
			return fmt.Errorf("--received %w", err)
		case err != nil:
			return invalidPath("--received %v", err)
		case inside:
			return invalidPath("--received %s is inside the repository; %s", flag, receivedOutside)
		}
		return nil
	}
	fi, err := os.Lstat(target)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return target, true, screen()
	case err != nil:
		return "", false, fmt.Errorf("--received %s: %w", flag, pathCause(err))
	case fi.Mode()&fs.ModeSymlink != 0:
		return "", false, invalidPath("--received %s is a symbolic link; give a real folder, new or empty", flag)
	case !fi.IsDir():
		return "", false, invalidPath("--received %s isn't a folder", flag)
	}
	return target, false, screen()
}

func entryCount(n int) string {
	return fmt.Sprintf("%d %s", n, plural.Word(n, "entry", "entries"))
}

func defaultReceivedBase(ctx context.Context, project, root string) (string, error) {
	_, real, err := lifecycle.TempFolder()
	if err != nil {
		return "", err
	}
	base := filepath.Join(real, receivedBase, projectSegment(project))
	return base, screenTempFolder(ctx, base, root, receivedOutside)
}

func prepareReceived(ctx context.Context, flag, repoDir string, rep *integrity.Report, runID string) (*receivedDir, error) {
	root, err := repoRoot(repoDir)
	if err != nil {
		return nil, err
	}
	needed := wantsTranscripts(rep)
	if flag != "" {
		dir, isNew, err := checkReceivedFlag(ctx, flag, root)
		if err != nil {
			return nil, err
		}
		if !isNew {
			entries, err := os.ReadDir(dir)
			if err != nil {
				return nil, err
			}
			if len(entries) > 0 {
				return nil, invalidPath("--received %s isn't empty (%s); give a new or empty folder, so proctor approve reads only this run's files", flag, entryCount(len(entries)))
			}
		}
		if !needed {
			return nil, nil
		}
		if isNew {
			if err := os.Mkdir(dir, 0o700); err != nil {
				return nil, err
			}
		}
		if err := privateFolder(dir); err != nil {
			return nil, err
		}
		return &receivedDir{dir: dir, repo: root}, nil
	}
	if !needed {
		return nil, nil
	}
	base, err := defaultReceivedBase(ctx, rep.Config.Project, root)
	if err != nil {
		return nil, err
	}
	for _, p := range []string{filepath.Dir(base), base} {
		if err := privateFolder(p); err != nil {
			return nil, err
		}
	}
	dir := filepath.Join(base, runID)
	if err := os.Mkdir(dir, 0o700); err != nil {
		return nil, err
	}
	if err := privateFolder(dir); err != nil {
		return nil, err
	}
	return &receivedDir{dir: dir, repo: root}, nil
}

func receivedName(name string) (string, bool) {
	for _, suffix := range []string{model.TranscriptSuffix, model.ApprovedLogSuffix} {
		if id, ok := strings.CutSuffix(name, suffix); ok {
			return id, true
		}
	}
	return "", false
}

func (d *receivedDir) write(specID, name string, data []byte) (string, error) {
	id, ok := receivedName(name)
	if !ok {
		return "", fmt.Errorf("%q isn't the name of a received transcript or log", name)
	}
	for _, seg := range []string{specID, id} {
		if !safeSegment.MatchString(seg) {
			return "", fmt.Errorf("%q can't name a received file", seg)
		}
	}
	sub := filepath.Join(d.dir, specID)
	if err := privateFolder(sub); err != nil {
		return "", err
	}
	if err := writePrivate(filepath.Join(sub, name), data); err != nil {
		return "", err
	}
	return specID + "/" + name, nil
}

func (d *receivedDir) finish(out *runner.Outcome, rep *integrity.Report, mode, commit string) error {
	doc := receivedDoc{Format: receivedFormat, RunID: out.RunID, Mode: mode, ProctorVersion: Version, Repository: d.repo, Commit: commit,
		Config: rep.ConfigPath, Inputs: inputHashes(rep), ScrubSHA256: scrubSHA(rep.Config), AppLogsSHA256: appLogsSHA(rep.Config),
		WrittenAt: time.Now().UTC().Format(time.RFC3339), Transcripts: []receivedEntry{}, Logs: []receivedEntry{}}
	entry := func(owner string, tr *runner.TranscriptResult) receivedEntry {
		return receivedEntry{Specification: tr.SpecID, Scenario: owner, File: tr.Received, SHA256: tr.ReceivedSHA256,
			Approved: tr.ApprovedPath, ApprovedSHA256: tr.ApprovedSHA256, Result: tr.Result, ScenarioResult: string(tr.Own)}
	}
	listed := map[string]bool{}
	add := func(list *[]receivedEntry, owner string, tr *runner.TranscriptResult) {
		if tr == nil {
			return
		}
		e := entry(owner, tr)
		if e.File != "" && listed[e.File] {
			return
		}
		listed[e.File] = true
		*list = append(*list, e)
	}
	for _, sc := range out.Scenarios {
		add(&doc.Transcripts, sc.ID, sc.Transcript)
		add(&doc.Logs, sc.ID, sc.ApprovedLog)
	}
	for _, t := range out.Tables {
		add(&doc.Logs, t.ID, t.ApprovedLog)
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	out.Received = lifecycle.ShownPath(d.dir)
	return writePrivate(filepath.Join(d.dir, receivedManifest), append(data, '\n'))
}
