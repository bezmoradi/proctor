package model

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/bezmoradi/proctor/protocol/pattern"
	"github.com/bezmoradi/proctor/protocol/refs"
	"proctor/internal/expr"
)

var HandleName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

type Config struct {
	Requires        *Requirements           `yaml:"requires"`
	Project         string                  `yaml:"project"`
	Manifest        string                  `yaml:"manifest"`
	ProtectedOwners []string                `yaml:"protected_owners"`
	ProtectedPaths  []string                `yaml:"protected_paths"`
	Drivers         map[string]DriverConfig `yaml:"drivers"`
	Identities      map[string]IdentityType `yaml:"identities"`
	TimeLimits      *TimeLimits             `yaml:"time_limits"`
	Redaction       *Redaction              `yaml:"redaction"`
	Secrets         []string                `yaml:"secrets"`
	AppLogs         *AppLogs                `yaml:"app_logs"`
	Mutation        *Mutation               `yaml:"mutation"`
	Environment     *Environment            `yaml:"environment"`
	Dimensions      string                  `yaml:"dimensions"`
	Discovery       string                  `yaml:"discovery"`
	Transcripts     *Transcripts            `yaml:"transcripts"`
	Relations       []Relation              `yaml:"relations"`
	IdentityCheck   *IdentityCheck          `yaml:"identity_check"`
	Invariants      []Step                  `yaml:"invariants"`
	Fixtures        *Fixtures               `yaml:"fixtures"`

	files      ProtectedFiles
	simFiles   map[string]SimFile
	protoFiles map[string]map[string]string
}

const InvariantsPhase = "invariants"

func InvariantRef(i int) StepRef {
	return StepRef{Phase: InvariantsPhase, Index: i}
}

type Requirements struct {
	Proctor string `yaml:"proctor"`
}

type IdentityCheck struct {
	Driver string `yaml:"driver"`
	Path   string `yaml:"path"`
	UserID string `yaml:"user_id"`
}

const IdentityCheckValue = "user_id"

func (c *Config) IdentityCheckDriver() (string, error) {
	ic := c.IdentityCheck
	if ic == nil {
		return "", nil
	}
	if ic.Driver != "" {
		d, ok := c.Drivers[ic.Driver]
		switch {
		case !ok:
			return "", fmt.Errorf("identity_check.driver %q isn't a driver in proctor.yaml; name a driver with official: http", ic.Driver)
		case d.Official != "http":
			return "", fmt.Errorf("identity_check.driver %q has official %q; the identity check is an http request, so name a driver with official: http", ic.Driver, d.Official)
		}
		return ic.Driver, nil
	}
	var found []string
	for name, d := range c.Drivers {
		if d.Official == "http" {
			found = append(found, name)
		}
	}
	switch len(found) {
	case 0:
		return "", fmt.Errorf("identity_check needs an http driver, and proctor.yaml declares none with official: http; add one for the check to call")
	case 1:
		return found[0], nil
	}
	slices.Sort(found)
	return "", fmt.Errorf("identity_check: proctor.yaml declares more than one http driver (%s); name the one to call with identity_check.driver", strings.Join(found, ", "))
}

type Relation struct {
	Act   RelationEnd   `yaml:"act"`
	Shows []RelationEnd `yaml:"shows"`
}

type RelationEnd struct {
	Driver string `yaml:"driver"`
	Target string `yaml:"target"`
}

func (e RelationEnd) String() string {
	return fmt.Sprintf("{ driver: %s, target: %q }", e.Driver, e.Target)
}

func (r Relation) Entry(show RelationEnd) string {
	return fmt.Sprintf("{ act: %s, shows: [%s] }", r.Act, show)
}

const MaxRequestFile = 8 << 20

type ProtectedFiles interface {
	ReadProtected(rel string) (path string, data []byte, err error)
}

func (c *Config) SetFiles(f ProtectedFiles) { c.files = f }

func (c *Config) Files() ProtectedFiles { return c.files }

type FileRef struct {
	Path   string
	SHA256 string
}

