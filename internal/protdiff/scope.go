package protdiff

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/bezmoradi/proctor/protocol/plural"
)

type scopeKey struct {
	key   string
	noun  string
	nouns string
	verb  string
}

type scopeDriver struct {
	entries   string
	entryNoun string
	lists     []scopeKey
	aliases   []scopeKey
	levels    bool
}

const consistencyDefault = "each_quorum"

var (
	dbObjects = []scopeKey{{key: "objects", noun: "table or view", nouns: "tables or views", verb: "read"}}

	scopeDrivers = map[string]scopeDriver{
		officialPostgres:  {entries: "connections", entryNoun: "connection", lists: dbObjects},
		officialMySQL:     {entries: "connections", entryNoun: "connection", lists: dbObjects},
		officialSQLite:    {entries: "databases", entryNoun: "database", lists: dbObjects},
		officialMongoDB:   {entries: "connections", entryNoun: "connection", lists: []scopeKey{{key: "collections", noun: "collection", nouns: "collections", verb: "read"}}},
		officialCassandra: {entries: "connections", entryNoun: "connection", lists: []scopeKey{{key: "tables", noun: "table", nouns: "tables", verb: "read"}}, levels: true},
		"dynamodb":        {aliases: []scopeKey{{key: "tables", noun: "table", nouns: "tables", verb: "read and write"}}},
		"sqs":             {aliases: []scopeKey{{key: "queues", noun: "queue", nouns: "queues", verb: "send to and read"}}},
		"redis": {lists: []scopeKey{
			{key: "keys", noun: "key pattern", nouns: "key patterns", verb: "read keys matching"},
			{key: "channels", noun: "channel pattern", nouns: "channel patterns", verb: "subscribe to channels matching"},
		}},
		"kafka": {lists: []scopeKey{
			{key: "read_topics", noun: "topic", nouns: "topics", verb: "read"},
			{key: "produce_topics", noun: "topic", nouns: "topics", verb: "produce to"},
			{key: "read_groups", noun: "consumer group", nouns: "consumer groups", verb: "read the state and committed offsets of"},
		}},
		"rabbitmq": {lists: []scopeKey{
			{key: "publish_exchanges", noun: "exchange", nouns: "exchanges", verb: "publish to"},
			{key: "publish_queues", noun: "queue", nouns: "queues", verb: "publish to through the default exchange"},
			{key: "bind_exchanges", noun: "exchange", nouns: "exchanges", verb: "bind a queue to and receive from"},
			{key: "observe_queues", noun: "queue", nouns: "queues", verb: "read the depth and consumers of"},
		}},
	}

	consistencyRank = map[string]int{
		"all": 7, "each_quorum": 6, "quorum": 5, "local_quorum": 5,
		"three": 4, "two": 3, "one": 2, "local_one": 1,
	}
)

type scopeDiff struct {
	driver   string
	weak     []Weakening
	narrowed []DriverChange
}

func (d *scopeDiff) widened(format string, args ...any) {
	d.weak = append(d.weak, Weakening{Driver: d.driver, Kind: "driver_scope_widened", Detail: fmt.Sprintf(format, args...)})
}

func (d *scopeDiff) lost(kind, format string, args ...any) {
	d.narrowed = append(d.narrowed, DriverChange{Driver: d.driver, Kind: kind, Detail: fmt.Sprintf(format, args...)})
}

func scopeChanged(name, wasOfficial, nowOfficial string, was, now any) ([]Weakening, []DriverChange, any, any, bool) {
	kind, known := scopeDrivers[wasOfficial]
	if !known || wasOfficial != nowOfficial {
		return nil, nil, nil, nil, false
	}
	wasPol, wasObject := cloneJSON(was).(map[string]any)
	nowPol, nowObject := cloneJSON(now).(map[string]any)
	if !wasObject || !nowObject {
		return nil, nil, nil, nil, false
	}
	d := &scopeDiff{driver: name}
	for _, sk := range kind.lists {
		d.compareList(sk, "", wasPol, nowPol)
	}
	for _, sk := range kind.aliases {
		d.compareAliases(sk, wasPol, nowPol)
	}
	if kind.entries != "" {
		d.compareEntries(kind, wasPol, nowPol)
	}
	return d.weak, d.narrowed, wasPol, nowPol, true
}

