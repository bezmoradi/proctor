package kafka

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kerr"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/plural"
)

const groupDead = "Dead"

type groupArgs struct {
	Group  string   `json:"group"`
	Topics []string `json:"topics"`
}

type groupState struct {
	state   string
	members int
}

func (d *Driver) describeGroup(ctx context.Context, g string) (groupState, error) {
	adm := kadm.NewClient(d.client)
	described, err := adm.DescribeGroups(ctx, g)
	if err != nil {
		return groupState{}, err
	}
	dg, ok := described[g]
	switch {
	case !ok:
	case dg.Err != nil && !errors.Is(dg.Err, kerr.GroupIDNotFound):
		return groupState{}, dg.Err
	case dg.Err == nil && dg.State != "" && dg.State != groupDead:
		return groupState{state: dg.State, members: len(dg.Members)}, nil
	}
	next, err := adm.DescribeConsumerGroups(ctx, g)
	if err != nil {
		if errors.Is(err, kerr.UnsupportedVersion) || errors.Is(err, kerr.GroupIDNotFound) || errors.Is(err, kerr.InvalidRequest) {
			return groupState{state: groupDead}, nil
		}
		var se *kadm.ShardErrors
		if errors.As(err, &se) && len(se.Errs) > 0 && errors.Is(se.Errs[0].Err, kerr.UnsupportedVersion) {
			return groupState{state: groupDead}, nil
		}
		return groupState{}, err
	}
	cg, ok := next[g]
	switch {
	case !ok || errors.Is(cg.Err, kerr.GroupIDNotFound) || errors.Is(cg.Err, kerr.UnsupportedVersion) || errors.Is(cg.Err, kerr.InvalidGroupID):
		return groupState{state: groupDead}, nil
	case cg.Err != nil:
		return groupState{}, cg.Err
	case cg.State == "":
		return groupState{state: groupDead}, nil
	}
	return groupState{state: cg.State, members: len(cg.Members)}, nil
}

func (d *Driver) checkGroup(a groupArgs) error {
	refuse := func(format string, args ...any) error {
		return protocol.Lastingf(protocol.CauseInvalidRequest, format, args...)
	}
	if !slices.Contains(d.groups, a.Group) {
		return refuse("consumer group %q isn't in the policy's %s (%s), so nothing is read (%s)", a.Group, groupsKey, listText(d.groups), rulePolicy)
	}
	if len(a.Topics) == 0 || len(a.Topics) > MaxTopics {
		return refuse("group_offsets takes 1 to %d topics, and got %d, so nothing is read (%s)", MaxTopics, len(a.Topics), ruleArgs)
	}
	seen := map[string]int{}
	for i, t := range a.Topics {
		if j, dup := seen[t]; dup {
			return refuse("topics[%d] repeats topics[%d] (%s), so nothing is read (%s)", i, j, t, ruleArgs)
		}
		seen[t] = i
		if !slices.Contains(d.reads, t) && !slices.Contains(d.produces, t) {
			return refuse("topic %q is in neither %s nor %s of the policy, so nothing is read (%s)", t, readTopicsKey, produceKey, rulePolicy)
		}
	}
	return nil
}

func (d *Driver) groupOffsets(ctx context.Context, p protocol.CallParams, start time.Time) (protocol.CallResult, error) {
	var a groupArgs
	if err := protocol.Decode(p.Args, &a); err != nil {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "group_offsets: %v", err)
	}
	if err := d.checkGroup(a); err != nil {
		return protocol.CallResult{}, err
	}
	what := fmt.Sprintf("consumer group %s on %s", a.Group, strings.Join(a.Topics, ", "))
	on := what + " on " + d.conn.where()
	st, err := d.describeGroup(ctx, a.Group)
	if err != nil {
		return protocol.CallResult{}, d.conn.classify(ctx, err, on+": describing the group")
	}
	adm := kadm.NewClient(d.client)
	committed, err := adm.FetchOffsetsForTopics(ctx, a.Group, a.Topics...)
	if err == nil {
		err = committed.Error()
	}
	if err != nil {
		return protocol.CallResult{}, d.conn.classify(ctx, err, on+": fetching the group's committed offsets")
	}
	ends, err := adm.ListCommittedOffsets(ctx, a.Topics...)
	if err == nil {
		err = ends.Error()
	}
	if err != nil {
		return protocol.CallResult{}, d.conn.classify(ctx, err, on+": listing each partition's end")
	}
	starts, err := adm.ListStartOffsets(ctx, a.Topics...)
	if err == nil {
		err = starts.Error()
	}
	if err != nil {
		return protocol.CallResult{}, d.conn.classify(ctx, err, on+": listing each partition's start")
	}
	var parts []any
	var lines []string
	var total int64
	for _, t := range a.Topics {
		listed := ends[t]
		if len(listed) == 0 {
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseQueryError, "%s: topic %s has no partitions; the driver never creates topics", on, t)
		}
		ids := make([]int32, 0, len(listed))
		for id := range listed {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		for _, id := range ids {
			end := listed[id].Offset
			entry := map[string]any{"topic": t, "partition": id, "end": end}
			var lag int64
			at := int64(-1)
			if c, ok := committed.Lookup(t, id); ok {
				at = c.At
			}
			if at >= 0 {
				entry["committed"] = at
				lag = max(end-at, 0)
				lines = append(lines, fmt.Sprintf("%s[%d]: committed %d, end %d, lag %d", t, id, at, end, lag))
			} else {
				from := end
				if s, ok := starts.Lookup(t, id); ok {
					from = s.Offset
				}
				lag = max(end-from, 0)
				lines = append(lines, fmt.Sprintf("%s[%d]: no committed offset, start %d, end %d, lag %d", t, id, from, end, lag))
			}
			entry["lag"] = lag
			total += lag
			parts = append(parts, entry)
		}
	}
	fact := map[string]any{
		"group":      a.Group,
		"state":      st.state,
		"members":    st.members,
		"lag":        total,
		"partitions": parts,
	}
	return protocol.CallResult{Fact: fact, Evidence: protocol.Evidence{
		Summary:         fmt.Sprintf("%s -> %s, %d %s, lag %d", on, st.state, st.members, plural.Word(st.members, "member", "members"), total),
		ResponseExcerpt: strings.Join(lines, "\n"),
		DurationMS:      time.Since(start).Milliseconds(),
	}}, nil
}
