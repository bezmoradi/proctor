package mutreport

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"html/template"
	"path"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol/duration"
	"proctor/internal/model"
	"proctor/internal/mutate"
)

//go:embed assets/*.tmpl
var assets embed.FS

//go:embed assets/style.css
var styleCSS string

var pages = template.Must(template.New("").Funcs(template.FuncMap{"shown": shown}).ParseFS(assets, "assets/*.tmpl"))

type styleView struct {
	CSS  template.CSS
	Hash string
}

func inlineStyle() styleView {
	h := sha256.Sum256([]byte(styleCSS))
	return styleView{CSS: template.CSS(styleCSS), Hash: "sha256-" + base64.StdEncoding.EncodeToString(h[:])}
}

type Coverage interface {
	Profiled(file string) bool
	LineRan(file string, line int) (tracked, ran bool)
}

type Run struct {
	ProctorVersion string
	RenderedBy     string
	Repository     string
	Config         string
	MutantsFile    string
	StartedAt      string
	EndedAt        string
	DurationMS     int64
	Result         string
	ExitCode       int
	Stopped        string
	Baseline       string
	Coverage       string
	Scenarios      []string
	KilledByOnly   bool
}

type Input struct {
	Run      Run
	Mutants  []mutate.Result
	Sources  map[string]string
	Coverage Coverage
}

type Page struct {
	Name string
	Data []byte
}

type StaleError struct {
	Mutant, File, Reason string
}

func (e *StaleError) Error() string {
	return fmt.Sprintf("mutant %s: %s %s; the source changed since the run, so the page would show the wrong lines; rerun proctor mutate, or draw the pages with the source as it was", e.Mutant, e.File, e.Reason)
}

var verdicts = []mutate.Verdict{mutate.Survived, mutate.KilledElsewhere, mutate.FalseAlarm, mutate.Errored, mutate.NotRun, mutate.Killed, mutate.Harmless}

func shownVerdicts(ms []mutate.Result) []mutate.Verdict {
	if slices.ContainsFunc(ms, func(m mutate.Result) bool {
		return m.Harmless || m.Verdict == mutate.Harmless || m.Verdict == mutate.FalseAlarm
	}) {
		return verdicts
	}
	return slices.DeleteFunc(slices.Clone(verdicts), func(v mutate.Verdict) bool { return v == mutate.FalseAlarm || v == mutate.Harmless })
}

func Label(v mutate.Verdict) string {
	return strings.ReplaceAll(string(v), "_", " ")
}

func severity(v mutate.Verdict) int {
	return slices.Index(verdicts, v)
}

func Known(v mutate.Verdict) bool { return slices.Contains(verdicts, v) }

type verdictView struct {
	Verdict string
	Label   string
}

type countView struct {
	verdictView
	N int
}

type mutantView struct {
	verdictView
	Anchor   string
	ID       string
	Title    string
	Message  string
	KilledBy []model.Killer
	Failed   []string
	Failures []failureView
	Errors   []string
	Duration string
	Hunks    []Hunk
	Reason   string
	Error    string
	Ran      bool
	Others   []placeView
}

type placeView struct {
	File   string
	Href   string
	Line   int
	Reason string
}

type failureView struct {
	Scenario string
	Case     string
	Step     string
	Check    string
	Message  string
}

func failures(fs []mutate.Failure) []failureView {
	var out []failureView
	for _, f := range fs {
		v := failureView{Scenario: f.Scenario, Case: f.Case, Step: f.Step, Message: f.Message}
		if v.Message == "" {
			v.Message = f.Reason
		}
		if a := f.Assertion; a != nil {
			v.Check = strings.TrimSpace(a.Kind + " " + a.Target)
			if a.Claim != nil {
				v.Check += fmt.Sprintf(" claim[%d]", *a.Claim)
			}
			v.Message = a.Message
		}
		out = append(out, v)
	}
	return out
}

type lineView struct {
	N        int
	Text     string
	Class    string
	Coverage string
	Verdicts []verdictView
	Mutants  []mutantView
}

type linkView struct {
	verdictView
	placeView
	ID    string
	Title string
}

type fileRow struct {
	Path   string
	Href   string
	Counts []int
	Total  int
	sort   int
}

