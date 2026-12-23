package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/bezmoradi/proctor/protocol"
)

type updateArgsT struct {
	Table     string         `json:"table"`
	Key       map[string]any `json:"key"`
	Set       map[string]any `json:"set"`
	Remove    []string       `json:"remove"`
	Condition map[string]any `json:"condition"`
}

type deleteArgsT struct {
	Table     string         `json:"table"`
	Key       map[string]any `json:"key"`
	Condition map[string]any `json:"condition"`
}

type target struct {
	op    string
	alias string
	name  string
	pair  keyPair
	key   map[string]types.AttributeValue
}

type expression struct {
	names  map[string]string
	values map[string]types.AttributeValue
}

func (e *expression) name(prefix string, i int, attr string) string {
	n := fmt.Sprintf("#%s%d", prefix, i)
	e.names[n] = attr
	return n
}

func (e *expression) value(prefix string, i int, av types.AttributeValue) string {
	v := fmt.Sprintf(":%s%d", prefix, i)
	e.values[v] = av
	return v
}

func (e *expression) attributeValues() map[string]types.AttributeValue {
	if len(e.values) == 0 {
		return nil
	}
	return e.values
}

func (d *driver) item(ctx context.Context, op, alias string, key map[string]any) (target, error) {
	name, err := d.table(alias)
	if err != nil {
		return target{}, err
	}
	if len(key) == 0 {
		return target{}, protocol.Lastingf(protocol.CauseInvalidRequest, "key must name the item's primary key (DDB-02)")
	}
	tk, err := d.keysOf(ctx, alias)
	if err != nil {
		return target{}, err
	}
	pair := tk.table
	want := "partition key " + pair.partition
	if pair.sort != "" {
		want += " and sort key " + pair.sort
	}
	for _, attr := range []string{pair.partition, pair.sort} {
		if _, ok := key[attr]; attr != "" && !ok {
			return target{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s on %s: key has no %s; %s names one item by the whole primary key of table %s (%s): %s", op, alias, attr, op, alias, name, want)
		}
	}
	for _, attr := range slices.Sorted(maps.Keys(key)) {
		if attr != pair.partition && attr != pair.sort {
			return target{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s on %s: key attribute %q isn't a key of table %s (%s), whose key is %s", op, alias, attr, alias, name, want)
		}
	}
	av, err := toAttrMap(key, "$.key")
	if err != nil {
		return target{}, valueError(op, alias, err)
	}
	for _, attr := range slices.Sorted(maps.Keys(av)) {
		switch av[attr].(type) {
		case *types.AttributeValueMemberS, *types.AttributeValueMemberN:
		default:
			return target{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s on %s: key attribute %s must be text or a number (DDB-02)", op, alias, attr)
		}
	}
	return target{op: op, alias: alias, name: name, pair: pair, key: av}, nil
}

func (t target) isKey(attr string) bool {
	return attr == t.pair.partition || attr == t.pair.sort
}

func (d *driver) condition(e *expression, t target, cond map[string]any) (string, error) {
	parts := []string{"attribute_exists(" + e.name("k", 0, t.pair.partition) + ")"}
	for i, attr := range slices.Sorted(maps.Keys(cond)) {
		if attr == "" {
			return "", protocol.Lastingf(protocol.CauseInvalidRequest, "condition has an attribute with an empty name; name every attribute (DDB-04)")
		}
		av, err := toAttr(cond[attr], "$.condition."+attr)
		if err != nil {
			return "", valueError(t.op, t.alias, err)
		}
		parts = append(parts, e.name("c", i, attr)+" = "+e.value("c", i, av))
	}
	return strings.Join(parts, " AND "), nil
}

func (d *driver) update(ctx context.Context, a updateArgsT) (protocol.CallResult, error) {
	t, err := d.item(ctx, opUpdate, a.Table, a.Key)
	if err != nil {
		return protocol.CallResult{}, err
	}
	e := &expression{names: map[string]string{}, values: map[string]types.AttributeValue{}}
	cond, err := d.condition(e, t, a.Condition)
	if err != nil {
		return protocol.CallResult{}, err
	}
	var sets, removes []string
	for i, attr := range slices.Sorted(maps.Keys(a.Set)) {
		if attr == "" || t.isKey(attr) {
			return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "update on %s: set can't name %q; it names attributes other than the key (DDB-04)", a.Table, attr)
		}
		av, err := toAttr(a.Set[attr], "$.set."+attr)
		if err != nil {
			return protocol.CallResult{}, valueError(opUpdate, a.Table, err)
		}
		sets = append(sets, e.name("s", i, attr)+" = "+e.value("s", i, av))
	}
	seen := map[string]bool{}
	for i, attr := range a.Remove {
		_, inSet := a.Set[attr]
		if attr == "" || t.isKey(attr) || inSet || seen[attr] {
			return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "update on %s: remove can't name %q; it names attributes other than the key, each once, that set doesn't name (DDB-04)", a.Table, attr)
		}
		seen[attr] = true
		removes = append(removes, e.name("r", i, attr))
	}
	if len(sets) == 0 && len(removes) == 0 {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "update on %s: set and remove name no attribute; name at least one (DDB-04)", a.Table)
	}
	var clauses []string
	if len(sets) > 0 {
		clauses = append(clauses, "SET "+strings.Join(sets, ", "))
	}
	if len(removes) > 0 {
		clauses = append(clauses, "REMOVE "+strings.Join(removes, ", "))
	}
	_, err = d.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName:                           aws.String(t.name),
		Key:                                 t.key,
		UpdateExpression:                    aws.String(strings.Join(clauses, " ")),
		ConditionExpression:                 aws.String(cond),
		ExpressionAttributeNames:            e.names,
		ExpressionAttributeValues:           e.attributeValues(),
		ReturnValuesOnConditionCheckFailure: types.ReturnValuesOnConditionCheckFailureAllOld,
	}, sendOnce)
	if err != nil {
		if cf, ok := errors.AsType[*types.ConditionalCheckFailedException](err); ok {
			return protocol.CallResult{}, d.unmet(opUpdate, t, a.Key, a.Condition, cf.Item, "changed")
		}
		return protocol.CallResult{}, d.writeFailed(ctx, err, "update on "+a.Table)
	}
	request := map[string]any{"key": a.Key}
	if len(a.Set) > 0 {
		request["set"] = a.Set
	}
	if len(a.Remove) > 0 {
		request["remove"] = a.Remove
	}
	if len(a.Condition) > 0 {
		request["condition"] = a.Condition
	}
	return protocol.CallResult{
		Fact: map[string]any{"updated": true},
		Evidence: protocol.Evidence{
			Summary:         fmt.Sprintf("update on %s (%s) -> updated", a.Table, t.name),
			RequestExcerpt:  d.excerpt(fmt.Sprintf("UpdateItem %s if the item exists%s ", t.name, conditionWords(" and holds", a.Condition)), request),
			ResponseExcerpt: "updated",
		},
	}, nil
}

