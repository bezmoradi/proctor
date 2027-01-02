package runner

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/plural"
	"github.com/bezmoradi/proctor/protocol/refs"
	"github.com/bezmoradi/proctor/protocol/schema"
	"proctor/internal/applogs"
	"proctor/internal/expr"
	"proctor/internal/integrity"
	"proctor/internal/lifecycle"
	"proctor/internal/model"
	"proctor/internal/parallel"
	"proctor/internal/runlog"
	"proctor/internal/transcript"
)

//go:embed official.sum
var officialSum string

var (
	officialName = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)
	sumHex       = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

type host struct {
	name      string
	official  string
	mode      string
	repo      bool
	command   []string
	image     string
	folder    string
	rel       string
	docker    string
	container string
	commit    string
	platform  string
	declared  map[string]string
	scans     scanMemory
	shared    *scanMemory
	tmp       string
	home      string
	ownHomes  *DriverHomes
	hostProg  string
	startMS   int64
	path      string
	sha       string
	origin    string
	client    *protocol.Client
	hello     protocol.HelloResult
	ops       map[string]protocol.Operation
	entries   map[string]protocol.PolicyEntry
	proofs    []Proof
	stderr    string
	dropped   int64
	closed    bool
	dead      bool
	further   bool

	policy, conn any
	secrets      protocol.Secrets
	deadBy       string
	deadLabel    string
	deadStep     string
	deadHandle   string
	stopped      string
	restarts     []DriverRestart
	saidBefore   []driverSaid
	shutdown     []string
}

type session struct {
	opt      Options
	hosts    map[string]*host
	scrub    *scrubber
	files    model.ProtectedFiles
	policies map[string]any
	conns    map[string]any
	secrets  map[string]protocol.Secrets
	bound    bool
	running  bool
}

func pins() (map[string]string, error) {
	out := map[string]string{}
	for i, line := range strings.Split(officialSum, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		f := strings.Fields(line)
		if len(f) != 2 || !sumHex.MatchString(f[0]) || !strings.HasPrefix(f[1], "proctor-driver-") {
			return nil, fmt.Errorf("the built-in official.sum line %d isn't \"<sha256>  proctor-driver-<name>\"; build proctor again with scripts/build.sh, or install a release (INT-17)", i+1)
		}
		if _, dup := out[f[1]]; dup {
			return nil, fmt.Errorf("the built-in official.sum lists %s twice; build proctor again with scripts/build.sh, or install a release (INT-17)", f[1])
		}
		out[f[1]] = f[0]
	}
	return out, nil
}

type hashed struct {
	fi  os.FileInfo
	sha string
}

var (
	hashedMu sync.Mutex
	hashedAt = map[string]hashed{}
)

func unchanged(was, now os.FileInfo) bool {
	wasChanged, known := changeTime(was)
	nowChanged, still := changeTime(now)
	return known && still && wasChanged == nowChanged && os.SameFile(was, now) && was.Size() == now.Size() && was.ModTime().Equal(now.ModTime())
}

func fileSHA(path string) (string, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() {
		return "", errors.New("not a regular file")
	}
	hashedMu.Lock()
	h, ok := hashedAt[path]
	hashedMu.Unlock()
	if ok && unchanged(h.fi, fi) {
		return h.sha, nil
	}
	began := time.Now()
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return "", err
	}
	sum := sha256.New()
	if _, err := io.Copy(sum, f); err != nil {
		return "", err
	}
	sha := hex.EncodeToString(sum.Sum(nil))
	if settledBefore(opened, began) {
		hashedMu.Lock()
		hashedAt[path] = hashed{fi: opened, sha: sha}
		hashedMu.Unlock()
	}
	return sha, nil
}

const coarsestTimestamp = 2 * time.Second

func settledBefore(fi os.FileInfo, began time.Time) bool {
	changed, known := changeTime(fi)
	if !known {
		return false
	}
	last := fi.ModTime()
	if c := time.Unix(0, changed); c.After(last) {
		last = c
	}
	return !began.Before(last.Add(coarsestTimestamp))
}

func WithoutDrivers(cfg *model.Config, names map[string]string) *model.Config {
	if cfg == nil || len(names) == 0 {
		return cfg
	}
	out := *cfg
	out.Drivers = map[string]model.DriverConfig{}
	for name, dc := range cfg.Drivers {
		if names[name] == "" {
			out.Drivers[name] = dc
		}
	}
	return &out
}

