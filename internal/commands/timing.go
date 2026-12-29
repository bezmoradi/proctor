package commands

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol/duration"
	"proctor/internal/integrity"
)

type runTiming struct {
	PrepareMS   int64 `json:"prepare_ms"`
	UpMS        int64 `json:"up_ms"`
	WaitedMS    int64 `json:"waited_ms"`
	ScenariosMS int64 `json:"scenarios_ms"`

	downMS int64
}

func (doc *instancesDoc) time(waited time.Duration, scenarios []time.Duration) {
	t := &runTiming{}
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
	}{{t.PrepareMS, "preparing"}, {t.UpMS, "starting"}, {t.WaitedMS, "waiting for other runs"}} {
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

func (doc *instancesDoc) sayWhatIsSlow(w io.Writer, rep *integrity.Report) {
	t := doc.Timing
	ready := time.Duration(t.PrepareMS+t.UpMS) * time.Millisecond
	if t.ScenariosMS == 0 || ready < worthSharing || t.PrepareMS+t.UpMS <= t.ScenariosMS {
		return
	}
	prepare, up, down := rep.EnvironmentScripts()
	var slow []string
	for _, s := range []struct {
		path string
		ms   int64
	}{{prepare, t.PrepareMS}, {down, t.downMS}, {up, t.UpMS - t.downMS}} {
		if s.ms >= time.Second.Milliseconds() {
			slow = append(slow, s.path+" took "+shownMS(s.ms))
		}
	}
	fmt.Fprintf(w, "proctor run: getting the environment ready took longer than the scenarios: %s, and the scenarios %s; let the script build only what changed and build separate parts side by side, or, while the application stays as it is, start an instance once with proctor env up and run against it with --reuse-instance (docs/guides/environments.md, \"When getting ready is the slow part\")\n",
		safe(andList(slow)), shownMS(t.ScenariosMS))
}
