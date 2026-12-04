package runner

import (
	"proctor/internal/integrity"
	"proctor/internal/model"
)

func withProtoFiles(cfg *model.Config, name string, policy any, probs *problems) any {
	if _, _, named := model.ProtoNames(cfg, name); !named {
		return policy
	}
	files, read := cfg.ProtoFiles(name)
	switch {
	case !read:
		probs.add(ExitError, "driver %s: policy %s names files this command didn't read (%s)", name, model.ProtosKey, integrity.ProtoRule)
		return policy
	case files == nil:
		probs.add(ExitInvalid, "driver %s isn't started: its policy's %s couldn't be read, as said above (%s)", name, model.ProtosKey, integrity.ProtoRule)
		return policy
	}
	m, _ := policy.(map[string]any)
	out := make(map[string]any, len(m)+1)
	for k, v := range m {
		out[k] = v
	}
	given := make(map[string]any, len(files))
	for k, v := range files {
		given[k] = v
	}
	out[model.ProtoFilesKey] = given
	return out
}
