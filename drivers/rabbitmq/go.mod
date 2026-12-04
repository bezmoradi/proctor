module proctor/drivers/rabbitmq

go 1.27.4

require (
	github.com/bezmoradi/proctor/protocol v0.0.0
	github.com/rabbitmq/amqp091-go v1.17.0
)

replace github.com/bezmoradi/proctor/protocol => ../../protocol
