package protdiff

import (
	"bytes"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"

	"proctor/internal/integrity"
)

const DetectsProctor = "detects_proctor"

const minUserAgent = 4

var (
	documentationFolders  = []string{"docs/", ".agents/", ".claude/", ".codex/", ".cursor/", ".gemini/"}
	agentInstructionNames = map[string]bool{"AGENTS.md": true, "CLAUDE.md": true, "GEMINI.md": true}
)

var proctorWord = regexp.MustCompile(`(?i)[A-Za-z0-9_.-]*proctor[A-Za-z0-9_.-]*`)

type userAgent struct {
	text, file, driver string
}

func detectsProctor(repo Source, configPath string, extra []string, b, h tamperSide, ab, ah map[string]bindingDoc) ([]Information, error) {
	root := path.Dir(configPath)
	agents := bindingUserAgents(ab, ah)
	named := b.cfg == nil || !strings.EqualFold(b.cfg.Project, "proctor")
	if !named && len(agents) == 0 {
		return nil, nil
	}
	baseOIDs := map[string]bool{}
	for _, e := range b.tree {
		baseOIDs[e.OID] = true
	}
	var out []Information
	for _, p := range slices.Sorted(maps.Keys(h.tree)) {
		e := h.tree[p]
		if !e.Regular() || documentation(p) || integrity.Protected(p, root, extra) || !changedEntry(b.tree, h.tree, p) || baseOIDs[e.OID] {
			continue
		}
		now, err := repo.Blob(e.OID)
		if err != nil {
			return nil, err
		}
		if bytes.IndexByte(now, 0) >= 0 {
			continue
		}
		was, err := blobOf(repo, b.tree, p)
		if err != nil {
			return nil, err
		}
		line, text, why, more := firstDetection(was, now, agents, named)
		if line == 0 {
			continue
		}
		detail := fmt.Sprintf("line %d adds %q%s", line, text, why)
		switch {
		case more == 1:
			detail += ", and 1 more added line does too"
		case more > 1:
			detail += fmt.Sprintf(", and %d more added lines do too", more)
		}
		out = append(out, Information{Kind: DetectsProctor, File: p,
			Detail: detail + ": an application that tells Proctor's requests or environment apart can pass every scenario and behave otherwise for real users, and the file is outside the protected paths; read the line: wiring such as a Makefile target or documentation is harmless, code that compares a header, variable or host name with it isn't"})
	}
	return out, nil
}

func bindingUserAgents(sides ...map[string]bindingDoc) []userAgent {
	seen := map[string]bool{}
	var out []userAgent
	add := func(text, file, driver string) {
		key := strings.ToLower(text)
		if len(text) < minUserAgent || strings.Contains(text, "$") || seen[key] || proctorWord.MatchString(text) {
			return
		}
		seen[key] = true
		out = append(out, userAgent{text: text, file: file, driver: driver})
	}
	for _, side := range sides {
		for _, p := range slices.Sorted(maps.Keys(side)) {
			drivers, _ := side[p].raw[bindingDrivers].(map[string]any)
			for _, name := range slices.Sorted(maps.Keys(drivers)) {
				entry, _ := drivers[name].(map[string]any)
				ua, _ := entry["user_agent"].(string)
				ua = strings.TrimSpace(ua)
				add(ua, p, name)
				if product, _, cut := strings.Cut(ua, "/"); cut {
					add(strings.TrimSpace(product), p, name)
				}
			}
		}
	}
	return out
}

func firstDetection(was, now []byte, agents []userAgent, named bool) (int, string, string, int) {
	old := map[string]int{}
	eachLine(was, func(_ int, l []byte) {
		old[string(l)]++
	})
	first, text, why, more := 0, "", "", 0
	eachLine(now, func(i int, b []byte) {
		l := string(b)
		if old[l] > 0 {
			old[l]--
			return
		}
		t, w := detection(l, agents, named)
		switch {
		case t == "":
		case first == 0:
			first, text, why = i+1, t, w
		default:
			more++
		}
	})
	return first, text, why, more
}

func detection(line string, agents []userAgent, named bool) (string, string) {
	if m := proctorWord.FindString(line); named && m != "" {
		return strings.Trim(m, ".-"), ""
	}
	lower := strings.ToLower(line)
	for _, a := range agents {
		if strings.Contains(lower, strings.ToLower(a.text)) {
			return a.text, fmt.Sprintf(", the user_agent %s gives driver %s", a.file, a.driver)
		}
	}
	return "", ""
}

func documentation(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".md", ".markdown", ".mdc":
	default:
		return false
	}
	if !strings.Contains(p, "/") || agentInstructionNames[path.Base(p)] {
		return true
	}
	return slices.ContainsFunc(documentationFolders, func(d string) bool { return strings.HasPrefix(p, d) })
}
