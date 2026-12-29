# Fakes

A suite never reaches a real third-party service, a real identity provider or a real cloud account. Each upstream service the application calls is faked by a simulator, `proctor-sim MODE` (in every release), a fake you write yourself, or a local emulator ([how drivers, fakes and simulators differ](../../../../docs/concepts.md#drivers-fakes-and-simulators)), and one `fake` driver per fake, with the fake's `mode` in its policy, reads what the application sent it with `received` ([The fake driver](../../../../docs/reference/drivers/fakes.md#the-fake-driver)). [The skill of your release](../SKILL.md#the-skill-of-your-release) says where the links to `docs/` lead.

| The application calls | Use | `mode` | Change its answers with |
|---|---|---|---|
| An HTTP API, a webhook receiver, a fixed `https://` host | `proctor-sim http` ([HTTP simulator](../../../../docs/reference/drivers/fakes.md#http-simulator)) | `http` | `fail`, `respond` |
| An AI model's API (Anthropic Messages, OpenAI Chat Completions, OpenAI Responses) | `proctor-sim http` ([Faking an AI model](../../../../docs/reference/drivers/fakes.md#faking-an-ai-model)) | `http` | `respond` |
| A WebSocket service, as a client | `proctor-sim ws` ([WebSocket simulator](../../../../docs/reference/drivers/fakes.md#websocket-simulator)) | `ws` | `script` |
| An OpenID Connect provider | `proctor-sim oidc` ([OpenID Connect simulator](../../../../docs/reference/drivers/fakes.md#openid-connect-simulator)) | `oidc` | `login` |
| A mail provider over SMTP or IMAP | `proctor-sim mail` ([Mail simulator](../../../../docs/reference/drivers/fakes.md#mail-simulator)) | `mail` | `fail`, `seed` |
| A gRPC service | `proctor-sim grpc` ([gRPC simulator](../../../../docs/reference/drivers/fakes.md#grpc-simulator)) | `grpc` | `fail` |
| Amazon SES over HTTP | `proctor-sim ses` ([SES simulator](../../../../docs/reference/drivers/fakes.md#ses-simulator)) | `ses` | |
| An MCP server, as a client, over Streamable HTTP or stdio | `proctor-sim mcp`, and for stdio its relay as the server's command ([MCP simulator](../../../../docs/reference/drivers/fakes.md#mcp-simulator)) | `mcp` | `script` |
| A service no simulator covers, such as an SMS gateway or a device protocol | a fake you write in any language that appends one JSON line per message to a file ([Fakes you write](../../../../docs/reference/drivers/fakes.md#fakes-you-write)) | `custom` | the fake itself |
| A program it starts, such as a bundled CLI or an agent | `proctor-spy` in front of it ([Watching a subprocess](environment.md#watching-a-subprocess)) | `spy` | |
| An OpenTelemetry collector | `proctor-sim otel` ([Telemetry](../../../../docs/reference/drivers/telemetry.md)), read by the `otel` driver | | |
| DynamoDB, SQS and other AWS services | a local emulator `up` starts ([A local AWS emulator](../../../../docs/guides/environments.md#a-local-aws-emulator)), read by `dynamodb` and `sqs` | | |

Every `received` takes `after` (a saved mark), `where` (entry paths mapped to an exact value, `{ matches: <RE2> }` or `{ contains: <value> }`) and `text_contains`, and answers `count`, `entries`, `unmatched`, `last_seq` and `overflow`. It also looks for each credential and secret Proctor knows in what the application sent, and fails the step when one reached the fake (`secret_sent_to_fake`). Validation refuses an operation, argument or entry field the fake's mode doesn't have (FAKE-01), so a claim on a mistyped field can't pass.

## Protected route files and protos

A simulator's route file or configuration, every answer `file` it names and every `.proto` file a gRPC route file lists, live under `proctor/environments/`, such as `proctor/environments/sims/payments.yaml`, so they're protected and `proctor diff` shows their changes; elsewhere under `proctor/` a YAML file is taken for an unlisted specification (INT-05). Name the file in the fake's policy as `file`:

```yaml
# proctor/proctor.yaml
drivers:
  payments: { official: fake, policy: { mode: http, file: environments/sims/payments.yaml } }
  ledger: { official: fake, policy: { mode: grpc, file: environments/sims/ledger.yaml } }
  mail: { official: fake, policy: { mode: mail, file: environments/sims/mail.yaml } }
```

Before the first scenario the driver checks that its simulator serves exactly that file, and the files beside it, or the run stops (`proof sim_file`, SIM-01). An authoritative run refuses a fake driver of a simulator whose policy names no file, so name it from the start ([The file a simulator serves](../../../../docs/reference/drivers/fakes.md#the-file-a-simulator-serves)). The environment's `up` starts each simulator with the same file it names.

## Matching requests

A route matches on `method`, `path`, `host`, `query`, `headers`, and on the body ([HTTP simulator](../../../../docs/reference/drivers/fakes.md#http-simulator)):

- `body` is a JSON subset: every key it lists must match, and lists must be equal.
- `match.body_paths` matches values inside a JSON body by path, with `[*]` for any element of a list and filters such as `[?@.role=='user']`, each value exact, `{ matches: <RE2> }` or `{ contains: <value> }`. Use it for a regular expression inside a body or one element of a list, which `body` can't express.
- `match.anthropic`, `match.openai` and `match.openai_responses` tell AI-model requests apart by the tools they offer (`tools_exactly`, `tools_include`) by the prompt (`prompt_matches` for the last user message, `first_prompt_matches` for the one that started the conversation, `system_matches`) and by `turn: first` or `turn: followup`, so an agent's tool-result request is tied to its conversation.

The first matching route wins; a request no route matches gets a 404 and is counted in `unmatched`, which a read can claim is 0.

## Faking an AI model

A route answers as the model's API with `respond.anthropic`, `respond.openai` or `respond.openai_responses`: text, tool calls, a stop reason and usage, streamed as server-sent events when the request asks for a stream ([Faking an AI model](../../../../docs/reference/drivers/fakes.md#faking-an-ai-model)). Point the application's SDK at the simulator with its base URL setting, such as `ANTHROPIC_BASE_URL`, and give it a dummy key. Claim what the application sent the model, such as the tool results it returned, with `received`. Answer one of the provider's documented errors by name, such as `error: anthropic.not_found`, instead of writing its body ([API errors](../../../../docs/reference/drivers/fakes.md#api-errors)). Give the route `validate: anthropic`, `validate: openai` or `validate: openai_responses` so a request the API would refuse, such as a tool call without its result or a thinking block changed on its way back, gets the API's 400 instead of an answer ([Checking requests as the API does](../../../../docs/reference/drivers/fakes.md#checking-requests-as-the-api-does)).

## Faults and answers as input

`respond` gives one scenario a list of answers for one route, served in order, then the route's own answer again, or with `then: keep` the last one until the scenario ends, such as an overloaded error, then a tool call, then the final text ([Answer sequences](../../../../docs/reference/drivers/fakes.md#answer-sequences)). `fail` makes a route fail (a 4xx or 5xx status, a reset) or answer late until the scenario ends; a different successful answer is a `respond`. `script` (ws and mcp), `login` (oidc), `fail` and `seed` (mail) and `fail` (grpc) do the same for their modes.

Each of these is an act: it changes what the simulator does, so it needs a later read on the same driver as its state check (EXE-07), or validation refuses the scenario. Mark the log before the act and read after the mark:

```yaml
- id: vendor-down
  do: payments.fail
  as: outage
  with: { route: charge, status: 503, json: { error: unavailable } }
  expect: { equal: { $.active: true } }
  save: { mark: $.last_seq }
- id: checkout
  do: api.request
  identity: anonymous
  with: { method: POST, path: /v1/orders, body: { sku: A1, ref: "o-${run.id}" } }
  expect: { equal: { $.status: 502, $.body.error: payment_unavailable } }
- id: charge-attempted
  do: payments.received
  with: { after: "${mark}", where: { $.route: charge } }
  expect:
    equal: { $.count: 1, $.unmatched: 0 }
    any: { $.entries: { fault: true, status: 503 } }
```

The read on the simulator is the state check of the fault. It counts as the state check of the application's act only through a relation, such as `{ act: { driver: api, target: /v1/orders }, shows: [{ driver: payments, target: routes/charge }] }`, declared when the application's code shows that the act calls that route; otherwise read the act's effect back from the application too.

## Reaching the simulator

- An application with a configurable base URL calls the simulator's address directly.
- A client that calls a fixed `https://` host and honours `HTTPS_PROXY` reaches the simulator through `--proxy` when the route file lists the host under `intercept`; the client trusts only the simulator's CA (`--ca-out`) ([Fixed HTTPS hosts](../../../../docs/reference/drivers/fakes.md#fixed-https-hosts)).
- An application in a container runs the simulator in a container too, from the Linux programs in the release archives ([Docker on macOS](environment.md#docker-on-macos)).
- A client that refuses private addresses, and one that ignores proxies, need the recipes in [Guarded clients](environment.md#guarded-clients).