type AppLogs struct {
	Format       string            `yaml:"format"`
	Levels       []string          `yaml:"levels"`
	LevelField   string            `yaml:"level_field"`
	MessageField string            `yaml:"message_field"`
	LevelNumbers map[string]string `yaml:"level_numbers"`
	Unparsed     string            `yaml:"unparsed"`
	Approved     *ApprovedLogs     `yaml:"approved"`
	FlushWait    string            `yaml:"flush_wait" json:"FlushWait,omitempty" strictyaml:"duration"`
}

const (
	DefaultFlushWaitFile = 300 * time.Millisecond
	DefaultFlushWaitOTel = 1500 * time.Millisecond
	MaxFlushWait         = 10 * time.Second
)

func (a *AppLogs) FlushWaitFor(otel bool) time.Duration {
	if a != nil && a.FlushWait != "" {
		if d, err := ParseDuration(a.FlushWait); err == nil && d <= MaxFlushWait {
			return d
		}
	}
	if otel {
		return DefaultFlushWaitOTel
	}
	return DefaultFlushWaitFile
}

const (
	AppLogFormatJSON     = "json"
	AppLogFormatLogfmt   = "logfmt"
	AppLogUnparsedStrict = "strict"
	AppLogUnparsedAllow  = "allow"
)

func (a *AppLogs) UnparsedAllowed() bool {
	return a != nil && a.Unparsed == AppLogUnparsedAllow
}

func (a *AppLogs) FormatName() string {
	if a == nil || a.Format == "" {
		return AppLogFormatJSON
	}
	return a.Format
}

func (a *AppLogs) NumberLevels() map[int64]string {
	if a == nil || len(a.LevelNumbers) == 0 {
		return nil
	}
	out := make(map[int64]string, len(a.LevelNumbers))
	for k, v := range a.LevelNumbers {
		if n, ok := LevelNumber(k); ok {
			out[n] = strings.ToUpper(v)
		}
	}
	return out
}

func LevelNumber(s string) (int64, bool) {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || strconv.FormatInt(n, 10) != s {
		return 0, false
	}
	return n, true
}

var DefaultAppLogLevels = []string{"ERROR", "FATAL", "PANIC"}

func (a *AppLogs) EffectiveLevels() []string {
	if a == nil {
		return nil
	}
	src := a.Levels
	if src == nil {
		src = DefaultAppLogLevels
	}
	out := make([]string, 0, len(src))
	for _, l := range src {
		out = append(out, strings.ToUpper(l))
	}
	return out
}

func (a *AppLogs) LevelKey() string {
	if a == nil || a.LevelField == "" {
		return "level"
	}
	return a.LevelField
}

func (a *AppLogs) MessageKey() string {
	if a == nil || a.MessageField == "" {
		return "msg"
	}
	return a.MessageField
}

type DriverConfig struct {
	Official   string            `yaml:"official"`
	Command    []string          `yaml:"command"`
	Image      string            `yaml:"image"`
	Operations map[string]string `yaml:"operations"`
	Policy     any               `yaml:"policy"`
	PolicyFrom string            `yaml:"policy_from"`
}

func (d DriverConfig) Repository() bool {
	return d.Command != nil || d.Image != ""
}

var OfficialDrivers = []string{"browser", "cassandra", "cli", "compose", "desktop", "docker", "dynamodb", "fake", "fs", "grpc", "http", "kafka", "lambda", "mcp", "mongodb", "mysql", "otel", "postgres", "rabbitmq", "redis", "sqlite", "sqs", "totp", "ws"}

func DriverFolder(root, name string) string {
	return root + "/drivers/" + name
}

func (d DriverConfig) Label() string {
	if d.Repository() {
		return "a repository driver"
	}
	if d.Official == "" {
		return "official none"
	}
	return "official " + d.Official
}

