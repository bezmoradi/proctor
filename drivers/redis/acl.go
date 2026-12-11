package redis

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol"
)

const (
	proofName    = "read_only"
	proveTimeout = 5 * time.Second
	grant        = "+@read +acl|whoami +acl|getuser"
)

var safeCommands = map[string]bool{
	"ping": true, "echo": true, "select": true, "hello": true, "auth": true,
	"acl|whoami": true, "acl|getuser": true, "client|getname": true, "client|id": true,
	"type": true, "pttl": true, "ttl": true, "exists": true, "get": true, "getrange": true, "strlen": true,
	"hlen": true, "hscan": true, "hget": true, "hgetall": true, "llen": true, "lrange": true,
	"scard": true, "sscan": true, "smembers": true, "zcard": true, "zrange": true, "zscan": true, "scan": true,
	"subscribe": true, "psubscribe": true, "unsubscribe": true, "punsubscribe": true,
}

var subscribeGrants = map[string]bool{"subscribe": true, "psubscribe": true, "@pubsub": true, "@slow": true, "@all": true}

func (d *Driver) Prove(ctx context.Context) (protocol.ProveResult, error) {
	proof := func(status, format string, args ...any) (protocol.ProveResult, error) {
		return protocol.ProveResult{Proofs: []protocol.Proof{{Name: proofName, Status: status, Detail: fmt.Sprintf(format, args...) + " (" + ruleReadOnly + ")"}}}, nil
	}
	if d.client == nil {
		return protocol.ProveResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the redis driver has no connection")
	}
	ctx, cancel := context.WithTimeout(ctx, proveTimeout)
	defer cancel()
	unable := func(err error, command string) (protocol.ProveResult, error) {
		msg, isServer := serverError(err)
		switch {
		case isServer && strings.HasPrefix(msg, "NOPERM"):
			return proof(protocol.ProofUnproven, "the user can't run %s, so the driver can't read its rules; grant it +acl|whoami +acl|getuser to let the driver prove it can't write. The driver itself sends only read commands", command)
		case isServer && (strings.Contains(strings.ToLower(msg), "unknown command") || strings.Contains(strings.ToLower(msg), "unknown subcommand")):
			return proof(protocol.ProofUnproven, "the server answers %s with %q: it has no ACL (Redis before 6), so nothing stops the connection from writing; use Redis 6 or later, with a user that can only read. The driver itself sends only read commands", command, d.conn.scrub(msg))
		}
		return proof(protocol.ProofFailed, "%s", d.conn.classify(ctx, err, command+" on "+d.conn.where()).Message)
	}
	who, err := d.client.Do(ctx, "ACL", "WHOAMI").Text()
	if err != nil {
		return unable(err, "ACL WHOAMI")
	}
	raw, err := d.client.Do(ctx, "ACL", "GETUSER", who).Result()
	if err != nil {
		return unable(err, "ACL GETUSER "+who)
	}
	info := asMap(raw)
	if info == nil {
		return proof(protocol.ProofFailed, "ACL GETUSER %s answered something other than the user's rules", who)
	}
	problems := d.ruleProblems("", info)
	if sel, ok := info["selectors"].([]any); ok {
		for i, s := range sel {
			m := asMap(s)
			if m == nil {
				problems = append(problems, fmt.Sprintf("selector %d can't be read", i+1))
				continue
			}
			problems = append(problems, d.ruleProblems(fmt.Sprintf("selector %d: ", i+1), m)...)
		}
	}
	can, sends, allowed := "read the policy's keys", "only read commands", "only read commands"
	reach := fmt.Sprintf("reach only keys within the policy's patterns (%s)", d.policyText())
	if len(d.channels) > 0 {
		can, sends, allowed = "read the policy's keys and subscribe to its channels", "only read commands and SUBSCRIBE or PSUBSCRIBE, and never publishes", "only read commands and SUBSCRIBE or PSUBSCRIBE"
		reach = fmt.Sprintf("reach only keys within the policy's patterns (%s) and channels within its channel patterns (%s), and it can't publish", d.policyText(), d.channelText())
		if len(d.patterns) == 0 {
			can = "subscribe to the policy's channels"
			reach = fmt.Sprintf("reach no keys and only channels within the policy's channel patterns (%s), and it can't publish", d.channelText())
		}
	}
	if len(problems) > 0 {
		return proof(protocol.ProofUnproven, "user %s can do more than %s: %s. Redis doesn't stop the connection from doing it; the driver itself sends %s. For a provable user, run ACL SETUSER <name> on ><password> %s", who, can, strings.Join(problems, "; "), sends, d.grant())
	}
	return proof(protocol.ProofProven, "user %s may run %s (%s) and %s", who, allowed, strings.TrimSpace(asText(info["commands"])), reach)
}

func (d *Driver) grant() string {
	var out strings.Builder
	out.WriteString("resetkeys")
	for _, p := range d.patterns {
		out.WriteString(" ~" + p.text)
	}
	if len(d.channels) > 0 {
		out.WriteString(" resetchannels")
		for _, p := range d.channels {
			out.WriteString(" &" + p.text)
		}
	}
	out.WriteString(" -@all " + grant)
	if len(d.channels) > 0 {
		out.WriteString(" +subscribe +psubscribe")
	}
	return out.String()
}

