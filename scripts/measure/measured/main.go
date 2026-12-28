package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"runtime/trace"

	"proctor/internal/commands"
)

const (
	whatVariable   = "PROCTOR_MEASURE_WHAT"
	folderVariable = "PROCTOR_MEASURE_FOLDER"
)

func main() {
	what, folder := os.Getenv(whatVariable), os.Getenv(folderVariable)
	for _, name := range []string{whatVariable, folderVariable} {
		must(os.Unsetenv(name))
	}
	finish := func() {}
	switch what {
	case "":
	case "counts":
		finish = func() { writeCounts(folder) }
	case "profile":
		cpu := create(folder, "cpu.pprof")
		must(pprof.StartCPUProfile(cpu))
		finish = func() {
			pprof.StopCPUProfile()
			must(cpu.Close())
			writeCounts(folder)
			runtime.GC()
			allocations := create(folder, "allocations.pprof")
			must(pprof.Lookup("allocs").WriteTo(allocations, 0))
			must(allocations.Close())
		}
	case "trace":
		events := create(folder, "trace")
		must(trace.Start(events))
		finish = func() {
			trace.Stop()
			must(events.Close())
		}
	default:
		panic(whatVariable + " is " + what + ", not counts, profile or trace")
	}
	code := commands.Execute(os.Args[1:], os.Stdout, os.Stderr)
	finish()
	os.Exit(code)
}

func writeCounts(folder string) {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	file := create(folder, "counts.json")
	must(json.NewEncoder(file).Encode(map[string]float64{
		"bytes":       float64(m.TotalAlloc),
		"allocations": float64(m.Mallocs),
		"cleanups":    float64(m.NumGC),
		"cleanup_cpu": m.GCCPUFraction,
	}))
	must(file.Close())
}

func create(folder, name string) *os.File {
	file, err := os.Create(filepath.Join(folder, name))
	must(err)
	return file
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}
