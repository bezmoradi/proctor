# Driver reference

Each official driver's operations, facts, policy, binding and limits, and the simulators, are on the page of its family below. A driver of your own is a [repository driver](../guides/repository-drivers.md), and every driver speaks the [driver protocol](driver-protocol.md).

## APIs

[HTTP, WebSocket, gRPC and MCP drivers](drivers/apis.md):

- [`http`](drivers/apis.md#http): sends HTTP requests to the application and reads the responses, with [host names and cookie jars](drivers/apis.md#host-names-and-cookies) and [streams](drivers/apis.md#streams) of server-sent events or NDJSON.
- [`ws`](drivers/apis.md#ws): connects to the application's WebSocket API, sends messages and reads what comes back.
- [`grpc`](drivers/apis.md#grpc): calls the application's gRPC API, with the methods and `.proto` files its policy declares.
- [`mcp`](drivers/apis.md#mcp): opens a session with an MCP server, lists its tools, resources and prompts, calls tools and reads resources.

## Browser

- [`browser`](drivers/browser.md): checks a page the way a user sees it, in headless Chrome or Chromium, with passkeys, storage and a fake clock.

## Databases

[Database drivers](drivers/databases.md), each with a user or role that can only read:

- [`postgres`](drivers/databases.md#postgresql-checks): runs one read-only query on PostgreSQL.
- [`mysql`](drivers/databases.md#mysql-checks): runs one read-only query on MySQL or MariaDB.
- [`sqlite`](drivers/databases.md#sqlite-checks): runs one read-only query on an SQLite database file.
- [`mongodb`](drivers/databases.md#mongodb-checks): finds or counts documents in MongoDB.
- [`cassandra`](drivers/databases.md#cassandra-checks): runs one CQL `SELECT` on Apache Cassandra.
- [`redis`](drivers/databases.md#redis-checks): reads keys and their expiry in Redis, and receives [Pub/Sub](drivers/databases.md#pubsub) messages.

## Message brokers

[Message broker drivers](drivers/brokers.md):

- [`kafka`](drivers/brokers.md#kafka-checks): produces messages, receives what the application publishes and reads consumer groups' offsets.
- [`rabbitmq`](drivers/brokers.md#rabbitmq-checks): publishes messages, receives what is published and reads a queue's depth.

## AWS services

[AWS emulator drivers](drivers/aws.md), which reach local emulators only, never AWS:

- [`dynamodb` and `sqs`](drivers/aws.md#dynamodb-and-sqs-checks): read DynamoDB items, and send to, peek at and count an SQS queue.
- [`ses`](drivers/aws.md#ses): reads the emails the application sent through `proctor-sim-ses`.
- [`lambda`](drivers/aws.md#lambda): invokes a Lambda handler running under the Lambda Runtime Interface Emulator.

## Programs, containers and files

[Program, container and file drivers](drivers/programs.md):

- [`cli`](drivers/programs.md#cli-checks): runs a command the application ships and checks its exit code and output, or starts one and works with it while it runs.
- [`compose`](drivers/programs.md#compose-jobs): runs a one-shot job as a service of the environment's Docker Compose project.
- [`docker`](drivers/programs.md#docker-checks): reads containers, networks and volumes from Docker's Engine API.
- [`fs`](drivers/programs.md#file-checks): reads the files and folders a command or the application left on disk.

## Desktop

- [`desktop`](drivers/desktop.md): works a native Linux application in an X11 session inside a container: keys, typing, the clipboard, a virtual microphone, windows and their text.

## One-time codes

- [`totp`](drivers/totp.md): computes a time-based one-time code, as an authenticator app does.

## Fakes

[Fakes](drivers/fakes.md): each simulator stands in for a service the application calls, and its driver reads what the simulator received and changes how it answers for one scenario.

- [`proctor-sim-http` and `stub`](drivers/fakes.md#http-fakes): an HTTP service, a fixed HTTPS host or an AI model's API.
- [`proctor-sim-ws` and `wsstub`](drivers/fakes.md#websocket-fakes): a WebSocket service the application connects to as a client.
- [`proctor-sim-oidc` and `oidcstub`](drivers/fakes.md#openid-connect-fakes): the OpenID Connect provider the application logs its users in through.
- [`proctor-sim-mail` and `mailstub`](drivers/fakes.md#mail-fakes): a mail provider over SMTP and IMAP.
- [`proctor-sim-ses` and `ses`](drivers/aws.md#ses): Amazon SES, for the email the application sends through its API.
- [`proctor-sim-grpc` and `grpcstub`](drivers/fakes.md#grpc-fakes): a gRPC service the application calls.
- [`proctor-sim-otel` and `otel`](drivers/telemetry.md): an OpenTelemetry receiver, and the spans and log records the application exported to it.
- [`notebook`](drivers/notebook.md): reads what a fake you write yourself, in any language, wrote down in its notebook.
- [Simulators in containers](drivers/fakes.md#simulators-in-containers): running a simulator in a container, and reaching one from a client that refuses private addresses or ignores the proxy.
