# Driver reference

Each official driver's operations, facts, policy, binding and limits, and the simulators, are on the page of its family below. A driver of your own is a [repository driver](../guides/repository-drivers.md), and every driver speaks the [driver protocol](driver-protocol.md). An official driver refuses a URL in its binding, such as a `base_url` or an `endpoint`, whose port isn't a number from 1 to 65535 when it reads the binding (exit 3), so a run stops at once instead of waiting out `--ready-timeout`, and `proctor validate --reuse-instance` finds it too. Every duration an official driver or sim reads, in its policy, a step's `with` or a settings file, is written as in [Durations](specifications.md#durations), such as `500ms` or `1h30m`.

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

[Fakes](drivers/fakes.md): each fake stands in for a service the application calls, and the [`fake`](drivers/fakes.md#the-fake-driver) driver, in the fake's mode, reads what it received and changes how it answers for one scenario. `proctor-sim MODE` is the fake for:

- [`http`](drivers/fakes.md#http-fakes): an HTTP service, a fixed HTTPS host or an AI model's API.
- [`ws`](drivers/fakes.md#websocket-fakes): a WebSocket service the application connects to as a client.
- [`oidc`](drivers/fakes.md#openid-connect-fakes): the OpenID Connect provider the application logs its users in through.
- [`mail`](drivers/fakes.md#mail-fakes): a mail provider over SMTP and IMAP.
- [`ses`](drivers/fakes.md#ses-fakes): Amazon SES, for the email the application sends through its API.
- [`grpc`](drivers/fakes.md#grpc-fakes): a gRPC service the application calls.
- [`mcp`](drivers/fakes.md#mcp-fakes): an MCP server the application connects to as a client.
- [`otel`](drivers/telemetry.md): an OpenTelemetry receiver, which the `otel` driver reads the spans and log records the application exported to.

The same driver reads a [fake you write yourself](drivers/fakes.md#fakes-you-write), in any language (mode `custom`), and the runs [`proctor-spy`](drivers/fakes.md#programs-the-application-starts) records of a program the application starts (mode `spy`). [Simulators in containers](drivers/fakes.md#simulators-in-containers) says how to run a simulator in a container, and how to reach one from a client that refuses private addresses or ignores the proxy.
