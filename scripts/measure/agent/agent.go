package main

import (
	measureBytes "bytes"
	measureJSON "encoding/json"
	measureErrors "errors"
	measureFmt "fmt"
	measureIO "io"
	measureLog "log"
	measureOS "os"
	measureFilepath "path/filepath"
	measureRegexp "regexp"
	measureRuntime "runtime"
	measureCoverage "runtime/coverage"
	measureDebug "runtime/debug"
	measureMetrics "runtime/metrics"
	measurePprof "runtime/pprof"
	measureTrace "runtime/trace"
	measureStrconv "strconv"
	measureStrings "strings"
	measureSync "sync"
	measureSyscall "syscall"
	measureTime "time"
)

const (
	measureFolder           = "MEASURE-FOLDER"
	measureProgram          = "MEASURE-PROGRAM"
	measureRaceVariable     = "GORACE"
	measureCoverVariable    = "GOCOVERDIR"
	measureCoverMeta        = "covmeta."
	measureBetweenLooks     = 50 * measureTime.Millisecond
	measureBetweenSnapshots = 250 * measureTime.Millisecond
	measureAgentCode        = "main.(*measureAgent)."
	measureExitUnmeasured   = 70
	measureCleanupTime      = "/cpu/classes/gc/total:cpu-seconds"
	measureProcessorTime    = "/cpu/classes/total:cpu-seconds"
	measureLeaking          = "leak"
	measureSteadyFor        = 300 * measureTime.Millisecond
	measureMostSettling     = 5 * measureTime.Second
)

var (
	measurePlainWord      = measureRegexp.MustCompile(`^[a-z][a-z-]*$`)
	measureGoroutineState = measureRegexp.MustCompile(`^goroutine [0-9]+ .*?\[([^],]*)`)
)

var measureNotTheProgram = map[string]bool{
	"main.measureStart":                 true,
	"runtime.acquireSudog":              true,
	"runtime.newdefer":                  true,
	"runtime.buildTypeAssertCache":      true,
	"runtime.buildInterfaceSwitchCache": true,
	"runtime.(*timers).addHeap":         true,
}

type measureAgent struct {
	mu          measureSync.Mutex
	began       measureTime.Time
	folder      string
	id          string
	number      int
	answered    int
	mode        string
	before      map[string]float64
	cpu, events *measureOS.File
	coverLock   *measureOS.File
	counters    string
	snapshot    measureTime.Time
	project     []string
	ended       bool
}

var measureRunning = measureStart()

func main() {
	measureOriginalMain()
	measureRunning.end()
}

func measureExit(code int) {
	measureRunning.end()
	measureOS.Exit(code)
}

func measureFatal(values ...any) { measureLastWords(measureFmt.Sprint(values...)) }

func measureFatalf(format string, values ...any) {
	measureLastWords(measureFmt.Sprintf(format, values...))
}

func measureFatalln(values ...any) { measureLastWords(measureFmt.Sprintln(values...)) }

func measureLastWords(text string) {
	const callerOfFatal = 3
	if err := measureLog.Output(callerOfFatal, text); err != nil {
		measureFmt.Fprintln(measureOS.Stderr, err)
	}
	measureExit(1)
}

func measureStart() *measureAgent {
	a := &measureAgent{began: measureTime.Now(), folder: measureFilepath.Join(measureFolder, measureProgram)}
	a.id = measureStrconv.Itoa(measureOS.Getpid()) + "-" + measureStrconv.FormatInt(a.began.UnixNano(), 10)
	if _, err := measureOS.Stat(a.folder); err != nil {
		measureFmt.Fprintf(measureOS.Stderr, "measure: %s was built to be measured, and the folder it reports to isn't there: %v; when it runs in a container, mount $MEASURE_DIR there at the same path\n", measureProgram, err)
		measureOS.Exit(measureExitUnmeasured)
	}
	info, ok := measureDebug.ReadBuildInfo()
	if !ok {
		a.check(measureErrors.New("the program holds no build information"))
	}
	built := map[string]string{}
	for _, setting := range info.Settings {
		built[setting.Key] = setting.Value
	}
	if built["-race"] == "true" {
		a.startAgainForRaces()
	}
	if built["-cover"] == "true" {
		a.startCoverage()
	}
	a.number, a.mode = a.asked()
	a.answered = a.number
	if a.mode == measureLeaking {
		measureRuntime.MemProfileRate = 1
	}
	a.project = []string{"main.", info.Main.Path}
	for _, dependency := range info.Deps {
		a.project = append(a.project, dependency.Path)
	}
	crash := a.create("crash")
	a.check(measureDebug.SetCrashOutput(crash, measureDebug.CrashOptions{}))
	a.check(crash.Close())
	host, err := measureOS.Hostname()
	a.check(err)
	a.write("started", map[string]any{
		"pid": measureOS.Getpid(), "command": measureCommandOf(measureOS.Args), "host": host, "number": a.number, "race": built["-race"] == "true", "cover": built["-cover"] == "true",
	})
	a.begin(true)
	return a
}

