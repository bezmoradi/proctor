package integrity

import (
	"fmt"
	"path"
	"strings"

	"go.yaml.in/yaml/v3"

	"proctor/internal/model"
)

const (
	SimFileRule   = "SIM-01"
	SimTargetRule = "SIM-02"
	maxSimFile    = 8 << 20
)

func (r *Report) loadSimFiles(src Source, c *model.Config) {
	for _, name := range sortedKeys(c.Drivers) {
		rel, ok := model.SimFileName(c, name)
		if !ok {
			continue
		}
		d := c.Drivers[name]
		key := model.SimFileKey(d.Official)
		refuse := func(format string, args ...any) {
			r.add(Invalid, SimFileRule, r.ConfigPath, "drivers.%s.policy.%s: %s", name, key, fmt.Sprintf(format, args...))
		}
		switch {
		case rel == "":
			refuse("must be the path of the file the sim serves, relative to %s/, as text", r.ProtectedRoot)
			continue
		case strings.Contains(rel, "${"):
			refuse("%q refers to a value; write the path, since Proctor reads and hashes the file before the run", rel)
			continue
		case checkRelPath(rel) != nil:
			refuse("%v; give a path relative to %s/", checkRelPath(rel), r.ProtectedRoot)
			continue
		}
		full := r.ProtectedRoot + "/" + rel
		data, err := readSimFile(src, full)
		if err != nil {
			refuse("%v", err)
			continue
		}
		f := model.SimFile{Path: full, SHA256: sha(data), Files: map[string]string{}}
		r.Hashes[full] = f.SHA256
		var names []string
		var what, sim string
		switch d.Official {
		case model.OfficialStub:
			names, err = answerFiles(data)
			r.scanRouteFile(full, data)
			what, sim = "a route's respond.file", "proctor-sim-http route file"
		case model.OfficialGRPCStub:
			names, err = protoFiles(data)
			what, sim = "protos", "proctor-sim-grpc route file"
		}
		if err != nil {
			refuse("%s doesn't read as a %s: %v", full, sim, err)
			continue
		}
		bad := false
		for _, n := range names {
			if err := checkRelPath(n); err != nil {
				refuse("%s: %s %v", full, what, err)
				bad = true
				continue
			}
			bp := path.Join(path.Dir(full), n)
			body, err := readSimFile(src, bp)
			if err != nil {
				refuse("%s: %s: %v", full, what, err)
				bad = true
				continue
			}
			f.Files[n] = sha(body)
			r.Hashes[bp] = f.Files[n]
		}
		if bad {
			continue
		}
		c.SetSimFile(name, f)
	}
}

func readSimFile(src Source, full string) ([]byte, error) {
	var data []byte
	var found bool
	var err error
	if rr, ok := src.(regularReader); ok {
		data, found, err = rr.readRegular(full)
	} else {
		data, found, err = src.ReadFile(full)
	}
	switch {
	case err != nil:
		return nil, err
	case !found:
		return nil, fmt.Errorf("%s isn't there (the path must match byte for byte); add the file, or correct the path", full)
	case len(data) > maxSimFile:
		return nil, fmt.Errorf("%s is larger than %d bytes", full, maxSimFile)
	}
	return data, nil
}

func answerFiles(data []byte) ([]string, error) {
	var doc struct {
		Routes []struct {
			Respond struct {
				File string `yaml:"file"`
			} `yaml:"respond"`
		} `yaml:"routes"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []string
	for _, rt := range doc.Routes {
		if n := rt.Respond.File; n != "" && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out, nil
}

func protoFiles(data []byte) ([]string, error) {
	var doc struct {
		Protos []string `yaml:"protos"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []string
	for _, n := range doc.Protos {
		if n != "" && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out, nil
}
