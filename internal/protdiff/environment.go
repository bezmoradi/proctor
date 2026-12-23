package protdiff

import (
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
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
		return map[string]string{"up": e.Up, "down": e.Down, "prepare": e.Prepare}[key]
	}
	why := map[string]string{
		"up":      "another script now starts the environment the scenarios run against",
		"down":    "another script now stops the environment",
		"prepare": "another script now prepares the environment before it starts",
	}
	for _, key := range []string{"up", "down", "prepare"} {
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
	return out
}

func checkSeed(rel string) bool {
	if strings.HasPrefix(rel, "/") || path.Clean(rel) != rel {
		return false
	}
	return !slices.Contains(strings.Split(rel, "/"), "..")
}

func environmentFilesChanged(repo Source, configPath string, extra []string, b, h tamperSide, bb, hb map[string]bindingDoc, routeFiles map[string]bool) ([]Weakening, []Information, error) {
	root := path.Dir(configPath)
	reason := map[string]string{}
	namedBy, linked := map[string][]string{}, map[string][]string{}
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
		return nil, nil, nil
	}
	skip := analysedElsewhere(configPath, b, h, bb, hb, routeFiles)
	for _, s := range queue {
		delete(skip, s)
	}
	all := union(b.tree, h.tree)
	for _, s := range append([]string(nil), queue...) {
		for _, p := range all {
			if path.Dir(p) == path.Dir(s) {
				visit(p, "a file beside "+s)
			}
		}
	}
	baseFolders := map[string]bool{}
	for _, s := range queue {
		if _, ok := b.tree[s]; ok {
			baseFolders[path.Dir(s)] = true
		}
	}
	baseNamed := map[string]bool{}
	seeded := len(queue)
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
				return nil, nil, err
			}
			if len(data) > maxNamingFile {
				continue
			}
			text := string(data)
			for _, m := range pathToken.FindAllStringIndex(text, -1) {
				for _, tok := range namedPaths(text, m[0], m[1]) {
					for _, cand := range []string{path.Join(path.Dir(p), tok), path.Clean(tok)} {
						switch {
						case cand == p:
						case files[cand]:
							visit(cand, "a file "+p+" names")
							baseNamed[cand] = baseNamed[cand] || side == 0
							if !slices.Contains(namedBy[cand], p) {
								namedBy[cand] = append(namedBy[cand], p)
								linked[cand] = append(linked[cand], p)
							}
						case len(dirs[cand]) > 0 && !tooWide(cand):
							for _, f := range dirs[cand] {
								visit(f, "a file in "+cand+"/, which "+p+" names")
								linked[f] = append(linked[f], p)
								baseNamed[f] = baseNamed[f] || side == 0
							}
						}
					}
				}
			}
		}
	}
	protected := func(p string) bool { return integrity.Protected(p, root, extra) }
	var out []Weakening
	for _, p := range slices.Sorted(maps.Keys(reason)) {
		if skip[p] || !protected(p) || !changedEntry(b.tree, h.tree, p) {
			continue
		}
		what, err := fileChangeText(repo, b.tree, h.tree, p)
		if err != nil {
			return nil, nil, err
		}
		if _, inBase := b.tree[p]; !inBase && !baseNamed[p] && !baseFolders[path.Dir(p)] {
			out = append(out, Weakening{File: p, Kind: "environment_script_changed", addition: true,
				Detail: fmt.Sprintf("%s: %s, in a folder and by a name no environment file of the base reads; read the file", reason[p], what)})
			continue
		}
		out = append(out, Weakening{File: p, Kind: "environment_script_changed",
			Detail: fmt.Sprintf("%s: %s; the environment the scenarios run against may now differ, such as a stand-in answering where the application did; read the file diff", reason[p], what)})
	}
	trusted := map[string]bool{}
	for _, p := range queue[:seeded] {
		trusted[p] = protected(p)
	}
	for grew := true; grew; {
		grew = false
		for _, p := range queue {
			if !trusted[p] && protected(p) && slices.ContainsFunc(linked[p], func(by string) bool { return trusted[by] }) {
				trusted[p], grew = true, true
			}
		}
	}
	var info []Information
	for _, p := range slices.Sorted(maps.Keys(namedBy)) {
		namers := slices.DeleteFunc(slices.Clone(namedBy[p]), func(by string) bool { return !trusted[by] })
		if len(namers) == 0 || protected(p) || skip[p] || !changedEntry(b.tree, h.tree, p) {
			continue
		}
		what, err := fileChangeText(repo, b.tree, h.tree, p)
		if err != nil {
			return nil, nil, err
		}
		info = append(info, Information{Kind: UnprotectedEnvironmentFile, File: p,
			Detail: fmt.Sprintf("%s it, so the environment may read it: %s; it is outside the protected paths, so a change to it needs no approval: if it sets up the test rather than the application, such as a setting the test environment starts the application with, add it to protected_paths in %s", namesText(namers), what, configPath)})
	}
	return out, info, nil
}

const UnprotectedEnvironmentFile = "unprotected_environment_file"

func namedPaths(text string, start, end int) []string {
	tok := text[start:end]
	var out []string
	add := func(s string) {
		if s = strings.TrimPrefix(strings.TrimRight(s, "./"), "./"); s != "" && !strings.HasPrefix(s, "/") {
			out = append(out, s)
		}
	}
	add(tok)
	if strings.HasPrefix(tok, "/") {
		add(tok[1:])
	}
	afterVariable := start > 0 && text[start-1] == '$'
	if i := strings.Index(tok, "/"); afterVariable && i > 0 {
		add(tok[i+1:])
	}
	return out
}

func namesText(namers []string) string {
	if len(namers) == 1 {
		return namers[0] + " names"
	}
	return someOf(namers, 3) + " name"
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
			skip[discoveryPath(side.cfg, configPath)] = true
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
