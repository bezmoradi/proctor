package model

const (
	OfficialStub     = "stub"
	OfficialWSStub   = "wsstub"
	OfficialOIDCStub = "oidcstub"
	OfficialMailStub = "mailstub"
	OfficialGRPCStub = "grpcstub"
	SimFileConn      = "sim_file"
	SimTargetKey     = "sim_target"
)

var appFacing = map[string]bool{"http": true, "mcp": true, "browser": true, "ws": true, OfficialGRPC: true, "lambda": true}

func SimFileKey(official string) string {
	switch official {
	case OfficialGRPCStub, OfficialStub, OfficialWSStub:
		return "routes"
	case OfficialOIDCStub, OfficialMailStub:
		return "config"
	}
	return ""
}

func AppFacing(official string) bool { return appFacing[official] }

type SimFile struct {
	Path   string
	SHA256 string
	Files  map[string]string
}

func (c *Config) SetSimFile(driver string, f SimFile) {
	if c.simFiles == nil {
		c.simFiles = map[string]SimFile{}
	}
	c.simFiles[driver] = f
}

func (c *Config) SimFile(driver string) (SimFile, bool) {
	f, ok := c.simFiles[driver]
	return f, ok
}

func SimFileName(c *Config, driver string) (string, bool) {
	d, ok := c.Drivers[driver]
	if !ok || d.Repository() {
		return "", false
	}
	key := SimFileKey(d.Official)
	if key == "" {
		return "", false
	}
	pol, err := c.PolicyOf(driver)
	if err != nil {
		return "", false
	}
	m, isMap := pol.(map[string]any)
	if !isMap {
		return "", false
	}
	v, has := m[key]
	if !has {
		return "", false
	}
	s, _ := v.(string)
	return s, true
}

func SimTargetAllowed(c *Config, driver string) bool {
	d, ok := c.Drivers[driver]
	if !ok || d.Repository() || !appFacing[d.Official] {
		return false
	}
	pol, err := c.PolicyOf(driver)
	if err != nil {
		return false
	}
	m, _ := pol.(map[string]any)
	return m[SimTargetKey] == true
}
