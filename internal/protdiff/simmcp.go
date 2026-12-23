package protdiff

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

var (
	mcpTopKeys     = []string{"version", "redact", "servers"}
	mcpServerKeys  = []string{"id", "path", "info", "capabilities", "instructions", "resources", "prompts", "tool_sets", "tools", "on_initialized", "on_message"}
	mcpAnswerKeys  = []string{"info", "capabilities", "instructions", "resources", "prompts", "tools", "on_initialized"}
	mcpRedactKeys  = []string{"headers", "json_paths"}
	mcpRuleKeys    = []string{"match", "sse", "then"}
	mcpMatchKeys   = []string{"method", "params"}
	mcpServerFiles = "proctor-sim mcp configuration"
)

type mcpRule struct {
	index  int
	method string
	params map[string]any
	key    string
	answer map[string]any
}

func (r *mcpRule) what() string {
	if len(r.params) == 0 {
		return r.method
	}
	return r.method + " " + canonical(r.params)
}

type mcpServer struct {
	id      string
	path    string
	answers map[string]any
	sets    map[string]map[string]any
	rules   []*mcpRule
}

type mcpFile struct {
	path    string
	servers []*mcpServer
	redact  map[string][]string
}

func mcpShaped(doc *yaml.Node) bool {
	if doc == nil || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return false
	}
	top := doc.Content[0]
	for _, k := range nodeKeys(top) {
		if !slices.Contains(mcpTopKeys, k) {
			return false
		}
	}
	servers := nodeChild(top, "servers")
	if nodeChild(top, "version") == nil || servers == nil || servers.Kind != yaml.SequenceNode || len(servers.Content) == 0 {
		return false
	}
	for _, s := range servers.Content {
		if s.Kind != yaml.MappingNode || nodeChild(s, "id") == nil || nodeChild(s, "info") == nil {
			return false
		}
	}
	return true
}

func parseMCPFile(p string, doc *yaml.Node) (*mcpFile, error) {
	top := doc.Content[0]
	if err := checkKeys(top, "the configuration", mcpTopKeys); err != nil {
		return nil, err
	}
	if v, _ := scalarText(nodeChild(top, "version")); v != "1" {
		return nil, errors.New("version isn't 1")
	}
	f := &mcpFile{path: p, redact: map[string][]string{}}
	if n := nodeChild(top, "redact"); n != nil {
		if err := checkKeys(n, "redact", mcpRedactKeys); err != nil {
			return nil, err
		}
		for _, k := range mcpRedactKeys {
			c := nodeChild(n, k)
			if c == nil {
				continue
			}
			list, ok := scalarList(c)
			if !ok {
				return nil, fmt.Errorf("redact.%s isn't a list", k)
			}
			if k == "headers" {
				for i := range list {
					list[i] = strings.ToLower(list[i])
				}
			}
			f.redact[k] = list
		}
	}
	ids := map[string]bool{}
	for _, sn := range nodeChild(top, "servers").Content {
		s, err := parseMCPServer(sn)
		if err != nil {
			return nil, err
		}
		if ids[s.id] {
			return nil, fmt.Errorf("server id %s twice", s.id)
		}
		ids[s.id] = true
		f.servers = append(f.servers, s)
	}
	return f, nil
}

func parseMCPServer(n *yaml.Node) (*mcpServer, error) {
	if err := checkKeys(n, "a server", mcpServerKeys); err != nil {
		return nil, err
	}
	id, ok := scalarText(nodeChild(n, "id"))
	if !ok || id == "" {
		return nil, errors.New("a server has no id")
	}
	s := &mcpServer{id: id, answers: map[string]any{}, sets: map[string]map[string]any{}}
	s.path, _ = scalarText(nodeChild(n, "path"))
	for _, k := range mcpAnswerKeys {
		v, err := nodeValue(nodeChild(n, k))
		if err != nil {
			return nil, fmt.Errorf("server %s: %s: %v", id, k, err)
		}
		if v != nil {
			s.answers[k] = v
		}
	}
	sets, err := nodeValue(nodeChild(n, "tool_sets"))
	if err != nil {
		return nil, fmt.Errorf("server %s: tool_sets: %v", id, err)
	}
	if sm, ok := sets.(map[string]any); ok {
		for name, l := range sm {
			tools := map[string]any{}
			list, _ := l.([]any)
			for i, t := range list {
				tm, _ := t.(map[string]any)
				tn, _ := tm["name"].(string)
				if tn == "" {
					tn = "#" + strconv.Itoa(i)
				}
				tools[tn] = t
			}
			s.sets[name] = tools
		}
	} else if sets != nil {
		return nil, fmt.Errorf("server %s: tool_sets isn't a mapping", id)
	}
	if rn := nodeChild(n, "on_message"); rn != nil {
		if rn.Kind != yaml.SequenceNode {
			return nil, fmt.Errorf("server %s: on_message isn't a list", id)
		}
		for i, c := range rn.Content {
			r, err := parseMCPRule(c, i)
			if err != nil {
				return nil, fmt.Errorf("server %s: %v", id, err)
			}
			s.rules = append(s.rules, r)
		}
	}
	return s, nil
}