func (c *Config) PolicyOf(name string) (any, error) {
	d, ok := c.Drivers[name]
	if !ok {
		return nil, fmt.Errorf("driver %q isn't declared", name)
	}
	if d.PolicyFrom == "" {
		return d.Policy, nil
	}
	src, ok := c.Drivers[d.PolicyFrom]
	switch {
	case d.PolicyFrom == name:
		return nil, fmt.Errorf("driver %q: policy_from names the driver itself; name another driver of the same official program, or give this one a policy of its own", name)
	case !ok:
		return nil, fmt.Errorf("driver %q: policy_from names %q, which isn't a driver in proctor.yaml; name a driver proctor.yaml configures, or give this one a policy of its own", name, d.PolicyFrom)
	case !src.Repository() && !d.Repository() && src.Official != d.Official:
		return nil, fmt.Errorf("driver %q: policy_from names %q, whose official driver is %q, not %q; only drivers of the same official program can share a policy", name, d.PolicyFrom, src.Official, d.Official)
	case src.Repository() || d.Repository():
		return nil, fmt.Errorf("driver %q: policy_from names %q, but a repository driver runs its own folder's code, so it can't share a policy; give each its own policy", name, d.PolicyFrom)
	case src.Official != d.Official:
		return nil, fmt.Errorf("driver %q: policy_from names %q, which runs %s, not %s; only drivers of the same official program can share a policy", name, d.PolicyFrom, src.Label(), d.Label())
	case src.PolicyFrom != "":
		return nil, fmt.Errorf("driver %q: policy_from names %q, which takes its own policy from %q; name the driver that holds the policy", name, d.PolicyFrom, src.PolicyFrom)
	case d.Policy != nil:
		return nil, fmt.Errorf("driver %q has both policy and policy_from; leave policy out, since it comes from %q", name, d.PolicyFrom)
	}
	return src.Policy, nil
}

func (c *Config) PolicyGroup(name string) string {
	if d, ok := c.Drivers[name]; ok && d.PolicyFrom != "" {
		return d.PolicyFrom
	}
	return name
}

type IdentityType struct {
	Type             string   `yaml:"type"`
	Minted           bool     `yaml:"minted"`
	Variants         []string `yaml:"variants"`
	AcceptedVariants []string `yaml:"accepted_variants"`
}

type TimeLimits struct {
	MaxWindow string `yaml:"max_window" strictyaml:"duration"`
	MaxCall   string `yaml:"max_call" strictyaml:"duration"`
}

const (
	DefaultMaxCall   = 60 * time.Second
	DefaultMaxWindow = 10 * time.Minute
)

func (t *TimeLimits) MaxCallLimit() (time.Duration, error) {
	if t == nil || t.MaxCall == "" {
		return DefaultMaxCall, nil
	}
	d, err := ParseDuration(t.MaxCall)
	if err != nil {
		return 0, fmt.Errorf("time_limits.max_call: %w", err)
	}
	return d, nil
}

func (t *TimeLimits) MaxWindowLimit() (time.Duration, error) {
	if t == nil || t.MaxWindow == "" {
		return DefaultMaxWindow, nil
	}
	d, err := ParseDuration(t.MaxWindow)
	if err != nil {
		return 0, fmt.Errorf("time_limits.max_window: %w", err)
	}
	return d, nil
}

type Redaction struct {
	JSONPaths []string `yaml:"json_paths"`
	Headers   []string `yaml:"headers"`
}

func (r *Redaction) HeaderNames() map[string]bool {
	out := map[string]bool{}
	if r == nil {
		return out
	}
	for _, h := range r.Headers {
		out[strings.ToLower(h)] = true
	}
	return out
}

type Manifest struct {
	Specifications []ManifestEntry `yaml:"specifications"`
	Proofs         []ManifestProof `yaml:"proofs"`
}

type ManifestProof struct {
	ID   string `yaml:"id"`
	Path string `yaml:"path"`
}

type ManifestEntry struct {
	ID    string `yaml:"id"`
	Path  string `yaml:"path"`
	Group string `yaml:"group"`
	Place string `yaml:"place"`
	Split string `yaml:"split"`
}

type Spec struct {
	Scenarios []Scenario `yaml:"scenarios"`
	Tables    []Table    `yaml:"tables"`
}

