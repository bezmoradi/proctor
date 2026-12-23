package integrity

import (
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"proctor/internal/model"
)

const (
	ProtoRule   = "GRPC-03"
	maxProtos   = 200
	maxProtoSum = 8 << 20
)

func (r *Report) loadProtoFiles(src Source, c *model.Config) {
	for _, name := range slices.Sorted(maps.Keys(c.Drivers)) {
		d := c.Drivers[name]
		if d.Repository() || d.Official != model.OfficialGRPC {
			continue
		}
		refuse := func(format string, args ...any) {
			r.add(Invalid, ProtoRule, r.ConfigPath, "drivers.%s.policy: %s", name, fmt.Sprintf(format, args...))
		}
		pol, _ := c.PolicyOf(name)
		if m, _ := pol.(map[string]any); m != nil {
			if _, set := m[model.ProtoFilesKey]; set && d.PolicyFrom == "" {
				refuse("%s is set by Proctor from the files %s names; remove it", model.ProtoFilesKey, model.ProtosKey)
				c.SetProtoFiles(name, nil)
				continue
			}
		}
		root, names, named := model.ProtoNames(c, name)
		if !named {
			continue
		}
		c.SetProtoFiles(name, nil)
		base := r.ProtectedRoot
		if root != "" {
			if strings.Contains(root, "${") {
				refuse("%s %q refers to a value; write the folder, since Proctor reads the files before the run", model.ProtoRootKey, root)
				continue
			}
			if err := checkRelPath(root); err != nil {
				refuse("%s: %v; give a folder relative to %s/", model.ProtoRootKey, err, r.ProtectedRoot)
				continue
			}
			base = r.ProtectedRoot + "/" + root
		}
		if len(names) > maxProtos {
			refuse("%s names %d files; at most %d are allowed", model.ProtosKey, len(names), maxProtos)
			continue
		}
		files := map[string]string{}
		total, bad := 0, false
		for i, raw := range names {
			rel, isText := raw.(string)
			switch {
			case !isText || rel == "":
				refuse("%s[%d] must be the path of a .proto file, relative to %s/, as text", model.ProtosKey, i, base)
				bad = true
				continue
			case strings.Contains(rel, "${"):
				refuse("%s[%d] %q refers to a value; write the path, since Proctor reads the file before the run", model.ProtosKey, i, rel)
				bad = true
				continue
			case checkRelPath(rel) != nil:
				refuse("%s[%d]: %v; give a path relative to %s/", model.ProtosKey, i, checkRelPath(rel), base)
				bad = true
				continue
			}
			if _, dup := files[rel]; dup {
				continue
			}
			full := path.Join(base, rel)
			data, err := readSimFile(src, full)
			if err != nil {
				refuse("%s[%d]: %v", model.ProtosKey, i, err)
				bad = true
				continue
			}
			total += len(data)
			r.Hashes[full] = sha(data)
			files[rel] = string(data)
		}
		if total > maxProtoSum {
			refuse("the files %s names hold %d bytes; at most %d are allowed", model.ProtosKey, total, maxProtoSum)
			bad = true
		}
		if bad {
			files = nil
		}
		c.SetProtoFiles(name, files)
	}
}
