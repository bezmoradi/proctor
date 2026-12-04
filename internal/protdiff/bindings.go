package protdiff

import (
	"fmt"
	"net"
	"net/url"
	"strings"

	"go.yaml.in/yaml/v3"

	"proctor/internal/gitrepo"
	"proctor/internal/model"
	"proctor/internal/strictyaml"
)

type bindingDoc struct {
	entry gitrepo.Entry
	raw   map[string]any
}

const (
	officialWSStub   = "wsstub"
	officialOIDCStub = "oidcstub"
	officialGRPCStub = "grpcstub"
	officialSES      = "ses"
	bindingDrivers   = "drivers"
	bindingIDs       = "identities"
	bindingSecrets   = "secrets"
)

type bindingReader struct {
	repo       Source
	configPath string
	decoded    map[string]map[string]any
}

func (r *bindingReader) read(tree map[string]gitrepo.Entry, paths []string) (map[string]bindingDoc, error) {
	out := map[string]bindingDoc{}
	for _, p := range paths {
		e, ok := tree[p]
		if !ok || !e.Regular() || p == r.configPath || strings.HasPrefix(p, approvedRoot(r.configPath)) ||
			!strings.HasSuffix(p, ".yaml") && !strings.HasSuffix(p, ".yml") {
			continue
		}
		raw, seen := r.decoded[e.OID]
		if !seen {
			data, err := r.repo.Blob(e.OID)
			if err != nil {
				return nil, err
			}
			var typed model.Binding
			if strictyaml.Decode(data, &typed) != nil || yaml.Unmarshal(data, &raw) != nil || len(raw) == 0 {
				raw = nil
			}
			r.decoded[e.OID] = raw
		}
		if raw != nil {
			out[p] = bindingDoc{entry: e, raw: raw}
		}
	}
	return out, nil
}

func compareBindings(b, h tamperSide, bb, hb map[string]bindingDoc, fakes map[string]string) []Weakening {
	var out []Weakening
	seen := map[string]bool{}
	for p := range bb {
		seen[p] = true
	}
	for p := range hb {
		seen[p] = true
	}
	for _, p := range sortedKeys(seen) {
		bd, inBase := bb[p]
		hd, inHead := hb[p]
		var was map[string]any
		verb := "changed"
		switch {
		case inBase && inHead:
			if bd.entry.OID == hd.entry.OID {
				continue
			}
			was = bd.raw
		case inBase:
			if he, present := h.tree[p]; present && he.OID != bd.entry.OID {
				out = append(out, Weakening{File: p, Kind: "not_analysed",
					Detail: "the binding changed but doesn't decode as one in the head, so where it points wasn't compared; read the file diff"})
			}
			continue
		default:
			if be, present := b.tree[p]; present {
				if be.OID != hd.entry.OID {
					out = append(out, Weakening{File: p, Kind: "not_analysed",
						Detail: "the file decodes as a binding only in the head, so where it points wasn't compared; read the file diff"})
				}
				continue
			}
			if movedAway(hd.entry, h.tree, b.tree) {
				continue
			}
			was, verb = map[string]any{}, "is new and sets"
		}
		targets, credentials, who := bindingChanges(was, hd.raw, b.cfg, h.cfg)
		if len(targets) > 0 {
			hints := fakeHints(was, hd.raw, b.cfg, h.cfg, fakes)
			detail := fmt.Sprintf("the binding %s %d path(s)", verb, len(targets))
			if len(hints) > 0 {
				detail += "; " + strings.Join(hints, "; ")
			}
			out = append(out, Weakening{File: p, Kind: "binding_target_changed", Changes: targets,
				Detail: detail + ": a run given this binding reaches, reads or names other targets, so judge whether its scenarios still test the application"})
		}
		if len(credentials) > 0 {
			out = append(out, Weakening{File: p, Kind: "binding_identity_changed", Changes: credentials,
				Detail: fmt.Sprintf("the binding %s %d path(s) of the credentials of %s: steps acting as them may now send another user's credential, so a check that one user can't reach another's data may pass for the wrong reason", verb, len(credentials), strings.Join(who, ", "))})
		}
	}
	return out
}