type Scenario struct {
	ID          string           `yaml:"id"`
	Name        string           `yaml:"name"`
	Setup       []Step           `yaml:"setup"`
	Steps       []Step           `yaml:"steps"`
	Cleanup     []Step           `yaml:"cleanup"`
	ExpectLogs  []LogExpectation `yaml:"expect_logs"`
	Transcript  yaml.Node        `yaml:"transcript,omitempty"`
	ApprovedLog yaml.Node        `yaml:"approved_log,omitempty"`
	OS          yaml.Node        `yaml:"os,omitempty"`

	Teardown    []Step     `yaml:"-"`
	Case        *TableCase `yaml:"-"`
	Approval    *Approval  `yaml:"-"`
	LogApproval *Approval  `yaml:"-"`
}

type LogExpectation struct {
	Level   string     `yaml:"level" json:"level"`
	Message LogMessage `yaml:"message" json:"message"`
	Count   *int       `yaml:"count,omitempty" json:"count,omitempty"`
}

func (e LogExpectation) Key() string {
	if e.Message.Fields != nil {
		return strings.ToUpper(e.Level) + "\x00\x01" + e.Message.String()
	}
	return strings.ToUpper(e.Level) + "\x00" + e.Message.Text
}

type LogMessage struct {
	Text   string
	Fields map[string]any
}

