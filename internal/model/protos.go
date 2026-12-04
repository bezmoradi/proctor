package model

const (
	OfficialGRPC  = "grpc"
	ProtoRootKey  = "proto_root"
	ProtosKey     = "protos"
	ProtoFilesKey = "proto_files"
)

func (c *Config) SetProtoFiles(driver string, files map[string]string) {
	if c.protoFiles == nil {
		c.protoFiles = map[string]map[string]string{}
	}
	c.protoFiles[driver] = files
}

func (c *Config) ProtoFiles(driver string) (map[string]string, bool) {
	f, ok := c.protoFiles[driver]
	return f, ok
}

func ProtoNames(c *Config, driver string) (root string, names []any, named bool) {
	d, ok := c.Drivers[driver]
	if !ok || d.Program != "" || d.Official != OfficialGRPC {
		return "", nil, false
	}
	pol, err := c.PolicyOf(driver)
	if err != nil {
		return "", nil, false
	}
	m, _ := pol.(map[string]any)
	list, has := m[ProtosKey]
	if !has {
		return "", nil, false
	}
	root, _ = m[ProtoRootKey].(string)
	names, _ = list.([]any)
	return root, names, true
}