func bindingChanges(was, now map[string]any, bc, hc *model.Config) ([]string, []string, []string) {
	var targets, credentials, who []string
	keys := map[string]bool{}
	for k := range was {
		keys[k] = true
	}
	for k := range now {
		keys[k] = true
	}
	for _, k := range sortedKeys(keys) {
		switch k {
		case bindingDrivers:
			targets = append(targets, entryChanges(k, was[k], now[k], func(name string, inBase bool) bool {
				return declaredDriver(bc, hc, name, inBase)
			}, nil)...)
		case bindingIDs:
			credentials = append(credentials, entryChanges(k, was[k], now[k], func(name string, inBase bool) bool {
				return declaredIdentity(bc, hc, name, inBase)
			}, &who)...)
		case bindingSecrets:
			if paths := jsonPaths(k, was[k], now[k]); len(paths) > 0 {
				credentials = append(credentials, paths...)
				who = append(who, "its secrets")
			}
		default:
			targets = append(targets, jsonPaths(k, was[k], now[k])...)
		}
	}
	return targets, credentials, who
}

func entryChanges(key string, was, now any, declared func(name string, inBase bool) bool, who *[]string) []string {
	wm, _ := was.(map[string]any)
	nm, _ := now.(map[string]any)
	if wm == nil && was != nil || nm == nil && now != nil {
		return jsonPaths(key, was, now)
	}
	names := map[string]bool{}
	for k := range wm {
		names[k] = true
	}
	for k := range nm {
		names[k] = true
	}
	var out []string
	for _, name := range sortedKeys(names) {
		w, inWas := wm[name]
		n, inNow := nm[name]
		at := joinKey(key, name)
		var paths []string
		switch {
		case inWas && inNow:
			paths = jsonPaths(at, w, n)
		case inWas && declared(name, false):
			paths = []string{at + ": - " + canonical(w)}
		case inNow && declared(name, true):
			paths = []string{at + ": + " + canonical(n)}
		}
		if len(paths) > 0 && who != nil {
			*who = append(*who, "identity "+name)
		}
		out = append(out, paths...)
	}
	return out
}

func declaredDriver(bc, hc *model.Config, name string, inBase bool) bool {
	c := hc
	if inBase {
		c = bc
	}
	if c == nil {
		return true
	}
	_, ok := c.Drivers[name]
	return ok
}

func declaredIdentity(bc, hc *model.Config, name string, inBase bool) bool {
	c := hc
	if inBase {
		c = bc
	}
	if c == nil {
		return true
	}
	_, ok := c.Identities[name]
	return ok
}

func fakeDriver(bc, hc *model.Config, name string) bool {
	for _, c := range []*model.Config{bc, hc} {
		if c == nil {
			continue
		}
		switch c.Drivers[name].Official {
		case officialStub, officialWSStub, officialOIDCStub, model.OfficialMailStub, officialGRPCStub, officialSES:
			return true
		}
	}
	return false
}

func fakeEndpoints(bc, hc *model.Config, sides ...map[string]bindingDoc) map[string]string {
	out := map[string]string{}
	for _, side := range sides {
		for _, p := range sortedKeys(side) {
			drivers, _ := side[p].raw[bindingDrivers].(map[string]any)
			for _, name := range sortedKeys(drivers) {
				entry, _ := drivers[name].(map[string]any)
				endpoint, _ := entry["endpoint"].(string)
				if hp := hostPort(endpoint); hp != "" && fakeDriver(bc, hc, name) {
					if _, taken := out[hp]; !taken {
						out[hp] = name
					}
				}
			}
		}
	}
	return out
}

func fakeHints(was, now map[string]any, bc, hc *model.Config, fakes map[string]string) []string {
	var out []string
	wasDrivers, _ := was[bindingDrivers].(map[string]any)
	nowDrivers, _ := now[bindingDrivers].(map[string]any)
	for _, name := range sortedKeys(nowDrivers) {
		if fakeDriver(bc, hc, name) {
			continue
		}
		we, _ := wasDrivers[name].(map[string]any)
		ne, _ := nowDrivers[name].(map[string]any)
		for _, k := range sortedKeys(ne) {
			v, isText := ne[k].(string)
			if old, _ := we[k].(string); !isText || old == v {
				continue
			}
			hp := hostPort(v)
			if fake, ok := fakes[hp]; ok && hp != "" {
				out = append(out, fmt.Sprintf("%s now points at %s, the endpoint of fake driver %s", joinKey(joinKey(bindingDrivers, name), k), hp, fake))
			}
		}
	}
	return out
}

func hostPort(s string) string {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return ""
	}
	host, port := strings.ToLower(u.Hostname()), u.Port()
	if port == "" {
		switch strings.ToLower(u.Scheme) {
		case "http", "ws":
			port = "80"
		case "https", "wss":
			port = "443"
		default:
			return ""
		}
	}
	if host == "localhost" || host == "::1" || strings.HasPrefix(host, "127.") {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port)
}
