package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"proctor/internal/lifecycle"
	"proctor/internal/runner"
)

const (
	timingsName     = "timings.json"
	maxTimingsBytes = 64 << 20
)

type timing struct {
	Spec       string  `json:"specification"`
	Table      string  `json:"table,omitempty"`
	ID         string  `json:"id"`
	DurationMS float64 `json:"duration_ms"`
}

type timingsDoc struct {
	Scenarios []timing `json:"scenarios"`
}

type timings struct {
	byFile map[string]float64
	byID   map[string]float64
	from   string
	note   string
}

func (t timing) key() string { return t.Spec + "\x00" + t.Table + "\x00" + t.ID }

func ranTimings(scs []runner.ScenarioResult) []timing {
	var out []timing
	for _, sc := range scs {
		if sc.Result != runner.NotRun {
			out = append(out, timing{Spec: sc.Spec, Table: sc.Table, ID: sc.ID, DurationMS: sc.DurationMS})
		}
	}
	return out
}

const (
	timingsNone = "none"
	stepWeights = "each scenario's steps, a table's rows sharing one row's"
)

func loadTimings(path, base string) (timings, error) {
	if path == timingsNone {
		return timings{note: stepWeights + ", as --timings none asks"}, nil
	}
	if path != "" {
		prev, err := readReport(path)
		if err != nil {
			return timings{}, fmt.Errorf("--timings: %v", err)
		}
		list := ranTimings(prev.Scenarios)
		timed := false
		for _, t := range list {
			timed = timed || t.DurationMS > 0
		}
		if len(list) > 0 && !timed {
			return timings{}, fmt.Errorf("--timings: %s records no scenario durations (duration_ms); write it again with this version of Proctor", path)
		}
		return makeTimings(list, "--timings "+path), nil
	}
	cache := filepath.Join(base, timingsName)
	doc, err := readTimingsFile(cache)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return timings{}, nil
	case err != nil:
		return timings{note: fmt.Sprintf("%s, as the durations of earlier runs in %s can't be read (%v); this run writes them again", stepWeights, cache, err)}, nil
	}
	return makeTimings(doc.Scenarios, "the earlier runs of this checkout ("+cache+")"), nil
}

func readTimingsFile(path string) (timingsDoc, error) {
	var doc timingsDoc
	f, err := os.OpenFile(path, os.O_RDONLY|noFollow, 0)
	if err != nil {
		return doc, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxTimingsBytes+1))
	if err != nil {
		return doc, err
	}
	if len(data) > maxTimingsBytes {
		return doc, fmt.Errorf("it is larger than %d bytes", maxTimingsBytes)
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return doc, err
	}
	return doc, nil
}

func makeTimings(list []timing, from string) timings {
	t := timings{byFile: map[string]float64{}, byID: map[string]float64{}, from: from}
	files := map[string]map[string]bool{}
	for _, sc := range list {
		id := sc.Table + "\x00" + sc.ID
		k := sc.key()
		t.byFile[k] = max(t.byFile[k], sc.DurationMS/1000+0.01)
		if files[id] == nil {
			files[id] = map[string]bool{}
		}
		files[id][sc.Spec] = true
		t.byID[id] = max(t.byID[id], t.byFile[k])
	}
	for id, in := range files {
		if len(in) > 1 {
			delete(t.byID, id)
		}
	}
	return t
}

func (t timings) of(file, table, id string) (float64, bool) {
	if v, ok := t.byFile[file+"\x00"+table+"\x00"+id]; ok {
		return v, true
	}
	v, ok := t.byID[table+"\x00"+id]
	return v, ok
}

func saveTimings(ctx context.Context, base string, ran []timing, present map[string]bool) error {
	release, err := lifecycle.Lock(ctx, filepath.Join(base, "timings.lock"))
	if err != nil {
		return err
	}
	defer release()
	path := filepath.Join(base, timingsName)
	old, _ := readTimingsFile(path)
	at := map[string]int{}
	var doc timingsDoc
	add := func(t timing, replace bool) {
		if !present[t.Spec] {
			return
		}
		i, seen := at[t.key()]
		switch {
		case !seen:
			at[t.key()] = len(doc.Scenarios)
			doc.Scenarios = append(doc.Scenarios, t)
		case replace:
			doc.Scenarios[i].DurationMS = max(doc.Scenarios[i].DurationMS, t.DurationMS)
		}
	}
	fresh := map[string]bool{}
	for _, t := range ran {
		fresh[t.key()] = true
	}
	for _, t := range ran {
		add(t, true)
	}
	for _, t := range old.Scenarios {
		if !fresh[t.key()] {
			add(t, false)
		}
	}
	data, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(base, "timings-*.json")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}
