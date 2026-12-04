module proctor/drivers/cassandra

go 1.27.4

require (
	github.com/apache/cassandra-gocql-driver/v2 v2.2.0
	github.com/bezmoradi/proctor/protocol v0.0.0
	gopkg.in/inf.v0 v0.9.1
)

require (
	github.com/pierrec/lz4/v4 v4.1.34 // indirect
	github.com/stretchr/testify v1.12.1 // indirect
	go.yaml.in/yaml/v3 v3.0.6 // indirect
	golang.org/x/sys v0.50.0 // indirect
)

replace github.com/bezmoradi/proctor/protocol => ../../protocol
