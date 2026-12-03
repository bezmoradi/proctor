package protdiff

import "fmt"

func startAllowed(name, wasOfficial, nowOfficial string, was, now any) ([]Weakening, any, any, bool) {
	if wasOfficial != officialCLI || nowOfficial != officialCLI {
		return nil, nil, nil, false
	}
	wasS, wasRest, ok := splitCommandKey(was, "start")
	if !ok {
		return nil, nil, nil, false
	}
	nowS, nowRest, ok := splitCommandKey(now, "start")
	if !ok {
		return nil, nil, nil, false
	}
	var out []Weakening
	for _, command := range sortedKeys(wasS) {
		h, kept := nowS[command]
		if !kept || wasS[command] == true || h != true {
			continue
		}
		out = append(out, Weakening{Driver: name, Kind: "start_allowed",
			Detail: fmt.Sprintf("command %s gained start: true, so a step can now start it with cli.start and leave it running beside the steps after it, until the scenario ends or its timeout", command)})
	}
	return out, wasRest, nowRest, true
}
