package runner

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/duration"
	"proctor/internal/applogs"
	"proctor/internal/expr"
	"proctor/internal/integrity"
	"proctor/internal/model"
	"proctor/internal/parallel"
	"proctor/internal/toolpath"
)

type Result string

const (
	Pass   Result = "PASS"
	Fail   Result = "FAIL"
	Error  Result = "ERROR"
	NotRun Result = "NOT_RUN"

	CleanupNotNeeded Result = "NOT_NEEDED"
)

const (
	ReasonSetupFailed         = "setup_failed"
	ReasonEarlierStepFailed   = "earlier_step_failed"
	ReasonMissingSavedValue   = "missing_saved_value"
	ReasonEarlierStepErrored  = "earlier_step_errored"
	ReasonEnvironmentNotReady = "environment_not_ready"
	ReasonAborted             = "aborted"
	ReasonTrustViolation      = "trust_violation"
	ReasonAppLogs             = "app_logs"
	ReasonCleanupFailed       = "cleanup_failed"
	ReasonCleanupUnguarded    = "cleanup_unguarded"
	ReasonCleanupNotNeeded    = "cleanup_not_needed"
	ReasonInvariantError      = "invariant_error"
	ReasonLeftStateBehind     = "left_state_behind"
	ReasonHandleNotOpen       = "handle_not_open"
	ReasonHandleCloseFailed   = "handle_close_failed"
	ReasonInternal            = "internal"
	ReasonConfigurationError  = "configuration_error"
	ReasonNotStarted          = "not_started"
	ReasonSecretInTelemetry   = "secret_in_telemetry"
	ReasonSecretInAppLog      = "secret_in_app_log"
	ReasonSecretSentToFake    = "secret_sent_to_fake"
	ReasonSecretInStorage     = "secret_in_storage"
	ReasonDriverNotInBase     = "driver_not_in_base"
	ReasonDriverStopped       = "driver_stopped"
	ReasonOSNotListed         = "os_not_listed"
	ReasonUnfinished          = "unfinished"
	ReasonDownFailed          = "down_failed"
)

const (
	CauseUnexpectedResponse = "unexpected_response"
	CauseInvalidRequest     = protocol.CauseInvalidRequest
	CauseAppLogsUnreadable  = "app_logs_unreadable"
	CauseAppLogsUnparsed    = "app_logs_unparsed"
	CauseAppLogsUnmapped    = "app_logs_unmapped_level"
	CauseInterrupted        = "interrupted"
	CauseInternal           = "internal"
)

const (
	OriginOfficial = "official"
	OriginUnpinned = "unpinned"
)

const (
	PhaseSetup        = "setup"
	PhaseVerification = "verification"
	PhaseCleanup      = "cleanup"
	PhaseTeardown     = "teardown"
)

const redacted = "[redacted]"

const (
	defaultCallTimeout  = 10 * time.Second
	DefaultReadyTimeout = 30 * time.Second
	DefaultStartTimeout = 3 * time.Minute
	defaultEvery        = 500 * time.Millisecond
	defaultExcerpt      = 4096
	callMargin          = time.Second
	handleCloseWait     = defaultCallTimeout + callMargin
	readyPause          = 250 * time.Millisecond
	logLinesShown       = 50
	stderrKeep          = 64 << 10
)

var CoreVersion = "dev"

const ProtocolVersion = protocol.Version

type Assertion struct {
	Kind        string   `json:"kind"`
	Target      string   `json:"target,omitempty"`
	At          string   `json:"at,omitempty"`
	Claim       *int     `json:"claim,omitempty"`
	Expected    any      `json:"expected,omitempty"`
	ExpectedCut int      `json:"expected_cut,omitempty"`
	Actual      any      `json:"actual,omitempty"`
	ActualCut   int      `json:"actual_cut,omitempty"`
	Present     bool     `json:"present"`
	Result      Result   `json:"result"`
	Message     string   `json:"message,omitempty"`
	Response    string   `json:"response,omitempty"`
	CutAt       int      `json:"cut_at,omitempty"`
	Overflow    bool     `json:"overflow,omitempty"`
	Secrets     []string `json:"secrets,omitempty"`
	Redacted    []string `json:"redacted,omitempty"`
	Differences []string `json:"differences,omitempty"`
	InnerActual bool     `json:"-"`
	Elements    *int     `json:"-"`
	unjudged    string
	explain     explainer
}

const reportValueBytes = 64 << 10

func (a Assertion) MarshalJSON() ([]byte, error) {
	type plain Assertion
	p := plain(a)
	var err error
	if p.Expected, p.ExpectedCut, err = reportValue(a.Expected, a.ExpectedCut); err != nil {
		return nil, fmt.Errorf("expected: %w", err)
	}
	if p.Actual, p.ActualCut, err = reportValue(a.Actual, a.ActualCut); err != nil {
		return nil, fmt.Errorf("actual: %w", err)
	}
	return json.Marshal(p)
}

func ReportCut(v any, cut int) (int, error) {
	_, n, err := reportValue(v, cut)
	return n, err
}

func reportValue(v any, cut int) (any, int, error) {
	if v == nil || cut > 0 {
		return v, cut, nil
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, 0, err
	}
	b := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	if len(b) <= reportValueBytes {
		return v, 0, nil
	}
	n := reportValueBytes
	for n > 0 && !utf8.RuneStart(b[n]) {
		n--
	}
	if t, isText := v.(string); isText {
		return string(b[:n]), len(t), nil
	}
	return string(b[:n]), len(b), nil
}

func CutText(kept string) (string, bool) {
	if !strings.HasPrefix(kept, `"`) {
		return "", false
	}
	i := 1
	for i < len(kept) {
		n := 1
		if kept[i] == '\\' {
			n = 2
			if i+1 < len(kept) && kept[i+1] == 'u' {
				n = 6
			}
		}
		if i+n > len(kept) {
			break
		}
		i += n
	}
	var t string
	if err := json.Unmarshal([]byte(kept[:i]+`"`), &t); err != nil {
		return "", false
	}
	return t, true
}

func ShortCut(kept string, cut, limit int) string {
	t, isText := CutText(kept)
	if !isText {
		t = kept
	}
	n := min(limit, len(t))
	for n > 0 && n < len(t) && !utf8.RuneStart(t[n]) {
		n--
	}
	if isText {
		return fmt.Sprintf("%s… (%d bytes)", CompactJSON(t[:n]), cut)
	}
	return fmt.Sprintf("%s… (%d bytes of JSON)", t[:n], cut)
}

type Action struct {
	Driver         string `json:"driver"`
	Op             string `json:"op"`
	Identity       string `json:"identity,omitempty"`
	Variant        string `json:"variant,omitempty"`
	CredentialFrom string `json:"credential_from,omitempty"`
	As             string `json:"as,omitempty"`
	On             string `json:"on,omitempty"`
	Summary        string `json:"summary,omitempty"`
}

type Evidence struct {
	RequestExcerpt   string `json:"request_excerpt,omitempty"`
	ResponseExcerpt  string `json:"response_excerpt,omitempty"`
	DriverDurationMS int64  `json:"driver_duration_ms,omitempty"`
	Screenshot       string `json:"screenshot,omitempty"`
	ScreenshotError  string `json:"screenshot_error,omitempty"`
}

type StepResult struct {
	ID             string       `json:"id"`
	Case           string       `json:"case,omitempty"`
	Phase          string       `json:"phase"`
	Result         Result       `json:"result"`
	Reason         string       `json:"reason,omitempty"`
	Cause          string       `json:"cause,omitempty"`
	Message        string       `json:"message,omitempty"`
	Driver         string       `json:"driver,omitempty"`
	Origin         string       `json:"origin,omitempty"`
	Action         *Action      `json:"action,omitempty"`
	Evidence       *Evidence    `json:"evidence,omitempty"`
	DurationMS     float64      `json:"duration_ms,omitempty"`
	Samples        int          `json:"samples,omitempty"`
	SamplesSkipped int          `json:"samples_skipped,omitempty"`
	Notice         string       `json:"notice,omitempty"`
	WaitedMS       float64      `json:"waited_ms,omitempty"`
	Repetitions    []Repetition `json:"repetitions,omitempty"`
	Assertions     []Assertion  `json:"assertions,omitempty"`
	Saved          []string     `json:"saved,omitempty"`
	Implied        []Implied    `json:"-"`

	AfterSkippedAct bool `json:"after_skipped_act,omitempty"`

	rec   *stepRecord
	local *scrubber

	timing string
	window time.Duration
}

type ScenarioResult struct {
	Instance   int            `json:"instance,omitempty"`
	ID         string         `json:"id"`
	Name       string         `json:"name"`
	Spec       string         `json:"specification"`
	Table      string         `json:"table,omitempty"`
	Result     Result         `json:"result"`
	Reason     string         `json:"reason,omitempty"`
	Cause      string         `json:"cause,omitempty"`
	Message    string         `json:"message,omitempty"`
	Steps      []StepResult   `json:"steps"`
	DurationMS float64        `json:"duration_ms"`
	Handles    []HandleRecord `json:"handles,omitempty"`
	AppLogs    *AppLogResult  `json:"app_logs,omitempty"`
	TimeNow    string         `json:"time_now,omitempty"`

	FirstFailure   string            `json:"first_failure,omitempty"`
	Cleanup        Result            `json:"cleanup,omitempty"`
	CleanupFailure string            `json:"cleanup_failure,omitempty"`
	Transcript     *TranscriptResult `json:"transcript,omitempty"`
	ApprovedLog    *TranscriptResult `json:"approved_log,omitempty"`

	LeftStateBehind []StepResult `json:"left_state_behind,omitempty"`
	InvariantErrors []StepResult `json:"invariant_errors,omitempty"`
	DirtySince      string       `json:"dirty_since,omitempty"`

	InvariantsRan    bool         `json:"-"`
	FailedInvariants []StepResult `json:"-"`

	rec      *scenarioRecord
	logRec   *logRecord
	logVars  *scenarioRecord
	vars     expr.Vars
	tableKey string
}

const AppLogCheck = "app-logs"

