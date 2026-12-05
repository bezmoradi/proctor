# Fakes

A suite never reaches a real third-party service, a real identity provider or a real cloud account. Each upstream service the application calls is faked by a Proctor simulator (`proctor-sim-*`, in every release) read by its own driver, or by a local emulator. Links to `docs/` resolve in a checkout of Proctor; elsewhere, read them as [Reading the docs](../SKILL.md#reading-the-docs) says.

| The application calls | Simulator | Driver | Read it with | Change its answers with |
|---|---|---|---|---|
| An HTTP API, a webhook receiver, a fixed `https://` host | `proctor-sim-http` ([HTTP fakes](../../../../docs/reference/drivers/fakes.md#http-fakes)) | `stub` | `stub.received` | `stub.fail`, `stub.respond` |
| An AI model's API (Anthropic Messages, OpenAI Chat Completions) | `proctor-sim-http` ([Faking an AI model](../../../../docs/reference/drivers/fakes.md#faking-an-ai-model)) | `stub` | `stub.received` | `stub.respond` |
| A WebSocket service, as a client | `proctor-sim-ws` ([WebSocket fakes](../../../../docs/reference/drivers/fakes.md#websocket-fakes)) | `wsstub` | `wsstub.sessions` | `wsstub.script` |
| An OpenID Connect provider | `proctor-sim-oidc` ([OpenID Connect fakes](../../../../docs/reference/drivers/fakes.md#openid-connect-fakes)) | `oidcstub` | `oidcstub.received` | `oidcstub.login` |
| A mail provider over SMTP or IMAP | `proctor-sim-mail` ([Mail fakes](../../../../docs/reference/drivers/fakes.md#mail-fakes)) | `mailstub` | `mailstub.sent`, `mailstub.imap_log` | `mailstub.fail`, `mailstub.seed` |
| A gRPC service | `proctor-sim-grpc` ([gRPC fakes](../../../../docs/reference/drivers/fakes.md#grpc-fakes)) | `grpcstub` | `grpcstub.received` | `grpcstub.fail` |
| Amazon SES over HTTP | `proctor-sim-ses` ([ses](../../../../docs/reference/drivers/aws.md#ses)) | `ses` | `ses.sent` | |
| An OpenTelemetry collector | `proctor-sim-otel` ([Telemetry](../../../../docs/reference/drivers/telemetry.md)) | `otel` | `otel.spans`, `otel.logs` | |
| A service no simulator covers, such as an SMS gateway or a device protocol | a fake you write in any language that writes a notebook, one JSON line per message ([Home-made fakes](../../../../docs/reference/drivers/notebook.md)) | `notebook` | `notebook.received` | the fake itself |
| DynamoDB, SQS and other AWS services | a local emulator `up` starts ([A local AWS emulator](../../../../docs/guides/environments.md#a-local-aws-emulator)) | `dynamodb`, `sqs` | | |

The reads of every simulator but `proctor-sim-ses`, and `notebook.received`, also look for each credential and secret Proctor knows in what the application sent, and fail the step when one reached the fake (`secret_sent_to_fake`).

## Protected route files and protos

A sim's route file or configuration, every answer `file` it names and every `.proto` file a gRPC route file lists, live under `proctor/environments/`, such as `proctor/environments/sims/payments.yaml`, so they're protected and `proctor diff` shows their changes; elsewhere under `proctor/` a YAML file is taken for an unlisted specification (INT-05). Name the file in the driver's policy, `routes` for `stub`, `wsstub` and `grpcstub`, `config` for `oidcstub` and `mailstub`:

```yaml
# proctor/proctor.yaml
drivers:
  payments: { official: stub, policy: { routes: environments/sims/payments.yaml } }
  ledger: { official: grpcstub, policy: { routes: environments/sims/ledger.yaml } }
  mail: { official: mailstub, policy: { config: environments/sims/mail.yaml } }
```

Before the first scenario the driver checks that its sim serves exactly that file, and the files beside it, or the run stops (`proof sim_file`, SIM-01). An authoritative run refuses a stub driver whose policy names no file, so name it from the start ([The file a sim serves](../../../../docs/reference/drivers/fakes.md#the-file-a-sim-serves)). The environment's `up` starts each sim with the same file it names.

## Matching requests

A route matches on `method`, `path`, `host`, `query`, `headers`, and on the body ([HTTP fakes](../../../../docs/reference/drivers/fakes.md#http-fakes)):

- `body` is a JSON subset: every key it lists must match, and lists must be equal.
- `match.body_paths` matches values inside a JSON body by path, with `[*]` for any element of a list and filters such as `[?@.role=='user']`, each value exact, `{ matches: <RE2> }` or `{ contains: <value> }`. Use it for a regular expression inside a body or one element of a list, which `body` can't express.
- `match.anthropic` and `match.openai` tell AI-model requests apart by the tools they offer (`tools_exactly`, `tools_include`) by the prompt (`prompt_matches` for the last user message, `first_prompt_matches` for the one that started the conversation, `system_matches`) and by `turn: first` or `turn: followup`, so an agent's tool-result request is tied to its conversation.

The first matching route wins; a request no route matches gets a 404 and is counted in `unmatched`, which a read can claim is 0.

## Faking an AI model

A route answers as the model's API with `respond.anthropic` or `respond.openai`: text, tool calls, a stop reason and usage, streamed as server-sent events when the request asks for a stream ([Faking an AI model](../../../../docs/reference/drivers/fakes.md#faking-an-ai-model)). Point the application's SDK at the sim with its base URL setting, such as `ANTHROPIC_BASE_URL`, and give it a dummy key. Claim what the application sent the model, such as the tool results it returned, on `stub.received`.

## Faults and answers as input

`stub.respond` gives one scenario a list of answers for one route, served in order, then the route's own answer again, such as an overloaded error, then a tool call, then the final text ([Answer sequences](../../../../docs/reference/drivers/fakes.md#answer-sequences)). `stub.fail` makes a route fail, answer late or answer differently until the scenario ends. `wsstub.script`, `oidcstub.login`, `mailstub.fail`, `mailstub.seed` and `grpcstub.fail` do the same for their sims.

Each of these is an act: it changes what the sim does, so it needs a later read on the same driver as its state check (EXE-07), or validation refuses the scenario. Mark the log before the act and read after the mark:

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
  with: { route: charge, after: "${mark}" }
  expect:
    equal: { $.count: 1, $.unmatched: 0 }
    any: { $.requests: { fault: true, status: 503 } }
```

The read on the sim is the state check of the fault. It counts as the state check of the application's act only through a relation, such as `{ act: { driver: api, target: /v1/orders }, shows: [{ driver: payments, target: routes/charge }] }`, declared when the application's code shows that the act calls that route; otherwise read the act's effect back from the application too.

## Reaching the sim

- An application with a configurable base URL calls the sim's address directly.
- A client that calls a fixed `https://` host and honours `HTTPS_PROXY` reaches the sim through `--proxy` when the route file lists the host under `intercept`; the client trusts only the sim's CA (`--ca-out`) ([Fixed HTTPS hosts](../../../../docs/reference/drivers/fakes.md#fixed-https-hosts)).
- An application in a container runs the sim in a container too, from the Linux programs in the release archives ([Docker on macOS](environment.md#docker-on-macos)).
- A client that refuses private addresses, and one that ignores proxies, need the recipes in [Guarded clients](environment.md#guarded-clients).