type headView struct {
	Title string
	Run   Run
	Style styleView
}

type indexView struct {
	headView
	Columns   []verdictView
	Counts    []countView
	Total     int
	Score     string
	Duration  string
	Survivors []linkView
	Alarms    []linkView
	Unjudged  int
	Files     []fileRow
	Unplaced  []linkView
}

type fileView struct {
	headView
	Path        string
	Columns     []verdictView
	Counts      []int
	Lines       []lineView
	Unplaced    []mutantView
	HasCoverage bool
	Profiled    bool
}

type placement struct {
	mutant int
	hunks  []Hunk
}

type fileState struct {
	path     string
	page     string
	text     string
	mutants  map[int]bool
	placed   []placement
	unplaced []placement
	reasons  map[int]string
}

func Render(in Input) ([]Page, error) {
	files := map[string]*fileState{}
	var order []string
	places := map[int][]placeView{}
	for i, m := range in.Mutants {
		byFile, fileOrder := groupEdits(m.Edits)
		for _, f := range fileOrder {
			idx := byFile[f]
			applied, before := appliedHash(m, f)
			text, present := in.Sources[f]
			if !present {
				if applied {
					return nil, &StaleError{Mutant: m.ID, File: f, Reason: "is no longer among the repository's files"}
				}
				places[i] = append(places[i], placeView{File: f, Reason: "the file isn't among the repository's files"})
				continue
			}
			if applied && before != hashOf(text) {
				return nil, &StaleError{Mutant: m.ID, File: f, Reason: "no longer has the sha256 the run recorded"}
			}
			st := files[f]
			if st == nil {
				st = &fileState{path: f, text: text, mutants: map[int]bool{}, reasons: map[int]string{}}
				files[f] = st
				order = append(order, f)
			}
			st.mutants[i] = true
			es := make([]model.Edit, len(idx))
			for k, j := range idx {
				es[k] = m.Edits[j]
			}
			hs, err := hunks(text, es, idx)
			if err != nil {
				if applied {
					return nil, fmt.Errorf("mutant %s: %s: %w", m.ID, f, err)
				}
				st.unplaced = append(st.unplaced, placement{mutant: i})
				st.reasons[i] = err.Error()
				continue
			}
			st.placed = append(st.placed, placement{mutant: i, hunks: hs})
		}
	}
	sort.Strings(order)
	for n, f := range order {
		st := files[f]
		st.page = fmt.Sprintf("file-%04d.html", n+1)
		for _, p := range st.placed {
			places[p.mutant] = append(places[p.mutant], placeView{File: f, Href: st.page + "#" + anchor(p.mutant, 0), Line: p.hunks[0].Line})
		}
		for _, p := range st.unplaced {
			places[p.mutant] = append(places[p.mutant], placeView{File: f, Href: st.page + "#" + anchor(p.mutant, 0)})
		}
	}
	for _, ps := range places {
		sort.SliceStable(ps, func(a, b int) bool { return placeRank(ps[a]) < placeRank(ps[b]) })
	}
	style := inlineStyle()
	head := func(title string) headView { return headView{Title: title, Run: in.Run, Style: style} }
	columns := shownVerdicts(in.Mutants)
	var out []Page
	idx := indexView{headView: head("Summary"), Columns: verdictViews(columns), Total: len(in.Mutants), Duration: elapsedText(in.Run.DurationMS)}
	counts := map[mutate.Verdict]int{}
	for _, m := range in.Mutants {
		counts[m.Verdict]++
	}
	for _, v := range columns {
		idx.Counts = append(idx.Counts, countView{verdictView: verdict(v), N: counts[v]})
	}
	idx.Score = score(counts)
	idx.Unjudged = counts[mutate.Errored] + counts[mutate.NotRun]
	for i, m := range in.Mutants {
		first := linkView{verdictView: verdict(m.Verdict), placeView: places[i][0], ID: m.ID, Title: m.Title}
		if first.Href == "" {
			idx.Unplaced = append(idx.Unplaced, first)
		}
		switch m.Verdict {
		case mutate.Survived, mutate.KilledElsewhere:
			idx.Survivors = append(idx.Survivors, first)
		case mutate.FalseAlarm:
			idx.Alarms = append(idx.Alarms, first)
		}
	}
	sort.SliceStable(idx.Survivors, func(a, b int) bool {
		return severity(mutate.Verdict(idx.Survivors[a].Verdict)) < severity(mutate.Verdict(idx.Survivors[b].Verdict))
	})
	for _, f := range order {
		st := files[f]
		row := fileRow{Path: f, Href: st.page, Counts: st.counts(in.Mutants, columns), Total: len(st.mutants)}
		for i := range st.mutants {
			if v := in.Mutants[i].Verdict; v == mutate.Survived || v == mutate.KilledElsewhere || v == mutate.FalseAlarm {
				row.sort++
			}
		}
		idx.Files = append(idx.Files, row)
		page, err := renderFile(in, st, head(f), places)
		if err != nil {
			return nil, err
		}
		out = append(out, Page{Name: st.page, Data: page})
	}
	sort.SliceStable(idx.Files, func(a, b int) bool { return idx.Files[a].sort > idx.Files[b].sort })
	var buf bytes.Buffer
	if err := pages.ExecuteTemplate(&buf, "index.tmpl", idx); err != nil {
		return nil, err
	}
	out = append([]Page{{Name: "index.html", Data: buf.Bytes()}}, out...)
	return out, nil
}

