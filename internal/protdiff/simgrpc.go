package protdiff

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"proctor/internal/expr"
	"proctor/internal/gitrepo"
	"proctor/internal/model"
)

var (
	grpcTopKeys     = []string{"version", "protos", "redact", "routes"}
	grpcRouteKeys   = []string{"id", "match", "respond"}
	grpcMatchKeys   = []string{"service", "method", "message", "metadata"}
	grpcRespondKeys = []string{"message", "messages", "status", "delay"}
	grpcRedactKeys  = []string{"metadata", "fields"}
	base64Spelling  = strings.NewReplacer("-", "+", "_", "/", "=", "")
)

type grpcRoute struct {
	id         string
	index      int
	full       string
	metadata   map[string]simValue
	message    any
	hasMessage bool
	respond    map[string]any
	key        string
}

type grpcFile struct {
	path   string
	protos []string
	routes []*grpcRoute
	redact map[string][]string
}

func grpcShaped(doc *yaml.Node) bool {
	if doc == nil || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return false
	}
	top := doc.Content[0]
	for _, k := range nodeKeys(top) {
		if !slices.Contains(grpcTopKeys, k) {
			return false
		}
	}
	protos, routes := nodeChild(top, "protos"), nodeChild(top, "routes")
	return nodeChild(top, "version") != nil && protos != nil && protos.Kind == yaml.SequenceNode && routes != nil && routes.Kind == yaml.SequenceNode
}

func parseGRPCFile(p string, doc *yaml.Node) (*grpcFile, error) {
	top := doc.Content[0]
	if v, _ := scalarText(nodeChild(top, "version")); v != "1" {
		return nil, errors.New("version isn't 1")
	}
	f := &grpcFile{path: p, redact: map[string][]string{}}
	protos, ok := scalarList(nodeChild(top, "protos"))
	if !ok {
		return nil, errors.New("protos isn't a list of files")
	}
	f.protos = protos
	if n := nodeChild(top, "redact"); n != nil {
		if err := checkKeys(n, "redact", grpcRedactKeys); err != nil {
			return nil, err
		}
		for _, k := range grpcRedactKeys {
			c := nodeChild(n, k)
			if c == nil {
				continue
			}
			list, ok := scalarList(c)
			if !ok {
				return nil, fmt.Errorf("redact.%s isn't a list", k)
			}
			if k == "metadata" {
				for i := range list {
					list[i] = strings.ToLower(list[i])
				}
			}
			f.redact[k] = list
		}
	}
	routes := nodeChild(top, "routes")
	if len(routes.Content) == 0 {
		return nil, errors.New("no routes")
	}
	ids := map[string]bool{}
	for i, rn := range routes.Content {
		r, err := parseGRPCRoute(rn, i)
		if err != nil {
			return nil, err
		}
		if ids[r.id] {
			return nil, fmt.Errorf("route id %s twice", r.id)
		}
		ids[r.id] = true
		f.routes = append(f.routes, r)
	}
	return f, nil
}

func parseGRPCRoute(n *yaml.Node, index int) (*grpcRoute, error) {
	if err := checkKeys(n, "a route", grpcRouteKeys); err != nil {
		return nil, err
	}
	r := &grpcRoute{index: index, metadata: map[string]simValue{}, respond: map[string]any{}}
	id, ok := scalarText(nodeChild(n, "id"))
	if !ok || id == "" {
		return nil, errors.New("a route has no id")
	}
	r.id = id
	m := nodeChild(n, "match")
	if m == nil {
		return nil, fmt.Errorf("route %s has no match", id)
	}
	if err := checkKeys(m, "match", grpcMatchKeys); err != nil {
		return nil, err
	}
	service, okS := scalarText(nodeChild(m, "service"))
	method, okM := scalarText(nodeChild(m, "method"))
	if !okS || !okM {
		return nil, fmt.Errorf("route %s has no service or method", id)
	}
	r.full = service + "/" + method
	if mn := nodeChild(m, "metadata"); mn != nil {
		if mn.Kind != yaml.MappingNode {
			return nil, fmt.Errorf("route %s: match.metadata isn't a mapping", id)
		}
		for i := 0; i+1 < len(mn.Content); i += 2 {
			v, err := parseSimValue(mn.Content[i+1])
			if err != nil {
				return nil, err
			}
			r.metadata[strings.ToLower(mn.Content[i].Value)] = v
		}
	}
	if bn := nodeChild(m, "message"); bn != nil {
		v, err := nodeValue(bn)
		if err != nil {
			return nil, err
		}
		r.message, r.hasMessage = v, true
	}
	if rn := nodeChild(n, "respond"); rn != nil {
		if err := checkKeys(rn, "respond", grpcRespondKeys); err != nil {
			return nil, err
		}
		for _, k := range grpcRespondKeys {
			v, err := nodeValue(nodeChild(rn, k))
			if err != nil {
				return nil, err
			}
			if v != nil {
				r.respond[k] = v
			}
		}
	}
	r.key = canonical([]any{"grpc", r.full, r.metaKey(), r.hasMessage, r.message})
	return r, nil
}

