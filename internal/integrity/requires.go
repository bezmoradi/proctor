package integrity

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/scanner"
	"go/token"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/bezmoradi/proctor/protocol/clipolicy"
	"github.com/bezmoradi/proctor/protocol/refs"
	"proctor/internal/expr"
	"proctor/internal/model"
	"proctor/internal/parallel"
)

type Build struct {
	Version  string
	Features map[string]string
	Repo     string
}

var Running Build

const requiresRule = "INT-22"

type Series struct {
	Major, Minor int
}

func (s Series) String() string { return strconv.Itoa(s.Major) + "." + strconv.Itoa(s.Minor) }

func (s Series) Next() Series { return Series{s.Major, s.Minor + 1} }

func (s Series) first() Release { return Release{s.Major, s.Minor, 0} }

func (s Series) Before(o Series) bool {
	return s.Major < o.Major || s.Major == o.Major && s.Minor < o.Minor
}

type Release struct {
	Major, Minor, Patch int
}

func (v Release) String() string { return v.Series().String() + "." + strconv.Itoa(v.Patch) }

func (v Release) Series() Series { return Series{v.Major, v.Minor} }

func (v Release) Before(o Release) bool {
	return v.Series().Before(o.Series()) || v.Series() == o.Series() && v.Patch < o.Patch
}

func (v Release) Requires() string {
	if v.Patch == 0 {
		return v.Series().String()
	}
	return v.String()
}