func driverEnv() []string {
	var env []string
	for _, k := range []string{"PATH", "HOME", "TMPDIR"} {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}

func resolveConnection(name string, conn map[string]any, names *EnvNames, probs *problems, s *scrubber) (any, protocol.Secrets) {
	secrets := protocol.Secrets{}
	if conn == nil {
		return nil, secrets
	}
	out := map[string]any{}
	for _, k := range slices.Sorted(maps.Keys(conn)) {
		if !strings.HasSuffix(k, "_env") {
			out[k] = conn[k]
		}
	}
	for _, k := range slices.Sorted(maps.Keys(conn)) {
		if !strings.HasSuffix(k, "_env") {
			continue
		}
		key := strings.TrimSuffix(k, "_env")
		env, ok := conn[k].(string)
		switch {
		case key == "":
			probs.add(ExitInvalid, "binding: drivers.%s: %q isn't a valid key; name the value before _env", name, k)
		case !ok || env == "":
			probs.add(ExitInvalid, "binding: drivers.%s.%s must name an environment variable", name, k)
		case out[key] != nil:
			probs.add(ExitInvalid, "binding: drivers.%s has both %s and %s; use one", name, key, k)
		default:
			v, ok := names.env.Lookup(env)
			if !ok || v == "" {
				probs.add(ExitInvalid, "binding: drivers.%s.%s: %s", name, k, names.notSet(model.DriverEnvRef(name, k, env), "it"))
				continue
			}
			secrets[key] = v
			s.know(v, fmt.Sprintf("the value of binding drivers.%s.%s", name, k))
		}
	}
	return out, secrets
}

func checkValue(sch any, v any) []string {
	if sch == nil {
		if v == nil {
			return nil
		}
		return []string{"$: the driver takes no value here; leave it out"}
	}
	return schema.Check(sch, v)
}

func openSession(ctx context.Context, cfg *model.Config, b *model.Binding, opt Options, s *scrubber) (*session, error) {
	sess, probs := planSession(ctx, cfg, b, opt, s, false)
	if err := probs.err(s); err != nil {
		sess.close()
		return nil, err
	}
	hosts := sess.ordered()
	found := make([]problems, len(hosts))
	parallel.Each(len(hosts), func(i int) {
		h := hosts[i]
		sec := sess.secrets[h.name]
		if sec == nil {
			sec = protocol.Secrets{}
		}
		sess.start(ctx, h, sess.policies[h.name], sess.conns[h.name], sec, &found[i])
	})
	for _, p := range found {
		probs.join(p)
	}
	if err := probs.err(s); err != nil {
		sess.close()
		return nil, err
	}
	return sess, nil
}

func Precheck(cfg *model.Config, opt Options) (violations, errs []string) {
	opt, err := opt.withDefaults(cfg)
	if err != nil {
		return nil, nil
	}
	s := &scrubber{}
	_, probs := planSession(context.Background(), cfg, nil, opt, s, true)
	for i, m := range probs.msgs {
		if probs.codes[i] == ExitIntegrity {
			violations = append(violations, s.clean(m))
		} else {
			errs = append(errs, s.clean(m))
		}
	}
	return violations, errs
}

func planSession(ctx context.Context, cfg *model.Config, b *model.Binding, opt Options, s *scrubber, dry bool) (*session, *problems) {
	sess := &session{opt: opt, hosts: map[string]*host{}, scrub: s, files: cfg.Files(), policies: map[string]any{}, conns: map[string]any{}, secrets: map[string]protocol.Secrets{}, bound: b != nil}
	probs := &problems{}
	sums, err := pins()
	if err != nil {
		probs.add(ExitIntegrity, "%v", err)
		return sess, probs
	}
	for _, name := range slices.Sorted(maps.Keys(cfg.Drivers)) {
		dc := cfg.Drivers[name]
		if opt.Withheld[name] != "" {
			continue
		}
		if dc.Repository() && dry {
			sess.hosts[name] = &host{name: name, repo: true, shared: opt.Scans.of(name)}
			continue
		}
		if dc.Repository() {
			if h := resolveRepoHost(ctx, name, dc, opt, probs); h != nil {
				sess.hosts[name] = h
			}
			continue
		}
		if !officialName.MatchString(dc.Official) {
			probs.add(ExitInvalid, "proctor.yaml: drivers.%s: official %q must name an official driver, such as http", name, dc.Official)
			continue
		}
		file := "proctor-driver-" + dc.Official
		h := &host{name: name, official: dc.Official, mode: model.FakeMode(cfg, name), shared: opt.Scans.of(name), path: filepath.Join(opt.DriverDir, file)}
		sha, err := fileSHA(h.path)
		if err != nil {
			probs.add(ExitError, "driver %s: cannot read %s: %v", name, h.path, err)
			continue
		}
		h.sha = sha
		want, pinned := sums[file]
		switch {
		case pinned && want != sha:
			probs.add(ExitIntegrity, "driver %s: %s has checksum %s, but this proctor expects %s; install the drivers that came with this proctor, next to it (INT-17)", name, h.path, sha, want)
			continue
		case !pinned && opt.Authoritative:
			probs.add(ExitIntegrity, "driver %s: %s isn't pinned in this proctor's official.sum, and an authoritative run refuses unpinned drivers; use a released proctor and the drivers that came with it (INT-17)", name, file)
			continue
		case pinned:
			h.origin = OriginOfficial
		default:
			h.origin = OriginUnpinned
		}
		sess.hosts[name] = h
	}
	if b != nil {
		for _, name := range slices.Sorted(maps.Keys(b.Drivers)) {
			if _, ok := cfg.Drivers[name]; !ok && opt.Withheld[name] == "" {
				probs.add(ExitInvalid, "binding: driver %q is not declared in proctor.yaml", name)
			}
		}
		names := opt.Env.Names(b)
		for _, name := range slices.Sorted(maps.Keys(cfg.Drivers)) {
			sess.conns[name], sess.secrets[name] = resolveConnection(name, b.Drivers[name], names, probs, s)
		}
		addRepository(cfg, b, opt, sess.conns, probs)
		addCompose(cfg, b, opt, sess.conns, probs)
		addSimFiles(cfg, b, opt, sess.conns, probs)
		checkBindingAppLogs(cfg, b, probs)
	}
	checkAuthoritativeSims(cfg, opt, probs)
	if len(probs.msgs) > 0 || dry {
		return sess, probs
	}
	for _, h := range sess.ordered() {
		policy, err := cfg.PolicyOf(h.name)
		if err != nil {
			probs.add(ExitInvalid, "proctor.yaml: %v (INT-18)", err)
			continue
		}
		dc := cfg.Drivers[h.name]
		for _, msg := range instanceRefProblems(dc.Policy, dc.Official == officialCLI && !dc.Repository()) {
			probs.add(ExitInvalid, "proctor.yaml: driver %s: policy %s (ENV-01)", h.name, msg)
		}
		sess.policies[h.name] = withProtoFiles(cfg, h.name, opt.Instance.Apply(policy), probs)
	}
	return sess, probs
}

const (
	officialCLI      = "cli"
	cliContainerKey  = "container"
	officialCompose  = "compose"
	officialDesktop  = "desktop"
	officialFS       = "fs"
	officialSQLite   = "sqlite"
	repositoryKey    = "repository"
	programsKey      = "programs"
	composeImagesKey = "images"
	composeAppLogKey = "app_log"
)

func addRepository(cfg *model.Config, b *model.Binding, opt Options, conns map[string]any, probs *problems) {
	for _, name := range slices.Sorted(maps.Keys(cfg.Drivers)) {
		dc := cfg.Drivers[name]
		fileFake := model.FileFake(model.FakeMode(cfg, name))
		if dc.Repository() || (dc.Official != officialCLI && dc.Official != officialDesktop && dc.Official != officialFS && !fileFake && dc.Official != officialSQLite) || opt.Withheld[name] != "" {
			continue
		}
		set := false
		keys := []string{repositoryKey, repositoryKey + "_env"}
		if dc.Official == officialCLI {
			keys = append(keys, programsKey, programsKey+"_env")
		}
		for _, k := range keys {
			if _, has := b.Drivers[name][k]; has {
				probs.add(ExitInvalid, "binding: drivers.%s.%s is set by Proctor; remove it", name, k)
				set = true
			}
		}
		if set {
			continue
		}
		root, err := filepath.Abs(opt.Checkout)
		switch {
		case (opt.Checkout == "" || err != nil) && dc.Official == officialFS:
			probs.add(ExitError, "driver %s: this command has no repository for the driver to keep its roots outside of", name)
			continue
		case (opt.Checkout == "" || err != nil) && fileFake:
			probs.add(ExitError, "driver %s: this command has no repository for the driver to keep the file its fake writes outside of", name)
			continue
		case (opt.Checkout == "" || err != nil) && dc.Official == officialSQLite:
			probs.add(ExitError, "driver %s: this command has no repository for the driver to keep its databases outside of", name)
			continue
		case (opt.Checkout == "" || err != nil || opt.ProtectedRoot == "") && dc.Official == officialDesktop:
			probs.add(ExitError, "driver %s: this command has no repository for the driver to keep its wrapper outside of", name)
			continue
		case opt.Checkout == "" || err != nil || opt.ProtectedRoot == "":
			probs.add(ExitError, "driver %s: this command has no repository for the commands to run in", name)
			continue
		}
		conn, _ := conns[name].(map[string]any)
		if conn == nil {
			conn = map[string]any{}
		}
		if dc.Official == officialFS || fileFake || dc.Official == officialSQLite {
			conn[repositoryKey] = map[string]any{"root": root}
			conns[name] = conn
			continue
		}
		paths := []any{}
		for _, p := range cfg.ProtectedPaths {
			paths = append(paths, p)
		}
		conn[repositoryKey] = map[string]any{"root": root, "protected_root": opt.ProtectedRoot, "protected_paths": paths}
		if dc.Official == officialCLI && len(b.Programs) > 0 {
			programs := map[string]any{}
			for _, p := range slices.Sorted(maps.Keys(b.Programs)) {
				if pr := b.Programs[p]; pr != nil && pr.Path != "" {
					programs[p] = pr.Path
				}
			}
			conn[programsKey] = programs
		}
		conns[name] = conn
	}
}

func addCompose(cfg *model.Config, b *model.Binding, opt Options, conns map[string]any, probs *problems) {
	for _, name := range slices.Sorted(maps.Keys(cfg.Drivers)) {
		dc := cfg.Drivers[name]
		if dc.Repository() || dc.Official != officialCompose || opt.Withheld[name] != "" {
			continue
		}
		set := false
		for _, k := range []string{composeImagesKey, composeImagesKey + "_env", composeAppLogKey, composeAppLogKey + "_env"} {
			if _, has := b.Drivers[name][k]; has {
				probs.add(ExitInvalid, "binding: drivers.%s.%s is set by Proctor; remove it", name, k)
				set = true
			}
		}
		if set {
			continue
		}
		conn, _ := conns[name].(map[string]any)
		if conn == nil {
			continue
		}
		images := map[string]any{}
		for _, svc := range slices.Sorted(maps.Keys(b.Images)) {
			if im := b.Images[svc]; im != nil && im.BuiltDigest != "" {
				images[svc] = im.BuiltDigest
			}
		}
		if len(images) > 0 {
			conn[composeImagesKey] = images
		}
		if cfg.AppLogs != nil && b.AppLogs != nil && b.AppLogs.File != "" {
			conn[composeAppLogKey] = b.AppLogs.File
		}
		conns[name] = conn
	}
}

func checkBindingAppLogs(cfg *model.Config, b *model.Binding, probs *problems) {
	switch {
	case cfg.AppLogs == nil && b.AppLogs != nil:
		probs.add(ExitInvalid, "binding: app_logs is set, but proctor.yaml has no app_logs, so the application's log would not be checked; remove app_logs from the binding or add it to proctor.yaml (EXE-10)")
	case cfg.AppLogs == nil:
	case b.AppLogs == nil || (b.AppLogs.File == "" && b.AppLogs.OTel == ""):
		probs.add(ExitInvalid, "binding: app_logs.file or app_logs.otel is required, because proctor.yaml has app_logs: give the path of the application's log file, or the endpoint of the proctor-sim otel receiver the application exports its logs to (EXE-10)")
	case b.AppLogs.File != "" && b.AppLogs.OTel != "":
		probs.add(ExitInvalid, "binding: app_logs has both file and otel; give exactly one (EXE-10)")
	case b.AppLogs.OTel != "":
		if err := applogs.CheckOTelEndpoint(b.AppLogs.OTel); err != nil {
			probs.add(ExitInvalid, "binding: app_logs.otel %q %v", b.AppLogs.OTel, err)
		}
		a := cfg.AppLogs
		for _, f := range []struct {
			key string
			set bool
		}{{"format", a.Format != ""}, {"level_field", a.LevelField != ""}, {"message_field", a.MessageField != ""}, {"level_numbers", a.LevelNumbers != nil}} {
			if f.set {
				probs.add(ExitInvalid, "binding: app_logs.otel reads records whose severity and body the receiver gives, so proctor.yaml app_logs.%s can't be set with it; remove it (EXE-10)", f.key)
			}
		}
	case !filepath.IsAbs(b.AppLogs.File):
		probs.add(ExitInvalid, "binding: app_logs.file %q must be an absolute path", b.AppLogs.File)
	}
}

func (sess *session) ordered() []*host {
	out := make([]*host, 0, len(sess.hosts))
	for _, k := range slices.Sorted(maps.Keys(sess.hosts)) {
		out = append(out, sess.hosts[k])
	}
	return out
}

func (sess *session) callCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, sess.opt.CallTimeout+callMargin)
}

