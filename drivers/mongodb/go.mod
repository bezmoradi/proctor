module proctor/drivers/mongodb

go 1.27.5

require (
	github.com/bezmoradi/proctor/protocol v0.0.0
	go.mongodb.org/mongo-driver/v2 v2.11.0
)

require (
	github.com/klauspost/compress v1.20.5 // indirect
	github.com/xdg-go/scram v1.4.0 // indirect
	github.com/xdg-go/stringprep v1.0.4 // indirect
	github.com/youmark/pkcs8 v0.0.0-20240726163527-a2c0da244d78 // indirect
	golang.org/x/crypto v0.60.0 // indirect
	golang.org/x/net v0.64.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/text v0.45.0 // indirect
)

replace github.com/bezmoradi/proctor/protocol => ../../protocol
