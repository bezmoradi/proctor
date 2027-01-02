package commands

import (
	"fmt"
	"io"
	"strings"

	"proctor/internal/runner"
)

const maxRepeat = 1000

func roundNote(round int) string {
	if round == 0 {
		return ""
	}
	return fmt.Sprintf(" [round %d]", round)
}

func writeRepeated(w io.Writer, scenarios []runner.ScenarioResult) {
	type tries struct {
		ran    int
		counts map[runner.Result]int
	}
	rounds := 0
	byID := map[string]*tries{}
	var ids []string
	for _, sc := range scenarios {
		rounds = max(rounds, sc.Round)
		id := strings.TrimPrefix(sc.Table+"/"+sc.ID, "/")
		if byID[id] == nil {
			byID[id] = &tries{counts: map[runner.Result]int{}}
			ids = append(ids, id)
		}
		byID[id].ran++
		byID[id].counts[sc.Result]++
	}
	if rounds == 0 {
		return
	}
	var bad []string
	for _, id := range ids {
		t := byID[id]
		var parts []string
		for _, r := range []struct {
			result runner.Result
			what   string
		}{{runner.Fail, "failed"}, {runner.Error, "ended in an error"}, {runner.NotRun, "didn't run"}} {
			if n := t.counts[r.result]; n > 0 {
				parts = append(parts, fmt.Sprintf("%d %s", n, r.what))
			}
		}
		if len(parts) > 0 {
			bad = append(bad, fmt.Sprintf("%s: %s of %d", safe(id), andList(parts), t.ran))
		}
	}
	if len(bad) == 0 {
		fmt.Fprintf(w, "Repeated: every scenario passed in each of %d rounds\n", rounds)
		return
	}
	fmt.Fprintf(w, "Repeated: in %d rounds, %s\n", rounds, shortList(bad, 20))
}
