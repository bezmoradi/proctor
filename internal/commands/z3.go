package commands

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"proctor/internal/toolpath"
)

const (
	z3Version   = "5.5.0"
	z3Program   = "proctor-z3"
	z3Folder    = "z3"
	z3Downloads = "https://github.com/Z3Prover/z3/releases/download/z3-" + z3Version + "/"
	z3Member    = "z3_solver-" + z3Version + ".0.data/data/bin/z3"
	z3Timeout   = 10 * time.Minute
)

type z3Pin struct {
	wheel, wheelSum, programSum string
}

var z3Pins = map[string]z3Pin{
	"linux/amd64": {
		"z3_solver-5.5.0.0-py3-none-manylinux_2_27_x86_64.whl",
		"fd14a8733748c4e5a6f8aa458ab592753436c97ee0900a17bcfd6f618bc7d060",
		"da6ff4e0768c4deb4fff02b9feb77d7f0a300fcef85dccb96dff896330e874fa",
	},
	"linux/arm64": {
		"z3_solver-5.5.0.0-py3-none-manylinux_2_38_aarch64.whl",
		"c5b8e9128dc835a341ab603541e8439af2c8643ee90900f77dc37e8edd6442f4",
		"61a9fdcb995c7d0a8f63d9afed24bf60415362458c24a6ba19b9d4678aadb59a",
	},
	"darwin/amd64": {
		"z3_solver-5.5.0.0-py3-none-macosx_13_0_x86_64.whl",
		"a48f023c77cbd15a9b1a91289e72a4cf186670478a06434e1bc77c98c76b2374",
		"925b53d178c6bcc9f6c91ab4a47d6295a991cba710b92328a9ce5aaab35e04cc",
	},
	"darwin/arm64": {
		"z3_solver-5.5.0.0-py3-none-macosx_13_0_arm64.whl",
		"e891d3a0e31f5899d3beed8345b4565787cb59d9e2bb205ec86a776674096e89",
		"f14c495a26147f522d49e0ee82f875163b36599d39ebbaa8e6559f669f0e56b0",
	},
}

func findZ3(ctx context.Context, who string, stderr io.Writer) (string, error) {
	platform := runtime.GOOS + "/" + runtime.GOARCH
	pin, ok := z3Pins[platform]
	if !ok {
		known := make([]string, 0, len(z3Pins))
		for p := range z3Pins {
			known = append(known, p)
		}
		slices.Sort(known)
		return "", fmt.Errorf("Z3 %s, which settles the proofs, has no program for %s; run this on %s", z3Version, platform, strings.Join(known, ", "))
	}
	own, err := toolpath.OwnFolder()
	if err != nil {
		return "", fmt.Errorf("can't find the folder of this proctor, where Z3 may sit: %w", err)
	}
	beside := filepath.Join(own, z3Program)
	if _, err := os.Lstat(beside); err == nil {
		if err := checkProgram(beside, pin.programSum, false); err != nil {
			return "", fmt.Errorf("%w; put Z3 %s's own program there, or remove the file, and Proctor downloads it", err, z3Version)
		}
		return beside, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	dir, replaced, err := programCache{
		who: who, folders: []string{z3Folder}, name: z3Version + "-" + runtime.GOOS + "-" + runtime.GOARCH,
		pins: []pinnedProgram{{z3Program, pin.programSum}}, limit: z3Timeout,
		waiting: "another proctor is downloading Z3",
		remedy:  fmt.Sprintf("put Z3 %s's program beside proctor instead", z3Version),
		fetch: func(ctx context.Context, dir string) error {
			fmt.Fprintf(stderr, "%s: downloading Z3 %s from %s\n", who, z3Version, z3Downloads+pin.wheel)
			return downloadZ3(ctx, dir, pin)
		},
	}.place(ctx, stderr)
	if err != nil {
		return "", err
	}
	if replaced != nil {
		fmt.Fprintf(stderr, "%s: replaced Z3 in %s, since %s\n", who, dir, safe(replaced.Error()))
	}
	return filepath.Join(dir, z3Program), nil
}

func downloadZ3(ctx context.Context, dir string, pin z3Pin) error {
	url := z3Downloads + pin.wheel
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "proctor/"+Version)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("downloading Z3 %s, which settles the proofs: %w", z3Version, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("downloading %s: HTTP %d", url, resp.StatusCode)
	}
	wheel, err := verifiedTemp(dir, pin.wheelSum, resp.Body)
	if err != nil {
		return fmt.Errorf("%s: %w", url, err)
	}
	if err := unpackZ3(wheel, dir, pin.programSum); err != nil {
		return fmt.Errorf("%s: %w", url, err)
	}
	return os.Remove(wheel)
}

func unpackZ3(wheel, dir, sum string) (err error) {
	z, err := zip.OpenReader(wheel)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, z.Close()) }()
	member, err := z.Open(z3Member)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, member.Close()) }()
	program, err := verifiedTemp(dir, sum, member)
	if err != nil {
		return fmt.Errorf("%s: %w", z3Member, err)
	}
	return os.Rename(program, filepath.Join(dir, z3Program))
}