func (sess *session) start(ctx context.Context, h *host, policy, conn any, secrets protocol.Secrets, probs *problems) {
	log := runlog.From(ctx).With("driver", h.name)
	log.Info("driver starting", "program", h.path)
	began, before := time.Now(), len(probs.msgs)
	sess.launch(ctx, h, policy, conn, secrets, probs)
	log = log.With("duration_ms", time.Since(began).Milliseconds())
	if len(probs.msgs) == before {
		log.Info("driver started", "version", h.hello.Version)
		return
	}
	log.Warn("driver didn't start", "problems", sess.scrub.walk(slices.Clone(probs.msgs[before:])), "stderr", sess.lastWords(h))
}

func (sess *session) lastWords(h *host) string {
	if h.client == nil {
		return ""
	}
	return saidBy(h.client).cleaned(sess.scrub)
}

func (sess *session) savesStderrIn(h *host, method string, logged bool) string {
	switch {
	case sess.running || h.further || method == protocol.MethodShutdown:
		return "drivers[].stderr in the report"
	case logged:
		return "the log of this run"
	}
	return ""
}

func loadNow() string {
	processors := plural.Count(runtime.NumCPU(), "processor")
	load, err := lifecycle.LoadAverage()
	if err != nil {
		return fmt.Sprintf("; how busy this computer with its %s was can't be told (%v)", processors, err)
	}
	return fmt.Sprintf("; this computer's load was %.0f on %s", load, processors)
}

