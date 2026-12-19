package protdiff

import (
	"fmt"
	"slices"
	"strings"

	"proctor/internal/gitrepo"
	"proctor/internal/model"
	"proctor/internal/transcript"
)

type tamperSide struct {
	tree     map[string]gitrepo.Entry
	cfg      *model.Config
	scenario map[string]scenarioVersion
}

func compareTampering(repo Source, configPath string, protected []string, baseFound bool, b, h tamperSide, res *Result) error {
	if !baseFound {
		return nil
	}
	wasExtra, nowExtra := protectedPaths(repo, b.tree, configPath), protectedPaths(repo, h.tree, configPath)
	extra := append(append([]string(nil), wasExtra...), nowExtra...)
	var changed []string
	for _, p := range protected {
		if changedEntry(b.tree, h.tree, p) {
			changed = append(changed, p)
		}
	}
	reader := &bindingReader{repo: repo, configPath: configPath, decoded: map[string]map[string]any{}}
	bb, err := reader.read(b.tree, changed)
	if err != nil {
		return err
	}
	hb, err := reader.read(h.tree, changed)
	if err != nil {
		return err
	}
	ab, ah := bb, hb
	if len(bb)+len(hb) > 0 || slices.ContainsFunc(res.Expectations, func(e ExpectationChange) bool { return e.What == whatIdentity }) {
		if ab, err = reader.read(b.tree, protected); err != nil {
			return err
		}
		if ah, err = reader.read(h.tree, protected); err != nil {
			return err
		}
	}
	res.Weakenings = append(res.Weakenings, compareBindings(b, h, bb, hb, fakeEndpoints(b.cfg, h.cfg, ab, ah))...)
	if b.cfg != nil && h.cfg != nil {
		res.Weakenings = append(res.Weakenings, compareEnvironment(b.cfg, h.cfg)...)
		res.Weakenings = append(res.Weakenings, redactionAdded(b.cfg, h.cfg)...)
		res.Weakenings = append(res.Weakenings, identityTypesChanged(b.cfg, h.cfg)...)
		ws, es := stepIdentitiesChanged(res.Expectations, res.Weakenings, b.cfg, h.cfg, ab, ah)
		res.Weakenings = append(res.Weakenings, ws...)
		res.Expectations = es
	}
	ew, ei, err := environmentFilesChanged(repo, configPath, extra, b, h, bb, hb, res.routeFiles)
	if err != nil {
		return err
	}
	res.Weakenings = append(res.Weakenings, ew...)
	res.Information = append(res.Information, ei...)
	pb, err := reader.read(b.tree, protected)
	if err != nil {
		return err
	}
	ph, err := reader.read(h.tree, protected)
	if err != nil {
		return err
	}
	di, err := detectsProctor(repo, configPath, extra, b, h, pb, ph)
	if err != nil {
		return err
	}
	res.Information = append(res.Information, di...)
	res.Weakenings = append(res.Weakenings, protectionNarrowed(repo, configPath, wasExtra, nowExtra, b.tree, h.tree)...)
	aw, err := approvalsRefreshed(repo, configPath, extra, b.tree, h.tree)
	if err != nil {
		return err
	}
	res.Weakenings = append(res.Weakenings, aw...)
	gw, err := gatesChanged(repo, configPath, extra, b.tree, h.tree)
	if err != nil {
		return err
	}
	res.Weakenings = withoutCoveredEnvironment(append(res.Weakenings, gw...))
	sw, sp, err := suppressionsAdded(repo, configPath, extra, b, h)
	if err != nil {
		return err
	}
	res.Weakenings = append(res.Weakenings, sw...)
	res.suppressions = sp
	return nil
}

const otherBytesPrefix, otherBytesSuffix = "file ", ": holds other bytes"

func otherBytes(p string) string {
	return otherBytesPrefix + p + otherBytesSuffix
}

func otherBytesFile(change string) (string, bool) {
	p, ok := strings.CutPrefix(change, otherBytesPrefix)
	if !ok {
		return "", false
	}
	return strings.CutSuffix(p, otherBytesSuffix)
}

func withoutCoveredEnvironment(ws []Weakening) []Weakening {
	covered := map[string]bool{}
	for _, w := range ws {
		if w.Kind == "environment_script_changed" {
			continue
		}
		covered[w.File] = true
		for _, c := range w.Changes {
			if p, ok := otherBytesFile(c); ok {
				covered[p] = true
			}
		}
	}
	return slices.DeleteFunc(ws, func(w Weakening) bool {
		return w.Kind == "environment_script_changed" && covered[w.File]
	})
}

func changedEntry(bt, ht map[string]gitrepo.Entry, p string) bool {
	be, inBase := bt[p]
	he, inHead := ht[p]
	return inBase != inHead || be.OID != he.OID || be.Mode != he.Mode
}

func blobOf(repo Source, tree map[string]gitrepo.Entry, p string) ([]byte, error) {
	e, ok := tree[p]
	if !ok || !e.Regular() {
		return nil, nil
	}
	return repo.Blob(e.OID)
}

func fileChangeText(repo Source, bt, ht map[string]gitrepo.Entry, p string) (string, error) {
	be, inBase := bt[p]
	he, inHead := ht[p]
	switch {
	case !inBase:
		return "was added", nil
	case !inHead:
		return "was removed", nil
	case be.OID == he.OID:
		return fmt.Sprintf("mode %s became %s", be.Mode, he.Mode), nil
	}
	was, err := blobOf(repo, bt, p)
	if err != nil {
		return "", err
	}
	now, err := blobOf(repo, ht, p)
	if err != nil {
		return "", err
	}
	return transcript.Compare(was, now, 0, true).Changed(), nil
}

func someOf(paths []string, n int) string {
	if len(paths) <= n {
		return strings.Join(paths, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(paths[:n], ", "), len(paths)-n)
}
