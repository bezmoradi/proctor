package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/coverage"
	"runtime/debug"
	"runtime/metrics"
	"runtime/pprof"
	"runtime/trace"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	measureFolder    = "MEASURE-FOLDER"
	measureProgram   = "MEASURE-PROGRAM"
	raceVariable     = "GORACE"
	coverVariable    = "GOCOVERDIR"
	coverMeta        = "covmeta."
	betweenLooks     = 50 * time.Millisecond
	betweenSnapshots = 250 * time.Millisecond
	agentCode        = "main.(*measureAgent)."
	exitUnmeasured   = 70
	cleanupTime      = "/cpu/classes/gc/total:cpu-seconds"
	processorTime    = "/cpu/classes/total:cpu-seconds"
	leaking          = "leak"
	steadyFor        = 300 * time.Millisecond
	mostSettling     = 5 * time.Second
)

var (
	plainWord      = regexp.MustCompile(`^[a-z][a-z-]*$`)
	goroutineState = regexp.MustCompile(`^goroutine [0-9]+ .*?\[([^],]*)`)
)

var notTheProgram = map[string]bool{
	"main.startMeasuring":               true,
	"runtime.acquireSudog":              true,
	"runtime.newdefer":                  true,
	"runtime.buildTypeAssertCache":      true,
	"runtime.buildInterfaceSwitchCache": true,
	"runtime.(*timers).addHeap":         true,
}

type measureAgent struct {
	mu          sync.Mutex
	began       time.Time
	folder      string
	id          string
	number      int
	answered    int
	mode        string
	before      map[string]float64
	cpu, events *os.File
	coverLock   *os.File
	counters    string
	snapshot    time.Time
	project     []string
	ended       bool
}

var measured = startMeasuring()

func main() {
	originalMain()
	measured.end()
}

func measureExit(code int) {
	measured.end()
	os.Exit(code)
}

func measureFatal(values ...any) { measureLastWords(fmt.Sprint(values...)) }

func measureFatalf(format string, values ...any) { measureLastWords(fmt.Sprintf(format, values...)) }

func measureFatalln(values ...any) { measureLastWords(fmt.Sprintln(values...)) }

func measureLastWords(text string) {
	const callerOfFatal = 3
	if err := log.Output(callerOfFatal, text); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	measureExit(1)
}

