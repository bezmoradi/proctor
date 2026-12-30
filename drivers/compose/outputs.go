package compose

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol"
)

const (
	maxCopiedFiles = 4096
	maxCopiedBytes = 64 << 20
	copyTimeout    = time.Minute
	missingFile    = "Could not find the file"
)

type budget struct {
	files int
	bytes int64
}

type copied struct {
	path    string
	exists  bool
	files   int
	bytes   int64
	skipped int
	reasons []string
}

func (c *copied) skip(reason string) {
	c.skipped++
	if !slices.Contains(c.reasons, reason) {
		c.reasons = append(c.reasons, reason)
	}
}

func (c *copied) fact() map[string]any {
	m := map[string]any{"path": c.path, "exists": c.exists, "files": c.files, "bytes": c.bytes, "skipped": c.skipped}
	switch {
	case !c.exists:
		m["reason"] = fmt.Sprintf("the job left nothing at %s", c.path)
	case len(c.reasons) > 0:
		m["reason"] = fmt.Sprintf("%d entries weren't copied: %s", c.skipped, strings.Join(c.reasons, "; "))
	}
	return m
}

func (o outcome) addOutputs(fact map[string]any) {
	if o.folder == "" {
		return
	}
	fact["outputs_folder"] = o.folder
	fact["outputs"] = o.outputs
}

func (p *proc) copyOutputs(ctx context.Context) (string, []map[string]any, error) {
	if len(p.j.Outputs) == 0 {
		return "", nil, nil
	}
	fail := func(format string, args ...any) (string, []map[string]any, error) {
		return "", nil, protocol.Errorf(protocol.CauseDriverFailed, "job %s: cannot copy its outputs: %s (%s)", p.j.Name, fmt.Sprintf(format, args...), connectionRule)
	}
	base := p.d.conn.outputs
	if err := outputsFolder(base); err != nil {
		return fail("outputs_dir: %v", err)
	}
	folder := p.j.Name + "-" + strings.TrimPrefix(p.name, containerPrefix)
	root := filepath.Join(base, folder)
	if err := os.Mkdir(root, 0o755); err != nil {
		return fail("%v", err)
	}
	ctx, cancel := context.WithTimeout(ctx, copyTimeout)
	defer cancel()
	b := &budget{files: maxCopiedFiles, bytes: maxCopiedBytes}
	list := make([]map[string]any, 0, len(p.j.Outputs))
	for _, out := range p.j.Outputs {
		c, err := copyOut(ctx, p.d.docker, p.name, out, root, b)
		if err != nil {
			err = errors.Join(err, os.RemoveAll(root))
			if errors.Is(err, errCopyCut) {
				return "", nil, protocol.Errorf(protocol.CauseTimeout, "job %s: copying %s out of its container: %v", p.j.Name, out, err)
			}
			return "", nil, protocol.Errorf(protocol.CauseQueryError, "job %s: copying %s out of its container failed: %v", p.j.Name, out, err)
		}
		list = append(list, c.fact())
	}
	return folder, list, nil
}

var errCopyCut = errors.New("docker cp didn't finish in time")

func copyOut(ctx context.Context, docker, container, from, root string, b *budget) (*copied, error) {
	c := &copied{path: from}
	cmd := exec.CommandContext(ctx, docker, "cp", container+":"+from, "-")
	cmd.Env = dockerEnv(docker)
	cmd.Dir = "/"
	var errOut bytes.Buffer
	cmd.Stderr = &errOut
	stream, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		if ctx.Err() != nil {
			return nil, errCopyCut
		}
		return nil, err
	}
	readErr := c.unpack(tar.NewReader(stream), from, root, b)
	_, _ = io.Copy(io.Discard, stream)
	waitErr := cmd.Wait()
	switch {
	case ctx.Err() != nil && waitErr != nil:
		return nil, errCopyCut
	case readErr != nil:
		return nil, readErr
	case waitErr != nil && !c.exists && strings.Contains(errOut.String(), missingFile):
		return c, nil
	case waitErr != nil:
		return nil, errors.New(lastLine(errOut.String(), waitErr.Error()))
	}
	return c, nil
}

func (c *copied) unpack(tr *tar.Reader, from, root string, b *budget) error {
	parent := filepath.Join(root, filepath.FromSlash(path.Dir(from)))
	first := path.Base(from)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			if !c.exists {
				return nil
			}
			return fmt.Errorf("docker cp's archive: %v", err)
		}
		name := path.Clean(h.Name)
		if name != first && !strings.HasPrefix(name, first+"/") {
			return fmt.Errorf("docker cp's archive holds %q, outside %s", h.Name, from)
		}
		c.exists = true
		dest := filepath.Join(parent, filepath.FromSlash(name))
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(dest, h.FileInfo().Mode().Perm()&^0o022|0o700); err != nil {
				return err
			}
		case tar.TypeReg:
			if b.files == 0 || h.Size > b.bytes {
				c.skip(fmt.Sprintf("past the limit of %d files and %d MiB a run", maxCopiedFiles, maxCopiedBytes>>20))
				continue
			}
			if err := c.write(tr, dest, h); err != nil {
				return err
			}
			b.files--
			b.bytes -= h.Size
		default:
			c.skip("only regular files and folders are copied, never a link, device or other entry")
		}
	}
}

func (c *copied) write(r io.Reader, dest string, h *tar.Header) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, h.FileInfo().Mode().Perm()&^0o022|0o600)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("docker cp's archive holds %s twice", h.Name)
		}
		return err
	}
	n, err := io.CopyN(f, r, h.Size)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	c.files++
	c.bytes += n
	return nil
}
