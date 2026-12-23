package protdiff

import (
	"fmt"
	"maps"
	"slices"
)

const networkNone = "none"

func networkAllowed(name, wasOfficial, nowOfficial string, was, now any) ([]Weakening, any, any, bool) {
	if wasOfficial != officialCLI || nowOfficial != officialCLI {
		return nil, nil, nil, false
	}
	wasN, wasRest, ok := splitEntryKey(was, "commands", "network")
	if !ok {
		return nil, nil, nil, false
	}
	nowN, nowRest, ok := splitEntryKey(now, "commands", "network")
	if !ok {
		return nil, nil, nil, false
	}
	keepUnpaired(was, now, wasRest, nowRest, "commands", "network")
	var out []Weakening
	for _, command := range slices.Sorted(maps.Keys(wasN)) {
		h, kept := nowN[command]
		if !kept || wasN[command] != networkNone || h == networkNone {
			continue
		}
		became := "was removed"
		if h != "" {
			became = "became " + canonical(h)
		}
		out = append(out, Weakening{Driver: name, Kind: "network_allowed",
			Detail: fmt.Sprintf("command %s's network: none %s, so it now runs with the machine's network: its steps no longer show that it works without one, and it can reach what it couldn't", command, became)})
	}
	return out, wasRest, nowRest, true
}

func splitEntryKey(policy any, listKey, key string) (map[string]any, any, bool) {
	pol, isObject := policy.(map[string]any)
	if !isObject {
		return nil, nil, false
	}
	entries, isObject := pol[listKey].(map[string]any)
	if !isObject {
		return nil, nil, false
	}
	values := map[string]any{}
	rest := map[string]any{}
	maps.Copy(rest, pol)
	stripped := map[string]any{}
	for name, raw := range entries {
		entry, isObject := raw.(map[string]any)
		if !isObject {
			return nil, nil, false
		}
		values[name] = ""
		copied := map[string]any{}
		for k, v := range entry {
			if k == key {
				values[name] = v
				continue
			}
			copied[k] = v
		}
		stripped[name] = copied
	}
	rest[listKey] = stripped
	return values, rest, true
}

func keepUnpaired(was, now, wasRest, nowRest any, listKey, key string) {
	wasE, nowE := entriesUnder(was, listKey), entriesUnder(now, listKey)
	restore := func(from, other, into map[string]any) {
		for name, raw := range from {
			if _, paired := other[name]; paired {
				continue
			}
			entry, isObject := raw.(map[string]any)
			kept, keptObject := into[name].(map[string]any)
			if !isObject || !keptObject {
				continue
			}
			if v, has := entry[key]; has {
				kept[key] = v
			}
		}
	}
	restore(wasE, nowE, entriesUnder(wasRest, listKey))
	restore(nowE, wasE, entriesUnder(nowRest, listKey))
}

func entriesUnder(policy any, listKey string) map[string]any {
	pol, isObject := policy.(map[string]any)
	if !isObject {
		return nil
	}
	entries, _ := pol[listKey].(map[string]any)
	return entries
}
