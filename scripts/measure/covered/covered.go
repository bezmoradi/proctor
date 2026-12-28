package covered

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime/coverage"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	coverInto        = "COVERAGE-FOLDER"
	coverVariable    = "GOCOVERDIR"
	coverMeta        = "covmeta."
	betweenSnapshots = 250 * time.Millisecond
)

var coverFolder, coverLock = startCoverage()

func startCoverage() (string, *os.File) {
	self, err := os.Executable()
	coverMust(err)
	folder := filepath.Join(coverInto, filepath.Base(self))
	exits := filepath.Join(folder, "exits")
	for _, needed := range []string{exits, filepath.Join(folder, "started"), filepath.Join(folder, "snapshots")} {
		coverMust(os.MkdirAll(needed, 0o755))
	}
	oneAtATime, err := os.Create(filepath.Join(folder, "lock"))
	coverMust(err)
	coverMust(syscall.Flock(int(oneAtATime.Fd()), syscall.LOCK_EX))
	coverMust(os.Setenv(coverVariable, exits))
	return folder, oneAtATime
}

func init() {
	coverMust(coverLock.Close())
	coverMust(os.Unsetenv(coverVariable))
	marker, err := os.CreateTemp(filepath.Join(coverFolder, "started"), "")
	coverMust(err)
	coverMust(marker.Close())
	metas, err := filepath.Glob(filepath.Join(coverFolder, "exits", coverMeta+"*"))
	coverMust(err)
	if len(metas) != 1 {
		panic(coverFolder + " needs the data of exactly one build, not of " + strconv.Itoa(len(metas)))
	}
	build := strings.TrimPrefix(filepath.Base(metas[0]), coverMeta)
	name := "covcounters." + build + "." + strconv.Itoa(os.Getpid()) + "." + strconv.FormatInt(time.Now().UnixNano(), 10)
	go func() {
		for {
			time.Sleep(betweenSnapshots)
			var counters bytes.Buffer
			coverMust(coverage.WriteCounters(&counters))
			unfinished := filepath.Join(coverFolder, "snapshots", "unfinished."+name)
			coverMust(os.WriteFile(unfinished, counters.Bytes(), 0o600))
			coverMust(os.Rename(unfinished, filepath.Join(coverFolder, "snapshots", name)))
		}
	}()
}

func coverMust(err error) {
	if err != nil {
		panic(err)
	}
}