func init() {
	measureRunning.coverageStarted()
	go measureRunning.watch()
}

func (a *measureAgent) watch() {
	for goesOn := true; goesOn; goesOn = a.look() {
		measureTime.Sleep(measureBetweenLooks)
	}
}

func (a *measureAgent) look() (goesOn bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ended {
		return false
	}
	number, mode := a.asked()
	if number != a.number {
		a.finish()
		a.number, a.mode = number, mode
		a.begin(false)
	}
	if a.counters != "" && (number != a.answered || measureTime.Since(a.snapshot) >= measureBetweenSnapshots) {
		a.saveCounters()
	}
	if number != a.answered {
		a.answered = number
		a.write(measureStrconv.Itoa(number)+".answered", nil)
	}
	return true
}

func (a *measureAgent) end() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ended {
		return
	}
	a.ended = true
	a.finish()
	a.write("ended", nil)
}

func (a *measureAgent) asked() (number int, mode string) {
	asks, err := measureOS.ReadDir(measureFilepath.Join(measureFolder, "asks"))
	a.check(err)
	_, err = measureFmt.Sscanf(asks[len(asks)-1].Name(), "%d %s", &number, &mode)
	a.check(err)
	return number, mode
}

func (a *measureAgent) begin(atStart bool) {
	a.before = map[string]float64{}
	if !atStart {
		a.before = a.counts()
	}
	switch a.mode {
	case "profile":
		if !atStart {
			a.allocations("before")
		}
		a.cpu = a.create(a.part("cpu"))
		a.check(measurePprof.StartCPUProfile(a.cpu))
	case "trace":
		a.events = a.create(a.part("trace"))
		a.check(measureTrace.Start(a.events))
	}
}

func (a *measureAgent) finish() {
	switch a.mode {
	case "idle":
	case measureLeaking:
		a.write(a.part(measureLeaking), a.leftBehind())
	case "counts":
		a.writeCounts()
	case "profile":
		measurePprof.StopCPUProfile()
		a.check(a.cpu.Close())
		a.writeCounts()
		measureRuntime.GC()
		a.allocations("allocations")
	case "trace":
		measureTrace.Stop()
		a.check(a.events.Close())
	default:
		a.check(measureFmt.Errorf("it is asked for %q, which it doesn't know", a.mode))
	}
}

func (a *measureAgent) writeCounts() {
	counts := a.counts()
	for name, before := range a.before {
		if name != "peak" {
			counts[name] -= before
		}
	}
	a.write(a.part("counts"), counts)
}

func (a *measureAgent) counts() map[string]float64 {
	var m measureRuntime.MemStats
	measureRuntime.ReadMemStats(&m)
	var used measureSyscall.Rusage
	a.check(measureSyscall.Getrusage(measureSyscall.RUSAGE_SELF, &used))
	peak := float64(used.Maxrss)
	if measureRuntime.GOOS != "darwin" {
		peak *= 1024
	}
	times := []measureMetrics.Sample{{Name: measureCleanupTime}, {Name: measureProcessorTime}}
	measureMetrics.Read(times)
	return map[string]float64{
		"bytes":          float64(m.TotalAlloc),
		"allocations":    float64(m.Mallocs),
		"cleanups":       float64(m.NumGC),
		"cleanup_time":   times[0].Value.Float64(),
		"available_time": times[1].Value.Float64(),
		"processor":      measureTime.Duration(used.Utime.Nano() + used.Stime.Nano()).Seconds(),
		"peak":           peak,
	}
}

func (a *measureAgent) allocations(name string) {
	file := a.create(a.part(name))
	a.check(measurePprof.Lookup("allocs").WriteTo(file, 0))
	a.check(file.Close())
}

func (a *measureAgent) startAgainForRaces() {
	if measureStrings.Contains(measureOS.Getenv(measureRaceVariable), a.folder) {
		a.check(measureOS.Unsetenv(measureRaceVariable))
		return
	}
	a.check(measureOS.Unsetenv(measureRaceVariable))
	self, err := measureOS.Executable()
	a.check(err)
	races := a.create("races." + measureStrconv.Itoa(measureOS.Getpid()))
	a.check(races.Close())
	options := measureRaceVariable + "=atexit_sleep_ms=0 log_path='" + measureStrings.TrimSuffix(races.Name(), measureFilepath.Ext(races.Name())) + "'"
	a.check(measureSyscall.Exec(self, measureOS.Args, append(measureOS.Environ(), options)))
}

