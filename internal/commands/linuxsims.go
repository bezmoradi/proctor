package commands

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

//go:embed linux.sum
var linuxSums string

var ReleaseDownloads = "https://github.com/bezmoradi/proctor/releases/download"

const (
	envReleaseDownloads = "PROCTOR_RELEASE_DOWNLOADS"
	simsTimeout         = 10 * time.Minute
	simsArchiveLimit    = 1 << 30
	simsProgramLimit    = 256 << 20
)

var simPlatforms = []string{"linux/amd64", "linux/arm64"}

type pinnedProgram struct {
	name, sum string
}

func linuxPins(arch string) ([]pinnedProgram, error) {
	var out []pinnedProgram
	for i, line := range strings.Split(strings.TrimSpace(linuxSums), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		f := strings.Fields(line)
		if len(f) != 2 || len(f[0]) != 64 {
			return nil, fmt.Errorf("the built-in linux.sum line %d isn't \"<sha256>  linux/<arch>/<program>\"", i+1)
		}
		parts := strings.Split(f[1], "/")
		if len(parts) != 3 || parts[0] != "linux" {
			return nil, fmt.Errorf("the built-in linux.sum line %d names %q, not linux/<arch>/<program>", i+1, f[1])
		}
		if parts[1] == arch {
			out = append(out, pinnedProgram{name: parts[2], sum: f[0]})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out, nil
}

func archiveURL(arch string) string {
	base := ReleaseDownloads
	if v := os.Getenv(envReleaseDownloads); v != "" {
		base = v
	}
	name := fmt.Sprintf("proctor-%s-linux-%s", Version, arch)
	return fmt.Sprintf("%s/v%s/%s.tar.gz", strings.TrimSuffix(base, "/"), Version, name)
}

func writeLinuxSims(dir, platform string) ([]string, error) {
	arch, ok := strings.CutPrefix(platform, "linux/")
	if !ok || !slices.Contains(simPlatforms, platform) {
		return nil, fmt.Errorf("--platform takes %s, the platform Docker runs, which docker version --format '{{.Server.Os}}/{{.Server.Arch}}' prints, not %q", strings.Join(simPlatforms, " or "), platform)
	}
	pins, err := linuxPins(arch)
	if err != nil {
		return nil, err
	}
	if len(pins) == 0 && strings.TrimSpace(linuxSums) != "" {
		return nil, fmt.Errorf("this proctor (%s) holds no checksums of the programs for %s", Version, platform)
	}
	if len(pins) == 0 {
		return nil, fmt.Errorf("this proctor (%s) isn't a release build, so it holds no checksums of a release's linux programs and no release archive matches it; cross-build proctor-sim and proctor-spy from the source it was built from with Go, as docs/reference/drivers/fakes.md#simulators-in-containers shows", Version)
	}
	if err := simsFolder(dir); err != nil {
		return nil, err
	}
	url := archiveURL(arch)
	ctx, cancel := context.WithTimeout(context.Background(), simsTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "proctor/"+Version)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("downloading %s: %v", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("downloading %s: HTTP %d", url, resp.StatusCode)
	}
	gz, err := gzip.NewReader(io.LimitReader(resp.Body, simsArchiveLimit))
	if err != nil {
		return nil, fmt.Errorf("%s isn't a gzip archive: %v", url, err)
	}
	want := map[string]string{}
	for _, p := range pins {
		want[p.name] = p.sum
	}
	prefix := fmt.Sprintf("proctor-%s-linux-%s/", Version, arch)
	temps := map[string]string{}
	defer func() {
		for _, t := range temps {
			os.Remove(t)
		}
	}()
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("reading %s: %v", url, err)
		}
		name, inside := strings.CutPrefix(h.Name, prefix)
		sum, wanted := want[name]
		if !inside || !wanted || h.Typeflag != tar.TypeReg || path.Base(name) != name {
			continue
		}
		if _, dup := temps[name]; dup {
			return nil, fmt.Errorf("%s holds %s twice", url, name)
		}
		tmp, err := verifiedTemp(dir, name, sum, tr)
		if err != nil {
			return nil, fmt.Errorf("%s from %s: %v", name, url, err)
		}
		temps[name] = tmp
	}
	var missing []string
	for _, p := range pins {
		if _, ok := temps[p.name]; !ok {
			missing = append(missing, p.name)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("%s doesn't hold %s", url, strings.Join(missing, ", "))
	}
	var written []string
	for _, p := range pins {
		dest := filepath.Join(dir, p.name)
		if fi, err := os.Lstat(dest); err == nil && !fi.Mode().IsRegular() {
			return nil, fmt.Errorf("%s isn't a regular file", dest)
		} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		if err := os.Rename(temps[p.name], dest); err != nil {
			return nil, err
		}
		delete(temps, p.name)
		written = append(written, p.name)
	}
	return written, nil
}

func verifiedTemp(dir, name, sum string, r io.Reader) (string, error) {
	tmp, err := os.CreateTemp(dir, ".sim-*")
	if err != nil {
		return "", err
	}
	h := sha256.New()
	n, werr := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(r, simsProgramLimit+1))
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr); err != nil {
		os.Remove(tmp.Name())
		return "", err
	}
	if n > simsProgramLimit {
		os.Remove(tmp.Name())
		return "", fmt.Errorf("is larger than %d MiB", simsProgramLimit>>20)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != sum {
		os.Remove(tmp.Name())
		return "", fmt.Errorf("has SHA-256 %s, but this proctor pins %s; nothing was written", got, sum)
	}
	if err := os.Chmod(tmp.Name(), 0o755); err != nil {
		os.Remove(tmp.Name())
		return "", err
	}
	return tmp.Name(), nil
}

func simsFolder(dir string) error {
	fi, err := os.Lstat(dir)
	switch {
	case err == nil && (fi.Mode()&fs.ModeSymlink != 0 || !fi.IsDir()):
		return fmt.Errorf("%s isn't a folder, or is a symbolic link", dir)
	case err == nil:
		return nil
	case errors.Is(err, fs.ErrNotExist):
		return os.MkdirAll(dir, 0o700)
	}
	return err
}
