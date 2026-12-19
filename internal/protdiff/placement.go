package protdiff

import (
	"fmt"
	"path"
	"slices"
	"sort"
	"strings"

	"proctor/internal/gitrepo"
	"proctor/internal/model"
	"proctor/internal/strictyaml"
)

func readManifest(repo Source, tree map[string]gitrepo.Entry, cfg *model.Config, configPath string) (*model.Manifest, string, error) {
	if cfg == nil {
		return nil, "", nil
	}
	if cfg.Manifest == "" {
		return nil, configPath + " names no manifest", nil
	}
	p := path.Dir(configPath) + "/" + cfg.Manifest
	e, ok := tree[p]
	switch {
	case !ok:
		return nil, "manifest " + p + " is missing", nil
	case !e.Regular():
		return nil, "manifest " + p + " isn't a regular file", nil
	}
	data, err := repo.Blob(e.OID)
	if err != nil {
		return nil, "", err
	}
	var man model.Manifest
	if strictyaml.Decode(data, &man) != nil {
		return nil, "manifest " + p + " doesn't decode as a manifest", nil
	}
	return &man, "", nil
}

func comparePlacement(bm, hm *model.Manifest, bc, hc *model.Config) ([]Weakening, []ExpectationChange) {
	ws := []Weakening{}
	var es []ExpectationChange
	if b, h := maxInstances(bc), maxInstances(hc); b <= 1 && h > 1 {
		ws = append(ws, Weakening{Scenario: "environment", Kind: "instances_enabled",
			Detail: fmt.Sprintf("environment.instances.max %d became %d: a run may now split the specifications among instances, so a file that relies on another having run before it on the same environment needs a group", b, h)})
	}
	if bm == nil || hm == nil {
		return ws, es
	}
	byID, byPath := map[string]model.ManifestEntry{}, map[string]model.ManifestEntry{}
	for _, e := range hm.Specifications {
		byID[e.ID], byPath[e.Path] = e, e
	}
	for _, b := range bm.Specifications {
		h, ok := byID[b.ID]
		if !ok {
			h, ok = byPath[b.Path]
		}
		if !ok {
			continue
		}
		switch {
		case b.Group != "" && h.Group != b.Group:
			ws = append(ws, Weakening{Scenario: "manifest", Step: b.ID, Kind: "group_left",
				Detail: fmt.Sprintf("specification %s left group %s (now %s): it may run on another instance than the files grouped with it, or before them", b.ID, b.Group, orNone(h.Group))})
		case b.Group == "" && h.Group != "":
			es = append(es, ExpectationChange{Scenario: "manifest", Step: b.ID, What: "group", From: "(none)", To: h.Group})
		}
		switch {
		case b.Place != "" && h.Place != b.Place:
			ws = append(ws, Weakening{Scenario: "manifest", Step: b.ID, Kind: "place_changed",
				Detail: fmt.Sprintf("specification %s changed place from %s to %s: it no longer runs %s on every instance", b.ID, b.Place, orNone(h.Place), map[string]string{model.PlaceFirst: "first", model.PlaceLast: "last"}[b.Place])})
		case b.Place == "" && h.Place != "":
			es = append(es, ExpectationChange{Scenario: "manifest", Step: b.ID, What: "place", From: "(none)", To: h.Place})
		}
		switch {
		case b.Split == "" && h.Split != "":
			ws = append(ws, Weakening{Scenario: "manifest", Step: b.ID, Kind: "split_enabled",
				Detail: fmt.Sprintf("specification %s gained split: %s: its scenarios may now run on different instances, so one that relies on another of the file having run before it on the same environment may pass or fail differently", b.ID, h.Split)})
		case b.Split != "" && h.Split != b.Split:
			es = append(es, ExpectationChange{Scenario: "manifest", Step: b.ID, What: "split", From: b.Split, To: orNone(h.Split)})
		}
	}
	return ws, es
}

func maxInstances(c *model.Config) int {
	if c == nil {
		return 1
	}
	return c.Environment.MaxInstances()
}

func expectText(ex *model.Expect) string {
	var parts []string
	for _, a := range assertionsOf(ex) {
		parts = append(parts, a.label()+" "+a.shown())
	}
	sort.Strings(parts)
	return strings.Join(parts, "; ")
}

func outcomes(st model.Step) []string {
	if len(st.ExpectOneOf) == 0 {
		return []string{expectText(st.Expect)}
	}
	var out []string
	for i := range st.ExpectOneOf {
		out = append(out, expectText(&st.ExpectOneOf[i]))
	}
	return out
}

func retryText(rt *model.Retry) string {
	if rt == nil {
		return "(none)"
	}
	return fmt.Sprintf("while %s, within %s every %s", expectText(rt.While), rt.Within, orNone(rt.Every))
}

func (d *stepDiff) compareCleanupOutcomes(b, h model.Step) {
	was := outcomes(b)
	if len(b.ExpectOneOf) > 0 || len(h.ExpectOneOf) > 0 {
		for _, o := range outcomes(h) {
			if !slices.Contains(was, o) {
				d.weaken("cleanup_outcome_added", 0, "the cleanup step now also passes on %s, so a state the scenario didn't expect to leave may no longer turn a pass into ERROR", o)
			}
		}
	}
	if bt, ht := retryText(b.Retry), retryText(h.Retry); bt != ht {
		d.change("retry", bt, ht)
	}
}