func (r *grpcRoute) metaKey() [][]string {
	var out [][]string
	for _, n := range slices.Sorted(maps.Keys(r.metadata)) {
		v := r.metadata[n]
		out = append(out, []string{n, strconv.FormatBool(v.isRE), v.exact, v.pattern})
	}
	return out
}

func (r *grpcRoute) matchText() string {
	var conds []string
	for _, n := range slices.Sorted(maps.Keys(r.metadata)) {
		conds = append(conds, "metadata."+n+" "+r.metadata[n].String())
	}
	if r.hasMessage {
		conds = append(conds, "message "+canonical(r.message))
	}
	if len(conds) == 0 {
		return r.full
	}
	return r.full + " with " + strings.Join(conds, ", ")
}

func grpcReadMethods(bs, hs map[string]scenarioVersion, bc, hc *model.Config) namedRoutes {
	return fakeReadRoutes(model.FakeGRPC, "$.method", bs, hs, bc, hc)
}

func compareGRPCLoads(b, h simLoad, bp, hp string, bt, ht map[string]gitrepo.Entry, named namedRoutes) ([]Weakening, []ExpectationChange) {
	bg, hg := b.grpc, h.grpc
	if bg == nil {
		bg = &grpcFile{path: bp}
	}
	if hg == nil {
		hg = &grpcFile{path: hp}
	}
	w, e := compareGRPC(bg, hg, bt, ht, named)
	if !h.present {
		e = nil
	}
	if !b.present {
		w = nil
	}
	return w, e
}

