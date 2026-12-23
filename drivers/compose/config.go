package compose

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"
)

const (
	defaultMemory = "2g"
	defaultPids   = 512
	configTimeout = 60 * time.Second
	jobLabel      = "proctor.job"
)

var (
	takenKeys = []string{
		"annotations", "cap_drop", "command", "cpu_count", "cpu_percent", "cpu_period", "cpu_quota", "cpu_shares", "cpus", "cpuset",
		"dns", "dns_opt", "dns_search", "domainname", "entrypoint", "env_file", "environment", "expose", "group_add", "healthcheck",
		"hostname", "image", "init", "labels", "mac_address", "mem_limit", "mem_reservation", "mem_swappiness", "memswap_limit",
		"pids_limit", "platform", "read_only", "shm_size", "stop_grace_period", "stop_signal", "tmpfs", "ulimits", "user", "working_dir",
		"extra_hosts",
	}
	droppedKeys    = []string{"build", "container_name", "depends_on", "ports", "profiles", "pull_policy", "restart", "scale", "stdin_open", "tty"}
	checkedKeys    = []string{"configs", "deploy", "logging", "networks", "secrets", "security_opt", "volumes"}
	logDrivers     = []string{"json-file", "local", "none"}
	endpointKeys   = []string{"aliases", "gw_priority", "ipv4_address", "ipv6_address", "link_local_ips", "mac_address", "priority"}
	resourceKeys   = []string{"cpus", "memory", "pids"}
	noNewPrivilege = []string{"no-new-privileges", "no-new-privileges:true", "no-new-privileges=true", "no-new-privileges:false", "no-new-privileges=false"}
)

type service struct {
	name     string
	pin      string
	config   map[string]any
	networks map[string]map[string]any
	volumes  map[string]any
	secrets  map[string]any
	configs  map[string]any
	mounts   []string
	stop     string
}

func resolve(ctx context.Context, docker string, c *connection, jobs map[string]*job) (map[string]*service, error) {
	var names []string
	for _, name := range slices.Sorted(maps.Keys(jobs)) {
		if !slices.Contains(names, jobs[name].Service) {
			names = append(names, jobs[name].Service)
		}
	}
	slices.Sort(names)
	args := append(c.composeArgs(), "--project-directory", c.dir, "config", "--format", "json")
	args = append(args, names...)
	ctx, cancel := context.WithTimeout(ctx, configTimeout)
	defer cancel()
	out, err := dockerRun(ctx, docker, c.configEnv(docker), args...)
	if err != nil {
		return nil, fmt.Errorf("docker compose config couldn't resolve the services %s from %s: %v; fix the Compose files or the binding's values so that docker compose config resolves them (%s)", strings.Join(names, ", "), strings.Join(c.files, ", "), err, serviceRule)
	}
	var cfg struct {
		Services map[string]map[string]any `json:"services"`
		Networks map[string]map[string]any `json:"networks"`
		Volumes  map[string]map[string]any `json:"volumes"`
		Secrets  map[string]map[string]any `json:"secrets"`
		Configs  map[string]map[string]any `json:"configs"`
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	dec.UseNumber()
	if err := dec.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("docker compose config printed something that isn't its JSON configuration: %v (%s)", err, serviceRule)
	}
	var msgs []string
	services := map[string]*service{}
	for _, name := range names {
		raw, ok := cfg.Services[name]
		if !ok {
			msgs = append(msgs, fmt.Sprintf("service %s isn't in the Compose files %s; name a service they define, or add the file that defines it to the binding's files", name, strings.Join(c.files, ", ")))
			continue
		}
		s := &service{name: name, pin: c.images[name], networks: map[string]map[string]any{}, volumes: map[string]any{}, secrets: map[string]any{}, configs: map[string]any{}}
		problems := s.check(raw, cfg.Networks, cfg.Volumes, cfg.Secrets, cfg.Configs)
		for _, p := range problems {
			msgs = append(msgs, fmt.Sprintf("service %s: %s", name, p))
		}
		if len(problems) == 0 {
			services[name] = s
		}
	}
	for _, name := range slices.Sorted(maps.Keys(services)) {
		s := services[name]
		if s.pin == "" {
			continue
		}
		id, err := dockerRun(ctx, docker, dockerEnv(docker), "image", "inspect", "--format", "{{.Id}}", s.pin)
		switch {
		case err != nil:
			msgs = append(msgs, fmt.Sprintf("service %s: the image the binding pins, images.%s %s, isn't on this machine (%v); load or build it before the run, since the driver never pulls a pinned image", name, name, s.pin, err))
		case strings.TrimSpace(string(id)) != s.pin:
			msgs = append(msgs, fmt.Sprintf("service %s: Docker answered image ID %s for %s", name, strings.TrimSpace(string(id)), s.pin))
		}
	}
	if len(msgs) > 0 {
		return nil, ruleError(msgs, serviceRule)
	}
	return services, nil
}

