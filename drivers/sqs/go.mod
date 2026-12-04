module proctor/drivers/sqs

go 1.27.4

require (
	github.com/aws/aws-sdk-go-v2 v1.48.1
	github.com/aws/aws-sdk-go-v2/credentials v1.21.4
	github.com/aws/aws-sdk-go-v2/service/sqs v1.53.1
	github.com/aws/smithy-go v1.28.10
	github.com/bezmoradi/proctor/protocol v0.0.0
)

require (
	github.com/aws/aws-sdk-go-v2/internal/configsources v1.5.13 // indirect
	github.com/aws/aws-sdk-go-v2/internal/endpoints/v2 v2.8.13 // indirect
)

replace github.com/bezmoradi/proctor/protocol => ../../protocol