func (sess *session) launch(ctx context.Context, h *host, policy, conn any, secrets protocol.Secrets, probs *problems) {
	h.policy, h.conn, h.secrets = policy, conn, secrets
	var c *protocol.Client
	var err error
	began := time.Now()
	if h.repo {
		c, err = h.startProcess(ctx)
	} else {
		c, err = protocol.Start(ctx, h.path, nil, driverEnv())
	}
	if err != nil && h.repo {
		probs.add(ExitError, "driver %s: cannot start its %s: %v", h.name, h.where(), err)
		return
	}
	if err != nil {
		probs.add(ExitError, "driver %s: cannot start %s: %v", h.name, h.path, err)
		return
	}
	h.client = c
	if !h.repo {
		logged := runlog.From(ctx).Enabled(ctx, slog.LevelWarn)
		c.ExplainSilence(sess.scrub.programsUnder, func(method string) string { return sess.savesStderrIn(h, method, logged) }, loadNow)
	}
	cctx, cancel := context.WithTimeout(ctx, sess.opt.StartTimeout+callMargin)
	var hello json.RawMessage
	err = c.Call(cctx, protocol.MethodHello, protocol.HelloParams{Protocol: protocol.Version, CoreVersion: CoreVersion}, &hello)
	cancel()
	if v, ok := protocol.RefusedVersion(err); ok {
		code, msg := h.versionProblem(v)
		probs.add(code, "%s", msg)
		return
	}
	if err != nil {
		hint := ""
		if errors.Is(err, protocol.ErrTimeout) {
			hint = fmt.Sprintf("; it had %s, the --start-timeout, to start and answer hello, so a driver that builds when it starts needs a longer one", duration.Format(sess.opt.StartTimeout))
			if sess.opt.fixedStart {
				hint = fmt.Sprintf("; it had %s to start and answer hello", duration.Format(sess.opt.StartTimeout))
			}
		}
		probs.add(ExitError, "driver %s: hello failed: %v%s%s", h.name, err, hint, sess.stderrHint(c))
		return
	}
	var spoken struct {
		Protocol int `json:"protocol"`
	}
	if json.Unmarshal(hello, &spoken) == nil && spoken.Protocol != protocol.Version {
		code, msg := h.versionProblem(spoken.Protocol)
		probs.add(code, "%s", msg)
		return
	}
	if h.startMS == 0 {
		h.startMS = max(time.Since(began).Milliseconds(), 1)
	}
	h.hello = protocol.HelloResult{}
	if err := protocol.Decode(hello, &h.hello); err != nil {
		probs.add(ExitError, "driver %s: hello failed: unreadable result of the \"hello\" request: %v%s", h.name, err, sess.stderrHint(c))
		return
	}
	if msgs := checkHello(h); len(msgs) > 0 {
		for _, m := range msgs {
			probs.add(ExitError, "driver %s: %s", h.name, m)
		}
		return
	}
	if msgs := h.checkOperations(); len(msgs) > 0 {
		for _, m := range msgs {
			probs.add(ExitInvalid, "proctor.yaml: drivers.%s.operations: %s (INT-21)", h.name, m)
		}
		return
	}
	bad := false
	for _, m := range checkValue(h.hello.PolicySchema, policy) {
		probs.add(ExitInvalid, "proctor.yaml: drivers.%s.policy%s", h.name, strings.TrimPrefix(m, "$"))
		bad = true
	}
	for _, m := range checkValue(h.hello.ConnectionSchema, conn) {
		probs.add(ExitInvalid, "binding: drivers.%s%s", h.name, strings.TrimPrefix(m, "$"))
		bad = true
	}
	if bad {
		return
	}
	cctx, cancel = sess.callCtx(ctx)
	var configured protocol.ConfigureResult
	err = sess.withStderr(c, c.Call(cctx, protocol.MethodConfigure, protocol.ConfigureParams{Policy: policy, Connection: conn, Secrets: secrets}, &configured))
	cancel()
	if err != nil {
		code := ExitInvalid
		if brokenClient(err) || asProtocolError(err).Data.Cause == protocol.CauseDriverFailed {
			code = ExitError
		}
		probs.add(code, "driver %s: configure was refused: %v", h.name, err)
		return
	}
	for _, m := range h.takeEntries(configured.Entries) {
		probs.add(ExitError, "driver %s: configure: %s", h.name, m)
	}
	if sess.bound && conn == nil && h.hello.ConnectionSchema != nil {
		cctx, cancel = sess.callCtx(ctx)
		err = c.Call(cctx, protocol.MethodReady, protocol.Empty{}, &protocol.ReadyResult{})
		cancel()
		switch pe := asProtocolError(err); {
		case err == nil:
		case pe.Data.Cause == protocol.CauseNotConfigured:
			probs.add(ExitInvalid, "binding: drivers.%s is missing, and driver %s needs it: it answered ready with not_configured (%s); give the driver's connection under drivers.%s in the binding", h.name, h.name, sess.scrub.clean(pe.Message), h.name)
		case brokenClient(err):
			probs.add(ExitError, "driver %s: ready failed: %v", h.name, sess.withStderr(c, err))
		}
	}
}

func (h *host) takeEntries(entries []protocol.PolicyEntry) []string {
	if entries == nil {
		return []string{"the answer has no entries list, so the policy entries no step uses can't be found; answer entries with a list, [] when the policy grants nothing a step names"}
	}
	var msgs []string
	h.entries = map[string]protocol.PolicyEntry{}
	for _, e := range entries {
		switch {
		case strings.TrimSpace(e.Key) == "" || strings.TrimSpace(e.Rule) == "" || strings.TrimSpace(e.Use) == "":
			msgs = append(msgs, fmt.Sprintf("policy entry %q needs a key, a rule and a use", e.Key))
		case h.entries[e.Key].Key != "":
			msgs = append(msgs, fmt.Sprintf("policy entry %q is listed twice", e.Key))
		default:
			h.entries[e.Key] = e
		}
	}
	return msgs
}

func (sess *session) entries() map[string][]model.PolicyEntry {
	out := map[string][]model.PolicyEntry{}
	for _, h := range sess.ordered() {
		list := []model.PolicyEntry{}
		for _, k := range slices.Sorted(maps.Keys(h.entries)) {
			e := h.entries[k]
			list = append(list, model.PolicyEntry{Key: e.Key, Rule: e.Rule, Use: e.Use})
		}
		out[h.name] = list
	}
	return out
}

const stderrShown = 240

type driverSaid struct {
	text    string
	dropped int64
}

func saidBy(c *protocol.Client) driverSaid {
	return driverSaid{text: string(c.Stderr()), dropped: c.StderrDropped()}
}

func (d driverSaid) cleaned(s *scrubber) string { return s.cleanOutput(d.text, d.dropped > 0) }

func (sess *session) stderrHint(c *protocol.Client) string {
	line := stderrLine(saidBy(c).cleaned(sess.scrub))
	if line == "" {
		return ""
	}
	return "; its stderr: " + runlog.Cut(line, stderrShown)
}

func stderrLine(raw string) string {
	lines := strings.Split(raw, "\n")
	for _, l := range lines {
		if strings.HasPrefix(l, "panic: ") || strings.HasPrefix(l, "fatal error: ") {
			return strings.TrimSpace(l)
		}
	}
	for _, line := range slices.Backward(lines) {
		l := strings.TrimSpace(line)
		if l == "" || l != strings.TrimLeft(line, " \t") || strings.HasPrefix(l, "goroutine ") || strings.HasPrefix(l, "proctor: ") {
			continue
		}
		return l
	}
	return ""
}

func (sess *session) withStderr(c *protocol.Client, err error) error {
	if c == nil || !brokenClient(err) || errors.Is(err, protocol.ErrTimeout) {
		return err
	}
	hint := sess.stderrHint(c)
	if hint == "" {
		return err
	}
	if pe, ok := errors.AsType[*protocol.Error](err); ok {
		cp := *pe
		cp.Message += hint
		return &cp
	}
	return fmt.Errorf("%w%s", err, hint)
}

func (h *host) versionProblem(spoken int) (int, string) {
	what := fmt.Sprintf("speaks protocol %d", spoken)
	if spoken == 0 {
		what = "doesn't say which protocol it speaks"
	}
	if !h.repo {
		return ExitError, fmt.Sprintf("driver %s: %s %s, and this proctor (%s) speaks protocol %d, so Proctor can't use it; it comes from another Proctor release: install the drivers released with this proctor (INT-24)", h.name, h.path, what, CoreVersion, protocol.Version)
	}
	update := fmt.Sprintf("update the driver in %s to protocol %d, as Proctor's docs/reference/driver-protocol.md describes", h.rel, protocol.Version)
	if h.origin == OriginImage && h.folder == "" {
		update = fmt.Sprintf("publish an image of the driver that speaks protocol %d and run proctor drivers pin %s", protocol.Version, h.name)
	}
	if spoken > protocol.Version {
		update = "install the Proctor release the driver was written for, or " + update
	}
	return ExitInvalid, fmt.Sprintf("driver %s: its %s %s, and this proctor (%s) speaks protocol %d, so Proctor can't use it; %s (INT-24)", h.name, h.where(), what, CoreVersion, protocol.Version, update)
}

