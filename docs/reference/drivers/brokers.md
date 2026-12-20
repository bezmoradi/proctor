# Message broker drivers

The drivers for message brokers: `kafka` and `rabbitmq`.

## Kafka checks

The `kafka` driver produces the messages that start an application's consumers, such as a command a worker acts on, and receives what the application publishes, such as an `order.created` event after a write: `kafka.produce` acts, writing one message, `kafka.subscribe` opens a subscription, a handle named with `as`, before the act, and `kafka.messages` on it (`on`) answers with what has arrived since. A subscription reads each partition directly from its end, or from a time you give, without joining or committing to any consumer group, so the application's group offsets never move. `kafka.group_offsets` reads how far the application's consumer group has got ([Consumer groups](#consumer-groups)). The policy lists the topics steps may read and the topics they may produce to, each by its exact name; give `read_topics`, `produce_topics` or both, and `read_groups` and `ready_groups` for consumer groups:

```yaml
drivers:
  kafka:
    official: kafka
    policy:
      read_topics: [orders.commands, orders.created]
      produce_topics: [orders.commands]
      read_groups: [orders-worker]
      ready_groups: [orders-worker]
```

```yaml
- id: listen
  do: kafka.subscribe
  as: bus
  with: { topics: [orders.commands, orders.created] }
  expect: { equal: { $.subscribed: true } }
- id: command
  do: kafka.produce
  with:
    topic: orders.commands
    key: "o-${run.id}"
    value: { type: create-order, order: "o-${run.id}", qty: 2 }
    headers: { source: proctor }
  expect: { at_least: { $.offset: 0 } }
- id: created
  do: kafka.messages
  on: bus
  with: { text_contains: "o-${run.id}" }
  eventually: { within: 10s, every: 200ms }
  expect:
    any: { $.messages: { topic: orders.created, key: "o-${run.id}", json.event: order.created } }
```

