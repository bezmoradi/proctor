module proctor/drivers/cassandra

go 1.27.4

require (
	github.com/apache/cassandra-gocql-driver/v2 v2.2.0
	github.com/bezmoradi/proctor/protocol v0.0.0
	gopkg.in/inf.v0 v0.9.1
)

replace github.com/bezmoradi/proctor/protocol => ../../protocol