func (m *LogMessage) UnmarshalYAML(n *yaml.Node) error {
	switch n.Kind {
	case yaml.ScalarNode:
		*m = LogMessage{}
		if n.ShortTag() == "!!null" {
			return nil
		}
		text, err := scalarText(n, "message")
		if err != nil {
			return err
		}
		m.Text = text
		return nil
	case yaml.MappingNode:
	default:
		return &yaml.TypeError{Errors: []string{fmt.Sprintf("line %d: message is the log line's message as text, or a mapping of keys its message object holds, not %s", n.Line, nodeKind(n))}}
	}
	var raw map[string]any
	if err := n.Decode(&raw); err != nil {
		return err
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return &yaml.TypeError{Errors: []string{fmt.Sprintf("line %d: message holds a value that isn't JSON, such as a key that isn't text", n.Line)}}
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	fields := map[string]any{}
	if err := dec.Decode(&fields); err != nil {
		return err
	}
	*m = LogMessage{Fields: fields}
	return nil
}

func (m LogMessage) Empty() bool { return m.Fields == nil && m.Text == "" }

func (m LogMessage) Value() any {
	if m.Fields != nil {
		return m.Fields
	}
	return m.Text
}

func (m LogMessage) String() string {
	if m.Fields == nil {
		return m.Text
	}
	b, err := json.Marshal(m.Fields)
	if err != nil {
		return fmt.Sprint(m.Fields)
	}
	return string(b)
}

func (m LogMessage) MarshalJSON() ([]byte, error) { return json.Marshal(m.Value()) }

func (m LogMessage) Holds(message any) bool {
	obj, ok := message.(map[string]any)
	if m.Fields == nil || !ok {
		return false
	}
	for k, want := range m.Fields {
		if got, ok := obj[k]; !ok || !expr.Equal(want, got) {
			return false
		}
	}
	return true
}

type Step struct {
	ID           string              `yaml:"id"`
	Do           string              `yaml:"do"`
	Identity     string              `yaml:"identity"`
	Variant      string              `yaml:"variant"`
	As           string              `yaml:"as"`
	On           string              `yaml:"on"`
	With         any                 `yaml:"with"`
	Expect       *Expect             `yaml:"expect"`
	Eventually   *Within             `yaml:"eventually"`
	Consistently *Window             `yaml:"consistently"`
	Never        *Window             `yaml:"never"`
	Timeout      string              `yaml:"timeout,omitempty" strictyaml:"duration"`
	Save         map[string]SaveFrom `yaml:"save"`
	Waive        map[string]Waiver   `yaml:"waive"`
	UnlessPassed yaml.Node           `yaml:"unless_passed,omitempty"`
	Retry        *Retry              `yaml:"retry,omitempty"`
	ExpectOneOf  []Expect            `yaml:"expect_one_of,omitempty"`
	Wait         string              `yaml:"wait,omitempty" strictyaml:"duration"`
	Repeat       *Repeat             `yaml:"repeat,omitempty"`

	Implications []Implication `yaml:"-"`
}

type Repeat struct {
	Times int    `yaml:"times" json:"times"`
	Every string `yaml:"every" json:"every,omitempty" strictyaml:"duration"`
	Check string `yaml:"check" json:"check,omitempty"`
}

const (
	RepeatCheckEach = "each"
	RepeatCheckLast = "last"
)

func (r *Repeat) CheckName() string {
	if r == nil || r.Check == "" {
		return RepeatCheckEach
	}
	return r.Check
}

func (r *Repeat) LastOnly() bool { return r != nil && r.Check == RepeatCheckLast }

type Retry struct {
	While  *Expect `yaml:"while" json:"while"`
	Within string  `yaml:"within" json:"within" strictyaml:"duration"`
	Every  string  `yaml:"every" json:"every,omitempty" strictyaml:"duration"`
}

func (s Step) Expects() []*Expect {
	out := []*Expect{s.Expect}
	for i := range s.ExpectOneOf {
		out = append(out, &s.ExpectOneOf[i])
	}
	if s.Retry != nil {
		out = append(out, s.Retry.While)
	}
	return out
}

func (s Step) ExpectCount() int {
	n := s.Expect.Count()
	for i := range s.ExpectOneOf {
		n += s.ExpectOneOf[i].Count()
	}
	return n
}

func (s Step) HasUnlessPassed() bool {
	return s.UnlessPassed.Kind != 0
}

func (s Step) UnlessPassedName() string {
	if s.UnlessPassed.Kind != yaml.ScalarNode || s.UnlessPassed.ShortTag() == "!!null" {
		return ""
	}
	return s.UnlessPassed.Value
}

type Within struct {
	Within string `yaml:"within" json:"within" strictyaml:"duration"`
	Every  string `yaml:"every" json:"every,omitempty" strictyaml:"duration"`
}

type Window struct {
	For   string `yaml:"for" json:"for" strictyaml:"duration"`
	Every string `yaml:"every" json:"every,omitempty" strictyaml:"duration"`
}

type Expect struct {
	Equal     map[string]any                    `yaml:"equal" json:"equal,omitempty"`
	Present   []string                          `yaml:"present" json:"present,omitempty"`
	Absent    []string                          `yaml:"absent" json:"absent,omitempty"`
	Keys      map[string][]string               `yaml:"keys" json:"keys,omitempty"`
	Length    map[string]any                    `yaml:"length" json:"length,omitempty"`
	Unordered map[string][]any                  `yaml:"unordered" json:"unordered,omitempty"`
	Any       map[string]Claims[map[string]any] `yaml:"any" json:"any,omitempty"`
	None      map[string]Claims[map[string]any] `yaml:"none" json:"none,omitempty"`
	Contains  map[string]any                    `yaml:"contains" json:"contains,omitempty"`
	Counts    map[string]Claims[CountMatch]     `yaml:"count" json:"count,omitempty"`
	Matches   map[string]any                    `yaml:"matches" json:"matches,omitempty"`
	Excludes  map[string]any                    `yaml:"excludes" json:"excludes,omitempty"`
	Differs   map[string]any                    `yaml:"differs" json:"differs,omitempty"`
	AtLeast   map[string]any                    `yaml:"at_least" json:"at_least,omitempty"`
	AtMost    map[string]any                    `yaml:"at_most" json:"at_most,omitempty"`
}

type Check struct{ Kind, Path string }

func (c Check) String() string { return c.Kind + " " + c.Path }

func (e *Expect) Checks() []Check {
	if e == nil {
		return nil
	}
	var out []Check
	for _, g := range []struct {
		kind  string
		paths []string
	}{
		{"equal", slices.Sorted(maps.Keys(e.Equal))},
		{"present", e.Present},
		{"absent", e.Absent},
		{"keys", slices.Sorted(maps.Keys(e.Keys))},
		{"length", slices.Sorted(maps.Keys(e.Length))},
		{"unordered", slices.Sorted(maps.Keys(e.Unordered))},
		{"any", slices.Sorted(maps.Keys(e.Any))},
		{"none", slices.Sorted(maps.Keys(e.None))},
		{"contains", slices.Sorted(maps.Keys(e.Contains))},
		{"count", slices.Sorted(maps.Keys(e.Counts))},
		{"matches", slices.Sorted(maps.Keys(e.Matches))},
		{"excludes", slices.Sorted(maps.Keys(e.Excludes))},
		{"differs", slices.Sorted(maps.Keys(e.Differs))},
		{"at_least", slices.Sorted(maps.Keys(e.AtLeast))},
		{"at_most", slices.Sorted(maps.Keys(e.AtMost))},
	} {
		for _, p := range g.paths {
			out = append(out, Check{Kind: g.kind, Path: p})
		}
	}
	return out
}

const MaxPatternBytes = 1 << 10

func QuoteRef(value string) string { return "(?:" + regexp.QuoteMeta(value) + ")" }

func MatchPattern(source string) (*regexp.Regexp, error) {
	return checkPattern(source, pattern.Written, passesEmpty)
}

func ExcludedPattern(source string) (*regexp.Regexp, error) {
	return checkPattern(source, pattern.Inside, matchesAlways)
}

const (
	passesEmpty   = "it would pass an empty value"
	matchesAlways = "every text holds a match and the claim can never hold"
)

func checkPattern(source string, compile func(string) (*regexp.Regexp, error), ifEmpty string) (*regexp.Regexp, error) {
	if len(source) > MaxPatternBytes {
		return nil, fmt.Errorf("the pattern is %d bytes, longer than %d; shorten it", len(source), MaxPatternBytes)
	}
	names, err := refs.Names(source)
	if err != nil {
		return nil, err
	}
	for i := range names {
		n := -1
		open := refs.Resolve(source, func(string) (string, bool) {
			n++
			if n == i {
				return "(", true
			}
			return QuoteRef("x"), true
		})
		if _, err := regexp.Compile(open); err == nil {
			return nil, fmt.Errorf("pattern %q has ${%s} inside [...] or \\Q...\\E or right after a backslash, where its value can't be matched as text; move it out", source, names[i])
		}
	}
	return compilePattern(compile, fmt.Sprintf("%q", source), refs.Resolve(source, func(string) (string, bool) { return QuoteRef("x"), true }), ifEmpty)
}

const (
	LengthAtLeast = "at_least"
	LengthAtMost  = "at_most"
)

func CompilePattern(written, source string) (*regexp.Regexp, error) {
	if source == written {
		return compilePattern(pattern.Written, fmt.Sprintf("%q", written), source, passesEmpty)
	}
	return compilePattern(pattern.Whole, replacedPattern(written, source), source, passesEmpty)
}

func CompileExcluded(written, source string) (*regexp.Regexp, error) {
	shown := fmt.Sprintf("%q", written)
	if source != written {
		shown = replacedPattern(written, source)
	}
	return compilePattern(pattern.Inside, shown, source, matchesAlways)
}

func replacedPattern(written, source string) string {
	return fmt.Sprintf("%q, with its references replaced (%q),", written, source)
}

func compilePattern(compile func(string) (*regexp.Regexp, error), shown, source, ifEmpty string) (*regexp.Regexp, error) {
	re, err := compile(source)
	if err != nil {
		return nil, fmt.Errorf("pattern %s isn't a valid RE2 regular expression: %v; correct it, without lookarounds or backreferences, which RE2 doesn't have", shown, err)
	}
	if re.MatchString("") {
		return nil, fmt.Errorf("pattern %s matches empty text, so %s; require at least one character (for example + instead of *)", shown, ifEmpty)
	}
	return re, nil
}

const (
	ContainsEach = "each"
	ContainsSome = "some"
)

func ContainsTexts(v any) ([]string, bool, string, bool) {
	m, isMap := v.(map[string]any)
	if !isMap {
		texts, multi, ok := TextList(v)
		return texts, multi, "", ok
	}
	if len(m) != 1 {
		return nil, false, "", false
	}
	for k, x := range m {
		if k != ContainsEach && k != ContainsSome {
			return nil, false, "", false
		}
		texts, multi, ok := TextList(x)
		return texts, multi, k, ok
	}
	return nil, false, "", false
}

func TextList(v any) ([]string, bool, bool) {
	switch x := v.(type) {
	case string:
		return []string{x}, false, true
	case []any:
		out := make([]string, 0, len(x))
		for _, e := range x {
			s, isText := e.(string)
			if !isText {
				return nil, true, false
			}
			out = append(out, s)
		}
		return out, true, true
	}
	return nil, false, false
}

const ExcludesPattern = "pattern"

type Exclusion struct {
	Text    string
	Pattern bool
}

func (e Exclusion) Value() any {
	if e.Pattern {
		return map[string]any{ExcludesPattern: e.Text}
	}
	return e.Text
}

func exclusion(v any) (Exclusion, bool) {
	if text, isText := v.(string); isText {
		return Exclusion{Text: text}, true
	}
	m, _ := v.(map[string]any)
	source, isText := m[ExcludesPattern].(string)
	return Exclusion{Text: source, Pattern: true}, isText && len(m) == 1
}

func Exclusions(v any) (list []Exclusion, multi, ok bool) {
	elems, multi := v.([]any)
	if !multi {
		elems = []any{v}
	}
	for _, e := range elems {
		x, ok := exclusion(e)
		if !ok {
			return nil, multi, false
		}
		list = append(list, x)
	}
	return list, multi, true
}

type CountMatch struct {
	Where map[string]any `yaml:"where" json:"where"`
	Is    any            `yaml:"is" json:"is"`
}

func (c *CountMatch) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.MappingNode {
		return &yaml.TypeError{Errors: []string{fmt.Sprintf("line %d: expected a mapping with where and is, got %s", n.Line, nodeKind(n))}}
	}
	var bad []string
	for i := 0; i+1 < len(n.Content); i += 2 {
		if k := n.Content[i]; k.Value != "where" && k.Value != "is" {
			bad = append(bad, fmt.Sprintf("line %d: unknown key %q in count (allowed: where, is)", k.Line, k.Value))
		}
	}
	if len(bad) > 0 {
		return &yaml.TypeError{Errors: bad}
	}
	var raw struct {
		Where map[string]any `yaml:"where"`
		Is    any            `yaml:"is"`
	}
	if err := n.Decode(&raw); err != nil {
		return err
	}
	c.Where, c.Is = raw.Where, raw.Is
	return nil
}