func (s *service) check(raw map[string]any, networks, volumes, secrets, configs map[string]map[string]any) []string {
	var msgs []string
	bad := func(format string, args ...any) {
		msgs = append(msgs, fmt.Sprintf(format, args...))
	}
	cfg := map[string]any{}
	for _, k := range slices.Sorted(maps.Keys(raw)) {
		v := raw[k]
		switch {
		case strings.HasPrefix(k, "x-"):
		case slices.Contains(droppedKeys, k):
			if k == "build" || k == "pull_policy" {
				cfg[k] = v
			}
		case slices.Contains(takenKeys, k):
			cfg[k] = v
		case slices.Contains(checkedKeys, k):
			cfg[k] = v
		default:
			bad("%s isn't a setting a job may have: the driver takes only settings that keep the job inside its container, and refuses the rest, such as privileged, cap_add, devices, network_mode, pid, ipc, userns_mode, sysctls, volumes_from, runtime and use_api_socket; remove it from the job's service, or give the job a service of its own without it", k)
		}
	}
	if logging, ok := cfg["logging"].(map[string]any); ok {
		if drv, _ := logging["driver"].(string); drv != "" && !slices.Contains(logDrivers, drv) {
			bad("logging.driver %s sends the job's output off the machine or to the host; a job may log with %s", drv, strings.Join(logDrivers, ", "))
		}
	}
	if list, ok := cfg["security_opt"].([]any); ok {
		for _, o := range list {
			if text, _ := o.(string); !slices.Contains(noNewPrivilege, text) {
				bad("security_opt %s isn't allowed; a job may set only no-new-privileges, which the driver sets to true anyway", show(o))
			}
		}
	}
	if dep, ok := cfg["deploy"].(map[string]any); ok {
		for _, k := range slices.Sorted(maps.Keys(dep)) {
			if k != "resources" {
				bad("deploy.%s isn't allowed; a job's deploy may hold only resources limits", k)
			}
		}
		if res, ok := dep["resources"].(map[string]any); ok {
			for _, k := range slices.Sorted(maps.Keys(res)) {
				part, isMap := res[k].(map[string]any)
				if (k != "limits" && k != "reservations") || !isMap {
					bad("deploy.resources.%s isn't allowed; give limits or reservations of cpus, memory and pids", k)
					continue
				}
				for _, r := range slices.Sorted(maps.Keys(part)) {
					if !slices.Contains(resourceKeys, r) {
						bad("deploy.resources.%s.%s isn't allowed; give cpus, memory or pids", k, r)
					}
				}
			}
		}
	}
	s.checkNetworks(cfg, networks, bad)
	s.checkVolumes(cfg, volumes, bad)
	s.checkFiles(cfg, "secrets", secrets, s.secrets, bad)
	s.checkFiles(cfg, "configs", configs, s.configs, bad)
	if sig, _ := cfg["stop_signal"].(string); sig != "" {
		s.stop = sig
	}
	s.config = cfg
	return msgs
}

func (s *service) checkNetworks(cfg map[string]any, top map[string]map[string]any, bad func(string, ...any)) {
	attached := map[string]any{}
	switch v := cfg["networks"].(type) {
	case nil:
		if _, ok := top["default"]; ok {
			attached["default"] = nil
		}
	case map[string]any:
		attached = v
	default:
		bad("networks must be the resolved map of networks, not %s", show(v))
		return
	}
	for _, name := range slices.Sorted(maps.Keys(attached)) {
		if ep, ok := attached[name].(map[string]any); ok {
			for _, k := range slices.Sorted(maps.Keys(ep)) {
				if !slices.Contains(endpointKeys, k) {
					bad("networks.%s.%s isn't allowed; a job's network may set %s", name, k, strings.Join(endpointKeys, ", "))
				}
			}
		}
		def, ok := top[name]
		if !ok {
			bad("networks.%s isn't a network the Compose files declare; declare it under networks in the Compose files", name)
			continue
		}
		real, _ := def["name"].(string)
		drv, _ := def["driver"].(string)
		if real == "host" || drv == "host" {
			bad("networks.%s is Docker's host network, which would put the job in the host's network namespace; give the job a network the Compose files declare", name)
			continue
		}
		s.networks[name] = def
	}
}

