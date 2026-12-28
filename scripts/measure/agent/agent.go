package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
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
	exitUnmeasured   = 70
	cleanupTime      = "/cpu/classes/gc/total:cpu-seconds"
	processorTime    = "/cpu/classes/total:cpu-seconds"
)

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
	crash := a.create("crash")
	a.check(debug.SetCrashOutput(crash, debug.CrashOptions{}))
	a.check(crash.Close())
	a.number, a.mode = a.asked()
	a.answered = a.number
	host, err := os.Hostname()
	a.check(err)
	a.write("started", map[string]any{
		"pid": os.Getpid(), "host": host, "number": a.number, "race": built["-race"] == "true", "cover": built["-cover"] == "true",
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
	options := raceVariable + "=atexit_sleep_ms=0 log_path='" + filepath.Join(a.folder, a.id+".races") + "'"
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