type Claims[T any] struct {
	List  []T    `yaml:"-" json:"-"`
	Multi bool   `yaml:"-" json:"-"`
	Bare  []bool `yaml:"-" json:"-"`
}

const ElementKey = "$"

func (c Claims[T]) All() []T {
	if !c.Multi && len(c.List) == 0 {
		var zero T
		if m, ok := any(&zero).(*map[string]any); ok {
			*m = map[string]any{ElementKey: nil}
		}
		return []T{zero}
	}
	return c.List
}

func (c Claims[T]) IsBare(i int) bool {
	if _, isClaim := any(new(T)).(*map[string]any); isClaim && !c.Multi && len(c.List) == 0 {
		return true
	}
	return i < len(c.Bare) && c.Bare[i]
}

func (c *Claims[T]) UnmarshalYAML(n *yaml.Node) error {
	switch n.Kind {
	case yaml.MappingNode:
		var one T
		if err := n.Decode(&one); err != nil {
			return err
		}
		c.List, c.Multi = []T{one}, false
		return nil
	case yaml.SequenceNode:
		list := make([]T, 0, len(n.Content))
		var bare []bool
		for i, item := range n.Content {
			var one T
			if item.Kind != yaml.MappingNode {
				ok, err := bareClaim(item, &one)
				if err != nil {
					return err
				}
				if !ok {
					return &yaml.TypeError{Errors: []string{fmt.Sprintf("line %d: each claim in the list must be a mapping, got %s", item.Line, nodeKind(item))}}
				}
				if bare == nil {
					bare = make([]bool, len(n.Content))
				}
				bare[i] = true
			} else if err := item.Decode(&one); err != nil {
				return err
			}
			list = append(list, one)
		}
		c.List, c.Multi, c.Bare = list, true, bare
		return nil
	}
	var one T
	if ok, err := bareClaim(n, &one); ok || err != nil {
		c.List, c.Multi, c.Bare = []T{one}, false, []bool{true}
		return err
	}
	return &yaml.TypeError{Errors: []string{fmt.Sprintf("line %d: expected a mapping (one claim) or a list of mappings (several claims), got %s", n.Line, nodeKind(n))}}
}