func (a *measureAgent) startCoverage() {
	exits := measureFilepath.Join(a.folder, "exits")
	lock, err := measureOS.Create(measureFilepath.Join(a.folder, "lock"))
	a.check(err)
	a.check(measureSyscall.Flock(int(lock.Fd()), measureSyscall.LOCK_EX))
	a.check(measureOS.Setenv(measureCoverVariable, exits))
	a.coverLock = lock
}

func (a *measureAgent) coverageStarted() {
	if a.coverLock == nil {
		return
	}
	a.check(a.coverLock.Close())
	a.check(measureOS.Unsetenv(measureCoverVariable))
	metas, err := measureFilepath.Glob(measureFilepath.Join(a.folder, "exits", measureCoverMeta+"*"))
	a.check(err)
	if len(metas) != 1 {
		a.check(measureFmt.Errorf("%s needs the data of exactly one build, not of %d", a.folder, len(metas)))
	}
	build := measureStrings.TrimPrefix(measureFilepath.Base(metas[0]), measureCoverMeta)
	a.counters = "covcounters." + build + "." + measureStrings.ReplaceAll(a.id, "-", ".")
}

func (a *measureAgent) saveCounters() {
	var counters measureBytes.Buffer
	a.check(measureCoverage.WriteCounters(&counters))
	a.place(measureFilepath.Join("snapshots", a.counters), counters.Bytes())
	a.snapshot = measureTime.Now()
}

type measureLeftBehind struct {
	Seconds    float64            `json:"seconds"`
	Goroutines map[string]float64 `json:"goroutines"`
	Stuck      map[string]float64 `json:"stuck"`
	Files      map[string]float64 `json:"files"`
	Memory     map[string]float64 `json:"memory"`
}

func measureCommandOf(args []string) string {
	if len(args) > 1 && measurePlainWord.MatchString(args[1]) {
		return args[1]
	}
	return ""
}

func (a *measureAgent) leftBehind() measureLeftBehind {
	a.settle()
	measureRuntime.GC()
	measureRuntime.GC()
	stuck := measurePprof.Lookup("goroutineleak")
	if stuck == nil {
		a.check(measureErrors.New("this version of Go has no goroutineleak profile"))
	}
	a.check(stuck.WriteTo(measureIO.Discard, 0))
	left := measureLeftBehind{Seconds: measureTime.Since(a.began).Seconds(), Files: a.openFiles(), Memory: a.memory()}
	left.Goroutines, left.Stuck = a.goroutines()
	return left
}

func (a *measureAgent) settle() {
	count, since := measureRuntime.NumGoroutine(), measureTime.Now()
	for until := measureTime.Now().Add(measureMostSettling); measureTime.Now().Before(until) && measureTime.Since(since) < measureSteadyFor; measureTime.Sleep(measureBetweenLooks) {
		if now := measureRuntime.NumGoroutine(); now != count {
			count, since = now, measureTime.Now()
		}
	}
}

func (a *measureAgent) goroutines() (all, stuck map[string]float64) {
	text := make([]byte, 1<<20)
	for {
		if n := measureRuntime.Stack(text, true); n < len(text) {
			text = text[:n]
			break
		}
		text = make([]byte, 2*len(text))
	}
	all, stuck = map[string]float64{}, map[string]float64{}
	for block := range measureStrings.SplitSeq(string(text), "\n\n") {
		header, rest, _ := measureStrings.Cut(block, "\n")
		state := measureGoroutineState.FindStringSubmatch(header)
		if state == nil {
			a.check(measureFmt.Errorf("a goroutine's first line can't be read: %q", header))
		}
		if measureStrings.Contains(rest, measureAgentCode) {
			continue
		}
		where := a.whereWaits(rest, state[1])
		all[where]++
		if measureStrings.Contains(state[1], "(leaked)") {
			stuck[where]++
		}
	}
	return all, stuck
}

