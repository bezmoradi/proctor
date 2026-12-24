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
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"proctor/internal/lifecycle"
	"proctor/internal/toolpath"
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

const simsLocalPrefix = "proctor-sims-linux-"

var simsVersion = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z._+-]*$`)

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

func simsPins(platform string) (string, []pinnedProgram, error) {
	arch, ok := strings.CutPrefix(platform, "linux/")
	if !ok || !slices.Contains(simPlatforms, platform) {
		return "", nil, fmt.Errorf("--platform takes %s, the platform Docker runs, which docker version --format '{{.Server.Os}}/{{.Server.Arch}}' prints, not %q", strings.Join(simPlatforms, " or "), platform)
	}
	pins, err := linuxPins(arch)
	if err != nil {
		return "", nil, err
	}
	if len(pins) == 0 && strings.TrimSpace(linuxSums) != "" {
		return "", nil, fmt.Errorf("this proctor (%s) holds no checksums of the programs for %s", Version, platform)
	}
	if len(pins) == 0 {
		return "", nil, fmt.Errorf("this proctor (%s) wasn't built by scripts/build.sh or a release, so it holds no checksums of Linux programs to check any with; build it with scripts/build.sh, which cross-builds them into %s<arch> beside it, or install a release", Version, simsLocalPrefix)
	}
	return arch, pins, nil
}

func localSims(arch string, pins []pinnedProgram) (string, error) {
	dir, err := toolpath.OwnFolder()
	if err != nil {
		return "", fmt.Errorf("can't find the folder of this proctor, where the programs may sit: %v", err)
	}
	places := []string{filepath.Join(dir, simsLocalPrefix+arch)}
	if runtime.GOOS == "linux" && runtime.GOARCH == arch {
		places = append(places, dir)
	}
	for _, place := range places {
		present := false
		for _, p := range pins {
			if _, err := os.Lstat(filepath.Join(place, p.name)); err == nil {
				present = true
			}
		}
		if !present {
			continue
		}
		for _, p := range pins {
			if err := checkProgram(filepath.Join(place, p.name), p.sum, false); err != nil {
				return "", fmt.Errorf("%v; install this proctor's release again, or build it again with scripts/build.sh, so the programs beside it are its own", err)
			}
		}
		return place, nil
	}
	return "", nil
}

func checkProgram(file, sum string, everyone bool) error {
	fi, err := os.Lstat(file)
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("%s isn't a regular file", file)
	}
	if everyone && fi.Mode().Perm() != 0o755 {
		return fmt.Errorf("%s has mode %04o, not 0755", file, fi.Mode().Perm())
	}
	f, err := os.OpenFile(file, os.O_RDONLY|noFollow|nonBlock, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !os.SameFile(fi, st) {
		return fmt.Errorf("%s changed while it was read", file)
	}
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(f, simsProgramLimit+1)); err != nil {
		return fmt.Errorf("reading %s: %v", file, err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != sum {
		return fmt.Errorf("%s has SHA-256 %s, but this proctor pins %s", file, got, sum)
	}
	return nil
}

func cachedSims(arch string, pins []pinnedProgram, stderr io.Writer) (string, error) {
	base, err := os.UserCacheDir()
	if err == nil && !filepath.IsAbs(base) {
		err = fmt.Errorf("%q isn't an absolute path", base)
	}
	if err != nil {
		return "", fmt.Errorf("can't find this user's cache folder (%v); give a folder to write the programs into instead", err)
	}
	if !simsVersion.MatchString(Version) {
		return "", fmt.Errorf("this proctor's version %q can't name a folder", Version)
	}
	root := filepath.Join(base, "proctor", "sims", Version)
	if err := os.MkdirAll(base, 0o700); err != nil {
		return "", err
	}
	for _, d := range []string{filepath.Join(base, "proctor"), filepath.Join(base, "proctor", "sims"), root} {
		if err := simsCacheFolder(d); err != nil {
			return "", err
		}
	}
	dest := filepath.Join(root, "linux-"+arch)
	if cacheProblem(dest, pins) == nil {
		return dest, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), simsTimeout)
	defer cancel()
	unlock, err := lifecycle.Lock(ctx, dest+".lock", func() {
		fmt.Fprintf(stderr, "proctor sims download: another proctor is downloading the sims for linux/%s; waiting for it to end\n", arch)
	})
	if err != nil {
		return "", fmt.Errorf("locking %s: %v", dest+".lock", err)
	}
	defer unlock()
	problem := cacheProblem(dest, pins)
	if problem == nil {
		return dest, nil
	}
	left, err := filepath.Glob(filepath.Join(root, ".linux-"+arch+"-*"))
	if err != nil {
		return "", err
	}
	for _, l := range left {
		removeLeftover(l, stderr)
	}
	tmp, err := os.MkdirTemp(root, ".linux-"+arch+"-")
	if err != nil {
		return "", err
	}
	defer removeLeftover(tmp, stderr)
	written, err := writeLinuxSims(ctx, tmp, arch, pins, "")
	if err != nil {
		return "", err
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		return "", err
	}
	_, statErr := os.Lstat(dest)
	if statErr == nil {
		old := tmp + "-old"
		if err := os.Rename(dest, old); err != nil {
			return "", err
		}
		defer removeLeftover(old, stderr)
	}
	if err := os.Rename(tmp, dest); err != nil {
		return "", err
	}
	if statErr == nil {
		fmt.Fprintf(stderr, "proctor sims download: replaced %s, since %s; downloaded %s for linux/%s from release %s, each matching its pinned SHA-256\n", dest, safe(problem.Error()), strings.Join(written, ", "), arch, Version)
	} else {
		fmt.Fprintf(stderr, "proctor sims download: downloaded %s for linux/%s from release %s into %s, each matching its pinned SHA-256\n", strings.Join(written, ", "), arch, Version, dest)
	}
	return dest, nil
}

func removeLeftover(dir string, stderr io.Writer) {
	if err := os.RemoveAll(dir); err != nil {
		fmt.Fprintf(stderr, "proctor sims download: the temporary download folder %s couldn't be removed (%v); remove it by hand\n", dir, err)
	}
}

func cacheProblem(dest string, pins []pinnedProgram) error {
	fi, err := os.Lstat(dest)
	if err != nil {
		return err
	}
	if p := foreignEntry(dest, fi, true); p != "" {
		return errors.New(p)
	}
	if fi.Mode().Perm() != 0o755 {
		return fmt.Errorf("%s has mode %04o, not 0755", dest, fi.Mode().Perm())
	}
	for _, p := range pins {
		if err := checkProgram(filepath.Join(dest, p.name), p.sum, true); err != nil {
			return err
		}
	}
	return nil
}

func simsCacheFolder(dir string) error {
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if p := foreignEntry(dir, fi, true); p != "" {
		return errors.New(p)
	}
	if fi.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("%s can be written by other users (mode %04o)", dir, fi.Mode().Perm())
	}
	return nil
}

func writeLinuxSims(ctx context.Context, dir, arch string, pins []pinnedProgram, from string) ([]string, error) {
	if err := simsFolder(dir); err != nil {
		return nil, err
	}
	temps := map[string]string{}
	defer func() {
		for _, t := range temps {
			os.Remove(t)
		}
	}()
	var err error
	if from != "" {
		err = copySims(from, dir, pins, temps)
	} else {
		err = downloadSims(ctx, dir, arch, pins, temps)
	}
	if err != nil {
		return nil, err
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

func copySims(from, dir string, pins []pinnedProgram, temps map[string]string) error {
	for _, p := range pins {
		file := filepath.Join(from, p.name)
		f, err := os.OpenFile(file, os.O_RDONLY|noFollow|nonBlock, 0)
		if err != nil {
			return err
		}
		tmp, err := verifiedTemp(dir, p.sum, f)
		f.Close()
		if err != nil {
			return fmt.Errorf("%s: %v", file, err)
		}
		temps[p.name] = tmp
	}
	return nil
}

func downloadSims(ctx context.Context, dir, arch string, pins []pinnedProgram, temps map[string]string) error {
	url := archiveURL(arch)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "proctor/"+Version)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("downloading %s: %v", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return fmt.Errorf("downloading %s: HTTP 404: no release %s is published there; a build that isn't a release takes these programs from the %s%s folder scripts/build.sh writes beside it, so keep that folder beside proctor", url, Version, simsLocalPrefix, arch)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("downloading %s: HTTP %d", url, resp.StatusCode)
	}
	gz, err := gzip.NewReader(io.LimitReader(resp.Body, simsArchiveLimit))
	if err != nil {
		return fmt.Errorf("%s isn't a gzip archive: %v", url, err)
	}
	want := map[string]string{}
	for _, p := range pins {
		want[p.name] = p.sum
	}
	prefix := fmt.Sprintf("proctor-%s-linux-%s/", Version, arch)
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("reading %s: %v", url, err)
		}
		name, inside := strings.CutPrefix(h.Name, prefix)
		sum, wanted := want[name]
		if !inside || !wanted || h.Typeflag != tar.TypeReg || path.Base(name) != name {
			continue
		}
		if _, dup := temps[name]; dup {
			return fmt.Errorf("%s holds %s twice", url, name)
		}
		tmp, err := verifiedTemp(dir, sum, tr)
		if err != nil {
			return fmt.Errorf("%s from %s: %v", name, url, err)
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
		return fmt.Errorf("%s doesn't hold %s", url, strings.Join(missing, ", "))
	}
	return nil
}

func verifiedTemp(dir, sum string, r io.Reader) (string, error) {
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

func simsDirRefusal(dir string) string {
	fi, err := os.Lstat(dir)
	switch {
	case err != nil:
		return ""
	case fi.Mode()&fs.ModeSymlink != 0:
		return fmt.Sprintf("DIR %s is a symbolic link, which sims download never writes through; give the folder it points to, or a new one", dir)
	case !fi.IsDir():
		return fmt.Sprintf("DIR %s is %s, not a folder; give a folder, or a path where one can be made", dir, notFolder(fi.Mode()))
	}
	return ""
}

func simsFolder(dir string) error {
	_, err := os.Lstat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return os.MkdirAll(dir, 0o700)
	case err != nil:
		return err
	}
	if msg := simsDirRefusal(dir); msg != "" {
		return errors.New(msg)
	}
	return nil
}
