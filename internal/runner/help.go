package runner

const (
	HelpEventually = "eventually"
	HelpSampled    = "sampled"
)

type PassWithHelp struct {
	ID      string `json:"id"`
	Step    string `json:"step"`
	Reason  string `json:"reason"`
	Samples int    `json:"samples,omitempty"`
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
			p := PassWithHelp{ID: id, Step: st.ID, Samples: st.Samples}
			switch {
			case st.Notice == SamplingNotice:
				p.Reason = HelpSampled
			case st.Samples > 1 && st.timing == modeEventually:
				p.Reason = HelpEventually
			default:
				continue
			}
			key := p.ID + "\x00" + p.Step + "\x00" + p.Reason
			if i, ok := seen[key]; ok {
				out[i].Samples = max(out[i].Samples, p.Samples)
				continue
			}
			seen[key] = len(out)
			out = append(out, p)
		}
	}
	return out
}