func bareClaim[T any](n *yaml.Node, one *T) (bool, error) {
	m, isClaim := any(one).(*map[string]any)
	if !isClaim {
		return false, nil
	}
	var v any
	if err := n.Decode(&v); err != nil {
		return true, err
	}
	*m = map[string]any{ElementKey: v}
	return true, nil
}

func (c Claims[T]) MarshalJSON() ([]byte, error) {
	if c.Multi {
		if c.List == nil {
			return []byte("[]"), nil
		}
		return json.Marshal(c.List)
	}
	return json.Marshal(c.All()[0])
}

func scalarText(n *yaml.Node, what string) (string, error) {
	if n.ShortTag() != "!!str" {
		return "", &yaml.TypeError{Errors: []string{fmt.Sprintf("line %d: %s must be text, not %s; quote it if you mean the text", n.Line, what, nodeKind(n))}}
	}
	return n.Value, nil
}

func nodeKind(n *yaml.Node) string {
	switch n.Kind {
	case yaml.MappingNode:
		return "a mapping"
	case yaml.SequenceNode:
		return "a list"
	case yaml.ScalarNode:
		if n.ShortTag() == "!!null" {
			return "null"
		}
		return fmt.Sprintf("%q", n.Value)
	}
	return "another kind of value"
}

func (e *Expect) Count() int {
	if e == nil {
		return 0
	}
	n := len(e.Equal) + len(e.Present) + len(e.Absent) + len(e.Keys) + len(e.Length) + len(e.Unordered) + len(e.Matches) + len(e.Differs) + len(e.AtLeast) + len(e.AtMost)
	for _, v := range e.Contains {
		if texts, _, _, ok := ContainsTexts(v); ok {
			n += len(texts)
		} else {
			n++
		}
	}
	for _, v := range e.Excludes {
		if texts, _, ok := Exclusions(v); ok {
			n += len(texts)
		} else {
			n++
		}
	}
	for _, c := range e.Any {
		n += len(c.All())
	}
	for _, c := range e.None {
		n += len(c.All())
	}
	for _, c := range e.Counts {
		n += len(c.All())
	}
	return n
}

type StepRef struct {
	Spec, Scenario, Phase string
	Index                 int
}

type StepInfo struct {
	Kind                     string
	Destructive, FixedTarget bool
	StateCheck               bool
	NoStateChange            bool
	OutsideApp               bool
	OpensHandle, UsesHandle  bool
	HandleOptional           bool
	StartsSource             bool
	Accumulates              bool
	Targets, Shows           []string
	ExactTargets             []string
	Changes                  []Change
	Refs                     []string
	Data                     []string
	Problems                 []Problem
	Uses                     []string
	Features                 []string
	ShowsEntries             map[string]string
	Files                    map[string]FileRef
	Timeout                  time.Duration
	TimeoutFrom              string
}

type Change struct {
	Destructive, FixedTarget bool
	Targets, ExactTargets    []string
}

type PolicyEntry struct {
	Key, Rule, Use string
}

type Problem struct {
	Rule, Message, Path string
}

func SplitDo(do string) (driver, op string, ok bool) {
	driver, op, found := strings.Cut(do, ".")
	if !found || driver == "" || op == "" {
		return "", "", false
	}
	return driver, op, true
}
