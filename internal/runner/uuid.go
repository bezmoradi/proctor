package runner

import (
	"crypto/rand"
	"encoding/hex"

	"github.com/bezmoradi/proctor/protocol/refs"
	"proctor/internal/expr"
	"proctor/internal/model"
)

func NewUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b[:])
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

func uuidNames(steps []model.Step, logs []model.LogExpectation) []string {
	var names []string
	for _, st := range steps {
		for _, v := range []any{st.With, st.Expect, st.ExpectOneOf, st.Retry} {
			names = append(names, expr.UUIDs(refsIn(v))...)
		}
		for _, sv := range st.Save {
			q, err := expr.ParseQuery(sv.From)
			if err != nil {
				continue
			}
			for _, t := range q.FilterTexts() {
				n, _ := refs.Names(t)
				names = append(names, expr.UUIDs(n)...)
			}
		}
	}
	for _, l := range logs {
		names = append(names, expr.UUIDs(refsIn(l.Message.Value()))...)
	}
	return names
}

func addUUIDs(vars expr.Vars, names []string) {
	for _, n := range names {
		if _, made := vars[n]; !made {
			vars[n] = NewUUID()
		}
	}
}

func scenarioUUIDs(sc model.Scenario) []string {
	return uuidNames(allSteps(sc), sc.ExpectLogs)
}

func tableUUIDs(sc model.Scenario) []string {
	return uuidNames(append(append([]model.Step{}, sc.Setup...), sc.Teardown...), sc.ExpectLogs)
}

func rowUUIDs(sc model.Scenario) []string {
	return uuidNames(append(append([]model.Step{}, sc.Steps...), sc.Cleanup...), nil)
}
