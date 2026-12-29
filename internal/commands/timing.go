package commands

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol/duration"
	"proctor/internal/integrity"
)

const worthSpeedingUp = 10 * time.Second

type runTiming struct {
	CheckingMS  int64 `json:"checking_ms"`
	PrepareMS   int64 `json:"prepare_ms"`
	UpMS        int64 `json:"up_ms"`
	WaitedMS    int64 `json:"waited_ms"`
	ScenariosMS int64 `json:"scenarios_ms"`

	downMS int64
}

func (doc *instancesDoc) time(checking, waited time.Duration, scenarios []time.Duration) {
	t := &runTiming{CheckingMS: checking.Milliseconds()}
	if doc.Prepare != nil {
		t.PrepareMS = doc.Prepare.DurationMS
		waited += doc.Prepare.waited
	}
	for k, r := range doc.Runs {
		down, up := int64(0), int64(0)
		if r.Recovered != nil {
			down = r.Recovered.DurationMS
		}
		if r.Up != nil {
			up = r.Up.DurationMS
		}
		if down+up > t.UpMS {
			t.UpMS, t.downMS = down+up, down
		}
		t.ScenariosMS = max(t.ScenariosMS, scenarios[k].Milliseconds())
	}
	t.WaitedMS = waited.Milliseconds()
	doc.Timing = t
}

func shownMS(ms int64) string {
	d := time.Duration(ms) * time.Millisecond
	if d >= 10*time.Second {
		return duration.Format(d.Round(time.Second))
	}
	if d >= time.Second {
		return duration.Format(d.Round(100 * time.Millisecond))
	}
	return duration.Format(d)
}

func (t *runTiming) write(w io.Writer) {
	var parts []string
	for _, p := range []struct {
		ms   int64
		what string
	}{{t.CheckingMS, "checking the suite"}, {t.PrepareMS, "preparing"}, {t.UpMS, "starting"}, {t.WaitedMS, "waiting for other runs"}} {
		if p.ms >= 50 {
			parts = append(parts, shownMS(p.ms)+" "+p.what)
		}
	}
	if t.ScenariosMS > 0 {
		parts = append(parts, shownMS(t.ScenariosMS)+" on scenarios")
	}
	if len(parts) > 0 {
		fmt.Fprintf(w, "Time: %s\n", strings.Join(parts, ", "))
	}
}

func (t *runTiming) longerThanScenarios(ms int64) bool {
	return t.ScenariosMS > 0 && ms > t.ScenariosMS && ms > worthSpeedingUp.Milliseconds()
}

func (t *runTiming) slowStart() bool {
	return t.longerThanScenarios(t.CheckingMS + t.PrepareMS + t.UpMS + t.WaitedMS)
}

func (doc *instancesDoc) sayWhatIsSlow(w io.Writer, rep *integrity.Report) {
	t := doc.Timing
	if !t.longerThanScenarios(t.PrepareMS + t.UpMS) {
		return
	}
	prepare, up, down := rep.EnvironmentScripts()
	upMS := t.UpMS - t.downMS
	longest, fix := up, "let it start only what the scenarios need, or"
	switch {
	case t.PrepareMS >= max(upMS, t.downMS):
		longest, fix = prepare, "let it build only what changed, or"
	case t.downMS > upMS:
		longest, fix = down+", which had an instance left to stop", "end each run with its down, and"
	}
	fmt.Fprintf(w, "proctor run: getting the environment ready took longer than the scenarios, most of it in %s: %s, while the application stays as it is, keep the environment up with proctor env up and run with --reuse-instance (docs/guides/environments.md, \"When getting ready is the slow part\")\n", safe(longest), fix)
}
