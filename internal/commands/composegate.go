package commands

import (
	"maps"
	"slices"

	"proctor/internal/model"
)

const officialCompose = "compose"

func composeJobServices(cfg *model.Config) map[string]string {
	out := map[string]string{}
	if cfg == nil {
		return out
	}
	for _, name := range slices.Sorted(maps.Keys(cfg.Drivers)) {
		d := cfg.Drivers[name]
		if d.Repository() || d.Official != officialCompose {
			continue
		}
		policy, err := cfg.PolicyOf(name)
		if err != nil {
			continue
		}
		p, _ := policy.(map[string]any)
		jobs, _ := p["jobs"].(map[string]any)
		for _, job := range slices.Sorted(maps.Keys(jobs)) {
			j, _ := jobs[job].(map[string]any)
			if svc, ok := j["service"].(string); ok && svc != "" {
				if _, seen := out[svc]; !seen {
					out[svc] = name
				}
			}
		}
	}
	return out
}

func checkComposeFiles(dir string, cfg *model.Config, b *model.Binding, invalid func(format string, args ...any)) {
	if cfg == nil {
		return
	}
	for _, name := range slices.Sorted(maps.Keys(cfg.Drivers)) {
		d := cfg.Drivers[name]
		if d.Repository() || d.Official != officialCompose {
			continue
		}
		var paths []string
		if list, ok := b.Drivers[name]["files"].([]any); ok {
			for _, f := range list {
				if p, ok := f.(string); ok {
					paths = append(paths, p)
				}
			}
		}
		if p, ok := b.Drivers[name]["project_directory"].(string); ok {
			paths = append(paths, p)
		}
		for _, p := range paths {
			if inside, err := within(dir, p); err == nil && inside {
				invalid("MODE-01: the binding's drivers.%s names %s, which is inside the repository checkout; in authoritative mode the Compose files that define a job's service must come from outside it, such as the base commit's environment, so the tested commit can't change how its jobs run", name, p)
			}
		}
		if p, ok := b.Drivers[name]["outputs_dir"].(string); ok {
			if inside, err := within(dir, p); err == nil && inside {
				invalid("MODE-01: the binding's drivers.%s.outputs_dir %s is inside the repository checkout; in authoritative mode give it a folder outside it, such as $PROCTOR_INSTANCE_DIR/job-outputs in the base commit's up script, so the files a job writes can't land among the files the run reads from the checkout", name, p)
			}
		}
	}
}