func (s *service) checkVolumes(cfg map[string]any, top map[string]map[string]any, bad func(string, ...any)) {
	list, _ := cfg["volumes"].([]any)
	for i, raw := range list {
		m, ok := raw.(map[string]any)
		if !ok {
			bad("volumes[%d] must be a resolved mount, not %s", i, show(raw))
			continue
		}
		kind, _ := m["type"].(string)
		src, _ := m["source"].(string)
		dst, _ := m["target"].(string)
		access := "writable"
		if ro, _ := m["read_only"].(bool); ro {
			access = "read-only"
		}
		switch kind {
		case "tmpfs":
			s.mounts = append(s.mounts, fmt.Sprintf("tmpfs at %s (%s)", dst, access))
		case "volume":
			def, ok := top[src]
			switch {
			case src == "":
				bad("volumes[%d] at %s is an anonymous volume; give the job a named volume of the Compose files, or a tmpfs", i, dst)
				continue
			case !ok:
				bad("volumes[%d] names the volume %s, which the Compose files don't declare; declare it under volumes in the Compose files", i, src)
				continue
			}
			for _, k := range slices.Sorted(maps.Keys(def)) {
				switch k {
				case "name", "labels":
				case "driver":
					if d, _ := def[k].(string); d == "local" || d == "" {
						continue
					}
					bad("volumes[%d]: the volume %s has driver %s; a job may mount only a plain local volume, since another driver can hold anything", i, src, show(def[k]))
				default:
					bad("volumes[%d]: the volume %s sets %s; a job may mount only a plain local volume, since driver_opts can bind a host folder, Docker's socket included, and an external volume can be anything", i, src, k)
				}
			}
			s.volumes[src] = def
			s.mounts = append(s.mounts, fmt.Sprintf("volume %s at %s (%s)", src, dst, access))
		case "bind":
			ro, _ := m["read_only"].(bool)
			if !ro {
				bad("volumes[%d] binds %s read-write; a job may bind only a regular file, read-only, since a writable host path lets it change the host", i, src)
				continue
			}
			if err := boundFile(src); err != nil {
				bad("volumes[%d]: %v", i, err)
				continue
			}
			if opts, ok := m["bind"].(map[string]any); ok {
				for _, k := range slices.Sorted(maps.Keys(opts)) {
					if k != "create_host_path" && k != "selinux" {
						bad("volumes[%d].bind.%s isn't allowed; remove it", i, k)
					}
				}
			}
			s.mounts = append(s.mounts, fmt.Sprintf("read-only file %s at %s", src, dst))
		default:
			bad("volumes[%d] is a %s mount; a job may have tmpfs, a named local volume, or a read-only bind of a regular file", i, show(kind))
		}
	}
}

func (s *service) checkFiles(cfg map[string]any, key string, top map[string]map[string]any, keep map[string]any, bad func(string, ...any)) {
	list, _ := cfg[key].([]any)
	for i, raw := range list {
		m, _ := raw.(map[string]any)
		src, _ := m["source"].(string)
		def, ok := top[src]
		if !ok {
			bad("%s[%d] names %s, which the Compose files don't declare; declare it in the Compose files", key, i, show(src))
			continue
		}
		for _, k := range slices.Sorted(maps.Keys(def)) {
			switch k {
			case "name", "environment", "content", "labels":
			case "file":
				p, _ := def[k].(string)
				if err := boundFile(p); err != nil {
					bad("%s[%d]: %s %s's file: %v", key, i, strings.TrimSuffix(key, "s"), src, err)
				}
			default:
				bad("%s[%d]: %s %s sets %s; a job may use one only from a regular file, an environment variable or content", key, i, strings.TrimSuffix(key, "s"), src, k)
			}
		}
		keep[src] = def
		s.mounts = append(s.mounts, fmt.Sprintf("%s %s", strings.TrimSuffix(key, "s"), src))
	}
}

