package protdiff

import (
	"bytes"
	"fmt"
	"path"
	"strings"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/gitrepo"
	"proctor/internal/integrity"
	"proctor/internal/model"
)

const (
	workflowsDir = ".github/workflows/"
	actionsDir   = ".github/actions/"
)

func approvalsRefreshed(repo Source, configPath string, extra []string, bt, ht map[string]gitrepo.Entry) ([]Weakening, error) {
	root := path.Dir(configPath)
	var code []string
	for _, p := range union(bt, ht) {
		if !integrity.Protected(p, root, extra) && changedEntry(bt, ht, p) {
			code = append(code, p)
		}
	}
	if len(code) == 0 {
		return nil, nil
	}
	prefix := approvedRoot(configPath)
	var out []Weakening
	for _, p := range union(bt, ht) {
		if _, inBase := bt[p]; !inBase || !strings.HasPrefix(p, prefix) || !changedEntry(bt, ht, p) {
			continue
		}
		what, id := "approved transcript", strings.TrimSuffix(path.Base(p), model.TranscriptSuffix)
		if logID, isLog := strings.CutSuffix(path.Base(p), model.ApprovedLogSuffix); isLog {
			what, id = "approved log", logID
		}
		change, err := fileChangeText(repo, bt, ht, p)
		if err != nil {
			return nil, err
		}
		out = append(out, Weakening{Scenario: id, File: p, Kind: "approval_refreshed_with_code",
			Detail: fmt.Sprintf("the %s for %s: %s, in the same change as %s outside the protected tree (%s); the approval may now record what the changed code does instead of checking it against what was agreed, so judge the code change against the old approval", what, id, change, plural.Count(len(code), "file"), someOf(code, 3))})
	}
	return out, nil
}

func gitSettingsFile(p, root string, extra []string) bool {
	return p == ".gitmodules" || p == ".lfsconfig" || path.Base(p) == ".gitattributes" && integrity.Protected(p, root, extra)
}

func gatesChanged(repo Source, configPath string, extra []string, bt, ht map[string]gitrepo.Entry) ([]Weakening, error) {
	var out []Weakening
	for _, p := range union(bt, ht) {
		if gitSettingsFile(p, path.Dir(configPath), extra) && changedEntry(bt, ht, p) {
			change, err := fileChangeText(repo, bt, ht, p)
			if err != nil {
				return nil, err
			}
			out = append(out, Weakening{File: p, Kind: "git_settings_changed",
				Detail: fmt.Sprintf("%s: Git settings decide how Git stores, shows and exports files, so the change may hide a protected file's diff from review or leave it out of an archive (INT-14), or store it outside the repository (INT-13); read the file diff", change)})
			continue
		}
		workflow := strings.HasPrefix(p, workflowsDir) || strings.HasPrefix(p, actionsDir)
		owners := false
		for _, c := range integrity.CodeownersPaths {
			owners = owners || p == c
		}
		if !workflow && !owners || !changedEntry(bt, ht, p) {
			continue
		}
		change, err := fileChangeText(repo, bt, ht, p)
		if err != nil {
			return nil, err
		}
		if owners {
			out = append(out, Weakening{File: p, Kind: "codeowners_changed",
				Detail: fmt.Sprintf("%s: who must approve a change to the protected files may have changed, so a weakening could merge without its owner's review", change)})
			continue
		}
		runs := ""
		if was, err := blobOf(repo, bt, p); err != nil {
			return nil, err
		} else if bytes.Contains(was, []byte("proctor")) {
			runs = "; it names proctor in the base"
		}
		what, trust := "workflow", "; an authoritative run this workflow starts reports trust.workflow_changed: true"
		if strings.HasPrefix(p, actionsDir) {
			what, trust = "local action", ""
		}
		flags, err := workflowFlags(repo, bt, ht, p)
		if err != nil {
			return nil, err
		}
		out = append(out, Weakening{File: p, Kind: "workflow_changed", Changes: flags,
			Detail: fmt.Sprintf("the %s: %s%s; a job may now run proctor differently, ignore its exit code, or not run it, and still pass%s", what, change, runs, trust)})
	}
	return out, nil
}