func (d *scopeDiff) compareList(sk scopeKey, owner string, wasPol, nowPol map[string]any) {
	wasL, ok := stringList(wasPol, sk.key)
	if !ok {
		return
	}
	nowL, ok := stringList(nowPol, sk.key)
	if !ok {
		return
	}
	delete(wasPol, sk.key)
	delete(nowPol, sk.key)
	where := "the policy's " + sk.key
	if owner != "" {
		where = owner + "'s " + sk.key
	}
	if added := missingFrom(nowL, wasL); len(added) > 0 {
		d.widened("%s gained %s %s: steps may now %s %s", where, plural.Word(len(added), sk.noun, sk.nouns), strings.Join(added, ", "), sk.verb, plural.Word(len(added), "it", "them"))
	}
	if removed := missingFrom(wasL, nowL); len(removed) > 0 {
		d.lost("driver_scope_narrowed", "%s lost %s %s", where, plural.Word(len(removed), sk.noun, sk.nouns), strings.Join(removed, ", "))
	}
}

func (d *scopeDiff) compareAliases(sk scopeKey, wasPol, nowPol map[string]any) {
	wasM, ok := stringMap(wasPol, sk.key)
	if !ok {
		return
	}
	nowM, ok := stringMap(nowPol, sk.key)
	if !ok {
		return
	}
	delete(wasPol, sk.key)
	delete(nowPol, sk.key)
	for _, alias := range keysOf(wasM, nowM) {
		b, inBase := wasM[alias]
		h, inHead := nowM[alias]
		switch {
		case !inBase:
			d.widened("%s gained alias %s for %s %s: steps may now %s it", sk.key, alias, sk.noun, h, sk.verb)
		case !inHead:
			d.lost("driver_scope_narrowed", "%s lost alias %s (%s %s)", sk.key, alias, sk.noun, b)
		case b != h:
			d.widened("%s alias %s names %s %s instead of %s: steps that name it now %s another %s", sk.key, alias, sk.noun, h, b, sk.verb, sk.noun)
		}
	}
}

func (d *scopeDiff) compareEntries(kind scopeDriver, wasPol, nowPol map[string]any) {
	wasE, ok := wasPol[kind.entries].(map[string]any)
	if !ok {
		return
	}
	nowE, ok := nowPol[kind.entries].(map[string]any)
	if !ok {
		return
	}
	seen := map[string]bool{}
	for k := range wasE {
		seen[k] = true
	}
	for k := range nowE {
		seen[k] = true
	}
	for _, entry := range slices.Sorted(maps.Keys(seen)) {
		owner := kind.entryNoun + " " + entry
		b, bIsObject := wasE[entry].(map[string]any)
		h, hIsObject := nowE[entry].(map[string]any)
		_, inBase := wasE[entry]
		_, inHead := nowE[entry]
		switch {
		case !inBase && hIsObject:
			if lists, ok := entryLists(kind, h); ok {
				d.widened("%s was added, so steps may now %s: %s", owner, lists, canonical(h))
				delete(nowE, entry)
			}
		case !inHead && bIsObject:
			if lists, ok := entryLists(kind, b); ok {
				d.lost("driver_scope_narrowed", "%s was removed, so steps no longer %s", owner, lists)
				delete(wasE, entry)
			}
		case bIsObject && hIsObject:
			for _, sk := range kind.lists {
				d.compareList(sk, owner, b, h)
			}
			if kind.levels {
				d.compareConsistency(owner, b, h)
			}
		}
	}
}

