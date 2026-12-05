# Fakes

The simulators that stand in for the services an application calls, and the stub drivers that read what each one received: HTTP, WebSocket, OpenID Connect, mail and gRPC, and how to run them in containers.

## HTTP fakes

`proctor-sim-http` stands in for an HTTP service your application calls, such as a vendor API, and the `stub` driver reads the requests it got and makes it fail on demand. Run one sim per faked service, each with its own `--addr`, route file and driver, such as `payments: { official: stub }` in `proctor.yaml` and `payments: { endpoint: "https://payments.sim.test:18194", ca_bundle: /tmp/sim/payments-ca.pem }` in the binding.

Keep the route file under `proctor/environments/`, such as `proctor/environments/sims/payments.yaml`, so it's protected and `proctor diff` shows its changes; elsewhere under `proctor/` it would be taken for an unlisted specification (INT-05). Name it in the driver's policy, `payments: { official: stub, policy: { routes: environments/sims/payments.yaml } }`, so a run checks that the sim serves it ([The file a sim serves](#the-file-a-sim-serves)). It is strict YAML, like Proctor's own files: unknown or duplicate keys, anchors, aliases, merge keys, explicit tags and a second document are refused, and the sim exits 2 naming the line.

```yaml
# proctor/environments/sims/payments.yaml
version: 1
redact: { headers: [x-vendor-signature], json_paths: [login.credentials.password], query: [token] }
routes:
  - id: vendor_login
    match:
      method: POST
      path: /v2/login.json
      body: { login: { credentials: { user: proctor } } }
    respond:
      headers: { Set-Cookie: "vendor-session=sim-token; Path=/" }
      json: { data: [{ login: { token: sim-token } }] }
  - id: refunds
    match:
      method: GET
      path: /v2/refunds.json
      query: { filter: { matches: 'eq\(refund\.state,"pending"\)' } }
      headers: { cookie: { matches: '.*vendor-session=sim-token.*' } }
    respond: { file: payments/refunds.json, headers: { Content-Type: application/json } }
  - id: charge_get
    match: { method: GET, path: "/v2/merchants/{merchant}/charges/{charge}" }
    respond: { json: { id: "{{path.charge}}", state: captured }, delay: 200ms }
```

A fake identity provider answers each token by its form field, and lets a page on any local port call it with cookies:

```yaml
# proctor/environments/sims/identity.yaml
version: 1
redact: { form: [client_secret] }
cors: { origins: ["http://127.0.0.1:*"], credentials: true, headers: [content-type] }
routes:
  - id: introspect_active
    match: { method: POST, path: /oauth2/introspect, form: { token: sim-active } }
    respond: { json: { active: true, scope: "orders:read" } }
  - id: introspect_other
    match: { method: POST, path: /oauth2/introspect }
    respond: { json: { active: false } }
  - id: token
    match: { method: POST, path: /oauth2/token, form: { grant_type: authorization_code, code_verifier: { matches: "[A-Za-z0-9._~-]{43,128}" } } }
    respond: { json: { access_token: sim-active, token_type: Bearer, expires_in: 900 } }
```

A fake JSON-RPC service tells its methods apart on one path and answers each request with its own `id`:

```yaml
routes:
  - id: tools_list
    match: { method: POST, path: /rpc, body: { method: tools/list } }
    respond: { json: { jsonrpc: "2.0", id: "{{body.id}}", result: { tools: [] } } }
  - id: tools_call
    match: { method: POST, path: /rpc, body: { method: tools/call } }
    respond: { json: { jsonrpc: "2.0", id: "{{body.id}}", result: { content: [{ type: text, text: "called {{body.params.name}}" }] } } }
```

- A route's `id` matches `^[a-z][a-z0-9_]{0,62}$`. `method` and `path` are required; `host`, `query`, `headers` (names in any case), and `body`, `body_paths`, `anthropic` or `openai` (a JSON body), or `form`, narrow the match. In `query`, `headers` and `form`, a value is exact text or `{ matches: <RE2> }`, which must match the whole value; a name sent more than once matches when any of its values does, and extra names are allowed.
- `host` is a host name or IP address in lower case, without a port, such as `host: api.vendor.example.test`, or `{ matches: <RE2> }` for several. It is compared with the host the request names in `Host`, or in a proxy request's URL, without the port and in lower case, so one sim can answer several hosts on one path, as a proxy sim does. A host with a port, in upper case or with a wildcard is refused (exit 2); a route without `host` answers every host.
- `body` is a JSON subset: every key it lists must match, and lists and other values must be equal; a body that isn't JSON never matches. Its values are YAML, so quote one that must stay text, such as `jsonrpc: "2.0"`. A `body` value is exact: `{ matches: ... }` under `body` is refused (exit 2), because it would match only an object whose one key is `matches`; match a field that varies with `body_paths`. Routes on one path tell JSON-RPC or GraphQL operations apart by the body, as in the example above.
- `body_paths` maps JSON paths to what the value there must be, every path holding (at most 32). A path is written as in specifications, `$` then `.name`, `['name']`, `[0]` or `[-1]` (from the end), plus `[*]` for every element of a list and a filter, `[?@.role=='user']`, for every element whose value at that path equals a quoted text, a number, `true`, `false` or `null`. The value is exact JSON, `{ matches: <RE2> }`, which must match the whole of a text value, or `{ contains: <value> }`, which holds for a list with an element equal to the value and for a text holding the value as a substring. A path through `[*]` or a filter holds when any value it reaches does, and a path that reaches nothing never holds. An object whose one key is `matches` or `contains` reads as the condition, so match such an object one level deeper. A path that doesn't parse, a pattern that doesn't compile and `{ matches: ... }` inside an exact value are refused (exit 2), naming the line.

```yaml
- id: refund_large
  match:
    method: POST
    path: /v2/refunds
    body_paths:
      "$.customer.email": { matches: '[^@]+@example\.test' }
      "$.items[*].sku": SKU-1
      "$.items[?@.sku=='SKU-2'].qty": 3
      "$.tags": { contains: priority }
  respond: { json: { state: pending } }
```

- `form` matches a body sent as `application/x-www-form-urlencoded`, such as an OAuth token or introspection request, by its fields. A request with another `Content-Type`, or a form that doesn't parse, never matches. A route takes `body` or `form`, not both.
- Paths are compared segment by segment, with escapes decoded within a segment, so `shop%2Feu` stays one segment; `{name}` is one whole segment. A path holds no query, and a path under `/__proctor/` is refused.
- The first matching route in the file wins, and two routes with the same `match` are refused. A request no route matches gets 404 with `X-Proctor-Sim: unmatched`, and is logged and counted in `unmatched`.
- `respond` takes `status` (200 to 599, default 200), `headers`, at most one of `json`, `text`, `file`, `anthropic` and `openai` ([Faking an AI model](#faking-an-ai-model)), and `delay` (1ms to 10m). A `file` is relative to the route file's folder, without `..` or a symbolic link, at most 8 MiB, read once at start, and needs a `Content-Type`. An answer that always fails, such as a 500, is an ordinary route.
- Templates work in `json` values, `text` and header values: `{{path.<name>}}`, `{{query.<name>}}` (its first value), `{{seq}}` (the request's number in the log) and `{{body.<path>}}`, a field of the request's JSON body named by keys and list indexes joined by dots, such as `{{body.id}}` or `{{body.params.items.0}}`. A `json` value that is exactly `"{{seq}}"` becomes a number, and one that is exactly `"{{body.<path>}}"` becomes the field's JSON value, so a number stays a number, or `null` when the body has no such field. Inside other text, a field gives its text, a number's digits or an object's compact JSON, and nothing when it's missing; in a header, a control character becomes a space. Any other template is refused. A template only copies what the request holds: it runs no code and reads no file.
- `{{` always opens a template that the next `}}` closes, and braces around it are text, so `{"n":{{seq}}}` gives `{"n":5}`. A `}}` outside a template is text, so JSON in `text` needs no escaping. For a literal `{{`, write `{{"{{"}}`. A `file` answer isn't templated.
- `headers` at the top of the file are added to every answer: a route's, a fault's, a preflight's and the 404 for an unmatched request. A route's or a fault's own header of the same name replaces one. They take no template, no `Content-Type` and no `Access-Control-*` header.
- `cors` answers a browser that calls the faked service from another origin, such as a single-page application. `origins` lists origins in lower case, with `:*` for any port (`http://127.0.0.1:*`); `credentials: true` adds `Access-Control-Allow-Credentials: true`; `headers` lists the request headers a preflight may ask for, in any case (a page sending JSON asks for `content-type`); `expose` lists the answer headers the page may read. Every answer then has `Vary: Origin`, and an answer to a listed `Origin` has `Access-Control-Allow-Origin` with that origin, faults and unmatched requests included, so the page sees an injected status instead of a network error.
- With `cors`, the sim answers a preflight (`OPTIONS` with `Origin` and `Access-Control-Request-Method`) itself: 204, allowing the method and headers asked for, when the origin is listed, every header asked for is in `headers`, and a route has that method and path; otherwise 403 with `X-Proctor-Sim: cors` and the reason, which the sim's log line also gives. A preflight is logged with `route: "(cors)"`, isn't counted in `unmatched`, and takes no fault, not even one on `"*"`.

The sim logs every request before it answers. It writes `[redacted]` in place of `Authorization`, `Proxy-Authorization`, `Cookie`, `Set-Cookie`, `X-Auth-Token`, `X-Subject-Token`, `Private-Token`, `X-Api-Key` and what `redact` lists before it keeps anything, so a hidden value is never in the log or the report: `headers`, `json_paths` (keys joined by dots, in a JSON body), `query`, and `form`, field names whose values it replaces as `name=[redacted]` in any body that isn't JSON. To check that the application sent the right credential, match it in a route (`headers: { authorization: "Bearer sim-vendor" }`, or `form: { client_secret: sim-secret }`) and count that route's requests. Other bodies are kept as they are.

After every sample of `stub.received` or `wsstub.sessions`, Proctor looks in what the application sent, as the sim kept it, for every credential and secret it knows, as it does in [telemetry](telemetry.md): each request's `path`, `query`, `headers`, `body` and `body_text`, and each session's `path`, `query`, `headers` and its messages' `text` and `json`. A hit FAILs the step at once with reason `secret_sent_to_fake`, without sampling again, since the service the sim stands for would get it; a request or session is searched in the first scenario that reads it, and a session's later messages in the scenario that reads them, as for [telemetry](telemetry.md); the report names the path, such as `$.sessions[0].messages[0].json.token`, and whose value it holds, counting a message's `text` and its `json` as one place, and shows the value only as `[redacted]` (features `stub.secret_scan` and `wsstub.secret_scan`). A value the application is meant to send there, such as the credential of the user it acts for in a header the sim doesn't already hide, belongs under `redact`, which the sim applies before it keeps anything.

Every scenario shares the sim's log, so a scenario marks where it starts and reads after the mark. `stub.fail` opens a handle whose fault lasts until the end of the scenario, passed, failed or errored:

```yaml
steps:
  - id: login-down
    do: payments.fail
    as: payments_down
    with: { route: vendor_login, status: 503, json: { data: [] }, times: 2, for: 5m }
    expect: { equal: { $.active: true } }
    save: { mark: $.last_seq }
  - id: sync
    do: http.request
    identity: anonymous
    with: { method: POST, path: /api/sync }
    expect: { equal: { $.status: 502, $.body.error: upstream_unavailable } }
  - id: saw-fault
    do: payments.received
    with: { route: vendor_login, after: "${mark}" }
    expect:
      equal: { $.count: 2, $.unmatched: 0 }
      any: { $.requests: { fault: true, status: 503 } }
```

Without a fault, take the mark with a read: `do: payments.received`, `save: { mark: $.last_seq }`.

A fault is also how one scenario gets another answer from a route: `status: 200` with `json` (or `text`) replaces the route's answer until the scenario ends, as for an introspection that says a token is inactive, while every other scenario still gets the route's own answer; for different answers in turn, use `stub.respond` ([Answer sequences](#answer-sequences)). It is a `stub.fail` like any other: it acts, so a later `stub.received` on the driver checks it (EXE-07), and its requests are logged with `fault: true`. It carries the file's `headers` and `cors` headers, not the route's own.

```yaml
- id: token-revoked
  do: identity.fail
  as: revoked
  with: { route: introspect_active, status: 200, json: { active: false } }
  expect: { equal: { $.active: true } }
  save: { mark: $.last_seq }
```

- `stub.received` takes `route`, `method` (`CONNECT` too), `path` (the escaped path, without the query) and `after` (a number, or a saved `"${mark}"`), all optional. Its fact has `count`, `requests` (oldest first, each with `seq`, `at`, `route`, `method`, `host`, `path`, `tls`, `query`, `headers`, `body` or `body_text`, `body_truncated`, `body_invalid`, `body_bytes`, `status` and `fault`), `unmatched` (requests no route matched after `after`, whatever the other filters), `last_seq`, `overflow` and `overflow_reason`. `status` is 0 when no answer was sent: a `reset`, or a client that gave up during a delay.
- A request's `route` is `""` when no route matched it, `"(cors)"` for a preflight and `"(tunnel)"` for a `CONNECT` the sim opened a tunnel for. `tls` is true when the request reached the sim over TLS: through such a tunnel, or on a sim that serves HTTPS. Its `headers` and `query` map each name to the list of its values, in the order sent, with header names in lower case: claim `"$.requests[0].headers.user-agent": [shop/1.4]`, or one value with `"$.requests[0].headers.user-agent[0]"`.
- `overflow` is true when requests in scope were dropped from the log, when more than 100 are in scope, or when an in-scope body was cut at 64 KiB. Then every claim on `$.requests` or `$.count` but `any` and `present` fails, naming the reason; narrow the read with `after`, `route` or `path`.
- `stub.fail` takes `route` (an id, or `"*"` for every request, unmatched ones included), then exactly one of `status` (with optional `headers` and `json` or `text`) and `reset: true` (the connection is reset without an answer), with an optional `delay` before either; `delay` alone gives a slow but normal answer, which with the application's timeout is a timeout. `times` (1 to 10,000) limits how many requests it changes, and `for` (1s to 1h, default 10m) how long it lasts, so a fault a stopped run left behind ends by itself. Its fact is `id`, `route`, `active`, `expires_at` and `last_seq`. The driver deletes the fault when the scenario ends, and any fault still open when it stops.
- A route has at most one active fault or set of answers, and `"*"` overlaps every route: another on it is ERROR STUB-03, naming the active one and its expiry. A `route` that isn't in the sim's route file is ERROR STUB-02 at run time, never a count of 0.
- Validation refuses a wrong combination of `fail`'s or `respond`'s arguments (STUB-01), `stub.received` in setup (FIX-03), and `${fill(...)}` and `${secret...}` in any of them. `stub.fail` and `stub.respond` act on `routes/<id>` (`routes` for `"*"`) and need a later `stub.received` on the same driver as their state check (EXE-07); TIME-14 applies to `stub.received` (see [Streams](apis.md#streams)).
- A read on the sim counts as the state check of a request to the application only through a relation, declared when the application's code shows that the request calls that route: `{ act: { driver: http, target: /api/refunds }, shows: [{ driver: payments, target: routes/create_refund }] }`.

For HTTPS, `--tls-name payments.sim.test,127.0.0.1 --ca-out /tmp/sim/payments-ca.pem` makes a CA in memory, valid for 30 days, signs a certificate with those names, and writes only the CA certificate (mode 0644; a symbolic link there is refused). No key touches the disk: the CA's key lives in the sim's memory and goes when it stops. The CA can sign only the names the sim starts with, those of `--tls-name` and of the route file's `intercept` ([Fixed HTTPS hosts](#fixed-https-hosts)), through a critical name constraint, so a client that trusts it accepts it for no other host; even so, make only the test client trust it, never a system store or a browser profile you use. A restarted sim makes a new CA, so start it before the clients that read the file, and mount the file's folder into a container rather than the file, which the sim replaces. Make the application trust that file (for example with `SSL_CERT_FILE` or `NODE_EXTRA_CA_CERTS`), give it to the driver as `ca_bundle`, and reach the host name through a compose network alias or a hosts entry. `--cert FILE --key FILE` serves your own pair instead. TLS 1.2 is the minimum, the sim speaks HTTP/1.1 only, and client certificates aren't supported. The route file's sha256 is in `GET /__proctor/routes`, with each `file` answer's as `files` (feature `sim_http.files_sha256`), and in the sim's first log line.

To see which hosts a command or application tries to reach, start the sim with `--proxy` and point the program's proxy at it, such as `HTTPS_PROXY` and `http_proxy` set to `http://127.0.0.1:18194` through the cli binding's `values`. The sim forwards nothing to any real host:

- each `CONNECT host:port`, which an HTTPS request through a proxy starts with, is logged with `method: CONNECT`, `host: <host>:<port>`, `path: ""` and `route: ""`, counted in `unmatched`, and answered `403` with `X-Proctor-Sim: proxy`, so no tunnel opens and the client fails (curl exits 56); a `stub.fail` on `"*"` changes that answer, as for any unmatched request. A host the route file's `intercept` lists is answered instead ([Fixed HTTPS hosts](#fixed-https-hosts));
- a plain-HTTP proxy request, such as `GET http://updates.example.test/latest`, is matched against the routes by its host and path like any request, so a route can answer it, and logged with that `host`; with `--proxy` it never reaches `/__proctor/`, whatever its path.

Without `--proxy`, a `CONNECT` is logged the same way and answered `405` with `X-Proctor-Sim: not-a-proxy`. A read on the sim's stub driver, here named `proxy`, shows each host the program tried:

```yaml
- id: tried
  do: proxy.received
  with: { after: "${mark}" }
  expect:
    equal:
      $.count: 1
      $.requests[0].method: CONNECT
      $.requests[0].host: "updates.example.test:443"
```

A `network: none` cli command can't reach the sim either, since loopback is cut too ([CLI checks](programs.md#cli-checks)): use the proxy to see what a command tries, and `network: none` to show that it works without any of it.

`POST /__proctor/reset` clears the log, the faults and the answers, for scripts between runs; `seq` keeps counting. Not supported: state kept between requests (for answers in turn, use [answer sequences](#answer-sequences)), record mode, forwarding a request to its real host, OpenAPI-generated answers, XML bodies, HTTP/2, streaming answers other than an AI model's event stream, WebSockets ([WebSocket fakes](#websocket-fakes) has a sim of its own) and reloading the route file.

### Fixed HTTPS hosts

A client that calls a fixed `https://` URL, such as a vendor SDK or an update check, and honours `HTTPS_PROXY`, reaches the sim when the route file lists that host under `intercept`:

```yaml
# proctor/environments/sims/vendor.yaml
version: 1
intercept: [api.vendor.example.test, "stream.vendor.example.test:8443"]
routes:
  - id: latest_release
    match: { method: GET, path: /repos/acme/tool/releases/latest, host: api.vendor.example.test }
    respond: { json: { tag_name: v1.4.0 } }
```

```sh
proctor-sim-http --routes proctor/environments/sims/vendor.yaml --addr 127.0.0.1:18194 --proxy --ca-out /tmp/sim/vendor-ca.pem
HTTPS_PROXY=http://127.0.0.1:18194 curl --cacert /tmp/sim/vendor-ca.pem https://api.vendor.example.test/repos/acme/tool/releases/latest
```

- An entry is a host name in lower case, for port 443, or a host name and a port (`stream.vendor.example.test:8443`); at most 100. A wildcard (`*.vendor.example.test`), an IP address, a duplicate and an empty list are refused (exit 2), so the sim answers only the names the route file shows. A route file with `intercept` needs `--proxy` and `--ca-out` (exit 2 otherwise).
- A `CONNECT` to a listed host and port is answered `200`, logged with `route: "(tunnel)"` and status 200, not counted in `unmatched`, and never takes a fault, not even one on `"*"`. Inside the tunnel the sim serves TLS with a certificate for that one name, signed by its CA, and answers each request from the routes as if it came directly, faults included: `host` tells the hosts apart, the request is logged with `host` from its `Host` header and `tls: true`, and a path under `/__proctor/` is only ever matched against the routes. A request whose `Host` names a host other than the tunnel's gets `421` with `X-Proctor-Sim: misdirected`, and is counted in `unmatched`. Every other `CONNECT`, a listed host on another port included, is refused as above.
- A client that doesn't trust the CA fails its handshake (curl exits 60), and the sim logs the handshake's error, such as `tls: unknown certificate authority`, naming the `--ca-out` file. The client must trust only that file, such as `curl --cacert`, `SSL_CERT_FILE`, `REQUESTS_CA_BUNDLE` or `NODE_EXTRA_CA_CERTS`, in the test environment; a client that uses only the system's store can't be faked this way.
- A WebSocket handshake through the tunnel is matched like any `GET`, so a route can answer it with a refusal, such as `status: 401`, and the log line says the upgrade wasn't served; the sim never switches protocols, so a WebSocket client always fails its handshake there, and a `wss://` host can't be faked through the tunnel; [WebSocket fakes](#websocket-fakes) says how to fake one.
- The sim speaks HTTP/1.1 inside the tunnel, as everywhere.

```yaml
- id: update-check
  do: cli.run
  with: { command: check-for-update }
  expect: { equal: { $.exit_code: 0, $.stdout_json.latest: v1.4.0 } }
- id: asked
  do: vendor.received
  with: { route: latest_release, after: "${mark}" }
  expect:
    equal:
      $.count: 1
      $.requests[0].tls: true
      "$.requests[0].headers.user-agent": [tool/1.3.0]
```

### Answer sequences

`stub.respond` gives one scenario a list of answers for one route, served in order, one to each request the route matches, then the route's own answer again. Each answer takes what a route's `respond` takes but `file`: `status` (default 200), `headers`, at most one of `json`, `text`, `anthropic` and `openai`, and `delay`, with the same templates, so `{{body.id}}` copies the request's `id` and `{{seq}}` is the request's number in the log. Like a fault it opens a handle, lasts until the scenario ends (`for`, 1s to 1h, default 10m, bounds it), carries the file's `headers` and `cors` headers but not the route's own, and logs each request it answers with `fault: true`:

```yaml
- id: retry-then-answer
  do: llm.respond
  as: answers
  with:
    route: messages
    answers:
      - { status: 529, json: { type: error, error: { type: overloaded_error, message: Overloaded } } }
      - { anthropic: { tool_use: { name: route_ticket, input: { queue: billing } } } }
      - { anthropic: { text: "Ticket from {{body.metadata.user_id}} sent to billing." } }
  expect: { equal: { $.active: true, $.answers: 3 } }
  save: { mark: $.last_seq }
```

- `stub.respond` takes `route` (a route id; not `"*"`), `answers` (1 to 100) and `for`. Its fact is `id`, `route`, `active`, `answers` (how many it set), `expires_at` and `last_seq`, as for `stub.fail`. It acts on `routes/<id>`, so a later `stub.received` on the driver checks it (EXE-07).
- Validation refuses a reference in `route`, `status`, `delay` or `for`, more than one body in an answer, a body on a 204 or 304, an `anthropic` or `openai` answer with a status other than 200 or its own `Content-Type`, an unknown template and an unknown key (STUB-01, EXE-01). The sim checks the rest when the step runs, such as a `{{path.<name>}}` the route's path lacks or a `tool_use` stop without a tool block, and the step is ERROR STUB-01 naming the answer.

### Faking an AI model

A route answers as an AI model's API with `respond.anthropic` (the Anthropic Messages API, `POST /v1/messages`) or `respond.openai` (the OpenAI Chat Completions API, `POST /v1/chat/completions`), so an application's SDK, pointed at the sim with its base URL setting such as `ANTHROPIC_BASE_URL`, reads a real reply with no model behind it. A request whose JSON body has `stream: true` gets the API's server-sent event stream (`text/event-stream`), any other a JSON reply. `match.anthropic` and `match.openai` tell requests apart by what the application sent:

```yaml
# proctor/environments/sims/llm.yaml
version: 1
routes:
  - id: triage
    match:
      method: POST
      path: /v1/messages
      anthropic: { tools_exactly: [route_ticket, search_articles], prompt_matches: '(?s).*refund.*' }
    respond:
      anthropic:
        content:
          - text: Routing the ticket.
          - tool_use: { name: route_ticket, input: { queue: billing } }
        usage: { input_tokens: 42, output_tokens: 17 }
  - id: chat
    match: { method: POST, path: /v1/chat/completions, openai: { tools_include: [get_weather] } }
    respond: { openai: { tool_calls: [{ name: get_weather, arguments: { city: Paris } }] } }
```

- `anthropic` takes `text`, `tool_use: { name, input }` or both (text first), or `content`, a list of `{ text: ... }` and `{ tool_use: { name, input } }` blocks in order; `stop_reason` (`end_turn`, `max_tokens`, `stop_sequence` with `stop_sequence`, `tool_use`, `pause_turn`, `refusal` or `model_context_window_exceeded`; default `tool_use` when there is a tool block, else `end_turn`); `model` (default: the request's `model`); and `usage: { input_tokens, output_tokens }` (default 0). The reply has `id` `msg_sim_<seq>` and each tool block `toolu_sim_<seq>_<index>`. Streamed, it is `message_start`, then for each block `content_block_start`, its deltas (`text_delta` word by word, or `input_json_delta` holding the input's JSON in pieces) and `content_block_stop`, a `ping` after the first block's start, then `message_delta` with the stop reason and `output_tokens`, and `message_stop`, as in Anthropic's [streaming](https://platform.claude.com/docs/en/build-with-claude/streaming) reference.
- `openai` takes `text`, `tool_calls` (a list of `{ name, arguments }`) or both; `finish_reason` (`stop`, `length`, `tool_calls` or `content_filter`; default `tool_calls` when there are calls, else `stop`); `model`; and `usage: { prompt_tokens, completion_tokens }`. `arguments` is a mapping, sent as the JSON text the API sends. Streamed, it is `chat.completion.chunk` events: the role, the text word by word, each call's `id`, `type` and `name` then its arguments in pieces, a last chunk with `finish_reason`, a usage chunk with no choices when the request asks for it with `stream_options.include_usage`, and `data: [DONE]`.
- A tool's name holds only letters, digits, `_` and `-`, and its `input` or `arguments` is a mapping (default `{}`). Templates work in texts, inputs and `model`, as in `json`. An unknown key, a second body, a status other than 200 and a `Content-Type` header are refused (exit 2); answer an API error, such as a 529 `overloaded_error`, with `status` and `json`.
- `match.anthropic` and `match.openai` (one per route) take `tools_exactly` (the request offers exactly these tools, in any order; `[]` for none), `tools_include` (it offers at least these), `prompt_matches` (an RE2 pattern the text of the last `user` message must match as a whole, its text blocks joined by line breaks; write `(?s).*word.*` to find a word), `first_prompt_matches` (the same for the first `user` message, the prompt that started the conversation, which an agent's later requests still carry), `system_matches` (the same for the system prompt: Anthropic's `system`, or OpenAI's `system` and `developer` messages) and `turn` (`first` for a request whose `messages` hold no `assistant` message yet, `followup` for one that holds one or more, such as the request that returns a tool's result). A tool's name is its `name`, or for OpenAI `function.name`. A request that isn't a JSON object with `messages` never matches (feature `sim_http.ai_turns` for `first_prompt_matches` and `turn`).
- An agent's follow-up request ends with a `user` message that holds only `tool_result` blocks, whose text is empty, so `prompt_matches` can't tie it to its conversation. Match it by the prompt that started the conversation instead, and tell the turns apart with `turn`:

  ```yaml
  - id: digest-first
    match: { method: POST, path: /v1/messages, anthropic: { turn: first, first_prompt_matches: '(?s).*digest.*' } }
    respond: { anthropic: { tool_use: { name: fetch_feed, input: { feed: news } } } }
  - id: digest-followup
    match: { method: POST, path: /v1/messages, anthropic: { turn: followup, first_prompt_matches: '(?s).*digest.*' } }
    respond: { anthropic: { text: Digest written. } }
  ```

- One scenario gets other replies in turn with [answer sequences](#answer-sequences), such as a tool call, then an overloaded error, then the final text. Claim what the application sent, such as the tool results it returned, on `stub.received`.

### Operations and limits

- `stub.received`, `stub.fail` and `stub.respond` (both with `as`; see [HTTP fakes](#http-fakes) and [Answer sequences](#answer-sequences)) read `GET <endpoint>/__proctor/received` and post to `/__proctor/faults`. An answer that shows the endpoint isn't the sim, or can't reach it as written, isn't retried, so readiness fails at once naming the cause: a 404, an endpoint that doesn't speak HTTP, an `https://` endpoint on a plain-HTTP server or an `http://` one on an HTTPS server, and a certificate `ca_bundle` doesn't trust; an endpoint that answers as `proctor-sim-ws` or `proctor-sim-oidc` is named, with the `wsstub` or `oidcstub` driver that reads it. Binding `endpoint`, `ca_bundle`, and `sim_file`, which Proctor sets; policy `routes` ([The file a sim serves](#the-file-a-sim-serves)).
- `proctor-sim-http --routes FILE [--addr 127.0.0.1:18194] [--cert FILE --key FILE | --tls-name NAMES] [--ca-out FILE] [--proxy]` serves the route file and `/__proctor/routes` (which also lists the `intercept` hosts), `received`, `faults` and `reset`, logs one line per request without headers or bodies, exits 2 on any problem with the route file or flags, and stops within 5 s on SIGINT or SIGTERM, open tunnels included. `--tls-name` and a route file with `intercept` need `--ca-out`, which needs one of them.

- `proctor-sim-http` keeps the newest 10,000 requests and 128 MiB of them (bodies, headers and queries), the first 64 KiB of each body (it reads up to 16 MiB and counts the rest in `body_bytes`), and answers at most 100 requests (12 MiB) per read. A route's, a fault's and an answer's `delay` are at most 10m, a fault's or answers' `for` at most 1h, a fault's `times` at most 10,000 and `stub.respond`'s `answers` at most 100; a route's `body_paths` lists at most 32 paths; a `file` answer is at most 8 MiB.

### The file a sim serves

A stub, wsstub, oidcstub, mailstub or grpcstub driver's policy names the file its sim must serve, so a run can't pass against a sim that answers from another file:

```yaml
drivers:
  payments: { official: stub, policy: { routes: environments/sims/payments.yaml } }
  stream: { official: wsstub, policy: { routes: environments/sims/stream.yaml } }
  ledger: { official: grpcstub, policy: { routes: environments/sims/ledger.yaml } }
  idp: { official: oidcstub, policy: { config: environments/sims/identity.yaml } }
  mail: { official: mailstub, policy: { config: environments/sims/mail.yaml } }
```

- `routes` names a stub's, a wsstub's or a grpcstub's route file and `config` an oidcstub's or a mailstub's configuration, as a clean path relative to `proctor/`, written out rather than through `${...}`. Validation reads and hashes the file, and for a stub each `file` its routes answer with, beside it, and refuses a path that isn't clean, leaves `proctor/` or isn't there (exit 3, SIM-01). Features `stub.routes_file`, `wsstub.routes_file`, `grpcstub.routes_file`, `oidcstub.config_file` and `mailstub.config_file`.
- `routes` also names a grpcstub's route file, and validation hashes each `.proto` file its `protos` lists, beside it, the same way: the driver compares them with the `files` its sim reports, so a sim that compiled an edited `.proto` file fails `proof sim_file` like one serving another route file (feature `grpcstub.routes_file`).
- Proctor gives the driver the file's SHA-256 in the binding as `sim_file`, and refuses a binding that sets it (exit 3, SIM-01). Before the first scenario, the driver compares it with the one the sim reports in `GET /__proctor/routes`, and a stub driver also compares each answer file's with `files`. `proof sim_file: proven` names the file; a sim started with another file, an edited copy, or the same route file beside other answer files fails it, which stops the run (`trust_violation`, exit 4, SIM-01). An authoritative run reads the file from the tested commit, so its sim must serve the committed bytes.
- In a local run, without the key, `proof sim_file` is `unproven`: nothing ties the sim to a reviewed file, and the file may even sit outside the protected folder, where `proctor diff` doesn't see it. Name the file whenever the sim serves it as committed; leave the key out only when the environment writes the file as it starts, such as one holding each instance's ports, and keep its template under `proctor/environments/`.
- An authoritative run, and its rehearsal, refuses a stub, wsstub or grpcstub driver without `routes` and an oidcstub or mailstub driver without `config` before any driver starts (`integrity_violation`, exit 4, SIM-01), naming the key to add, and `environments/sims/<driver name>.yaml` as its value only when that file exists: a result for a commit can't rest on a fake that may answer from a file no one reviewed. An authoritative run has one instance, so a file that would hold an instance's ports can be committed with that instance's values. `proctor validate` doesn't know the mode and accepts the driver; rehearse the run ([Rehearsing a run](../../guides/ci-github.md#rehearsing-a-run)) to see the refusal before a pull request does. Feature `sim01.authoritative_file_required`.
- `proctor diff` reads a file these keys name as that sim's file, and lists a key removed as `sim_file_unbound` ([Simulator route files](../diff.md#simulator-route-files)).

### Fakes standing in for the application

A sim stands in for a service the application calls, never for the application. Before the first scenario, the `browser`, `grpc`, `http`, `lambda`, `mcp` and `ws` drivers each send one `GET /__proctor/routes` to their `base_url`'s origin (`ws://` read as `http://` and `wss://` as `https://`), a grpc driver's `target`, over HTTP/1.1 and, when that fails, over HTTP/2, since a gRPC server answers only HTTP/2, or each lambda function's `endpoint` (feature `lambda.not_a_sim`):

- An answer as `proctor-sim-http`, `proctor-sim-ws`, `proctor-sim-oidc`, `proctor-sim-mail` (its control API), `proctor-sim-grpc`, `proctor-sim-otel` or `proctor-sim-ses` fails `proof not_a_sim` and stops the run (`trust_violation`, exit 4, SIM-02), so a binding or script that points the application's driver at a fake, such as a sim started on the application's port, can't pass. Any other answer, a 404 included, proves it; a request that fails leaves it `unproven`.
- A sim adds `forwarded: true` to its answer when the request carried `Forwarded`, `X-Forwarded-For`, `X-Forwarded-Host`, `X-Forwarded-Proto` or `Via`, as when an application passes paths it doesn't serve on to a faked service; the proof is then `unproven`, since the target may only be forwarding (features `sim_http.forwarded`, `sim_ws.forwarded`, `sim_oidc.forwarded` and `sim_mail.forwarded`, `sim_grpc` for `proctor-sim-grpc`, `sim_otel.routes` for `proctor-sim-otel` and `sim_ses.routes` for `proctor-sim-ses`).
- A program that is itself a sim, as in Proctor's own checks and the [environment example](../../../examples/environment/README.md), says so with `sim_target: true` in its driver's policy, and the proof is then `unproven` (features `browser.sim_target`, `grpc.sim_target`, `http.sim_target`, `lambda.sim_target`, `mcp.sim_target` and `ws.sim_target`). An authoritative run checks the application itself, so it refuses the key (exit 4, SIM-02), and `proctor diff` lists it gained as `sim_target_allowed`.
- The check finds Proctor's own sims only; a fake written by hand doesn't answer as one. `proctor diff` also lists a sim route, added or changed, that could answer what a step sends to the application, as `sim_route_answers_app` ([Simulator route files](../diff.md#simulator-route-files)).

## WebSocket fakes

`proctor-sim-ws` stands in for a WebSocket service your application connects to as a client, such as a streaming speech, chat or market-data API, and the `wsstub` driver reads the sessions it recorded and changes how it answers for one scenario. Run one sim per faked service, each with its own `--addr`, route file and driver, such as `stream: { official: wsstub }` in `proctor.yaml` and `stream: { endpoint: "http://127.0.0.1:18195" }` in the binding, while the application connects to `ws://127.0.0.1:18195`. Keep the route file under `proctor/environments/`, as for [HTTP fakes](#http-fakes). It is strict YAML in the same way, and the sim exits 2 naming the line and the key, such as `line 9: routes[0].on_message[1].match: match takes exactly one of json, text, binary_frames and binary_bytes`.

```yaml
# proctor/environments/sims/stream.yaml
version: 1
redact: { headers: [x-vendor-key], json_paths: [auth.token] }
routes:
  - id: stream
    match: { path: /v3/stream, query: { encoding: pcm_s16le } }
    subprotocols: [stream.v1]
    on_open: [{ json: { type: begin } }]
    on_message:
      - match: { binary_frames: 10 }
        reply: [{ json: { type: partial, text: hello } }]
      - match: { json: { type: ping } }
        reply: [{ json: { type: pong, id: "{{message.id}}" }, delay: 50ms }]
      - match: { json: { type: terminate } }
        reply: [{ json: { type: final, text: hello world } }]
        close: { code: 1000, reason: done }
  - id: rooms
    match: { path: "/rooms/{room}" }
    close: { code: 1013, reason: try again later }
```

- A route's `id` matches `^[a-z][a-z0-9_]{0,62}$`. Its `match` takes `path`, required, where `{name}` is one whole segment, and optional `query` and `headers` (`host` among them, the handshake's `Host`), each value exact text or `{ matches: <RE2> }`, matched as in HTTP fakes. The first matching route wins, and two routes with the same `match` are refused. A handshake no route matches gets 404 with `X-Proctor-Sim: unmatched`, and a request on a route that isn't a WebSocket handshake gets 426 with `X-Proctor-Sim: not-websocket`, unless the route refuses it as below.
- `refuse: { status, headers, json | text }` (status 400 to 599) answers the handshake with that status and opens no connection, so it takes none of the other keys. Otherwise the sim accepts the handshake, with the first subprotocol the client offers that `subprotocols` lists, or none (the client then decides whether to go on), sends the `on_open` frames, and closes with the route's `close` if it has one. Then it answers each message from the client with the first `on_message` rule that matches it: the rule's `reply` frames, then its `close`, if it has one.
- A frame is exactly one of `json`, sent as a text frame of compact JSON with its keys sorted, `text` and `binary`, written in standard base64, with an optional `delay` before it (1ms to 10m). Frames go out in order, and a delay holds every later frame and reply of the session; messages that arrive meanwhile are recorded at once and answered after it. A close from the client, or a dropped connection, ends the delay: the sim sends nothing more, and still matches the messages that came before it, without replying (feature `sim_ws.close_during_delay`).
- A rule's `match` is exactly one of `json`, a JSON subset of a text message that is JSON (every key it lists must match, and lists and other values must be equal, as a route's `body` in HTTP fakes), `text`, the exact text or `{ matches: <RE2> }` over the whole message, `binary_frames: N` and `binary_bytes: N`. A binary rule matches the binary frame with which the session's binary frames, or their bytes, reach N or more, and only once. A rule needs `reply`, `close` or both.
- In a `json` frame of a reply to a `match.json` rule, a value that is exactly `{{message.<path>}}` becomes that field of the matched message, named by keys and list indexes joined by dots, as a JSON value, or `null` when it's missing; `{{message}}` is the whole message. So a reply can carry a request's `id`, as JSON-RPC and GraphQL over WebSocket need. Any other `{{...}}` value, and a template anywhere else, is refused.
- `close` takes `code` (1000 to 1014 but not 1004, 1005 or 1006, or 3000 to 4999), `reason` (at most 123 bytes) and `delay`.

### Sessions

The sim records each handshake as a session before it answers, and adds to it as messages arrive. It writes `[redacted]` in place of the values of the headers HTTP fakes hide (`Authorization`, `Cookie` and the rest) and of what `redact` lists: `headers`, `query`, and `json_paths`, keys joined by dots, in a JSON message from the client, whose `text` is then `[redacted]` too. To check that the application sent the right credential, match it in a route (`headers: { authorization: "Bearer sim-key" }`) and read that route's sessions. A binary frame's content isn't kept. A known credential or secret in what the client sent fails the `wsstub.sessions` step that reads it, as in [HTTP fakes](#http-fakes).

A session has `seq`, `at`, `route` (`""` when no route matched), `path`, `tls`, `query` and `headers` (each name mapped to the list of its values, header names in lower case), `status` (101 when it opened, or the refusal's, 404 or 426), `upgraded`, `subprotocol`, `script` (the id of the script that answered, `""` for the route's own answer), `open`, `messages`, `messages_truncated`, `text_frames`, `binary_frames`, `binary_bytes`, `min_binary_bytes` and `max_binary_bytes`, `matched` (the index of each rule that fired, in order), and `closed_by`, `close_code` and `close_reason`. `messages` lists what the client sent, oldest first: `type` (`text` or `binary`), `bytes`, and for a text message `text` and, when it is JSON, `json`, with `truncated: true` on one cut at 64 KiB. `closed_by` is `client` or `server` for the side whose close frame came first, with its code and reason, `dropped` when the connection ended without one, and `""` while the session is open or when it never opened.

### Scripts and reads

Every scenario shares the sim's log, so a scenario marks where it starts and reads after the mark. `wsstub.script` opens a handle that changes how the sim answers a route until the end of the scenario, passed, failed or errored:

```yaml
steps:
  - id: script
    do: stream.script
    as: transcript
    with:
      route: stream
      on_open: [{ json: { type: begin, id: "sim-${run.id}" } }]
      on_message:
        - match: { json: { type: terminate } }
          reply: [{ json: { type: final, text: "Dictated ${run.id}." } }]
          close: { code: 1000 }
    expect: { equal: { $.active: true } }
    save: { mark: $.last_seq }
  - id: dictate
    do: cli.run
    with: { command: dictate }
    expect: { equal: { $.exit_code: 0, $.stdout_text: "Dictated ${run.id}.\n" } }
  - id: session
    do: stream.sessions
    with: { route: stream, after: "${mark}" }
    eventually: { within: 5s, every: 200ms }
    expect:
      equal:
        $.count: 1
        "$.sessions[0].query.encoding": [pcm_s16le]
        "$.sessions[0].closed_by": server
        "$.sessions[0].close_code": 1000
      any: { "$.sessions[0].messages": { json.type: terminate } }
      at_least: { "$.sessions[0].min_binary_bytes": 1600 }
```

Without a script, take the mark with a read: `do: stream.sessions`, `save: { mark: $.last_seq }`.

- `wsstub.script` takes `route`, the keys a route answers with (`refuse`, or `subprotocols`, `on_open`, `on_message` and `close`), which replace the route's own for each handshake on it from then on, and `for` (1s to 1h, default 10m), how long the script lasts, so one a stopped run left behind ends by itself. A session already open keeps the answer it started with. Its fact is `id`, `route`, `active`, `expires_at` and `last_seq`. The driver deletes the script when the scenario ends, and any script still open when it stops.
- References such as `${run.id}` and saved values may stand in frame values, a refusal's body and header values, `match.json`, `match.text` and a close's `reason`, and not in `route`, a duration, a code, a count or a pattern.
- A route has at most one active script, so another is ERROR WSSTUB-03, naming the active one and its expiry, and a `route` that isn't in the sim's route file is ERROR WSSTUB-02 at run time, on `wsstub.script` and `wsstub.sessions`. Validation refuses wrong arguments (WSSTUB-01), `wsstub.sessions` in setup (FIX-03), and `${fill(...)}` and `${secret...}`.
- `wsstub.sessions` takes `route` and `after` (a number, or a saved `"${mark}"`), both optional. Its fact has `count`, `sessions` (oldest first), `unmatched` (handshakes no route matched after `after`, whatever `route` says), `last_seq`, `overflow` and `overflow_reason`. `overflow` is true when sessions in scope were dropped from the log, when more than 100 are in scope, or when a session in scope has `messages_truncated` or a cut text message; then every claim on `$.sessions` or `$.count` but `any` and `present` fails, naming the reason. TIME-14 applies (see [Streams](apis.md#streams)).
- `wsstub.script` acts on `routes/<id>` and needs a later `wsstub.sessions` on the same driver as its state check (EXE-07). `wsstub.sessions` reads `routes/<id>`, or `routes` without `route`, and counts as the state check of a step on the application only through a relation: `{ act: { driver: cli, target: dictate }, shows: [{ driver: stream, target: routes/stream }] }`.

### The WebSocket sim

- `proctor-sim-ws --routes FILE [--addr 127.0.0.1:18195] [--cert FILE --key FILE | --tls-name NAMES --ca-out FILE]` serves the routes and, on the same address, `GET /__proctor/routes`, `GET /__proctor/sessions` (`route`, `after`), `POST /__proctor/scripts`, `DELETE /__proctor/scripts/<id>` and `POST /__proctor/reset`, which clears the sessions and the scripts for scripts between runs (`seq` keeps counting); a route path under `/__proctor/` is refused. It logs one line per handshake and per session end, without headers or messages, exits 2 on any problem with the route file or flags, and on SIGINT or SIGTERM closes each open session with 1001 and stops within 5 s.
- `--tls-name` and `--ca-out`, or `--cert` and `--key`, serve TLS as for `proctor-sim-http` ([HTTP fakes](#http-fakes)): clients connect with `wss://`, and the driver's endpoint is `https://` with the CA as `ca_bundle`, as is a [ws](apis.md#ws) driver's `base_url` that connects to the sim itself. A client that calls a fixed `wss://` host reaches the sim through a hosts entry or a network alias for that name, with a certificate `--tls-name` makes for it; `proctor-sim-http --proxy` doesn't pass a WebSocket handshake on ([Fixed HTTPS hosts](#fixed-https-hosts)).
- The wsstub driver's binding is `endpoint`, the sim's address as `http://` or `https://`, `ca_bundle`, and `sim_file`, which Proctor sets; its policy is `routes` ([The file a sim serves](#the-file-a-sim-serves)). It is ready when `GET /__proctor/routes` answers as `proctor-sim-ws`; an endpoint that answers as another sim, such as `proctor-sim-http`, or with 404, or can't be reached as written, isn't retried.
- The sim accepts any `Origin`, compresses nothing and answers pings. It keeps the newest 1,000 sessions and 64 MiB of them, at most 1,000 messages and 1 MiB of text a session, the first 64 KiB of each text message, and answers at most 100 sessions (12 MiB) per read. A message over 16 MiB closes its session with 1009. While a delay holds a session's replies, the sim reads on until 10,000 messages or 16 MiB of text wait to be answered, then stops reading until they are. A route file holds at most 100 routes, a route or script at most 100 rules and 100 frames in each list, and a frame at most 1 MiB. Not supported: a frame repeated on a timer, such as a heartbeat, more than one rule answering one message, pings, forwarding to a real host, and reloading the route file.

## OpenID Connect fakes

`proctor-sim-oidc` stands in for the OpenID Connect provider an application logs its users in through, and the `oidcstub` driver says who logs in for one scenario and reads the requests the sim got. Run one sim per provider, each with its own `--addr` and configuration file, such as `idp: { official: oidcstub }` in `proctor.yaml` and `idp: { endpoint: "http://127.0.0.1:18196" }` in the binding, while the application's issuer is `http://127.0.0.1:18196` (or `--issuer`, below). Keep the configuration under `proctor/environments/`, as for [HTTP fakes](#http-fakes). It is strict YAML in the same way, and the sim exits 2 naming the line.

```yaml
# proctor/environments/sims/identity.yaml
version: 1
redact: { headers: [x-tenant-key] }
clients:
  - id: shop-web
    redirect_uris: ["http://127.0.0.1:8080/auth/callback", "http://shop:8080/auth/callback"]
    post_logout_redirect_uris: ["http://127.0.0.1:8080/"]
    scopes: [openid, profile, email, offline_access]
  - id: orders-worker
    secret_env: ORDERS_WORKER_SECRET
    grants: [client_credentials]
    audience: [orders-api]
users:
  - id: alice
    sub: "248289761001"
    claims: { email: alice@example.test, email_verified: true, name: Alice Example }
  - id: bob
    claims: { email: bob@example.test, groups: [admins] }
lifetimes: { code: 1m, access_token: 15m, id_token: 15m, refresh_token: 24h }
```

- A client's `id` matches `^[A-Za-z0-9][A-Za-z0-9._~-]{0,127}$`. A client with `secret_env` is confidential: the sim reads its secret from that environment variable when it starts, and exits 2 when it isn't set, so the secret is never in the repository; give the application the same value. A client without it is public, as a single-page or mobile application is, and sends `client_id` alone.
- `grants` lists `authorization_code`, `refresh_token` and `client_credentials`; it defaults to the first two. `refresh_token` needs `authorization_code`, and `client_credentials` needs `secret_env`. A refresh token is issued with every code exchange of a client that has `refresh_token`.
- `redirect_uris` (at least one for `authorization_code`) and `post_logout_redirect_uris` are absolute `http` or `https` URLs without a fragment, at most 20 each, compared exactly, except that an `http` one on `127.0.0.1`, `[::1]` or `localhost` matches any port, as RFC 8252 says for loopback addresses, so each instance's application can listen on its own port.
- `pkce` is `required` (the default) or `optional`, which only a confidential client may take. `scopes`, when given, lists the only scopes the client may ask for; without it any scope is allowed. `audience` is the access token's `aud`, the client id when absent.
- A user's `id` matches `^[a-z][a-z0-9_]{0,62}$`; `sub` defaults to it. `claims` go into the user's `id_token` and userinfo answer as JSON values; they can't set `sub` or a claim the sim sets for each token (`iss`, `aud`, `exp`, `iat`, `nbf`, `jti`, `nonce`, `auth_time`, `azp`, `at_hash`, `c_hash`, `sid`). The first user logs in when no scenario says otherwise.
- `lifetimes` take a duration each: `code` 1s to 10m (default 1m), `access_token` and `id_token` 1s to 24h (default 15m), `refresh_token` 1s to 720h (default 24h).
- `redact` adds `headers`, `query` and `form` names to the ones the sim always hides (below).

### Endpoints

The sim serves these under the issuer's path, so an issuer such as `http://idp:18196/realms/shop` has its token endpoint at `/realms/shop/token`:

| Endpoint | Path | What it does |
|---|---|---|
| `discovery` | `/.well-known/openid-configuration`, and `/.well-known/oauth-authorization-server` before the issuer's path (RFC 8414) | The provider's metadata: every endpoint below, `code` as the only response type, `S256` as the only PKCE method, `RS256`, the auth methods `client_secret_basic`, `client_secret_post` and `none`, and `authorization_response_iss_parameter_supported` |
| `jwks` | `/jwks` | The public half of the signing key |
| `authorize` | `/authorize`, GET or a POSTed form | Logs a user in at once, with no page, and redirects to the `redirect_uri` with `code`, the request's `state` and `iss` (RFC 9207) |
| `token` | `/token` | `authorization_code` with PKCE, `refresh_token` and `client_credentials` |
| `userinfo` | `/userinfo`, GET or POST | The user's claims for a bearer access token, in `Authorization` or a POSTed form's `access_token` |
| `introspect` | `/introspect` | RFC 7662, for a confidential client: `active`, `client_id`, `sub`, `scope`, `aud`, `iss`, `iat`, `exp` and `token_type` |
| `revoke` | `/revoke` | RFC 7009: a refresh token revokes every token of its login, an access token itself |
| `end_session` | `/end_session`, GET or POST | RP-initiated logout: `id_token_hint` revokes the tokens of the login it names, and `post_logout_redirect_uri` redirects with `state` |

- The sim makes a 2048-bit RSA key when it starts and signs every `id_token` and access token with it (`RS256`, its `kid` in the header); the key lives only in memory, and a restarted sim has a new one, as a provider that rotates its key would.
- An `id_token` holds `iss`, `sub`, `aud` and `azp` (the client id), `iat`, `exp`, `auth_time`, `sid` (the login), `at_hash`, the authorization request's `nonce`, and the user's claims. It is issued when the scope holds `openid`. A refresh gives a new one without `nonce`.
- An access token is a JWT with header `typ: at+jwt`: `iss`, `sub`, `aud`, `client_id`, `scope`, `iat`, `exp`, `jti` and, for a user, `auth_time`. A `client_credentials` token has the client id as `sub`, and no `id_token` or refresh token comes with it.
- A refresh token is opaque and used once: each refresh returns a new one, and the old one used again is `invalid_grant` and revokes every token of its login, as refresh token reuse detection does. A code used twice is `invalid_grant` and revokes the tokens issued for it (RFC 6749 4.1.2). userinfo then answers 401.
- `token`, `userinfo`, `introspect`, `revoke`, `discovery` and `jwks` answer a browser on the origin of any client's redirect URI (a loopback one on any port) with CORS headers, and its preflight with 204, allowing `accept`, `authorization` and `content-type`; another origin's preflight gets 403 with `X-Proctor-Sim: cors`.

The sim refuses what a provider must refuse, with the error the specifications name:

| Request | Answer |
|---|---|
| authorize without `client_id`, for a client not in the configuration, without `redirect_uri` or with one the client didn't register | 400 with `error`, `error_description` and `X-Proctor-Sim: refused`, and no redirect |
| authorize without `response_type`, with one other than `code`, without `code_challenge` for a client that requires PKCE, with `code_challenge_method` other than `S256`, `response_mode` other than `query`, `prompt` with `none` and another value, a scope the client may not ask for, `request` or `request_uri` | A redirect with `error` (`invalid_request`, `unsupported_response_type`, `invalid_scope`, `request_not_supported`, `request_uri_not_supported`), `error_description`, `state` and `iss` |
| token, introspect or revoke with the parameters in the query, a body that isn't a form, or a parameter given twice | 400 `invalid_request` |
| an unknown client, a confidential client without its secret or with a wrong one, a public client that sends a secret, a client assertion, or a public client on introspect | 401 `invalid_client`, with `WWW-Authenticate: Basic` when the client used Basic |
| a code the sim didn't issue, issued to another client, used before or expired, a `redirect_uri` that differs from the authorization request's, a `code_verifier` that is missing, doesn't match the `code_challenge` or comes without one | 400 `invalid_grant`, its `error_description` saying which |
| a grant type the sim doesn't have, or one the client may not use | 400 `unsupported_grant_type` or `unauthorized_client` |
| userinfo without a token, with an unknown, expired or revoked one, or a token in the query | 401 with `WWW-Authenticate: Bearer` and `error="invalid_token"`, or 400 `invalid_request`; a token without `openid` or for no user is 403 `insufficient_scope` |
| end_session with an `id_token_hint` the sim didn't sign, or a `post_logout_redirect_uri` the client didn't register | 400 `invalid_request`, and no redirect |

### Logins and reads

Every scenario shares the sim, so a scenario that needs another user or outcome says so with `oidcstub.login`, which opens a handle that lasts until the end of the scenario, passed, failed or errored:

```yaml
steps:
  - id: as-bob
    do: idp.login
    as: bob_login
    with:
      client: shop-web
      user: bob
      claims: { sub: "bob-${run.id}", groups: [admins] }
      lifetimes: { access_token: 2s }
    expect: { equal: { $.active: true } }
    save: { mark: $.last_seq }
  - id: sign-in
    do: web.open
    identity: anonymous
    as: page
    with: { path: /login }
    expect: { equal: { $.status: 200, $.title: "Orders of bob-${run.id}" } }
  - id: provider-saw
    do: idp.received
    with: { client: shop-web, endpoint: authorize, after: "${mark}" }
    expect:
      equal:
        $.count: 1
        "$.requests[0].user": bob
        "$.requests[0].query.code_challenge_method": [S256]
```

A user who denies consent, or a provider that fails, is a login too:

```yaml
- id: declines
  do: idp.login
  as: declined
  with: { client: shop-web, error: { code: access_denied, description: the user declined } }
  expect: { equal: { $.active: true } }
- id: provider-down
  do: idp.login
  as: outage
  with: { client: shop-web, token_error: { code: temporarily_unavailable } }
  expect: { equal: { $.active: true } }
```

- `oidcstub.login` takes `client`, required, and either `user` (a user id from the configuration; the first user when absent), with optional `claims`, `access_token_claims`, `lifetimes` and `token_error`, or `error` alone. `times` (1 to 10,000) limits how many authorization requests it answers, after which the client logs the first user in again, and `for` (1s to 1h, default 10m) how long it lasts, so one a stopped run left behind ends by itself. Its fact is `id`, `client`, `active`, `expires_at` and `last_seq`. The driver deletes the login when the scenario ends, and any login still open when it stops.
- `claims` are added to the user's in the `id_token` and userinfo; `sub` there replaces the user's in every token and in userinfo, so each run can log in a user of its own. A claim the sim sets, such as `nonce`, `aud`, `iss` or `exp`, replaces the sim's value in the `id_token` only, to check that the application refuses a token whose nonce or audience is wrong. `access_token_claims` are added to the access token, and may replace its claims the same way.
- `lifetimes` take `code`, `access_token`, `id_token` and `refresh_token` in the ranges of the configuration. Each login keeps them, and its claims, through every refresh.
- `error` redirects the authorization request back with `code` (`access_denied`, `login_required`, `consent_required`, `interaction_required`, `account_selection_required`, `invalid_request`, `invalid_scope`, `unauthorized_client`, `unsupported_response_type`, `server_error` or `temporarily_unavailable`), its `description` and the `state`. `token_error` lets the authorization succeed and answers the code exchange with `code` (`invalid_grant`, `invalid_request`, `invalid_client`, `unauthorized_client`, `unsupported_grant_type`, `invalid_scope`, `server_error` or `temporarily_unavailable`), its `description` and `status` (400 to 599; 401 for `invalid_client`, 500 for `server_error`, 503 for `temporarily_unavailable` and 400 for the rest when absent).
- References such as `${run.id}` and saved values may stand in claim values and descriptions, not in `client`, `user`, a code, a status, a duration or a count. A client has at most one active login, so another is ERROR OIDCSTUB-03, naming the active one and its expiry, and a `client` or `user` that isn't in the configuration is ERROR OIDCSTUB-02. Validation refuses wrong arguments (OIDCSTUB-01), `oidcstub.received` in setup (FIX-03), and `${fill(...)}` and `${secret...}`.
- `oidcstub.received` takes `endpoint` (one of the endpoint names above), `client` and `after` (a number, or a saved `"${mark}"`), all optional. Its fact has `count`, `requests` (oldest first), `unmatched` (requests to a path that isn't an endpoint, after `after`), `last_seq`, `overflow` and `overflow_reason`, as `stub.received` has. A request has `seq`, `at`, `endpoint` (`""` when unmatched), `method`, `host`, `path`, `tls`, `query`, `headers` and `form` (each name mapped to the list of its values, header names in lower case), `body_text` for a body that isn't a form, `body_bytes`, `body_truncated`, `client` (the client it named or authenticated as), `user` (the user it logged in or acted for), `status`, `error` (the OAuth error the sim answered or redirected with, `""` for none) and `login` (the id of the login that answered it, `""` for the configuration's own answer). `overflow` is true when requests in scope were dropped from the log, when more than 100 are in scope, or when a body was cut; then every claim on `$.requests` or `$.count` but `any` and `present` fails. TIME-14 applies (see [Streams](apis.md#streams)).
- `oidcstub.login` acts on `clients/<id>` and needs a later `oidcstub.received` on the same driver as its state check (EXE-07). `oidcstub.received` reads `clients/<id>`, or `clients` without `client`, and counts as the state check of a step on the application only through a relation: `{ act: { driver: app, target: /auth/callback }, shows: [{ driver: idp, target: clients/shop-web }] }`.

The sim writes `[redacted]` in place of the headers HTTP fakes hide, of the form fields `client_secret`, `client_assertion`, `assertion`, `code`, `code_verifier`, `refresh_token`, `token`, `id_token_hint` and `password`, of the query parameters `access_token`, `client_secret` and `id_token_hint`, and of what `redact` lists, before it keeps anything, so what a provider is meant to receive never fails a read. A known credential or secret anywhere else in what the application sent fails the `oidcstub.received` step that reads it, as in [HTTP fakes](#http-fakes) (feature `oidcstub.secret_scan`).

### The OpenID Connect sim

- `proctor-sim-oidc --config FILE [--addr 127.0.0.1:18196] [--issuer URL] [--cert FILE --key FILE | --tls-name NAMES --ca-out FILE]` serves the endpoints and, on the same address, `GET /__proctor/routes` (the issuer, endpoints, clients and users), `GET /__proctor/received` (`endpoint`, `client`, `after`), `POST /__proctor/logins`, `DELETE /__proctor/logins/<id>` and `POST /__proctor/reset`, which clears the log, the logins and every code and token, for scripts between runs (`seq` keeps counting; the key stays). It logs one line per request, with its endpoint, status, error, client, user and login but no headers, bodies or tokens, exits 2 on any problem with the configuration or flags, and stops within 5 s on SIGINT or SIGTERM.
- `--issuer` is the URL the application reaches the sim at, compared exactly with what tokens hold, such as `http://oidc-sim:18196` from a container while the driver's endpoint is `http://127.0.0.1:18196`; without it the issuer is `http://` (or `https://`) and the address the sim listens on, so `--addr 127.0.0.1:0` works for an instance, and an address such as `0.0.0.0:18196` needs `--issuer`. It has no query, fragment or trailing `/`, and its scheme matches whether the sim serves TLS.
- `--tls-name` and `--ca-out`, or `--cert` and `--key`, serve HTTPS as for `proctor-sim-http` ([HTTP fakes](#http-fakes)): the issuer is `https://`, the application trusts the CA file, and the driver's endpoint is `https://` with it as `ca_bundle`.
- The oidcstub driver's binding is `endpoint`, the sim's address as `http://` or `https://`, `ca_bundle`, and `sim_file`, which Proctor sets; its policy is `config` ([The file a sim serves](#the-file-a-sim-serves)). It is ready when `GET /__proctor/routes` answers as `proctor-sim-oidc`; an endpoint that answers as another sim, or with 404, or can't be reached as written, isn't retried.
- The sim keeps the newest 10,000 requests and 64 MiB of them, the first 64 KiB of a body that isn't a form, and reads at most 1 MiB of a body (413 past it). It keeps the newest 100,000 codes and tokens, and answers at most 100 requests (12 MiB) per read. A configuration holds at most 100 clients and 1,000 users. Not supported: a login page, the implicit and hybrid flows, `response_mode` other than `query`, request objects, `private_key_jwt` and `client_secret_jwt`, signing algorithms other than `RS256`, encrypted tokens, pushed authorization requests, device authorization, token exchange, DPoP, front- and back-channel logout, dynamic client registration, filtering userinfo claims by scope, and reloading the configuration.

## Mail fakes

`proctor-sim-mail` stands in for the mail provider an application sends through over SMTP or reads a mailbox from over IMAP, and the `mailstub` driver reads the mail the sim accepted and the IMAP commands it answered, puts messages into a mailbox and makes an SMTP stage or IMAP command fail, each for one scenario. The sim relays nothing: mail it accepts stays in its log, and in its own mailboxes when a recipient is one of its users. Run one sim per provider, such as `mail: { official: mailstub, policy: { config: environments/sims/mail.yaml } }` in `proctor.yaml` ([The file a sim serves](#the-file-a-sim-serves)) and `mail: { endpoint: "http://127.0.0.1:18197" }` in the binding, the sim's control API. Keep the configuration under `proctor/environments/`, as for [HTTP fakes](#http-fakes). It is strict YAML in the same way, and the sim exits 2 naming the line.

```yaml
# proctor/environments/sims/mail.yaml
version: 1
redact: { headers: [x-signature] }
users:
  - name: billing@example.test
    password_env: MAIL_BILLING_PASSWORD
    addresses: [billing@example.test]
    save_sent: true
    folders:
      - { name: "Mail/Sent", special_use: \Sent }
      - { name: Archive, special_use: \Archive }
    messages:
      - folder: INBOX
        from: "Customer <customer@example.test>"
        to: [billing@example.test]
        subject: Invoice address
        text: Please send invoices to our accounts team.
        date: "2026-12-01T09:00:00Z"
```

- A user's `name` is the login name the application gives over SMTP and IMAP, compared ignoring case, and matches `^[A-Za-z0-9][A-Za-z0-9._%+@-]{0,127}$`. The sim reads the user's password from the environment variable `password_env` names when it starts, and exits 2 when it isn't set, so the password is never in the repository. Give the application the same value, such as through a cli command's `env` and the binding's `<NAME>_env`, which also makes it a secret Proctor looks for in what the application sends (below). At most 100 users.
- `addresses` (at most 20 a user) are where mail for the user lands: a message the sim accepts for one of them goes into the user's INBOX. With `save_sent: true`, a copy of each message the user sends goes into the user's `\Sent` folder, marked `\Seen`, as a provider that files sent mail does. Nothing else goes anywhere.
- `folders` lists the user's folders besides INBOX, which every user has; without it a user has INBOX and `Sent` with `\Sent`. A name is printable ASCII without `"`, `\`, `%`, `*` or `&`, with `/` between levels, and `special_use` is one of `\All`, `\Archive`, `\Drafts`, `\Flagged`, `\Junk`, `\Sent` and `\Trash` (RFC 6154), each on one folder at most. At most 50 folders a user; IMAP can't create, delete or rename one.
- `messages` (at most 1,000 a user) are in the mailboxes when the sim starts and after a reset, in the order listed. Each has `folder` (INBOX when absent), `flags` (`\Seen`, `\Answered`, `\Flagged`, `\Deleted`, `\Draft` or a keyword), `date` (RFC 3339; the message's `INTERNALDATE`, and its `Date` header unless it is `raw`; the time it is put there when absent), and either `from`, `to` and `cc` (addresses such as `Customer <customer@example.test>`), `subject`, `text` and `html` (one gives a single part, both a `multipart/alternative`) and `headers` (any but the ones those keys set; a `Message-ID` is made when absent), or `raw`, the whole RFC 5322 message.
- `redact.headers` names headers of the mail the application sends whose values the sim replaces with `[redacted]` before it keeps anything (below).

### Pointing the application at the sim

The sim speaks SMTP and IMAP only over TLS, as a provider does, with a certificate for the names `--tls-name` lists, signed by a CA it makes at start and writes to `--ca-out`, as for [HTTP fakes](#http-fakes) (or `--cert` and `--key`):

```sh
MAIL_BILLING_PASSWORD=... proctor-sim-mail --config proctor/environments/sims/mail.yaml \
  --smtp 127.0.0.1:18587 --imaps 127.0.0.1:18993 --control 127.0.0.1:18197 \
  --tls-name mail.sim.test,127.0.0.1 --ca-out /tmp/sim/mail-ca.pem
```

- `--smtp` (default `127.0.0.1:18587`) is SMTP submission: it offers STARTTLS, and AUTH PLAIN and LOGIN only after it, and refuses mail from a session that hasn't logged in. `--smtps` serves SMTP over implicit TLS, as port 465 does. `--imaps` (default `127.0.0.1:18993`) is IMAP over implicit TLS, as port 993 is, and `--imap` IMAP with STARTTLS, which refuses LOGIN before it. An empty address turns a port off.
- Make the application trust the `--ca-out` file, and only it, in the test environment: `SSL_CERT_FILE` for Python's `ssl.create_default_context()` and other OpenSSL clients, `NODE_EXTRA_CA_CERTS` for Node.js, or the client's own option. A client that doesn't trust it fails its handshake, and the sim logs the error. A restarted sim makes a new CA.
- An application configured with a mail host and port, such as `SMTP_HOST` and `SMTP_PORT`, takes the sim's. One that hard-codes its provider's hosts, such as `smtp.mail.example.test:587` and `imap.mail.example.test:993`, reaches the sim through DNS: list those names in `--tls-name`, resolve them to the sim in the application's container, and start the sim on the ports the application dials. In Compose, run the sim on the application's network with the names as aliases ([Simulators in containers](#simulators-in-containers)), or give the application `extra_hosts` that map them to the sim's address:

```yaml
# compose.yaml
services:
  mail-sim:
    image: gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
    user: "${SIM_USER:?set SIM_USER to your user and group ids, such as 1000:1000}"
    command: [/opt/proctor/proctor-sim-mail, --config, /sims/mail.yaml, --smtp, "0.0.0.0:587", --imaps, "0.0.0.0:993", --control, "0.0.0.0:18197",
      --tls-name, "smtp.mail.example.test,imap.mail.example.test", --ca-out, /ca/mail-ca.pem]
    environment: [MAIL_BILLING_PASSWORD]
    sysctls: { net.ipv4.ip_unprivileged_port_start: "0" }
    volumes:
      - ./.proctor-sims/proctor-sim-mail:/opt/proctor/proctor-sim-mail:ro
      - ./proctor/environments/sims:/sims:ro
      - ./.proctor-sims/ca:/ca
    networks:
      default: { aliases: [smtp.mail.example.test, imap.mail.example.test] }
    ports: ["127.0.0.1:18197:18197"]
  app:
    # the application under test, with its own image and settings
    environment:
      MAIL_PASSWORD: ${MAIL_BILLING_PASSWORD}
      SSL_CERT_FILE: /etc/mail-ca/mail-ca.pem
    volumes: ["./.proctor-sims/ca:/etc/mail-ca:ro"]
```

- `--control` (default `127.0.0.1:18197`) serves the HTTP control API the driver reads. It hands out every message the application sent, so keep it on loopback, or in a container publish it on `127.0.0.1` only; the sim warns at start when it listens beyond loopback. The driver's `endpoint` is `http://` and that address.

### Reads, seeds and faults

Every scenario shares the sim's log, so a scenario marks where it starts and reads after the mark:

```yaml
steps:
  - id: mark
    do: mail.sent
    expect: { present: [$.last_seq] }
    save: { mark: $.last_seq }
  - id: send
    do: app.run
    with: { command: send-invoice }
    expect: { equal: { $.exit_code: 0 } }
  - id: sent
    do: mail.sent
    with: { to: customer@example.test, after: "${mark}" }
    expect:
      equal:
        $.count: 1
        $.emails[0].auth_user: billing@example.test
        $.emails[0].subject: "Invoice INV-${run.id}"
      contains:
        $.emails[0].text: "Total: 42.00 EUR"
        $.emails[0].html: "<td>42.00 EUR</td>"
```

`mailstub.seed` puts messages into a user's folder, and `mailstub.fail` makes an SMTP stage or IMAP command fail; each opens a handle, and the driver removes the messages, or the fault, when the scenario ends, passed, failed or errored:

```yaml
- id: reply
  do: mail.seed
  as: reply
  with:
    user: billing@example.test
    folder: INBOX
    messages:
      - { from: customer@example.test, to: [billing@example.test], subject: "Re: Invoice INV-${run.id}", text: "Paid today.", date: "2026-12-02T09:00:00Z", flags: ['\Flagged'] }
  expect: { equal: { $.active: true } }
  save: { mark: $.last_seq }
- id: login-refused
  do: mail.fail
  as: smtp_down
  with: { smtp: { stage: auth, code: 535, text: "5.7.8 Username and Password not accepted" } }
  expect: { equal: { $.active: true } }
- id: inbox-down
  do: mail.fail
  as: imap_down
  with: { imap: { command: EXAMINE, answer: "NO", text: "[UNAVAILABLE] Try again later" }, times: 1 }
  expect: { equal: { $.active: true } }
```

- `mailstub.sent` takes `to` (matched against the envelope recipients, `To` and `Cc`) and `from` (the envelope sender or `From`), each one address compared ignoring case, `subject_matches` (an RE2 pattern the whole decoded subject must match, written out), and `after` (a number, or a saved `"${mark}"`), all optional. Its fact has `count` (the emails), `emails` (oldest first), `refused` (each refusal after `after` the filters keep), `last_seq`, `overflow` and `overflow_reason`.
- An email has `seq`, `at`, `session`, `auth_user` (the user it logged in as), `tls`, `envelope_from` and `envelope_to` (from `MAIL FROM` and `RCPT TO`, so a Bcc recipient shows only there), `from`, `to`, `cc` and `reply_to` (the addresses in those headers), `subject` (decoded), `message_id`, `date`, `text` and `html` (the first plain and HTML parts that aren't attachments, decoded to UTF-8, with lines ending in `\n`; `null` when there is none), `attachments` (`filename`, `content_type`, `bytes`, and `text` for a text attachment), `headers` (each name in lower case mapped to its decoded values), `size`, `body_truncated` and `delivered` (the `user/folder` mailboxes it went into). A refusal has `seq`, `at`, `session`, `stage` (`connect`, `auth`, `mail`, `rcpt` or `data`), `code`, `text`, `fault` (true when a `mailstub.fail` answered), `auth_user` (for a failed login, the name the application gave), `tls`, `envelope_from`, `envelope_to` and `subject` (at `data`). The sim refuses a wrong password (535), a login or mail before STARTTLS (530), mail before a login (530), and a message over 35 MiB (552).
- `mailstub.imap_log` takes `user`, `command` (one of the commands below, in capitals; `FETCH` also reads `UID FETCH`, and likewise for the other UID commands) and `after`, all optional. Its fact has `count`, `commands` (oldest first), `last_seq`, `overflow` and `overflow_reason`. A command has `seq`, `at`, `session`, `user`, `tls`, `tag`, `command` (such as `UID FETCH`), `args` (as sent, with LOGIN's and AUTHENTICATE's credentials and an APPEND's message hidden), `mailbox` (the selected folder), `status` (`OK`, `NO`, `BAD` or `BYE`), `text` (the answer's, with its response code) and `fault`.
- `overflow` is true when entries in scope were dropped from the log, when more than 100 are in scope, or when an email's text or HTML was cut at 256 KiB; then every claim on the list or `$.count` but `any` and `present` fails, naming the reason. TIME-14 applies to both reads (see [Streams](apis.md#streams)).
- `mailstub.seed` takes `user`, required, `folder` (INBOX when absent), `messages` (1 to 100, each as in the configuration, without `folder`), and `for` (1s to 1h, default 10m), after which the sim removes the messages itself, so a seed a stopped run left behind ends by itself. The messages get the next UIDs, and a session that has the folder selected sees them arrive (`EXISTS`, and in `IDLE` at once) and go (`EXPUNGE`); a copy or move of one goes with it. Its fact is `id`, `user`, `folder`, `uids`, `uidvalidity`, `active`, `expires_at` and `last_seq`.
- `mailstub.fail` takes `smtp: { stage, code, text }` or `imap: { command, answer, text }`, `times` (1 to 10,000; each answer it changes counts) and `for` (1s to 1h, default 10m). An SMTP fault answers `code` (400 to 599) and `text` at its stage: `connect` in the greeting, closing the connection, `auth` after the client sent its credentials, `mail`, `rcpt` for each recipient, and `data` after the message's end, which then isn't kept. An IMAP fault answers `command` (`APPEND`, `AUTHENTICATE`, `CAPABILITY`, `CHECK`, `CLOSE`, `COPY`, `CREATE`, `DELETE`, `ENABLE`, `EXAMINE`, `EXPUNGE`, `FETCH`, `ID`, `IDLE`, `LIST`, `LOGIN`, `LOGOUT`, `LSUB`, `MOVE`, `NAMESPACE`, `NOOP`, `RENAME`, `SEARCH`, `SELECT`, `STARTTLS`, `STATUS`, `STORE`, `SUBSCRIBE`, `UNSELECT` or `UNSUBSCRIBE`, the UID form included) with `NO` or `BAD` and `text`, or with `BYE`, closing the connection; `CONNECT` refuses the connection in its greeting with `BYE`. Its fact is `id`, `target`, `active`, `expires_at` and `last_seq`. A client that retries on its own counts every try: Python's `smtplib` tries PLAIN, then LOGIN, so `times: 1` refuses only the first.
- References such as `${run.id}` and saved values may stand in a seeded message's text, addresses, headers, `raw` and `date`, a fault's `text`, and a read's `to` and `from`; not in `user`, `folder`, a stage, command, answer, code, pattern, duration or count. A stage or command has at most one active fault, so another is ERROR MAILSTUB-03, naming the active one and its expiry, and a `user` or `folder` the configuration doesn't have is ERROR MAILSTUB-02. Validation refuses wrong arguments (MAILSTUB-01), the reads in setup (FIX-03), and `${fill(...)}` and `${secret...}`.
- `mailstub.sent` reads `smtp` and `mailstub.imap_log` reads `imap`. `mailstub.fail` acts on `smtp/<stage>` or `imap/commands/<command>`, and `mailstub.seed` on `imap/users/<user>/<folder>`; each needs a later read on the same driver as its state check (EXE-07), `mailstub.sent` for an SMTP fault and `mailstub.imap_log` for the rest. A read counts as the state check of a step on the application only through a relation: `{ act: { driver: app, target: invoices }, shows: [{ driver: mail, target: smtp }] }`.

After every sample of `mailstub.sent` or `mailstub.imap_log`, Proctor looks for every credential and secret it knows, as for [HTTP fakes](#http-fakes), in each email's `subject`, `text`, `html`, `headers` and attachments' `text`, a refusal's `subject` and an IMAP command's `args`. A hit FAILs the step with reason `secret_sent_to_fake`, since every recipient of the mail would get it (feature `mailstub.secret_scan`); the content of an attachment that isn't text isn't searched. The sim never keeps a password the application logs in with.

### The mail sim

- `proctor-sim-mail --config FILE [--smtp ADDR] [--smtps ADDR] [--imap ADDR] [--imaps ADDR] [--control ADDR] [--hostname NAME] (--tls-name NAMES --ca-out FILE | --cert FILE --key FILE)` serves SMTP and IMAP on the ports given and, on `--control`, `GET /__proctor/routes` (the configuration's sha256, the ports, the users and their folders), `GET /__proctor/sent` (`to`, `from`, `subject_matches`, `after`), `GET /__proctor/imap` (`user`, `command`, `after`), `GET` and `POST /__proctor/faults`, `DELETE /__proctor/faults/<id>`, `GET` and `POST /__proctor/seeds`, `DELETE /__proctor/seeds/<id>` and `POST /__proctor/reset`, which clears the log, the faults and the seeds and puts the configuration's messages back, for scripts between runs (`seq` keeps counting). `--hostname` is the name in the greetings, the first `--tls-name` host name by default. It logs one line per message accepted, refusal, login and IMAP command answered `NO`, `BAD` or `BYE`, without passwords or message content, exits 2 on any problem with the configuration or flags, and stops within 5 s on SIGINT or SIGTERM.
- The mailstub driver's binding is `endpoint`, the control API as `http://`, and `sim_file`, which Proctor sets; its policy is `config` ([The file a sim serves](#the-file-a-sim-serves)). It is ready when `GET /__proctor/routes` answers as `proctor-sim-mail`; an endpoint that answers as another sim, with 404, or not with HTTP, as an SMTP or IMAP port does, isn't retried.
- SMTP: EHLO and the older greeting it replaces, STARTTLS, AUTH PLAIN and LOGIN (with or without an initial response), MAIL (`SIZE` checked), RCPT (at most 100), DATA, RSET, NOOP, VRFY, HELP and QUIT, advertising `SIZE`, `8BITMIME`, `ENHANCEDSTATUSCODES` and `SMTPUTF8`; not `PIPELINING`, `CHUNKING` (BDAT), `DSN` or other mechanisms.
- IMAP4rev1 with `LITERAL+`, `SASL-IR`, `ID`, `IDLE`, `MOVE`, `NAMESPACE`, `SPECIAL-USE`, `UIDPLUS`, `UNSELECT`, `ENABLE` and `CHILDREN`: CAPABILITY, NOOP, LOGOUT, ID, STARTTLS, LOGIN, AUTHENTICATE PLAIN, ENABLE, NAMESPACE, LIST and LSUB (with `*` and `%`, the special-use attribute on each folder, and the `SPECIAL-USE` selection option), STATUS, SELECT, EXAMINE, APPEND, SUBSCRIBE, CHECK, CLOSE, UNSELECT, EXPUNGE, SEARCH, FETCH, STORE, COPY and MOVE, the last five also as UID commands, and IDLE. SEARCH takes `ALL`, the flag keys (`SEEN`, `UNSEEN` and the rest), `KEYWORD`, `FROM`, `TO`, `CC`, `BCC`, `SUBJECT`, `HEADER`, `BODY`, `TEXT`, `SINCE`, `BEFORE`, `ON`, `SENTSINCE`, `SENTBEFORE`, `SENTON`, `LARGER`, `SMALLER`, `UID`, sequence sets, `NOT`, `OR` and groups, matching text ignoring case in decoded headers. FETCH takes `FLAGS`, `UID`, `INTERNALDATE`, `RFC822.SIZE`, `ENVELOPE`, `BODY`, `BODYSTRUCTURE`, `RFC822`, `RFC822.HEADER`, `RFC822.TEXT`, the macros `ALL`, `FAST` and `FULL`, and `BODY[section]<start.length>` and `BODY.PEEK[...]` with `HEADER`, `HEADER.FIELDS`, `HEADER.FIELDS.NOT`, `TEXT`, `MIME` and part numbers; a `BODY[...]` fetch without `PEEK` sets `\Seen` in a folder opened with SELECT. A folder opened with EXAMINE refuses STORE, EXPUNGE and MOVE.
- Limits: a message is at most 35 MiB; the mailboxes hold at most 512 MiB; the log keeps the newest 10,000 entries and 128 MiB, and the first 256 KiB of an email's text and of its HTML; a read answers at most 100 entries (12 MiB). An idle connection is closed after 5 minutes, IDLE after 30. Not supported: relaying or forwarding mail anywhere, unauthenticated SMTP, SMTP without TLS, CRAM-MD5, XOAUTH2 and other SASL mechanisms, `\Recent` (always 0), CONDSTORE, QRESYNC, ESEARCH, SORT, THREAD, BINARY, COMPRESS, NOTIFY, METADATA, quotas, ACLs, creating, deleting or renaming folders over IMAP, POP3, character sets other than UTF-8, US-ASCII and ISO-8859-1 (and Windows-1252, read as ISO-8859-1) when decoding text, and reloading the configuration.

## gRPC fakes

`proctor-sim-grpc` stands in for a gRPC service your application calls, such as a payment service, and the `grpcstub` driver reads the calls it recorded and makes a method fail or answer late for one scenario. Run one sim per faked service, each with its own `--addr`, route file and driver, such as `payments: { official: grpcstub, policy: { routes: environments/sims/payments.yaml } }` in `proctor.yaml` and `payments: { endpoint: "http://127.0.0.1:18198" }` in the binding, while the application dials `127.0.0.1:18198`. The sim answers gRPC and its control API on the same address.

Keep the route file, and a copy of each `.proto` file it names, under `proctor/environments/`, as for [HTTP fakes](#http-fakes), so they're protected and `proctor diff` shows their changes. The route file is strict YAML in the same way, and the sim exits 2 naming the line, such as `line 9: route charge_ok: respond.message for payments.v1.ChargeResult: unknown field "colour"`.

```yaml
# proctor/environments/sims/payments.yaml
version: 1
protos: [payments/v1/payments.proto, payments/v1/common.proto]
redact: { metadata: [x-vendor-key], fields: [card.number, card.cvc] }
routes:
  - id: charge_declined
    match: { service: payments.v1.Payments, method: Charge, message: { amount_cents: 999 } }
    respond:
      status:
        code: FAILED_PRECONDITION
        message: card declined
        details: [{ "@type": google.rpc.ErrorInfo, reason: CARD_DECLINED, domain: payments.example.test }]
  - id: charge_ok
    match:
      service: payments.v1.Payments
      method: Charge
      metadata: { authorization: { matches: "Bearer .+" } }
    respond:
      message: { id: ch_1, state: CAPTURED, created: "2026-01-02T03:04:05Z", total: { currency: EUR, units: 1500 } }
      delay: 50ms
  - id: watch
    match: { service: payments.v1.Payments, method: WatchCharge, message: { charge_id: ch_1 } }
    respond: { messages: [{ state: PENDING }, { state: CAPTURED }] }
```

- `protos` lists the `.proto` files the sim compiles when it starts, as clean paths relative to the route file's folder, which is also where their imports are looked up: a file that imports `payments/v1/common.proto` finds it at `payments/v1/common.proto` beside the route file. Every file a compile needs is listed, imports included, so Proctor hashes each one ([The file a sim serves](#the-file-a-sim-serves)); an import that isn't listed, a file that doesn't compile, a symbolic link, `..` and a list without a service exit 2. The standard imports (`google/protobuf/*.proto`) are built in and aren't listed. At most 100 files of 8 MiB each.
- A route's `id` matches `^[a-z][a-z0-9_]{0,62}$`. `match` takes `service`, the service's full name, and `method`, both required and defined in `protos`, and optional `message` and `metadata`. The sim answers unary and server-streaming methods; a route on a client-streaming or bidirectional method exits 2, and so do routes on `grpc.health.v1.Health` and `proctor.sim.v1.Sim`, which the sim answers itself (below).
- `message` is a subset of the request, as a route's `body` is in HTTP fakes: every field it lists must match, and lists, maps' listed keys and other values must be equal. The sim reads it with the method's request type when it starts, so a field the type doesn't have, or a value of the wrong kind, exits 2, and a field may be written by its name in the `.proto` file or its JSON name (`amount_cents` or `amountCents`). Values are compared as protobuf's JSON mapping writes them, so `amount_cents: 999` matches an `int64` field the JSON shows as `"999"`, an enum matches by name or number, and a field the request doesn't set matches its default (`0`, `""`, `false`), as proto3 sends it. `{ matches: ... }` in `message` exits 2; leave a field that varies out of the match and claim it on `grpcstub.received`.
- `metadata` matches request metadata, keys in any case, each value exact text or `{ matches: <RE2> }` over the whole value; a key sent more than once matches when any of its values does. A `-bin` key's values are compared as standard base64. Keys starting `grpc-` exit 2.
- The first matching route wins, and two routes with the same `match` exit 2, compared after reading `message` with the request type, so `amountCents: 5` and `amount_cents: "5"` are the same match. A call no route matches is answered `UNIMPLEMENTED`, with the message `proctor-sim-grpc: no route matches <method>` and the trailer `x-proctor-sim: unmatched`, logged and counted in `unmatched`: `UNIMPLEMENTED` is what a gRPC server answers for a method it doesn't serve, while `NOT_FOUND` is an answer an application may take as its own, such as an unknown customer, and pass on. A call to a method `protos` don't define, or to a client-streaming or bidirectional one, is answered the same way without reading its messages.
- `respond` takes, for a unary method, exactly one of `message` and `status`, and for a server-streaming method `messages`, a list of at most 1,000 messages sent in order, `status`, or both, the status ending the stream after the messages; and `delay` (1ms to 10m) before the first. A message is read with the method's response type when the sim starts, so an unknown field or a wrong value exits 2.
- `status` takes `code`, a canonical code name other than `OK` (`CANCELLED`, `UNKNOWN`, `INVALID_ARGUMENT`, `DEADLINE_EXCEEDED`, `NOT_FOUND`, `ALREADY_EXISTS`, `PERMISSION_DENIED`, `RESOURCE_EXHAUSTED`, `FAILED_PRECONDITION`, `ABORTED`, `OUT_OF_RANGE`, `UNIMPLEMENTED`, `INTERNAL`, `UNAVAILABLE`, `DATA_LOSS`, `UNAUTHENTICATED`), an optional `message`, and optional `details`, at most 20 messages written as protobuf's JSON mapping writes an `Any`, with `"@type"` and the message's fields. `"@type"` is a full name, such as `google.rpc.ErrorInfo`, or a type URL; the `google.rpc` error details (`ErrorInfo`, `RetryInfo`, `BadRequest` and the rest) are built in, and a message from `protos` works too. The details reach the client in `grpc-status-details-bin`, as gRPC's status API reads them.

The sim logs every call before it answers. It writes `[redacted]` in place of the metadata values HTTP fakes hide (`authorization`, `proxy-authorization`, `cookie`, `set-cookie`, `x-auth-token`, `x-subject-token`, `private-token`, `x-api-key`) and of what `redact` lists before it keeps anything: `metadata` keys, and `fields`, field names joined by dots in the request message, such as `card.number`, written by their names in the `.proto` file. To check that the application sent the right credential, match it in a route (`metadata: { authorization: "Bearer sim-key" }`) and read that route's calls. A known credential or secret in what the application sent fails the `grpcstub.received` step that reads it, as in [HTTP fakes](#http-fakes) (feature `grpcstub.secret_scan`).

Every scenario shares the sim's log, so a scenario marks where it starts and reads after the mark. `grpcstub.fail` opens a handle whose fault lasts until the end of the scenario, passed, failed or errored:

```yaml
steps:
  - id: payments-down
    do: payments.fail
    as: outage
    with: { method: payments.v1.Payments/Charge, code: UNAVAILABLE, message: "maintenance ${run.id}", times: 1 }
    expect: { equal: { $.active: true } }
    save: { mark: $.last_seq }
  - id: checkout
    do: http.request
    identity: shopper
    with: { method: POST, path: /api/checkout }
    expect: { equal: { $.status: 503, $.body.error: payments_unavailable } }
  - id: saw-fault
    do: payments.received
    with: { method: payments.v1.Payments/Charge, message: { customer_id: "c-${run.id}" }, after: "${mark}" }
    expect:
      equal:
        $.count: 1
        "$.calls[0].fault": true
        "$.calls[0].code": UNAVAILABLE
        "$.calls[0].metadata.x-vendor-key": ["[redacted]"]
        "$.calls[0].message.amount_cents": "1500"
```

Without a fault, take the mark with a read: `do: payments.received`, `save: { mark: $.last_seq }`.

- A method is named `package.Service/Method`, such as `payments.v1.Payments/Charge`, without a leading `/`, in the driver's arguments, targets and facts.
- `grpcstub.received` takes `method`, `message` (a subset of the request, read with the method's request type as in a route, and compared with what the sim kept, so a redacted field reads as `[redacted]`; it needs `method`) and `after` (a number, or a saved `"${mark}"`), all optional. Its fact has `count`, `calls` (oldest first, each with `seq`, `at`, `route`, `method`, `tls`, `metadata`, `message` or `message_text`, `message_truncated`, `message_invalid`, `message_bytes`, `unknown_fields`, `code`, `sent` and `fault`), `unmatched` (calls no route matched after `after`, whatever the other filters), `last_seq`, `overflow` and `overflow_reason`.
- A call's `route` is `""` when no route matched it. `metadata` maps each key, in lower case, to the list of its values, `-bin` values in standard base64, with the `:authority`, `content-type` and `user-agent` the client sent. `message` is the request as protobuf's JSON mapping writes it, with field names from the `.proto` file and every field present, unset ones at their defaults, so `"$.calls[0].message.amount_cents": "1500"` claims an `int64`; it is `null`, with `message_invalid` saying why, when the request didn't decode or no message came, and `null` for a method `protos` don't define and for a client-streaming or bidirectional one, whose messages the sim doesn't read. `unknown_fields` is true when the request held fields the request type doesn't have, as when the application was built from a newer `.proto` file. `code` is the canonical name the sim answered with, `OK` included, and `""` when it sent none, as when the client gave up during a delay; `sent` counts the messages it sent.
- `overflow` is true when calls in scope were dropped from the log, when more than 100 are in scope, or when an in-scope message was cut at 64 KiB of JSON (`message_truncated`, with the cut text in `message_text`). Then every claim on `$.calls` or `$.count` but `any` and `present` fails, naming the reason; narrow the read with `after`, `method` or `message`.
- `grpcstub.fail` takes `method` (or `"*"` for every call, unmatched ones and methods `protos` don't define included), then `code`, with an optional `message`, `delay`, or `delay` before `code`; `delay` alone gives a slow but normal answer, which with the application's deadline is `DEADLINE_EXCEEDED`. `code` is a canonical name other than `OK`. `times` (1 to 10,000) limits how many calls it changes, and `for` (1s to 1h, default 10m) how long it lasts. Its fact is `id`, `method`, `active`, `expires_at` and `last_seq`. The driver deletes the fault when the scenario ends, and any fault still open when it stops. A faulted call carries the trailer `x-proctor-sim: fault`.
- A method has at most one active fault, and `"*"` overlaps every method: another fault is ERROR GRPCSTUB-03, naming the active fault and its expiry. A `method` that `protos` don't define, on either operation, and a `message` field the request type doesn't have, are ERROR GRPCSTUB-02 at run time, never a count of 0.
- Validation refuses a wrong `method`, a wrong combination of `fail`'s arguments, `message` without `method`, a reference in `method`, `code`, `delay`, `times`, `for` or a field name (GRPCSTUB-01), `grpcstub.received` in setup (FIX-03), and `${fill(...)}` and `${secret...}` anywhere. References such as `${run.id}` and saved values may stand in `message` values and a fault's `message`. `grpcstub.fail` acts on `methods/<method>` (`methods` for `"*"`) and needs a later `grpcstub.received` on the same driver as its state check (EXE-07); `grpcstub.received` reads `methods/<method>`, or `methods` without `method`, and counts as the state check of a step on the application only through a relation: `{ act: { driver: http, target: /api/checkout }, shows: [{ driver: payments, target: methods/payments.v1.Payments/Charge }] }`. TIME-14 applies to `grpcstub.received` (see [Streams](apis.md#streams)).

### The gRPC sim

- `proctor-sim-grpc --routes FILE [--addr 127.0.0.1:18198] [--cert FILE --key FILE | --tls-name NAMES --ca-out FILE]` serves gRPC and, on the same address, over HTTP/1.1 or HTTP/2, `GET /__proctor/routes` (the route file's sha256, each `.proto` file's as `files`, the routes and every method `protos` define as `methods`), `GET /__proctor/received` (`method`, `message` as JSON, `after`), `GET` and `POST /__proctor/faults`, `DELETE /__proctor/faults/<id>` and `POST /__proctor/reset`, which clears the log and the faults for scripts between runs (`seq` keeps counting). It logs one line per call, with its method, route and code but no metadata or messages, exits 2 on any problem with the route file, its `.proto` files or the flags, and stops within 5 s on SIGINT or SIGTERM.
- Without TLS it serves gRPC over cleartext HTTP/2 with prior knowledge (h2c), as a client that dials with insecure credentials speaks. `--tls-name` and `--ca-out`, or `--cert` and `--key`, serve TLS as for `proctor-sim-http` ([HTTP fakes](#http-fakes)), offering HTTP/2 and HTTP/1.1: the application trusts the CA file and dials the name the certificate holds, and the driver's endpoint is `https://` with the CA as `ca_bundle`. Client certificates aren't supported.
- It serves the standard health service, `grpc.health.v1.Health`, answering `SERVING` for `""` and for each service `protos` define (`NOT_SERVING` while it stops), so a gRPC health client, such as `grpc_health_probe` or a load balancer, sees it ready. Health calls aren't logged and take no fault.
- It answers the unary method `/proctor.sim.v1.Sim/Routes` with a `google.protobuf.StringValue` holding the JSON of `GET /__proctor/routes`, with `forwarded: true` when the call carried `forwarded`, `x-forwarded-for`, `x-forwarded-host`, `x-forwarded-proto` or `via` metadata, so a gRPC client can tell the sim from the application without speaking HTTP ([Fakes standing in for the application](#fakes-standing-in-for-the-application)). It isn't logged and takes no fault.
- The grpcstub driver's binding is `endpoint`, the sim's address as `http://` or `https://`, `ca_bundle`, and `sim_file`, which Proctor sets; its policy is `routes` ([The file a sim serves](#the-file-a-sim-serves)). It is ready when `GET /__proctor/routes` answers as `proctor-sim-grpc`; an endpoint that answers as another sim, such as `proctor-sim-http`, or with 404, or can't be reached as written, isn't retried.
- The sim keeps the newest 10,000 calls and 128 MiB of them, the first 64 KiB of each message's JSON, and answers at most 100 calls (12 MiB) per read. It reads messages of at most 16 MiB, gzip-compressed ones included. A route file holds at most 1,000 routes. Not supported: client-streaming and bidirectional methods, a server-streaming route that waits between messages, answer sequences (for "the first call fails and the retry succeeds", use a fault with `times: 1`), templates that copy the request into the answer, response metadata, server reflection, gRPC-Web, forwarding to a real service, and reloading the route file.

## Simulators in containers

Each release's linux archives (`proctor-<version>-linux-amd64.tar.gz` and `proctor-<version>-linux-arm64.tar.gz`) hold `proctor-sim-grpc`, `proctor-sim-http`, `proctor-sim-mail`, `proctor-sim-oidc`, `proctor-sim-otel`, `proctor-sim-ses` and `proctor-sim-ws` as static programs, so a sim can run in a container on the application's own network, from a Mac too. A release's `proctor` writes the ones of its own release for the platform Docker runs (Docker Desktop on Apple silicon runs `linux/arm64`), with `proctor-spy`, into an ignored folder such as `.proctor-sims/`:

```sh
proctor sims download --platform "linux/$(docker version --format '{{.Server.Arch}}')" .proctor-sims
```

It downloads that release's archive and writes a program only when its SHA-256 is the one the running `proctor` holds, which its release build recorded, so the sims match the `proctor` that reads them and need no other check; nothing is written unless every one matches (exit 2), and the archive itself isn't kept (feature `sims.download`). Or download and check the archive yourself as [Other ways to install](../../guides/install.md#other-ways-to-install) shows. Keep the programs outside the repository's tree or in an ignored folder, and mount the one you need read-only into a small image without a shell:

```yaml
# compose.yaml
services:
  payments-sim:
    image: gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
    command: [/opt/proctor/proctor-sim-http, --routes, /routes/payments.yaml, --addr, "0.0.0.0:18194"]
    volumes:
      - ./.proctor-sims/proctor-sim-http:/opt/proctor/proctor-sim-http:ro
      - ./proctor/environments/sims:/routes:ro
    ports: ["127.0.0.1:18194:18194"]
```

- The application calls `http://payments-sim:18194`, and the stub driver, which runs on the host, `http://127.0.0.1:18194`. Inside a container the sim must listen on `0.0.0.0`; publish its port on `127.0.0.1` only.
- A sim that writes its CA (`--ca-out`) needs a folder it can write: bind-mount one, such as `./.proctor-sims/ca:/ca`, and run the sim as your own user, `user: "${SIM_USER:?set SIM_USER to your user and group ids, such as 1000:1000}"`, with `SIM_USER="$(id -u):$(id -g)"` exported by the environment's scripts before each `docker compose` command. The file then lands on the host, where the stub driver's `ca_bundle` reads it, and the application mounts the same folder read-only. A cli `observe` command can't name a file in the repository's tree (CLI-04), so give one that needs the CA, such as `curl --cacert`, a folder outside the repository instead.
- Proctor publishes no sim image: the archive is what each release checksums and attests, so a program from it needs no second thing to verify and pin.
- The same archives hold `proctor-spy`, static too, which goes into the application's container the same way; `proctor sims download` writes it, and the recipe below builds it too ([Watching a subprocess](../../guides/environments.md#watching-a-subprocess)).
- `docker version --format '{{.Server.Arch}}'` prints the architecture the containers run, `arm64` or `amd64`, whatever the host's own. A build that isn't a release, such as a checkout you changed, has no release to download and holds no checksums to check one with, so `proctor sims download` refuses it (exit 2). Cross-build the sim from the source it was built from with Go instead, from your repository's root with `src` set to Proctor's checkout; each sim is a module of its own, and `CGO_ENABLED=0` makes it static:

  ```sh
  arch=$(docker version --format '{{.Server.Arch}}')
  (cd "$src/simulators/http" && CGO_ENABLED=0 GOOS=linux GOARCH="$arch" GOWORK=off go build -trimpath -o "$OLDPWD/.proctor-sims/proctor-sim-http" ./cmd/proctor-sim-http)
  (cd "$src" && CGO_ENABLED=0 GOOS=linux GOARCH="$arch" GOWORK=off go build -trimpath -o "$OLDPWD/.proctor-sims/proctor-spy" ./cmd/proctor-spy)
  ```

  `proctor` doesn't carry the Linux sims itself: that would multiply its size, while the release archive is already the checked, attested way to get them, and `proctor sims download` reads it with the checksums the release build gave `proctor`.

### SSRF-guarded clients

An application that refuses to call private addresses, such as a gateway, a webhook sender or a link previewer, refuses a sim on `127.0.0.1` or on a default Compose network (`172.16.0.0/12` and the like). Give the sim an address such a guard allows: a Compose network in `192.88.99.0/24`, the former 6to4 relay anycast block, which RFC 7526 deprecated and no host should use, with the sim on that network alone. Give each instance a `/28` of it, so Docker doesn't refuse one instance's network for overlapping another's, such as `192.88.99.0/28` with the sim on `192.88.99.2` for instance 1, as the up script under [Clients that ignore the proxy](#clients-that-ignore-the-proxy) does:

```yaml
# compose.yaml
networks:
  vendors:
    ipam:
      config:
        - subnet: 192.88.99.0/28
services:
  vendor-sim:
    image: gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
    user: "${SIM_USER:?set SIM_USER to your user and group ids, such as 1000:1000}"
    command: [/opt/proctor/proctor-sim-http, --routes, /routes/vendor.yaml, --addr, "0.0.0.0:18194", --proxy, --ca-out, /ca/vendor-ca.pem]
    volumes:
      - ./.proctor-sims/proctor-sim-http:/opt/proctor/proctor-sim-http:ro
      - ./proctor/environments/sims:/routes:ro
      - ./.proctor-sims/ca:/ca
    networks:
      vendors: { ipv4_address: 192.88.99.2 }
    ports: ["127.0.0.1:18194:18194"]
  app:
    # the application under test, with its own image and settings
    networks: [default, vendors]
    environment:
      VENDOR_BASE_URL: http://vendor-sim:18194
      HTTPS_PROXY: http://vendor-sim:18194
      SSL_CERT_FILE: /etc/vendor-ca/vendor-ca.pem
    volumes: ["./.proctor-sims/ca:/etc/vendor-ca:ro"]
```

- The application calls a configurable upstream at `http://vendor-sim:18194`, which resolves to `192.88.99.2` only, and a fixed `https://` host the route file's `intercept` lists through `HTTPS_PROXY` ([Fixed HTTPS hosts](#fixed-https-hosts)). With `SSL_CERT_FILE` holding only the sim's CA, a request that escapes to a real host fails its handshake.
- Keep the sim on that one network: a container on two networks has an address on each, and a guard that finds a private one among a name's addresses refuses it. The application can be on other networks too.
- Don't make the network `internal: true`: Docker publishes no port of a container that is only on internal networks, and the stub driver reads the sim through its published port.
- `192.88.99.0/24` passes the common guards, which a documentation range such as TEST-NET-3 (`203.0.113.0/24`) doesn't:

  | Guard | `192.88.99.2` | `203.0.113.10` |
  |---|---|---|
  | Python's `ipaddress.ip_address(a).is_global` (3.9 to 3.15) | `True`: allowed | `False`: refused, since Python counts it as private |
  | Go's `netip.Addr` and `net.IP` `IsPrivate`, `IsLoopback`, `IsLinkLocalUnicast` | all false, and `IsGlobalUnicast` true: allowed | the same: allowed |
  | a check for RFC 1918, `fc00::/7`, link-local and shared (`100.64.0.0/10`) addresses | allowed | allowed |
  | ipaddr.js `range() !== 'unicast'` (Node.js) | `reserved`: refused | `reserved`: refused |

  No address passes a guard that refuses every IANA special-purpose block, as ipaddr.js does, without being a real host's address, which would hide that host from the application: such an application needs a test-only setting that lets it call the sim. A container on the network reaches the network's own addresses there, never a host on the internet.
- Through a proxy, a guard that checks the address it dials sees the sim's. One that resolves the target's name itself first finds no address for a name such as `api.vendor.example.test`: give the sim that name as a network alias (`vendors: { ipv4_address: 192.88.99.2, aliases: [api.vendor.example.test] }`), or point the name at it as [Clients that ignore the proxy](#clients-that-ignore-the-proxy) does.

### Clients that ignore the proxy

A client that connects to a fixed host on port 443 without honouring `HTTPS_PROXY`, such as an SDK with its own HTTP stack, one that pins its connection, or a tool that resolves the name itself, can't be faked through `--proxy`. Point the host's name at the sim instead: run the sim on port 443 with a certificate for each name (`--tls-name`), give the application a hosts entry for each name that resolves to the sim's address (Compose `extra_hosts`), and make it trust only the sim's CA:

```yaml
# compose.yaml, with compose.net.yaml from the environment's up script below
services:
  vendor-sim:
    image: gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
    user: "${SIM_USER:?set SIM_USER to your user and group ids, such as 1000:1000}"
    command: [/opt/proctor/proctor-sim-http, --routes, /routes/vendor.yaml, --addr, "0.0.0.0:443",
      --tls-name, "api.vendor.example.test,accounts.vendor.example.test,127.0.0.1", --ca-out, /ca/vendor-ca.pem]
    volumes:
      - ./.proctor-sims/proctor-sim-http:/opt/proctor/proctor-sim-http:ro
      - ./proctor/environments/sims:/routes:ro
      - ./.proctor-sims/ca:/ca
    ports: ["127.0.0.1:18443:443"]
  app:
    # the application under test, with its own image and settings
    environment:
      SSL_CERT_FILE: /etc/vendor-ca/vendor-ca.pem
      REQUESTS_CA_BUNDLE: /etc/vendor-ca/vendor-ca.pem
      NODE_EXTRA_CA_CERTS: /etc/vendor-ca/vendor-ca.pem
    volumes: ["./.proctor-sims/ca:/etc/vendor-ca:ro"]
```

```sh
slice=$(((PROCTOR_INSTANCE - 1) * 16))
sim=192.88.99.$((slice + 2))
cat >"$PROCTOR_INSTANCE_DIR/compose.net.yaml" <<YAML
networks:
  vendors: { ipam: { config: [{ subnet: 192.88.99.$slice/28 }] } }
services:
  vendor-sim: { networks: { vendors: { ipv4_address: $sim } } }
  app:
    networks: [default, vendors]
    extra_hosts: ['api.vendor.example.test:$sim', 'accounts.vendor.example.test:$sim']
YAML
SIM_USER="$(id -u):$(id -g)"
export SIM_USER
docker compose --project-name "$PROCTOR_INSTANCE_NAME" --file "$PWD/compose.yaml" \
  --file "$PROCTOR_INSTANCE_DIR/compose.net.yaml" up --detach --wait
```

- Each instance's network is its own `/28` of `192.88.99.0/24`, an address range a guard against private addresses allows ([SSRF-guarded clients](#ssrf-guarded-clients)): `192.88.99.0/28` for instance 1 and `192.88.99.16/28` for instance 2, with Docker taking the slice's first host address for the gateway and the sim the second. The block holds 16 slices, so instance 17 has none. `extra_hosts` points each name at the sim, and Docker writes it into the container's `/etc/hosts`. Every route matches its own name with `host`, as in [Fixed HTTPS hosts](#fixed-https-hosts), and the stub driver reads the sim on `https://127.0.0.1:18443`, the name `--tls-name` ends with, with the CA as `ca_bundle`.
- `/etc/hosts` reaches a client that resolves through the C library, Go's resolver, Python, Java, `curl` and Node.js's `dns.lookup`, which `http` and `fetch` use, but not one that asks a DNS server itself, such as Node.js's `dns.resolve` or a client with DNS over HTTPS: give such a client a network alias for each name on the sim's network instead (`vendors: { ipv4_address: $sim, aliases: [api.vendor.example.test] }`), which Docker's DNS server answers.
- The sim listens on 443 as a user without privileges, since Docker (20.10 and later) lets a container's users bind any port. Its certificate holds only the `--tls-name` names, so a client that sends it another name fails the handshake (curl exits 60) instead of reaching a route by mistake.
- A client that trusts only the sim's CA fails its handshake with any real host it reaches (curl exits 60), so a host left out of `extra_hosts` shows as a TLS error, not as a call to the real service. `SSL_CERT_FILE` replaces the roots of OpenSSL, `curl`, Go and Python's `ssl`, and `REQUESTS_CA_BUNDLE` those of Python's `requests`; `NODE_EXTRA_CA_CERTS` only adds the CA to Node.js's own roots, so TLS doesn't stop a Node.js client from reaching a real host that `extra_hosts` leaves out: list every host it calls, and check with `stub.received` that each call reached the sim. A client with its own pinned key or certificate can't be faked this way and needs a test-only setting.
- A restarted sim makes a new CA valid for 30 days ([HTTP fakes](#http-fakes)), so mount its folder, as above, and start the sim before the application reads the file.
