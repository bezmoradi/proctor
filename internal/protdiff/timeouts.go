package protdiff

import (
	"fmt"
	"strings"
	"time"
)

const (
	officialCLI      = "cli"
	officialPostgres = "postgres"
	postgresDefault  = 5 * time.Second
)

type timeoutEntries struct {
	noun     string
	listKey  string
	fallback time.Duration
}

var timeoutDrivers = map[string]timeoutEntries{
	officialCLI:      {noun: "command", listKey: "commands"},
	officialPostgres: {noun: "connection", listKey: "connections", fallback: postgresDefault},
}

func timeoutsLonger(name, wasOfficial, nowOfficial string, was, now any) ([]Weakening, bool, bool) {
	kind, known := timeoutDrivers[wasOfficial]
	if !known || wasOfficial != nowOfficial {
		return nil, false, false
	}
	wasT, wasRest, ok := splitTimeouts(kind, was)
	if !ok {
		return nil, false, false
	}
	nowT, nowRest, ok := splitTimeouts(kind, now)
	if !ok {
		return nil, false, false
	}
	var out []Weakening
	weaken := func(format string, args ...any) {
		out = append(out, Weakening{Driver: name, Kind: "driver_timeout_longer", Detail: fmt.Sprintf(format, args...)})
	}
	for _, entry := range sortedKeys(wasT) {
		b, h := wasT[entry], nowT[entry]
		if _, kept := nowT[entry]; !kept || b == h {
			continue
		}
		what := fmt.Sprintf("%s %s's timeout", kind.noun, entry)
		if kind.fallback > 0 {
			b, h = orDefaultTimeout(b, kind.fallback), orDefaultTimeout(h, kind.fallback)
		}
		bd, berr := time.ParseDuration(strings.TrimSuffix(b, defaultNote))
		hd, herr := time.ParseDuration(strings.TrimSuffix(h, defaultNote))
		switch {
		case b == "":
			weaken("%s %s was added; steps that run it without a timeout of their own now wait up to %s instead of the run's --call-timeout, and a step's own timeout may be that long", what, h, h)
		case h == "":
			weaken("%s %s was removed; steps that run it without a timeout of their own now wait for the run's --call-timeout, up to time_limits.max_call", what, b)
		case berr != nil || herr != nil:
			weaken("%s %s became %s, but one side doesn't parse; read the file diff", what, b, h)
		case hd > bd:
			weaken("%s %s became %s; a slower call may now pass instead of timing out, and a step's own timeout may be that long", what, b, h)
		}
	}
	return out, canonical(wasRest) != canonical(nowRest), true
}

const defaultNote = " (the default)"

func orDefaultTimeout(t string, fallback time.Duration) string {
	if t == "" {
		return fallback.String() + defaultNote
	}
	return t
}

func splitTimeouts(kind timeoutEntries, policy any) (map[string]string, any, bool) {
	pol, isObject := policy.(map[string]any)
	if !isObject {
		return nil, nil, false
	}
	entries, isObject := pol[kind.listKey].(map[string]any)
	if !isObject {
		return nil, nil, false
	}
	times := map[string]string{}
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
		times[name] = ""
		copied := map[string]any{}
		for k, v := range entry {
			if k == "timeout" {
				text, isText := v.(string)
				if !isText {
					return nil, nil, false
				}
				times[name] = text
				continue
			}
			copied[k] = v
		}
		stripped[name] = copied
	}
	rest[kind.listKey] = stripped
	return times, rest, true
}
