package protdiff

import (
	"path"

	"proctor/internal/model"
)

func discoveryPath(c *model.Config, configPath string) string {
	if c == nil || c.Discovery == "" {
		return ""
	}
	return path.Dir(configPath) + "/" + c.Discovery
}
