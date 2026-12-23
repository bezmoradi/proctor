package dockersocket

import (
	"cmp"
	"path"
	"slices"
	"strings"
)

const (
	Bind      = "bind"
	NamedPipe = "npipe"
)

var folders = []string{"/", "/run", "/run/host-services", "/run/user", "/var", "/var/run", "/var/lib/docker"}

var parents = []string{"/run/user/", "/var/lib/docker/"}

var homeFolders = []string{"/.docker", "/.docker/run", "/.docker/desktop"}

const (
	desktopServices  = "/run/host-services/"
	desktopSSHAgent  = "ssh-auth.sock"
	desktopHostMount = "/host_mnt"
	macPrivate       = "/private"
)

func clean(p string) string {
	return path.Clean(strings.ReplaceAll(p, `\`, "/"))
}

func hostPath(source string) string {
	src := clean(source)
	if rest, ok := strings.CutPrefix(src, desktopHostMount); ok && (rest == "" || strings.HasPrefix(rest, "/")) {
		src = cmp.Or(rest, "/")
	}
	if src == macPrivate {
		return "/var"
	}
	if rest, ok := strings.CutPrefix(src, macPrivate); ok && (rest == "/var" || strings.HasPrefix(rest, "/var/")) {
		return rest
	}
	return src
}

func named(kind, p string) bool {
	base := strings.ToLower(path.Base(p))
	return strings.Contains(base, "docker") && (strings.HasSuffix(base, ".sock") || kind == NamedPipe)
}

func inHome(p string) bool {
	return slices.ContainsFunc(homeFolders, func(folder string) bool { return strings.HasSuffix(p, folder) })
}

func Source(kind, source string) bool {
	src := hostPath(source)
	switch {
	case slices.Contains(folders, src), inHome(src), named(kind, src):
		return true
	case slices.ContainsFunc(parents, func(parent string) bool { return strings.HasPrefix(src, parent) }):
		return true
	}
	return strings.HasPrefix(src, desktopServices) && strings.HasSuffix(src, ".sock") && path.Base(src) != desktopSSHAgent
}

func Mount(kind, source, destination string) bool {
	return named(kind, clean(destination)) || Source(kind, source)
}

type Volume struct {
	Type    string
	Options string
	Device  string
}

func (v Volume) binds() bool {
	return v.Device != "" && (v.Type == "none" || strings.Contains(v.Options, "bind"))
}

func (v Volume) Reaches(destination, subpath string) bool {
	if named("volume", clean(destination)) {
		return true
	}
	if !v.binds() {
		return false
	}
	inside := clean("/" + subpath)
	return Source(Bind, v.Device) || subpath != "" && (named(Bind, inside) || inHome(inside))
}
