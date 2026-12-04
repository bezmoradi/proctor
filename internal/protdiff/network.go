package protdiff

import (
	"fmt"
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
	var out []Weakening
	for _, command := range sortedKeys(wasN) {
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
	for k, v := range pol {
		rest[k] = v
	}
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