func asMap(v any) map[string]any {
	out := map[string]any{}
	switch m := v.(type) {
	case map[any]any:
		for k, e := range m {
			out[fmt.Sprint(k)] = e
		}
	case map[string]any:
		return m
	case []any:
		if len(m)%2 != 0 {
			return nil
		}
		for i := 0; i < len(m); i += 2 {
			out[fmt.Sprint(m[i])] = m[i+1]
		}
	default:
		return nil
	}
	return out
}

func asText(v any) string {
	s, _ := v.(string)
	return s
}

func (d *Driver) ruleProblems(prefix string, info map[string]any) []string {
	var out []string
	cmds, ok := info["commands"].(string)
	if !ok {
		return []string{prefix + "its command rules can't be read"}
	}
	out = append(out, commandProblems(prefix, cmds)...)
	if maySubscribe(cmds) {
		out = append(out, d.channelProblems(prefix, info)...)
	}
	var patterns []string
	switch k := info["keys"].(type) {
	case string:
		for t := range strings.FieldsSeq(k) {
			switch {
			case t == "allkeys":
				patterns = append(patterns, "*")
			case t == "resetkeys":
				patterns = nil
			case strings.HasPrefix(t, "~"):
				patterns = append(patterns, t[1:])
			case strings.HasPrefix(t, "%"):
				if _, p, found := strings.Cut(t, "~"); found {
					patterns = append(patterns, p)
				} else {
					out = append(out, fmt.Sprintf("%sits key rule %s can't be read", prefix, t))
				}
			default:
				out = append(out, fmt.Sprintf("%sits key rule %s can't be read", prefix, t))
			}
		}
	case []any:
		for _, e := range k {
			s, _ := e.(string)
			patterns = append(patterns, strings.TrimPrefix(s, "~"))
		}
	case nil:
	default:
		out = append(out, prefix+"its key rules can't be read")
	}
	for _, p := range patterns {
		g, err := parseGlob(p)
		if err != nil || len(d.covering(g)) == 0 {
			out = append(out, fmt.Sprintf("%sits key pattern ~%s reaches keys outside the policy's patterns", prefix, p))
		}
	}
	return out
}

func commandProblems(prefix, rules string) []string {
	tokens := strings.Fields(strings.ToLower(rules))
	from := 0
	for i, t := range tokens {
		if t == "-@all" || t == "nocommands" {
			from = i + 1
		}
	}
	seen := map[string]bool{}
	var unsafe []string
	for i := from; i < len(tokens); i++ {
		t := tokens[i]
		var name string
		switch {
		case t == "allcommands":
			name = "@all"
		case strings.HasPrefix(t, "+"):
			name = t[1:]
		default:
			continue
		}
		if name == "@read" || safeCommands[name] || withdrawn(name, tokens[i+1:]) || seen[name] {
			continue
		}
		seen[name] = true
		unsafe = append(unsafe, "+"+name)
	}
	if len(unsafe) == 0 {
		return nil
	}
	sort.Strings(unsafe)
	return []string{fmt.Sprintf("%sits rules %s allow commands besides @read and the few connection commands the driver needs, and may include writes", prefix, strings.Join(unsafe, " "))}
}

func withdrawn(name string, later []string) bool {
	parent, _, _ := strings.Cut(name, "|")
	for _, t := range later {
		if t == "-"+name || (parent != name && t == "-"+parent) {
			return true
		}
	}
	return false
}

func maySubscribe(rules string) bool {
	tokens := strings.Fields(strings.ToLower(rules))
	from := 0
	for i, t := range tokens {
		if t == "-@all" || t == "nocommands" {
			from = i + 1
		}
	}
	for i := from; i < len(tokens); i++ {
		t := tokens[i]
		switch {
		case t == "allcommands":
			return true
		case strings.HasPrefix(t, "+") && subscribeGrants[t[1:]] && !withdrawn(t[1:], tokens[i+1:]):
			return true
		}
	}
	return false
}

func (d *Driver) channelProblems(prefix string, info map[string]any) []string {
	var patterns []string
	switch c := info["channels"].(type) {
	case string:
		for t := range strings.FieldsSeq(c) {
			switch {
			case t == "allchannels":
				patterns = append(patterns, "*")
			case t == "resetchannels":
				patterns = nil
			case strings.HasPrefix(t, "&"):
				patterns = append(patterns, t[1:])
			default:
				return []string{fmt.Sprintf("%sits channel rule %s can't be read", prefix, t)}
			}
		}
	case []any:
		for _, e := range c {
			s, _ := e.(string)
			patterns = append(patterns, strings.TrimPrefix(s, "&"))
		}
	case nil:
		if prefix != "" {
			return nil
		}
		return []string{"it may subscribe, and the server reports no channel rules (Redis before 6.2), so it may subscribe to every channel"}
	default:
		return []string{prefix + "its channel rules can't be read"}
	}
	var out []string
	for _, p := range patterns {
		g, err := parseGlob(p)
		if err != nil || len(covering(d.channels, g)) == 0 {
			out = append(out, fmt.Sprintf("%sit may subscribe, and its channel pattern &%s reaches channels outside the policy's channel patterns (%s)", prefix, p, d.channelText()))
		}
	}
	return out
}