- A topic is named as plain text, not through `${...}` (exit 3, KAFKA-01), and must be one of the policy's `read_topics` for `kafka.subscribe` or `produce_topics` for `kafka.produce` (exit 3, KAFKA-02); at run time a topic outside them is ERROR `invalid_request` with nothing sent. Every policy topic must be used by a step (KAFKA-02). A topic name holds only letters, digits, `.`, `_` and `-`, at most 249 of them, and a name starting with `__`, Kafka's internal topics such as `__consumer_offsets`, is refused in the policy (KAFKA-02).
- `kafka.produce` writes one message to `topic`, with an optional `key` (text, not empty) and `headers` (text values, at most 64), and `value`: text is sent as it is, and any other JSON value as compact JSON, object keys sorted. A `null` value, a tombstone that deletes its key from a compacted topic, is refused (KAFKA-01), so the driver never deletes. The key, value and headers together hold at most 8 MiB (KAFKA-01, an ERROR step when the size is known only once values are inserted), and the driver sends them uncompressed, so the broker checks the size the step gives. `${fill(N)}` may stand in `key`, `value` and header values, and nowhere else in a kafka step's `with` (HTTP-02), so a step can send a message over a topic's `max.message.bytes` (about 1 MiB by default): the broker refuses it, and the step is ERROR `query_error`, naming `MESSAGE_TOO_LARGE`. A keyed message goes to the partition Kafka's Java client picks for that key (murmur2), so it keeps the application's per-key order. The driver waits for every in-sync replica to acknowledge it (`acks=all`) and writes idempotently, so a retry never writes it twice; its fact is `partition` and `offset`. With no acknowledgement by the step's deadline the step is ERROR `timeout`, and the message may or may not have been written. `value` and `headers` may take a declared secret ([Where a secret may stand](../specifications.md#where-a-secret-may-stand)), and both, with `key`, count as data the step writes (FIX-05).
- `kafka.produce` acts on `topic/<topic>`, and isn't destructive: Kafka only appends. It needs a state check (EXE-07): a later `kafka.messages` on a subscription that reads its topic and opened before it, a later `kafka.group_offsets` whose `topics` hold it ([Consumer groups](#consumer-groups)), or, for what the consumer it starts does, a read on another driver that a relation declares, such as `{ act: { driver: kafka, target: topic/orders.commands }, shows: [{ driver: db, target: app }] }`. A read of another topic on the same driver doesn't count, since targets on one driver compare only with each other; subscribe to both topics in one subscription, as above, or declare the topics the application publishes to under a second driver name and a relation to it. In setup it needs a verification step of its scenario that checks its state (FIX-08).
- `kafka.subscribe` takes `topics`, 1 to 16, none repeated (KAFKA-01). It lists each partition's end, the last stable offset, before it returns, and reads from there with `read_committed` isolation, so the subscription receives every message committed after the step: a transaction's messages arrive once it commits, and an aborted one's never. A partition added while it is open isn't read. Its fact is `subscribed`, `topics` and `partitions`, the number of partitions it reads, and its request excerpt lists the offset each one starts at.
- `from: { timestamp: <time> }` starts each partition at its first message whose timestamp is at or after the time instead, or at its end when there is none, so a scenario can read what was written before it began, such as the event an application publishes when it starts. The time is RFC 3339 text, such as `${time.now-2m}`, or a whole number of milliseconds since 1970, such as `${time.now-2m:epoch_ms}` (KAFKA-01). Kafka stamps a message with the time its producer gives, or the broker's when the topic's `message.timestamp.type` is `LogAppendTime`. The trade-off is isolation: a message from before the scenario is as likely another scenario's, another instance's or an earlier run's against a kept environment as this one's, and a start-up event carries no value of the run that `text_contains` or `key` could scope it with. Use the latest time that still covers the message, claim what tells this application's message apart, such as its key or a field only it writes, and use `from` only for messages written before the scenario: for an act of the scenario, subscribe before it.
- `kafka.messages` answers at once with every message the subscription has kept, in the order it received them, which keeps each partition's order: `count`, `messages`, `overflow` and `overflow_reason`, `closed` and `close_reason`. A message has `topic`, `partition`, `offset`, `timestamp` (RFC 3339 in UTC, to the millisecond), `key`, or `key_base64` for a key that isn't UTF-8 text, `headers` with each text value (a repeated header keeps its last value) and `headers_base64` with each other one, `text`, or `base64` for a value that isn't UTF-8 text, `json` when the text parses as JSON, and `tombstone: true` for a null value. `text_contains` keeps only the messages whose value holds that text, and `key` only those with that key. Wait for messages with `eventually`, `consistently` or `never`; TIME-14 applies (see [Streams](apis.md#streams)).
- A topic is shared: the subscription receives what every producer writes to it while it is open, other scenarios' and other runs' included. Scope the read with `text_contains` or `key` holding `${run.id}` or a saved value, or require such a value in `any`. A value the act writes and the read matches without either is refused (FIX-05).
- A subscription keeps the first 10,000 messages and 12 MiB of them, each counting the larger of its size and its size in the fact. Past a limit, or once reading fails, such as when a topic is deleted or its retention removes messages not yet read (`closed: true`, with the cause in `close_reason`; the driver doesn't read again), `overflow` is true and every claim on `$.messages` or `$.count` but `any` and `present` fails, naming the reason. It closes at the end of its scenario, passed, failed or errored, and the driver keeps at most 16 open at once. A message written before the subscription opened isn't received, so subscribe before the act.
- `kafka.subscribe` and `kafka.messages` are verification steps, refused in setup (FIX-03), and need an expectation (EXE-03). `kafka.subscribe` never counts as a state check; `kafka.messages` reads its subscription's `topic/<topic>` targets. `timestamp`, `partition` and `offset` change between runs, so a transcript needs a `scrub` rule for each one it records.

### Consumer groups

A subscription shows what reached a topic, not whether the application's consumer has read it, so an absence check after an act, such as `never` on the rows a malformed message mustn't write, can pass before the consumer even sees the message. `kafka.group_offsets` reads a consumer group's committed offsets, so a step can wait until the group has read past the message first:

```yaml
- id: malformed
  do: kafka.produce
  with: { topic: orders.commands, key: "o-${run.id}", value: "not json" }
  expect: { at_least: { $.offset: 0 } }
- id: consumed
  do: kafka.group_offsets
  with: { group: orders-worker, topics: [orders.commands] }
  eventually: { within: 10s, every: 200ms }
  expect: { equal: { $.lag: 0 } }
- id: nothing-stored
  do: db.query
  with: { connection: app, query: "SELECT count(*) AS n FROM orders WHERE id = $1", args: ["o-${run.id}"] }
  expect: { equal: { "$.rows[0].n": 0 } }
```

- `group` is a group of the policy's `read_groups` and `topics` 1 to 16 topics of `read_topics` or `produce_topics`, each written as plain text and none repeated (KAFKA-01, KAFKA-02). A group name holds only letters, digits, `.`, `_` and `-`, at most 255 of them (KAFKA-01 in a step, KAFKA-02 in the policy).
- The fact is `group`; `state`, Kafka's word for the group, such as `Stable`, `Empty` or `PreparingRebalance`, and `Dead` for a group that doesn't exist; `members`; `lag`, the sum over every partition of `topics`; and `partitions`, one entry per partition with `topic`, `partition`, `committed` (left out when the group has committed nothing there), `end`, the last stable offset, and `lag`, `end` less `committed`, or less the partition's first offset when the group has committed nothing there. Both the classic and the KIP-848 consumer group protocols are read.
- A group's committed offset moves when its consumer commits, which an application that commits automatically may do before it finishes the message, and one that commits in batches only once a batch is done; `lag: 0` proves the consumer read and committed past every message, as well as its commits say. Wait with `eventually`, since the consumer commits after it reads.
- It reads `group/<group>` and shows `topic/<topic>` for each of `topics`, so it counts as the state check of a `kafka.produce` to one of them (EXE-07), and a relation can name it as `{ driver: kafka, target: group/orders-worker }`. It is a verification step, refused in setup (FIX-03), and needs an expectation (EXE-03). `committed`, `end` and the lags change between runs, so a transcript needs a `scrub` rule for each one it records.
- `ready_groups` lists groups the ready check waits for until each is `Stable` with at least one member, so the first scenario doesn't race the application's consumer as it joins. `Stable` means the group has assigned its partitions; a consumer with no committed offset that starts from the latest one (`auto.offset.reset=latest`) can still miss a message written in the moment before it fetches its position, so let the application commit or start from the earliest offset. A group of `ready_groups` needn't be in `read_groups`.

The binding names the brokers, and the SASL password comes only from the environment, never from YAML:

```yaml
drivers:
  kafka:
    bootstrap_servers: ["127.0.0.1:9092"]
    sasl_mechanism: SCRAM-SHA-512
    username: proctor
    password_env: KAFKA_PASSWORD
    tls: true
    ca_bundle: /etc/proctor/kafka-ca.pem
```

`bootstrap_servers` lists 1 to 16 `host:port` addresses. `sasl_mechanism` is `PLAIN`, `SCRAM-SHA-256` or `SCRAM-SHA-512`, and needs the user, in `username` or `username_env`, and `password_env`; `PLAIN` sends the password as it is, so give it `tls: true` outside a local stack. `tls: true` connects over TLS (1.2 or later), trusting the system's roots or, with `ca_bundle`, the certificates of an absolute path to a PEM file of at most 1 MiB. A bad binding exits 3 (KAFKA-03). The driver never creates a topic, joins a consumer group, commits an offset or starts a transaction.

### Kafka ACLs and the ready check

A user that may produce can't be proven read-only, so the driver has no proof. Give the binding's user only what the policy needs, with literal topic and group ACLs: `Describe` on every policy topic, `Read` on each of `read_topics`, `Write` on each of `produce_topics`, and `Describe` on each group of `read_groups` and `ready_groups`, which lets it read a group's state and committed offsets but not join it or commit. It needs no cluster or transactional-id ACL, since it joins no group, creates no topic and starts no transaction; idempotent writes need only `Write` on the topic (Kafka 3.0 or later; older brokers also want `IdempotentWrite` on the cluster):

```sh
kafka-acls.sh --bootstrap-server … --add --allow-principal User:proctor --operation Describe --operation Read --topic orders.created
kafka-acls.sh --bootstrap-server … --add --allow-principal User:proctor --operation Describe --operation Read --operation Write --topic orders.commands
kafka-acls.sh --bootstrap-server … --add --allow-principal User:proctor --operation Describe --group orders-worker
```

The ready check reads the policy topics' metadata, without letting the broker create a topic, and asks the broker what the user may do on each. It is ready when every policy topic exists with at least one partition and the user may `Describe` each, `Read` each of `read_topics` and `Write` each of `produce_topics`, the user may describe each group of `read_groups` and `ready_groups`, and each group of `ready_groups` is `Stable` with members. A topic that doesn't exist yet, or a group of `ready_groups` without members, keeps it waiting, so the environment or the application can create it while Proctor waits ([`--ready-timeout`](../cli.md)); a missing ACL and a refused SASL login fail it at once, naming what to grant. A broker without an authorizer allows everything, and so does the check. The check covers only the policy topics: what else the user may write, Kafka's ACLs decide, so keep them to these.

- `kafka.produce` (`topic`, `key`, `value`, `headers`; fact `partition`, `offset`), `kafka.subscribe` (with `as`; `topics`, `from.timestamp`; fact `subscribed`, `topics`, `partitions`), `kafka.messages` (with `on`; `text_contains`, `key`; fact `count`, `messages` with `topic`, `partition`, `offset`, `timestamp`, `key`, `key_base64`, `headers`, `headers_base64`, `text`, `base64`, `json`, `tombstone`, `overflow`, `overflow_reason`, `closed`, `close_reason`) and `kafka.group_offsets` (`group`, `topics`; fact `group`, `state`, `members`, `lag`, `partitions` with `topic`, `partition`, `committed`, `end`, `lag`). Policy `read_topics` and `produce_topics`, at least one of them, each 1 to 64 topic names, and `read_groups` and `ready_groups`, each 1 to 64 group names; binding `bootstrap_servers`, `sasl_mechanism`, `username` or `username_env`, `password_env`, `tls` and `ca_bundle` (with `tls` only). Connections time out after 3 s, a ready attempt after 3 s, and a call without a step deadline after 10 s. Features `kafka`, `kafka.group_offsets`, `kafka.ready_groups` and `kafka.subscribe_from`. See [Kafka checks](#kafka-checks).

## RabbitMQ checks

The `rabbitmq` driver publishes messages to RabbitMQ and receives what is published there, so a scenario can start a worker that only a message starts and see the events an application publishes. `rabbitmq.publish` acts. `rabbitmq.subscribe` binds a queue of the driver's own to an exchange and opens a handle, named with `as`, and `rabbitmq.messages` on it (`on`) answers with what that queue has received since. `rabbitmq.queue` reads a queue's depth and consumers through the management API ([Queue depth](#queue-depth)). The policy lists the exchanges steps may publish to, the queues they may publish to through the default exchange, the exchanges they may bind to and the queues they may read the depth of; give one or more of the four:

```yaml
drivers:
  mq:
    official: rabbitmq
    policy:
      publish_exchanges: [events]
      publish_queues: [orders.work]
      bind_exchanges: [events, amq.rabbitmq.trace]
      observe_queues: [orders.work]
relations:
  - act: { driver: mq, target: queue/orders.work }
    shows:
      - { driver: db, target: app }
```

```yaml
- id: listen
  do: mq.subscribe
  as: processed
  with: { exchange: events, routing_key: order.processed }
  expect: { equal: { $.subscribed: true } }
- id: start-worker
  do: mq.publish
  with:
    exchange: ""
    routing_key: orders.work
    body: { order_id: "o-${run.id}" }
    properties: { content_type: application/json, message_id: "m-${run.id}" }
  expect: { equal: { $.confirmed: true } }
- id: stored
  do: db.query
  with: { connection: app, query: "SELECT status FROM orders WHERE id = $1", args: ["o-${run.id}"] }
  eventually: { within: 5s, every: 200ms }
  expect: { equal: { "$.rows[0].status": processed } }
- id: event
  do: mq.messages
  on: processed
  with: { text_contains: "o-${run.id}" }
  eventually: { within: 5s, every: 200ms }
  expect:
    any: { $.messages: { routing_key: order.processed, json.order_id: "o-${run.id}", properties.content_type: application/json } }
```

### Publishing

- `rabbitmq.publish` takes `exchange` and `routing_key`, both required, exactly one of `body` and `body_base64`, `mandatory` (default `true`) and `properties`. A text `body` is sent as written and any other value as JSON; `body_base64` is the bytes in standard base64, and an empty message is `body: ""`. `properties` takes `content_type`, `content_encoding`, `correlation_id`, `message_id`, `reply_to`, `type`, `app_id`, `expiration` (milliseconds, as text such as `"60000"`), `delivery_mode` (1 transient, 2 persistent), `priority` (0 to 255) and `headers`, an object whose values are text, numbers, booleans, null, lists and objects, a whole number being sent as a 64-bit integer. The driver sets no property you don't give, `content_type` included. A bad argument is refused (exit 3, RABBITMQ-01).
- `${fill(N)}` may stand in `body` and in `properties.headers` values, and nowhere else in a rabbitmq step's `with` (HTTP-02). The driver publishes a body of at most 8 MiB, and a larger one is ERROR `invalid_request` with nothing published (RABBITMQ-01), so a step can send a message over the broker's `max_message_size`: RabbitMQ refuses it, and the step is ERROR `query_error`, naming `PRECONDITION_FAILED` and both sizes.
- `exchange: ""` is the default exchange, which RabbitMQ routes to the queue `routing_key` names; that queue must be in `publish_queues`, written as plain text (exit 3, RABBITMQ-02). Any other exchange must be in `publish_exchanges`, written as plain text, and its `routing_key` may hold `${...}`. `amq.default` is refused: write `""` (RABBITMQ-01). At run time the exchange and queue are checked again with the values inserted, and one outside the policy is ERROR `invalid_request` with nothing published.
- The driver publishes on a channel in confirm mode and waits for the broker's confirmation. The step is ERROR `query_error` (RABBITMQ-05) when the broker nacks the message, when a `mandatory` message comes back unroutable, because no queue is bound to the exchange with a binding that matches its routing key or the default exchange's queue doesn't exist, and when the exchange doesn't exist; the message says which. With `mandatory: false` a message no queue receives passes. A confirmation that doesn't come by the step's deadline is ERROR `timeout`, and the message may or may not have been routed. The fact is `confirmed`, true whenever the step passes, `mandatory`, `exchange` and `routing_key`.
- A publish changes shared state, so it needs a later state check (EXE-07). Its target is `exchange/<exchange>/<routing key>`, each `${...}` written `{}`, or `queue/<queue>` through the default exchange. A `rabbitmq.messages` on a subscription to the same exchange checks it ([Subscribing](#subscribing)). A message to a queue the application consumes is checked through what the application then does, with a relation from `queue/<queue>` to the read that shows it, as above, or on the same driver by a `rabbitmq.queue` read of that queue ([Queue depth](#queue-depth)) or a firehose subscription to its deliveries ([The default exchange and the firehose](#the-default-exchange-and-the-firehose)). A publish isn't destructive. The values in `body` and `properties` are data it writes (FIX-05), and a declared secret may stand in `body` and `properties.headers` (AUTH-07). In setup it needs a verification step that publishes the same way, or a later step of its scenario that checks its state (FIX-08).

### Subscribing

- `rabbitmq.subscribe` takes `exchange`, which must be in `bind_exchanges` (exit 3, RABBITMQ-02), written as plain text, and `routing_key`, the binding key. On a topic exchange the key may hold `*`, one word, and `#`, any number of words; a direct exchange matches the key as written, and a fanout exchange ignores it. The driver sends no binding arguments, so a headers exchange matches every message. The default exchange is refused (RABBITMQ-01, see [The default exchange and the firehose](#the-default-exchange-and-the-firehose)).
- The driver declares a queue of its own, which RabbitMQ names (`amq.gen-…`), exclusive, auto-delete and classic, binds it and starts consuming before the step passes, so it receives every message routed to it after the step. Binding a queue adds a copy of each message it matches: the application's own queues keep every message. The fact is `subscribed`, `exchange` and `routing_key`, and the step's summary names the queue.
- `rabbitmq.messages` answers at once with every message the queue has received, oldest first: `count`, `messages`, `overflow` and `overflow_reason`, `closed` and `close_reason`. A message has `exchange` (`""` for the default exchange), `routing_key`, `redelivered`, `properties`, `text`, or `base64` for a body that isn't UTF-8 text, and `json` when the text parses as JSON. `properties` holds only the properties the message has: `content_type`, `content_encoding`, `correlation_id`, `message_id`, `reply_to`, `type`, `app_id`, `user_id`, `expiration`, `delivery_mode`, `priority`, `timestamp` (RFC 3339, UTC) and `headers`, where a byte array reads as text when it is UTF-8 and as base64 otherwise, a timestamp as RFC 3339 text and a decimal as a number. `text_contains` keeps only the messages whose body holds that text. Wait for messages with `eventually`, `consistently` or `never`; TIME-14 applies (see [Streams](apis.md#streams)).
- An exchange is shared: the queue receives what every client publishes there while it is bound, other scenarios' and other runs' included. Scope the read with `text_contains` holding `${run.id}` or a saved value, or require such a value in `any`. A value the act publishes and the read matches without either is refused (FIX-05), and a `text_contains` that holds one satisfies it.
- A subscription keeps the first 10,000 messages and 12 MiB of them, each counting the larger of its size and its size in the fact. Past a limit, or once its channel closes, such as when RabbitMQ cancels the consumer because the queue was deleted or the connection is lost (`closed: true`, with the cause in `close_reason`; the driver doesn't bind again), `overflow` is true and every claim on `$.messages` or `$.count` but `any` and `present` fails, naming the reason.
- The subscription closes at the end of its scenario, passed, failed or errored, and the driver deletes its queue; the driver keeps at most 16 open at once. A message published before the subscription opened isn't received, so subscribe before the act: a `none` on a read of a later subscription would pass whatever the act published.
- Both steps are verification steps, refused in setup (FIX-03), and need an expectation (EXE-03). `rabbitmq.subscribe` never counts as a state check. `rabbitmq.messages` reads its subscription's `exchange/<exchange>/<routing key>`, or `exchange/<exchange>` when the key holds `*` or `#`, so it checks a publish to that exchange with that routing key, or with any routing key; a relation names it as such, such as `{ driver: mq, target: exchange/events/order.processed }`. A subscription to the firehose's `deliver.<queue>` reads `queue/<queue>` too ([The default exchange and the firehose](#the-default-exchange-and-the-firehose)).

### The default exchange and the firehose

An application that publishes to the default exchange straight into its own queue, and consumes that queue itself, can't be watched by binding: RabbitMQ binds every queue to the default exchange by the queue's own name only and takes no other binding there, so a message published to it reaches only the queue its routing key names, and the driver's queue never gets a copy. `rabbitmq.subscribe` to `exchange: ""` is refused (exit 3, RABBITMQ-01). Two ways remain:

- Check the effect the message has, such as the row the worker writes, with a relation from the act that made the application publish to the read that shows the effect.
- Turn on RabbitMQ's firehose in the environment, `rabbitmqctl trace_on -p <vhost>` in the `up` script, and subscribe to `amq.rabbitmq.trace`, listed in `bind_exchanges`. RabbitMQ then publishes a copy of every message published in the vhost to that exchange with routing key `publish.<exchange>`, which is `publish.` for the default exchange, and of every message delivered to a queue with `deliver.<queue>`. The copy's body is the message's, and its headers hold `exchange_name`, `routing_keys`, `routed_queues`, `properties`, `user`, `vhost`, `node`, `channel` and `connection`:

```yaml
- id: trace
  do: mq.subscribe
  as: firehose
  with: { exchange: amq.rabbitmq.trace, routing_key: "publish." }
  expect: { equal: { $.subscribed: true } }
# ... the act that makes the application publish
- id: queued
  do: mq.messages
  on: firehose
  with: { text_contains: "o-${run.id}" }
  eventually: { within: 5s, every: 200ms }
  expect:
    any:
      $.messages: { json.order_id: "o-${run.id}", properties.headers.routing_keys: [orders.work], properties.headers.user: app }
```

The firehose traces every message of the vhost, the driver's own publishes included. On a `publish.<exchange>` copy `properties.headers.user` is the user that published the message, so claim it to tell the application's from the driver's; on a `deliver.<queue>` copy it is the user of the consumer the message was delivered to, such as the application's worker, whoever published it. The firehose costs the broker a publish for each message, so turn it on only in a test environment. It is off by default and resets when RabbitMQ restarts; with it off, a subscription to `amq.rabbitmq.trace` binds and receives nothing, which `validate` and the ready check can't see.

A trace subscription's target is `exchange/amq.rabbitmq.trace/<routing key>`, so it checks an act on another driver through a relation. A subscription with routing key `deliver.<queue>`, a queue named as plain text, reads `queue/<queue>` as well: a copy there shows that RabbitMQ delivered a message from that queue to a consumer, so its `rabbitmq.messages` counts as the state check of a `rabbitmq.publish` to that queue on the same driver, such as one through the default exchange to the worker's own queue (EXE-07), and claims on `redelivered` and `properties.headers.user` show who consumed it and whether it came back. Subscribe before the publish, as for any subscription. A second rabbitmq driver with its own policy and a relation to it is no longer needed for this, and a relation between two targets of one driver is refused (INT-20).

```yaml
- id: trace
  do: mq.subscribe
  as: delivered
  with: { exchange: amq.rabbitmq.trace, routing_key: deliver.orders.work }
  expect: { equal: { $.subscribed: true } }
- id: start-worker
  do: mq.publish
  with: { exchange: "", routing_key: orders.work, body: { order_id: "o-${run.id}" } }
  expect: { equal: { $.confirmed: true } }
- id: consumed
  do: mq.messages
  on: delivered
  with: { text_contains: "o-${run.id}" }
  eventually: { within: 5s, every: 200ms }
  expect:
    any: { $.messages: { redelivered: false, properties.headers.user: app } }
```

### Queue depth

`rabbitmq.queue` reads a queue's depth and consumers through RabbitMQ's management HTTP API, so a step can wait until the application's worker has taken every message from its queue before an absence check, or see that a poison message is stuck:

```yaml
- id: drained
  do: mq.queue
  with: { queue: orders.work }
  eventually: { within: 10s, every: 250ms }
  expect: { equal: { $.messages: 0, $.consumers: 1 } }
```

- `queue` is a queue of the policy's `observe_queues`, written as plain text (exit 3, RABBITMQ-01, RABBITMQ-02). The binding needs `management_url_env` ([The binding and permissions](#the-binding-and-permissions)); without it the step is ERROR `not_configured`.
- The fact is `queue`, `type` (`classic`, `quorum` or `stream`), `state`, such as `running`, `messages`, `messages_ready` and `messages_unacknowledged`, the last two being the messages waiting for a consumer and those delivered but not yet acknowledged, and `consumers`. The message counts are the queue's current totals (`enable_queue_totals`), so a count read right after a publish includes it; a broker whose API gives no totals leaves them out, so a claim on them fails rather than passing on old numbers. `consumers` comes from RabbitMQ's statistics, which it refreshes every `collect_statistics_interval`, 5 s by default, and leaves out until it first has, so it may lag by that much: wait longer than the interval with `eventually`, or set it lower in the test environment, such as `collect_statistics_interval = 500` in `rabbitmq.conf`. A queue that doesn't exist, or that the management user can't see, is ERROR `query_error`.
- `messages: 0` shows the queue empty, which after a publish means a consumer took and acknowledged the message, or it expired or was dead-lettered; claim `consumers` too, and a later step on what the consumer did.
- It reads `queue/<queue>`, so it counts as the state check of a `rabbitmq.publish` through the default exchange to that queue (EXE-07). It is a verification step, refused in setup (FIX-03), and needs an expectation (EXE-03). The counts change between runs, so a transcript needs a `scrub` rule for each one it records.
- The ready check waits until the management API shows every queue of `observe_queues`, so an application that declares its queue at start can come up first.

### The binding and permissions

The binding holds the AMQP URI, read from the environment since it holds the password, for `rabbitmq.queue` the management API's URL, also from the environment, and the CA for `amqps` and `https`:

```yaml
drivers:
  mq:
    url_env: RABBITMQ_URL
    management_url_env: RABBITMQ_MANAGEMENT_URL
    ca_bundle: /etc/proctor/rabbitmq-ca.pem
```

The URI is `amqp://<user>:<password>@<host>[:<port>]/<vhost>` (the vhost `/` is `%2F`), or `amqps://` for TLS 1.2 or later, trusting the system's roots or, with `ca_bundle`, the certificates of an absolute path to a PEM file of at most 1 MiB. It must name a user and a password, the driver never falls back to `guest`, and query parameters are refused; a bad binding exits 3 (RABBITMQ-03). Reports show the host, port and vhost, never the URI. The management URL is `http://<user>:<password>@<host>:<port>[/<path>]`, such as `http://monitor:<password>@127.0.0.1:15672`, or `https://`, with the path when the API sits behind a prefix; its user is another user of its own with RabbitMQ's `monitoring` tag and access to the vhost with no permissions, and it needs `ca_bundle` only for an `https` URL whose certificate the system's roots don't sign (RABBITMQ-03):

```sh
rabbitmqctl add_user monitor "$MONITOR_PASSWORD"
rabbitmqctl set_user_tags monitor monitoring
rabbitmqctl set_permissions -p / monitor '^$' '^$' '^$'
``` Connecting times out after 3 s, and every step waits at most until its deadline.

The ready check connects and checks, with a passive declare, that every exchange of `publish_exchanges` and `bind_exchanges` exists, and waits while one doesn't, so an application that declares its exchanges at start can come up first. It doesn't check `publish_queues`: a passive declare of a queue needs the configure permission on it, which would let the user delete it. A publish to a queue that doesn't exist comes back unroutable (RABBITMQ-05).

No AMQP client can read its own permissions, so before the first scenario the driver probes them, and `proof scoped_permissions` (RABBITMQ-04) reports what the probes show, with the command that limits the user to what the policy needs. Each probe asks RabbitMQ for one permission on a name outside the policy and expects it refused (403 ACCESS_REFUSED): configure, by deleting an exchange with a random name; write, by publishing to an exchange with a random name, to `amq.direct` with a random routing key, unless `publish_exchanges` lists it, and to the default exchange with a random routing key, unless `publish_queues` is given; and read, by getting a message from a queue with a random name, from `amq.direct` and from `amq.rabbitmq.trace`, unless `bind_exchanges` lists them. Without `bind_exchanges` it probes configure and read on a random `amq.gen-` name too. No queue or exchange a probe deletes, publishes to or reads from exists, except `amq.direct`, and every routing key matches no binding, so a probe RabbitMQ allows creates, changes and delivers nothing. The proof is `proven` when RabbitMQ refuses every probe, which rules out a wildcard grant such as `.*` but not a grant on another name the probes don't try; `failed` when it allows one, which stops the run (exit 4, `trust_violation`), naming the permission; and `unproven` when a probe doesn't answer. With `management_url_env`, the driver also asks the management API who the AMQP user is, with its own user name and password, and the proof fails when it signs in with the `administrator` or `policymaker` tag, which would let it change the broker over HTTP; it skips this when the AMQP URI uses TLS and the management URL doesn't, so the password never crosses the network in the clear.

A second proof, `monitoring_user` (RABBITMQ-04), checks the management user when `management_url_env` is given: it fails when the user's tags include `administrator` or `policymaker`, or lack `monitoring`, or when RabbitMQ allows it any of the same probes in the vhost, and is `proven` when none does.

The driver publishes only to the policy's exchanges and queues, binds, consumes and deletes only the queues RabbitMQ names for it, and reads the management API only with `GET`. The user needs:

| Permission | On | For |
|---|---|---|
| configure | `amq\.gen-.*` | declaring and deleting its own queues, when `bind_exchanges` is given |
| write | `amq\.gen-.*` | binding its own queues |
| write | each exchange of `publish_exchanges`, and `amq\.default` when `publish_queues` is given | publishing |
| read | `amq\.gen-.*` and each exchange of `bind_exchanges` | binding and consuming |

```sh
rabbitmqctl set_permissions -p / proctor '^(amq\.gen-.*)$' '^(amq\.gen-.*|events|amq\.default)$' '^(amq\.gen-.*|events)$'
```

Write permission on `amq.default` lets the user publish to every queue of the vhost, not only those of `publish_queues`, and RabbitMQ has no narrower grant: only the driver's policy check stands between a step and another queue. Give the driver a user of its own in a vhost of the test environment, never a shared broker's. A step the permissions refuse is ERROR `query_error`, naming the command.

- `rabbitmq.publish` (`exchange`, `routing_key`, `body` or `body_base64`, `mandatory`, `properties`; fact `confirmed`, `mandatory`, `exchange`, `routing_key`), `rabbitmq.subscribe` (with `as`; `exchange`, `routing_key`; fact `subscribed`, `exchange`, `routing_key`), `rabbitmq.messages` (with `on`; `text_contains`; fact `count`, `messages` with `exchange`, `routing_key`, `redelivered`, `properties`, `text`, `base64`, `json`, `overflow`, `overflow_reason`, `closed`, `close_reason`) and `rabbitmq.queue` (`queue`; fact `queue`, `type`, `state`, `consumers`, `messages`, `messages_ready`, `messages_unacknowledged`). Policy `publish_exchanges`, `publish_queues`, `bind_exchanges` and `observe_queues`, at least one of them, each 1 to 64 names of letters, digits and `.` `_` `:` `-`, at most 255 bytes, a queue not starting with `amq.`; `amq.default` and, in `publish_exchanges`, `amq.rabbitmq.trace` are refused, and every name must be used by a step (exit 3, RABBITMQ-02). Binding `url_env`, `management_url_env` and `ca_bundle`. A routing key is at most 255 bytes, and a body at most 8 MiB. Features `rabbitmq`, `rabbitmq.deliver_trace_queue`, `rabbitmq.permission_probes` and `rabbitmq.queue`. See [RabbitMQ checks](#rabbitmq-checks).