func parseMCPRule(n *yaml.Node, index int) (*mcpRule, error) {
	if err := checkKeys(n, "a rule", mcpRuleKeys); err != nil {
		return nil, err
	}
	m := nodeChild(n, "match")
	if m == nil {
		return nil, errors.New("a rule has no match")
	}
	if err := checkKeys(m, "match", mcpMatchKeys); err != nil {
		return nil, err
	}
	method, ok := scalarText(nodeChild(m, "method"))
	if !ok {
		return nil, errors.New("a rule has no match.method")
	}
	r := &mcpRule{index: index, method: method, answer: map[string]any{}}
	pv, err := nodeValue(nodeChild(m, "params"))
	if err != nil {
		return nil, err
	}
	if pm, ok := pv.(map[string]any); ok {
		r.params = pm
	} else if pv != nil {
		return nil, errors.New("match.params isn't a mapping")
	}
	for _, k := range []string{"sse", "then"} {
		v, err := nodeValue(nodeChild(n, k))
		if err != nil {
			return nil, err
		}
		if v != nil {
			r.answer[k] = v
		}
	}
	r.key = canonical([]any{r.method, r.params})
	return r, nil
}

func paramsLooser(was, now map[string]any) []string {
	var out []string
	for _, k := range slices.Sorted(maps.Keys(was)) {
		nv, has := now[k]
		switch {
		case !has:
			out = append(out, "match.params."+k+": removed")
		case canonical(nv) != canonical(was[k]):
			if wm, isMap := was[k].(map[string]any); isMap {
				if nm, nowMap := nv.(map[string]any); nowMap {
					for _, sub := range paramsLooser(wm, nm) {
						out = append(out, strings.Replace(sub, "match.params.", "match.params."+k+".", 1))
					}
					continue
				}
			}
			return nil
		}
	}
	for k := range now {
		if _, had := was[k]; !had {
			return nil
		}
	}
	return out
}

func paramsOverlap(a, b map[string]any) bool {
	for k, av := range a {
		bv, has := b[k]
		if !has {
			continue
		}
		am, aMap := av.(map[string]any)
		bm, bMap := bv.(map[string]any)
		if aMap && bMap {
			if !paramsOverlap(am, bm) {
				return false
			}
			continue
		}
		if canonical(av) != canonical(bv) {
			return false
		}
	}
	return true
}

func compareMCP(b, h *mcpFile) ([]Weakening, []ExpectationChange) {
	file := h.path
	if file == "" {
		file = b.path
	}
	var ws []Weakening
	var es []ExpectationChange
	removed := len(h.servers) == 0
	heads := map[string]*mcpServer{}
	for _, s := range h.servers {
		heads[s.id] = s
	}
	for _, bs := range b.servers {
		hs, kept := heads[bs.id]
		if !kept {
			detail := fmt.Sprintf("server %s was removed, so a client of it no longer reaches the sim's answers", bs.id)
			if removed {
				detail = fmt.Sprintf("the %s was removed with server %s, so a sim that served it no longer answers its client", mcpServerFiles, bs.id)
			}
			ws = append(ws, Weakening{File: file, Route: bs.id, Kind: "sim_route_removed", Detail: detail})
			continue
		}
		w, e := compareMCPServer(file, bs, hs)
		ws = append(ws, w...)
		es = append(es, e...)
	}
	for _, hs := range h.servers {
		if !containsMCPServer(b.servers, hs.id) {
			es = append(es, ExpectationChange{Scenario: file, Step: "server " + hs.id, What: "sim_route_added", From: answerNone, To: "server " + hs.id})
		}
	}
	if removed || len(b.servers) == 0 {
		return ws, es
	}
	var hidden []string
	for _, k := range mcpRedactKeys {
		gained, lost := setDelta(b.redact[k], h.redact[k])
		for _, g := range gained {
			hidden = append(hidden, "redact."+k+": + "+strconv.Quote(g))
		}
		if len(lost) > 0 {
			es = append(es, ExpectationChange{Scenario: file, What: "sim_redact_removed", From: "redact." + k + " " + strings.Join(lost, ", "), To: answerNone})
		}
	}
	if len(hidden) > 0 {
		ws = append(ws, Weakening{File: file, Kind: "sim_redact_widened", Changes: hidden,
			Detail: "the sim now hides more of what the application's MCP client sends, so a claim on an mcp fake's received such as none, excludes or differs may pass only because it sees [redacted]"})
	}
	return ws, es
}

