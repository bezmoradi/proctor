module proctor/drivers/mysql

go 1.27.4

require (
	github.com/bezmoradi/proctor/protocol v0.0.0
	github.com/go-sql-driver/mysql v1.11.0
)

require (
	filippo.io/edwards25519 v1.2.0 // indirect
	github.com/klauspost/compress v1.20.5 // indirect
)

replace github.com/bezmoradi/proctor/protocol => ../../protocol