func checkHello(h *host) []string {
	var msgs []string
	r := h.hello
	for what, sch := range map[string]any{"policy_schema": r.PolicySchema, "connection_schema": r.ConnectionSchema} {
		if sch == nil {
			continue
		}
		for _, e := range schema.CheckSchema(sch) {
			msgs = append(msgs, what+": "+e)
		}
	}
	h.ops = map[string]protocol.Operation{}
	for _, op := range r.Operations {
		where := fmt.Sprintf("operation %q", op.Name)
		if op.Name == "" {
			msgs = append(msgs, "an operation has no name")
			continue
		}
		if _, dup := h.ops[op.Name]; dup {
			msgs = append(msgs, where+" is listed twice")
			continue
		}
		switch op.Kind {
		case protocol.KindAct, protocol.KindObserve, protocol.KindByArgs:
		case protocol.KindCompute:
			msgs = append(msgs, computeHelloProblems(where, op)...)
		default:
			msgs = append(msgs, fmt.Sprintf("%s: unknown kind %q", where, op.Kind))
		}
		switch op.Credential {
		case protocol.CredentialNone, protocol.CredentialOptional, protocol.CredentialRequired:
		default:
			msgs = append(msgs, fmt.Sprintf("%s: unknown credential %q", where, op.Credential))
		}
		if op.HandleOptional && !op.OpensHandle && !op.UsesHandle {
			msgs = append(msgs, fmt.Sprintf("%s: handle_optional is only for an operation that opens or uses a handle", where))
		}
		if op.Accumulates && op.Kind != protocol.KindObserve {
			msgs = append(msgs, fmt.Sprintf("%s: accumulates is only for an operation of kind observe", where))
		}
		if op.StartsSource && (op.Kind != protocol.KindAct || !op.OpensHandle) {
			msgs = append(msgs, fmt.Sprintf("%s: starts_source is only for an operation of kind act that opens a handle", where))
		}
		for what, sch := range map[string]*any{"args_schema": &op.ArgsSchema, "fact_schema": &op.FactSchema} {
			if *sch == nil {
				continue
			}
			*sch = schema.Compile(*sch)
			for _, e := range schema.CheckSchema(*sch) {
				msgs = append(msgs, where+": "+what+": "+e)
			}
		}
		escape := map[string]string{}
		for _, p := range slices.Sorted(maps.Keys(op.Escape)) {
			c, ok := expr.CanonicalPattern(p)
			if !ok {
				_, err := expr.ParsePattern(p)
				msgs = append(msgs, fmt.Sprintf("%s: escape: %v", where, err))
				c = p
			}
			if op.Escape[p] != protocol.EscapePathSegment {
				msgs = append(msgs, fmt.Sprintf("%s: escape %s: unknown escaping %q (this proctor knows %q)", where, p, op.Escape[p], protocol.EscapePathSegment))
			}
			if _, dup := escape[c]; dup {
				msgs = append(msgs, fmt.Sprintf("%s: escape names %s twice", where, c))
			}
			escape[c] = op.Escape[p]
		}
		if op.Escape != nil {
			op.Escape = escape
		}
		for what, list := range map[string][]string{"redact": op.Redact, "data": op.Data, "files": op.Files, "scan": op.Scan, "secret_args": op.SecretArgs} {
			pattern := what == "redact" || what == "scan" || what == "data"
			for i, p := range list {
				c, ok := expr.Canonical(p)
				if pattern {
					c, ok = expr.CanonicalPattern(p)
				}
				if !ok {
					_, err := expr.ParsePath(p)
					if pattern {
						_, err = expr.ParsePattern(p)
					}
					msgs = append(msgs, fmt.Sprintf("%s: %s: %v", where, what, err))
					continue
				}
				list[i] = c
			}
		}
		h.ops[op.Name] = op
	}
	sort.Strings(msgs)
	return msgs
}

func computeHelloProblems(where string, op protocol.Operation) []string {
	var msgs []string
	const why = "an operation of kind compute only calculates a value from its arguments and the clock, and reaches no system"
	if op.Credential != protocol.CredentialNone {
		msgs = append(msgs, fmt.Sprintf("%s: credential is %q; %s, so it takes no credential: give it credential none", where, op.Credential, why))
	}
	if op.OpensHandle || op.UsesHandle {
		msgs = append(msgs, fmt.Sprintf("%s: opens_handle and uses_handle are for an operation that keeps a session with a system; %s", where, why))
	}
	if len(op.Data) > 0 {
		msgs = append(msgs, fmt.Sprintf("%s: data names what an act writes, for FIX-05; %s, so it writes nothing", where, why))
	}
	return msgs
}