func startMeasuring() *measureAgent {
	a := &measureAgent{began: time.Now(), folder: filepath.Join(measureFolder, measureProgram)}
	a.id = strconv.Itoa(os.Getpid()) + "-" + strconv.FormatInt(a.began.UnixNano(), 10)
	if _, err := os.Stat(a.folder); err != nil {
		fmt.Fprintf(os.Stderr, "measure: %s was built to be measured, and the folder it reports to isn't there: %v; when it runs in a container, mount $MEASURE_DIR there at the same path\n", measureProgram, err)
		os.Exit(exitUnmeasured)
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		a.check(errors.New("the program holds no build information"))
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
	if a.mode == leaking {
		runtime.MemProfileRate = 1
	}
	a.project = []string{"main.", info.Main.Path}
	for _, dependency := range info.Deps {
		a.project = append(a.project, dependency.Path)
	}
	crash := a.create("crash")
	a.check(debug.SetCrashOutput(crash, debug.CrashOptions{}))
	a.check(crash.Close())
	host, err := os.Hostname()
	a.check(err)
	a.write("started", map[string]any{
		"pid": os.Getpid(), "command": commandOf(os.Args), "host": host, "number": a.number, "race": built["-race"] == "true", "cover": built["-cover"] == "true",
	})
	a.begin(true)
	return a
}

func init() {
	measured.coverageStarted()
	go measured.watch()
}

func (a *measureAgent) watch() {
	for goesOn := true; goesOn; goesOn = a.look() {
		time.Sleep(betweenLooks)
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
	if a.counters != "" && (number != a.answered || time.Since(a.snapshot) >= betweenSnapshots) {
		a.saveCounters()
	}
	if number != a.answered {
		a.answered = number
		a.write(strconv.Itoa(number)+".answered", nil)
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
	asks, err := os.ReadDir(filepath.Join(measureFolder, "asks"))
	a.check(err)
	_, err = fmt.Sscanf(asks[len(asks)-1].Name(), "%d %s", &number, &mode)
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
		a.check(pprof.StartCPUProfile(a.cpu))
	case "trace":
		a.events = a.create(a.part("trace"))
		a.check(trace.Start(a.events))
	}
}

func (a *measureAgent) finish() {
	switch a.mode {
	case "idle":
	case leaking:
		a.write(a.part(leaking), a.leftBehind())
	case "counts":
		a.writeCounts()
	case "profile":
		pprof.StopCPUProfile()
		a.check(a.cpu.Close())
		a.writeCounts()
		runtime.GC()
		a.allocations("allocations")
	case "trace":
		trace.Stop()
		a.check(a.events.Close())
	default:
		a.check(fmt.Errorf("it is asked for %q, which it doesn't know", a.mode))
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
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	var used syscall.Rusage
	a.check(syscall.Getrusage(syscall.RUSAGE_SELF, &used))
	peak := float64(used.Maxrss)
	if runtime.GOOS != "darwin" {
		peak *= 1024
	}
	times := []metrics.Sample{{Name: cleanupTime}, {Name: processorTime}}
	metrics.Read(times)
	return map[string]float64{
		"bytes":          float64(m.TotalAlloc),
		"allocations":    float64(m.Mallocs),
		"cleanups":       float64(m.NumGC),
		"cleanup_time":   times[0].Value.Float64(),
		"available_time": times[1].Value.Float64(),
		"processor":      time.Duration(used.Utime.Nano() + used.Stime.Nano()).Seconds(),
		"peak":           peak,
	}
}

func (a *measureAgent) allocations(name string) {
	file := a.create(a.part(name))
	a.check(pprof.Lookup("allocs").WriteTo(file, 0))
	a.check(file.Close())
}

func (a *measureAgent) startAgainForRaces() {
	if strings.Contains(os.Getenv(raceVariable), a.folder) {
		a.check(os.Unsetenv(raceVariable))
		return
	}
	a.check(os.Unsetenv(raceVariable))
	self, err := os.Executable()
	a.check(err)
	races := a.create("races." + strconv.Itoa(os.Getpid()))
	a.check(races.Close())
	options := raceVariable + "=atexit_sleep_ms=0 log_path='" + strings.TrimSuffix(races.Name(), filepath.Ext(races.Name())) + "'"
	a.check(syscall.Exec(self, os.Args, append(os.Environ(), options)))
}

func (a *measureAgent) startCoverage() {
	exits := filepath.Join(a.folder, "exits")
	lock, err := os.Create(filepath.Join(a.folder, "lock"))
	a.check(err)
	a.check(syscall.Flock(int(lock.Fd()), syscall.LOCK_EX))
	a.check(os.Setenv(coverVariable, exits))
	a.coverLock = lock
}

func (a *measureAgent) coverageStarted() {
	if a.coverLock == nil {
		return
	}
	a.check(a.coverLock.Close())
	a.check(os.Unsetenv(coverVariable))
	metas, err := filepath.Glob(filepath.Join(a.folder, "exits", coverMeta+"*"))
	a.check(err)
	if len(metas) != 1 {
		a.check(fmt.Errorf("%s needs the data of exactly one build, not of %d", a.folder, len(metas)))
	}
	build := strings.TrimPrefix(filepath.Base(metas[0]), coverMeta)
	a.counters = "covcounters." + build + "." + strings.ReplaceAll(a.id, "-", ".")
}

func (a *measureAgent) saveCounters() {
	var counters bytes.Buffer
	a.check(coverage.WriteCounters(&counters))
	a.place(filepath.Join("snapshots", a.counters), counters.Bytes())
	a.snapshot = time.Now()
}

type leftBehind struct {
	Seconds    float64            `json:"seconds"`
	Goroutines map[string]float64 `json:"goroutines"`
	Stuck      map[string]float64 `json:"stuck"`
	Files      map[string]float64 `json:"files"`
	Memory     map[string]float64 `json:"memory"`
}

func commandOf(args []string) string {
	if len(args) > 1 && plainWord.MatchString(args[1]) {
		return args[1]
	}
	return ""
}

func (a *measureAgent) leftBehind() leftBehind {
	a.settle()
	runtime.GC()
	runtime.GC()
	stuck := pprof.Lookup("goroutineleak")
	if stuck == nil {
		a.check(errors.New("this version of Go has no goroutineleak profile"))
	}
	a.check(stuck.WriteTo(io.Discard, 0))
	left := leftBehind{Seconds: time.Since(a.began).Seconds(), Files: a.openFiles(), Memory: a.memory()}
	left.Goroutines, left.Stuck = a.goroutines()
	return left
}

func (a *measureAgent) settle() {
	count, since := runtime.NumGoroutine(), time.Now()
	for until := time.Now().Add(mostSettling); time.Now().Before(until) && time.Since(since) < steadyFor; time.Sleep(betweenLooks) {
		if now := runtime.NumGoroutine(); now != count {
			count, since = now, time.Now()
		}
	}
}

func (a *measureAgent) goroutines() (all, stuck map[string]float64) {
	text := make([]byte, 1<<20)
	for {
		if n := runtime.Stack(text, true); n < len(text) {
			text = text[:n]
			break
		}
		text = make([]byte, 2*len(text))
	}
	all, stuck = map[string]float64{}, map[string]float64{}
	for block := range strings.SplitSeq(string(text), "\n\n") {
		header, rest, _ := strings.Cut(block, "\n")
		state := goroutineState.FindStringSubmatch(header)
		if state == nil {
			a.check(fmt.Errorf("a goroutine's first line can't be read: %q", header))
		}
		if strings.Contains(rest, agentCode) {
			continue
		}
		where := a.whereWaits(rest, state[1])
		all[where]++
		if strings.Contains(state[1], "(leaked)") {
			stuck[where]++
		}
	}
	return all, stuck
}

func (a *measureAgent) whereWaits(stack, state string) string {
	first, own, startedBy := "", "", "at its start"
	lines := strings.Split(stack, "\n")
	for i := 0; i+1 < len(lines); i += 2 {
		place := " (" + filepath.Base(strings.Fields(lines[i+1] + " ?")[0]) + ")"
		if creator, ok := strings.CutPrefix(lines[i], "created by "); ok {
			creator, _, _ = strings.Cut(creator, " in goroutine")
			startedBy = "by " + creator + place
			break
		}
		function := lines[i][:max(0, strings.LastIndex(lines[i], "("))]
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
	return "started " + startedBy + ", in " + own + " [" + strings.TrimSuffix(state, " (leaked)") + "]"
}

func (a *measureAgent) ofProject(function string) bool {
	for _, path := range a.project {
		if strings.HasPrefix(function, path) {
			return true
		}
	}
	return false
}

func (a *measureAgent) openFiles() map[string]float64 {
	entries, err := os.ReadDir("/dev/fd")
	a.check(err)
	kinds := map[int]string{
		syscall.S_IFREG: "file", syscall.S_IFDIR: "folder", syscall.S_IFSOCK: "socket", syscall.S_IFIFO: "pipe", syscall.S_IFCHR: "device",
	}
	open := map[string]float64{}
	for _, entry := range entries {
		number, err := strconv.Atoi(entry.Name())
		a.check(err)
		var about syscall.Stat_t
		if err := syscall.Fstat(number, &about); errors.Is(err, syscall.EBADF) {
			continue
		} else if err != nil {
			a.check(err)
		}
		kind, ok := kinds[int(about.Mode)&syscall.S_IFMT]
		if !ok {
			kind = "other"
		}
		open[kind]++
	}
	return open
}

func (a *measureAgent) memory() map[string]float64 {
	records := make([]runtime.MemProfileRecord, 1024)
	for {
		n, ok := runtime.MemProfile(records, false)
		if ok {
			records = records[:n]
			break
		}
		records = make([]runtime.MemProfileRecord, 2*n)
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
	frames := runtime.CallersFrames(stack)
	for more := true; more; {
		var frame runtime.Frame
		frame, more = frames.Next()
		if strings.Contains(frame.Function, agentCode) || notTheProgram[frame.Function] {
			return ""
		}
		if frame.Function == "" || strings.HasPrefix(frame.Function, "runtime.") || strings.HasPrefix(frame.Function, "internal/runtime/") {
			continue
		}
		place := frame.Function + " (" + filepath.Base(frame.File) + ":" + strconv.Itoa(frame.Line) + ")"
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

func (a *measureAgent) part(name string) string { return strconv.Itoa(a.number) + "." + name }

func (a *measureAgent) create(name string) *os.File {
	file, err := os.Create(filepath.Join(a.folder, a.id+"."+name))
	a.check(err)
	a.check(file.Chmod(0o644))
	return file
}

func (a *measureAgent) write(name string, value any) {
	text, err := json.Marshal(value)
	a.check(err)
	a.place(a.id+"."+name, text)
}

func (a *measureAgent) place(name string, text []byte) {
	path := filepath.Join(a.folder, name)
	unfinished := filepath.Join(filepath.Dir(path), "unfinished."+filepath.Base(path))
	a.check(os.WriteFile(unfinished, text, 0o644))
	a.check(os.Chmod(unfinished, 0o644))
	a.check(os.Rename(unfinished, path))
}

func (a *measureAgent) check(err error) {
	if err == nil {
		return
	}
	text := fmt.Sprintf("%s couldn't be measured: %v", measureProgram, err)
	fmt.Fprintln(os.Stderr, "measure:", text)
	if err := os.WriteFile(filepath.Join(a.folder, a.id+".failed"), []byte(text), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "measure:", err)
	}
	os.Exit(exitUnmeasured)
}