type AppLogResult struct {
	Check           string           `json:"check"`
	Result          Result           `json:"result"`
	Cause           string           `json:"cause,omitempty"`
	Message         string           `json:"message,omitempty"`
	Note            string           `json:"note,omitempty"`
	LinesRead       int              `json:"lines_read"`
	LinesParsed     int              `json:"lines_parsed"`
	UnparsedCount   int              `json:"unparsed_count"`
	FirstUnparsed   string           `json:"first_unparsed,omitempty"`
	UnmappedCount   int              `json:"unmapped_count"`
	UnmappedLevel   string           `json:"unmapped_level,omitempty"`
	FirstUnmapped   string           `json:"first_unmapped,omitempty"`
	Unexpected      []AppLogLine     `json:"unexpected,omitempty"`
	UnexpectedCount int              `json:"unexpected_count"`
	Expected        []AppLogExpected `json:"expected,omitempty"`
	SecretLines     int              `json:"secret_lines,omitempty"`
	Secrets         []string         `json:"secrets,omitempty"`

	window []string
	kept   bool
}

type AppLogLine struct {
	Level   string `json:"level"`
	Message string `json:"message"`
	Time    string `json:"time,omitempty"`
	Line    string `json:"line"`
}

type AppLogExpected struct {
	Level   string `json:"level"`
	Message any    `json:"message"`
	Count   *int   `json:"count,omitempty"`
	Seen    int    `json:"seen"`
	Result  Result `json:"result"`
	Problem string `json:"problem,omitempty"`
}

type TableRow struct {
	Case   string   `json:"case"`
	Cells  []string `json:"cells"`
	Result Result   `json:"result"`
	Reason string   `json:"reason,omitempty"`
}

type TableResult struct {
	Instance    int               `json:"instance,omitempty"`
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Spec        string            `json:"specification"`
	Columns     []string          `json:"columns"`
	Rows        []TableRow        `json:"rows"`
	Result      Result            `json:"result"`
	Reason      string            `json:"reason,omitempty"`
	AppLogs     *AppLogResult     `json:"app_logs,omitempty"`
	ApprovedLog *TranscriptResult `json:"approved_log,omitempty"`

	key    string
	logRec *logRecord
}

type Summary struct {
	Scenarios  int `json:"scenarios"`
	Passed     int `json:"passed"`
	Failed     int `json:"failed"`
	Errors     int `json:"errors"`
	NotRun     int `json:"not_run"`
	Assertions int `json:"assertions"`

	PlainScenarios      Counts   `json:"plain_scenarios"`
	TableCases          Counts   `json:"table_cases"`
	Steps               Counts   `json:"steps"`
	FailedIDs           []string `json:"failed_ids"`
	ErroredIDs          []string `json:"errored_ids"`
	IntegrityViolations []string `json:"integrity_violations"`
	ProtectedChanges    *int     `json:"protected_changes,omitempty"`

	PassesWithHelp []PassWithHelp `json:"passes_with_help,omitempty"`
}

type Counts struct {
	Total  int `json:"total"`
	Passed int `json:"passed"`
	Failed int `json:"failed"`
	Errors int `json:"errors"`
	NotRun int `json:"not_run"`
}

func (c *Counts) add(r Result) {
	c.Total++
	switch r {
	case Pass:
		c.Passed++
	case Fail:
		c.Failed++
	case Error:
		c.Errors++
	default:
		c.NotRun++
	}
}

type Proof struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

func (p Proof) Failed() bool {
	return p.Status != protocol.ProofProven && !p.Unproven()
}

func (p Proof) Unproven() bool {
	return p.Status == protocol.ProofUnproven
}

type DriverInfo struct {
	Instance         int             `json:"instance,omitempty"`
	Name             string          `json:"name"`
	Official         string          `json:"official"`
	Command          []string        `json:"command,omitempty"`
	Image            string          `json:"image,omitempty"`
	SourceCommit     string          `json:"source_commit,omitempty"`
	Platform         string          `json:"platform,omitempty"`
	HostProgram      string          `json:"host_program,omitempty"`
	CheckoutDiffers  string          `json:"checkout_differs,omitempty"`
	Version          string          `json:"version"`
	Origin           string          `json:"origin"`
	SHA256           string          `json:"sha256,omitempty"`
	StartMS          int64           `json:"start_ms"`
	Proofs           []Proof         `json:"proofs,omitempty"`
	Stderr           string          `json:"stderr,omitempty"`
	StderrDropped    int64           `json:"stderr_dropped_bytes,omitempty"`
	Restarts         []DriverRestart `json:"restarts,omitempty"`
	StoppedAtEnd     string          `json:"stopped_at_end,omitempty"`
	ShutdownProblems []string        `json:"shutdown_problems,omitempty"`
}

type Selection struct {
	Only        []string `json:"only,omitempty"`
	RerunFailed string   `json:"rerun_failed,omitempty"`
	Selected    int      `json:"selected"`
	Total       int      `json:"total"`
}

type Outcome struct {
	RunID      string           `json:"run_id"`
	Aborted    bool             `json:"aborted,omitempty"`
	Target     string           `json:"target"`
	Readiness  string           `json:"readiness,omitempty"`
	Violations []string         `json:"violations,omitempty"`
	Identity   *IdentityCheck   `json:"identity_check,omitempty"`
	Drivers    []DriverInfo     `json:"drivers,omitempty"`
	Scenarios  []ScenarioResult `json:"scenarios"`
	Tables     []TableResult    `json:"tables,omitempty"`
	Summary    Summary          `json:"summary"`
	ExitCode   int              `json:"exit_code"`
	Result     string           `json:"result"`
	Reason     string           `json:"reason,omitempty"`
	Received   string           `json:"received,omitempty"`
	Selection  *Selection       `json:"selection,omitempty"`
	DirtyStart []StepResult     `json:"dirty_at_start,omitempty"`
	LogSecrets *LogSecrets      `json:"app_log_secrets,omitempty"`
	Fixtures   []FixtureRun     `json:"fixtures,omitempty"`
}

type LogSecrets struct {
	Result    Result   `json:"result"`
	LinesRead int      `json:"lines_read"`
	Lines     int      `json:"lines"`
	Secrets   []string `json:"secrets,omitempty"`
	Message   string   `json:"message,omitempty"`
	Note      string   `json:"note,omitempty"`
}

const (
	ExitError     = 2
	ExitInvalid   = 3
	ExitIntegrity = 4
)

var identityKeys = map[string]bool{"id": true, "user_id": true}

type SetupError struct {
	ExitCode    int
	Msgs        []string
	Interrupted bool
}

func (e *SetupError) Error() string { return strings.Join(e.Msgs, "; ") }

func startError(ctx context.Context, err error) error {
	se := asSetup(err)
	if errors.Is(ctx.Err(), context.Canceled) && se.ExitCode == ExitError {
		return &SetupError{ExitCode: ExitError, Msgs: []string{"interrupted while the drivers started"}, Interrupted: true}
	}
	return se
}
func InterruptedChecking() *SetupError {
	return &SetupError{ExitCode: ExitError, Msgs: []string{"interrupted while the steps were checked"}, Interrupted: true}
}


type problems struct {
	code  int
	msgs  []string
	codes []int
}

func (p *problems) add(code int, format string, args ...any) {
	if code > p.code {
		p.code = code
	}
	p.msgs = append(p.msgs, fmt.Sprintf(format, args...))
	p.codes = append(p.codes, code)
}

func (p *problems) err(s *scrubber) error {
	if len(p.msgs) == 0 {
		return nil
	}
	msgs := make([]string, len(p.msgs))
	for i, m := range p.msgs {
		msgs[i] = s.clean(m)
	}
	return &SetupError{ExitCode: p.code, Msgs: msgs}
}

type SpecFile struct {
	Path string
	Spec *model.Spec
}

type Options struct {
	CallTimeout   time.Duration
	ReadyTimeout  time.Duration
	Env           *BindingEnv
	Authoritative bool
	DriverDir     string
	RepoDir       string
	DriverFolders map[string]string
	DriverCommit  string
	InImages      bool
	Homes         *DriverHomes
	StartTimeout  time.Duration
	fixedStart    bool
	Checkout      string
	ProtectedRoot string
	Withheld      map[string]string
	Described     map[model.StepRef]model.StepInfo
	Subset        bool
	Whole         []SpecFile
	Progress      func(Progress)
	RunID         string
	Received      ReceivedWriter
	Instance      *model.Instance
	Placed        map[string]bool
	Instances     int
	Queue         *Queue
	Scrub         *SharedScrub
	Scans         *SharedScans
	Screenshots   string
	KeepFacts     bool
	Implications  []model.Implication
	Derived       bool
}

type Progress struct {
	Index, Total int
	ID           string
	Table        string
	Done         bool
	Result       Result
	Cleanup      Result
	Elapsed      time.Duration
	Reason       string
	Scenario     *ScenarioResult
}

func DefaultCallTimeout(maxCall time.Duration) time.Duration {
	return min(defaultCallTimeout, maxCall)
}

func (o Options) withDefaults(cfg *model.Config) (Options, error) {
	var tl *model.TimeLimits
	if cfg != nil {
		tl = cfg.TimeLimits
	}
	limit, err := tl.MaxCallLimit()
	if err != nil {
		limit = model.DefaultMaxCall
	}
	o.CallTimeout = DefaultCallTimeout(limit)
	if o.Instance == nil {
		in := model.NewInstance(cfg.InstancePrefix(), 1)
		o.Instance = &in
	}
	if o.DriverDir == "" {
		dir, err := toolpath.OwnFolder()
		if err != nil {
			return o, fmt.Errorf("cannot find the folder of the proctor program: %v", err)
		}
		o.DriverDir = dir
	}
	abs, err := filepath.Abs(o.DriverDir)
	if err != nil {
		return o, fmt.Errorf("driver folder %s: %v", o.DriverDir, err)
	}
	o.DriverDir = abs
	if o.RepoDir != "" {
		if o.RepoDir, err = filepath.Abs(o.RepoDir); err != nil {
			return o, fmt.Errorf("repository folder: %v", err)
		}
	}
	return o, nil
}

