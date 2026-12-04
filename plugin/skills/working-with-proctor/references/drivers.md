# Drivers for each technology

Pick drivers from what the application's code does, then read the driver's section in the [Driver reference](../../../../docs/reference/drivers.md) before writing its steps; every official driver is listed there with its operations, policy and binding. Links to `docs/` resolve in a checkout of Proctor; elsewhere, read them as [Reading the docs](../SKILL.md#reading-the-docs) says.

Each driver is declared under `drivers` in `proctor.yaml` with `official: <name>` and a `policy`, and reached through the binding. A step's operation is `<driver name>.<operation>`, such as `api.request` for a driver named `api` with `official: http`.

## Calling the application

| The application exposes | Driver | Notes |
|---|---|---|
| An HTTP or REST API, server-sent events, long polling | `http` ([http](../../../../docs/reference/drivers.md#http), [Streams](../../../../docs/reference/drivers.md#streams)) | Reads back what an act wrote through its own GET, or through a relation to a database driver |
| A WebSocket API | `ws` ([ws](../../../../docs/reference/drivers.md#ws)) | `ws.connect`, `ws.send`, `ws.messages` |
| A gRPC API | `grpc` ([grpc](../../../../docs/reference/drivers.md#grpc)) | Its policy names the `.proto` files, kept under `proctor/`, and each method's kind and targets |
| A web page, a single-page app | `browser` ([Browser checks](../../../../docs/reference/drivers.md#browser-checks)) | Headless Chrome; passkeys, storage and a fake page clock are built in |
| An MCP server | `mcp` ([mcp](../../../../docs/reference/drivers.md#mcp)) | Its policy declares the tools a step may call |
| A command-line tool, a one-shot job, a script | `cli` ([CLI checks](../../../../docs/reference/drivers.md#cli-checks)) | Every command declares `kind`; see [cli checks](../SKILL.md#cli-checks) |
| An AWS Lambda handler | `lambda` ([lambda](../../../../docs/reference/drivers.md#lambda)) | Under the Lambda Runtime Interface Emulator, never AWS |
| A Linux desktop program | `desktop` ([Desktop checks](../../../../docs/reference/drivers.md#desktop-checks)) | Runs in the driver's own container image |
| OpenTelemetry traces or logs | `otel` ([Telemetry](../../../../docs/reference/drivers.md#telemetry)) | Reads what the application exported to `proctor-sim-otel` |

When a step on the application can't read back what it changed, read it where it landed, with one of the drivers below, and declare a `relations` entry from the act's target to the read's ([State checks across drivers](../../../../docs/reference/specifications.md#state-checks-across-drivers)). Declare one only when the application's code shows that the act changes what the read reads. Reads of cassandra, mysql, postgres and sqlite report `<connection>/<table>` targets, so a relation's `shows` can name one table, such as `{ driver: db, target: app/users }`; naming the connection covers all its tables.

## Reading what the application stored

Database drivers read only. Each connects as a verification role or user that can read the declared objects and nothing else, and proves it before the first scenario, or the run stops (DB-04, MONGO-05, REDIS-05; [Security model](../../../../docs/security-model.md)). Never give a driver the application's own credentials.

| Store | Driver | The reader it needs |
|---|---|---|
| PostgreSQL | `postgres` ([PostgreSQL checks](../../../../docs/reference/drivers.md#postgresql-checks)) | A role that can only read the declared objects; the kit's `proctor_pg_reader` makes one ([A read-only database role](../../../../docs/guides/environments.md#a-read-only-database-role)) |
| MySQL or MariaDB | `mysql` ([MySQL checks](../../../../docs/reference/drivers.md#mysql-checks)) | A user with `SELECT` on the declared tables only; the kit's `proctor_mysql_reader` makes one ([MySQL and MariaDB](../../../../docs/guides/environments.md#mysql-and-mariadb)) |
| SQLite | `sqlite` ([SQLite checks](../../../../docs/reference/drivers.md#sqlite-checks)) | Opens the file read-only (`read_only: proven`); the file must be outside the repository |
| MongoDB | `mongodb` ([MongoDB checks](../../../../docs/reference/drivers.md#mongodb-checks)) | A user that can only read the declared collections; the kit's `proctor_mongo_reader` makes one ([MongoDB](../../../../docs/guides/environments.md#mongodb)) |
| Apache Cassandra | `cassandra` ([Cassandra checks](../../../../docs/reference/drivers.md#cassandra-checks)) | A role that is no superuser and can only read the declared tables, on a cluster that authenticates clients; the kit's `proctor_cassandra_reader` makes one ([Cassandra](../../../../docs/guides/environments.md#cassandra)) |
| DynamoDB | `dynamodb` ([DynamoDB and SQS checks](../../../../docs/reference/drivers.md#dynamodb-and-sqs-checks)) | A local emulator only; the kit's `proctor_aws_up` starts one ([A local AWS emulator](../../../../docs/guides/environments.md#a-local-aws-emulator)) |
| Redis | `redis` ([Redis checks](../../../../docs/reference/drivers.md#redis-checks)) | A user that can't write |
| Files the application writes | `fs` ([File checks](../../../../docs/reference/drivers.md#file-checks)) | Reads below the roots its policy names |
| Containers, networks, volumes | `docker` ([Docker checks](../../../../docs/reference/drivers.md#docker-checks)) | Sees only objects with the labels its policy lists |

Each postgres, mysql and sqlite query must be one read-only statement (validation refuses anything else: DB-09, SQLITE-03), and a cassandra query one `SELECT` from a declared table (CASSANDRA-01/02); what a query may read is enforced by sqlite's authorizer at run time and, for postgres and mysql, by the verification role's grants, which Proctor proves before the run (DB-04), so an undeclared table is a run-time `query_error`, not a validation error. A connection's `timeout` bounds its steps (TIME-13).

A saved value, like `${run.id}`, is text, while an integer column reads as a number, so `equal` between them fails: cast in the query, such as `SELECT CAST(id AS CHAR) AS id` on MySQL or `id::text` on PostgreSQL, to compare with an id the API returned as text.

## Workers and messages

To check a worker, send it the message it consumes, then read what it publishes or stores. Subscribe before the act, since a subscription reads only what arrives after it opens.

| Broker | Driver | Start the worker with | See what it publishes with |
|---|---|---|---|
| Kafka | `kafka` ([Kafka checks](../../../../docs/reference/drivers.md#kafka-checks)) | `kafka.produce` | `kafka.subscribe`, then `kafka.messages` |
| RabbitMQ | `rabbitmq` ([RabbitMQ checks](../../../../docs/reference/drivers.md#rabbitmq-checks)) | `rabbitmq.publish` | `rabbitmq.subscribe`, then `rabbitmq.messages` |
| SQS | `sqs` ([DynamoDB and SQS checks](../../../../docs/reference/drivers.md#dynamodb-and-sqs-checks)) | `sqs.send` | `sqs.peek` or `sqs.depth` on the queue it writes to |
| Redis Pub/Sub | `redis` ([Pub/Sub](../../../../docs/reference/drivers.md#pubsub)) | the application | `redis.subscribe`, then `redis.messages` |

A worker that writes to a database instead is checked through that database's driver and a relation.

What a worker needs ([Workers](../../../../docs/guides/environments.md#workers)):

- **Its event ids.** A consumer that requires a UUID as the event's id gets one from `${uuid.<label>}`, a new UUID for each scenario and label, which counts as unique to the run for FIX-05; `${run.id}` isn't a UUID.
- **Ready before the first scenario.** A broker driver's ready check covers the broker and its topics or queues, not the application's consumer: `up` waits for the worker's own line saying it consumes, such as after its group joined, with `proctor_wait_log`.
- **Proof it handled a message it should ignore.** An absence check, such as `never` or a count of 0 rows, passes before the worker has even read the message. Wait until it has: send a valid marker message after it, on the same key or queue, and wait for the marker's effect before the absence check; or, where the driver can read the consumer group's progress, wait for that.
- **RabbitMQ's default exchange.** A worker that consumes a queue the application publishes to by name is started with `rabbitmq.publish` to `exchange: ""` with the queue as `routing_key` and in `publish_queues`, and a relation from `queue/<queue>` to where the worker writes; what it consumes is seen through the firehose ([The default exchange and the firehose](../../../../docs/reference/drivers.md#the-default-exchange-and-the-firehose)).

## Upstream services the application calls

Fake them with Proctor's simulators, each read by its own driver: HTTP (`stub`), WebSocket (`wsstub`), OpenID Connect (`oidcstub`), mail (`mailstub`), gRPC (`grpcstub`), SES (`ses`) and OpenTelemetry (`otel`). See [Fakes](fakes.md).

## A driver the official ones don't cover

Write a repository driver, a program of your own that speaks Proctor's driver protocol, and pin its checksum ([Repository drivers](../../../../docs/guides/repository-drivers.md)). Prefer an official driver and a relation when one can read the state.