func boundFile(p string) error {
	if err := cleanAbs(p); err != nil {
		return err
	}
	fi, err := os.Lstat(p)
	if err != nil {
		return fmt.Errorf("can't read %s: %v", p, err)
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%s is a symbolic link; a job may have only a regular file from the host, since a link can lead to a folder or Docker's socket", p)
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("%s isn't a regular file; a job may have only a regular file from the host, since a folder can hold Docker's socket, and read-only doesn't stop a socket", p)
	}
	return nil
}

func (s *service) runFile(project, name string) ([]byte, error) {
	svc := map[string]any{}
	maps.Copy(svc, s.config)
	if s.pin != "" {
		svc["image"] = s.pin
		svc["pull_policy"] = "never"
		delete(svc, "build")
	}
	svc["security_opt"] = []any{"no-new-privileges:true"}
	if !s.limitSet("mem_limit", "memory") {
		svc["mem_limit"] = defaultMemory
	}
	if !s.limitSet("pids_limit", "pids") {
		svc["pids_limit"] = defaultPids
	}
	labels := map[string]any{}
	if l, ok := svc["labels"].(map[string]any); ok {
		maps.Copy(labels, l)
	}
	labels[jobLabel] = name
	svc["labels"] = labels
	if _, ok := svc["networks"]; !ok && len(s.networks) > 0 {
		attached := map[string]any{}
		for n := range s.networks {
			attached[n] = nil
		}
		svc["networks"] = attached
	}
	file := map[string]any{"name": project, "services": map[string]any{s.name: svc}}
	for key, part := range map[string]any{"networks": s.networks, "volumes": s.volumes, "secrets": s.secrets, "configs": s.configs} {
		if m, ok := part.(map[string]map[string]any); ok && len(m) > 0 {
			file[key] = m
		} else if m, ok := part.(map[string]any); ok && len(m) > 0 {
			file[key] = m
		}
	}
	return json.Marshal(file)
}

func (s *service) limitSet(key, resource string) bool {
	if v, ok := s.config[key]; ok && v != nil {
		return true
	}
	dep, _ := s.config["deploy"].(map[string]any)
	res, _ := dep["resources"].(map[string]any)
	lim, _ := res["limits"].(map[string]any)
	v, ok := lim[resource]
	return ok && v != nil
}

func (s *service) describe() string {
	var nets []string
	for _, n := range slices.Sorted(maps.Keys(s.networks)) {
		real, _ := s.networks[n]["name"].(string)
		if real == "" {
			real = n
		}
		if internal, _ := s.networks[n]["internal"].(bool); internal {
			real += " (internal)"
		}
		nets = append(nets, real)
	}
	mounts := "none"
	if len(s.mounts) > 0 {
		mounts = strings.Join(s.mounts, ", ")
	}
	memory, pids := defaultMemory, fmt.Sprint(defaultPids)
	if s.limitSet("mem_limit", "memory") {
		memory = "the service's own"
	}
	if s.limitSet("pids_limit", "pids") {
		pids = "the service's own"
	}
	networks := "none"
	if len(nets) > 0 {
		networks = strings.Join(nets, ", ")
	}
	return fmt.Sprintf("service %s on networks %s, mounts %s, memory %s, processes %s", s.name, networks, mounts, memory, pids)
}

func (s *service) networksMissing(ctx context.Context, docker, project string) string {
	for _, n := range slices.Sorted(maps.Keys(s.networks)) {
		def := s.networks[n]
		real, _ := def["name"].(string)
		if real == "" {
			continue
		}
		ctx, cancel := context.WithTimeout(ctx, dockerTimeout)
		out, err := dockerRun(ctx, docker, dockerEnv(docker), "network", "inspect", "--format", `{{index .Labels "com.docker.compose.project"}}`, real)
		cancel()
		if err != nil {
			return fmt.Sprintf("the network %s of service %s doesn't exist yet; start the Compose project %s before the run: a job runs in the environment's networks, so the driver waits for them", real, s.name, project)
		}
		if ext, _ := def["external"].(bool); !ext && strings.TrimSpace(string(out)) != project {
			return fmt.Sprintf("the network %s of service %s belongs to the Compose project %q, not %s", real, s.name, strings.TrimSpace(string(out)), project)
		}
	}
	return ""
}
