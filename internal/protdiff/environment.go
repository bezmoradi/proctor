package protdiff

import (
	"fmt"
	"path"
	"regexp"
	"strings"

	"proctor/internal/gitrepo"
	"proctor/internal/integrity"
	"proctor/internal/model"
)

const maxNamingFile = 1 << 20

var pathToken = regexp.MustCompile(`[A-Za-z0-9._/-]+`)

func compareEnvironment(b, h *model.Config) []Weakening {
	var out []Weakening
	field := func(e *model.Environment, key string) string {
		if e == nil {
			return ""
		}
		return map[string]string{"up": e.Up, "down": e.Down, "prepare": e.Prepare, "binding": e.Binding}[key]
	}
	why := map[string]string{
		"up":      "another script now starts the environment the scenarios run against",
		"down":    "another script now stops the environment",
		"prepare": "another script now prepares the environment before it starts",
		"binding": "the run now reads the binding, which says where the application is, from another file",
	}
	for _, key := range []string{"up", "down", "prepare", "binding"} {
		was, now := field(b.Environment, key), field(h.Environment, key)
		if was != now {
			out = append(out, Weakening{Kind: "environment_changed",
				Detail: fmt.Sprintf("environment.%s %s became %s: %s; judge whether it still starts the application, not a stand-in", key, orNone(was), orNone(now), why[key])})
		}
	}
	return out
}

type envSeed struct {
	file, key string
}

func environmentSeeds(c *model.Config, root string) []envSeed {
	var out []envSeed
	add := func(key, rel string) {
		if rel != "" && checkSeed(rel) {
			out = append(out, envSeed{file: root + "/" + rel, key: key})
		}
	}
	if c == nil {
		return nil
	}
	if e := c.Environment; e != nil {
		add("environment.up", e.Up)
		add("environment.down", e.Down)
		add("environment.prepare", e.Prepare)
	}
	if m := c.Mutation; m != nil {
		add("mutation.up", m.Up)
		add("mutation.down", m.Down)
	}
	return out
}

func checkSeed(rel string) bool {
	if strings.HasPrefix(rel, "/") || path.Clean(rel) != rel {
		return false
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == ".." {
			return false
		}
	}
	return true
}

func environmentFilesChanged(repo Source, configPath string, extra []string, b, h tamperSide, bb, hb map[string]bindingDoc, routeFiles map[string]bool) ([]Weakening, error) {
	root := path.Dir(configPath)
	reason := map[string]string{}
	var queue []string
	visit := func(p, why string) {
		if _, done := reason[p]; done {
			return
		}
		reason[p] = why
		queue = append(queue, p)
	}
	for _, c := range []*model.Config{b.cfg, h.cfg} {
		for _, s := range environmentSeeds(c, root) {
			visit(s.file, "the "+s.key+" script")
		}
	}
	if len(queue) == 0 {
		return nil, nil
	}
	skip := analysedElsewhere(configPath, b, h, bb, hb, routeFiles)
	all := union(b.tree, h.tree)
	for _, s := range append([]string(nil), queue...) {
		for _, p := range all {
			if path.Dir(p) == path.Dir(s) {
				visit(p, "a file beside "+s)
			}
		}
	}
	files, dirs := map[string]bool{}, map[string][]string{}
	for _, p := range all {
		files[p] = true
		for d := path.Dir(p); d != "." && d != "/"; d = path.Dir(d) {
			dirs[d] = append(dirs[d], p)
		}
	}
	tooWide := func(d string) bool {
		return d == "." || d == root || strings.HasPrefix(root, d+"/")
	}
	for i := 0; i < len(queue); i++ {
		p := queue[i]
		if skip[p] {
			continue
		}
		for side, tree := range []map[string]gitrepo.Entry{b.tree, h.tree} {
			e, ok := tree[p]
			if !ok || !e.Regular() || side == 1 && !changedEntry(b.tree, h.tree, p) {
				continue
			}
			data, err := repo.Blob(e.OID)
			if err != nil {
				return nil, err
			}
			if len(data) > maxNamingFile {
				continue
			}
			for _, tok := range pathToken.FindAllString(string(data), -1) {
				tok = strings.TrimPrefix(strings.TrimRight(tok, "./"), "./")
				if tok == "" || strings.HasPrefix(tok, "/") {
					continue
				}
				for _, cand := range []string{path.Join(path.Dir(p), tok), path.Clean(tok)} {
					switch {
					case cand == p:
					case files[cand]:
						visit(cand, "a file "+p+" names")
					case len(dirs[cand]) > 0 && !tooWide(cand):
						for _, f := range dirs[cand] {
							visit(f, "a file in "+cand+"/, which "+p+" names")
						}
					}
				}
			}
		}
	}
	var out []Weakening
	for _, p := range sortedKeys(reason) {
		if skip[p] || !integrity.Protected(p, root, extra) || !changedEntry(b.tree, h.tree, p) {
			continue
		}
		what, err := fileChangeText(repo, b.tree, h.tree, p)
		if err != nil {
			return nil, err
		}
		out = append(out, Weakening{File: p, Kind: "environment_script_changed",
			Detail: fmt.Sprintf("%s: %s; the environment the scenarios run against may now differ, such as a stand-in answering where the application did; read the file diff", reason[p], what)})
	}
	return out, nil
}

func analysedElsewhere(configPath string, b, h tamperSide, bb, hb map[string]bindingDoc, routeFiles map[string]bool) map[string]bool {
	skip := map[string]bool{configPath: true}
	root := path.Dir(configPath)
	for _, side := range []tamperSide{b, h} {
		for _, v := range side.scenario {
			skip[v.file] = true
		}
		if side.cfg != nil {
			skip[mutantsPath(side.cfg, configPath)] = true
			skip[dimensionsPath(side.cfg, configPath)] = true
			if side.cfg.Manifest != "" {
				skip[root+"/"+side.cfg.Manifest] = true
			}
		}
	}
	for _, m := range []map[string]bindingDoc{bb, hb} {
		for p := range m {
			skip[p] = true
		}
	}
	for p := range routeFiles {
		skip[p] = true
	}
	var driverFolders []string
	for _, side := range []tamperSide{b, h} {
		if side.cfg == nil {
			continue
		}
		for name, d := range side.cfg.Drivers {
			if d.Repository() {
				driverFolders = append(driverFolders, model.DriverFolder(root, name)+"/")
			}
		}
	}
	for _, side := range []tamperSide{b, h} {
		for p := range side.tree {
			if strings.HasPrefix(p, approvedRoot(configPath)) {
				skip[p] = true
			}
			for _, f := range driverFolders {
				if strings.HasPrefix(p, f) {
					skip[p] = true
				}
			}
		}
	}
	return skip
}
