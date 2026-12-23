package protdiff

import (
	"fmt"
	"maps"
	"slices"
)

type startEntries struct {
	noun, listKey string
	op            func(driver string) string
}

var startDrivers = map[string]startEntries{
	officialCLI:     {noun: "command", listKey: "commands", op: func(string) string { return "cli.start" }},
	officialCompose: {noun: "job", listKey: "jobs", op: func(driver string) string { return driver + ".start" }},
}

func startAllowed(name, wasOfficial, nowOfficial string, was, now any) ([]Weakening, any, any, bool) {
	kind, known := startDrivers[wasOfficial]
	if !known || wasOfficial != nowOfficial {
		return nil, nil, nil, false
	}
	wasS, wasRest, ok := splitEntryKey(was, kind.listKey, "start")
	if !ok {
		return nil, nil, nil, false
	}
	nowS, nowRest, ok := splitEntryKey(now, kind.listKey, "start")
	if !ok {
		return nil, nil, nil, false
	}
	keepUnpaired(was, now, wasRest, nowRest, kind.listKey, "start")
	var out []Weakening
	for _, entry := range slices.Sorted(maps.Keys(wasS)) {
		h, kept := nowS[entry]
		if !kept || wasS[entry] == true || h != true {
			continue
		}
		out = append(out, Weakening{Driver: name, Kind: "start_allowed",
			Detail: fmt.Sprintf("%s %s gained start: true, so a step can now start it with %s and leave it running beside the steps after it, until the scenario ends or its timeout", kind.noun, entry, kind.op(name))})
	}
	return out, wasRest, nowRest, true
}
