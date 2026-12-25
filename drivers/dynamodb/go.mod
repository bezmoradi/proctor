module proctor/drivers/dynamodb

go 1.27.5

require (
	github.com/aws/aws-sdk-go-v2 v1.51.1
	github.com/aws/aws-sdk-go-v2/credentials v1.22.2
	github.com/aws/aws-sdk-go-v2/service/dynamodb v1.76.2
	github.com/aws/smithy-go v1.31.2
	github.com/bezmoradi/proctor/protocol v0.0.0
)

require (
	github.com/aws/aws-sdk-go-v2/internal/configsources v1.5.19 // indirect
	github.com/aws/aws-sdk-go-v2/internal/endpoints/v2 v2.8.19 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/accept-encoding v1.13.31 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/endpoint-discovery v1.13.19 // indirect
)

replace github.com/bezmoradi/proctor/protocol => ../../protocol
