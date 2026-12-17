package model

const (
	OfficialFake = "fake"
	FakeModeKey  = "mode"
	SimFileKey   = "file"
	FakeHTTP     = "http"
	FakeWS       = "ws"
	FakeGRPC     = "grpc"
	FakeOIDC     = "oidc"
	FakeMail     = "mail"
	FakeSES      = "ses"
	FakeMCP      = "mcp"
	FakeCustom   = "custom"
	FakeSpy      = "spy"
	SimFileConn  = "sim_file"
	SimTargetKey = "sim_target"
)

var simFileModes = map[string]bool{FakeHTTP: true, FakeWS: true, FakeGRPC: true, FakeOIDC: true, FakeMail: true, FakeMCP: true}

var appFacing = map[string]bool{"http": true, "mcp": true, "browser": true, "ws": true, OfficialGRPC: true, "lambda": true}

func SimFileMode(mode string) bool { return simFileModes[mode] }

func FileFake(mode string) bool { return mode == FakeCustom || mode == FakeSpy }

func FakeMode(c *Config, driver string) string {
	d, ok := c.Drivers[driver]
	if !ok || d.Repository() || d.Official != OfficialFake {
		return ""
	}
	pol, err := c.PolicyOf(driver)
	if err != nil {
		return ""
	}
	m, _ := pol.(map[string]any)
	s, _ := m[FakeModeKey].(string)
	return s
}

func FakeModeOf(official string, policy any) string {
	if official != OfficialFake {
		return ""
	}
	m, _ := policy.(map[string]any)
	s, _ := m[FakeModeKey].(string)
	return s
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
	pol, err := c.PolicyOf(driver)
	if err != nil || !SimFileMode(FakeModeOf(d.Official, pol)) {
		return "", false
	}
	m, isMap := pol.(map[string]any)
	if !isMap {
		return "", false
	}
	v, has := m[SimFileKey]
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
