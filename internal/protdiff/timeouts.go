package protdiff

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol/duration"
)

const (
	officialCassandra = "cassandra"
	officialCLI       = "cli"
	officialCompose   = "compose"
	officialLambda    = "lambda"
	officialMongoDB   = "mongodb"
	officialMySQL     = "mysql"
	officialPostgres  = "postgres"
	officialSQLite    = "sqlite"
	cassandraDefault  = 5 * time.Second
	lambdaAnswer      = 2 * time.Second
	mongodbDefault    = 5 * time.Second
	mysqlDefault      = 5 * time.Second
	postgresDefault   = 5 * time.Second
	sqliteDefault     = 5 * time.Second
)

type timeoutEntries struct {
	noun     string
	listKey  string
	fallback time.Duration
	margin   time.Duration
}

var timeoutDrivers = map[string]timeoutEntries{
	officialCassandra: {noun: "connection", listKey: "connections", fallback: cassandraDefault},
	officialCLI:       {noun: "command", listKey: "commands"},
	officialCompose:   {noun: "job", listKey: "jobs"},
	officialLambda:    {noun: "function", listKey: "functions", margin: lambdaAnswer},
	officialMongoDB:   {noun: "connection", listKey: "connections", fallback: mongodbDefault},
	officialMySQL:     {noun: "connection", listKey: "connections", fallback: mysqlDefault},
	officialPostgres:  {noun: "connection", listKey: "connections", fallback: postgresDefault},
	officialSQLite:    {noun: "database", listKey: "databases", fallback: sqliteDefault},
}

func timeoutsLonger(name, wasOfficial, nowOfficial string, was, now any) ([]Weakening, any, any, bool) {
	kind, known := timeoutDrivers[wasOfficial]
	switch {
	case !known || wasOfficial != nowOfficial:
		return nil, nil, nil, false
	case wasOfficial == officialCLI:
		return cliTimeoutsLonger(name, was, now)
	}
	wasT, wasRest, ok := splitTimeouts(kind, was)
	if !ok {
		return nil, nil, nil, false
	}
	nowT, nowRest, ok := splitTimeouts(kind, now)
	if !ok {
		return nil, nil, nil, false
	}
	keepUnpaired(was, now, wasRest, nowRest, kind.listKey, "timeout")
	var out []Weakening
	weaken := func(format string, args ...any) {
		out = append(out, Weakening{Driver: name, Kind: "driver_timeout_longer", Detail: fmt.Sprintf(format, args...)})
	}
	for _, entry := range slices.Sorted(maps.Keys(wasT)) {
		b, h := wasT[entry], nowT[entry]
		if _, kept := nowT[entry]; !kept || b == h {
			continue
		}
		what := fmt.Sprintf("%s %s's timeout", kind.noun, entry)
		if kind.fallback > 0 {
			b, h = orDefaultTimeout(b, kind.fallback), orDefaultTimeout(h, kind.fallback)
		}
		bd, berr := duration.Parse(strings.TrimSuffix(b, defaultNote))
		hd, herr := duration.Parse(strings.TrimSuffix(h, defaultNote))
		switch {
		case b == "":
			wait := h
			if kind.margin > 0 && herr == nil {
				wait = duration.Format(hd + kind.margin)
			}
			weaken("%s %s was added; steps that run it without a timeout of their own now wait up to %s instead of the default call timeout, and a step's own timeout may be that long", what, h, wait)
		case h == "":
			weaken("%s %s was removed; steps that run it without a timeout of their own now wait for the default call timeout, 10s or time_limits.max_call if that is shorter", what, b)
		case berr != nil || herr != nil:
			weaken("%s %s became %s, but one side doesn't parse; read the file diff", what, b, h)
		case hd > bd:
			weaken("%s %s became %s; a slower call may now pass instead of timing out, and a step's own timeout may be that long", what, b, h)
		}
	}
	return out, wasRest, nowRest, true
}

const defaultNote = " (the default)"

func orDefaultTimeout(t string, fallback time.Duration) string {
	if t == "" {
		return duration.Format(fallback) + defaultNote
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
	maps.Copy(rest, pol)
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
