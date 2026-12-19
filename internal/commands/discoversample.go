package commands

import (
	"context"
	"strings"

	"proctor/internal/discover"
	"proctor/internal/integrity"
	"proctor/internal/model"
	"proctor/internal/runner"
)

const ruleSample = "DSC-10"

func checkSamples(ctx context.Context, rep *integrity.Report, src integrity.Source, b *model.Binding, opt runner.Options) {
	if rep.Config == nil || rep.Discovery == nil || len(rep.Discovery.Cases) == 0 || rep.ExitCode() != exitOK {
		return
	}
	s, err := discover.Samples(src, rep)
	if err != nil {
		rep.AddInvalid(ruleSample, rep.DiscoveryPath, "cases: the first generated rows couldn't be made to check them: "+err.Error())
		return
	}
	ss, err := discover.SampleSource(src, s)
	if err != nil {
		rep.AddInvalid(ruleSample, rep.DiscoveryPath, "cases: the first generated rows couldn't be checked: "+err.Error())
		return
	}
	sr := integrity.Load(ss, rep.ConfigPath)
	msgs := sampleFindings(sr)
	if len(msgs) == 0 && sr.Config != nil {
		_, _, se := describeSteps(ctx, sr, b, opt)
		msgs = sampleFindings(sr)
		if se != nil {
			msgs = append(msgs, se.Msgs...)
		}
	}
	seen := map[string]bool{}
	for _, m := range msgs {
		table := ""
		for t := range s.Tables {
			if strings.Contains(m, "table "+t+" ") {
				table = t
			}
		}
		if table != "" && seen[table] {
			continue
		}
		seen[table] = true
		rep.AddInvalid(ruleSample, rep.DiscoveryPath, "cases: a row made of the values the domains give first is refused, so proctor discover would discard every generated case like it: "+m)
	}
}

func sampleFindings(r *integrity.Report) []string {
	var out []string
	for _, f := range r.Findings {
		out = append(out, strings.TrimSpace(f.Rule+" "+f.Path+": "+f.Message))
	}
	return out
}
