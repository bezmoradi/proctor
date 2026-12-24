package integrity

import (
	"fmt"
	"maps"
	"slices"

	"proctor/internal/model"
)

const (
	officialDynamoDB = "dynamodb"
	putRule          = "DDB-06"
)

func dynamoOp(d described, c *model.Config) (string, string) {
	driver, op, _ := model.SplitDo(d.at.step.Do)
	if dc := c.Drivers[driver]; dc.Repository() || dc.Official != officialDynamoDB {
		return "", ""
	}
	return driver, op
}

func takesTime(st *model.Step) bool {
	return hasTime(st) || st.Wait != "" || st.Repeat != nil
}

func (r *Report) checkRepeatedPuts(p string, ds []described, c *model.Config, table bool) {
	for j, later := range ds {
		alias, item, puts := putItem(later, c)
		if !puts || later.at.step.Wait != "" {
			continue
		}
		driver, _ := dynamoOp(later, c)
		names := tableKey(ds, c, driver, alias)
		for i := j - 1; i >= 0 && (!table || ds[i].at.setup == later.at.setup); i-- {
			earlier := ds[i]
			otherAlias, otherItem, other := putItem(earlier, c)
			otherDriver, op := dynamoOp(earlier, c)
			if other && otherDriver == driver && otherAlias == alias {
				if what, same := sameItem(item, otherItem, names); same {
					r.quietly(later.at.quiet, func() {
						r.add(Invalid, putRule, p, "%s (%s): puts %s into table %s, as step %s did, and no step between them can delete it, so this put always fails: put only creates an item. Change the item with %s.update, or give this one another key", later.at.label, later.at.step.ID, what, alias, earlier.at.step.ID, driver)
					})
					break
				}
			}
			if keeps := earlier.computes() || op != "" && op != "delete"; !keeps || !earlier.known || takesTime(earlier.at.step) {
				break
			}
		}
	}
}

func putItem(d described, c *model.Config) (string, map[string]any, bool) {
	_, op := dynamoOp(d, c)
	if op != "put" || !d.known || d.unsure || d.at.cleanup || d.at.step.Repeat != nil {
		return "", nil, false
	}
	with, _ := d.at.step.With.(map[string]any)
	alias, _ := with["table"].(string)
	item, _ := with["item"].(map[string]any)
	return alias, item, alias != "" && len(item) > 0
}

func tableKey(ds []described, c *model.Config, driver, alias string) []string {
	var names []string
	for _, d := range ds {
		on, op := dynamoOp(d, c)
		with, _ := d.at.step.With.(map[string]any)
		if on != driver || with["table"] != alias || !slices.Contains([]string{"get", "update", "delete"}, op) || d.at.step.HasUnlessPassed() {
			continue
		}
		key, _ := with["key"].(map[string]any)
		found := slices.Sorted(maps.Keys(key))
		if len(found) == 0 || names != nil && !slices.Equal(names, found) {
			return nil
		}
		names = found
	}
	return names
}

func sameItem(a, b map[string]any, names []string) (string, bool) {
	if canonicalJSON(a) == canonicalJSON(b) {
		return "the same item", true
	}
	key := map[string]any{}
	for _, name := range names {
		v, inA := a[name]
		w, inB := b[name]
		if !inA || !inB || canonicalJSON(v) != canonicalJSON(w) {
			return "", false
		}
		key[name] = v
	}
	return fmt.Sprintf("an item with the key %s", brief(canonicalJSON(key), briefTarget)), len(key) > 0
}
