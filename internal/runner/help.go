package runner

const (
	HelpEventually = "eventually"
	HelpSampled    = "sampled"
	HelpLate       = "late"
	HelpThinned    = "thinned"
)

type PassWithHelp struct {
	ID      string `json:"id"`
	Step    string `json:"step"`
	Reason  string `json:"reason"`
	Samples int    `json:"samples,omitempty"`

	SamplesDue    int     `json:"samples_due,omitempty"`
	WindowMS      float64 `json:"window_ms,omitempty"`
	PassedAfterMS float64 `json:"passed_after_ms,omitempty"`
}

func passesWithHelp(scenarios []ScenarioResult, passed func(ScenarioResult) bool) []PassWithHelp {
	var out []PassWithHelp
	seen := map[string]int{}
	for _, sc := range scenarios {
		id := sc.ID
		if sc.Table != "" {
			id = sc.Table + "/" + sc.ID
		}
		if !passed(sc) {
			continue
		}
		for _, st := range sc.Steps {
			if st.Result != Pass || (st.Phase != PhaseSetup && st.Phase != PhaseVerification) {
				continue
			}
			for _, p := range helpOf(id, st) {
				key := p.ID + "\x00" + p.Step + "\x00" + p.Reason
				if i, ok := seen[key]; ok {
					out[i] = furtherFromPlan(out[i], p)
					continue
				}
				seen[key] = len(out)
				out = append(out, p)
			}
		}
	}
	return out
}

func helpOf(id string, st StepResult) []PassWithHelp {
	p := PassWithHelp{ID: id, Step: st.ID, Samples: st.Samples}
	var out []PassWithHelp
	add := func(reason string) *PassWithHelp {
		p.Reason = reason
		out = append(out, p)
		return &out[len(out)-1]
	}
	switch {
	case st.Notice == SamplingNotice:
		add(HelpSampled)
		if st.SamplesSkipped > 0 {
			add(HelpThinned).SamplesDue = st.Samples + st.SamplesSkipped
		}
	case st.timing == modeEventually:
		if st.Samples > 1 {
			add(HelpEventually)
		}
		if window := millis(st.window); st.DurationMS > window {
			late := add(HelpLate)
			late.WindowMS, late.PassedAfterMS = window, st.DurationMS
		}
	}
	return out
}

func furtherFromPlan(a, b PassWithHelp) PassWithHelp {
	switch a.Reason {
	case HelpThinned:
		if b.Samples*a.SamplesDue < a.Samples*b.SamplesDue {
			return b
		}
	case HelpLate:
		if b.PassedAfterMS > a.PassedAfterMS {
			return b
		}
	default:
		a.Samples = max(a.Samples, b.Samples)
	}
	return a
}
