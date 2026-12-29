package protdiff

import (
	"fmt"
	"maps"
	"net/url"
	"slices"
	"sort"
	"strings"

	"proctor/internal/model"
)

const (
	rpcToolsCall     = "tools/call"
	lambdaInvokePath = "/2015-03-31/functions/function/invocations"
	anyMethod        = "*"
)

var mcpOpMethods = map[string]string{
	"connect":        "initialize",
	"list_tools":     "tools/list",
	"list_resources": "resources/list",
	"list_prompts":   "prompts/list",
	"read_resource":  "resources/read",
	"call_tool":      rpcToolsCall,
}

type appRequest struct {
	text   string
	method string
	segs   []simSeg
	ws     bool
	rpc    string
	tool   string
	places map[string]bool
}

type appRequests []*appRequest

func collectAppRequests(bs, hs map[string]scenarioVersion, bc, hc *model.Config) appRequests {
	official := map[string]string{}
	for _, c := range []*model.Config{bc, hc} {
		if c == nil {
			continue
		}
		for name, d := range c.Drivers {
			if !d.Repository() && model.AppFacing(d.Official) {
				official[name] = d.Official
			}
		}
	}
	byText := map[string]*appRequest{}
	add := func(place string, st model.Step) {
		driver, op, ok := strings.Cut(st.Do, ".")
		kind := official[driver]
		if !ok || kind == "" {
			return
		}
		with, _ := st.With.(map[string]any)
		requests := []map[string]any{with}
		if kind == "http" && op == "burst" {
			requests = burstRequests(with)
		}
		for _, with := range requests {
			req := appRequestOf(kind, op, with)
			if req == nil {
				continue
			}
			if seen, dup := byText[req.text]; dup {
				req = seen
			} else {
				req.places = map[string]bool{}
				byText[req.text] = req
			}
			req.places[place] = true
		}
	}
	for _, side := range []map[string]scenarioVersion{hs, bs} {
		for _, id := range slices.Sorted(maps.Keys(side)) {
			sc := side[id].typed
			if sc == nil {
				continue
			}
			for _, st := range append(append(append(append([]model.Step(nil), sc.Setup...), sc.Steps...), sc.Cleanup...), sc.Teardown...) {
				add(id+" "+st.ID, st)
			}
		}
	}
	for _, c := range []*model.Config{hc, bc} {
		if c == nil {
			continue
		}
		for _, st := range c.Invariants {
			add("invariant "+st.ID, st)
		}
		for _, st := range c.Fixtures.List() {
			add("fixture "+st.ID, st)
		}
	}
	var out appRequests
	for _, k := range slices.Sorted(maps.Keys(byText)) {
		out = append(out, byText[k])
	}
	return out
}

func burstRequests(with map[string]any) []map[string]any {
	copies, _ := with["copies"].([]any)
	if len(copies) == 0 {
		return []map[string]any{with}
	}
	out := make([]map[string]any, len(copies))
	for i, c := range copies {
		out[i] = map[string]any{"method": with["method"], "path": with["path"]}
		own, _ := c.(map[string]any)
		for _, key := range []string{"method", "path"} {
			if v, given := own[key]; given {
				out[i][key] = v
			}
		}
	}
	return out
}

func appRequestOf(kind, op string, with map[string]any) *appRequest {
	text := func(k string) string {
		s, _ := with[k].(string)
		return s
	}
	switch {
	case kind == "http" && (op == "request" || op == "burst" || op == "open"):
		method := text("method")
		switch {
		case method == "" && op == "open":
			method = "GET"
		case method == "" || strings.Contains(method, "${"):
			method = anyMethod
		}
		return pathRequest(kind, method, text("path"), false)
	case kind == "lambda" && (op == "invoke" || op == "url"):
		return pathRequest(kind, "POST", lambdaInvokePath, false)
	case kind == "browser" && (op == "open" || op == "navigate"):
		return pathRequest(kind, "GET", text("path"), false)
	case kind == "ws" && op == "connect":
		return pathRequest(kind, "GET", text("path"), true)
	case kind == "mcp":
		rpc, tool := mcpOpMethods[op], ""
		switch op {
		case "request":
			rpc = text("method")
		case "call_tool":
			tool = text("name")
		}
		if rpc == "" || strings.Contains(rpc, "${") {
			return nil
		}
		t := "mcp " + rpc
		if tool != "" {
			t += " " + tool
		}
		return &appRequest{text: t, rpc: rpc, tool: tool}
	}
	return nil
}

func pathRequest(kind, method, p string, ws bool) *appRequest {
	p, _, _ = strings.Cut(p, "?")
	if !strings.HasPrefix(p, "/") {
		return nil
	}
	var segs []simSeg
	for raw := range strings.SplitSeq(p[1:], "/") {
		if strings.Contains(raw, "${") {
			segs = append(segs, simSeg{param: true})
			continue
		}
		lit, err := url.PathUnescape(raw)
		if err != nil {
			lit = raw
		}
		segs = append(segs, simSeg{lit: lit})
	}
	shown := method + " " + p
	if ws {
		shown = "WebSocket " + p
	}
	return &appRequest{text: kind + " " + shown, method: method, segs: segs, ws: ws}
}

func (req *appRequest) matches(r *simRoute) bool {
	if req.rpc != "" {
		return !r.ws && rpcRoute(r, req.rpc, req.tool)
	}
	if req.ws != r.ws {
		return false
	}
	if !r.ws && req.method != anyMethod && req.method != r.method {
		return false
	}
	if len(r.segs) < len(req.segs) {
		return false
	}
	off := len(r.segs) - len(req.segs)
	for i, q := range req.segs {
		s := r.segs[off+i]
		if off > 0 && s.param && !q.param && q.lit == "" || !s.param && !q.param && s.lit != q.lit {
			return false
		}
	}
	return true
}

func rpcRoute(r *simRoute, rpc, tool string) bool {
	body, isMap := r.body.(map[string]any)
	if r.method != "POST" || !r.hasBody || !isMap {
		return false
	}
	if m, ok := body["method"].(string); !ok || m != rpc {
		return false
	}
	if rpc != rpcToolsCall || tool == "" || strings.Contains(tool, "${") {
		return true
	}
	params, _ := body["params"].(map[string]any)
	name, named := params["name"].(string)
	return !named || name == tool
}

func (rs appRequests) answeredBy(r *simRoute) string {
	var hits []string
	for _, req := range rs {
		if req.matches(r) {
			places := slices.Sorted(maps.Keys(req.places))
			sort.Strings(places)
			where := strings.Join(places, ", ")
			if len(places) > shownPlaces {
				where = fmt.Sprintf("%s and %d more", strings.Join(places[:shownPlaces], ", "), len(places)-shownPlaces)
			}
			hits = append(hits, fmt.Sprintf("%s (sent in %s)", req.text, where))
		}
	}
	if len(hits) > shownPlaces {
		hits = append(hits[:shownPlaces], fmt.Sprintf("%d more", len(hits)-shownPlaces))
	}
	return strings.Join(hits, "; ")
}