func compareGRPC(b, h *grpcFile, bt, ht map[string]gitrepo.Entry, named namedRoutes) ([]Weakening, []ExpectationChange) {
	file := h.path
	if file == "" {
		file = b.path
	}
	var found []simWeakening
	var es []ExpectationChange
	weaken := func(r *grpcRoute, kind, detail string, changes []string) {
		_, isNamed := named.places[r.full]
		found = append(found, simWeakening{w: Weakening{File: file, Route: r.id, Kind: kind, Detail: detail + named.note(r.full), Changes: changes}, named: isNamed, order: r.index})
	}
	change := func(id, what, from, to string) {
		step := ""
		if id != "" {
			step = "route " + id
		}
		es = append(es, ExpectationChange{Scenario: file, Step: step, What: what, From: from, To: to})
	}
	pairs, headOf := pairGRPCRoutes(b.routes, h.routes)
	for _, br := range b.routes {
		hr := pairs[br]
		switch {
		case hr == nil && len(h.routes) == 0:
			weaken(br, "sim_route_removed", fmt.Sprintf("the route file was removed with route %s (%s), so a sim that served it no longer answers that call", br.id, br.full), nil)
			continue
		case hr == nil:
			weaken(br, "sim_route_removed", fmt.Sprintf("route %s (%s) was removed, so a call it answered now gets a later route's answer or UNIMPLEMENTED", br.id, br.full), nil)
			continue
		}
		if hr.id != br.id {
			change(hr.id, "sim_route_renamed", br.id, hr.id)
		}
		if widened := grpcMatchWidened(br, hr); len(widened) > 0 {
			weaken(hr, "sim_route_match_widened", fmt.Sprintf("route %s's match may now accept calls it refused, so a call the application gets wrong may still be answered", hr.id), widened)
		} else if br.key != hr.key {
			change(hr.id, "sim_route_match_narrowed", br.matchText(), hr.matchText())
		}
		var answer []string
		for _, k := range grpcRespondKeys {
			answer = append(answer, jsonPaths(k, br.respond[k], hr.respond[k])...)
		}
		if len(answer) > 0 {
			weaken(hr, "sim_response_changed", fmt.Sprintf("route %s answers differently, so what the application does with its answer is checked against another answer", hr.id), answer)
		}
	}
	for i, x := range h.routes {
		bx := headOf[x]
		var shadowed []string
		for _, y := range h.routes[i+1:] {
			by := headOf[y]
			if by == nil || bx != nil && bx.index < by.index {
				continue
			}
			if grpcMayOverlap(x, y) {
				shadowed = append(shadowed, y.id)
			}
		}
		switch {
		case len(shadowed) > 0 && bx == nil:
			weaken(x, "sim_route_match_widened", fmt.Sprintf("added route %s (%s) comes before route %s and may answer calls it answered", x.id, x.matchText(), strings.Join(shadowed, ", ")), nil)
		case len(shadowed) > 0:
			weaken(x, "sim_route_match_widened", fmt.Sprintf("route %s moved before route %s and may answer calls it answered", x.id, strings.Join(shadowed, ", ")), nil)
		case bx == nil:
			change(x.id, "sim_route_added", answerNone, x.matchText())
		}
	}
	sort.SliceStable(found, func(i, j int) bool {
		if found[i].named != found[j].named {
			return found[i].named
		}
		return found[i].order < found[j].order
	})
	var ws []Weakening
	for _, f := range found {
		ws = append(ws, f.w)
	}
	if len(b.routes) == 0 || len(h.routes) == 0 {
		return ws, es
	}
	if protos := protoChanges(b, h, bt, ht); len(protos) > 0 {
		ws = append(ws, Weakening{File: file, Kind: "sim_response_changed", Detail: "the .proto files the sim compiles changed, so it may read the application's calls and build its answers with another schema", Changes: protos})
	}
	var hidden []string
	for _, k := range grpcRedactKeys {
		gained, lost := setDelta(b.redact[k], h.redact[k])
		for _, g := range gained {
			hidden = append(hidden, "redact."+k+": + "+strconv.Quote(g))
		}
		if len(lost) > 0 {
			change("", "sim_redact_removed", "redact."+k+" "+strings.Join(lost, ", "), answerNone)
		}
	}
	if len(hidden) > 0 {
		ws = append(ws, Weakening{File: file, Kind: "sim_redact_widened", Detail: "the sim now hides more of what the application sends, so a claim on " + named.label + " such as none, excludes or differs may pass only because it sees [redacted]", Changes: hidden})
	}
	return ws, es
}

func protoChanges(b, h *grpcFile, bt, ht map[string]gitrepo.Entry) []string {
	gained, lost := setDelta(b.protos, h.protos)
	var out []string
	for _, g := range gained {
		out = append(out, "protos: + "+strconv.Quote(g))
	}
	for _, l := range lost {
		out = append(out, "protos: - "+strconv.Quote(l))
	}
	for _, n := range h.protos {
		if !slices.Contains(b.protos, n) {
			continue
		}
		bp, hp := path.Join(path.Dir(b.path), n), path.Join(path.Dir(h.path), n)
		if bt[bp].OID != ht[hp].OID || bt[bp].Mode != ht[hp].Mode {
			out = append(out, otherBytes(hp))
		}
	}
	return out
}