func (a *measureAgent) whereWaits(stack, state string) string {
	first, own, startedBy := "", "", "at its start"
	lines := measureStrings.Split(stack, "\n")
	for i := 0; i+1 < len(lines); i += 2 {
		place := " (" + measureFilepath.Base(measureStrings.Fields(lines[i+1] + " ?")[0]) + ")"
		if creator, ok := measureStrings.CutPrefix(lines[i], "created by "); ok {
			creator, _, _ = measureStrings.Cut(creator, " in goroutine")
			startedBy = "by " + creator + place
			break
		}
		function := lines[i]
		if at := measureStrings.LastIndex(function, "("); at >= 0 {
			function = function[:at]
		}
		if first == "" {
			first = function + place
		}
		if own == "" && a.ofProject(function) {
			own = function + place
		}
	}
	if own == "" {
		own = first
	}
	return "started " + startedBy + ", in " + own + " [" + measureStrings.TrimSuffix(state, " (leaked)") + "]"
}

func (a *measureAgent) ofProject(function string) bool {
	for _, path := range a.project {
		if measureStrings.HasPrefix(function, path) {
			return true
		}
	}
	return false
}

func (a *measureAgent) openFiles() map[string]float64 {
	entries, err := measureOS.ReadDir("/dev/fd")
	a.check(err)
	kinds := map[int]string{
		measureSyscall.S_IFREG: "file", measureSyscall.S_IFDIR: "folder", measureSyscall.S_IFSOCK: "socket", measureSyscall.S_IFIFO: "pipe", measureSyscall.S_IFCHR: "device",
	}
	open := map[string]float64{}
	for _, entry := range entries {
		number, err := measureStrconv.Atoi(entry.Name())
		a.check(err)
		var about measureSyscall.Stat_t
		if err := measureSyscall.Fstat(number, &about); measureErrors.Is(err, measureSyscall.EBADF) {
			continue
		} else if err != nil {
			a.check(err)
		}
		kind, ok := kinds[int(about.Mode)&measureSyscall.S_IFMT]
		if !ok {
			kind = "other"
		}
		open[kind]++
	}
	return open
}

func (a *measureAgent) memory() map[string]float64 {
	records := make([]measureRuntime.MemProfileRecord, 1024)
	for {
		n, ok := measureRuntime.MemProfile(records, false)
		if ok {
			records = records[:n]
			break
		}
		records = make([]measureRuntime.MemProfileRecord, 2*n)
	}
	held := map[string]float64{}
	for _, record := range records {
		if holder := a.holder(record.Stack()); holder != "" {
			held[holder] += float64(record.InUseBytes())
		}
	}
	return held
}

func (a *measureAgent) holder(stack []uintptr) string {
	allocated, own := "", ""
	frames := measureRuntime.CallersFrames(stack)
	for more := true; more; {
		var frame measureRuntime.Frame
		frame, more = frames.Next()
		if measureStrings.Contains(frame.Function, measureAgentCode) || measureNotTheProgram[frame.Function] {
			return ""
		}
		if frame.Function == "" || measureStrings.HasPrefix(frame.Function, "runtime.") || measureStrings.HasPrefix(frame.Function, "internal/runtime/") {
			continue
		}
		place := frame.Function + " (" + measureFilepath.Base(frame.File) + ":" + measureStrconv.Itoa(frame.Line) + ")"
		if allocated == "" {
			allocated = place
		}
		if own == "" && a.ofProject(frame.Function) {
			own = place
		}
	}
	if own == "" || own == allocated {
		return allocated
	}
	return allocated + ", called from " + own
}

func (a *measureAgent) part(name string) string { return measureStrconv.Itoa(a.number) + "." + name }

func (a *measureAgent) create(name string) *measureOS.File {
	file, err := measureOS.Create(measureFilepath.Join(a.folder, a.id+"."+name))
	a.check(err)
	a.check(file.Chmod(0o644))
	return file
}

func (a *measureAgent) write(name string, value any) {
	text, err := measureJSON.Marshal(value)
	a.check(err)
	a.place(a.id+"."+name, text)
}

func (a *measureAgent) place(name string, text []byte) {
	path := measureFilepath.Join(a.folder, name)
	unfinished := measureFilepath.Join(measureFilepath.Dir(path), "unfinished."+measureFilepath.Base(path))
	a.check(measureOS.WriteFile(unfinished, text, 0o644))
	a.check(measureOS.Chmod(unfinished, 0o644))
	a.check(measureOS.Rename(unfinished, path))
}

func (a *measureAgent) check(err error) {
	if err == nil {
		return
	}
	text := measureFmt.Sprintf("%s couldn't be measured: %v", measureProgram, err)
	measureFmt.Fprintln(measureOS.Stderr, "measure:", text)
	if err := measureOS.WriteFile(measureFilepath.Join(a.folder, a.id+".failed"), []byte(text), 0o644); err != nil {
		measureFmt.Fprintln(measureOS.Stderr, "measure:", err)
	}
	measureOS.Exit(measureExitUnmeasured)
}
