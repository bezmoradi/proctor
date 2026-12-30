package main

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/bezmoradi/proctor/protocol"
)

var containerNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,254}$`)

type containerTarget struct {
	name   string
	socket string
	api    *engine

	mu   sync.Mutex
	info inspected
}

func (t *containerTarget) id() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.info.ID
}

func (t *containerTarget) describe() string {
	id := t.id()
	if len(id) > 12 {
		id = id[:12]
	}
	if id == "" {
		return "container " + t.name
	}
	return fmt.Sprintf("container %s (%s)", t.name, id)
}

func parseContainer(raw map[string]any, bad func(string, ...any)) *containerTarget {
	for _, k := range slices.Sorted(maps.Keys(raw)) {
		if k != "name" && k != "socket" {
			bad("container: unknown key %q; it has name, the container's name or ID, and socket, Docker's Unix socket", k)
		}
	}
	name, _ := raw["name"].(string)
	socket, _ := raw["socket"].(string)
	switch {
	case name == "":
		bad("container.name is required: the name or ID of the running container whose files the roots name")
	case !containerNameRE.MatchString(name):
		bad("container.name %q isn't a container name or ID", name)
	}
	switch {
	case socket == "":
		bad("container.socket is required: the path of Docker's Unix socket, such as /var/run/docker.sock; the driver doesn't read DOCKER_HOST or a Docker context")
	case !clean(socket):
		bad("container.socket %q must be a clean absolute path", socket)
	}
	return &containerTarget{name: name, socket: socket}
}

func (t *containerTarget) settle(ctx context.Context) (string, bool) {
	info, err := t.api.inspect(ctx, t.name)
	switch {
	case errors.Is(err, errMissing):
		return fmt.Sprintf("container %s isn't there; start it before the run, as the environment's up script does, and give its name in the binding's container.name (%s)", t.name, bindingRule), false
	case err != nil:
		return fmt.Sprintf("container %s: %v (%s)", t.name, err, bindingRule), false
	case !info.State.Running:
		return fmt.Sprintf("container %s is %s, not running (%s)", t.name, info.State.Status, bindingRule), false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.info.ID != "" && t.info.ID != info.ID {
		return fmt.Sprintf("container %s is now another container than the one the driver became ready with; keep it in place while Proctor runs (%s)", t.name, bindingRule), true
	}
	t.info = info
	return "", false
}

func (r *root) settleContainer(ctx context.Context, t *containerTarget, repo *location) error {
	if r.real != "" {
		return nil
	}
	var at strings.Builder
	for name := range strings.SplitSeq(strings.TrimPrefix(r.given, "/"), "/") {
		at.WriteString("/" + name)
		st, err := t.api.stat(ctx, t.id(), at.String())
		switch {
		case errors.Is(err, errMissing):
			return fmt.Errorf("%s isn't in %s; give the binding's roots.%s the path of a folder there before the run starts (%s)", at.String(), t.describe(), r.name, bindingRule)
		case err != nil:
			return fmt.Errorf("%s in %s can't be read: %v (%s)", at.String(), t.describe(), err, bindingRule)
		case st.Mode&fs.ModeSymlink != 0:
			return fmt.Errorf("%s in %s is a symbolic link; give the binding's roots.%s the path of the folder itself, reached without a link, since the fs driver never follows one (%s)", at.String(), t.describe(), r.name, bindingRule)
		case !st.Mode.IsDir():
			return fmt.Errorf("%s in %s isn't a folder; give the binding's roots.%s the path of the folder whose files the steps read (%s)", at.String(), t.describe(), r.name, bindingRule)
		}
	}
	if err := t.repositoryMounts(r, repo); err != nil {
		return err
	}
	r.real = r.given
	return nil
}

func (t *containerTarget) repositoryMounts(r *root, repo *location) error {
	t.mu.Lock()
	mounts := t.info.Mounts
	t.mu.Unlock()
	for _, m := range mounts {
		if m.Type != "bind" || !filepath.IsAbs(m.Source) {
			continue
		}
		dest := path.Clean(m.Destination)
		if !within(r.given, dest) && !within(dest, r.given) {
			continue
		}
		sources := []string{m.Source}
		if real, err := filepath.EvalSymlinks(m.Source); err == nil {
			sources = append(sources, real)
		}
		for _, src := range sources {
			for _, base := range []string{repo.given, repo.real} {
				if base == "" || !within(src, base) && !within(base, src) {
					continue
				}
				return fmt.Errorf("%s in %s reaches %s, which the container mounts from %s, a folder of the repository (%s) or one that holds it, where the tested commit can plant the files a step reads; give a folder outside that mount, such as one the application writes at run time (%s)", r.given, t.describe(), m.Destination, m.Source, repo.given, bindingRule)
			}
		}
	}
	return nil
}

type centry struct {
	exists bool
	mode   fs.FileMode
	size   int64
	target string
}

func (c centry) kind() string {
	switch m := c.mode; {
	case m&fs.ModeSymlink != 0:
		return typeSymlink
	case m.IsDir():
		return typeFolder
	case m.IsRegular():
		return typeFile
	}
	return typeOther
}

func (c centry) describe() map[string]any {
	out := map[string]any{"type": c.kind()}
	switch c.kind() {
	case typeFile:
		out["size"] = c.size
		out["mode"] = modeText(c.mode)
	case typeFolder:
		out["mode"] = modeText(c.mode)
	case typeSymlink:
		out["target"] = c.target
	}
	return out
}

func (c centry) word() string {
	switch c.kind() {
	case typeFile:
		return "file"
	case typeSymlink:
		return "symbolic link"
	case typeFolder:
		return "folder"
	}
	return "special file (such as a pipe or socket)"
}

func joinPath(base, rel string) string {
	if rel == "" {
		return base
	}
	return strings.TrimSuffix(base, "/") + "/" + rel
}

func (d *driver) locateContainer(ctx context.Context, r *root, rel string) (centry, error) {
	t := d.target
	id := t.id()
	var at strings.Builder
	for name := range strings.SplitSeq(strings.TrimPrefix(r.real, "/"), "/") {
		at.WriteString("/" + name)
		st, err := t.api.stat(ctx, id, at.String())
		switch {
		case err != nil && ctx.Err() != nil:
			return centry{}, ctx.Err()
		case err == nil && st.Mode.IsDir() && st.Mode&fs.ModeSymlink == 0:
			continue
		case err != nil && !errors.Is(err, errMissing):
			return centry{}, failf(protocol.CauseQueryError, "root %s: %s in %s can't be read: %v", r.name, at.String(), t.describe(), err)
		}
		return centry{}, failf(protocol.CauseQueryError, "root %s: %s in %s is no longer a folder reached without a link, so the driver reads nothing in it; keep the root's folder where it was, not moved, replaced or linked, while Proctor runs (%s)", r.name, at.String(), t.describe(), readRule)
	}
	if rel == "" {
		st, err := t.api.stat(ctx, id, r.real)
		if err != nil {
			if ctx.Err() != nil {
				return centry{}, ctx.Err()
			}
			return centry{}, failf(protocol.CauseQueryError, "root %s: cannot read %s in %s: %v", r.name, r.real, t.describe(), err)
		}
		return centry{exists: true, mode: st.Mode, size: st.Size}, nil
	}
	parts := strings.Split(rel, "/")
	for i := range parts {
		sub := strings.Join(parts[:i+1], "/")
		st, err := t.api.stat(ctx, id, joinPath(r.real, sub))
		switch {
		case err != nil && ctx.Err() != nil:
			return centry{}, ctx.Err()
		case errors.Is(err, errMissing):
			return centry{}, nil
		case err != nil:
			return centry{}, failf(protocol.CauseQueryError, "%s/%s in %s can't be read: %v", r.name, sub, t.describe(), err)
		case i == len(parts)-1:
			return centry{exists: true, mode: st.Mode, size: st.Size, target: st.LinkTarget}, nil
		case st.Mode&fs.ModeSymlink != 0:
			return centry{}, failf(protocol.CauseUnsupportedResult, "%s/%s is a symbolic link, and the fs driver never follows one, so it can't tell what %s/%s is; read %s/%s itself to check the link (%s)", r.name, sub, r.name, rel, r.name, sub, readRule)
		case !st.Mode.IsDir():
			return centry{}, nil
		}
	}
	return centry{}, nil
}

func entryType(h *tar.Header) string {
	switch h.Typeflag {
	case tar.TypeDir:
		return typeFolder
	case tar.TypeReg, tar.TypeLink:
		return typeFile
	case tar.TypeSymlink:
		return typeSymlink
	}
	return typeOther
}

func headerMode(h *tar.Header) string {
	return fmt.Sprintf("%04o", h.Mode&0o7777)
}

func (d *driver) openArchive(ctx context.Context, r *root, rel string) (io.ReadCloser, *tar.Reader, *tar.Header, error) {
	body, err := d.target.api.archive(ctx, d.target.id(), joinPath(r.real, rel))
	switch {
	case errors.Is(err, errMissing):
		return nil, nil, nil, failf(protocol.CauseQueryError, "%s changed while the driver opened it; read it again, such as with eventually, once the program has finished writing it (%s)", shown(r, rel), readRule)
	case err != nil:
		return nil, nil, nil, err
	}
	tr := tar.NewReader(body)
	h, err := tr.Next()
	if err != nil {
		body.Close()
		if ctx.Err() != nil {
			return nil, nil, nil, ctx.Err()
		}
		return nil, nil, nil, fmt.Errorf("Docker's archive of %s can't be read: %v", shown(r, rel), err)
	}
	return body, tr, h, nil
}

func (d *driver) containerContent(ctx context.Context, r *root, rel string, want centry) (content, error) {
	body, tr, h, err := d.openArchive(ctx, r, rel)
	if err != nil {
		return content{}, err
	}
	defer body.Close()
	if h.Typeflag != tar.TypeReg || h.Size != want.size {
		return content{}, failf(protocol.CauseQueryError, "%s changed while the driver opened it; read it again, such as with eventually, once the program has finished writing it (%s)", shown(r, rel), readRule)
	}
	stop := context.AfterFunc(ctx, func() { body.Close() })
	defer stop()
	c, err := readAll(ctx, tr, keepBytes)
	if err != nil && ctx.Err() != nil {
		return c, ctx.Err()
	}
	return c, err
}

func (w *walker) containerWalk(ctx context.Context, d *driver, r *root, rel string) error {
	body, tr, first, err := d.openArchive(ctx, r, rel)
	if err != nil {
		return err
	}
	defer body.Close()
	stop := context.AfterFunc(ctx, func() { body.Close() })
	defer stop()
	if first.Typeflag != tar.TypeDir {
		return failf(protocol.CauseQueryError, "%s changed while the driver opened it; read it again, such as with eventually (%s)", shown(r, rel), readRule)
	}
	prefix := strings.TrimSuffix(first.Name, "/") + "/"
	sizes := map[string]int64{}
	modes := map[string]string{}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return failf(protocol.CauseQueryError, "Docker's archive of %s can't be read: %v", shown(r, rel), err)
		}
		name := strings.TrimSuffix(h.Name, "/")
		p, ok := strings.CutPrefix(name, strings.TrimSuffix(prefix, "/")+"/")
		if !ok || checkRelative(p) != nil {
			return failf(protocol.CauseQueryError, "Docker's archive of %s holds an entry %q outside it", shown(r, rel), h.Name)
		}
		if h.Typeflag == tar.TypeReg {
			sizes[p], modes[p] = h.Size, headerMode(h)
		}
		parts := strings.Split(p, "/")
		if slices.ContainsFunc(parts, func(n string) bool { return w.exclude[n] }) {
			continue
		}
		if len(parts) > w.limit {
			if w.deep == "" {
				w.deep = strings.Join(parts[:w.limit], "/")
			}
			continue
		}
		if p > w.last {
			w.last = p
		}
		if w.after != nil && p <= *w.after {
			continue
		}
		if len(w.entries) >= maxEntries {
			w.over(fmt.Sprintf("more than %d entries; narrow path, lower depth or exclude folders such as .git", maxEntries))
			return nil
		}
		e := map[string]any{"path": p, "type": entryType(h)}
		switch h.Typeflag {
		case tar.TypeDir:
			e["mode"] = headerMode(h)
		case tar.TypeReg:
			e["size"], e["mode"] = h.Size, headerMode(h)
		case tar.TypeLink:
			target, _ := strings.CutPrefix(strings.TrimSuffix(h.Linkname, "/"), strings.TrimSuffix(prefix, "/")+"/")
			if size, seen := sizes[target]; seen {
				e["size"], e["mode"] = size, modes[target]
			}
		case tar.TypeSymlink:
			e["target"] = h.Linkname
		}
		if w.size += entrySize(e); w.size > answerBudget {
			w.over(fmt.Sprintf("the entries listed before %s fill the driver's %d MiB answer; narrow path, lower depth or exclude folders", p, answerBudget>>20))
			return nil
		}
		if w.sha && h.Typeflag == tar.TypeReg {
			c, err := readAll(ctx, tr, 0)
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return failf(protocol.CauseQueryError, "cannot read %s: %v", shown(w.root, p), err)
			}
			e["sha256"] = c.sum
		}
		w.entries = append(w.entries, e)
	}
}

func (d *driver) readyContainer(ctx context.Context) protocol.ReadyResult {
	if msg, lasting := d.target.settle(ctx); msg != "" {
		return protocol.ReadyResult{Detail: msg, Lasting: lasting}
	}
	var shown []string
	for _, name := range slices.Sorted(maps.Keys(d.roots)) {
		r := d.roots[name]
		if err := r.settleContainer(ctx, d.target, d.repo); err != nil {
			return protocol.ReadyResult{Detail: fmt.Sprintf("root %s: %v", name, err), Lasting: true}
		}
		shown = append(shown, fmt.Sprintf("%s (%s)", name, r.real))
	}
	return protocol.ReadyResult{Ready: true, Detail: fmt.Sprintf("roots in %s, each a folder there: %s", d.target.describe(), strings.Join(shown, ", "))}
}
