package protdiff

import (
	"fmt"

	"proctor/internal/gitrepo"
	"proctor/internal/model"
)

const (
	simKindHTTP = "http"
	simKindWS   = "ws"
	simKindOIDC = "oidc"
	simKindMail = "mail"
	simKindGRPC = "grpc"
)

var simKindOf = map[string]string{model.OfficialStub: simKindHTTP, model.OfficialWSStub: simKindWS, model.OfficialOIDCStub: simKindOIDC, model.OfficialMailStub: simKindMail, model.OfficialGRPCStub: simKindGRPC}

var simKindName = map[string]string{simKindHTTP: "proctor-sim-http route file", simKindWS: "proctor-sim-ws route file", simKindOIDC: "proctor-sim-oidc configuration", simKindMail: "proctor-sim-mail configuration", simKindGRPC: "proctor-sim-grpc route file"}

func simBindings(root string, bc, hc *model.Config, bt, ht map[string]gitrepo.Entry) (map[string]string, map[string]string) {
	kinds := map[string]string{}
	named := func(c *model.Config, name string) (string, string) {
		if c == nil {
			return "", ""
		}
		rel, ok := model.SimFileName(c, name)
		if !ok || rel == "" {
			return "", ""
		}
		return root + "/" + rel, simKindOf[c.Drivers[name].Official]
	}
	for _, c := range []*model.Config{bc, hc} {
		if c == nil {
			continue
		}
		for _, name := range sortedKeys(c.Drivers) {
			if p, k := named(c, name); p != "" {
				kinds[p] = k
			}
		}
	}
	renames := map[string]string{}
	if bc == nil || hc == nil {
		return kinds, renames
	}
	for _, name := range sortedKeys(hc.Drivers) {
		bp, bk := named(bc, name)
		hp, hk := named(hc, name)
		if bp == "" || hp == "" || bp == hp || bk != hk {
			continue
		}
		_, baseInHead := ht[bp]
		_, headInBase := bt[hp]
		if !baseInHead && !headInBase {
			renames[hp] = bp
		}
	}
	return kinds, renames
}

func stripKey(policy any, key string) (any, any, bool) {
	pol, isObject := policy.(map[string]any)
	if !isObject {
		return nil, policy, policy == nil
	}
	v, has := pol[key]
	if !has {
		return nil, policy, true
	}
	rest := map[string]any{}
	for k, x := range pol {
		if k != key {
			rest[k] = x
		}
	}
	if len(rest) == 0 {
		return v, nil, true
	}
	return v, rest, true
}

func simTargetAllowed(name, wasOfficial, nowOfficial string, was, now any) ([]Weakening, any, any, bool) {
	if wasOfficial != nowOfficial || !model.AppFacing(nowOfficial) {
		return nil, nil, nil, false
	}
	wasV, wasRest, ok := stripKey(was, model.SimTargetKey)
	if !ok {
		return nil, nil, nil, false
	}
	nowV, nowRest, ok := stripKey(now, model.SimTargetKey)
	if !ok {
		return nil, nil, nil, false
	}
	var out []Weakening
	if nowV == true && wasV != true {
		out = append(out, simTargetWeakening(name))
	}
	return out, wasRest, nowRest, true
}

func simTargetWeakening(name string) Weakening {
	return Weakening{Driver: name, Kind: "sim_target_allowed",
		Detail: fmt.Sprintf("driver %s's policy gained %s: true, so its target may be a Proctor sim, and its steps may check a fake instead of the application; only a program that is itself a sim, as in Proctor's own checks, needs it, and an authoritative run refuses it", name, model.SimTargetKey)}
}

func addedSimTarget(name string, d model.DriverConfig, policy any) []Weakening {
	if d.Program != "" || !model.AppFacing(d.Official) {
		return nil
	}
	if v, _, ok := stripKey(policy, model.SimTargetKey); ok && v == true {
		return []Weakening{simTargetWeakening(name)}
	}
	return nil
}

func simFileBound(name, wasOfficial, nowOfficial string, was, now any) ([]Weakening, []DriverChange, any, any, bool) {
	key := model.SimFileKey(nowOfficial)
	if wasOfficial != nowOfficial || key == "" {
		return nil, nil, nil, nil, false
	}
	wasV, wasRest, ok := stripKey(was, key)
	if !ok {
		return nil, nil, nil, nil, false
	}
	nowV, nowRest, ok := stripKey(now, key)
	if !ok {
		return nil, nil, nil, nil, false
	}
	wasP, _ := wasV.(string)
	nowP, _ := nowV.(string)
	what := simKindName[simKindOf[nowOfficial]]
	switch {
	case canonical(wasV) == canonical(nowV):
		return nil, nil, wasRest, nowRest, true
	case nowV == nil:
		return []Weakening{{Driver: name, Kind: "sim_file_unbound",
			Detail: fmt.Sprintf("policy %s no longer names %s, so a run no longer checks that the sim serves the %s a code owner reviewed, and the sim may serve any file", key, wasP, what)}}, nil, wasRest, nowRest, true
	case wasV == nil:
		return nil, []DriverChange{{Driver: name, Kind: "sim_file_bound",
			Detail: fmt.Sprintf("policy %s names %s, so a run checks that the sim serves that %s", key, nowP, what)}}, wasRest, nowRest, true
	}
	return nil, []DriverChange{{Driver: name, Kind: "sim_file_bound",
		Detail: fmt.Sprintf("policy %s names %s, not %s, so the sim serves another %s; when the old file is gone and the new one is new, the two are compared as one", key, nowP, wasP, what)}}, wasRest, nowRest, true
}