func entryLists(kind scopeDriver, entry map[string]any) (string, bool) {
	var parts []string
	for _, sk := range kind.lists {
		list, ok := stringList(entry, sk.key)
		if !ok {
			return "", false
		}
		if len(list) > 0 {
			parts = append(parts, fmt.Sprintf("%s %s %s", sk.verb, plural.Word(len(list), sk.noun, sk.nouns), strings.Join(list, ", ")))
		}
	}
	if len(parts) == 0 {
		return "", false
	}
	return strings.Join(parts, " and "), true
}

func (d *scopeDiff) compareConsistency(owner string, wasE, nowE map[string]any) {
	b, ok := consistencyLevel(wasE)
	if !ok {
		return
	}
	h, ok := consistencyLevel(nowE)
	if !ok {
		return
	}
	was, became := levelText(wasE, b), levelText(nowE, h)
	delete(wasE, "consistency")
	delete(nowE, "consistency")
	if b == h {
		return
	}
	bRank, bKnown := consistencyRank[b]
	hRank, hKnown := consistencyRank[h]
	switch {
	case !bKnown || !hKnown:
		d.weak = append(d.weak, Weakening{Driver: d.driver, Kind: "consistency_weakened",
			Detail: fmt.Sprintf("%s's consistency %s became %s, which can't be compared; read the file diff", owner, was, became)})
	case hRank > bRank:
		d.lost("consistency_raised", "%s's consistency %s became %s, so its reads wait for more replicas", owner, was, became)
	default:
		d.weak = append(d.weak, Weakening{Driver: d.driver, Kind: "consistency_weakened",
			Detail: fmt.Sprintf("%s's consistency %s became %s: %s, so a claim that a row is absent, or still holds its old value, may now pass on a replica that hasn't seen the application's write", owner, was, became, levelMisses(h))})
	}
}

func levelMisses(level string) string {
	switch level {
	case "each_quorum":
		return "an each_quorum read can miss a write that fewer than a quorum of replicas hold, such as one made at ONE, which an all read sees"
	case "quorum":
		return "a quorum read can miss a LOCAL_QUORUM write made in any data center when the cluster has more than one"
	case "local_quorum":
		return "a local_quorum read can miss a write held only in another data center, such as a QUORUM write, or a LOCAL_QUORUM write made there"
	}
	return "a " + level + " read can miss a write the application has just made"
}

func levelText(entry map[string]any, level string) string {
	if _, has := entry["consistency"]; !has {
		return level + defaultNote
	}
	return level
}

func consistencyLevel(entry map[string]any) (string, bool) {
	v, has := entry["consistency"]
	if !has {
		return consistencyDefault, true
	}
	text, isText := v.(string)
	return text, isText
}

func stringList(pol map[string]any, key string) ([]string, bool) {
	v, has := pol[key]
	if !has {
		return nil, true
	}
	list, isList := v.([]any)
	if !isList {
		return nil, false
	}
	out := make([]string, 0, len(list))
	for _, e := range list {
		text, isText := e.(string)
		if !isText {
			return nil, false
		}
		out = append(out, text)
	}
	return out, true
}

func stringMap(pol map[string]any, key string) (map[string]string, bool) {
	v, has := pol[key]
	if !has {
		return map[string]string{}, true
	}
	m, isObject := v.(map[string]any)
	if !isObject {
		return nil, false
	}
	out := map[string]string{}
	for k, e := range m {
		text, isText := e.(string)
		if !isText {
			return nil, false
		}
		out[k] = text
	}
	return out, true
}

func missingFrom(list, other []string) []string {
	var out []string
	for _, e := range list {
		if !slices.Contains(other, e) && !slices.Contains(out, e) {
			out = append(out, e)
		}
	}
	return out
}

func cloneJSON(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = cloneJSON(e)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = cloneJSON(e)
		}
		return out
	}
	return v
}
