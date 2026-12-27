# Drivers for each technology

Pick drivers from what the application's code does, then read the driver's section in the [Driver reference](../../../../docs/reference/drivers.md) before writing its steps; every official driver is listed there with its operations, policy and binding. Links to `docs/` resolve in a checkout of Proctor; elsewhere, read them as [Reading the docs](../SKILL.md#reading-the-docs) says.

Each driver is declared under `drivers` in `proctor.yaml` with `official: <name>` and a `policy`, and reached through the binding. A step's operation is `<driver name>.<operation>`, such as `api.request` for a driver named `api` with `official: http`.

## Calling the application

| The application exposes | Driver | Notes |
|---|---|---|
| An HTTP or REST API, server-sent events, long polling | `http` ([http](../../../../docs/reference/drivers/apis.md#http), [Streams](../../../../docs/reference/drivers/apis.md#streams)) | Reads back what an act wrote through its own GET, or through a relation to a database driver |
| A WebSocket API | `ws` ([ws](../../../../docs/reference/drivers/apis.md#ws)) | `ws.connect`, `ws.send`, `ws.messages` |
| A gRPC API | `grpc` ([grpc](../../../../docs/reference/drivers/apis.md#grpc)) | Its policy names the `.proto` files, kept under `proctor/`, and each method's kind and targets |
| A web page, a single-page app | `browser` ([Browser checks](../../../../docs/reference/drivers/browser.md)) | Headless Chrome; passkeys, storage and a fake page clock are built in |
| An MCP server over HTTP | `mcp` ([mcp](../../../../docs/reference/drivers/apis.md#mcp)) | Its policy declares the tools a step may call |
| An MCP server over stdio, or another program that speaks JSON-RPC on its stdin and stdout | `cli` with `rpc: lines` ([JSON-RPC programs](../../../../docs/reference/drivers/programs.md#json-rpc-programs)) | `cli.rpc` sends requests and replies, `cli.messages` reads what it sent |
| A command-line tool, a script | `cli` ([CLI checks](../../../../docs/reference/drivers/programs.md#cli-checks)) | Every command declares `kind`; see [cli driver checks](../SKILL.md#cli-driver-checks) |
| A one-shot job that is a Compose service, such as an import or a nightly run | `compose` ([Compose jobs](../../../../docs/reference/drivers/programs.md#compose-jobs)) | Runs in the image the binding pins; needs no cli `wrapper` in authoritative mode |
| An AWS Lambda handler | `lambda` ([lambda](../../../../docs/reference/drivers/aws.md#lambda)) | Under the Lambda Runtime Interface Emulator, never AWS |
| A Linux desktop program | `desktop` ([Desktop checks](../../../../docs/reference/drivers/desktop.md)) | Runs in the driver's own container image |
| OpenTelemetry traces or logs | `otel` ([Telemetry](../../../../docs/reference/drivers/telemetry.md)) | Reads what the application exported to `proctor-sim otel` |

When a step on the application can't read back what it changed, read it where it landed, with one of the drivers below, and declare a `relations` entry from the act's target to the read's ([State checks across drivers](../../../../docs/reference/specifications.md#state-checks-across-drivers)). Declare one only when the application's code shows that the act changes what the read reads. Reads of cassandra, mysql, postgres and sqlite report `<connection>/<table>` targets, so a relation's `shows` can name one table, such as `{ driver: db, target: app/users }`; naming the connection covers all its tables.

## Reading what the application stored

Database drivers read only. Each connects as a verification role or user that can read the declared objects and nothing else, and proves it before the first scenario. The postgres, mysql, mongodb and cassandra drivers stop the run when the proof fails (DB-04, MONGO-05); the redis driver reports a user it can't prove `unproven` and goes ahead (REDIS-05), so give it one that proves ([Redis checks](../../../../docs/reference/drivers/databases.md#redis-checks); [Security model](../../../../docs/security-model.md)). Never give a driver the application's own credentials.

| Store | Driver | The reader it needs |
|---|---|---|
| PostgreSQL | `postgres` ([PostgreSQL checks](../../../../docs/reference/drivers/databases.md#postgresql-checks)) | A role that can only read the declared objects; `up` makes one ([A read-only database role](../../../../docs/guides/environments.md#a-read-only-database-role)) |
| MySQL or MariaDB | `mysql` ([MySQL checks](../../../../docs/reference/drivers/databases.md#mysql-checks)) | A user with `SELECT` on the declared tables only; `up` makes one ([MySQL and MariaDB](../../../../docs/guides/environments.md#mysql-and-mariadb)) |
| SQLite | `sqlite` ([SQLite checks](../../../../docs/reference/drivers/databases.md#sqlite-checks)) | Opens the file read-only (`read_only: proven`); the file must be outside the repository |
| MongoDB | `mongodb` ([MongoDB checks](../../../../docs/reference/drivers/databases.md#mongodb-checks)) | A user that can only read the declared collections; `up` makes one ([MongoDB](../../../../docs/guides/environments.md#mongodb)) |
| Apache Cassandra | `cassandra` ([Cassandra checks](../../../../docs/reference/drivers/databases.md#cassandra-checks)) | A role that is no superuser and can only read the declared tables, on a cluster that authenticates clients; `up` makes one ([Cassandra](../../../../docs/guides/environments.md#cassandra)) |
| DynamoDB | `dynamodb` ([DynamoDB and SQS checks](../../../../docs/reference/drivers/aws.md#dynamodb-and-sqs-checks)) | A local emulator only, which `up` starts and checks before using it ([A local AWS emulator](../../../../docs/guides/environments.md#a-local-aws-emulator)) |
| Redis | `redis` ([Redis checks](../../../../docs/reference/drivers/databases.md#redis-checks)) | A user that may only read the policy's keys, and run `ACL WHOAMI` and `ACL GETUSER` so its proof reads `proven`; any other user is `unproven`, and the run goes ahead |
| Files the application writes | `fs` ([File checks](../../../../docs/reference/drivers/programs.md#file-checks)) | Reads below the roots its policy names; for an application in a container, the binding's `container` reads them there, with no shared folder; `up` [finds Docker's socket](../../../../docs/reference/drivers/programs.md#finding-dockers-socket) for the binding ([Files in a container](../../../../docs/reference/drivers/programs.md#files-in-a-container)) |
| Containers, networks, volumes | `docker` ([Docker checks](../../../../docs/reference/drivers/programs.md#docker-checks)) | Sees only objects with the labels its policy lists |

Each postgres, mysql and sqlite query must be one read-only statement (validation refuses anything else: DB-09, SQLITE-03), and a cassandra query one `SELECT` from a declared table (CASSANDRA-01/02); what a query may read is enforced by sqlite's authorizer at run time and, for postgres and mysql, by the verification role's grants, which Proctor proves before the run (DB-04), so an undeclared table is a run-time `query_error`, not a validation error. A connection's `timeout` bounds its steps (TIME-13).

`${run.id}` is text, and a saved value keeps the type it had where it was saved, so an id the API returned as text doesn't `equal` an integer column, which reads as a number: cast in the query, such as `SELECT CAST(id AS CHAR) AS id` on MySQL or `id::text` on PostgreSQL, to compare with an id the API returned as text.

## Workers and messages

To check a worker, send it the message it consumes, then read what it publishes or stores. Subscribe before the act, since a subscription reads only what arrives after it opens; a Kafka message written before the scenario, such as the event the application publishes when it starts, is read with `kafka.subscribe` `from: { timestamp: ... }`, claiming what tells this application's message apart ([Kafka checks](../../../../docs/reference/drivers/brokers.md#kafka-checks)).

| Broker | Driver | Start the worker with | See that it consumed with | See what it publishes with |
|---|---|---|---|---|
| Kafka | `kafka` ([Kafka checks](../../../../docs/reference/drivers/brokers.md#kafka-checks)) | `kafka.produce` | `kafka.group_offsets` on its group (`read_groups`) | `kafka.subscribe`, then `kafka.messages` |
| RabbitMQ | `rabbitmq` ([RabbitMQ checks](../../../../docs/reference/drivers/brokers.md#rabbitmq-checks)) | `rabbitmq.publish` | `rabbitmq.queue` on its queue (`observe_queues`), or a firehose subscription to `deliver.<queue>` | `rabbitmq.subscribe`, then `rabbitmq.messages` |
| SQS | `sqs` ([DynamoDB and SQS checks](../../../../docs/reference/drivers/aws.md#dynamodb-and-sqs-checks)) | `sqs.send` | a marker message | `sqs.peek` or `sqs.depth` on the queue it writes to |
| Redis Pub/Sub | `redis` ([Pub/Sub](../../../../docs/reference/drivers/databases.md#pubsub)) | the application | a marker message | `redis.subscribe`, then `redis.messages` |

A worker that writes to a database instead is checked through that database's driver and a relation.

What a worker needs ([Workers](../../../../docs/guides/environments.md#workers)):

- **Its event ids.** A consumer that requires a UUID as the event's id gets one from `${uuid.<label>}`, a new UUID for each scenario and label, which counts as unique to the run for FIX-05; `${run.id}` isn't a UUID.
- **Ready before the first scenario.** On Kafka, list the worker's group in the policy's `ready_groups`: the ready check then waits until the group is `Stable` with a member ([Consumer groups](../../../../docs/reference/drivers/brokers.md#consumer-groups)). Other brokers' ready checks cover the broker and its topics or queues, not the application's consumer, so `up` waits for the worker's own line in its log saying it consumes.
- **Proof it handled a message it should ignore.** An absence check, such as `never` or a count of 0 rows, passes before the worker has even read the message. Wait until it has, then check the absence:
  - Kafka: `kafka.group_offsets` on the worker's group and the topic, with `eventually` until `lag: 0`. It shows the topic, so it is also the produce's state check (EXE-07; [Consumer groups](../../../../docs/reference/drivers/brokers.md#consumer-groups)).
  - RabbitMQ: `rabbitmq.queue` on the worker's queue, with `eventually` until `messages: 0` and the `consumers` you expect; it reads the management API, so the binding needs `management_url_env` ([Queue depth](../../../../docs/reference/drivers/brokers.md#queue-depth)). It is the state check of a publish to that queue.
  - Elsewhere, such as on SQS, Redis Pub/Sub or a repository driver that can't read the consumer's progress: send a valid marker message after it, on the same key or queue, and wait for the marker's effect before the absence check.
- **RabbitMQ's default exchange.** A worker that consumes a queue the application publishes to by name is started with `rabbitmq.publish` to `exchange: ""` with the queue as `routing_key` and in `publish_queues`. `rabbitmq.queue` on that queue, or a firehose subscription with routing key `deliver.<queue>` opened before the publish, checks it on the same driver, and the firehose copy's `redelivered` and `properties.headers.user` show who consumed it and whether it came back ([The default exchange and the firehose](../../../../docs/reference/drivers/brokers.md#the-default-exchange-and-the-firehose)); what the worker then did is still read where it wrote.
- **A limited broker user.** Give the driver's user only what the policy names. The rabbitmq driver probes its user's permissions before the first scenario, and a user allowed more, such as a `.*` grant or the `administrator` tag, stops the run (RABBITMQ-04, exit 4; [The binding and permissions](../../../../docs/reference/drivers/brokers.md#the-binding-and-permissions)). The kafka driver can't prove it, so its ACLs must ([Kafka ACLs and the ready check](../../../../docs/reference/drivers/brokers.md#kafka-acls-and-the-ready-check)).

## Upstream services the application calls

Fake them with `proctor-sim`, read by the `fake` driver in the fake's mode: HTTP, WebSocket, OpenID Connect, mail, gRPC, SES and MCP, or with a fake of your own (mode `custom`); `proctor-sim otel` is read by the `otel` driver. See [Fakes](fakes.md).

## A driver the official ones don't cover

Write a repository driver in any language that speaks Proctor's [driver protocol](../../../../docs/reference/driver-protocol.md), with its source in `drivers/<name>/` beside `proctor.yaml`, a `command`, and a runtime `image` pinned by digest unless it needs the CI machine's tools, such as `docker` ([Repository drivers](../../../../docs/guides/repository-drivers.md)). Prefer an official driver and a relation when one can read the state.
