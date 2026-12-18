module proctor/drivers/sqlite

go 1.27.5

require (
	github.com/bezmoradi/proctor/protocol v0.0.0
	github.com/ncruces/go-sqlite3 v0.39.0
)

require (
	github.com/ncruces/go-sqlite3-wasm/v6 v6.8.35500 // indirect
	github.com/ncruces/julianday v1.0.0 // indirect
	golang.org/x/sys v0.51.0 // indirect
	golang.org/x/text v0.45.0 // indirect
)

replace github.com/bezmoradi/proctor/protocol => ../../protocol