type Runner struct {
	cfg       *model.Config
	specs     []SpecFile
	b         *model.Binding
	opt       Options
	sess      *session
	creds     map[string]protocol.Credential
	secrets   map[string]string
	values    map[string]string
	redactJS  map[string]bool
	headers   map[string]bool
	scrub     *scrubber
	info      map[model.StepRef]model.StepInfo
	guards    map[model.StepRef][]model.StepRef
	checked   map[string]string
	logs      applogs.Source
	logRules  applogs.Rules
	logLoose  bool
	logOTel   bool
	logJudged applogs.Mark
	logWait   time.Duration
	logFile   string
	logSeen   int
	logMoved  bool
	logHeld   *heldLog
	at        string
	atStep    string
	runID     string
	queue     *Queue
	ran       []SpecFile
	stopped   string
	stopMsg   string
	shown     []Progress

	failingInv map[string]bool
	invOutside bool
	ownDir     string
	fix        *fixtureState
	fixCreds   map[string]model.CredentialSource
	implying   []model.Implication
}

func credKey(identity, variant string) string { return identity + "\x00" + variant }

func New(ctx context.Context, cfg *model.Config, specs []SpecFile, b *model.Binding, opt Options) (*Runner, error) {
	opt, err := opt.withDefaults(cfg)
	if err != nil {
		return nil, asSetup(err)
	}
	if b == nil {
		return nil, &SetupError{ExitCode: ExitInvalid, Msgs: []string{"a binding is required to run specifications"}}
	}
	own := ""
	if opt.Instance.Dir == "" && usesInstanceDir(cfg, specs) {
		if own, err = makeInstanceDir(opt.Checkout); err != nil {
			return nil, &SetupError{ExitCode: ExitError, Msgs: []string{fmt.Sprintf("${%s}: this run starts no instance, so Proctor makes a folder for it, and couldn't: %v", expr.InstanceDir, err)}}
		}
		in := *opt.Instance
		in.Dir = own
		opt.Instance = &in
	}
	r, err := newRunner(ctx, cfg, specs, b, opt)
	if err != nil {
		if own != "" {
			_ = os.RemoveAll(own)
		}
		return nil, err
	}
	r.ownDir = own
	return r, nil
}

func newRunner(ctx context.Context, cfg *model.Config, specs []SpecFile, b *model.Binding, opt Options) (*Runner, error) {
	var err error
	q := opt.Queue
	if q == nil {
		units := make([][]SpecFile, len(specs))
		for i, f := range specs {
			units[i] = []SpecFile{f}
		}
		q = NewQueue(nil, units, nil, 1)
	}
	r := &Runner{cfg: cfg, specs: specs, queue: q, b: b, opt: opt, creds: map[string]protocol.Credential{}, secrets: map[string]string{},
		values: map[string]string{}, redactJS: jsonPathSet(cfg.Redaction), scrub: &scrubber{}, fixCreds: cfg.FixtureCredentials()}
	if opt.Scrub != nil {
		r.scrub = opt.Scrub.s
	}
	r.headers = cfg.Redaction.HeaderNames()
	var probs problems
	r.loadCredentials(&probs)
	if err := probs.err(r.scrub); err != nil {
		return nil, err
	}
	sess, err := openSession(ctx, cfg, b, opt, r.scrub)
	if err != nil {
		return nil, startError(ctx, err)
	}
	r.sess = sess
	r.knowBound()
	if cfg.AppLogs != nil && b.AppLogs != nil {
		var src applogs.Source = applogs.File{Path: b.AppLogs.File}
		what := "the application's log"
		r.logFile = b.AppLogs.File
		if b.AppLogs.OTel != "" {
			src, r.logOTel = applogs.OTel{Endpoint: b.AppLogs.OTel}, true
			what = "the logs the application exports to " + b.AppLogs.OTel
		}
		if _, err := src.Mark(ctx); err != nil {
			sess.close()
			return nil, &SetupError{ExitCode: ExitError, Msgs: []string{r.scrub.clean(fmt.Sprintf("app_logs: cannot read %s: %v", what, err))}}
		}
		r.logs = src
		r.logWait = cfg.AppLogs.FlushWaitFor(r.logOTel)
		r.logRules = applogs.Rules{Format: cfg.AppLogs.FormatName(), Levels: cfg.AppLogs.EffectiveLevels(), LevelField: cfg.AppLogs.LevelKey(),
			MessageField: cfg.AppLogs.MessageKey(), Numbers: cfg.AppLogs.NumberLevels()}
		r.logLoose = cfg.AppLogs.UnparsedAllowed()
	}
	judged, unrun := wholeTables(specs, opt.Whole)
	infos := opt.Described
	if infos == nil {
		infos, err = sess.describe(ctx, append(slices.Clone(specs), unrun...))
		if err == nil {
			err = sess.describeInvariants(ctx, cfg, infos)
		}
		if err == nil {
			err = sess.describeFixtures(ctx, cfg, infos)
		}
		if err != nil {
			sess.close()
			return nil, startError(ctx, err)
		}
	}
	guards, err := checkDescribed(ctx, cfg, judged, infos, sess.entries(), opt.Subset, opt.Derived, &probs)
	if err != nil {
		sess.close()
		return nil, err
	}
	if err := probs.err(r.scrub); err != nil {
		sess.close()
		return nil, err
	}
	r.info, r.guards = infos, guards
	r.invOutside = len(cfg.Invariants) > 0
	for i := range cfg.Invariants {
		if !infos[model.InvariantRef(i)].OutsideApp {
			r.invOutside = false
		}
	}
	r.checked = map[string]string{}
	for _, in := range infos {
		for _, f := range in.Files {
			r.checked[f.Path] = f.SHA256
		}
	}
	return r, nil
}

func checkDescribed(ctx context.Context, cfg *model.Config, specs []integrity.SpecFile, infos map[model.StepRef]model.StepInfo, entries map[string][]model.PolicyEntry, subset, derived bool, probs *problems) (map[model.StepRef][]model.StepRef, error) {
	rep := &integrity.Report{Config: cfg, Subset: subset, Specs: specs}
	if rep.ApplyStepInfo(ctx, infos, entries) != nil {
		return nil, InterruptedChecking()
	}
	for _, f := range rep.Findings {
		if derived && f.Rule == integrity.StateCheckRule {
			continue
		}
		code := ExitInvalid
		if f.Kind == integrity.Violation {
			code = ExitIntegrity
		}
		probs.add(code, "%s: %s", f.Rule, strings.TrimPrefix(f.Path+": ", ": ")+f.Message)
	}
	return rep.CleanupGuards, nil
}

func CheckCredentials(cfg *model.Config, b *model.Binding, env *BindingEnv) *SetupError {
	r := &Runner{cfg: cfg, b: b, opt: Options{Env: env}, creds: map[string]protocol.Credential{}, secrets: map[string]string{},
		values: map[string]string{}, scrub: &scrubber{}}
	var probs problems
	r.loadCredentials(&probs)
	if err := probs.err(r.scrub); err != nil {
		return asSetup(err)
	}
	return nil
}

func (r *Runner) loadCredentials(probs *problems) {
	bad := func(format string, args ...any) { probs.add(ExitInvalid, format, args...) }
	cfg, b := r.cfg, r.b
	names := r.opt.Env.Names(b)
	holder := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(b.Identities)) {
		id, ok := cfg.Identities[name]
		if !ok {
			bad("binding: identity %q is not declared in proctor.yaml", name)
			continue
		}
		if id.Minted {
			bad("binding: identity %q is minted, so its credential comes from the save that names it in credential_for, not from the binding; remove it from the binding (AUTH-08)", name)
			continue
		}
		for _, v := range slices.Sorted(maps.Keys(b.Identities[name].Variants)) {
			if !slices.Contains(id.Variants, v) && !slices.Contains(id.AcceptedVariants, v) {
				bad("binding: identity %q: credential variant %q is not declared in proctor.yaml", name, v)
			}
		}
		for _, k := range slices.Sorted(maps.Keys(b.Identities[name].Values)) {
			if !expr.VarName(k) {
				bad("binding: identity %q: value name %q must be letters, digits and _", name, k)
				continue
			}
			v := b.Identities[name].Values[k]
			r.values[name+"."+k] = v
			if !identityKeys[k] {
				continue
			}
			if other, taken := holder[k+"\x00"+v]; taken {
				bad("binding: identities %q and %q have the same %s value; each identity needs its own, or a scenario that keeps one user from another's data tests a user against themselves (AUTH-03)", other, name, k)
				continue
			}
			holder[k+"\x00"+v] = name
		}
	}
	for _, ref := range r.usedValues() {
		v, ok := b.Identities[ref[0]].Values[ref[1]]
		switch {
		case !ok:
			bad("binding: identity %q has no value %q, which a step uses as ${%s.%s}; add it under the identity's values (AUTH-03)", ref[0], ref[1], ref[0], ref[1])
		case strings.TrimSpace(v) == "":
			bad("binding: identity %q: value %q, which a step uses as ${%s.%s}, is empty; give it a value (AUTH-03)", ref[0], ref[1], ref[0], ref[1])
		}
	}
	owner := map[string]string{}
	load := func(who, key string, env model.EnvRef, scheme, prefix, identity, variant string) {
		tok, ok := r.opt.Env.Lookup(env.Name)
		switch {
		case !ok || tok == "":
			bad("%s: %s; set it to the credential, on one line (AUTH-03)", who, names.notSet(env, inBinding(env)))
		case strings.ContainsAny(tok, "\r\n"):
			bad("%s: the value in %s contains a line break; set it to the credential, on one line (AUTH-03)", who, names.variable(env))
		case owner[prefix+tok] != "":
			bad("%s and %s send the same credential; each identity and credential variant needs its own (AUTH-03)", owner[prefix+tok], who)
		default:
			owner[prefix+tok] = who
			r.creds[key] = protocol.Credential{Identity: identity, Variant: variant, Scheme: scheme, Value: tok}
			r.scrub.know(tok, "the credential of "+who)
		}
	}
	idents, variants := r.usedIdentities()
	for _, name := range idents {
		it, ok := cfg.Identities[name]
		if !ok {
			bad("identity %q is used by a step but not declared in proctor.yaml", name)
			continue
		}
		switch it.Type {
		case "none":
		case "bearer":
			if it.Minted {
				continue
			}
			bi := b.Identities[name]
			if ic := cfg.IdentityCheck; ic != nil {
				v, ok := bi.Values[model.IdentityCheckValue]
				switch {
				case !ok:
					bad("binding: identity %q has no value %s, which identity_check compares with the user ID that %s answers (AUTH-04); add it under the identity's values", name, model.IdentityCheckValue, ic.Path)
				case strings.TrimSpace(v) == "":
					bad("binding: identity %q: value %s, which identity_check compares with the user ID that %s answers, is empty; give it the ID of the user whose token the identity sends (AUTH-04)", name, model.IdentityCheckValue, ic.Path)
				}
			}
			if bi.TokenEnv == "" {
				bad("binding: identity %q (bearer) needs token_env", name)
				continue
			}
			load(fmt.Sprintf("identity %q", name), credKey(name, ""), model.TokenEnvRef(name, bi.TokenEnv), protocol.SchemeBearer, "Bearer ", name, "")
		}
	}
	for _, iv := range variants {
		if _, ok := cfg.Identities[iv[0]]; !ok {
			continue
		}
		bv, ok := b.Identities[iv[0]].Variants[iv[1]]
		who := fmt.Sprintf("identity %q variant %q", iv[0], iv[1])
		switch {
		case !ok || (bv.TokenEnv == "") == (bv.HeaderEnv == ""):
			bad("binding: identity %q needs exactly one of variants.%s.token_env or variants.%s.header_env", iv[0], iv[1], iv[1])
		case bv.TokenEnv != "":
			load(who, credKey(iv[0], iv[1]), model.VariantTokenEnvRef(iv[0], iv[1], bv.TokenEnv), protocol.SchemeBearer, "Bearer ", iv[0], iv[1])
		default:
			load(who, credKey(iv[0], iv[1]), model.VariantHeaderEnvRef(iv[0], iv[1], bv.HeaderEnv), protocol.SchemeHeader, "", iv[0], iv[1])
		}
	}
	for _, name := range slices.Sorted(maps.Keys(b.Secrets)) {
		if !slices.Contains(cfg.Secrets, name) {
			bad("binding: secret %q is not declared in proctor.yaml", name)
		}
	}
	for _, name := range r.usedSecrets() {
		if !slices.Contains(cfg.Secrets, name) {
			bad("secret %q is used by a step but not declared in proctor.yaml", name)
			continue
		}
		bs, ok := b.Secrets[name]
		if !ok || bs.Env == "" {
			bad("binding: secret %q needs env", name)
			continue
		}
		v, ok := r.opt.Env.Lookup(bs.Env)
		if !ok || v == "" {
			ref := model.SecretEnvRef(name, bs.Env)
			bad("secret %q: %s", name, names.notSet(ref, inBinding(ref)))
			continue
		}
		r.secrets["secret."+name] = v
		r.scrub.know(v, fmt.Sprintf("secret %q", name))
	}
}

