package main

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	quietCores = 0.5
	named      = 3
)

type others struct {
	measured []*copied
	began    time.Time
	busy     time.Duration
	last     map[int]process
	used     map[string]time.Duration
	err      error
}

func watchOthers(measured []*copied) *others {
	o := &others{measured: measured, began: time.Now(), used: map[string]time.Duration{}}
	o.last = o.now()
	return o
}

func (o *others) now() map[int]process {
	seen := map[int]process{}
	all, err := processes()
	if err != nil {
		o.err = err
	}
	own := map[int]bool{os.Getpid(): true}
	for _, c := range o.measured {
		pids, err := c.stayingUp()
		if err != nil {
			o.err = err
		}
		for _, pid := range pids {
			own[pid] = true
		}
	}
	for _, p := range all {
		if !own[p.pid] && p.parent != os.Getpid() {
			seen[p.pid] = p
		}
	}
	return seen
}

func (o *others) look() {
	now := o.now()
	for pid, p := range now {
		used := p.processor
		if before, ok := o.last[pid]; ok && before.command == p.command {
			used -= before.processor
		}
		if used > 0 {
			o.busy += used
			program, _, _ := strings.Cut(p.command, " ")
			o.used[filepath.Base(program)] += used
		}
	}
	o.last = now
}

func (o *others) report() string {
	if o.err != nil {
		return fmt.Sprintf("WARNING: whether this machine was quiet isn't known, so a difference in time may be that of other programs: %v", o.err)
	}
	took := time.Since(o.began)
	cores := o.busy.Seconds() / took.Seconds()
	names := make([]string, 0, len(o.used))
	for name := range o.used {
		names = append(names, name)
	}
	slices.SortFunc(names, func(a, b string) int { return cmp.Or(cmp.Compare(o.used[b], o.used[a]), cmp.Compare(a, b)) })
	var most []string
	for _, name := range names[:min(named, len(names))] {
		most = append(most, fmt.Sprintf("%s %.2f", name, o.used[name].Seconds()/took.Seconds()))
	}
	text := fmt.Sprintf("other programs kept %.2f cores busy meanwhile (%s)", cores, strings.Join(most, ", "))
	if cores > quietCores {
		return "WARNING: this machine wasn't quiet: " + text + "; a difference in time may be theirs, so repeat it on a quiet machine"
	}
	return "This machine was quiet: " + text
}

func load(ctx context.Context) string {
	text, err := output(ctx, ".", "uptime")
	if err != nil {
		return err.Error()
	}
	return text[max(0, strings.LastIndex(text, "load")):]
}