func placeRank(p placeView) int {
	switch {
	case p.Line > 0:
		return 0
	case p.Href != "":
		return 1
	}
	return 2
}

func renderFile(in Input, st *fileState, head headView, places map[int][]placeView) ([]byte, error) {
	columns := shownVerdicts(in.Mutants)
	v := fileView{headView: head, Path: st.path, Columns: verdictViews(columns), Counts: st.counts(in.Mutants, columns), HasCoverage: in.Coverage != nil}
	if in.Coverage != nil {
		v.Profiled = in.Coverage.Profiled(st.path)
	}
	src := splitLines(st.text)
	v.Lines = make([]lineView, len(src))
	for n, text := range src {
		v.Lines[n] = lineView{N: n + 1, Text: text}
		if v.Profiled {
			tracked, ran := in.Coverage.LineRan(st.path, n+1)
			switch {
			case ran:
				v.Lines[n].Coverage = "ran"
			case tracked:
				v.Lines[n].Coverage = "never ran"
				v.Lines[n].Class = "unrun"
			}
		}
	}
	seen := map[int]int{}
	type item struct {
		line   int
		mutant int
		hunks  []Hunk
	}
	var items []item
	for _, p := range st.placed {
		byLine := map[int][]Hunk{}
		var lines []int
		for _, h := range p.hunks {
			if _, ok := byLine[h.Line]; !ok {
				lines = append(lines, h.Line)
			}
			byLine[h.Line] = append(byLine[h.Line], h)
		}
		for _, l := range lines {
			items = append(items, item{line: l, mutant: p.mutant, hunks: byLine[l]})
		}
	}
	sort.SliceStable(items, func(a, b int) bool { return items[a].line < items[b].line })
	for _, it := range items {
		if it.line < 1 || it.line > len(v.Lines) {
			return nil, fmt.Errorf("mutant %s: line %d is outside %s", in.Mutants[it.mutant].ID, it.line, st.path)
		}
		lv := &v.Lines[it.line-1]
		mv := mutantOf(in.Mutants[it.mutant], anchor(it.mutant, seen[it.mutant]))
		seen[it.mutant]++
		mv.Hunks = it.hunks
		mv.Others = elsewhere(places[it.mutant], st.path)
		lv.Mutants = append(lv.Mutants, mv)
		lv.Verdicts = addVerdict(lv.Verdicts, in.Mutants[it.mutant].Verdict)
	}
	for n := range v.Lines {
		lv := &v.Lines[n]
		if len(lv.Verdicts) == 0 {
			continue
		}
		sort.SliceStable(lv.Mutants, func(a, b int) bool {
			return severity(mutate.Verdict(lv.Mutants[a].Verdict)) < severity(mutate.Verdict(lv.Mutants[b].Verdict))
		})
		cls := "mutated v-" + lv.Verdicts[0].Verdict
		if lv.Class != "" {
			cls += " " + lv.Class
		}
		lv.Class = cls
	}
	for _, p := range st.unplaced {
		mv := mutantOf(in.Mutants[p.mutant], anchor(p.mutant, seen[p.mutant]))
		seen[p.mutant]++
		mv.Reason = st.reasons[p.mutant]
		mv.Others = elsewhere(places[p.mutant], st.path)
		v.Unplaced = append(v.Unplaced, mv)
	}
	var buf bytes.Buffer
	if err := pages.ExecuteTemplate(&buf, "file.tmpl", v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func addVerdict(vs []verdictView, v mutate.Verdict) []verdictView {
	for _, w := range vs {
		if w.Verdict == string(v) {
			return vs
		}
	}
	vs = append(vs, verdict(v))
	sort.SliceStable(vs, func(a, b int) bool {
		return severity(mutate.Verdict(vs[a].Verdict)) < severity(mutate.Verdict(vs[b].Verdict))
	})
	return vs
}

func mutantOf(m mutate.Result, anchor string) mutantView {
	v := mutantView{
		Ran:         m.Verdict != mutate.NotRun,
		verdictView: verdict(m.Verdict), Anchor: anchor, ID: m.ID, Title: m.Title,
		Message: m.Message, KilledBy: m.KilledBy, Failed: m.Failed, Failures: failures(m.Failures), Errors: m.Errors, Duration: elapsedText(m.DurationMS),
	}
	if m.FirstError != nil {
		v.Error = m.FirstError.Line()
	}
	return v
}

func elsewhere(places []placeView, file string) []placeView {
	var out []placeView
	for _, p := range places {
		if p.File != file {
			out = append(out, p)
		}
	}
	return out
}

func shown(s string) string {
	var b strings.Builder
	for _, r := range s {
		if model.HiddenRune(r) && r != '\t' && r != '\r' {
			fmt.Fprintf(&b, "\\u%04x", r)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func verdict(v mutate.Verdict) verdictView {
	return verdictView{Verdict: string(v), Label: Label(v)}
}

func (st *fileState) counts(ms []mutate.Result, columns []mutate.Verdict) []int {
	out := make([]int, len(columns))
	for i := range st.mutants {
		out[slices.Index(columns, ms[i].Verdict)]++
	}
	return out
}

func verdictViews(vs []mutate.Verdict) []verdictView {
	out := make([]verdictView, len(vs))
	for i, v := range vs {
		out[i] = verdict(v)
	}
	return out
}

func anchor(mutant, n int) string {
	if n == 0 {
		return fmt.Sprintf("m%d", mutant+1)
	}
	return fmt.Sprintf("m%d-%d", mutant+1, n+1)
}

func score(c map[mutate.Verdict]int) string {
	caught := c[mutate.Killed] + c[mutate.KilledElsewhere]
	all := caught + c[mutate.Survived]
	if all == 0 {
		return "none (no mutant was killed or survived)"
	}
	return fmt.Sprintf("%.1f%% (%d of %d)", float64(caught)*100/float64(all), caught, all)
}

func elapsedText(ms int64) string {
	return duration.Format((time.Duration(ms) * time.Millisecond).Round(100 * time.Millisecond))
}

func groupEdits(edits []model.Edit) (map[string][]int, []string) {
	by := map[string][]int{}
	var order []string
	for i, e := range edits {
		if _, ok := by[e.File]; !ok {
			order = append(order, e.File)
		}
		by[e.File] = append(by[e.File], i)
	}
	return by, order
}

func appliedHash(m mutate.Result, file string) (bool, string) {
	for _, h := range m.Files {
		if h.File == file {
			return true, h.Before
		}
	}
	return false, ""
}

func hashOf(text string) string {
	h := sha256.Sum256([]byte(text))
	return hex.EncodeToString(h[:])
}

func Files(ms []mutate.Result) []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range ms {
		for _, e := range m.Edits {
			if !seen[e.File] {
				seen[e.File] = true
				out = append(out, e.File)
			}
		}
	}
	sort.Strings(out)
	return out
}

func CleanPath(f string) bool {
	return f != "" && !strings.HasPrefix(f, "/") && path.Clean(f) == f && f != "." && f != ".." && !strings.HasPrefix(f, "../") && !strings.Contains(f, "\\") && !strings.ContainsRune(f, 0)
}
