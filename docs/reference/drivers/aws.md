# AWS emulator drivers

The drivers for AWS services, which run only against local emulators, never AWS: `dynamodb`, `sqs`, `ses` and `lambda`.

## DynamoDB and SQS checks

- `dynamodb.get` (`table`, `key`, `consistent`, default true; fact `found`, `item`), `dynamodb.query` (`table`, `index`, `key` with the partition key and at most the sort key, matched by equality, `limit` 1 to 1000; fact `count`, `items`; over 1,000 matches without `limit` is ERROR), `dynamodb.put` (`table`, `item`; fact `written`), which only creates an item and is ERROR when one with its key exists, `dynamodb.update` (`table`, `key`, `set`, `remove`, `condition`; fact `updated`) and `dynamodb.delete` (`table`, `key`, `condition`; fact `deleted`) ([DynamoDB updates and deletes](#dynamodb-updates-and-deletes)). `table` is an alias from the policy's `tables: { <alias>: <table name> }`, and the driver reaches no other table. A `key` value is text or a number, as a DynamoDB key is (DDB-02), and a set is written and read as `{ $ss: [...] }` ([DynamoDB sets](#dynamodb-sets)).
- dynamodb and sqs binding: `endpoint`, `region`, `ca_bundle` (a PEM file of at most 1 MiB, for https only), `access_key_env` and `secret_key_env` (static credentials only).
- `sqs.send` (`queue`, `body`, `attributes`, `delay_seconds` 0 to 900, and for a FIFO queue `group_id`, required, and `dedup_id`; fact `message_id`), `sqs.peek` (`queue`, `max` 1 to 1000, default 1000; fact `count`, `truncated`, `messages` with `message_id`, `body_text`, `body`, `attributes`) and `sqs.depth` (`queue`; fact `visible`, `in_flight`, `delayed`). Policy `queues: { <alias>: <queue name> }` and `peek_hold`. A peek stops after 150 receives, or when 3 receives in a row add nothing and it holds as many messages as the queue reports (20 in a row when it holds fewer); the step's summary says why it's `truncated`.
- `${fill(N)}` may stand in an `sqs.send`'s `body` and attribute values, and nowhere else in an sqs step's `with` (HTTP-02). The driver doesn't cap a message's size, so a step can send one over the queue's maximum message size: the queue refuses it, and the step is ERROR `query_error`, naming how many bytes the body and attributes hold and the queue's error.
- `dynamodb.get`, `dynamodb.query`, `sqs.peek` and `sqs.depth` are verification steps, refused in setup (FIX-03). `dynamodb.put`, `dynamodb.update`, `dynamodb.delete` and `sqs.send` act, and need a later read of the same table or queue alias, or a relation, as their state check (EXE-07).

### DynamoDB updates and deletes

`dynamodb.update` changes one item that exists, and `dynamodb.delete` removes one. Both name the item by its whole primary key, the partition key and the table's sort key if it has one:

```yaml
steps:
  - id: open
    do: dynamodb.get
    with: { table: incidents, key: { id: incident-1, created_at: "2026-01-01T00:00:00Z" } }
    expect: { equal: { $.item.state: open } }
  - id: resolve
    do: dynamodb.update
    with:
      table: incidents
      key: { id: incident-1, created_at: "2026-01-01T00:00:00Z" }
      set: { state: resolved }
      remove: [assignee]
      condition: { state: open }
    expect: { equal: { $.updated: true } }
  - id: resolved
    do: dynamodb.get
    with: { table: incidents, key: { id: incident-1, created_at: "2026-01-01T00:00:00Z" } }
    expect: { equal: { $.item.state: resolved }, absent: [$.item.assignee] }
cleanup:
  - id: reopen
    do: dynamodb.update
    with:
      table: incidents
      key: { id: incident-1, created_at: "2026-01-01T00:00:00Z" }
      set: { state: open }
      condition: { state: resolved }
    expect: { equal: { $.updated: true } }
```

- `set` writes each attribute whole, replacing what it held, and `remove` lists attributes to remove. Both name top-level attributes other than the key's, each once and not in both, and an update needs at least one of them (exit 3, DDB-04). `validate` doesn't read the table, so the step's `key` stands for its key there; at run time the driver reads the table's key schema and refuses a `key` that isn't the whole primary key (ERROR, `invalid_request`, not retried).
- `update` never creates an item: on a missing one nothing is written and the step is ERROR (`invalid_request`). `put` creates items.
- `condition` names attributes and the values the item must hold, compared as DynamoDB compares them, so a set matches in any order. When the item is missing or holds other values, nothing changes and the step is ERROR (`invalid_request`, not retried), naming what the item holds. An empty `condition` is refused (DDB-04). Without a `condition`, `delete` of a missing item passes with `deleted: false`, so a cleanup step can delete what a failed scenario may not have made. `proctor diff` lists a removed or loosened condition as a weakening (`condition_weakened`).
- Both are destructive (EXE-09). Their target is the table alias and the key, such as `incidents/{"created_at":"2026-01-01T00:00:00Z","id":"incident-1"}`. A key that holds `${run.id}` or a saved value belongs to the run. Any other key is a fixed target, which needs an earlier `dynamodb.get` of the same key on the same table, with an expectation, or a waiver; a `query` guards nothing. A cleanup act on a fixed target is sent after a failure only when its guard passed ([Cleanup](../../guides/specifications.md#cleanup)). In setup, each needs a verification step in the set that does the same operation with the same outcome (FIX-08). The values in `set` count as data the step writes (FIX-05); a `delete` writes none.

### DynamoDB sets

A DynamoDB set is written and read as an object with one key: `{ $ss: [a, b] }` for a string set, `{ $ns: [1, 2.5] }` for a number set, and `{ $bs: [AQI=] }` for a binary set in standard base64. A list stays a list, so a claim tells the two apart. A read sorts a set's elements, text and base64 by their bytes and numbers by value, so `equal` compares a set whole:

```yaml
- id: seed
  do: dynamodb.put
  with: { table: rollups, item: { id: "r-${run.id}", probes: { $ss: [p2, p1] }, order: [p2, p1] } }
  expect: { equal: { $.written: true } }
- id: read
  do: dynamodb.get
  with: { table: rollups, key: { id: "r-${run.id}" } }
  expect:
    equal: { $.item.probes: { $ss: [p1, p2] }, $.item.order: [p2, p1] }
    unordered: { "$.item.probes['$ss']": [p2, p1] }
```

Sets work in `item`, `set` and `condition`, at any depth, but not in a `key`. Validation refuses (exit 3, DDB-05) `$ss`, `$ns` or `$bs` beside another key, a set that isn't a list or is empty (DynamoDB has no empty set, so leave the attribute out), an element of the wrong type, and an element given twice, numbers compared by value. An element that holds `${...}` is checked once its value is known, and the same problems make the step ERROR (`invalid_request`). A stored map with a `$ss`, `$ns` or `$bs` key can't be read, since it would read as a set: the step is ERROR (`unsupported_result`). A binary attribute that isn't in a set reads as base64 text, the same as a text attribute, and can't be written.

### SQS peeks

`sqs.peek` reads a queue's messages without deleting any. It receives with visibility timeout 0, and the pilot's emulator then returns the same oldest 10 messages to every receive, so a longer queue reads as `truncated: true`. To read past them, list the queue's alias in `peek_hold`:

```yaml
drivers:
  sqs:
    official: sqs
    policy:
      queues:
        dlq: orders-dlq
      peek_hold: [dlq]
```

A held peek hides each message it receives from every other consumer, your application's included, until about 2 s before the step's deadline and for at most 30 s, then sets every one visible again. If that fails, the step is ERROR and says how many messages stay hidden and for how long. `peek_hold` is off by default, takes only aliases from `queues`, and refuses FIFO queues, where one held message stops the rest of its group (exit 3, rule SQS-03). `proctor diff` lists turning `peek_hold` on, or adding a queue to it, as a `driver_policy_changed` weakening.

`sqs.peek` refuses a queue that has a redrive policy (rule SQS-04). Every receive, held or not, raises each message's `ApproximateReceiveCount`, which counts towards the policy's `maxReceiveCount`, so repeated peeks, for example under `eventually`, would move the queue's messages to its dead-letter queue. Before its first receive, a peek reads the queue's `RedrivePolicy`; if there is one, the step is ERROR (`invalid_request`, not retried), naming the dead-letter queue and `maxReceiveCount`, and nothing is received. Check such a queue with `sqs.depth`, and peek its dead-letter queue instead; `sqs.send` works on it as usual. `validate` can't see a redrive policy, since it doesn't contact SQS, so a `peek_hold` entry for such a queue is accepted and its peeks are refused at run time. Feature `sqs.peek_redrive_refused`.

## ses

`proctor-sim-ses` stands in for Amazon SES: the application sends its email to the sim, and the ses driver reads what the sim got. Every scenario shares the sim's log, so a scenario marks where it starts and reads after the mark:

```yaml
- id: mark
  do: mail.sent
  expect: { present: [$.last_seq] }
  save: { mark: $.last_seq }
- id: signup
  do: app.request
  identity: anonymous
  with: { method: POST, path: /signup, body: { email: "user-${run.id}@example.com" } }
  expect: { equal: { $.status: 201 }, present: [$.body.id] }
- id: welcome
  do: mail.sent
  with: { to: "user-${run.id}@example.com", after: "${mark}" }
  expect:
    equal: { $.count: 1, "$.emails[0].from": noreply@example.com, "$.emails[0].subject": Welcome }
```

- `ses.sent` takes `to` (matched against to, cc and bcc), `from`, both one address compared ignoring case, and `after` (a number, or a saved `"${mark}"`), all optional. Its fact has `count` (the emails), `emails` (oldest first), `last_seq`, `overflow` and `overflow_reason`. An email has `seq`, `message_id`, `from`, `to`, `cc`, `bcc`, `reply_to`, `subject`, `text`, `html` and `sent_at`: for `Simple` content the request's fields, and for `Raw` content the first plain and HTML parts that aren't attachments, decoded to UTF-8 with lines ending in `\n`, and the recipients from the message's headers when `Destination` names none.
- `overflow` is true when emails in scope were dropped from the sim's log, or when more than 100 (12 MiB) are in scope; then every claim on `$.emails` or `$.count` but `any` and `present` fails, naming the reason, so a `none` or a count can't pass over mail the read didn't get (feature `ses.after`). TIME-14 applies to the read (see [Streams](apis.md#streams)).
- After every sample of `ses.sent`, Proctor looks for every credential and secret it knows in each email's `subject`, `text` and `html`. A hit FAILs the step at once with reason `secret_sent_to_fake`, without sampling again, since every recipient of the mail would get it, and an email is searched in the first scenario that reads it, as for [telemetry](telemetry.md) (feature `ses.secret_scan`); headers and attachments of a `Raw` message aren't in the fact and aren't searched.
- `ses.sent` is a verification step, refused in setup (FIX-03); its target is `sent`, so it counts as the state check of a step on the application only through a relation: `{ act: { driver: app, target: /signup }, shows: [{ driver: mail, target: sent }] }`. References such as `${run.id}` and saved values may stand in `to`, `from` and `after`; `${fill(...)}` and `${secret...}` are refused (HTTP-02), and so are `after` as text that isn't one whole reference, or `${run.id}` (EXE-01).
- Binding: `endpoint`, the sim's address as `http://`; no key may end in `_env`, and there is no policy. The driver is ready when `GET <endpoint>/__proctor/routes` answers as `proctor-sim-ses` (feature `sim_ses.routes`); an endpoint that answers as another sim, with 404, or not with HTTP isn't retried, and an answer over 15 MiB is ERROR.
- `proctor-sim-ses [--addr 127.0.0.1:18193] [--identity SENDER]` serves plain HTTP: SESv2 `POST /v2/email/outbound-emails`, `GET /__proctor/routes` (`sim`, `version`, `identities` and `forwarded`) and `GET /__proctor/sent` (`to`, `from`, `after`). `--identity`, repeatable or comma-separated, is a verified domain or address, and a sender outside them is refused with `MessageRejected`, as SES refuses an unverified one; without it every sender is accepted. A request names at most 50 recipients and a raw message is at most 40 MiB; `Template` content is refused, since the sim renders no templates. The log keeps the newest 10,000 emails and 128 MiB of requests, and logs a line when it drops the oldest; a read answers at most 100 emails (12 MiB).

## lambda

The lambda driver invokes AWS Lambda handlers that run locally under the Lambda Runtime Interface Emulator (RIE), which the `public.ecr.aws/lambda/*` base images bundle, so a scenario can check a function that a schedule, a queue or a Function URL triggers. It never reaches AWS: it sends plain HTTP to the emulator's `/2015-03-31/functions/function/invocations`, with no AWS credentials or signature.

```yaml
# proctor/proctor.yaml
drivers:
  lambda:
    official: lambda
    policy:
      functions:
        probe: { timeout: 15s }
        api: { url: true, shows: [probe], timeout: 15s }
# the binding
drivers:
  lambda:
    functions:
      probe: { endpoint: "http://127.0.0.1:9001" }
      api: { endpoint: "http://127.0.0.1:9002" }
# a specification
- id: run-probe
  do: lambda.invoke
  with: { function: probe, event: { source: aws.scheduler, run: "${run.id}" } }
  expect: { equal: { $.status: 200, $.result.result: pass }, absent: [$.error] }
- id: status
  do: lambda.url
  identity: anonymous
  with: { function: api, path: /v1/status.json, query: { component: api } }
  expect: { equal: { $.status: 200, $.body.overall_status: operational } }
```

- `lambda.invoke` (act): `function`, an alias from the policy, and `event`, any JSON value, `{}` when left out. Fact `status`, the emulator's HTTP status, and then one of `result`, the JSON value the function returned (a returned string is a JSON string), `result_text`, an answer that isn't JSON, or `error`, with `type` and `message`. Its target is `function/<alias>`, which a later `lambda.url` read of the same function, a read whose policy `shows` names it, or a [relation](../specifications.md#state-checks-across-drivers) checks (EXE-07).
- `lambda.url`: `function`, `method` (`GET` by default, `HEAD`, `OPTIONS`, `POST`, `PUT`, `PATCH` or `DELETE`), `path`, `query`, `headers` and at most one of `body` (JSON, sent as text with `content-type: application/json` unless `headers` sets one) and `body_text`. The driver builds the payload version 2.0 event that a Function URL sends: `rawPath`, `rawQueryString`, `queryStringParameters`, `headers` (with `host` `<alias>.lambda-url.localhost`, `x-forwarded-proto: https` and the step's own, a `cookie` header moved to `cookies`), `body`, `isBase64Encoded: false` and a `requestContext` with `http.method`, `http.path`, `requestId` and the time. A step's identity is sent as `authorization` (`Bearer <token>` or the header value), and `headers` can't set it then. Fact `status`, `headers` (names in lower case), `cookies`, `body` or `body_text`, `body_invalid` and `error`, read from the function's answer as a Function URL reads it: an object with `statusCode` gives the status, `headers`, `cookies` and `body` (decoded when `isBase64Encoded`), any other JSON answer is a 200 `application/json` body, and an answer that isn't JSON a 200 `text/plain` one. A body is read by what it holds, as in [http](apis.md#http). A function error is a 502 with `error`. `cookies` and a `set-cookie` header are hidden in the report.
- A `lambda.url` with `GET`, `HEAD` or `OPTIONS` reads, and the other methods act; `PUT`, `PATCH` and `DELETE` are destructive (EXE-09). Its target is `function/<alias><path>`, such as `function/api/v1/items/{}`, so a read counts for an act on the same function at that path or one above or below it, or for an invocation of the function. Every `lambda.url` step expects `$.status` (EXE-03), and a read counts as a state check with a 2xx, 3xx, 404, 409, 410, 412 or 423 status. A path must start with `/`, and can't hold `?`, `#`, `\`, a space, a control character or a `.` or `..` segment; header names are written in lower case (LAMBDA-01). A function without `url: true` in the policy can't be called this way (LAMBDA-02).
- A declared secret may stand in an invocation's `event`, and in a `lambda.url`'s `headers`, `body` and `body_text` ([Where a secret may stand](../specifications.md#where-a-secret-may-stand)).
- `${fill(N)}` may stand in a `lambda.invoke`'s `event`, in any text at any depth, and in a `lambda.url`'s `headers` values, `body` and `body_text`, and nowhere else in a lambda step's `with` (HTTP-02), so a step can check the size a function accepts. An event over 6 MiB as JSON, the most a synchronous invocation takes, is ERROR `invalid_request` with nothing sent (LAMBDA-01).
- Policy: `functions: { <alias>: { url, shows, timeout } }`, with at least one alias, each lower case, and `sim_target` ([Lambda endpoints](#lambda-endpoints)). `url: true` lets `lambda.url` call the function. `shows` lists other functions whose invocations a `lambda.url` read of this one shows, such as a status API that reads what a probe wrote, and needs `url: true`. `timeout` is the function's own timeout, a whole number of seconds from 1s to 15m, as its emulator's `AWS_LAMBDA_FUNCTION_TIMEOUT` sets it: a step on the function without a `timeout` of its own waits that long and 2 s more for the answer, and validation refuses a step `timeout` above that (TIME-13). Without it, a step waits `--call-timeout`. A bad policy is refused (LAMBDA-04), and so is an alias no step uses (LAMBDA-03).
- Binding: `functions: { <alias>: { endpoint } }`, one for each alias in the policy, such as `http://127.0.0.1:9001` for an emulator whose port 8080 is published there, or `http://api:8080` when Proctor runs on the emulator's network. No key may end in `_env`.

### Lambda endpoints

The binding names where each function runs, so it is what keeps a run from invoking a real function. An endpoint must be `http://<host>[:<port>]`, with nothing after it, whose host is a loopback address, `localhost`, a name under `.localhost` or `.internal`, such as `host.docker.internal`, or a single-label name, such as a Compose service. Validation with a binding, and `run`, refuse anything else (exit 3, LAMBDA-05), and name an AWS address, such as one under `amazonaws.com`, `amazonaws.com.cn`, `api.aws` or `on.aws`, as one. A name is checked again where it leads: the driver connects only to loopback and private addresses, and before the first scenario reports `proof local_endpoints: proven` when every endpoint's name resolves only to them, or `failed`, which stops the run (`trust_violation`). Link-local addresses, such as the cloud metadata service's, are refused. Proxy settings are ignored and redirects aren't followed.

A loopback endpoint can still be the wrong program: a Proctor sim started on the emulator's port would answer every invocation from its route file, and the steps would check a fake instead of the function. So, after the emulators accept connections, the driver sends one `GET /__proctor/routes` to each endpoint, as the drivers of an application's API do ([Fakes standing in for the application](fakes.md#fakes-standing-in-for-the-application)): `proof not_a_sim` is `proven` when no endpoint answers as a Proctor sim, `failed`, which stops the run (`trust_violation`, exit 4, SIM-02), naming the function, when one does, and `unproven` when a request fails or the sim says a proxy passed the request on. Only when the function under test is itself a sim, set `sim_target: true` in the policy, which leaves the proof `unproven` and which an authoritative run refuses (features `lambda.not_a_sim` and `lambda.sim_target`).

### Function errors and timeouts

The emulator answers a thrown error, an error at start-up and a runtime that exits as a JSON object with `errorType` and `errorMessage`, with status 200 or 502 and no `X-Amz-Function-Error` header. So an answer is a function error when its status isn't 200, it has that header, or it is an object that holds only `errorType` and `errorMessage` as text and `trace`, `stackTrace`, `requestId` or `cause`: `error.type` is `errorType` and `error.message` is `errorMessage`. A function that returns such an object as its result reads as an error too, which the function itself can't tell apart through the emulator. Other answers that aren't 200 read as type `Unhandled`, with their text, cut at 1 KiB, as the message.

A function that runs past its own timeout is stopped by the emulator, which answers `Task timed out after 3.00 seconds`; the driver reads it as `error.type: Sandbox.Timedout`, with that text as the message. A step whose deadline comes first is ERROR `timeout`, and the function keeps running until it ends or reaches its own timeout.

The emulator runs one invocation at a time and stops working when it gets a second, even after the first step gave up waiting. So the driver sends each function's emulator one invocation at a time: a step whose function is still running an earlier one, its own or an earlier step's, waits for it, and is ERROR `timeout` if its deadline comes first, naming what still runs (LAMBDA-06). Set each function's `timeout` in the policy, and give a step that may wait a `timeout` above it.

### What the emulator doesn't do

- **Qualifiers.** The emulator serves one version of one function, answers only for the name `function` and ignores `Qualifier`, so the driver takes no qualifier or function name: a version check would pass whatever it named.
- **`log_type: Tail`.** The emulator sends no `X-Amz-Log-Result`, so a fact can't hold the function's log. The function writes its log to the container's output instead: send that to the file [`app_logs`](../../guides/specifications.md#application-logs) reads, where a line at a failing level fails the scenario and a line holding a credential or secret Proctor knows fails it with `secret_in_app_log`. With `AWS_LAMBDA_LOG_FORMAT=JSON`, a Node.js function's lines are JSON with `level` and `message` (`app_logs.message_field: message`), and a logged error's `message` is an object with `errorType`, `errorMessage` and `stackTrace`, which an `expect_logs` mapping matches by `errorType` and `errorMessage`. Set `app_logs.unparsed: allow`, since the emulator writes its own lines as text.
- **`invocation_type: Event`.** The emulator ignores `X-Amz-Invocation-Type` and answers when the function ends, so an asynchronous invocation can't be made: an act that returned before the function ended would leave the emulator busy for the next step. Invoke the function as the trigger would, with `lambda.invoke`, and check what it did.