func containsMCPServer(list []*mcpServer, id string) bool {
	for _, s := range list {
		if s.id == id {
			return true
		}
	}
	return false
}

func compareMCPServer(file string, b, h *mcpServer) ([]Weakening, []ExpectationChange) {
	var ws []Weakening
	var es []ExpectationChange
	weaken := func(kind, detail string, changes []string) {
		ws = append(ws, Weakening{File: file, Route: h.id, Kind: kind, Detail: detail, Changes: changes})
	}
	if b.path != h.path {
		weaken("sim_route_match_widened", fmt.Sprintf("server %s answers at another path, so a client that posts to the wrong place may now be answered", h.id), []string{fmt.Sprintf("path: %s -> %s", orNone(b.path), orNone(h.path))})
	}
	var answer []string
	for _, k := range mcpAnswerKeys {
		answer = append(answer, jsonPaths(k, b.answers[k], h.answers[k])...)
	}
	for _, name := range unionKeys(b.sets, h.sets) {
		bt, ht := b.sets[name], h.sets[name]
		for _, tool := range unionKeys(bt, ht) {
			answer = append(answer, jsonPaths("tool_sets."+name+"."+tool, bt[tool], ht[tool])...)
		}
	}
	if len(answer) > 0 {
		weaken("sim_response_changed", fmt.Sprintf("server %s answers initialize, the lists or the start of a session differently, so what the application does with them is checked against other answers", h.id), answer)
	}
	headOf := map[*mcpRule]*mcpRule{}
	used := map[*mcpRule]bool{}
	for _, br := range b.rules {
		for _, hr := range h.rules {
			if !used[hr] && hr.key == br.key {
				headOf[br], used[hr] = hr, true
				break
			}
		}
	}
	for _, br := range b.rules {
		if hr := headOf[br]; hr != nil {
			if changes := jsonPaths(fmt.Sprintf("on_message[%d]", hr.index), br.answer, hr.answer); len(changes) > 0 {
				weaken("sim_response_changed", fmt.Sprintf("server %s's rule for %s answers differently, so what the application does with its answer is checked against another answer", h.id, hr.what()), changes)
			}
			continue
		}
		var looser *mcpRule
		var widened []string
		for _, hr := range h.rules {
			if used[hr] || hr.method != br.method {
				continue
			}
			if w := paramsLooser(br.params, hr.params); len(w) > 0 && (looser == nil || len(w) < len(widened)) {
				looser, widened = hr, w
			}
		}
		if looser == nil {
			weaken("sim_route_removed", fmt.Sprintf("server %s's rule for %s was removed, so that message now gets the file's own answer, or -32601 for a method the sim doesn't know", h.id, br.what()), nil)
			continue
		}
		used[looser] = true
		headOf[br] = looser
		weaken("sim_route_match_widened", fmt.Sprintf("server %s's rule for %s may now answer messages it didn't, so a message the application gets wrong may still be answered", h.id, br.what()), widened)
		if changes := jsonPaths(fmt.Sprintf("on_message[%d]", looser.index), br.answer, looser.answer); len(changes) > 0 {
			weaken("sim_response_changed", fmt.Sprintf("server %s's rule for %s, which took the place of the rule for %s, answers differently, so what the application does with its answer is checked against another answer", h.id, looser.what(), br.what()), changes)
		}
	}
	baseOf := map[*mcpRule]*mcpRule{}
	for br, hr := range headOf {
		baseOf[hr] = br
	}
	for i, x := range h.rules {
		bx := baseOf[x]
		var shadowed []string
		for _, y := range h.rules[i+1:] {
			by := baseOf[y]
			if by == nil || y.method != x.method || !paramsOverlap(x.params, y.params) || bx != nil && bx.index < by.index {
				continue
			}
			shadowed = append(shadowed, y.what())
		}
		switch {
		case len(shadowed) > 0 && bx == nil:
			weaken("sim_route_match_widened", fmt.Sprintf("server %s's added rule for %s comes before the rule for %s and may answer what that rule answered", h.id, x.what(), strings.Join(shadowed, ", ")), nil)
		case len(shadowed) > 0:
			weaken("sim_route_match_widened", fmt.Sprintf("server %s's rule for %s moved before the rule for %s and may answer what that rule answered", h.id, x.what(), strings.Join(shadowed, ", ")), nil)
		case bx == nil:
			es = append(es, ExpectationChange{Scenario: file, Step: "server " + h.id, What: "sim_route_added", From: answerNone, To: x.what()})
		}
	}
	return ws, es
}

func unionKeys[V any](a, b map[string]V) []string {
	seen := map[string]bool{}
	for k := range a {
		seen[k] = true
	}
	for k := range b {
		seen[k] = true
	}
	return slices.Sorted(maps.Keys(seen))
}
