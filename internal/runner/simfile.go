package runner

import (
	"os"
	"path/filepath"

	"proctor/internal/integrity"
	"proctor/internal/model"
)

func addSimFiles(cfg *model.Config, b *model.Binding, opt Options, conns map[string]any, probs *problems) {
	for _, name := range sortedKeys(cfg.Drivers) {
		dc := cfg.Drivers[name]
		if dc.Repository() || model.SimFileKey(dc.Official) == "" || opt.Withheld[name] != "" {
			continue
		}
		set := false
		for _, k := range []string{model.SimFileConn, model.SimFileConn + "_env"} {
			if _, has := b.Drivers[name][k]; has {
				probs.add(ExitInvalid, "binding: drivers.%s.%s is set by Proctor from the file the driver's policy names; remove it (%s)", name, k, integrity.SimFileRule)
				set = true
			}
		}
		if set {
			continue
		}
		rel, named := model.SimFileName(cfg, name)
		if !named {
			continue
		}
		f, read := cfg.SimFile(name)
		if !read {
			probs.add(ExitError, "driver %s: policy %s names %q, which this command didn't read (%s)", name, model.SimFileKey(dc.Official), rel, integrity.SimFileRule)
			continue
		}
		conn, _ := conns[name].(map[string]any)
		if conn == nil {
			continue
		}
		files := map[string]any{}
		for k, v := range f.Files {
			files[k] = v
		}
		conn[model.SimFileConn] = map[string]any{"path": f.Path, "sha256": f.SHA256, "files": files}
	}
}

func checkAuthoritativeSims(cfg *model.Config, opt Options, probs *problems) {
	if !opt.Authoritative {
		return
	}
	for _, name := range sortedKeys(cfg.Drivers) {
		if opt.Withheld[name] != "" {
			continue
		}
		if simFileUnnamed(cfg, name) {
			dc := cfg.Drivers[name]
			key := model.SimFileKey(dc.Official)
			what := "route file"
			if key == "config" {
				what = "configuration"
			}
			probs.add(ExitIntegrity, "proctor.yaml: drivers.%s.policy.%s is missing: an authoritative run proves that each sim serves a reviewed file, so give the %s driver policy.%s, the %s its sim serves, as a path relative to %s/%s; without it the sim could answer from a file no one reviewed (%s)", name, key, dc.Official, key, what, opt.ProtectedRoot, simFileExample(opt, name), integrity.SimFileRule)
		}
		if model.SimTargetAllowed(cfg, name) {
			probs.add(ExitIntegrity, "proctor.yaml: drivers.%s.policy.%s: an authoritative run checks the application itself, so no driver of the application may stand on a Proctor sim; remove it (%s)", name, model.SimTargetKey, integrity.SimTargetRule)
		}
	}
}

func simFileExample(opt Options, name string) string {
	rel := "environments/sims/" + name + ".yaml"
	if opt.RepoDir == "" || opt.ProtectedRoot == "" {
		return ""
	}
	fi, err := os.Stat(filepath.Join(opt.RepoDir, filepath.FromSlash(opt.ProtectedRoot), filepath.FromSlash(rel)))
	if err != nil || !fi.Mode().IsRegular() {
		return ""
	}
	return ", such as " + rel
}

func simFileUnnamed(cfg *model.Config, name string) bool {
	dc := cfg.Drivers[name]
	if dc.Repository() || model.SimFileKey(dc.Official) == "" {
		return false
	}
	if _, err := cfg.PolicyOf(name); err != nil {
		return false
	}
	_, named := model.SimFileName(cfg, name)
	return !named
}