func pairGRPCRoutes(base, head []*grpcRoute) (map[*grpcRoute]*grpcRoute, map[*grpcRoute]*grpcRoute) {
	pairs := map[*grpcRoute]*grpcRoute{}
	headOf := map[*grpcRoute]*grpcRoute{}
	byID := map[string]*grpcRoute{}
	for _, r := range head {
		byID[r.id] = r
	}
	baseIDs := map[string]bool{}
	for _, br := range base {
		baseIDs[br.id] = true
		if hr, ok := byID[br.id]; ok {
			pairs[br], headOf[hr] = hr, br
		}
	}
	for _, br := range base {
		if pairs[br] != nil {
			continue
		}
		for _, hr := range head {
			if headOf[hr] == nil && hr.key == br.key && !baseIDs[hr.id] {
				pairs[br], headOf[hr] = hr, br
				break
			}
		}
	}
	return pairs, headOf
}

func grpcMatchWidened(b, h *grpcRoute) []string {
	var out []string
	if b.full != h.full {
		out = append(out, "method: "+b.full+" -> "+h.full)
	}
	for _, n := range slices.Sorted(maps.Keys(b.metadata)) {
		bv := b.metadata[n]
		hv, kept := h.metadata[n]
		switch {
		case !kept:
			out = append(out, "metadata."+n+": - "+bv.String())
		case !valueNarrower(bv, hv):
			out = append(out, "metadata."+n+": "+bv.String()+" -> "+hv.String())
		}
	}
	switch {
	case !b.hasMessage:
	case !h.hasMessage:
		out = append(out, "message: - "+canonical(b.message))
	case !bodyNarrower(b.message, h.message):
		out = append(out, "message: "+canonical(b.message)+" -> "+canonical(h.message))
	}
	return out
}

func grpcMayOverlap(x, y *grpcRoute) bool {
	if x.full != y.full {
		return false
	}
	for n, xv := range x.metadata {
		if yv, both := y.metadata[n]; both && disjointValues(xv, yv) {
			return false
		}
	}
	return !x.hasMessage || !y.hasMessage || !messagesConflict(x.message, y.message)
}

func messagesConflict(a, b any) bool {
	if a == nil || b == nil {
		return false
	}
	am, aIsMap := a.(map[string]any)
	bm, bIsMap := b.(map[string]any)
	al, aIsList := a.([]any)
	bl, bIsList := b.([]any)
	switch {
	case aIsMap && bIsMap:
		for k, av := range am {
			if bv, both := bm[k]; both && messagesConflict(av, bv) {
				return true
			}
		}
		return false
	case aIsList && bIsList && len(al) == len(bl):
		for i := range al {
			if messagesConflict(al[i], bl[i]) {
				return true
			}
		}
		return false
	case aIsMap || bIsMap || aIsList || bIsList:
		return true
	}
	return scalarsConflict(a, b)
}

func scalarsConflict(a, b any) bool {
	at, aIsText := a.(string)
	bt, bIsText := b.(string)
	_, aIsBool := a.(bool)
	_, bIsBool := b.(bool)
	switch {
	case aIsBool || bIsBool:
		return canonical(a) != canonical(b)
	case !aIsText && !bIsText:
		return !sameNumber(canonical(a), canonical(b))
	case !aIsText:
		return !mayBeEnumName(bt) && !sameInMessage(canonical(a), bt)
	case !bIsText:
		return !mayBeEnumName(at) && !sameInMessage(at, canonical(b))
	}
	return !sameInMessage(at, bt)
}

func mayBeEnumName(text string) bool {
	return !sameNumber(text, text)
}

func sameInMessage(a, b string) bool {
	if a == b || base64Spelling.Replace(a) == base64Spelling.Replace(b) || sameNumber(a, b) {
		return true
	}
	if as, isDuration := strings.CutSuffix(a, "s"); isDuration {
		bs, isDuration := strings.CutSuffix(b, "s")
		return isDuration && sameNumber(as, bs)
	}
	at, errA := time.Parse(time.RFC3339, a)
	bt, errB := time.Parse(time.RFC3339, b)
	return errA == nil && errB == nil && at.Equal(bt)
}

func sameNumber(a, b string) bool {
	if expr.Equal(json.Number(a), json.Number(b)) {
		return true
	}
	if !strings.ContainsAny(a+b, ".eE") {
		return false
	}
	af, errA := strconv.ParseFloat(a, 32)
	bf, errB := strconv.ParseFloat(b, 32)
	return errA == nil && errB == nil && af == bf
}