func (r *Runner) knowBound() {
	lookup := func(env string) string {
		if env == "" {
			return ""
		}
		v, ok := r.opt.Env.Lookup(env)
		if !ok || strings.ContainsAny(v, "\r\n") {
			return ""
		}
		return v
	}
	for _, name := range slices.Sorted(maps.Keys(r.b.Identities)) {
		if _, ok := r.cfg.Identities[name]; !ok {
			continue
		}
		bi := r.b.Identities[name]
		if v := lookup(bi.TokenEnv); v != "" {
			r.scrub.know(v, fmt.Sprintf("the credential of identity %q", name))
		}
		for _, vn := range slices.Sorted(maps.Keys(bi.Variants)) {
			who := fmt.Sprintf("the credential of identity %q variant %q", name, vn)
			for _, env := range []string{bi.Variants[vn].TokenEnv, bi.Variants[vn].HeaderEnv} {
				if v := lookup(env); v != "" {
					r.scrub.know(v, who)
				}
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(r.b.Secrets)) {
		if !slices.Contains(r.cfg.Secrets, name) {
			continue
		}
		if v := lookup(r.b.Secrets[name].Env); v != "" {
			r.scrub.know(v, fmt.Sprintf("secret %q", name))
		}
	}
}

func allSteps(sc model.Scenario) []model.Step {
	return append(append(append(append([]model.Step{}, sc.Setup...), sc.Steps...), sc.Cleanup...), sc.Teardown...)
}

func (r *Runner) usedSteps() []model.Step {
	var steps []model.Step
	for _, f := range r.specs {
		if f.Spec == nil {
			continue
		}
		for _, sc := range f.Spec.Scenarios {
			steps = append(steps, allSteps(sc)...)
		}
	}
	return append(append(steps, r.cfg.Invariants...), r.cfg.Fixtures.List()...)
}

func (r *Runner) usedIdentities() (idents []string, variants [][2]string) {
	seenI, seenV := map[string]bool{}, map[[2]string]bool{}
	for _, st := range r.usedSteps() {
		if st.Identity == "" {
			continue
		}
		seenI[st.Identity] = true
		if st.Variant != "" {
			seenV[[2]string{st.Identity, st.Variant}] = true
		}
	}
	idents = slices.Sorted(maps.Keys(seenI))
	for v := range seenV {
		variants = append(variants, v)
	}
	sort.Slice(variants, func(i, j int) bool {
		return variants[i][0]+"\x00"+variants[i][1] < variants[j][0]+"\x00"+variants[j][1]
	})
	return idents, variants
}

func (r *Runner) usedValues() [][2]string {
	seen := map[[2]string]bool{}
	for _, st := range r.usedSteps() {
		for _, v := range []any{st.With, st.Expect, st.ExpectOneOf, st.Retry} {
			for _, n := range refsIn(v) {
				i := strings.LastIndexByte(n, '.')
				if i <= 0 || i == len(n)-1 || n == expr.RunID || expr.IsSecret(n) {
					continue
				}
				if _, declared := r.cfg.Identities[n[:i]]; declared {
					seen[[2]string{n[:i], n[i+1:]}] = true
				}
			}
		}
	}
	out := make([][2]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool { return out[i][0]+"\x00"+out[i][1] < out[j][0]+"\x00"+out[j][1] })
	return out
}

func (r *Runner) usedSecrets() []string {
	seen := map[string]bool{}
	for _, st := range r.usedSteps() {
		for _, v := range []any{st.With, st.Expect, st.ExpectOneOf, st.Retry} {
			for _, n := range refsIn(v) {
				if expr.IsSecret(n) {
					seen[expr.SecretName(n)] = true
				}
				if h, err := expr.ParseHMAC(n); err == nil && expr.IsHMAC(n) {
					seen[h.Secret] = true
				}
			}
		}
	}
	return slices.Sorted(maps.Keys(seen))
}

func NewRunID() string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func (r *Runner) Close() {
	if r.sess != nil {
		r.sess.close()
	}
	if r.ownDir != "" {
		_ = os.RemoveAll(r.ownDir)
		r.ownDir = ""
	}
}

func (r *Runner) Run(ctx context.Context) *Outcome {
	runID := r.opt.RunID
	if runID == "" {
		runID = NewRunID()
	}
	r.runID = runID
	out := &Outcome{Target: r.b.Environment, RunID: runID}
	stopAll := ""
	notReady := func() string {
		if ctx.Err() != nil {
			return ReasonAborted
		}
		return ReasonEnvironmentNotReady
	}
	if msg := r.waitReady(ctx); msg != "" {
		stopAll = notReady()
		out.Readiness = "not ready: " + msg
	} else {
		out.Readiness = "ready"
		v, msg := r.prove(ctx)
		switch {
		case msg != "":
			stopAll = notReady()
			out.Readiness = "not ready: " + msg
		case len(v) > 0:
			stopAll = ReasonTrustViolation
			out.Violations = v
		}
	}
	if r.cfg.IdentityCheck != nil {
		if stopAll != "" {
			out.Identity = r.identityCheckNotRun(stopAll)
		} else {
			out.Identity = r.checkIdentities(ctx)
			if res := out.Identity.Result; res == Fail || res == Error {
				stopAll = ReasonIdentityCheckFailed
			}
		}
	}
	total := r.queue.Total()
	stopAll = r.runFixtures(ctx, out.RunID, total, stopAll)
	dirty := ""
	if stopAll == "" && ctx.Err() == nil {
		failed, errored := r.checkInvariants(ctx, out.RunID)
		out.DirtyStart = failed
		switch {
		case len(errored) > 0:
			stopAll = ReasonInvariantError
		case len(failed) > 0:
			dirty = DirtyAtStart
		}
	}
	groups := map[string]*tableGroup{}
	next := r.order(func() bool { return stopAll != "" })
	for {
		f, ok := next()
		if !ok {
			break
		}
		r.ran = append(r.ran, f)
		if f.Spec == nil {
			continue
		}
		p := f.Path
		var table *tableWindow
		lastOfGroup := map[string]int{}
		for i, sc := range f.Spec.Scenarios {
			if sc.Case != nil {
				lastOfGroup[sc.Case.GroupKey] = i
			}
		}
		for i, sc := range f.Spec.Scenarios {
			n := r.queue.start()
			tableLabel := ""
			if sc.Case != nil {
				tableLabel = sc.Case.Label()
			}
			at := sc.ID
			if tableLabel != "" {
				at = tableLabel + "/" + sc.ID
			}
			if stopAll == "" && ctx.Err() == nil {
				stopAll = r.refreshFixtures(ctx, at, n-1, total, table)
			}
			began := time.Now()
			r.progress(Progress{Index: n, Total: total, ID: sc.ID, Table: tableLabel})
			r.at, r.atStep = at, ""
			r.implying = r.implicationsFor(sc)
			switch {
			case stopAll != "":
			case sameTable(f.Spec.Scenarios, i, i-1):
				r.reviveInTable(ctx, r.at, table)
			default:
				r.revive(ctx, r.at)
			}
			ran := false
			res := guarded(p, sc, func() (res ScenarioResult) {
				switch {
				case stopAll != "":
					res = notRunScenario(p, sc, stopAll)
					if stopAll == ReasonEnvironmentNotReady {
						res.Message = out.Readiness
					}
				case ctx.Err() != nil:
					res = notRunScenario(p, sc, ReasonAborted)
				case !sc.RunsOn(runtime.GOOS):
					res = notRunScenario(p, sc, ReasonOSNotListed)
					res.Message = osMessage(sc)
				case r.withheld(sc) != "":
					res = notRunScenario(p, sc, r.withheld(sc))
				case r.stoppedDriver(sc) != nil:
					res = notRunScenario(p, sc, ReasonDriverStopped)
					for k := range res.Steps {
						res.Steps[k].Message = stoppedMessage(r.stoppedDriver(sc))
					}
				case sc.Case != nil:
					key := p + "\x00" + sc.Case.GroupKey
					if groups[key] == nil {
						groups[key] = &tableGroup{}
					}
					if table == nil && r.logs != nil {
						table = &tableWindow{w: r.openLogs(ctx)}
					}
					res = r.tableCase(ctx, p, sc, out.RunID, groups[key], lastOfGroup[sc.Case.GroupKey] == i)
					ran = true
				default:
					w := r.openLogs(ctx)
					res = r.scenario(ctx, p, sc, out.RunID)
					if w != nil {
						res.AppLogs = r.closeLogs(ctx, w, sc.ExpectLogs, res.vars, unranStep([]ScenarioResult{res}), sc.ApprovedLogWanted())
						applyLogs(res.AppLogs, &res.Result, &res.Reason, &res.Cause)
					}
					res.vars = nil
					if sc.ApprovedLogWanted() {
						res.logRec = newLogRecord(res.AppLogs)
					}
					ran = true
				}
				return res
			})
			r.fixtureNotice(&res)
			if sc.Case != nil && !ran && lastOfGroup[sc.Case.GroupKey] == i && len(sc.Teardown) > 0 {
				r.unranTeardown(ctx, p, sc, &res, groups[p+"\x00"+sc.Case.GroupKey], stopAll == "" || stopAll == ReasonFixtureRefreshFailed)
			}
			if ran && ctx.Err() == nil && len(r.cfg.Invariants) > 0 {
				if sameTable(f.Spec.Scenarios, i, i+1) {
					r.reviveInTable(ctx, "invariants after "+r.at, table)
				} else {
					r.revive(ctx, "invariants after "+r.at)
				}
				if table != nil && !r.invOutside {
					r.pauseLogs(ctx, table.w)
				}
				dirty = r.afterScenario(ctx, &res, out.RunID, dirty)
				switch {
				case r.invOutside:
				case table != nil:
					r.resumeLogs(ctx, table.w)
				case r.logs != nil:
					r.flushLogs(ctx)
				}
			}
			elapsed := time.Since(began)
			if ran {
				res.DurationMS = millis(elapsed)
			}
			out.add(p, sc, res)
			done := Progress{Index: n, Total: total, ID: sc.ID, Table: tableLabel, Done: true, Result: res.Result, Cleanup: res.Cleanup, Elapsed: elapsed, Scenario: r.failure(res)}
			if res.Result == NotRun {
				done.Reason = res.Reason
			}
			if table == nil {
				r.shown = append(r.shown, done)
				r.progress(done)
				continue
			}
			table.rows = append(table.rows, len(out.Scenarios)-1)
			table.done = append(table.done, done)
			if next := i + 1; next < len(f.Spec.Scenarios) && f.Spec.Scenarios[next].Case != nil && f.Spec.Scenarios[next].Case.Key == sc.Case.Key {
				continue
			}
			closing := time.Now()
			al := r.closeLogs(ctx, table.w, sc.ExpectLogs, r.tableLogVars(p, sc, out.RunID, groups[p+"\x00"+sc.Case.GroupKey]), unranStep(out.Scenarios[table.rows[0]:]), sc.ApprovedLogWanted())
			if last := &out.Scenarios[len(out.Scenarios)-1]; last.Result != NotRun {
				last.DurationMS += millis(time.Since(closing))
			}
			out.applyTableLogs(p, sc.Case.Key, table.rows, al)
			if sc.ApprovedLogWanted() {
				out.keepTableLog(p, sc.Case.Key, table.rows, al)
			}
			for j, ev := range table.done {
				ev.Result = out.Scenarios[table.rows[j]].Result
				ev.Scenario = r.failure(out.Scenarios[table.rows[j]])
				if ev.Result != NotRun {
					ev.Reason = ""
				}
				r.shown = append(r.shown, ev)
				r.progress(ev)
			}
			table = nil
		}
	}
	out.Aborted = ctx.Err() != nil
	r.stopped = stopAll
	if stopAll == ReasonEnvironmentNotReady {
		r.stopMsg = out.Readiness
	}
	r.fixtureOutcome(out)
	r.noteRestarts(out)
	r.sess.close()
	out.Drivers = r.sess.infos()
	out.checkStarted(r.ran)
	out.LogSecrets = r.scanWholeLog()
	return out
}

func (r *Runner) Settle(out *Outcome) {
	own := ownResults(out)
	r.applyTranscripts(out)
	r.applyApprovedLogs(out, own)
	r.scanLogAgain(out)
	for i, ev := range r.shown {
		if i < len(own) && out.Scenarios[i].Result != own[i] {
			ev.Result, ev.Reason, ev.Scenario = out.Scenarios[i].Result, out.Scenarios[i].Reason, r.failure(out.Scenarios[i])
			r.progress(ev)
		}
	}
	out.finish()
	r.scrubOutcome(out)
	out.Summary.IntegrityViolations = append([]string{}, out.Violations...)
}

func (r *Runner) withheld(sc model.Scenario) string {
	for _, st := range allSteps(sc) {
		if name, _, ok := model.SplitDo(st.Do); ok && r.opt.Withheld[name] != "" {
			return r.opt.Withheld[name]
		}
	}
	return ""
}

func (o *Outcome) add(p string, sc model.Scenario, res ScenarioResult) {
	if sc.Case != nil {
		res.Table, res.tableKey = sc.Case.Label(), sc.Case.Key
		for i := range res.Steps {
			res.Steps[i].Case = sc.ID
		}
		o.addTableRow(p, sc, res)
	}
	o.Scenarios = append(o.Scenarios, res)
}

func resultKey(spec, table, id string) string { return spec + "\x00" + table + "\x00" + id }

func (r *Runner) order(stopped func() bool) func() (SpecFile, bool) {
	pending := append([]SpecFile{}, r.queue.First...)
	last := false
	return func() (SpecFile, bool) {
		for len(pending) == 0 {
			if last {
				return SpecFile{}, false
			}
			var u []SpecFile
			ok := false
			if !stopped() {
				u, ok = r.queue.take()
			}
			if !ok {
				pending, last = append(pending, r.queue.Last...), true
				continue
			}
			pending = append(pending, u...)
		}
		f := pending[0]
		pending = pending[1:]
		return f, true
	}
}

func (r *Runner) Ran() []SpecFile { return r.ran }

func (r *Runner) Stopped() (reason, message string) {
	if r.stopped != "" && r.fix != nil && r.fix.notice != "" {
		return r.stopped, r.fix.notice
	}
	return r.stopped, r.stopMsg
}

func (o *Outcome) checkStarted(specs []SpecFile) {
	have := map[string]int{}
	for _, res := range o.Scenarios {
		have[resultKey(res.Spec, res.tableKey, res.ID)]++
	}
	for _, f := range specs {
		if f.Spec == nil {
			continue
		}
		for _, sc := range f.Spec.Scenarios {
			what, table := "scenario "+sc.ID, ""
			if sc.Case != nil {
				what, table = "table "+sc.Case.Label()+" case "+sc.ID, sc.Case.Key
			}
			if k := resultKey(f.Path, table, sc.ID); have[k] > 0 {
				have[k]--
				continue
			}
			o.add(f.Path, sc, notRunScenario(f.Path, sc, ReasonNotStarted))
			o.Violations = append(o.Violations, fmt.Sprintf("INT-03: %s: %s has no result: it never started, so it is NOT_RUN with reason %s; this is a bug in Proctor, so report it with the run's report", f.Path, what, ReasonNotStarted))
		}
	}
}

func NotStarted(specs []SpecFile, reason string, violations []string) *Outcome {
	out := &Outcome{Scenarios: []ScenarioResult{}, Violations: violations}
	if reason != "" {
		for _, f := range specs {
			if f.Spec == nil {
				continue
			}
			for _, sc := range f.Spec.Scenarios {
				out.add(f.Path, sc, notRunScenario(f.Path, sc, reason))
			}
		}
	}
	out.summarize()
	out.Summary.IntegrityViolations = append([]string{}, violations...)
	return out
}

func (r *Runner) progress(p Progress) {
	if r.opt.Progress != nil {
		r.opt.Progress(p)
	}
}

func (r *Runner) runScope(p, runID string) string {
	if r.opt.Placed[p] {
		return runID + "i" + model.InstanceNumber(r.opt.Instance.Index)
	}
	return runID
}

func (r *Runner) baseVars(runID string) expr.Vars {
	vars := expr.Vars{expr.RunID: runID, expr.TimeKey: expr.NewInstant(time.Now())}
	for k, v := range r.opt.Instance.Values() {
		vars[k] = v
	}
	for k, v := range r.secrets {
		vars[k] = v
	}
	for k, v := range r.values {
		vars[k] = v
	}
	r.fixtureVars(vars)
	return vars
}

func (r *Runner) waitReady(ctx context.Context) string {
	rctx, cancel := context.WithTimeout(ctx, r.opt.ReadyTimeout)
	defer cancel()
	waiting, stopWaiting := context.WithCancel(rctx)
	defer stopWaiting()
	hosts := r.sess.ordered()
	unready := make([]string, len(hosts))
	var (
		asking sync.WaitGroup
		caught parallel.FirstPanic
	)
	for i, h := range hosts {
		asking.Go(func() {
			defer caught.Catch()
			if unready[i] = r.readyWithin(ctx, rctx, waiting, h); unready[i] != "" {
				stopWaiting()
			}
		})
	}
	asking.Wait()
	caught.Raise()
	unready = slices.DeleteFunc(unready, func(msg string) bool { return msg == "" })
	if ctx.Err() != nil && len(unready) > 0 {
		return unready[0]
	}
	return strings.Join(unready, "; ")
}

func (r *Runner) readyHost(ctx context.Context, h *host) string {
	rctx, cancel := context.WithTimeout(ctx, r.opt.ReadyTimeout)
	defer cancel()
	return r.readyWithin(ctx, rctx, rctx, h)
}

func (r *Runner) readyWithin(ctx, rctx, waiting context.Context, h *host) string {
	last := "no answer"
	for {
		var res protocol.ReadyResult
		cctx, ccancel := context.WithTimeout(rctx, r.opt.CallTimeout+callMargin)
		err := r.sess.withStderr(h.client, h.client.Call(cctx, protocol.MethodReady, protocol.Empty{}, &res))
		ccancel()
		if err == nil && res.Ready {
			return ""
		}
		if err != nil {
			pe := asProtocolError(err)
			switch {
			case pe.Data.Lasting:
				return fmt.Sprintf("driver %s: %s; not retried, because waiting won't fix it", h.name, pe.Message)
			case pe.Data.Cause == protocol.CauseNotConfigured:
				return fmt.Sprintf("driver %s: not_configured: %s; not retried, because waiting won't fix how the driver was configured", h.name, pe.Message)
			case rctx.Err() != nil && ctx.Err() == nil:
				return fmt.Sprintf("driver %s: not ready after %s, the --ready-timeout: %s", h.name, duration.Format(r.opt.ReadyTimeout), last)
			case brokenClient(err):
				return fmt.Sprintf("driver %s: %s", h.name, pe.Message)
			}
			last = pe.Data.Cause + ": " + pe.Message
		} else {
			if res.Lasting {
				return fmt.Sprintf("driver %s: %s; not retried, because waiting won't fix it", h.name, res.Detail)
			}
			last = res.Detail
			if last == "" {
				last = "the driver reports it isn't ready"
			}
		}
		select {
		case <-waiting.Done():
			switch {
			case ctx.Err() != nil:
				return fmt.Sprintf("driver %s: the run was interrupted while waiting: %s", h.name, last)
			case rctx.Err() != nil:
				return fmt.Sprintf("driver %s: not ready after %s, the --ready-timeout: %s", h.name, duration.Format(r.opt.ReadyTimeout), last)
			}
			return fmt.Sprintf("driver %s: not ready yet when another driver ended the wait: %s", h.name, last)
		case <-time.After(readyPause):
		}
	}
}

func (r *Runner) prove(ctx context.Context) ([]string, string) {
	var out []string
	for _, h := range r.sess.ordered() {
		proofs, violations, msg := r.proveHost(ctx, h)
		if msg != "" {
			return nil, msg
		}
		h.proofs = append(h.proofs, proofs...)
		out = append(out, violations...)
	}
	return out, ""
}

func (r *Runner) proveHost(ctx context.Context, h *host) ([]Proof, []string, string) {
	var res protocol.ProveResult
	cctx, cancel := context.WithTimeout(ctx, r.opt.CallTimeout+callMargin)
	err := r.sess.withStderr(h.client, h.client.Call(cctx, protocol.MethodProve, protocol.Empty{}, &res))
	cancel()
	if err != nil {
		pe := asProtocolError(err)
		return nil, nil, fmt.Sprintf("driver %s: proving its guarantees: %s: %s", h.name, pe.Data.Cause, pe.Message)
	}
	const shown = 50
	var proofs []Proof
	var out []string
	failed := 0
	for _, p := range res.Proofs {
		proof := Proof{Name: p.Name, Status: p.Status, Detail: p.Detail}
		proofs = append(proofs, proof)
		if !proof.Failed() {
			continue
		}
		failed++
		if failed > shown {
			continue
		}
		if p.Status == protocol.ProofFailed {
			out = append(out, fmt.Sprintf("driver %s: proof %s failed: %s", h.name, p.Name, p.Detail))
		} else {
			out = append(out, fmt.Sprintf("driver %s: proof %s has unknown status %q, counted as failed: %s", h.name, p.Name, p.Status, p.Detail))
		}
	}
	if failed > shown {
		out = append(out, fmt.Sprintf("driver %s: and %d more failed proofs", h.name, failed-shown))
	}
	if msg := r.containerIsolation(h.name, proofs); msg != "" {
		out = append(out, msg)
	}
	return proofs, out, ""
}

func (r *Runner) containerIsolation(name string, proofs []Proof) string {
	dc := r.cfg.Drivers[name]
	if !r.opt.Authoritative || dc.Repository() || dc.Official != officialCLI {
		return ""
	}
	conn, _ := r.sess.conns[name].(map[string]any)
	if _, ok := conn[cliContainerKey].(map[string]any); !ok {
		return ""
	}
	for _, p := range proofs {
		if p.Name == "sandbox" && p.Status == protocol.ProofProven {
			return ""
		}
	}
	return fmt.Sprintf("driver %s: MODE-06: in authoritative mode the binding's container must keep every cli command off the job's host, and the driver's proof sandbox isn't proven, so it doesn't; start the container unprivileged, in PID, IPC, network and UTS namespaces no other container shares, with no added capability, device or device rule, no unconfined security option and no mount of Docker's socket, or give drivers.%s.wrapper instead", name, name)
}

type tableGroup struct {
	ran       bool
	ok        bool
	failed    bool
	cause     string
	vars      expr.Vars
	setup     []StepResult
	rowFailed map[string]bool
}

func (r *Runner) teardown(ctx context.Context, p string, sc model.Scenario, res *ScenarioResult, g *tableGroup, hs *handleSet) {
	vars := expr.Vars{}
	maps.Copy(vars, g.vars)
	r.fixtureVars(vars)
	r.cleanupSteps(ctx, p, sc, res, PhaseTeardown, sc.Teardown, vars, hs, g.ok && !g.failed, g.setup)
}

func (r *Runner) unranTeardown(ctx context.Context, p string, sc model.Scenario, res *ScenarioResult, g *tableGroup, run bool) {
	kept := res.Steps[:0:0]
	for _, st := range res.Steps {
		if st.Phase != PhaseTeardown {
			kept = append(kept, st)
		}
	}
	res.Steps = kept
	if len(sc.Cleanup) == 0 {
		res.Cleanup, res.CleanupFailure = "", ""
	}
	if run && g != nil && g.ran {
		r.teardown(ctx, p, sc, res, g, newHandleSet())
		return
	}
	for _, st := range sc.Teardown {
		res.Steps = append(res.Steps, StepResult{ID: st.ID, Phase: PhaseTeardown, Result: NotRun, Reason: res.Reason})
	}
	if res.Cleanup == "" {
		res.Cleanup, res.CleanupFailure = NotRun, sc.Teardown[0].ID
	}
}

func (r *Runner) tableCase(ctx context.Context, p string, sc model.Scenario, runID string, g *tableGroup, last bool) ScenarioResult {
	hs := newHandleSet()
	res, vars := r.tableCaseSteps(ctx, p, sc, runID, g, hs)
	cleanVars := vars
	if cleanVars == nil {
		cleanVars = expr.Vars{}
		maps.Copy(cleanVars, g.vars)
		addUUIDs(cleanVars, rowUUIDs(sc))
		r.fixtureVars(cleanVars)
	}
	if g.rowFailed == nil {
		g.rowFailed = map[string]bool{}
	}
	r.cleanup(ctx, p, sc, &res, cleanVars, hs, g.ok && !g.rowFailed[sc.Case.Key], g.setup)
	if last {
		r.teardown(ctx, p, sc, &res, g, hs)
	}
	res.Handles = r.closeHandles(ctx, hs)
	noteFailedCloses(&res)
	if res.Result != Pass {
		g.rowFailed[sc.Case.Key] = true
		g.failed = true
	}
	noteTime(&res, sc, g.vars)
	r.recordTranscript(&res, sc, g.setup, vars)
	r.keepLogVars(&res, sc, vars)
	return res
}

func (r *Runner) tableCaseSteps(ctx context.Context, p string, sc model.Scenario, runID string, g *tableGroup, hs *handleSet) (ScenarioResult, expr.Vars) {
	res := ScenarioResult{ID: sc.ID, Name: sc.Name, Spec: p, Result: Pass}
	keep := r.keepsFacts(sc)
	if !g.ran {
		g.ran, g.ok = true, true
		g.vars = r.baseVars(r.runScope(p, runID) + "-" + sc.Case.RunScope)
		addUUIDs(g.vars, tableUUIDs(sc))
		for i, st := range sc.Setup {
			if !g.ok {
				res.Steps = append(res.Steps, StepResult{ID: st.ID, Phase: PhaseSetup, Result: NotRun, Reason: ReasonSetupFailed})
				continue
			}
			sr := interrupted(r.step(ctx, stepRef(p, sc.ID, PhaseSetup, i), st, recording(StepResult{ID: st.ID, Phase: PhaseSetup}, keep), g.vars, hs))
			if sr.Result != Pass {
				sr.Result, sr.Reason = Error, ReasonSetupFailed
				g.ok, g.cause = false, sr.Cause
			}
			res.Steps = append(res.Steps, sr)
		}
		g.setup = setupResults(res.Steps)
	}
	if !g.ok {
		res.Result, res.Reason, res.Cause = NotRun, ReasonSetupFailed, g.cause
		for _, st := range sc.Steps {
			res.Steps = append(res.Steps, StepResult{ID: st.ID, Phase: PhaseVerification, Result: NotRun, Reason: ReasonSetupFailed})
		}
		return res, nil
	}
	addUUIDs(g.vars, tableUUIDs(sc))
	vars := expr.Vars{}
	maps.Copy(vars, g.vars)
	addUUIDs(vars, rowUUIDs(sc))
	r.fixtureVars(vars)
	stop, failed, skippedAct := "", false, false
	for i, st := range sc.Steps {
		if stop != "" {
			res.Steps = append(res.Steps, StepResult{ID: st.ID, Phase: PhaseVerification, Result: NotRun, Reason: stop})
			continue
		}
		if failed {
			if reason, msg := r.afterFailure(p, sc.ID, i, st, vars, hs); reason != "" {
				skippedAct = skippedAct || !r.observes(p, sc.ID, i) && !r.computes(p, sc.ID, i)
				res.Steps = append(res.Steps, StepResult{ID: st.ID, Phase: PhaseVerification, Result: NotRun, Reason: reason, Message: msg})
				continue
			}
		}
		if ctx.Err() != nil {
			stop = ReasonAborted
			if !failed {
				res.Result, res.Reason, res.Cause = Error, ReasonAborted, CauseInterrupted
			}
			res.Steps = append(res.Steps, StepResult{ID: st.ID, Phase: PhaseVerification, Result: NotRun, Reason: stop})
			continue
		}
		sr := interrupted(r.step(ctx, stepRef(p, sc.ID, PhaseVerification, i), st, recording(StepResult{ID: st.ID, Phase: PhaseVerification, AfterSkippedAct: skippedAct}, keep), vars, hs))
		switch sr.Result {
		case Fail:
			noteFailure(&res, sr)
			res.Result, failed = Fail, true
		case Error:
			if !failed {
				res.Result, res.Cause = Error, sr.Cause
				if sr.Reason == ReasonAborted {
					res.Reason = ReasonAborted
				}
			}
			stop = ReasonEarlierStepErrored
		}
		res.Steps = append(res.Steps, sr)
	}
	return res, vars
}

func (r *Runner) scenario(ctx context.Context, p string, sc model.Scenario, runID string) ScenarioResult {
	res := ScenarioResult{ID: sc.ID, Name: sc.Name, Spec: p, Result: Pass}
	vars := r.baseVars(r.runScope(p, runID) + "-" + sc.ID)
	addUUIDs(vars, scenarioUUIDs(sc))
	hs := newHandleSet()
	keep := r.keepsFacts(sc)
	stop, failed, skippedAct := "", false, false
	run := func(i int, st model.Step, phase string) {
		if stop != "" {
			res.Steps = append(res.Steps, StepResult{ID: st.ID, Phase: phase, Result: NotRun, Reason: stop})
			return
		}
		if failed {
			if reason, msg := r.afterFailure(p, sc.ID, i, st, vars, hs); reason != "" {
				skippedAct = skippedAct || !r.observes(p, sc.ID, i) && !r.computes(p, sc.ID, i)
				res.Steps = append(res.Steps, StepResult{ID: st.ID, Phase: phase, Result: NotRun, Reason: reason, Message: msg})
				return
			}
		}
		if ctx.Err() != nil {
			stop = ReasonAborted
			if !failed {
				res.Result, res.Reason, res.Cause = Error, ReasonAborted, CauseInterrupted
			}
			res.Steps = append(res.Steps, StepResult{ID: st.ID, Phase: phase, Result: NotRun, Reason: stop})
			return
		}
		sr := interrupted(r.step(ctx, stepRef(p, sc.ID, phase, i), st, recording(StepResult{ID: st.ID, Phase: phase, AfterSkippedAct: skippedAct}, keep), vars, hs))
		switch {
		case phase == PhaseSetup && sr.Result != Pass:
			sr.Result, sr.Reason = Error, ReasonSetupFailed
			res.Result, res.Reason, res.Cause = Error, ReasonSetupFailed, sr.Cause
			stop = ReasonSetupFailed
		case sr.Result == Fail:
			noteFailure(&res, sr)
			res.Result, failed = Fail, true
		case sr.Result == Error:
			if !failed {
				res.Result, res.Cause = Error, sr.Cause
				if sr.Reason == ReasonAborted {
					res.Reason = ReasonAborted
				}
			}
			stop = ReasonEarlierStepErrored
		}
		res.Steps = append(res.Steps, sr)
	}
	for i, st := range sc.Setup {
		run(i, st, PhaseSetup)
	}
	for i, st := range sc.Steps {
		run(i, st, PhaseVerification)
	}
	r.cleanup(ctx, p, sc, &res, vars, hs, true, nil)
	res.Handles = r.closeHandles(ctx, hs)
	noteFailedCloses(&res)
	noteTime(&res, sc, vars)
	r.recordTranscript(&res, sc, setupResults(res.Steps), vars)
	r.keepLogVars(&res, sc, vars)
	res.vars = vars
	return res
}

func (r *Runner) tableLogVars(p string, sc model.Scenario, runID string, g *tableGroup) expr.Vars {
	if g != nil && g.vars != nil {
		return g.vars
	}
	vars := r.baseVars(r.runScope(p, runID) + "-" + sc.Case.RunScope)
	addUUIDs(vars, tableUUIDs(sc))
	return vars
}

func stepRef(p, scenario, phase string, i int) model.StepRef {
	if phase == PhaseVerification {
		phase = "steps"
	}
	return model.StepRef{Spec: p, Scenario: scenario, Phase: phase, Index: i}
}

func (r *Runner) observes(p, scenario string, i int) bool {
	in, ok := r.info[model.StepRef{Spec: p, Scenario: scenario, Phase: "steps", Index: i}]
	return ok && in.Kind == protocol.KindObserve
}

func (r *Runner) computes(p, scenario string, i int) bool {
	in, ok := r.info[model.StepRef{Spec: p, Scenario: scenario, Phase: "steps", Index: i}]
	return ok && in.Kind == protocol.KindCompute
}

func noteFailure(res *ScenarioResult, sr StepResult) {
	if res.FirstFailure == "" {
		res.FirstFailure = sr.ID
	}
}

func (r *Runner) afterFailure(p, scenario string, i int, st model.Step, vars expr.Vars, hs *handleSet) (string, string) {
	if !r.observes(p, scenario, i) {
		return ReasonEarlierStepFailed, ""
	}
	if st.On != "" && hs.open[st.On] == nil {
		return ReasonEarlierStepFailed, fmt.Sprintf("on %q: the handle isn't open, because an earlier step failed or didn't run", st.On)
	}
	return missingSaved(st, vars, r.credentialSource(p, scenario, st))
}

func missingSaved(st model.Step, vars expr.Vars, cred string) (string, string) {
	var missing []string
	for _, v := range []any{st.With, st.Expect, st.ExpectOneOf, st.Retry} {
		for _, name := range refsIn(v) {
			ref := "${" + name + "}"
			if _, set := vars[name]; expr.VarName(name) && !set && !slices.Contains(missing, ref) {
				missing = append(missing, ref)
			}
		}
	}
	if _, set := vars[cred]; cred != "" && !set {
		if len(missing) > 0 {
			return ReasonMissingSavedValue, fmt.Sprintf("%s and the credential of identity %q (${%s}) weren't saved, because an earlier step failed or didn't run", strings.Join(missing, ", "), st.Identity, cred)
		}
		return ReasonMissingSavedValue, fmt.Sprintf("the credential of identity %q, saved as ${%s}, wasn't saved, because an earlier step failed or didn't run", st.Identity, cred)
	}
	switch len(missing) {
	case 0:
		return "", ""
	case 1:
		return ReasonMissingSavedValue, missing[0] + " wasn't saved, because an earlier step failed or didn't run"
	}
	return ReasonMissingSavedValue, strings.Join(missing, ", ") + " weren't saved, because an earlier step failed or didn't run"
}

func interrupted(sr StepResult) StepResult {
	if sr.Result == Error && sr.Reason == ReasonAborted {
		sr.Cause = CauseInterrupted
	}
	return sr
}

func guarded(p string, sc model.Scenario, f func() ScenarioResult) (res ScenarioResult) {
	defer func() {
		if v := recover(); v != nil {
			res = ScenarioResult{ID: sc.ID, Name: sc.Name, Spec: p, Result: Error, Reason: ReasonInternal, Cause: CauseInternal,
				Message: "Proctor failed internally (a panic, recovered): " + fmt.Sprint(v), Steps: []StepResult{}}
		}
	}()
	return f()
}

func notRunScenario(p string, sc model.Scenario, reason string) ScenarioResult {
	res := ScenarioResult{ID: sc.ID, Name: sc.Name, Spec: p, Result: NotRun, Reason: reason}
	for _, st := range sc.Setup {
		res.Steps = append(res.Steps, StepResult{ID: st.ID, Phase: PhaseSetup, Result: NotRun, Reason: reason})
	}
	for _, st := range sc.Steps {
		res.Steps = append(res.Steps, StepResult{ID: st.ID, Phase: PhaseVerification, Result: NotRun, Reason: reason})
	}
	for _, st := range sc.Cleanup {
		res.Steps = append(res.Steps, StepResult{ID: st.ID, Phase: PhaseCleanup, Result: NotRun, Reason: reason})
	}
	if sc.Case != nil && sc.Case.Last {
		for _, st := range sc.Teardown {
			res.Steps = append(res.Steps, StepResult{ID: st.ID, Phase: PhaseTeardown, Result: NotRun, Reason: reason})
		}
	}
	switch {
	case len(sc.Cleanup) > 0:
		res.Cleanup, res.CleanupFailure = NotRun, sc.Cleanup[0].ID
	case sc.Case != nil && sc.Case.Last && len(sc.Teardown) > 0:
		res.Cleanup, res.CleanupFailure = NotRun, sc.Teardown[0].ID
	}
	return res
}

func (r *Runner) cleanup(ctx context.Context, p string, sc model.Scenario, res *ScenarioResult, vars expr.Vars, hs *handleSet, earlierPassed bool, shared []StepResult) {
	r.cleanupSteps(ctx, p, sc, res, PhaseCleanup, sc.Cleanup, vars, hs, earlierPassed, shared)
}

func (r *Runner) cleanupSteps(ctx context.Context, p string, sc model.Scenario, res *ScenarioResult, phase string, steps []model.Step, vars expr.Vars, hs *handleSet, earlierPassed bool, shared []StepResult) {
	if len(steps) == 0 {
		return
	}
	keep := r.keepsFacts(sc)
	clean := earlierPassed
	passed := map[string]bool{}
	ran := ranSteps{}
	for _, sr := range shared {
		passed[sr.ID] = sr.Result == Pass
		ran.add(sr)
	}
	for _, sr := range res.Steps {
		if sr.Result != Pass && sr.Reason != ReasonCleanupNotNeeded {
			clean = false
		}
		passed[sr.ID] = sr.Result == Pass
		if sr.Phase != PhaseSetup || len(shared) == 0 {
			ran.add(sr)
		}
	}
	before := res.Cleanup
	if before == "" {
		res.Cleanup = Pass
	}
	cause := ""
	needed := false
	for i, st := range steps {
		sr := StepResult{ID: st.ID, Phase: phase}
		reason, msg := r.cleanupBlocked(p, sc, phase, i, st, vars, hs, clean, ran)
		notNeeded := ctx.Err() == nil && st.UnlessPassedName() != "" && passed[st.UnlessPassedName()]
		needed = needed || !notNeeded
		switch {
		case ctx.Err() != nil:
			sr.Result, sr.Reason, sr.Message = NotRun, ReasonAborted, "the run was interrupted, which stops the drivers, so nothing was sent; what the scenario created may remain"
		case notNeeded:
			sr.Result, sr.Reason, sr.Message = NotRun, ReasonCleanupNotNeeded, fmt.Sprintf("unless_passed %q: that step passed, so this cleanup step wasn't needed and nothing was sent", st.UnlessPassedName())
			res.Steps = append(res.Steps, sr)
			continue
		case reason != "":
			sr.Result, sr.Reason, sr.Message = NotRun, reason, msg
		default:
			sr = interrupted(r.step(ctx, stepRef(p, sc.ID, phase, i), st, recording(sr, keep), vars, hs))
		}
		ran.add(sr)
		if sr.Result != Pass {
			clean = false
			if res.CleanupFailure == "" {
				res.CleanupFailure, cause = st.ID, sr.Cause
			}
			if tableRank[sr.Result] > tableRank[res.Cleanup] {
				res.Cleanup = sr.Result
			}
		}
		res.Steps = append(res.Steps, sr)
	}
	switch {
	case !needed && before == "":
		res.Cleanup = CleanupNotNeeded
	case needed && res.Cleanup == CleanupNotNeeded:
		res.Cleanup = Pass
	}
	switch {
	case res.Result != Pass || res.Cleanup == Pass || res.Cleanup == CleanupNotNeeded:
	case ctx.Err() != nil:
		res.Result, res.Reason, res.Cause = Error, ReasonAborted, CauseInterrupted
	default:
		res.Result, res.Reason, res.Cause = Error, ReasonCleanupFailed, cause
	}
}

func (r *Runner) cleanupBlocked(p string, sc model.Scenario, phase string, i int, st model.Step, vars expr.Vars, hs *handleSet, clean bool, ran ranSteps) (string, string) {
	if st.On != "" && hs.open[st.On] == nil {
		return ReasonHandleNotOpen, fmt.Sprintf("on %q: the handle isn't open, because the step that opens it failed or didn't run, so nothing was sent", st.On)
	}
	if reason, msg := missingSaved(st, vars, r.credentialSource(p, sc.ID, st)); reason != "" {
		return reason, msg + "; nothing was sent"
	}
	ref := model.StepRef{Spec: p, Scenario: sc.ID, Phase: phase, Index: i}
	in, known := r.info[ref]
	if clean || !integrity.CleanupNeedsGuard(&sc, phase, i, in, known) {
		return "", ""
	}
	const head = "this step acts destructively on a fixed target, which EXE-09 accepted only because an earlier step guards it"
	guards := r.guards[ref]
	if len(guards) == 0 {
		return ReasonCleanupUnguarded, head + "; an earlier step (in a table, also one of an earlier row) didn't pass, or an earlier row's handle didn't close, so the guard isn't proven for this run and nothing was sent; to send it whatever happens, target ${run.id} or a value saved earlier in the scenario"
	}
	var names, failed, notRun []string
	held := false
	for _, g := range guards {
		name := ran.name(sc, g)
		names = append(names, name)
		res, known := ran.result(sc, g)
		switch {
		case !known:
			return ReasonCleanupUnguarded, fmt.Sprintf("%s, step %s among them; an earlier step of the table didn't pass, or an earlier row's handle didn't close, so the guard isn't proven for this run and nothing was sent. A guard in an earlier row counts only when every earlier step of the table passed and every earlier row's handles closed; to send it whatever happens, target ${run.id} or a value saved earlier, or waive EXE-09 with the reason it's safe, which weakens the check", head, name)
		case res == Pass:
			held = true
		case res == NotRun:
			notRun = append(notRun, name)
		default:
			failed = append(failed, name)
		}
	}
	if held && len(failed) == 0 {
		return "", ""
	}
	const tail = ". It is sent when one of the steps that guard it passes and none fails; to send it whatever happens, target ${run.id} or a value saved earlier in the scenario, or waive EXE-09 with the reason it's safe, which weakens the check"
	switch {
	case len(names) == 1 && len(failed) > 0:
		return ReasonCleanupUnguarded, fmt.Sprintf("%s; its guard, step %s, didn't pass, so the target may hold data that isn't the test's, and nothing was sent%s", head, names[0], tail)
	case len(failed) > 0:
		return ReasonCleanupUnguarded, fmt.Sprintf("%s; of its guards (%s), %s didn't pass, so the target may hold data that isn't the test's, and nothing was sent%s", head, strings.Join(names, ", "), strings.Join(failed, " and "), tail)
	case len(names) == 1:
		return ReasonCleanupUnguarded, fmt.Sprintf("%s; its guard, step %s, didn't run, since an earlier step didn't pass, so the target wasn't checked in this run, and nothing was sent%s", head, names[0], tail)
	}
	return ReasonCleanupUnguarded, fmt.Sprintf("%s; its guards (%s) didn't run, since an earlier step didn't pass, so the target wasn't checked in this run, and nothing was sent%s", head, strings.Join(notRun, ", "), tail)
}

type ranKey struct {
	phase string
	index int
}

type ranSteps struct {
	results map[ranKey]Result
	ids     map[ranKey]string
	count   map[string]int
}

func (rs *ranSteps) add(sr StepResult) {
	if rs.results == nil {
		rs.results, rs.ids, rs.count = map[ranKey]Result{}, map[ranKey]string{}, map[string]int{}
	}
	phase := stepRef("", "", sr.Phase, 0).Phase
	k := ranKey{phase, rs.count[phase]}
	rs.count[phase]++
	rs.results[k], rs.ids[k] = sr.Result, sr.ID
}

func (rs ranSteps) result(sc model.Scenario, g model.StepRef) (Result, bool) {
	if g.Scenario != sc.ID && g.Phase != PhaseSetup {
		return "", false
	}
	res, ok := rs.results[ranKey{g.Phase, g.Index}]
	if !ok {
		return NotRun, true
	}
	return res, true
}

func (rs ranSteps) name(sc model.Scenario, g model.StepRef) string {
	var st []model.Step
	switch g.Phase {
	case PhaseSetup:
		st = sc.Setup
	case PhaseCleanup:
		st = sc.Cleanup
	default:
		st = sc.Steps
	}
	switch {
	case g.Index >= len(st):
	case g.Scenario == sc.ID || g.Phase == PhaseSetup:
		return st[g.Index].ID
	case sc.Case != nil && sc.Case.Multi || g.Phase == PhaseCleanup && sc.Case != nil:
		return fmt.Sprintf("%s of row %s", st[g.Index].ID, g.Scenario)
	}
	return fmt.Sprintf("%s[%d] of row %s", g.Phase, g.Index, g.Scenario)
}

var tableRank = map[Result]int{Pass: 0, NotRun: 1, Error: 2, Fail: 3}

func (o *Outcome) addTableRow(p string, sc model.Scenario, res ScenarioResult) {
	var t *TableResult
	for i := range o.Tables {
		if o.Tables[i].key == sc.Case.Key && o.Tables[i].Spec == p {
			t = &o.Tables[i]
		}
	}
	if t == nil {
		o.Tables = append(o.Tables, TableResult{ID: sc.Case.Label(), Name: sc.Name, Spec: p,
			Columns: sc.Case.Columns, Result: Pass, key: sc.Case.Key})
		t = &o.Tables[len(o.Tables)-1]
	}
	t.Rows = append(t.Rows, TableRow{Case: sc.ID, Cells: sc.Case.Cells, Result: res.Result})
	result := res.Result
	if res.Reason == ReasonSetupFailed {
		result = Error
		t.Reason = ReasonSetupFailed
	}
	if tableRank[result] > tableRank[t.Result] {
		t.Result = result
	}
}

func (o *Outcome) summarize() {
	s := &o.Summary
	s.FailedIDs, s.ErroredIDs, s.IntegrityViolations = []string{}, []string{}, []string{}
	for _, sc := range o.Scenarios {
		s.Scenarios++
		switch sc.Result {
		case Pass:
			s.Passed++
		case Fail:
			s.Failed++
		case Error:
			s.Errors++
		default:
			s.NotRun++
		}
		id := sc.ID
		if sc.Table != "" {
			id = sc.Table + "/" + sc.ID
			s.TableCases.add(sc.Result)
		} else {
			s.PlainScenarios.add(sc.Result)
		}
		switch sc.Result {
		case Fail:
			s.FailedIDs = append(s.FailedIDs, id)
		case Error:
			s.ErroredIDs = append(s.ErroredIDs, id)
		}
		for _, st := range sc.Steps {
			s.Assertions += len(st.Assertions)
			s.Steps.add(st.Result)
		}
	}
	s.PassesWithHelp = passesWithHelp(o.Scenarios, func(sc ScenarioResult) bool { return sc.Result == Pass })
}

func (o *Outcome) finish() {
	o.summarize()
	s := &o.Summary
	switch {
	case len(o.Violations) > 0:
		o.ExitCode, o.Result = ExitIntegrity, "integrity_violation"
	case o.Identity != nil && o.Identity.Result == Fail:
		o.ExitCode, o.Result = ExitInvalid, "invalid"
	case s.Failed > 0 || o.LogSecrets.failed():
		o.ExitCode, o.Result = 1, "failed"
	case s.Errors > 0 || s.NotRun > 0 || s.Scenarios == 0 || o.Aborted || o.LogSecrets.errored():
		o.ExitCode, o.Result = ExitError, "error"
	default:
		o.ExitCode, o.Result = 0, "passed"
	}
}

func OnlyScenarios(specs []SpecFile, want map[string]bool) []SpecFile {
	var out []SpecFile
	for _, f := range specs {
		cp := *f.Spec
		cp.Scenarios = nil
		for _, sc := range f.Spec.Scenarios {
			if want[sc.ID] {
				cp.Scenarios = append(cp.Scenarios, sc)
			}
		}
		if len(cp.Scenarios) > 0 {
			out = append(out, SpecFile{Path: f.Path, Spec: &cp})
		}
	}
	return out
}