func (d *driver) delete(ctx context.Context, a deleteArgsT) (protocol.CallResult, error) {
	t, err := d.item(ctx, opDelete, a.Table, a.Key)
	if err != nil {
		return protocol.CallResult{}, err
	}
	in := &dynamodb.DeleteItemInput{
		TableName:    aws.String(t.name),
		Key:          t.key,
		ReturnValues: types.ReturnValueAllOld,
	}
	if a.Condition != nil {
		e := &expression{names: map[string]string{}, values: map[string]types.AttributeValue{}}
		cond, err := d.condition(e, t, a.Condition)
		if err != nil {
			return protocol.CallResult{}, err
		}
		in.ConditionExpression = aws.String(cond)
		in.ExpressionAttributeNames = e.names
		in.ExpressionAttributeValues = e.attributeValues()
		in.ReturnValuesOnConditionCheckFailure = types.ReturnValuesOnConditionCheckFailureAllOld
	}
	out, err := d.client.DeleteItem(ctx, in, sendOnce)
	if err != nil {
		if cf, ok := errors.AsType[*types.ConditionalCheckFailedException](err); ok {
			return protocol.CallResult{}, d.unmet(opDelete, t, a.Key, a.Condition, cf.Item, "deleted")
		}
		return protocol.CallResult{}, d.writeFailed(ctx, err, "delete on "+a.Table)
	}
	deleted := len(out.Attributes) > 0
	outcome, response := "no item, nothing deleted", "no item"
	if deleted {
		outcome, response = "deleted", "deleted item="
		if old, err := fromAttrMap(out.Attributes, "$.item"); err == nil {
			response = d.excerpt(response, old)
		} else {
			response = "deleted an item the driver can't show: " + d.scrub(err.Error())
		}
	}
	request := map[string]any{"key": a.Key}
	if len(a.Condition) > 0 {
		request["condition"] = a.Condition
	}
	return protocol.CallResult{
		Fact: map[string]any{"deleted": deleted},
		Evidence: protocol.Evidence{
			Summary:         fmt.Sprintf("delete on %s (%s) -> %s", a.Table, t.name, outcome),
			RequestExcerpt:  d.excerpt(fmt.Sprintf("DeleteItem %s%s ", t.name, conditionWords(" if the item exists and holds", a.Condition)), request),
			ResponseExcerpt: response,
		},
	}, nil
}

func valueError(op, alias string, err error) error {
	return protocol.Lastingf(protocol.CauseInvalidRequest, "%s on %s: %v (DDB-05)", op, alias, err)
}

func conditionWords(words string, cond map[string]any) string {
	if len(cond) == 0 {
		return ""
	}
	return words + " the condition"
}

func (d *driver) unmet(op string, t target, key, cond map[string]any, old map[string]types.AttributeValue, nothing string) error {
	if len(old) == 0 {
		if op == opDelete {
			return protocol.Lastingf(protocol.CauseInvalidRequest, "%s on %s: table %s has no item with key %s, so the condition can't hold and nothing was %s", op, t.alias, t.name, d.excerpt("", key), nothing)
		}
		return protocol.Lastingf(protocol.CauseInvalidRequest, "%s on %s: table %s has no item with key %s, so nothing was %s; update changes only an item that exists, and put creates one", op, t.alias, t.name, d.excerpt("", key), nothing)
	}
	holds := map[string]any{}
	var missing []string
	for _, attr := range slices.Sorted(maps.Keys(cond)) {
		av, ok := old[attr]
		if !ok {
			missing = append(missing, attr)
			continue
		}
		v, err := fromAttr(av, "$.item."+attr)
		if err != nil {
			return protocol.Lastingf(protocol.CauseInvalidRequest, "%s on %s: the item with key %s doesn't meet the condition %s, so nothing was %s", op, t.alias, d.excerpt("", key), d.excerpt("", cond), nothing)
		}
		holds[attr] = v
	}
	found := ""
	if len(holds) > 0 {
		found = "it holds " + d.excerpt("", holds)
	}
	if len(missing) > 0 {
		if found == "" {
			found = "it"
		} else {
			found += " and"
		}
		found += " has no " + strings.Join(missing, ", ")
	}
	return protocol.Lastingf(protocol.CauseInvalidRequest, "%s on %s: the item with key %s doesn't meet the condition %s: %s; nothing was %s", op, t.alias, d.excerpt("", key), d.excerpt("", cond), found, nothing)
}