var (
	seriesForm   = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)
	releaseForm  = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)
	versionForm  = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})(?:-(.+))?$`)
	describeTail = regexp.MustCompile(`(?:^|-)(?:[0-9]+-g[0-9a-f]+|dirty)(?:-|$)`)
)

func parseRelease(s string) (Release, bool) {
	m := releaseForm.FindStringSubmatch(s)
	if m == nil {
		m = seriesForm.FindStringSubmatch(s)
	}
	if m == nil {
		return Release{}, false
	}
	var v [3]int
	for i, part := range m[1:] {
		v[i], _ = strconv.Atoi(part)
	}
	return Release{v[0], v[1], v[2]}, true
}

type BuildSeries struct {
	From        Series
	At          Release
	Known       bool
	Development bool
}

func SeriesOf(version string) BuildSeries {
	m := versionForm.FindStringSubmatch(version)
	if m == nil || m[1] == "0" && m[2] == "0" && m[3] == "0" {
		return BuildSeries{}
	}
	at, _ := parseRelease(m[1] + "." + m[2] + "." + m[3])
	return BuildSeries{From: at.Series(), At: at, Known: true, Development: m[4] != "" && describeTail.MatchString(m[4])}
}

func BuiltAfterItsRelease(version string) bool {
	m := versionForm.FindStringSubmatch(strings.TrimPrefix(version, "v"))
	if m == nil {
		return false
	}
	at := describeTail.FindStringIndex(m[4])
	return at != nil && at[0] == 0
}

func (b BuildSeries) Ceiling(s Series) (Release, bool) {
	switch {
	case !b.Known:
	case s == b.From && b.Development:
		return Release{b.At.Major, b.At.Minor, b.At.Patch + 1}, true
	case s == b.From:
		return b.At, true
	case b.Development && s == b.From.Next():
		return s.first(), true
	}
	return Release{}, false
}

func (b BuildSeries) Writes() string {
	if b.Known {
		return b.From.String()
	}
	return ""
}

func RunningSeries() BuildSeries { return SeriesOf(Running.Version) }

func releasesPage() string { return "https://github.com/" + Running.Repo + "/releases" }

func ReleaseNotes(s Series) string { return releasesPage() + "/tag/v" + s.String() + ".0" }

func InstallCommand(v Release) string {
	return "curl -fsSL " + releasesPage() + "/download/v" + v.String() + "/install.sh | sh"
}

const maxNotesLinks = 3

func BreakingNotes(after, upTo Series) string {
	if after.Major == upTo.Major && upTo.Minor-after.Minor <= maxNotesLinks {
		var links []string
		for m := after.Minor + 1; m <= upTo.Minor; m++ {
			links = append(links, ReleaseNotes(Series{upTo.Major, m}))
		}
		return strings.Join(links, ", ")
	}
	return fmt.Sprintf("the notes of each release from %s to %s on %s", after.Next(), upTo, releasesPage())
}

func describeRunning(b BuildSeries) string {
	switch {
	case !b.Known:
		return Running.Version + ", built from a clone without Proctor's release tags, so it doesn't know its series and reads none"
	case b.Development:
		patch, _ := b.Ceiling(b.From)
		return fmt.Sprintf("%s, a development build after %s, which counts as %s or %s, the next release of either series", Running.Version, b.At, patch, b.From.Next().first())
	}
	return fmt.Sprintf("%s, of series %s", Running.Version, b.From)
}

func describeWant(given string, want Release) string {
	if seriesForm.MatchString(given) {
		return given
	}
	return fmt.Sprintf("%s or a later %s release", given, want.Series())
}

func seriesRefusal(given string, want Release, b BuildSeries) string {
	head := fmt.Sprintf("written for Proctor %s (requires.proctor), and this Proctor is %s. ", describeWant(given, want), describeRunning(b))
	install := fmt.Sprintf("Install %s with %s (or a later %s patch from %s)", want.Requires(), InstallCommand(want), want.Series(), releasesPage())
	switch {
	case !b.Known:
		return head + install + ", or build this one again from a clone that has the tags (git fetch --tags)"
	case want.Series() == b.From || b.Development && want.Series() == b.From.Next():
		return head + install
	case want.Series().Before(b.From):
		return head + install + fmt.Sprintf(", or make the edits listed under Breaking changes in %s and set requires.proctor to %q", BreakingNotes(want.Series(), b.From), b.From.String())
	}
	return head + install + fmt.Sprintf("; what changed is listed under Breaking changes in %s", BreakingNotes(b.From, want.Series()))
}

func DeclaredSeries(config []byte) (Series, bool) {
	var head struct {
		Requires *model.Requirements `yaml:"requires"`
	}
	if yaml.Unmarshal(config, &head) != nil || head.Requires == nil {
		return Series{}, false
	}
	v, ok := parseRelease(head.Requires.Proctor)
	return v.Series(), ok
}

func RequiresFindings(configPath string, data []byte) []Finding {
	r := &Report{}
	r.checkRunningBuild(configPath, data)
	return r.Findings
}

func RequiresUnreadable(configPath, why string) Finding {
	return Finding{Kind: Invalid, Rule: requiresRule, Path: configPath, Message: fmt.Sprintf("can't be checked for the Proctor release it is written for: %s; correct it, then run proctor validate", why)}
}

func (r *Report) checkRunningBuild(configPath string, data []byte) bool {
	var head struct {
		Requires *model.Requirements `yaml:"requires"`
	}
	if yaml.Unmarshal(data, &head) != nil || head.Requires == nil {
		return true
	}
	given := head.Requires.Proctor
	b := RunningSeries()
	if given == "" {
		r.add(Invalid, requiresRule, configPath, "requires names no proctor; give requires.proctor the release series the specifications are written for%s, or remove requires", seriesExample(b))
		return true
	}
	want, valid := parseRelease(given)
	if !valid {
		r.add(Invalid, requiresRule, configPath, "requires.proctor %q must name a release series, its major and minor version%s, or the lowest release of one that may run the specifications, its major, minor and patch version; a series covers its patch releases", given, seriesExample(b))
		return false
	}
	if ceiling, reads := b.Ceiling(want.Series()); !reads || ceiling.Before(want) {
		r.add(Invalid, requiresRule, configPath, "%s", seriesRefusal(given, want, b))
		r.OtherSeries = true
		return false
	}
	r.minimum = &want
	return true
}

func seriesExample(b BuildSeries) string {
	if s := b.Writes(); s != "" {
		return fmt.Sprintf(", such as %q", s)
	}
	return ""
}

func featureRelease(f string) (v Release, unreleased, known bool) {
	v, known = parseRelease(Running.Features[f])
	if !known {
		return Release{}, false, false
	}
	b := RunningSeries()
	switch {
	case !b.Known || !b.At.Before(v):
		return v, false, true
	case b.Development:
		return v, true, true
	}
	return b.At, false, true
}

type ReleaseNeed struct {
	Lowest     Release
	Feature    string
	Where      string
	Unreleased []string
}

func (r *Report) Need() (ReleaseNeed, bool) {
	var n ReleaseNeed
	for _, f := range slices.Sorted(maps.Keys(r.featuresUsed)) {
		v, unreleased, ok := featureRelease(f)
		if !ok {
			continue
		}
		if unreleased {
			n.Unreleased = append(n.Unreleased, f)
		}
		if n.Feature == "" || n.Lowest.Before(v) {
			n.Lowest, n.Feature, n.Where = v, f, r.featuresUsed[f]
		}
	}
	return n, n.Feature != ""
}

func (n ReleaseNeed) Suggest(target Series) Release {
	switch {
	case len(n.Unreleased) > 0:
		return n.unreleasedTarget()
	case n.Lowest.Before(target.first()):
		return target.first()
	}
	return n.Lowest
}

func (n ReleaseNeed) unreleasedTarget() Release {
	b := RunningSeries()
	if ceiling, ok := b.Ceiling(b.From); ok && n.Lowest.Series() == b.From && !ceiling.Before(n.Lowest) {
		return n.Lowest
	}
	return b.From.Next().first()
}

func (n ReleaseNeed) WithinSeries() bool {
	return len(n.Unreleased) > 0 && n.unreleasedTarget() == n.Lowest
}

func (r *Report) MissingRequires() (string, bool) {
	if r.Config == nil || r.Config.Requires != nil {
		return "", false
	}
	b := RunningSeries()
	if !b.Known {
		return "", true
	}
	n, _ := r.Need()
	return n.Suggest(b.From).Requires(), true
}

var capitalMutantID = regexp.MustCompile(`^[A-Z][A-Z0-9]*-[0-9]+$`)

func (r *Report) checkUsedFeatures(c *model.Config) {
	if c == nil {
		return
	}
	used := usedFeatures(c, r.ConfigPath, r.Specs, r.Manifest, r.Proofs)
	for _, f := range slices.Sorted(maps.Keys(r.fileUses)) {
		if _, ok := used[f]; !ok {
			used[f] = r.fileUses[f]
		}
	}
	if d := r.Dimensions; d != nil {
		for _, name := range slices.Sorted(maps.Keys(d.Sets)) {
			if _, ok := used["tables.covers_modes"]; !ok && d.Sets[name].Mode != "" {
				used["tables.covers_modes"] = fmt.Sprintf("%s set %s", r.DimensionsPath, name)
			}
		}
	}
	r.discoveryFeatures(used)
	for _, mu := range r.Mutants {
		if _, ok := used["mutants.id_form"]; !ok && model.ID.MatchString(mu.ID) && !capitalMutantID.MatchString(mu.ID) {
			used["mutants.id_form"] = fmt.Sprintf("%s mutant %s", r.MutantsPath, mu.ID)
		}
		if _, ok := used["mutants.harmless"]; !ok && mu.Harmless {
			used["mutants.harmless"] = fmt.Sprintf("%s mutant %s", r.MutantsPath, mu.ID)
		}
		if _, ok := used["mutants.killed_by_step"]; !ok && slices.ContainsFunc(mu.KilledBy, func(k model.Killer) bool { return k.Step != "" }) {
			used["mutants.killed_by_step"] = fmt.Sprintf("%s mutant %s", r.MutantsPath, mu.ID)
		}
		for _, e := range mu.Edits {
			if _, ok := used["mutants.protected_paths"]; !ok && checkRelPath(e.File) == nil && Protected(e.File, r.ProtectedRoot, c.ProtectedPaths) && !Protected(e.File, r.ProtectedRoot, nil) {
				used["mutants.protected_paths"] = fmt.Sprintf("%s mutant %s's edit of %s", r.MutantsPath, mu.ID, e.File)
			}
		}
	}
	r.judgeUsed(used)
}

func (r *Report) judgeUsed(used map[string]string) {
	if r.featuresUsed == nil {
		r.featuresUsed = map[string]string{}
	}
	raised := false
	for _, f := range slices.Sorted(maps.Keys(used)) {
		if _, seen := r.featuresUsed[f]; seen {
			continue
		}
		r.featuresUsed[f] = used[f]
		v, unreleased, ok := featureRelease(f)
		if r.minimum == nil || !ok || !r.minimum.Before(v) {
			continue
		}
		raised = true
		where := strings.TrimPrefix(used[f], r.ConfigPath+" ")
		given := r.Config.Requires.Proctor
		if unreleased {
			r.add(Invalid, requiresRule, r.ConfigPath, "%s uses %s, which isn't in a release yet, but requires.proctor %q lets a release without it run these specifications; raise requires.proctor, so such a release is refused before it misreads them", where, f, given)
		} else {
			r.add(Invalid, requiresRule, r.ConfigPath, "%s uses %s, which came in %s, but requires.proctor %q lets an earlier release run these specifications; raise requires.proctor, so such a release is refused before it misreads them", where, f, v, given)
		}
	}
	if r.minimum != nil && (raised || r.RequiresProctor != "") {
		n, _ := r.Need()
		r.RequiresProctor = n.Suggest(r.minimum.Series()).Requires()
	}
}

type featureUses struct {
	c        *model.Config
	used     map[string]string
	commands map[string]map[string]clipolicy.Command
}

func newFeatureUses(c *model.Config) *featureUses {
	return &featureUses{c: c, used: map[string]string{}, commands: map[string]map[string]clipolicy.Command{}}
}

func (u *featureUses) note(feature, where string) {
	if _, ok := u.used[feature]; !ok {
		u.used[feature] = where
	}
}

var (
	httpWithFeatures = map[string]string{
		"body_base64":   "http.body_base64",
		"body_file":     "http.body_file",
		"body_fill":     "http.body_fill",
		"trace":         "http.trace",
		"timing":        "http.timing",
		"replay_cookie": "http.replay_cookie",
		"header_lines":  "http.header_lines",
		"chunked":       "http.chunked",
	}
	factFieldFeatures = map[string]map[string]string{
		"http": {
			"set_cookies":    "http.set_cookies",
			"body_truncated": "http.body_truncated",
			"trace_id":       "http.trace",
			"duration_ms":    "http.timing",
		},
		"cli": {
			"overflow":          "cli.overflow",
			"overflow_reason":   "cli.overflow",
			"killed":            "cli.grace",
			"spans":             "cli.screen_spans",
			"stdout_jsonl":      "cli.stdout_jsonl",
			"stdout_jsonl_tail": "cli.stdout_jsonl",
			"cpu_user_ms":       "cli.resource_usage",
			"cpu_system_ms":     "cli.resource_usage",
			"max_rss_kib":       "cli.resource_usage",
			"delay_ms":          "cli.signal_when_output",
		},
		"fs": {
			"jsonl":      "fs.jsonl",
			"jsonl_tail": "fs.jsonl",
		},
		"browser": {
			"wait_for_met": "browser.wait_for_met",
		},
		"mcp": {
			"headers": "mcp.headers",
		},
		"desktop": {
			"overflow":        "desktop.text_cuts",
			"overflow_reason": "desktop.text_cuts",
		},
		"sqs": {
			"overflow":        "sqs.peek_overflow",
			"overflow_reason": "sqs.peek_overflow",
		},
	}
	opFactFieldFeatures = map[string]map[string]string{
		"cli.screen": {
			"overflow":        "cli.screen_overflow",
			"overflow_reason": "cli.screen_overflow",
		},
	}
	cutMarkFeatures = map[string]string{"text_truncated": "fake.text_cut_marks", "html_truncated": "fake.text_cut_marks", "json_truncated": "fake.json_cut_mark"}
	opFeatures      = map[string]string{
		"cli.output":      "cli.processes",
		"cli.messages":    "cli.rpc",
		"cli.resize":      "cli.terminal",
		"cli.rpc":         "cli.rpc",
		"cli.screen":      "cli.terminal",
		"cli.signal":      "cli.processes",
		"cli.start":       "cli.processes",
		"cli.stdin":       "cli.processes",
		"compose.output":  "compose.processes",
		"compose.signal":  "compose.processes",
		"compose.start":   "compose.processes",
		"dynamodb.delete": "dynamodb.delete",
		"dynamodb.update": "dynamodb.update",
		"http.burst":      "http.burst",
		"http.open":       "http.stream",
		"http.frames":     "http.stream",

		"kafka.group_offsets": "kafka.group_offsets",

		"rabbitmq.queue":  "rabbitmq.queue",
		"redis.messages":  "redis.pubsub",
		"redis.subscribe": "redis.pubsub",
		"fake.received":   "fake.received",
	}
	browserOpFeatures = map[string]string{
		"authenticator": "browser.authenticator",
		"clock":         "browser.clock",
		"credentials":   "browser.authenticator",
		"hover":         "browser.hover",
		"navigate":      "browser.navigate",
		"storage":       "browser.storage",
	}
	policyFeatures = map[string]map[string]string{
		"http":     {"reads": "http.reads", "shows": "http.shows", "destructive": "http.destructive", "sim_target": "http.sim_target"},
		"browser":  {"origins": "browser.origins", "sim_target": "browser.sim_target"},
		"grpc":     {"health": "grpc.health", "sim_target": "grpc.sim_target"},
		"kafka":    {"read_groups": "kafka.group_offsets", "ready_groups": "kafka.ready_groups"},
		"lambda":   {"sim_target": "lambda.sim_target"},
		"mcp":      {"sim_target": "mcp.sim_target"},
		"rabbitmq": {"observe_queues": "rabbitmq.queue"},
		"redis":    {"channels": "redis.pubsub"},
		"sqs":      {"peek_hold": "sqs.peek_hold"},
		"ws":       {"sim_target": "ws.sim_target"},
	}
)

var fillMessageDrivers = map[string]bool{"grpc": true, "kafka": true, "lambda": true, "rabbitmq": true, "sqs": true}

func usedFeatures(c *model.Config, cfg string, specs []SpecFile, man *model.Manifest, proofs []model.Proof) map[string]string {
	u := newFeatureUses(c)
	u.config(cfg)
	if man != nil {
		if len(man.Proofs) > 0 {
			u.note("proofs", "the manifest")
		}
		for _, e := range man.Specifications {
			if e.Group != "" {
				u.note("manifest.groups", "the manifest's "+e.ID)
			}
			if e.Place != "" {
				u.note("manifest.place", "the manifest's "+e.ID)
			}
			if e.Split != "" {
				u.note("manifest.split", "the manifest's "+e.ID)
			}
		}
	}
	for _, p := range proofs {
		if p.Refuses != nil {
			u.note("proofs.refuses", p.File+" "+p.ID)
		}
		if p.Mutants != nil {
			u.note("proofs.mutants", p.File+" "+p.ID)
		}
		if slices.ContainsFunc(p.Rules(), divides) {
			u.note("proofs.division", p.File+" "+p.ID)
		}
		if slices.ContainsFunc(p.Ensures, forbidsOverflow) {
			u.note("proofs.no_overflow", p.File+" "+p.ID)
		}
	}
	for i := range c.Invariants {
		st := &c.Invariants[i]
		u.step(st, fmt.Sprintf("%s invariant %s", cfg, st.ID), false)
	}
	for i := range c.Fixtures.List() {
		st := &c.Fixtures.Steps[i]
		u.step(st, fmt.Sprintf("%s fixture %s", cfg, st.ID), false)
	}
	files := make([]*featureUses, len(specs))
	parallel.Each(len(specs), func(i int) {
		files[i] = newFeatureUses(c)
		files[i].spec(specs[i])
	})
	for _, f := range files {
		for feature, where := range f.used {
			u.note(feature, where)
		}
	}
	return u.used
}

func forbidsOverflow(rule string) bool {
	return hasToken(rule, func(t token.Token, text string) bool { return t == token.IDENT && text == "noOverflow" })
}

func divides(rule string) bool {
	return hasToken(rule, func(t token.Token, _ string) bool { return t == token.QUO || t == token.REM })
}

func hasToken(rule string, wanted func(token.Token, string) bool) bool {
	var s scanner.Scanner
	s.Init(token.NewFileSet().AddFile("", -1, len(rule)), []byte(rule), nil, 0)
	for {
		_, t, text := s.Scan()
		if wanted(t, text) {
			return true
		}
		if t == token.EOF {
			return false
		}
	}
}

func (u *featureUses) spec(sf SpecFile) {
	for _, t := range sf.Spec.Tables {
		where := fmt.Sprintf("%s table %s", sf.Path, t.ID)
		if t.Covers.Kind != 0 {
			u.note("tables.covers", where)
		}
		if t.Steps != nil {
			u.note("tables.steps", where)
		}
		if t.Teardown != nil {
			u.note("tables.teardown", where)
		}
		for j := range t.Cleanup {
			if model.HoldsRowRefIn(&t.Cleanup[j]) {
				u.note("tables.cleanup_row", where)
				break
			}
		}
		if t.Eventually != nil || t.Consistently != nil || t.Never != nil {
			u.note("table.time", where)
		}
	}
	for i := range sf.Spec.Scenarios {
		sc := &sf.Spec.Scenarios[i]
		where := fmt.Sprintf("%s %s", sf.Path, scenarioWhere(sc))
		if len(sc.Cleanup) > 0 {
			u.note("cleanup", where)
		}
		if sc.OSListed() {
			u.note("spec.os", where)
		}
		if sc.Transcript.Kind == yaml.ScalarNode && sc.Transcript.Value == "true" {
			u.note("transcripts", where)
		}
		if sc.ApprovedLog.Kind == yaml.ScalarNode && sc.ApprovedLog.Value == "true" {
			u.note("approved_logs", where)
		}
		for _, e := range sc.ExpectLogs {
			if e.Message.Fields != nil {
				u.note("app_logs.message_object", where+" expect_logs")
				break
			}
		}
		for _, e := range sc.ExpectLogs {
			if names, _ := references(e.Message.Value()); len(names) > 0 {
				u.note("app_logs.message_references", where+" expect_logs")
				break
			}
		}
		for _, e := range sc.ExpectLogs {
			if u.c.AppLogs != nil && !slices.Contains(u.c.AppLogs.EffectiveLevels(), strings.ToUpper(e.Level)) {
				u.note("app_logs.expect_any_level", where+" expect_logs")
				break
			}
		}
		for _, e := range sc.ExpectLogs {
			if heldBy(e.Message.Value()).any(isOrHoldsUUID) {
				u.note("references.uuid", where+" expect_logs")
				break
			}
		}
		for k, part := range [][]model.Step{sc.Setup, sc.Steps, sc.Cleanup, sc.Teardown} {
			for j := range part {
				u.step(&part[j], stepIn(where, part[j].ID, k == 1 && rowStep(sc)), k >= 2)
			}
		}
	}
}

func (u *featureUses) config(cfg string) {
	c := u.c
	u.hours(cfg, c.Durations()...)
	if c.Requires != nil && releaseForm.MatchString(c.Requires.Proctor) {
		u.note("requires.minimum", cfg+" requires.proctor")
	}
	if e := c.Environment; e != nil {
		u.note("environment", cfg+" environment")
		if e.Prepare != "" {
			u.note("environment.prepare", cfg+" environment.prepare")
		}
		if e.Instances != nil {
			u.note("run.instances", cfg+" environment.instances")
		}
	}
	drivers, invariants := heldBy(c.Drivers), heldBy(c.Invariants)
	if drivers.any(isInstanceValue) || invariants.any(isInstanceValue) {
		u.note("instance.values", cfg)
	}
	if drivers.any(isInstanceDir) || invariants.any(isInstanceDir) {
		u.note("instance.dir", cfg)
	}
	if c.Fixtures != nil {
		u.note("fixtures", cfg+" fixtures")
	}
	if c.Fixtures.Refreshes() {
		u.note("fixtures.refresh", cfg+" fixtures.refresh")
	}
	if drivers.escape {
		u.note("references.escape", cfg)
	}
	if a := c.AppLogs; a != nil {
		u.note("app_logs", cfg+" app_logs")
		if a.Format == "logfmt" {
			u.note("app_logs.logfmt", cfg+" app_logs.format")
		}
		if a.FlushWait != "" {
			u.note("app_logs.flush_wait", cfg+" app_logs.flush_wait")
		}
		if a.Approved != nil {
			u.note("approved_logs", cfg+" app_logs.approved")
		}
	}
	if c.Transcripts != nil {
		u.note("transcripts", cfg+" transcripts")
	}
	if c.Dimensions != "" {
		u.note("tables.covers", cfg+" dimensions")
	}
	if c.Redaction != nil && len(c.Redaction.Headers) > 0 {
		u.note("redaction.headers", cfg+" redaction.headers")
		u.note("redaction.everywhere", cfg+" redaction.headers")
	}
	if c.Redaction != nil && len(c.Redaction.JSONPaths) > 0 {
		u.note("redaction.everywhere", cfg+" redaction.json_paths")
		for _, jp := range c.Redaction.JSONPaths {
			if p, err := expr.ParsePattern(jp); err == nil && p.Wildcard() {
				u.note("redaction.wildcard", cfg+" redaction.json_paths "+jp)
				break
			}
		}
	}
	if c.Mutation != nil {
		u.note("mutate", cfg+" mutation")
		u.note("mutate.environment", cfg+" mutation")
	}
	if len(c.Relations) > 0 {
		u.note("relations", cfg+" relations")
	}
	if c.IdentityCheck != nil {
		u.note("auth04.identity_check", cfg+" identity_check")
	}
	for _, name := range slices.Sorted(maps.Keys(c.Identities)) {
		if c.Identities[name].Minted {
			u.note("identities.minted", cfg+" identity "+name)
		}
	}
	if len(c.Invariants) > 0 {
		u.note("invariants", cfg+" invariants")
	}
	for _, name := range slices.Sorted(maps.Keys(c.Drivers)) {
		d := c.Drivers[name]
		where := fmt.Sprintf("%s driver %s", cfg, name)
		switch d.Official {
		case "browser", "cassandra", "cli", "compose", "desktop", "docker", "fs", "fake", "grpc", "kafka", "lambda", "mcp", "mongodb", "mysql", "otel", "rabbitmq", "redis", "sqlite", "totp":
			u.note(d.Official, where)
		}
		switch mode := model.FakeMode(c, name); {
		case model.FileFake(mode):
			u.note("fake.file", where+" mode "+mode)
			if mode == model.FakeSpy {
				u.note("spy.jsonl", where+" mode spy")
			}
		case mode != "":
			u.note("sim.modes", where+" mode "+mode)
			if mode == model.FakeMCP {
				u.note("fake.mcp", where+" mode mcp")
			}
		}
		if d.Command != nil {
			u.note("drivers.command", where+" command")
		}
		if d.Image != "" {
			u.note("drivers.image", where+" image")
		}
		for _, op := range slices.Sorted(maps.Keys(d.Operations)) {
			if d.Operations[op] == kindCompute {
				u.note("drivers.compute", fmt.Sprintf("%s operation %s", where, op))
			}
		}
		if d.PolicyFrom != "" {
			u.note("policy_from", where)
		}
		if !d.Repository() {
			u.policy(d.Official, d.Policy, where)
		}
	}
}

func browserSelects(with map[string]any, how func(selector string) bool) bool {
	texts := []any{with["selector"], with["wait_for"]}
	if sels, ok := with["selectors"].(map[string]any); ok {
		texts = slices.AppendSeq(texts, maps.Values(sels))
	}
	return slices.ContainsFunc(texts, func(t any) bool {
		s, ok := t.(string)
		return ok && how(s)
	})
}

func browserRoleOrText(with map[string]any) bool {
	return browserSelects(with, func(s string) bool { return strings.HasPrefix(s, "role=") || strings.HasPrefix(s, "text=") })
}

var browserNth = regexp.MustCompile(`>>\s*nth=-?[0-9]+$`)

func browserPicksOrCounts(with map[string]any) bool {
	return with["counts"] != nil || browserSelects(with, browserNth.MatchString)
}

func (u *featureUses) policy(official string, policy any, where string) {
	p, ok := policy.(map[string]any)
	if !ok {
		return
	}
	for _, key := range slices.Sorted(maps.Keys(policyFeatures[official])) {
		if p[key] != nil {
			u.note(policyFeatures[official][key], where+" policy "+key)
		}
	}
	if official == "http" {
		if reads, ok := p["reads"].([]any); ok {
			for _, e := range reads {
				if m, ok := e.(map[string]any); ok && m["shows"] != nil {
					u.note("http.shows", where+" policy reads")
				}
				if m, ok := e.(map[string]any); ok && m["body"] != nil {
					u.note("http.reads_body", where+" policy reads")
				}
			}
		}
	}
	if official == "postgres" {
		connections, _ := p["connections"].(map[string]any)
		for _, name := range slices.Sorted(maps.Keys(connections)) {
			if conn, ok := connections[name].(map[string]any); ok && conn["timeout"] != nil {
				u.note("postgres.timeout", where+" policy connections."+name+".timeout")
			}
		}
	}
	if official == "compose" {
		jobs, _ := p["jobs"].(map[string]any)
		for _, name := range slices.Sorted(maps.Keys(jobs)) {
			if job, ok := jobs[name].(map[string]any); ok {
				if job["start"] != nil {
					u.note("compose.processes", where+" policy jobs."+name+".start")
				}
				if job["outputs"] != nil {
					u.note("compose.outputs", where+" policy jobs."+name+".outputs")
				}
			}
		}
	}
	if official != "cli" {
		return
	}
	if p[clipolicy.DefaultsKey] != nil {
		u.note("cli.policy_defaults", where+" policy "+clipolicy.DefaultsKey)
	}
	commands, _ := clipolicy.Expand(p)
	for _, name := range slices.Sorted(maps.Keys(commands)) {
		c := commands[name]
		cmd := c.Fields
		at := func(key string) string {
			if place := c.From[key]; place != "" {
				return where + " policy " + place
			}
			return where + " policy " + clipolicy.CommandPlace(name, key)
		}
		if cmd["env"] != nil {
			u.note("cli.env_binding", at("env"))
		}
		if cmd["file_args"] != nil {
			u.note("cli.file_args", at("file_args"))
		}
		if cmd["grace"] != nil {
			u.note("cli.grace", at("grace"))
		}
		if cmd["network"] != nil {
			u.note("cli.network_none", at("network"))
		}
		if cmd["fixed_env"] != nil {
			u.note("cli.fixed_env", at("fixed_env"))
		}
		if cmd["step_env"] != nil {
			u.note("cli.step_env", at("step_env"))
		}
		if cmd["start"] != nil {
			u.note("cli.processes", at("start"))
		}
		if cmd["terminal"] != nil {
			u.note("cli.terminal", at("terminal"))
		}
		if cmd["rpc"] != nil {
			u.note("cli.rpc", where+" policy commands."+name+".rpc")
		}
		if dir, _ := cmd["dir"].(string); strings.HasPrefix(dir, "/") || strings.HasPrefix(dir, "${"+model.InstanceDirRef+"}") {
			u.note("cli.dir_outside_repository", at("dir"))
		}
		if prog, _ := cmd["program"].(string); strings.HasPrefix(prog, "${"+model.InstanceDirRef+"}") {
			u.note("cli.program_instance_dir", at("program"))
		}
	}
}

func (u *featureUses) hours(where string, durations ...string) {
	for _, d := range durations {
		if strings.Contains(d, "h") {
			u.note("durations.hours", where)
			return
		}
	}
}

func (u *featureUses) step(st *model.Step, where string, cleanup bool) {
	u.hours(where, st.Durations()...)
	if st.HasUnlessPassed() {
		u.note("cleanup.unless_passed", where)
	}
	if cleanup && st.Eventually != nil {
		u.note("cleanup.eventually", where)
	}
	if st.Retry != nil {
		u.note("cleanup.retry", where)
	}
	if st.ExpectOneOf != nil {
		u.note("cleanup.expect_one_of", where)
	}
	for _, name := range slices.Sorted(maps.Keys(st.Save)) {
		sv := st.Save[name]
		if sv.Capture != "" {
			u.note("save.capture", where)
		}
		if sv.Secret {
			u.note("save.secret", where)
			u.note("save.secret_on_failure", where)
		}
		if sv.CredentialFor != "" {
			u.note("identities.minted", where)
		}
	}
	if st.Timeout != "" {
		u.note("step.timeout", where)
	}
	if st.Wait != "" {
		u.note("step.wait", where)
	}
	if st.Repeat != nil {
		u.note("step.repeat", where)
	}
	sent := heldBy(st.With)
	held := sent.and(heldBy([]any{st.Expect, st.ExpectOneOf, st.Retry}))
	if held.any(isInstanceValue) || !held.unwritable && heldBy(st.Do).any(isInstanceValue) {
		u.note("instance.values", where)
	}
	if held.any(isInstanceDir) {
		u.note("instance.dir", where)
	}
	if held.escape {
		u.note("references.escape", where)
	}
	if held.any(expr.IsTime) {
		u.note("references.time", where)
	}
	if sent.any(expr.IsHMAC) {
		u.note("references.hmac", where)
	}
	if held.any(isOrHoldsUUID) {
		u.note("references.uuid", where)
	}
	for _, ex := range st.Expects() {
		if ex != nil && heldBy([]any{ex.Excludes, ex.Differs}).any(refs.ValidSecret) {
			u.note("references.secret_matchers", where)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(st.Waive)) {
		if st.Waive[name].Listed {
			u.note("waive.rows", where)
		}
		if name == StateCheckRule {
			u.note("waive.state_check", where)
		}
	}
	name, op, _ := model.SplitDo(st.Do)
	official := u.c.Drivers[name].Official
	if f := opFeatures[official+"."+op]; f != "" {
		u.note(f, where)
	}
	if with, isMap := st.With.(map[string]any); isMap && official == "fake" && op == "received" {
		w, _ := with["where"].(map[string]any)
		for _, k := range slices.Sorted(maps.Keys(w)) {
			if p, err := expr.ParseSelector(k); err == nil {
				for _, f := range pathFeatures(p) {
					u.note(f, where)
				}
			}
		}
	}
	if fillMessageDrivers[official] && sent.any(refs.ValidFill) {
		u.note("references.fill_messages", where)
	}
	if official == "dynamodb" && holdsSetForm([]any{st.With, st.Expect, st.ExpectOneOf, st.Save}) {
		u.note("dynamodb.sets", where)
	}
	if with, isMap := st.With.(map[string]any); isMap && official == "http" {
		if headers, _ := with["headers"].(map[string]any); slices.ContainsFunc(slices.Sorted(maps.Keys(headers)), func(name string) bool { return strings.EqualFold(name, "connection") }) {
			u.note("http.connection_header", where)
		}
		if with["host"] != nil {
			u.note("http.virtual_hosts", where)
		}
		for _, key := range slices.Sorted(maps.Keys(httpWithFeatures)) {
			if with[key] != nil {
				u.note(httpWithFeatures[key], where)
			}
		}
	}
	if f := browserOpFeatures[op]; f != "" && official == "browser" {
		u.note(f, where)
	}
	if with, isMap := st.With.(map[string]any); isMap && official == "browser" {
		if op == "open" && with["clock"] != nil {
			u.note("browser.clock", where)
		}
		if browserRoleOrText(with) {
			u.note("browser.role_text_selectors", where)
		}
		if browserPicksOrCounts(with) {
			u.note("browser.strict_selectors", where)
		}
	}
	if with, isMap := st.With.(map[string]any); isMap && official == "fs" && op == "tree" && with["after"] != nil {
		u.note("fs.tree_after", where)
	}
	if with, isMap := st.With.(map[string]any); isMap && official == "cli" && op == "stdin" && modifiedKeys(with["keys"]) {
		u.note("cli.terminal_keyboard_modes", where)
	}
	if with, isMap := st.With.(map[string]any); isMap && official == "fs" && op == "read" && with["format"] == "jsonl" {
		u.note("fs.jsonl", where)
	}
	if with, isMap := st.With.(map[string]any); isMap && official == "cli" && op == "start" && with["close_stdin"] != nil {
		u.note("cli.start_close_stdin", where)
	}
	if with, isMap := st.With.(map[string]any); isMap && official == "cli" && (op == "start" || op == "run") && (with["close_stdout"] != nil || with["close_stderr"] != nil) {
		u.note("cli.close_output", where)
	}
	if with, isMap := st.With.(map[string]any); isMap && official == "cli" && op == "signal" {
		if slices.Contains([]any{"TSTP", "STOP", "CONT"}, with["signal"]) {
			u.note("cli.signal_stop", where)
		}
		if with["to"] != nil {
			u.note("cli.signal_to", where)
		}
		if with["when"] != nil {
			u.note("cli.signal_when_output", where)
		}
	}
	if with, isMap := st.With.(map[string]any); isMap && official == "kafka" && op == "subscribe" && with["from"] != nil {
		u.note("kafka.subscribe_from", where)
	}
	if with, isMap := st.With.(map[string]any); isMap && official == model.OfficialFake && op == "respond" && with["then"] == "keep" {
		u.note("fake.respond_keep", where)
	}
	if with, isMap := st.With.(map[string]any); isMap && official == model.OfficialFake && op == "respond" {
		for _, f := range answerFeatures(with["answers"]) {
			u.note(f, where)
		}
	}
	if official == "cli" && op == "run" && st.Timeout == "" && u.commandTimeout(name, st.With) {
		u.note("cli.command_timeout_deadline", where)
	}
	if with, isMap := st.With.(map[string]any); isMap && official == "cli" && op == "run" {
		if with["env"] != nil {
			u.note("cli.step_env", where)
		}
		list, _ := with["args"].([]any)
		for _, a := range list {
			if text, isText := a.(string); isText && strings.ContainsAny(text, "\t\n\r") {
				u.note("cli.args_line_breaks", where)
			}
		}
	}
	if official == "http" && op == "request" && (st.As != "" || st.On != "") {
		u.note("http.cookies", where)
	}
	if official == "http" && op == "burst" && st.On != "" {
		u.note("http.burst_jar", where)
	}
	for _, cp := range u.c.BurstCopies(st) {
		for _, key := range []string{"method", "path", "identity", "on"} {
			if cp[key] != nil {
				u.note("http.burst_requests", where)
			}
		}
	}
	if with, isMap := st.With.(map[string]any); isMap && official == "http" && op == "open" {
		for _, key := range []string{"method", "body", "body_text", "body_base64", "body_fill", "body_file"} {
			if with[key] != nil {
				u.note("http.open_post", where)
			}
		}
	}
	var paths []string
	for _, ex := range st.Expects() {
		if ex == nil {
			continue
		}
		if len(ex.Matches) > 0 {
			u.note("matchers.matches", where)
		}
		if len(ex.Excludes) > 0 {
			u.note("matchers.excludes", where)
		}
		for _, k := range slices.Sorted(maps.Keys(ex.Excludes)) {
			texts, _, _ := model.Exclusions(ex.Excludes[k])
			if slices.ContainsFunc(texts, func(t model.Exclusion) bool { return t.Pattern }) {
				u.note("matchers.excludes_patterns", where)
			}
		}
		if len(ex.Differs) > 0 {
			u.note("matchers.differs", where)
		}
		if len(ex.AtLeast) > 0 {
			u.note("matchers.at_least", where)
		}
		if len(ex.AtMost) > 0 {
			u.note("matchers.at_most", where)
		}
		for _, k := range slices.Sorted(maps.Keys(ex.Length)) {
			if _, isBounds := ex.Length[k].(map[string]any); isBounds {
				u.note("matchers.length_bounds", where)
			}
		}
		for _, k := range slices.Sorted(maps.Keys(ex.Contains)) {
			_, multi, quant, _ := model.ContainsTexts(ex.Contains[k])
			if multi {
				u.note("matchers.contains_lists", where)
			}
			if quant != "" {
				u.note("matchers.contains_each_some", where)
			}
		}
		for _, k := range slices.Sorted(maps.Keys(ex.Matches)) {
			if s, isText := ex.Matches[k].(string); isText && refs.Has(s) {
				u.note("matchers.matches_references", where)
			}
		}
		paths = append(paths, expectPaths(ex)...)
		for _, f := range claimKeyFeatures(ex) {
			u.note(f, where)
		}
		for _, claims := range []map[string]model.Claims[map[string]any]{ex.Any, ex.None} {
			for _, k := range slices.Sorted(maps.Keys(claims)) {
				if slices.Contains(claims[k].Bare, true) {
					u.note("matchers.value_claims", where)
				}
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(st.Save)) {
		paths = append(paths, st.Save[name].From)
	}
	for _, s := range paths {
		p, err := expr.ParseQuery(s)
		if err != nil {
			continue
		}
		for _, f := range pathFeatures(p) {
			u.note(f, where)
		}
		if segs := p.Segments(); len(segs) > 0 && !segs[0].IsIndex {
			if f := factFieldFeatures[official][segs[0].Name]; f != "" {
				u.note(f, where)
			}
			if f := opFactFieldFeatures[official+"."+op][segs[0].Name]; f != "" {
				u.note(f, where)
			}
		}
		if official == "fake" {
			for _, seg := range p.Segments() {
				if f := cutMarkFeatures[seg.Name]; f != "" {
					u.note(f, where)
				}
			}
		}
	}
}

func (u *featureUses) commandTimeout(driver string, with any) bool {
	args, _ := with.(map[string]any)
	name, _ := args["command"].(string)
	if name == "" {
		return false
	}
	commands, known := u.commands[driver]
	if !known {
		if policy, err := u.c.PolicyOf(driver); err == nil {
			commands, _ = clipolicy.Expand(policy)
		}
		u.commands[driver] = commands
	}
	return commands[name].Fields["timeout"] != nil
}

func StepPaths(st *model.Step) []string {
	var out []string
	if st.Expect != nil {
		out = expectPaths(st.Expect)
	}
	for i := range st.ExpectOneOf {
		out = append(out, expectPaths(&st.ExpectOneOf[i])...)
	}
	for _, name := range slices.Sorted(maps.Keys(st.Save)) {
		out = append(out, st.Save[name].From)
	}
	return out
}

func expectPaths(ex *model.Expect) []string {
	var out []string
	for _, c := range ex.Checks() {
		out = append(out, c.Path)
	}
	return out
}

func pathFeatures(p expr.Path) []string {
	var out []string
	var walk func(segs []expr.Segment)
	walk = func(segs []expr.Segment) {
		for _, seg := range segs {
			switch {
			case seg.Filter != nil:
				out = append(out, "paths.filters")
				if len(seg.Filter.Conds) > 1 {
					out = append(out, "paths.filter_conditions")
				}
				for _, c := range seg.Filter.Conds {
					walk(c.Path)
				}
			case seg.IsIndex && seg.Index < 0:
				out = append(out, "paths.negative_indexes")
			case seg.Wildcard:
			case !seg.IsIndex && !expr.Plain(seg.Name):
				out = append(out, "paths.bracket_names")
			}
		}
	}
	walk(p.Segments())
	return out
}

func claimKeyFeatures(ex *model.Expect) []string {
	var keys []string
	for _, claims := range []map[string]model.Claims[map[string]any]{ex.Any, ex.None} {
		for _, k := range slices.Sorted(maps.Keys(claims)) {
			for _, claim := range claims[k].All() {
				keys = append(keys, slices.Sorted(maps.Keys(claim))...)
			}
		}
	}
	for _, k := range slices.Sorted(maps.Keys(ex.Counts)) {
		for _, c := range ex.Counts[k].All() {
			keys = append(keys, slices.Sorted(maps.Keys(c.Where))...)
		}
	}
	var out []string
	for _, k := range keys {
		if p, err := expr.ParseRelativeQuery(k); err == nil {
			out = append(out, pathFeatures(p)...)
		}
	}
	return out
}

func (r *Report) checkFactFeatures(c *model.Config, info map[model.StepRef]model.StepInfo) {
	if c == nil {
		return
	}
	u := newFeatureUses(c)
	for i := range c.Invariants {
		for _, f := range info[model.InvariantRef(i)].Features {
			u.note(f, fmt.Sprintf("%s invariant %s", r.ConfigPath, c.Invariants[i].ID))
		}
	}
	for i, st := range c.Fixtures.List() {
		for _, f := range info[model.FixtureRef(i)].Features {
			u.note(f, fmt.Sprintf("%s fixture %s", r.ConfigPath, st.ID))
		}
	}
	for _, sf := range r.Specs {
		for i := range sf.Spec.Scenarios {
			sc := &sf.Spec.Scenarios[i]
			where := fmt.Sprintf("%s %s", sf.Path, scenarioWhere(sc))
			for _, part := range []struct {
				phase string
				steps []model.Step
			}{{"setup", sc.Setup}, {"steps", sc.Steps}, {"cleanup", sc.Cleanup}, {"teardown", sc.Teardown}} {
				for j := range part.steps {
					ref := model.StepRef{Spec: sf.Path, Scenario: sc.ID, Phase: part.phase, Index: j}
					for _, f := range info[ref].Features {
						u.note(f, stepIn(where, part.steps[j].ID, part.phase == "steps" && rowStep(sc)))
					}
				}
			}
		}
	}
	for _, where := range r.guardUses {
		u.note("exe09.relation_guard", where)
	}
	r.judgeUsed(u.used)
}

type heldRefs struct {
	names      []string
	escape     bool
	unwritable bool
}

func heldBy(v any) heldRefs {
	data, err := json.Marshal(v)
	if err != nil {
		return heldRefs{unwritable: true}
	}
	var held heldRefs
	if !bytes.ContainsRune(data, '$') {
		return held
	}
	toks, _ := refs.Scan(string(data))
	for _, t := range toks {
		if t.Ref {
			held.names = append(held.names, t.Name)
		} else if t.Raw != t.Text {
			held.escape = true
		}
	}
	return held
}

func (h heldRefs) and(o heldRefs) heldRefs {
	if h.unwritable || o.unwritable {
		return heldRefs{unwritable: true}
	}
	return heldRefs{names: slices.Concat(h.names, o.names), escape: h.escape || o.escape}
}

func (h heldRefs) any(match func(string) bool) bool { return slices.ContainsFunc(h.names, match) }

func isInstanceValue(name string) bool {
	return name == model.InstanceIndexRef || name == model.InstanceNameRef
}

func isInstanceDir(name string) bool { return name == model.InstanceDirRef }

func isOrHoldsUUID(name string) bool { return len(expr.UUIDs([]string{name})) > 0 }

var setForms = []string{"$ss", "$ns", "$bs"}

func holdsSetForm(v any) bool {
	data, err := json.Marshal(v)
	if err != nil {
		return false
	}
	var decoded any
	if json.Unmarshal(data, &decoded) != nil {
		return false
	}
	found := false
	var walk func(any)
	names := func(s string) {
		for _, tag := range setForms {
			if s == tag || strings.Contains(s, "'"+tag+"'") || strings.Contains(s, `"`+tag+`"`) || strings.HasSuffix(s, "."+tag) || strings.Contains(s, "."+tag+".") || strings.Contains(s, "."+tag+"[") {
				found = true
			}
		}
	}
	walk = func(v any) {
		switch x := v.(type) {
		case string:
			names(x)
		case map[string]any:
			for k, e := range x {
				names(k)
				walk(e)
			}
		case []any:
			for _, e := range x {
				walk(e)
			}
		}
	}
	walk(decoded)
	return found
}

func answerFeatures(v any) []string {
	var out []string
	list, _ := v.([]any)
	for _, a := range list {
		m, _ := a.(map[string]any)
		if m["openai_responses"] != nil {
			out = append(out, "sim.ai_openai_responses")
		}
		if m["error"] != nil {
			out = append(out, "sim.ai_errors")
		}
		for _, kind := range []string{"anthropic", "openai", "openai_responses"} {
			ai, isMap := m[kind].(map[string]any)
			if !isMap {
				continue
			}
			if ai["stream"] != nil {
				out = append(out, "sim.ai_stream_faults")
			}
			if st, isMap := ai["stream"].(map[string]any); isMap && st["split"] != nil {
				out = append(out, "sim.ai_stream_split")
			}
			if st, isMap := ai["stream"].(map[string]any); isMap && st["stall"] != nil {
				out = append(out, "sim.ai_stream_stall")
			}
			if toolTextInput(ai) {
				out = append(out, "sim.ai_tool_input_text")
			}
			out = append(out, usageFeatures(ai["usage"])...)
			out = append(out, blockFeatures(ai)...)
		}
	}
	return out
}

func usageFeatures(v any) []string {
	if v == "omit" {
		return []string{"sim.ai_usage_omit"}
	}
	u, _ := v.(map[string]any)
	for _, key := range []string{"cache_creation_input_tokens", "cache_read_input_tokens", "prompt_tokens_details"} {
		if u[key] != nil {
			return []string{"sim.ai_usage_cache"}
		}
	}
	return nil
}

func blockFeatures(ai map[string]any) []string {
	var out []string
	calls := []map[string]any{}
	if tu, isMap := ai["tool_use"].(map[string]any); isMap {
		calls = append(calls, tu)
	}
	for _, key := range []string{"content", "tool_calls"} {
		list, _ := ai[key].([]any)
		for _, e := range list {
			b, _ := e.(map[string]any)
			if b["block"] != nil {
				out = append(out, "sim.ai_raw_block")
			}
			if tu, isMap := b["tool_use"].(map[string]any); isMap {
				calls = append(calls, tu)
			} else if key == "tool_calls" && b != nil {
				calls = append(calls, b)
			}
		}
	}
	for _, c := range calls {
		if c["id"] != nil {
			return append(out, "sim.ai_tool_use_id")
		}
	}
	return out
}

func toolTextInput(ai map[string]any) bool {
	var tools []map[string]any
	if tu, isMap := ai["tool_use"].(map[string]any); isMap {
		tools = append(tools, tu)
	}
	for _, key := range []string{"content", "tool_calls"} {
		list, _ := ai[key].([]any)
		for _, e := range list {
			b, _ := e.(map[string]any)
			if tu, isMap := b["tool_use"].(map[string]any); isMap {
				tools = append(tools, tu)
			} else if b != nil {
				tools = append(tools, b)
			}
		}
	}
	for _, t := range tools {
		for _, key := range []string{"input", "arguments"} {
			if _, isText := t[key].(string); isText {
				return true
			}
		}
	}
	return false
}

func modifiedKeys(raw any) bool {
	list, _ := raw.([]any)
	for _, k := range list {
		name, _ := k.(string)
		rest := strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(name, "Ctrl+"), "Alt+"), "Shift+")
		switch {
		case name == "Ctrl+Space":
			return true
		case name != rest && name != "Shift+Tab" && slices.Contains([]string{"Enter", "Up", "Down", "Left", "Right", "Home", "End"}, rest):
			return true
		}
	}
	return false
}