func (h *host) checkOperations() []string {
	if !h.repo {
		return nil
	}
	var msgs []string
	for _, name := range slices.Sorted(maps.Keys(h.ops)) {
		kind := h.ops[name].Kind
		want, listed := h.declared[name]
		switch {
		case kind == protocol.KindByArgs:
			msgs = append(msgs, fmt.Sprintf("the driver's operation %q has kind by_args, which a repository driver can't use; give it one kind, act, observe or compute", name))
		case !listed:
			msgs = append(msgs, fmt.Sprintf("the driver has operation %q (%s), which operations doesn't list; list it there with its kind", name, kind))
		case want != kind:
			msgs = append(msgs, fmt.Sprintf("operation %q is %s in the driver but %s here; make the two agree", name, kind, want))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(h.declared)) {
		if _, ok := h.ops[name]; !ok {
			msgs = append(msgs, fmt.Sprintf("operations lists %q, which the driver doesn't have; remove it, or add the operation to the driver", name))
		}
	}
	return msgs
}

func (sess *session) close() {
	hosts := sess.ordered()
	parallel.Each(len(hosts), func(i int) { sess.closeHost(hosts[i]) })
}

func (sess *session) closeHost(h *host) {
	if h.client == nil || h.closed {
		h.removeTemporary()
	}
	if h.closed || h.client == nil && len(h.restarts) == 0 {
		return
	}
	h.closed = true
	said := h.saidBefore
	if h.client != nil {
		h.closeClient()
		said = append(said, saidBy(h.client))
	}
	raw := ""
	for _, d := range said {
		raw += d.cleaned(sess.scrub)
		h.dropped += d.dropped
	}
	if len(raw) > stderrKeep {
		cut := len(raw) - stderrKeep
		if i := strings.IndexByte(raw[cut:], '\n'); i >= 0 {
			cut += i + 1
		}
		h.dropped += int64(cut)
		raw = raw[cut:]
	}
	h.stderr = raw
	h.removeTemporary()
}

func (sess *session) infos() []DriverInfo {
	var out []DriverInfo
	for _, h := range sess.ordered() {
		d := DriverInfo{Name: h.name, Official: h.official, Command: h.command, Image: h.image, SourceCommit: h.commit, Platform: h.platform, HostProgram: h.hostProg,
			Version: h.hello.Version, Origin: h.origin, SHA256: h.sha, StartMS: h.startMS, Proofs: h.proofs, Stderr: h.stderr, StderrDropped: h.dropped, Restarts: h.restarts}
		if h.dead && h.stopped == "" {
			d.StoppedAtEnd = h.deadBy
		}
		for _, m := range h.shutdown {
			d.ShutdownProblems = append(d.ShutdownProblems, sess.scrub.clean(m))
		}
		out = append(out, d)
	}
	return out
}

func Describe(ctx context.Context, cfg *model.Config, specs []SpecFile, b *model.Binding, opt Options) (Description, []DriverInfo, error) {
	opt, err := opt.withDefaults(cfg)
	if err != nil {
		return Description{}, nil, asSetup(err)
	}
	s := &scrubber{}
	sess, err := openSession(ctx, cfg, b, opt, s)
	if err != nil {
		return Description{}, nil, startError(ctx, err)
	}
	infos, err := sess.describe(ctx, cfg, specs)
	files := sess.filesOnly(opt.NotAsked)
	sess.close()
	if err != nil {
		return Description{}, nil, startError(ctx, err)
	}
	return Description{Steps: infos, NotAsked: files, Entries: sess.entries()}, sess.infos(), nil
}

func asSetup(err error) *SetupError {
	if se, ok := errors.AsType[*SetupError](err); ok {
		return se
	}
	return &SetupError{ExitCode: ExitError, Msgs: []string{err.Error()}}
}

type Description struct {
	Steps    map[model.StepRef]model.StepInfo
	NotAsked map[model.StepRef]model.StepInfo
	Entries  map[string][]model.PolicyEntry
}

func (sess *session) filesOnly(specs []SpecFile) map[model.StepRef]model.StepInfo {
	out := map[model.StepRef]model.StepInfo{}
	for _, q := range sess.questions(&model.Config{}, specs) {
		_, opName, _ := model.SplitDo(q.step.Do)
		files, problems := sess.readFiles(sess.hostOf(q.step).ops[opName], q.step.With)
		if len(files)+len(problems) == 0 {
			continue
		}
		info := model.StepInfo{Files: fileRefs(files)}
		for _, p := range problems {
			p.Message = sess.scrub.clean(p.Message)
			info.Problems = append(info.Problems, p)
		}
		out[q.at] = info
	}
	return out
}

func fileRefs(files map[string]protocol.File) map[string]model.FileRef {
	out := map[string]model.FileRef{}
	for at, f := range files {
		out[at] = model.FileRef{Path: f.Path, SHA256: f.SHA256}
	}
	return out
}

func (sess *session) describe(ctx context.Context, cfg *model.Config, specs []SpecFile) (map[model.StepRef]model.StepInfo, error) {
	all := sess.questions(cfg, specs)
	byDriver := map[*host][]*stepQuestion{}
	for _, q := range all {
		h := sess.hostOf(q.step)
		byDriver[h] = append(byDriver[h], q)
	}
	for _, h := range sess.ordered() {
		sess.askDriver(ctx, h, byDriver[h])
	}
	out := map[model.StepRef]model.StepInfo{}
	var probs problems
	said := map[*host]bool{}
	for _, q := range all {
		h := sess.hostOf(q.step)
		switch {
		case q.err == nil:
			out[q.at] = q.info
		case !q.driverStopped():
			probs.add(ExitError, "%s: %v", q.where, q.err)
		case !said[h]:
			said[h] = true
			probs.add(ExitError, "%s: %v%s", q.where, q.err, uncheckedBeside(h, byDriver[h]))
		}
	}
	if err := probs.err(sess.scrub); err != nil {
		return nil, err
	}
	return out, nil
}

func (sess *session) questions(cfg *model.Config, specs []SpecFile) []*stepQuestion {
	var all []*stepQuestion
	add := func(st model.Step, setup bool, at model.StepRef, where string) {
		if sess.hostOf(st) != nil {
			all = append(all, &stepQuestion{at: at, where: where, step: st, setup: setup})
		}
	}
	for _, f := range specs {
		if f.Spec == nil {
			continue
		}
		for _, sc := range f.Spec.Scenarios {
			for _, part := range []struct {
				phase string
				steps []model.Step
			}{{"setup", sc.Setup}, {"steps", sc.Steps}, {"cleanup", sc.Cleanup}, {"teardown", sc.Teardown}} {
				for i, st := range part.steps {
					add(st, part.phase != "steps", model.StepRef{Spec: f.Path, Scenario: sc.ID, Phase: part.phase, Index: i},
						fmt.Sprintf("%s: scenario %s %s[%d]", f.Path, sc.ID, part.phase, i))
				}
			}
		}
	}
	for i, st := range cfg.Invariants {
		add(st, false, model.InvariantRef(i), fmt.Sprintf("proctor.yaml: invariants[%d]", i))
	}
	for i, st := range cfg.Fixtures.List() {
		add(st, true, model.FixtureRef(i), fmt.Sprintf("proctor.yaml: fixtures.steps[%d]", i))
	}
	return all
}

func uncheckedBeside(h *host, questions []*stepQuestion) string {
	unchecked := -1
	for _, q := range questions {
		if q.driverStopped() {
			unchecked++
		}
	}
	if unchecked == 0 {
		return ""
	}
	return "; " + plural.Count(unchecked, "further step") + " of driver " + h.name + " couldn't be checked"
}

func (sess *session) hostOf(st model.Step) *host {
	name, _, _ := model.SplitDo(st.Do)
	return sess.hosts[name]
}

func (sess *session) validateStep(ctx context.Context, h *host, st model.Step, setup bool) (model.StepInfo, error) {
	info := model.StepInfo{StateCheck: true}
	problem := func(rule, path, format string, args ...any) {
		info.Problems = append(info.Problems, model.Problem{Rule: rule, Path: path, Message: sess.scrub.clean(fmt.Sprintf(format, args...))})
	}
	name, opName, _ := model.SplitDo(st.Do)
	op, ok := h.ops[opName]
	if !ok {
		problem("EXE-01", "do", "driver %s has no operation %q (it has %s)", name, opName, strings.Join(slices.Sorted(maps.Keys(h.ops)), ", "))
		return info, nil
	}
	info.OpensHandle, info.UsesHandle, info.HandleOptional, info.Accumulates, info.StartsSource = op.OpensHandle, op.UsesHandle, op.HandleOptional, op.Accumulates, op.StartsSource
	switch {
	case st.Variant != "" && st.Identity == "":
		problem("EXE-01", "variant", "variant %q needs an identity; name the identity it is a variant of", st.Variant)
	case st.Identity != "" && op.Credential == protocol.CredentialNone:
		problem("EXE-01", "identity", "operation %s takes no credential, so it can't have an identity; remove identity", st.Do)
	case st.Identity == "" && op.Credential == protocol.CredentialRequired:
		problem("AUTH-05", "identity", "operation %s needs a credential; name the identity it sends", st.Do)
	case st.Identity == "" && op.Credential == protocol.CredentialOptional:
		problem("AUTH-05", "identity", "operation %s can send a credential, so name the identity it acts as: one it sends, or one of type none, such as anonymous, to send none", st.Do)
	}
	args := argsSent(op.ArgsSchema, st.With)
	repeated := map[string]bool{}
	switch {
	case op.ArgsSchema == nil && st.With != nil:
		problem("EXE-01", "with", "operation %s takes no arguments; leave with out", st.Do)
	case op.ArgsSchema != nil:
		for _, m := range schema.Check(op.ArgsSchema, args, schema.AllowRefs) {
			at, msg, _ := strings.Cut(m, ": ")
			problem("EXE-01", "with"+strings.TrimPrefix(at, "$"), "%s", msg)
			repeated["\x00"+m] = true
			repeated["$.with\x00"+m] = true
			repeated["$.with"+strings.TrimPrefix(at, "$")+"\x00"+msg] = true
		}
	}
	for i, ex := range st.Expects() {
		save := model.SavePaths(st.Save)
		if i > 0 {
			save = nil
		}
		for _, p := range integrity.FactPaths(st.Do, op.FactSchema, ex, save) {
			problem(p.Rule, p.Path, "%s", p.Message)
		}
	}
	info.Features = integrity.FactFeatures(op.FactSchema, st.Expects())
	if p, found := integrity.ArrivalProblem(st.Do, &st); op.Accumulates && found {
		problem(p.Rule, p.Path, "%s", p.Message)
	}
	files, fileProblems := sess.readFiles(op, st.With)
	for _, p := range fileProblems {
		problem(p.Rule, p.Path, "%s", p.Message)
	}
	var sent map[string]protocol.FileInfo
	if len(files) > 0 {
		info.Files = fileRefs(files)
		sent = map[string]protocol.FileInfo{}
		for at, f := range files {
			sent[at] = f.FileInfo
		}
	}
	expects := []*model.Expect{st.Expect}
	if len(st.ExpectOneOf) > 0 {
		expects = nil
		for i := range st.ExpectOneOf {
			expects = append(expects, &st.ExpectOneOf[i])
		}
	}
	var res protocol.ValidateResult
	for i, ex := range expects {
		var got protocol.ValidateResult
		cctx, cancel := sess.callCtx(ctx)
		err := sess.withStderr(h.client, h.client.Call(cctx, protocol.MethodValidate, protocol.ValidateParams{Op: opName, Args: args, Identity: st.Identity,
			Variant: st.Variant, Expect: ex, Setup: setup, Save: model.SavePaths(st.Save), Files: sent}, &got))
		cancel()
		if err != nil {
			return info, fmt.Errorf("driver %s: validate failed: %w", name, err)
		}
		at := ""
		if len(st.ExpectOneOf) > 0 {
			at = fmt.Sprintf("expect_one_of[%d]: ", i)
		}
		for _, p := range got.Problems {
			if repeated[p.Path+"\x00"+p.Message] {
				continue
			}
			info.Problems = append(info.Problems, model.Problem{Rule: p.Rule, Message: sess.scrub.clean(at + p.Message), Path: p.Path})
		}
		if i == 0 {
			res = got
		}
	}
	switch op.Kind {
	case protocol.KindByArgs:
		switch res.Kind {
		case protocol.KindAct, protocol.KindObserve:
			info.Kind = res.Kind
		default:
			info.Kind = protocol.KindAct
			problem("EXE-01", "do", "driver %s answered kind %q for %s; expected act or observe, so fix the driver or report it to its author", name, res.Kind, st.Do)
		}
	default:
		info.Kind = op.Kind
	}
	if info.Kind == protocol.KindCompute {
		var extra []string
		for _, f := range []struct {
			name string
			set  bool
		}{
			{"destructive", res.Destructive}, {"fixed_target", res.FixedTarget}, {"targets", len(res.Targets) > 0},
			{"exact_targets", len(res.ExactTargets) > 0}, {"shows", len(res.Shows) > 0}, {"shows_entries", len(res.ShowsEntries) > 0},
			{"state_check", res.StateCheck != nil && *res.StateCheck}, {"no_state_change", res.NoStateChange}, {"changes", len(res.Changes) > 0},
		} {
			if f.set {
				extra = append(extra, f.name)
			}
		}
		if len(extra) > 0 {
			rule := "EXE-01"
			if h.repo {
				rule = "INT-21"
			}
			problem(rule, "do", "driver %s answered %s for %s, which computes; a compute step reaches no system, so it has no target, changes nothing and checks no state: leave these out of the answer", name, strings.Join(extra, ", "), st.Do)
		}
		res.Destructive, res.FixedTarget, res.Targets, res.ExactTargets, res.Shows, res.ShowsEntries, res.StateCheck, res.NoStateChange, res.Changes = false, false, nil, nil, nil, nil, nil, false, nil
	}
	for _, p := range secretArgProblems(st.Do, st.With, op.SecretArgs, h.repo, info.Problems) {
		problem(p.Rule, p.Path, "%s", p.Message)
	}
	if len(res.Changes) > 0 {
		if err := joinChanges(&res, info.Kind); err != nil {
			return info, fmt.Errorf("driver %s: validate: %v", name, err)
		}
		for _, ch := range res.Changes {
			info.Changes = append(info.Changes, model.Change{Destructive: ch.Destructive, FixedTarget: ch.FixedTarget, Targets: ch.Targets, ExactTargets: ch.ExactTargets})
		}
	}
	info.Destructive, info.FixedTarget = res.Destructive, res.FixedTarget
	info.Data = append([]string(nil), op.Data...)
	info.Targets = append([]string(nil), res.Targets...)
	info.Shows = append([]string(nil), res.Shows...)
	info.ExactTargets = append([]string(nil), res.ExactTargets...)
	if err := h.checkUses(res); err != nil {
		return info, fmt.Errorf("driver %s: validate: %v", name, err)
	}
	info.Uses = append([]string(nil), res.Uses...)
	if len(res.ShowsEntries) > 0 {
		info.ShowsEntries = map[string]string{}
		maps.Copy(info.ShowsEntries, res.ShowsEntries)
	}
	if res.StateCheck != nil {
		info.StateCheck = *res.StateCheck
	}
	switch {
	case res.TimeoutMS < 0 || res.TimeoutMS > 0 && strings.TrimSpace(res.TimeoutFrom) == "":
		problem("EXE-01", "do", "driver %s answered timeout_ms %d for %s; a driver's timeout must be positive and come with timeout_from, which names the setting it comes from, so fix the driver or report it to its author", name, res.TimeoutMS, st.Do)
	case res.TimeoutMS > 0:
		info.Timeout, info.TimeoutFrom = time.Duration(res.TimeoutMS)*time.Millisecond, sess.scrub.clean(res.TimeoutFrom)
	}
	switch {
	case res.NoStateChange && h.repo:
		problem("INT-21", "do", "driver %s answered no_state_change for %s, which a repository driver can't use; an act on a repository driver needs a state check like any act, so leave it out of the driver's validate answer", name, st.Do)
	case res.NoStateChange:
		info.NoStateChange = info.Kind == protocol.KindAct
	}
	switch {
	case res.OutsideApp && h.repo:
		problem("INT-21", "do", "driver %s answered outside_application for %s, which a repository driver can't use; Proctor can't confirm that its calls never reach the application, so leave it out of the driver's validate answer", name, st.Do)
	case res.OutsideApp:
		info.OutsideApp = true
	}
	info.Refs = refsIn(st.With)
	return info, nil
}

func joinChanges(res *protocol.ValidateResult, kind string) error {
	if kind != protocol.KindAct {
		return fmt.Errorf("the answer gives changes for a step of kind %s, which changes nothing; leave changes out", kind)
	}
	if res.Destructive || res.FixedTarget || len(res.Targets) > 0 || len(res.ExactTargets) > 0 {
		return errors.New("the answer gives both changes and destructive, fixed_target, targets or exact_targets of its own; say these in each entry of changes, and leave them out beside it")
	}
	for _, ch := range res.Changes {
		res.Destructive = res.Destructive || ch.Destructive
		res.FixedTarget = res.FixedTarget || ch.FixedTarget
		res.Targets = append(res.Targets, ch.Targets...)
		res.ExactTargets = append(res.ExactTargets, ch.ExactTargets...)
	}
	slices.Sort(res.Targets)
	slices.Sort(res.ExactTargets)
	res.Targets, res.ExactTargets = slices.Compact(res.Targets), slices.Compact(res.ExactTargets)
	return nil
}

func (h *host) checkUses(res protocol.ValidateResult) error {
	for _, k := range res.Uses {
		if _, ok := h.entries[k]; !ok {
			return fmt.Errorf("the answer's uses names policy entry %q, which isn't among the entries configure returned; return it from configure (PolicyEntries), or leave it out of uses", k)
		}
	}
	for _, p := range res.Shows {
		k, ok := res.ShowsEntries[p]
		if !ok {
			return fmt.Errorf("the answer's shows lists %s, but its shows_entries names no policy entry for it; map each target in shows to the key of the configure entry that lets this read show it, such as shows_entries: {%q: \"<entry key>\"}", p, p)
		}
		if _, listed := h.entries[k]; !listed {
			return fmt.Errorf("the answer shows %s through policy entry %q, which isn't among the entries configure returned; return it from configure (PolicyEntries)", p, k)
		}
	}
	for _, p := range slices.Sorted(maps.Keys(res.ShowsEntries)) {
		if !slices.Contains(res.Shows, p) {
			return fmt.Errorf("the answer's shows_entries names %s, which its shows doesn't list; list it in shows, or leave it out of shows_entries", p)
		}
	}
	return nil
}

func argsSent(argsSchema, with any) any {
	if with != nil || argsSchema == nil || len(schema.Check(argsSchema, nil)) == 0 {
		return with
	}
	if sh, errs := schema.ShapeOf(argsSchema); len(errs) == 0 && sh.Allows("object") {
		return map[string]any{}
	}
	return with
}

var cliDirKey = regexp.MustCompile(`^(commands\.[^.]+\.(dir|program)|defaults\.dir)$`)

var cliDirPlaces = regexp.MustCompile(`^(commands\.[^.]+\.(program|dir|args\[[0-9]+\]|fixed_env\.[A-Za-z_][A-Za-z0-9_]*)|defaults\.(dir|fixed_env\.[A-Za-z_][A-Za-z0-9_]*))$`)

func instanceRefProblems(policy any, cli bool) []string {
	var out []string
	scan := func(at, s string) {
		names, err := refs.Names(s)
		if err != nil {
			out = append(out, fmt.Sprintf("%s: %v", at, err))
		}
		for _, name := range names {
			switch {
			case name == model.InstanceDirRef && cli && cliDirKey.MatchString(at) && !strings.HasPrefix(s, "${"+name+"}"):
				out = append(out, fmt.Sprintf("%s: a command's program and dir can hold ${%s} only at their start, as can defaults.dir, such as ${%s}/<path>", at, name, name))
			case name == model.InstanceDirRef && cli && cliDirPlaces.MatchString(at):
			case name == model.InstanceDirRef && cli:
				out = append(out, fmt.Sprintf("%s: ${%s} works in the cli driver's policy only in a command's program, dir, args and fixed_env and in defaults' dir and fixed_env, so a command can run a program in the instance's folder, run in it and be given paths in it; ${%s} and ${%s} work anywhere in the policy, and Proctor fills in all three before the driver starts", at, name, expr.InstanceName, expr.InstanceIndex))
			case name == model.InstanceDirRef:
				out = append(out, fmt.Sprintf("%s: ${%s} isn't available in this driver's policy, only in the cli driver's program, dir, args and fixed_env, and its defaults' dir and fixed_env, and in steps, expectations and invariants; a policy can use ${%s} and ${%s}, which Proctor fills in before the driver starts", at, name, expr.InstanceName, expr.InstanceIndex))
			case strings.HasPrefix(name, "instance.") && !expr.IsInstance(name):
				out = append(out, fmt.Sprintf("%s: ${%s} isn't an instance reference; a driver policy can use ${%s} and ${%s}, and a cli command's program, dir, args and fixed_env, and its defaults' dir and fixed_env, ${%s} too, which Proctor fills in before the driver starts", at, name, expr.InstanceName, expr.InstanceIndex, expr.InstanceDir))
			case !expr.IsInstance(name):
				out = append(out, fmt.Sprintf("%s: ${%s} can't be used in a driver policy, which is fixed in proctor.yaml: Proctor fills in only ${%s} and ${%s} there, and ${%s} in a cli command's program, dir, args and fixed_env, and its defaults' dir and fixed_env. Write {} where an entry stands for a step's reference, such as a path in an http policy, and $${ for a literal ${", at, name, expr.InstanceName, expr.InstanceIndex, expr.InstanceDir))
			}
		}
	}
	var walk func(at string, v any)
	walk = func(at string, v any) {
		switch x := v.(type) {
		case string:
			scan(at, x)
		case map[string]any:
			for _, k := range slices.Sorted(maps.Keys(x)) {
				key := k
				if at != "" {
					key = at + "." + k
				}
				scan(key, k)
				walk(key, x[k])
			}
		case []any:
			for i, e := range x {
				walk(fmt.Sprintf("%s[%d]", at, i), e)
			}
		}
	}
	walk("", policy)
	return out
}

func refsIn(v any) []string {
	n, err := transcript.Normalize(v)
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var walk func(any)
	scan := func(s string) {
		names, _ := refs.Names(s)
		for _, n := range names {
			seen[n] = true
		}
	}
	walk = func(v any) {
		switch x := v.(type) {
		case string:
			scan(x)
		case map[string]any:
			for k, e := range x {
				scan(k)
				walk(e)
			}
		case []any:
			for _, e := range x {
				walk(e)
			}
		}
	}
	walk(n)
	return slices.Sorted(maps.Keys(seen))
}

func asProtocolError(err error) *protocol.Error {
	if pe, ok := errors.AsType[*protocol.Error](err); ok {
		return pe
	}
	return protocol.Errorf(protocol.CauseDriverFailed, "%v", err)
}

func brokenClient(err error) bool {
	return errors.Is(err, protocol.ErrDriverFailed) || errors.Is(err, protocol.ErrTimeout)
}

func (sess *session) readFiles(op protocol.Operation, with any) (map[string]protocol.File, []model.Problem) {
	var out map[string]protocol.File
	var probs []model.Problem
	bad := func(at, format string, args ...any) {
		probs = append(probs, model.Problem{Rule: fileRule, Path: "with" + strings.TrimPrefix(at, "$"), Message: fmt.Sprintf(format, args...)})
	}
	for _, at := range op.Files {
		p, err := expr.ParsePath(at)
		if err != nil {
			continue
		}
		raw, ok := p.Select(with)
		if !ok {
			continue
		}
		rel, isText := raw.(string)
		switch {
		case !isText:
			bad(at, "must be the path of a file inside the protected root, as text, not %s", describeValue(raw))
			continue
		case strings.Contains(rel, "${"):
			bad(at, "%q refers to a value; name the file as written, since Proctor reads and hashes it before the run", rel)
			continue
		case sess.files == nil:
			bad(at, "%q can't be read: this command has no protected files to read it from", rel)
			continue
		}
		full, data, err := sess.files.ReadProtected(rel)
		if err != nil {
			bad(at, "%v", err)
			continue
		}
		if out == nil {
			out = map[string]protocol.File{}
		}
		sum := sha256.Sum256(data)
		out[at] = protocol.File{Path: full, Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:]), Data: data}
	}
	return out, probs
}

const fileRule = "INT-13"

func describeValue(v any) string {
	switch v.(type) {
	case nil:
		return "nothing"
	case map[string]any:
		return "a mapping"
	case []any:
		return "a list"
	case bool:
		return "true or false"
	case string:
		return "text"
	}
	return "a number"
}
