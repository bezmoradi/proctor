# Driver reference

## http

- `http.request`: `method` (`GET`, `HEAD`, `OPTIONS`, `POST`, `PUT`, `PATCH`, `DELETE`), `path`, `query`, `headers`, a body, `trace` (true sends a fresh sampled `traceparent`), `timing` (true adds `duration_ms`, see [Response time](#response-time)), `host` and `replay_cookie` (see [Host names and cookies](#host-names-and-cookies)), and optionally `as` or `on` for a cookie jar; fact `status`, `headers`, `header_lists` (each value list split at commas), `set_cookies` (see [Host names and cookies](#host-names-and-cookies)), `body` or `body_text`, `body_truncated`, and `body_invalid`, why a body that looks or claims to be JSON wasn't read as JSON, with `trace: true` `trace_id`, and with `timing: true` `duration_ms`. Binding `base_url`, `user_agent` (required), `ready_path`, `virtual_hosts`, `ca_bundle`, `headers` and `secret_headers` (see [The http binding](#the-http-binding)).
- http limits: a response body over 10 MiB is ERROR `response_too_large`; redirects aren't followed, proxies are ignored and compression is off; a `HEAD` step asserts only status and headers; specifications can't set `Host`, `User-Agent`, `Authorization`, `Proxy-Authorization`, `Cookie`, `Content-Length`, `Transfer-Encoding` or `Connection`; a path with `?`, `#`, `\`, a space, a control character, `%2F`, `%5C` or a `.` or `..` segment is refused; a header name with capital letters in an `expect` or `save` path is refused, since facts hold them in lower case (HTTP-08); `set-cookie` is redacted.

The driver reads a response body by what it holds, not by its `Content-Type`: a body that parses as JSON is `$.body`, whatever type it claims, and any other body is `$.body_text`. So a JSON error sent as `text/plain` is `$.body`, with no `$.body_text`, and a text answer such as `42` or `true` is the JSON number or boolean. To check the type an answer claims, assert `$.headers.content-type`.

A body that claims to be JSON but isn't valid JSON, or has a duplicate key, is kept as `$.body_text` with the reason in `$.body_invalid`, and every assertion on a `$.body` path then fails, `absent` and `never` included (HTTP-10).

A 2xx step must assert something besides its status (EXE-03). For a response without a body, such as a `DELETE` answering 204, assert that the body is absent with both paths, `absent: ["$.body", "$.body_text"]`: a JSON body is `$.body` and any other is `$.body_text`, so the pair fails on any body. Either path alone as the only other assertion is refused, since `absent: [$.body]` passes a text body. A 304 needs only its status, like every 3xx.

When an `equal` on `$.status` fails, the report shows the response's top-level `error` and `message`, or the start of the body, scrubbed and within `report.excerpt_bytes` (`response` in the JSON report). Progress lines name a table's row as `<table>/<case>`, with `tables[<n>]` for a table without an `id`.

An http request sends at most one body: `body` (JSON), `body_text` (text as written), or one of three forms for bytes that aren't JSON or text (HTTP-14):

```yaml
- { method: POST, path: /api/images, headers: { Content-Type: image/png }, body_base64: iVBORw0KGgoA//4A }
- { method: POST, path: /api/catalog/import, headers: { Content-Type: application/gzip }, body_fill: { bytes: 314572800, pattern: x } }
- { method: POST, path: /api/catalog/import, headers: { Content-Type: application/gzip }, body_file: fixtures/malicious-catalog.tar.gz }
```

- `body_base64` is standard base64 with `=` padding; spaces and line breaks are ignored, so a long value can be a YAML block. Validation refuses invalid base64, an empty body and more than 8 MiB.
- `body_fill` repeats a pattern of 1 to 64 bytes, `pattern` as text or `pattern_base64` for any bytes, to exactly `bytes`. The driver streams it, so a 1 GiB fill never sits in memory, and hashes it for the report while the request is sent; when the answer arrives but the hash isn't done by the step's deadline, the step is ERROR `timeout` and the driver keeps running.
- `body_file` is a file inside `proctor/`, named relative to it, of 1 byte to 8 MiB. Its path can't be absolute, hold `..` or `${...}`, or end in `.yaml` or `.yml`, and neither the file nor a folder above it can be a symbolic link, even one that stays inside `proctor/` (INT-13). Proctor reads it from the commit or working tree it validates, records its sha256 in the report's `provenance.sha256`, reads it again before the step and refuses the step, sending nothing, if its bytes changed since validation.

These three need a `Content-Type` in `headers`. Every body is bounded by `max_body_bytes` in the http driver's policy (16 MiB when absent, at most 1 GiB); validation refuses one of these three over it, and a `body` or `body_text` over it is ERROR when sent, since its size is known only once values are inserted:

```yaml
drivers:
  http:
    official: http
    policy: { max_body_bytes: 314572800 }
```

The client sets `Content-Length` to the body's true length, so a route that refuses a large `Content-Length` before reading can be checked; specifications still can't set it. The report shows these bodies as their size and sha256 (with the file's path or the fill's pattern), never their bytes. `proctor diff` lists a raised `max_body_bytes` as `max_body_bytes_higher`, a step whose `body_file` now holds other bytes as a `body_file` change with both hashes, and a long `body_base64` as its size and sha256.

The http driver counts GET, HEAD and OPTIONS as reads and every other method as a write. An API whose reads are POSTs can declare those POST requests in the http driver's policy in `proctor.yaml` (HTTP-11):

```yaml
drivers:
  http:
    official: http
    policy:
      reads:
        - { method: POST, path: /api/search }
        - { method: POST, path: /api/quote }
```

A step whose method and path, as written in the specification, equal an entry is a read: it can be the state check after a write, `eventually`, `consistently` and `never` can poll it, HTTP-09 applies to it, and it can't carry `no_state_check`. Entries take only method POST (PUT, PATCH and DELETE change state, so they can't be declared reads) and a path without a query string; a bad entry fails `validate` and `run` with exit 3. `proctor diff` lists each added entry as a `read_declared` weakening. Without `reads`, every request is judged by its method.

An API that puts the operation in the body, such as JSON-RPC or GraphQL on one path, declares only its reading operations by giving an entry a `body`:

```yaml
policy:
  reads:
    - { method: POST, path: /mcp, body: { method: tools/list } }
    - { method: POST, path: /graphql, body: { operationName: ListOrders } }
```

- A step matches an entry with `body` when its own `body` (JSON, as written in the specification) holds every field the entry lists, at the same place, with an equal value; it may hold other fields too. A field is text, a number (compared by value), `true`, `false`, `null` or an object of fields matched the same way; a list isn't matched, so name the fields inside it that pick the operation. A step value that holds `${...}` never equals an entry's value, and a `body_text` or a raw body never matches, so those steps stay writes.
- An entry is only as exact as the fields it names: with `{ operationName: ListOrders }`, a step that sends that name with a mutation in `query` is a read too, so for GraphQL match `query` itself when the operation name doesn't decide what runs.
- Several entries may share a method and path when each has a `body`; an entry without `body` there is refused, since it would match every body. A step whose body matches two entries, or whose body has a field name holding `${...}` while an entry on its path matches by body, is refused (HTTP-11), since which operation it sends then isn't known before it is sent.
- An entry with `body` is used (HTTP-12) by a step that matches it. `proctor diff` lists a policy with such an entry, when it changes, as `driver_policy_changed` with its changed paths, rather than `read_declared`.

A write's state check must read what the write changed (EXE-07): a later read on the same driver of the same path, or of a path above or below it by whole segments (`GET /things/${id}` after `POST /things`), expecting a status that describes the resource (2xx, 3xx, 404, 409, 410, 412 or 423, not 400, 401, 403, 405, 422 or 5xx). A read that shows a write on another path says so with `shows`, on a `reads` entry or, for a GET, in the policy's own `shows` list, writing `{}` where a step's path has `${...}`:

```yaml
policy:
  reads:
    - { method: POST, path: /api/cart, shows: [/api/add-item, /api/remove-item] }
  shows:
    - { path: "/v1/users/{}/messages", acts: [/v1/messages/mark-read] }
```

`proctor diff` lists each added path as a `state_check_declared` weakening.

A POST that deletes or overwrites what it names can be declared in the policy's `destructive` list, so EXE-09 guards it like a DELETE:

```yaml
policy:
  destructive:
    - { method: POST, path: /api/remove-item }
```

Such a request still acts and needs its state check. Its target is its path and its body, so it is fixed unless one of them refers to `${run.id}` or a saved value. Entries take only method POST and a path without a query string, and can't also be in `reads`. `proctor diff` lists an added entry as `destructive_declared` and a removed one as a `destructive_removed` weakening.

A driver whose target is itself a Proctor sim, as in Proctor's own checks, takes `sim_target: true` in its policy, which an authoritative run refuses ([Fakes standing in for the application](#fakes-standing-in-for-the-application)).

Every entry must be used by a step of the listed specifications, or `validate` and `run` fail with exit 3 (HTTP-12), so an entry left behind after a route is renamed can't quietly apply to a route added later on its path. A `reads` or `destructive` entry is used when some step, a table's row included, sends that request. A `shows` path is used when, in one scenario, a read that shows it checks an act on that path: after the act as its state check (not necessarily the first one), or before a destructive act on a fixed target as its guard, with an expectation and an outcome that reads state. Drivers sharing a policy through `policy_from` share its uses.

### Response time

`timing: true` on an `http.request` adds `$.duration_ms` to its fact: the whole milliseconds, rounded down, from just before the request is sent to the last byte of the response body, on the driver's monotonic clock. It includes opening the connection and the TLS handshake when the request needs a new one, sending the request body, the network both ways and the driver's own scheduling, so it is never less than the server's time in whole milliseconds, and on a loaded machine it can be noticeably more. An `at_least` that fails shows that the answer came sooner, such as a timing pad that a path skips; an `at_most` that fails may come from the machine. The value changes on every run, so a transcript of such a step needs a `scrub` rule with `path: $.duration_ms` (see [Approved transcripts](../guides/approvals.md#approved-transcripts)):

```yaml
- id: unknown-email
  do: http.request
  identity: anonymous
  with: { method: POST, path: /api/sign-up, body: { email: "taken-${run.id}@example.test" }, timing: true }
  expect:
    equal: { $.status: 202 }
    at_least: { $.duration_ms: 2000 }
```

A claim or save on `$.duration_ms` without `timing: true` is refused (EXE-03). `http.open` has no `timing`.

### The http binding

```yaml
drivers:
  http:
    base_url: https://api.local.test:8443
    user_agent: proctor-e2e
    ca_bundle: /tmp/env/api-ca.pem
    headers: { Accept-Version: "2" }
    secret_headers: { X-Origin-Verify: origin_secret }
    origin_secret_env: PROCTOR_ORIGIN_SECRET
```

- `ca_bundle` is the absolute path of a PEM file, at most 1 MiB, holding the CA certificates that sign the server's certificate, such as `proctor-sim-http`'s `--ca-out` file. With it, an `https` `base_url` trusts only those certificates, not the system's; without it, the system's. It is refused for an `http` `base_url`, and a file that can't be read, isn't a regular file or holds no certificate is refused (exit 3). TLS 1.2 is the minimum. A certificate the driver doesn't trust is ERROR `unreachable`, naming `ca_bundle`.
- `headers` are sent, as written, on every request, stream and `ready_path` check of the driver, and show in the report's request excerpts. `secret_headers` maps a header name to a key, in lower-case letters, digits and `_`, whose `<key>_env` names the variable that holds the value, which Proctor scrubs from its whole output like every binding `_env` value: the report shows it nowhere, the request excerpt shows `[hidden]`, and a fact that holds it shows `[redacted]`; a fake service's record of a request the application sent that holds it fails the read ([HTTP fakes](#http-fakes)). Use them for what an environment requires of every request, such as an edge or gateway secret, a tenant header or an API version, not for who is calling.
- A step's own header of the same name, in any case, replaces a binding header for that step, such as a wrong edge secret to check that the edge refuses it; a header named in `secret_headers` is still shown as `[hidden]`.
- The binding can't set `Authorization`, `Proxy-Authorization` or `Cookie` (AUTH-02: credentials come from identities, cookies from a jar), `Host` (HTTP-05), `User-Agent` (HTTP-04, use `user_agent`), `Content-Length`, `Transfer-Encoding` or `Connection` (EXE-01), `Content-Type`, which belongs to the step's body, or `traceparent`, which `trace: true` sends. A header given twice in any case, an empty one, one with a line break or control character, more than 32 of them, a `secret_headers` key whose `_env` isn't set, a secret shorter than 4 characters (it couldn't be hidden), and an `_env` key no `secret_headers` entry names are refused (exit 3), the messages naming the variable, never its value.

## Host names and cookies

An application that serves each resource at a host name of its own, such as `http://<id>.localhost:8080`, behind a one-time code exchanged for a cookie, is checked with `host`, `virtual_hosts` and a cookie jar.

```yaml
# binding
drivers:
  http:
    base_url: http://127.0.0.1:8080
    user_agent: proctor-e2e
    virtual_hosts: ['[0-9a-f]{16}\.localhost']
```

```yaml
steps:
  - id: open-box
    do: http.request
    identity: alice
    with: { method: POST, path: /api/boxes }
    expect: { equal: { $.status: 201 }, present: [$.body.url] }
    save:
      box: $.body.id
      code: { from: $.body.url, capture: "[?&]code=([0-9a-f]+)" }
  - id: sign-in
    do: http.request
    as: tab
    with: { method: GET, host: "${box}.localhost", path: /, query: { code: "${code}" } }
    expect: { equal: { $.status: 303 }, present: [$.headers.set-cookie] }
  - id: page
    do: http.request
    on: tab
    with: { method: GET, host: "${box}.localhost", path: / }
    expect: { equal: { $.status: 200 }, contains: { $.body_text: "${box}" } }
```

- `host` names the host the request is for, in lower case, with no scheme, port or path; it may use saved values. It must match one of the binding's `virtual_hosts`, RE2 patterns matched against the whole name, or the step is refused (HTTP-05): at validation when the binding is known and `host` holds no saved value, otherwise when it's sent, with nothing sent. The driver still connects to `base_url`'s address and port, with its scheme and path prefix; only the host name in the request, and for HTTPS the TLS server name the certificate is checked against, change. Without `virtual_hosts`, a step with `host` is refused, and a specification still can't set the `Host` header.
- `http.open` takes `host` too.
- A request's target for EXE-07 and EXE-09 includes its `host`: a read on another host doesn't check a write's state, and a `host` from `${run.id}` or a saved value makes the target scoped to the run. The policy's `reads` and `destructive` entries are matched by method and path, whatever the host. A `shows` entry matches a GET without `host` unless it gives `host` too, written like a step's with `{}` for a reference, such as `{ host: "{}.localhost", path: /, acts: [/api/boxes] }`.
- `as: <name>` on an `http.request` opens a cookie jar for the rest of the scenario: the request is sent with no cookies, and the jar keeps what its response sets. A later `http.request` with `on: <name>` sends the cookies the jar holds for its URL, by the usual cookie rules (domain, path, expiry; a `Secure` cookie only over HTTPS, or, as browsers do, to `localhost`, a name ending in `.localhost` or a loopback address such as `127.0.0.1` over plain HTTP too), and keeps what its response sets. The jar is closed with the scenario, so no cookie carries into another scenario. `as` and `on` stay optional on `http.request`, can't be used together, and `http.frames` and `http.open` don't take a jar.
- Specifications still can't set `Cookie` (AUTH-02) or read a cookie's value: `set-cookie` is redacted in facts, and the `Cookie` header the jar sends is hidden in the report's request excerpt.
- `replay_cookie: { name: <cookie>, back: <n> }` on an `http.request` with `on: <jar>` sends a value the jar held earlier, to check that a rotated or signed-out cookie is refused, such as a refresh token used again after rotation. The jar remembers, for each cookie name, the last 8 values that a response replaced or removed; `back: 1`, the default, is the newest of them, `back: 2` the one before, up to 8. The request carries the jar's cookies for its URL with that one's value swapped in, or added when the jar no longer holds it, and its response's cookies aren't kept, so the jar still holds what the application last set, as for a second client that copied the old cookie. The value never leaves the driver: only a value the application set in this jar during the scenario can be sent, and the specification never sees or writes it.

```yaml
- id: refresh
  do: http.request
  identity: anonymous
  on: browser
  with: { method: POST, path: /api/auth/refresh }
  expect: { equal: { $.status: 200 } }
- id: reuse-old-token
  do: http.request
  identity: anonymous
  on: browser
  with: { method: POST, path: /api/auth/refresh, replay_cookie: { name: refresh_token } }
  expect: { equal: { $.status: 401, $.body.error: session_revoked } }
```

- A `replay_cookie` name that isn't a cookie name, holds `${...}`, or a `back` outside 1 to 8 is refused (exit 3, EXE-01). Without `on`, with `as`, when the jar holds no earlier value that far back, or when it holds two cookies of that name for the URL (different paths or domains), the step is ERROR `invalid_request` and nothing is sent.
- A response that sets cookies has `$.set_cookies`, one entry per cookie in the order sent, with its `name`, `host_only` (no `Domain`), `secure`, `http_only` and `partitioned`, and, when given, `domain`, `path`, `expires` (as written), `max_age` (0 for a zero or negative one) and `same_site` (`Strict`, `Lax`, `None`, or `unrecognized`). It never holds the value, so `equal: { "$.set_cookies[0].http_only": true, "$.set_cookies[0].same_site": Strict, "$.set_cookies[0].host_only": true }` checks how a cookie is set without exposing it. A `Set-Cookie` line the driver can't read as a cookie isn't listed. `http.open` has it too. Approved transcripts of responses that set cookies gain this field, so approve them again.

## Streams

`http.open` and `http.frames` read a response that stays open, newline-delimited JSON (NDJSON) or server-sent events (SSE), the way `ws.connect` and `ws.messages` read a WebSocket (HTTP-15):

```yaml
steps:
  - id: open
    do: http.open
    identity: alice
    as: feed
    with: { path: /api/orders/feed }
    expect:
      equal: { $.status: 200, $.open: true, $.format: ndjson }
  - id: hello
    do: http.frames
    on: feed
    eventually: { within: 2s, every: 100ms }
    expect:
      any: { "$.frames": { json.type: hello } }
  - id: no-errors
    do: http.frames
    on: feed
    consistently: { for: 1s, every: 200ms }
    expect:
      none: { "$.frames": { json.type: error } }
      equal: { $.overflow: false }
```

- `http.open` acts and sends GET, or with `method: POST` a POST and a body as a request takes it (`body`, `body_text` or a raw body, HTTP-14), as LLM APIs and MCP Streamable HTTP start a stream; a body on a GET is refused (EXE-01). It sends `path`, `query` and `headers` as a request takes them, the binding's headers and User-Agent and the identity's credential, and returns at the status and headers. `format: ndjson | sse` is optional: without it `text/event-stream` reads as SSE, `application/x-ndjson` and its siblings as NDJSON, and any other 2xx is ERROR naming the Content-Type. A non-2xx answer opens no stream; its fact has `open: false` and the body as a request's.
- `http.frames` answers at once with every frame since the stream opened: `count`, `frames`, `closed` and `close_reason`, `overflow` and `overflow_reason`, `body_text` (the first 1 MiB as received) with `body_truncated`, and for SSE `retry`. An NDJSON frame is a line, with `text` and `json` (or `json_invalid`); blank keep-alive lines aren't frames. An SSE frame is an event, with `event`, `data` (its `data:` lines joined with a newline), `id` and `json`; comments aren't frames. Wait for frames with `eventually`, `consistently` or `never`.
- The first 10,000 frames, 8 MiB of them and 1 MiB per frame are kept, each frame counting the larger of its size and its size in the fact, as for `ws.messages` below, so an `http.frames` answer always fits the driver protocol's 16 MiB message. Past a limit, or when the stream ends inside a frame, `overflow` is true and every claim on `$.frames` or `$.count` but `any` and `present` fails, naming the reason, since a frame left out could hold what `none` rules out. The same holds for `ws.messages`, which keeps the first 10,000 frames and 12 MiB of them, each frame counting the larger of its size and its size in the fact: a JSON frame is written twice there, as `text` and `json`, and JSON writes `<`, `>`, `&` and control characters in six bytes each, so a `ws.messages` answer always fits the driver protocol's 16 MiB message.
- `http.frames`, `ws.messages`, `redis.messages`, `kafka.messages`, `ses.sent`, `stub.received`, `notebook.received`, `otel.spans`, `otel.logs` and `browser.page` report what has arrived so far. `eventually` on one of them with only `none`, `absent`, `excludes`, `at_most`, a zero `count` or `length`, `equal` to false, 0 or an empty value, or `differs` from anything else is refused (exit 3, TIME-14): it would pass at the first sample, before anything arrived. Use `consistently` or `never`, or add a claim that waits, such as `equal: { $.closed: true }` or `length: { $.traces: 1 }`.
- The stream is closed at the end of the scenario, passed, failed or errored. A value at a sensitive path in a frame (`json.api_token`) is scrubbed from the frame's `text`, `body_text` and the excerpt too.

## ws

- `ws.connect` (with `as`): `path`, `query`, `headers`, `subprotocols`, `auth` (where the credential goes: `subprotocol`, the default, `query:<name>` or `header:<name>`) and `no_origin`; fact `connected`, `status`, `subprotocol`, `headers`, `body_text`, `body_truncated`. `ws.send` (with `on`) takes exactly one of `json` and `text`; fact `sent`. `ws.messages` (with `on`): `count`, `messages` (`type` `text` or `binary`, `text`, `json`), `closed`, `close_code`, `close_reason` and `overflow`, set past 10,000 frames or 12 MiB (see [Streams](#streams)). Binding `base_url` (`ws`, `wss`, `http` or `https`), `origin` (sent as `Origin` unless `no_origin`), `ready_path` and `ca_bundle`, as in [The http binding](#the-http-binding) but refused unless `base_url` is `wss` or `https` (feature `ws.ca_bundle`); policy `sim_target` ([Fakes standing in for the application](#fakes-standing-in-for-the-application)). A connection always speaks HTTP/1.1, which a WebSocket handshake needs.

## Browser checks

- `browser.open` (with `as`): `path`, `query`, `auth` (`header`, the default, as `Authorization`, `header:<name>` or `cookie:<name>`), `clock` (`install`); fact `url`, `status`, `title`. `browser.fill` (with `on`): `selector`, `value`; fact `filled`. `browser.click` (with `on`): `selector`, `wait_for` (a selector, or a path starting with `/`); fact `url`, `title`, `navigated`, `status`, `wait_for_met` (with `wait_for`). `browser.page` (with `on`): `selectors` and `counts`, together at most 100 names (`^[a-z][a-z0-9_]{0,62}$`) of selectors; fact `url`, `title`, `selectors.<name>` (`count`, 0 or 1, `text`, `text_truncated`, `visible`, `attributes`), `counts.<name>`, `console_errors` (`source` `console`, `exception` or `log`, `text`, `url`), `failed_requests` (`url`, `method`, `type`, `status`, 0 when none, `error`, `blocked`), `overflow`, `overflow_reason`. `browser.navigate` (with `on`): `path` and `query`, or `reload: true`; fact `url`, `status`, `title`. `browser.authenticator` (with `on`): `transport`, `resident_key`, `user_verification`, `user_verified`, `presence`, `credential` (`user_handle`, `rp_id`); fact those settings and `credential_id`. `browser.credentials` (with `on`): fact `count`, `credentials` (`credential_id`, `rp_id`, `resident`, `sign_count`, `user_handle`, `user_handle_text`, `user_name`, `user_display_name`). `browser.storage` (with `on`): fact `origin`, `local_storage`, `session_storage`, `cookies` (`name`, `domain`, `path`, `secure`, `http_only`, `same_site`, `expires`, `session`, `partitioned`). `browser.clock` (with `on`): `advance` or `set`; fact `now`, `fired`. Binding `base_url`, `chrome_path` or `remote_url`, `ready_path`; policy `origins` and `sim_target` ([Fakes standing in for the application](#fakes-standing-in-for-the-application)). See [Browser checks](#browser-checks).

The `browser` driver checks a page the way a user sees it, in headless Chrome or Chromium driven over the DevTools protocol. It uses a Chrome or Chromium on `PATH` or in the usual places (`/Applications/Google Chrome.app` on macOS, `/usr/bin/google-chrome` or `/usr/bin/chromium` on Linux), the binding's `chrome_path`, or the browser at the binding's `remote_url`, a DevTools address such as `http://chrome:9222` in the compose file. Declare it as `web: { official: browser }`, and give it `base_url` (and optionally `ready_path`) in the binding:

```yaml
steps:
  - id: open
    do: web.open
    identity: anonymous
    as: page
    with: { path: /signup }
    expect: { equal: { $.status: 200, $.title: Sign up } }
  - id: name
    do: web.fill
    on: page
    with: { selector: "#name", value: "Ada ${run.id}" }
    expect: { equal: { $.filled: true } }
  - id: submit
    do: web.click
    on: page
    with: { selector: "button[type=submit]", wait_for: "#thanks" }
    expect: { equal: { $.wait_for_met: true, $.navigated: true, $.status: 200 } }
  - id: saved
    do: db.query
    with: { connection: app, query: "select count(*) as n from users where name = $1", args: ["Ada ${run.id}"] }
    expect: { equal: { "$.rows[0].n": 1 } }
  - id: thanks
    do: web.page
    on: page
    with: { selectors: { thanks: "#thanks" } }
    expect: { equal: { $.selectors.thanks.text: "Thanks, Ada ${run.id}", $.selectors.thanks.visible: true } }
```

- `browser.open`, `browser.fill` and `browser.click` act on `page/<path>`, the path `open` was given (`page/signup` above, with `{}` for a `${...}`). `open` and `fill` change nothing on the server, so they need no state check and refuse `no_state_check` (EXE-07). A `click` does need one: `browser.page` reads the browser, not the application, so it never counts as a state check, and a click's state check is a read on another driver through a relation, such as `{ act: { driver: web, target: page/signup }, shows: [{ driver: db, target: app }] }`, or `no_state_check` with the reason, for a click that changes nothing on the server. TIME-14 applies to `browser.page` (see [Streams](#streams)).
- Each `open` gets its own tab in its own browser context, so handles share no cookies or storage. An identity's credential goes to `base_url`'s origin only: in the `Authorization` header by default (`Bearer <token>`), or `auth: header:<name>` or `auth: cookie:<name>` (an HTTP-only cookie for `base_url`'s host, which a browser sends to every port of that host). A bad `path` or query name is refused (BROWSER-01), and so is a bad `auth` or one without an identity (BROWSER-02).
- `fill` waits until its selector picks one visible element ([One element per selector](#one-element-per-selector)), clears it and types the value as text input, then fires `change`; a select or a date, time, color or range input gets the value set directly, with `input` and `change`. It clears and sets a value through the element's own value setter, as a user's edit would, so a field a framework such as React controls takes the new value; a second `fill` of a field replaces what the first typed. It refuses buttons, checkboxes, radios and file inputs (click those), and a value over 1 MiB or with a control character other than a tab or a line break (BROWSER-05). `filled` says whether the field then holds exactly the value. `${secret.<name>}` and `${fill(N)}` may be used in a `fill` value, and nowhere else in a browser step's `with` (HTTP-02).
- `click` waits until its selector picks one visible element and clicks its center. `wait_for` waits for a CSS selector to be visible, or, starting with `/`, for the page's path under `base_url` to be that path. A selector already visible before the click is met at once. A path the page is already on is met only once the page has navigated, to a new document or through its history, and is back on it, so a round trip such as a sign-in redirect that ends where it started isn't met before it begins.
- A click with `wait_for` must expect `$.wait_for_met: true` in `expect.equal`, and only such a click may claim it (BROWSER-04, which also refuses an empty or bad `wait_for`). A `fill`'s or a click's waits end 1 s before the step's timeout, or a fifth of the timeout before it when that is shorter, to leave time to answer; when `wait_for` isn't met by then, the answer has `wait_for_met: false` and the step FAILs, so a defect that keeps an element or a page from appearing fails the scenario, and kills a mutant, instead of being ERROR. To check that something doesn't appear, read it with `browser.page` and `never`. A click or `fill` whose own element never becomes visible is ERROR `timeout`, and so is a page that doesn't finish loading. Without `wait_for`, a click that starts loading a page waits for that load. `navigated` says whether the main frame loaded a new document, and `status` is that document's status.
- Each answer's response excerpt shows the page as it was: its URL, title, the first 1 KiB of its visible text with runs of white space folded, and the number of console errors and failed requests with the last of each. An ERROR because an element never became visible or went away carries the same in its message, with the text cut at 300 bytes. The driver hides the step's credential in both, and the run scrubs every secret it knows from the report.
- The page may load only `base_url`'s origin and the policy's `origins` (`policy: { origins: [https://cdn.example.com] }`; a bad or repeated one exits 3, BROWSER-06). Every other request, a WebSocket and a new window included, is blocked and listed in `failed_requests` with `blocked: true`. A launched browser reaches the network only through the driver's network gate, which refuses other hosts and ports; a page that doesn't load through it is ERROR `unreachable`, with a message saying what the gate refused or couldn't connect to. With `remote_url` the requests are stopped in the browser, and a WebSocket to another origin can't be stopped, so it is listed with `blocked: false`.
- `localhost`, and a name ending in `.localhost`, works as `base_url`'s host or an origin's, as WebAuthn and other secure-context checks over plain HTTP need: a launched browser's gate connects to it on `127.0.0.1`, then `::1`. It is still another origin than `http://127.0.0.1` on the same port, as in the browser, so list both when the page uses both. Downloads are refused, and dialogs are dismissed (an alert or a beforeunload is accepted).
- `failed_requests` also lists requests that answered 4xx or 5xx, or failed (the browser's own `/favicon.ico` request is left out). `console_errors` lists `console.error` and failed `console.assert` calls, uncaught exceptions and the browser's error messages, such as a CORS refusal. Both grow for the life of the handle and keep the first 1,000 entries.
- `text` is the element's visible text (`innerText`), cut at 64 KiB with `text_truncated: true`, and a claim on a cut `text` fails (HTTP-13); an attribute value is cut at 4 KiB. A step names at most 100 selectors under `selectors` and `counts` together, each name matching `^[a-z][a-z0-9_]{0,62}$` (BROWSER-03). A cut, or a list past 1,000 entries, sets `overflow` with `overflow_reason`.
- Every page is 1280 by 800 CSS pixels at a device scale factor of 1, in a launched browser and a `remote_url` one alike, so an application shows the same layout in both.
- Readiness waits until the browser has started or answers at `remote_url`, opens and closes one page to check that it can (once for each browser it starts or connects to), and then GETs `ready_path` when one is set. A page left open by a step that failed is closed in the background, so the step's answer isn't held up.
- Each ready attempt answers within 3 s, but starting the browser and opening that first page carry on between attempts instead of starting over, so on a slow or heavily loaded machine they have all of `--ready-timeout` to finish. Until the page opens, the attempt says how long it has been opening and, when an earlier try failed, why; a failed try starts again on the next attempt.
- A launched browser runs headless with a new profile, a folder `proctor-browser-profile-*` in `TMPDIR`, and in the driver's process group, which Proctor kills when the driver ends (on Unix), so no browser outlives the run. When the driver shuts down, it closes the browser, kills it if it hasn't exited within about a second, and removes the profile, all within the 2 s Proctor waits for a driver to exit. A keeper, a copy of the driver that only waits (`proctor-driver-browser -profile-keeper <folder>` in `ps`), removes the profile once the driver has ended, however it ends, such as when Proctor kills it, trying for up to 10 s. With `remote_url`, the driver opens and closes its own browser contexts and leaves the browser running; point it at a browser kept for testing, never at one with your own profile.

### Role and text selectors

Every place that takes a selector, `fill`'s and `click`'s `selector`, `click`'s `wait_for` and `page`'s `selectors`, takes a CSS selector or one of these (feature `browser.role_text_selectors`):

- `role=<role>` matches elements by their ARIA role, as the browser's accessibility tree computes it, explicit or implicit: `role=button` matches a `<button>`, an `<input type=submit>` and a `<div role="button">`. `role=<role>[name="<name>"]` also needs that accessible name, from `aria-label`, `aria-labelledby`, a `<label>` or the element's text, with runs of white space folded and the case kept, such as `role=button[name="Log out"]` or `role=textbox[name="Email"]`. Write a `"` or `\` in the name as `\"` or `\\`. The role is in lower case, and nothing but `[name="..."]` may follow it. Elements the accessibility tree leaves out, such as hidden ones and those under `aria-hidden="true"`, don't match, and shadow DOM is searched.
- `text=<text>` matches the innermost visible elements whose visible text (`innerText`, white space folded) contains the text, in any case; `text="<text>"` matches only text that equals it exactly. `text=saved` matches a `<p>Draft saved at 10:02</p>`, `text="Save draft"` only an element whose whole text is `Save draft`. Hidden elements, and text inside shadow DOM, an `<input>`'s value or a `<script>`, don't match.

A malformed role or text selector, such as `role=Button` or `text=` with nothing after it, is refused (BROWSER-03, BROWSER-04 for `wait_for`). Each of them, like a CSS selector, must pick one element ([One element per selector](#one-element-per-selector)).

```yaml
- id: log-out
  do: web.click
  on: page
  with: { selector: 'role=button[name="Log out"]', wait_for: 'text="Signed out"' }
  no_state_check: signing out is checked by the next request
  expect: { equal: { $.wait_for_met: true } }
```

### One element per selector

A browser step never chooses among several elements for you. `fill`'s and `click`'s `selector`, `click`'s `wait_for` and each of `page`'s `selectors` must match exactly one element when the step acts or reads, so a page that gains a second match, such as a new button with the same name earlier in the page, makes the step ERROR instead of acting on, or reading, the wrong one (feature `browser.strict_selectors`):

- A selector that matches several elements is ERROR `query_error` at once, without waiting. The message says how many matched and shows the first three, each with its tag, `id`, classes and visible text, or its `aria-label`, `placeholder`, `name` or `title` when it has no text, and `(hidden)` when it isn't visible, with the step's credential hidden. A CSS selector counts hidden matches too; `role=` and `text=` match only what the accessibility tree or the visible text shows.
- `<selector> >> nth=<index>` picks one of several matches: 0 is the first in document order (in the accessibility tree's order for `role=`), 1 the second and -1 the last, from -9999 to 9999, as in `li >> nth=0`, `role=button[name="Save"] >> nth=-1` or `text=Remove >> nth=2`. Only `nth=` may follow `>>`, at the end (BROWSER-03, BROWSER-04 for `wait_for`); write text that holds `>>` as `text="..."`.
- The waits stay as they were: a `fill`, `click` or `wait_for` whose selector matches nothing yet, or whose element isn't visible yet, waits for it, and so does an `nth` past the matches. When it never comes, a `fill` or `click` is ERROR `timeout`, with a message saying whether nothing matched, `nth` picked nothing or the element stayed hidden, and a `wait_for` answers `wait_for_met: false`.
- Each of `page`'s `selectors` reads one element: `count` is 1 when the selector picks its element and 0 when it picks none, and `text`, `visible` and `attributes` are that element's. To count a list, or to check that every match is gone, name the selector under `counts` instead: it counts every match, never reads one, and takes no `nth` (BROWSER-03). Under `eventually`, a sample in which one of `selectors` matches several elements ends the step ERROR, as any driver error does.

```yaml
- id: cart
  do: web.page
  on: page
  with:
    selectors: { total: "#total", newest: "tbody tr >> nth=-1" }
    counts: { rows: "tbody tr", errors: ".error" }
  expect: { equal: { $.counts.rows: 3, $.counts.errors: 0, $.selectors.total.text: "Total: 30", $.selectors.newest.text: "Socks 10" } }
```

### Navigating a handle

`browser.navigate` loads another page in the same handle, so the page keeps its cookies, local and session storage, its virtual authenticator and its fake clock, which a second `open`, a new browser context, loses (feature `browser.navigate`). `path` and `query` follow the rules of `open`'s, so the page stays under `base_url` (BROWSER-01), and `reload: true` loads the current page again. It takes exactly one of `path` and `reload` (BROWSER-01), and answers as `open` does once the page has loaded. Like `open`, it changes nothing on the server, so it needs no state check and refuses `no_state_check` (EXE-07); the identity's credential stays as `open` set it.

### Passkeys

Without an authenticator, a page's `navigator.credentials.create` or `get` waits for a user who never comes. `browser.authenticator` adds a virtual authenticator to the handle's page, which answers WebAuthn registrations and sign-ins at once (feature `browser.authenticator`):

- `transport` is `internal`, the default, `usb`, `nfc`, `ble` or `hybrid`. `resident_key` (discoverable credentials), `user_verification` (the authenticator can verify its user), `user_verified` (verification succeeds) and `presence` (the user is taken to touch it at once) each default to `true`. `user_verified: false` makes a sign-in that needs verification fail, and `presence: false` makes every ceremony wait for a touch that never comes, as a user who walks away does.
- `credential: { user_handle: <text> }` puts a discoverable credential in it first, with a new random key, for the relying party `rp_id`, by default `base_url`'s host; `user_handle` is at most 64 bytes, and the credential needs `resident_key: true` (BROWSER-07). The answer's `credential_id` is its ID in base64url. The application has never seen the key, so the credential is for checking what the page does with a passkey its server doesn't know.
- A handle has at most one authenticator; a second `browser.authenticator` on it is ERROR `invalid_request`. The authenticator lasts as long as the handle, across `navigate` and reloads. Add it before the step that makes the page ask: a page that asks as it loads, such as conditional mediation for autofill, asks again after `navigate` with `reload: true`.
- `browser.credentials` reads the credentials it holds, never their private keys: `credential_id` and `user_handle` in base64url, `user_handle_text` when the handle is UTF-8 text, `rp_id`, `resident`, `sign_count`, which grows with each sign-in, and `user_name` and `user_display_name` when the browser gives them. On a handle without an authenticator it is ERROR `invalid_request`.
- `browser.authenticator` changes nothing on the server, so it needs no state check and refuses `no_state_check` (EXE-07). Like `browser.page`, `browser.credentials` reads the browser, so it never counts as a state check.

```yaml
- id: authenticator
  do: web.authenticator
  on: page
  expect: { equal: { $.transport: internal, $.user_verified: true } }
- id: register
  do: web.click
  on: page
  with: { selector: 'role=button[name="Add a passkey"]', wait_for: 'text=Passkey added' }
  expect: { equal: { $.wait_for_met: true } }
- id: in-the-authenticator
  do: web.credentials
  on: page
  expect: { equal: { $.count: 1, "$.credentials[0].rp_id": localhost } }
- id: on-the-server
  do: db.query
  with: { connection: app, query: "select count(*) as n from passkeys where rp_id = 'localhost'" }
  expect: { equal: { "$.rows[0].n": 1 } }
```

### Storage and cookies

`browser.storage` reads what the handle's page keeps in the browser (feature `browser.storage`): `origin`, the current page's origin, `local_storage` and `session_storage`, each an object of that origin's keys and their values, and `cookies`, every cookie the handle holds, sorted by domain, path and name, with `name`, `domain`, `path`, `secure`, `http_only`, `session`, `partitioned`, and, when set, `same_site` (`Strict`, `Lax` or `None`) and `expires` (RFC 3339, in UTC). A cookie's value is never read, so `excludes: { $.local_storage: "${secret.password}" }` and `equal: { "$.cookies[?@.name=='session'].http_only": true }` check how the page keeps data without exposing it.

- After every read, Proctor searches `local_storage` and `session_storage`, keys included, for every credential and secret it knows, as for [telemetry](#telemetry): one there FAILs the step with reason `secret_in_storage`, since every script the page runs can read it. The driver also hides the step's credential in the values, as in page text.
- Local and session storage together are read up to 8 MiB, and cookies up to 1,000; past either, the step is ERROR `unreadable_response`.
- `browser.storage` reads the browser, so it never counts as a state check.

### Fake clock

`clock: install` on `browser.open` replaces the page's clock before any of its scripts runs, so a timer of minutes or hours, such as a silent token refresh 13 minutes after sign-in, can be reached without waiting (feature `browser.clock`). `Date`, `Date.now()`, `performance.now()`, `setTimeout`, `setInterval` and their `clear` functions then follow the fake clock, which runs at real speed from the real time until moved. `browser.clock` moves it on the handle:

- `advance: <duration>`, such as `13m` or `1h30m`, more than 0 and at most 8784h, moves the clock forward and runs, in order, each timer that comes due, once: an interval runs once and then keeps its period from the new time. The answer's `fired` counts them.
- `set: <time>`, an RFC 3339 time such as `2030-01-01T00:00:00Z`, makes `Date` read that time from now on, forward or back, and runs no timer; a timer keeps the delay it has left.
- `now` is the page's `Date` afterwards, RFC 3339 in UTC with milliseconds. Exactly one of `advance` and `set` is given, a duration or time it can't read is refused (BROWSER-08), and `browser.clock` on a handle opened without `clock: install` is ERROR `invalid_request`.
- The clock covers the page and its same-origin frames, and keeps its time across `navigate` and reloads; a new page starts its timers afresh. It doesn't cover workers, `requestAnimationFrame`, CSS animations, other origins' frames or the server, which keep real time, so what a fired timer starts, such as a request, runs at real speed: read its effect with `eventually`.
- A timer the clock fires may change state on the server, as a token refresh does, so `browser.clock`, like `click`, needs a state check or `no_state_check`.

```yaml
- id: open
  do: web.open
  identity: anonymous
  as: page
  with: { path: /, clock: install }
  expect: { equal: { $.status: 200 } }
- id: thirteen-minutes-later
  do: web.clock
  on: page
  with: { advance: 13m }
  no_state_check: the refreshed token lives only in the page, which the next step reads
  expect: { at_least: { $.fired: 1 } }
- id: refreshed
  do: web.page
  on: page
  with: { selectors: { toast: 'text="Session refreshed"' } }
  eventually: { within: 5s, every: 100ms }
  expect: { equal: { $.selectors.toast.count: 1 } }
```

### Browser screenshots

`proctor run --browser-screenshots <folder>` saves a PNG of the page when a browser step on a page fails or errors (feature `run.browser_screenshots`), so you can see what the page showed. It is off by default.

- A step on a page is one with `on`, or a `browser.open` with `as` whose page loaded; an `open` that is ERROR has no page. After the step's result is known, Proctor asks the driver for the page's 1280 by 800 viewport as the step left it, and writes it to `<folder>/<run id>-<scenario>[-<case>][-<phase>]-<step>.png` (the phase when it isn't `steps`, `fixtures` for a fixture; `-2`, `-3` and on when the name is taken), with mode 0600.
- The step's `evidence.screenshot` in the report holds the file's path, and the terminal prints it on a `screenshot:` line under the step. When no screenshot could be taken, such as when the driver had stopped, `evidence.screenshot_error` says why; either way the step's result stays as it was.
- The folder must be outside the repository, a real folder of your own that no other user can read or write; it is created with mode 0700 when its parent exists. It works in every local run: with `--binding`, and with an environment, `--instances` or `--instance`. An authoritative run and its rehearsal refuse it (MODE-08).
- A screenshot isn't redacted: it shows whatever the page showed, including values the run typed, such as a `${secret...}` in a `fill`, and the application's data ([What Proctor doesn't guarantee](../security-model.md#what-it-doesnt-guarantee)). Keep the folder to yourself and delete it when you are done.

## PostgreSQL checks

- `postgres.query`: `connection`, `query`, `args`; fact `row_count`, `rows`. Policy `connections: { <name>: { schemas, objects, timeout } }`, with `objects` required and names lower-case and unquoted, and `timeout` (default 5s, at most 1m; DB-08 refuses another) the most a query call on the connection takes, connecting included; binding `<name>_dsn_env`. Sessions run with `application_name=proctor` and `default_transaction_read_only=on`; connecting times out after 5 s; `timeout` is the deadline of a step without a `timeout` of its own, and validation refuses a step `timeout` longer than it (exit 3, TIME-13), since the driver cancels the statement 250 ms before the deadline anyway; values read as [PostgreSQL values](#postgresql-values) says; the role check also refuses `MAINTAIN` on PostgreSQL 17 and later.

A database check runs one parameterized, read-only query. `query` is one statement starting with `SELECT`, `WITH`, `TABLE` or `VALUES`, possibly after `(`; validation refuses another, a second statement after `;`, an `INSERT`, `UPDATE`, `DELETE`, `MERGE` or `INTO` anywhere in it, a locking clause such as `FOR UPDATE` or `FOR SHARE`, and a string, quoted name or comment that never ends (exit 3, DB-09). It reads strings, `$$` strings, quoted names and comments as PostgreSQL does, so a word inside one doesn't count; a column named `update` is written `"update"`. The read-only session and the role check below still stop anything this misses. More than 10,000 rows is ERROR `unsupported_result`, and values that come to more than 12 MiB are ERROR `response_too_large`: select fewer columns or rows, or `left(column, 100)` or `length(column)` of a long value. A query reports a target for each declared object it names, `<connection>/<object>` with the object as the policy writes it, so it counts as an act's state check only through a relation that names that object or the whole connection (see [Database targets](#database-targets)).

An unqualified object, such as `runs`, is looked up in the connection's `schemas`, which become the session's `search_path`, so a connection that lists unqualified objects lists their schemas too, such as `schemas: [public]` (DB-03 refuses one with no `schemas`).

Before using the verification role, Proctor checks that the role can only read the objects `proctor.yaml` declares and owns no object at all, types, domains, large objects, extensions and the other catalog objects included (DB-04). A declared unqualified object that isn't in `schemas` but exists in another schema fails it with one message naming where it is, such as `declared object runs isn't in the connection's schemas (work) … it exists as public.runs`, rather than as a missing object beside an undeclared one.

### PostgreSQL values

A value reads as JSON, the same with or without `args` (feature `postgres.arrays` for arrays):

| Column type | In the fact |
|---|---|
| `smallint`, `integer`, `bigint`, `oid`, `real`, `double precision`, `numeric` | A number, a `numeric` with its scale; `NaN`, `Infinity` and `-Infinity` read as text |
| `boolean` | `true` or `false` |
| `json`, `jsonb` | The JSON value |
| An array of any type, such as `text[]`, `integer[]`, an enum's array or a two-dimensional `integer[][]` | A list, each element read as its type reads, `NULL` as `null`, a quoted element as its text, and a multidimensional array as lists of lists; the bounds of an array that doesn't start at 1 are dropped |
| `bytea`, or an array of it | Refused, ERROR `unsupported_result`; select `encode(column, 'hex')` instead |
| `NULL` | `null` |
| Any other type, such as `text`, `uuid`, `timestamptz`, `date`, `interval` or an enum | Text as the server writes it |

### Database targets

A postgres, mysql or sqlite query reports `<connection>/<object>` (sqlite `<database>/<object>`) for each object of its connection's `objects` that it names, and a cassandra query `<connection>/<table>` for its table. A relation can then name one table, so a read of `users` doesn't count as the state check of an act that changes `orders`:

```yaml
relations:
  - act: { driver: http, target: /v1/orders }
    shows:
      - { driver: db, target: app/orders }
```

A relation that names the connection, as `{ driver: db, target: app }`, still covers a read of any of its objects, since a read counts when its target lies below a `shows` target. A query names an object when the object's name stands in it as a word or a quoted name, outside strings and comments, compared without regard to case: not right after `AS`, not right before `(`, and, for a declared `schema.name` or `database.table`, not after `.` and another qualifier (in sqlite, not after `.` and anything but `main`). So `SELECT name FROM users WHERE id = $1` reports `app/users`, and a join of `orders` and `users` reports both. The target is what the query names, not proof of what it reads, so a column given the name of a table, as `SELECT 1 orders FROM users`, reports that table too: give columns names of their own. A query that names no declared object reports the connection.

## MySQL checks

- `mysql.query`: `connection`, `query`, `args`; fact `row_count`, `rows`, read as [postgres](#postgresql-checks) reads them. One driver serves MySQL and MariaDB. Policy `connections: { <name>: { objects, timeout } }`, with `objects` required (DB-07), each a `table` in the database the DSN names or a `database.table`, unquoted, of letters, digits, `_` and `$`, and `timeout` (default 5s, at most 1m; DB-08 refuses another) the most a query call on the connection takes, connecting included. There is no `schemas`: MySQL has no search path, and the DSN names the database, which may differ by environment or [instance](../guides/parallel-instances.md). A query's `args` fill its `?` placeholders as a prepared statement's parameters: a whole number goes as an integer, any other number as text. Connecting times out after 5 s; `timeout` is the deadline of a step without a `timeout` of its own, and validation refuses a step `timeout` longer than it (exit 3, TIME-13), since the driver stops the statement 250 ms before the deadline anyway.
- Binding `<name>_dsn_env`, the variable that holds the connection's DSN in the form Go's MySQL driver reads, `user:password@tcp(host:3306)/database` or `user:password@unix(/path/mysqld.sock)/database`, with options such as `?tls=true`; and `<name>_ca_bundle`, the absolute path of a PEM file of at most 1 MiB holding the CA certificates that sign the server's certificate. With `<name>_ca_bundle` the connection uses TLS 1.2 or later and trusts only those certificates; it is refused for a unix socket and beside a `tls` other than `true`. Without it, `tls=true` trusts the system's certificates, and a certificate the driver doesn't trust fails readiness at once, naming `<name>_ca_bundle`. The driver sets `program_name=proctor`, and ignores the DSN's `parseTime`, `loc`, `interpolateParams`, `columnsWithAlias`, `clientFoundRows`, `tinyInt1IsBool`, `connectionAttributes` and `timeout`. MYSQL-01 refuses a DSN that doesn't parse, a URL such as `mysql://…`, a DSN that sets `multiStatements` or `allowAllFiles`, a network other than `tcp` or `unix`, a DSN without a database when an object isn't database-qualified, a bad `<name>_ca_bundle`, a key that names no declared connection, and a connection without a DSN.
- Each session runs `SET SESSION TRANSACTION READ ONLY` and `SET SESSION time_zone = '+00:00'` after it connects, overriding the DSN's variables, and each query runs in a `START TRANSACTION READ ONLY` at READ COMMITTED that is rolled back, under the server's statement limit at the connection's `timeout` or less: `max_execution_time` on MySQL, `max_statement_time` on MariaDB. A query that reaches the limit is ERROR `timeout`, also when the server answers instead of failing, as it does for a `SLEEP()` or `BENCHMARK()` it interrupts (`SLEEP()` gives 1): the driver reads the session's `Max_execution_time_exceeded` (MySQL) or `Max_statement_time_exceeded` (MariaDB) before and after each query, and a query whose count went up, or that took as long as its limit, is ERROR `timeout` whatever it returned. A server without that status, older than MySQL 5.7.8 or MariaDB 10.1, makes each query ERROR `query_error`.
- `query` is one statement starting with `SELECT`, `WITH`, `TABLE` or `VALUES`, possibly after `(`; validation refuses another, such as `SHOW`, `EXPLAIN` or `CALL`, a second statement after `;`, an `INSERT` or `REPLACE` that isn't a call of the string function, an `UPDATE`, `DELETE` or `INTO` anywhere in it, a locking clause (`FOR UPDATE`, `FOR SHARE`, `LOCK IN SHARE MODE`), an executable comment `/*! … */`, whose text the server runs, and a string, quoted name or comment that never ends (exit 3, DB-09). It reads strings, quoted names and `#`, `--` and `/* */` comments as MySQL does, so a word inside one doesn't count. The read-only transaction and the user check below still stop anything this misses, and a table the user can't read is ERROR `query_error` with the server's message.
- More than 10,000 rows is ERROR `unsupported_result`, and values that come to more than 12 MiB are ERROR `response_too_large`: select fewer columns or rows, or `LEFT(column, 100)` or `LENGTH(column)` of a long value. A query reports a target for each declared object it names, as [postgres](#postgresql-checks) does ([Database targets](#database-targets)).

Values read as JSON this way, the same with or without `args`:

| Column type | In the fact |
|---|---|
| `TINYINT` to `BIGINT`, signed or unsigned, and `YEAR` | A number; `BOOLEAN` is `TINYINT(1)` and reads as `0` or `1` |
| `DECIMAL` | A number with the column's digits, such as `12.50` |
| `FLOAT`, `DOUBLE` | A number, a `FLOAT` at single precision, so a stored `1.1` reads as `1.1` |
| `BIT` | A number, the bits read as an unsigned integer |
| `JSON` on MySQL | The JSON value; MariaDB's `JSON` is `LONGTEXT` and reads as text |
| `CHAR`, `VARCHAR`, `TEXT`, `ENUM`, `SET` | Text |
| `DATE`, `DATETIME`, `TIMESTAMP`, `TIME` | Text as the server writes it, such as `2024-01-02 03:04:05.678`, a `TIMESTAMP` in UTC |
| `NULL` | `null` |
| `BINARY`, `VARBINARY`, `BLOB`, `GEOMETRY`, and text that isn't UTF-8 | Refused, ERROR `unsupported_result`; select `HEX(column)` or `TO_BASE64(column)` instead |

Before the first scenario, Proctor checks that the connection's user can only read the objects `proctor.yaml` declares (DB-04), from `SHOW GRANTS FOR CURRENT_USER()` and, on MariaDB, `SHOW GRANTS FOR PUBLIC`. The user may hold `USAGE` and `SELECT` on a declared table or view, or on some of its columns, and nothing else, so the check refuses:

- any other privilege at any level, such as `INSERT`, `UPDATE`, `DELETE`, `CREATE`, `DROP`, `ALTER`, `EXECUTE`, `FILE`, `PROCESS`, `SUPER` or a dynamic privilege such as `SYSTEM_VARIABLES_ADMIN`, `GRANT OPTION` and `PROXY`;
- `SELECT` on `*.*` or on a whole database, which is wider than the declared objects even when they are all its tables, and `SELECT` on a table `proctor.yaml` doesn't declare;
- a role granted to the user, a role active in the session, and MySQL's `mandatory_roles`, since a role's privileges can change without the user's grants changing;
- a session that runs as another account than it logged in as, through a proxy or an anonymous account;
- a declared object that doesn't exist, isn't visible to the user, isn't a table or view, or differs in case on a server whose names are case-sensitive.

A user that passes looks like this:

```sql
CREATE USER 'proctor_reader'@'%' IDENTIFIED BY '<password>';
GRANT SELECT ON app.users TO 'proctor_reader'@'%';
GRANT SELECT ON app.orders TO 'proctor_reader'@'%';
```

## SQLite checks

The `sqlite` driver reads what the application stored in an SQLite database file, such as the row a sign-up wrote, with the same step as a [postgres](#postgresql-checks) check: `sqlite.query` runs one parameterized, read-only query and gives `row_count` and `rows`. It observes and never writes. Its policy names each database by an alias, with the tables and views its checks may read, and the binding gives each alias its file:

```yaml
# proctor/proctor.yaml
drivers:
  db:
    official: sqlite
    policy:
      databases:
        app: { objects: [users, orders], timeout: 10s }
```

```yaml
# the binding
drivers:
  db:
    databases: { app: /tmp/proctor-app/data/app.db }
```

```yaml
- id: stored
  do: db.query
  with:
    database: app
    query: SELECT email, active FROM users WHERE email = ?
    args: ["ada-${run.id}@example.com"]
  expect:
    equal: { $.row_count: 1, "$.rows[0].active": 1 }
```

- `sqlite.query`: `database`, `query`, `args`; fact `row_count`, `rows`. Policy `databases: { <name>: { objects, timeout } }`, with at least one database, each used by a step (SQLITE-01). `objects` is required, each a table or view name, lower-case, unquoted and without a schema (DB-07); SQLite compares names without regard to case. `timeout` (default 5s, at most 1m; DB-08 refuses another) is the most a query call on the database takes, opening the file included, and the deadline of a step without a `timeout` of its own; validation refuses a step `timeout` longer than it (exit 3, TIME-13). A database a step names that the policy doesn't is refused (exit 3, INT-12). `proctor diff` lists a longer `timeout` as `driver_timeout_longer`.
- Binding: `databases: { <name>: <absolute path> }`, a clean absolute path for each database the policy names and no other, such as a file under the instance's folder that `up` writes into the binding ([Parallel instances](../guides/parallel-instances.md#give-each-instance-its-own-state)), and no `<name>_env` keys. `validate --binding` and `run` refuse a file inside the repository, compared as written and with links resolved, since the tested commit could plant there the database a step reads (exit 3, SQLITE-01). Proctor gives the driver the repository; a binding that sets `drivers.<name>.repository` exits 3.
- The driver never creates a database. It opens the file read-only (`SQLITE_OPEN_READONLY`, what the URI's `mode=ro` sets) for each call and closes it after, so a step reads the file as it is then, even one the application has replaced, and sets `PRAGMA query_only=ON`, SQLite's defensive mode and `trusted_schema` off before it prepares the query. A file that isn't there keeps the driver not ready, which Proctor waits for, as for an application that creates its database when it starts; at a step it is ERROR `unreachable` (SQLITE-02).
- When the driver becomes ready it resolves the real path of the file's folder once, which the report's `proof read_only` names, and opens the file in that folder without following any symbolic link (`SQLITE_OPEN_NOFOLLOW`). A file that is a symbolic link, isn't a regular file or has more than one hard link (on Unix), and a folder on the way that is no longer the one the driver resolved, is never read: `validate --binding` and `run` refuse such a file that is already there when the driver starts (exit 3), and one that becomes so later keeps the driver not ready, which stops waiting at once, or makes the step ERROR `query_error` (SQLITE-02).
- The application may hold the file open and write to it while a step reads, in WAL or rollback-journal mode, when both run on one kernel (see [Sharing the file](#sharing-the-file)): a read sees the transactions committed when it starts. In WAL mode the driver uses the `-wal` and `-shm` files beside the database, as every SQLite reader does: SQLite creates them when they aren't there and records its reads in the `-shm` file; the database file itself is never written. A read that waits for a lock, such as while a rollback-journal write commits, waits up to the call's deadline, then is ERROR `timeout`.
- `query` is one statement starting with `SELECT`, `WITH` or `VALUES`; validation refuses another (exit 3, SQLITE-03), and a `${...}` in it (DB-01). Before the statement runs, SQLite's authorizer approves each thing it does: reading a declared table or view, reading the query's own common table expressions, `WITH RECURSIVE` included, calling a function other than `load_extension`, and reading the table-valued functions `json_each`, `json_tree` and `generate_series` (unless the database has a table or view of that name). A CTE that has the name of a table, view or table-valued function the database knows is read as that object, so a CTE named after an undeclared table is refused: rename the CTE. Anything else is ERROR `query_error`, naming what the query would do (SQLITE-03): a table or view the policy doesn't declare, `sqlite_schema` unless declared, a `pragma_*` function, the `temp` schema, a write, `PRAGMA`, `ATTACH` or a transaction. So is a query of more than one statement or none. A read through a view reads the view's tables too, so declare each table a view reads beside the view.
- Values go in `args`, written in the query as `?` (in order), `?N` or `$N` (`$1` as in a postgres check), one way in each query. A text binds as TEXT, a whole number as INTEGER, another number as REAL, a boolean as the INTEGER 1 or 0 and `null` as NULL. A query that takes another number of values than `args` gives, leaves one of `$1` to `$N` unused, or names a parameter (`:name`, `@name`) is ERROR `query_error`. `args` may hold `${run.id}` and saved values, not `${secret...}` or `${fill(N)}` (HTTP-02).
- Each value in `rows` reads by what SQLite stored, not by the column's declared type: INTEGER and REAL as numbers (`Infinity` and `-Infinity` as text), TEXT as text, NULL as `null`, and BLOB as its bytes in standard base64, such as `"AAE="` for the bytes 0 and 1. SQLite has no boolean, date or JSON type, so a boolean reads as 1 or 0, a date as the text or number the application wrote, and JSON as text: compare a field with `json_extract` in the query. Text that isn't UTF-8 is ERROR `unsupported_result` (select `hex(column)` instead), and so are more than 10,000 rows and two columns with one name. Values that come to more than 12 MiB, and a text or blob longer than 64 MiB, SQLite's length limit for the driver's connection, are ERROR `response_too_large`, so is a query SQLite runs out of memory for: select fewer rows, or `substr(column, 1, 100)` or `length(column)` of a long value.
- A query is a verification step, refused in setup (FIX-03), and needs an expectation (EXE-03); it saves values only when it expects exactly one row, each from a column of that row (EXE-02). It reports `<database>/<object>` for each declared object it names ([Database targets](#database-targets)), so it counts as an act's state check through a relation that names that object or the whole database (INT-20).

### Sharing the file

SQLite keeps readers and writers apart with file locks, so the application and the driver must run on one kernel. On Linux, an application in a container that writes the file through a bind mount shares the host's kernel, and works. Under Docker Desktop on macOS the container runs in a virtual machine whose locks never reach the host, so a read while the application writes can take the application's journal for one a crashed writer left: SQLite can't roll it back through a read-only connection, and the step is ERROR `query_error` with `attempt to write a readonly database`, naming this cause. There, run the application on the host for local runs. The same error comes after the application stopped in the middle of a write, until its next open of the file rolls the write back.

For an application in a container on Linux:

- bind-mount a folder under the instance's folder, not the file itself, so the `-wal`, `-shm` and `-journal` files beside the database are shared too, and give the binding the database's path in that folder on the host;
- a non-root image writes as its own uid, such as 65532 in a distroless image, which a folder of mode `0700` owned by you refuses: run the container with your uid and gid, as `id -u` and `id -g` print them (Compose `user: "1000:1000"`), or make the folder writable for its uid;
- the driver needs to read the database and, in WAL mode, to read and write the `-shm` file beside it, so the files must be readable by you.

## MongoDB checks

The `mongodb` driver reads what the application stored in MongoDB: `mongodb.find` reads the documents that match a filter, and `mongodb.count` counts them. Both observe: besides connecting and logging in, the driver sends only `find` (with `getMore` and `killCursors` on its own cursor), the `aggregate` of a `$match` and a `$group` that counts, `ping`, `connectionStatus` and `listDatabases`. Its policy declares each connection with its database and the collections steps may read:

```yaml
drivers:
  mongo:
    official: mongodb
    policy:
      connections:
        app: { database: shop, collections: [orders, users], timeout: 5s }
```

```yaml
- id: order-stored
  do: mongo.find
  with:
    connection: app
    collection: orders
    filter: { number: "${order_number}", status: paid }
    projection: { number: 1, total: 1, created_at: 1 }
  expect:
    equal:
      $.count: 1
      $.documents[0].total['$numberDecimal']: "19.90"
  save: { order_id: "$.documents[0]._id['$oid']" }
- id: one-receipt
  do: mongo.count
  with: { connection: app, collection: receipts, filter: { order_id: { $oid: "${order_id}" } } }
  expect: { equal: { $.count: 1 } }
```

- `filter`, required, is a MongoDB query in [Extended JSON](https://www.mongodb.com/docs/manual/reference/mongodb-extended-json/): `{}` matches every document, query operators such as `$in`, `$gte`, `$elemMatch` and `$expr` work, and a value of another BSON type is written as `{ $oid: "…" }`, `{ $date: "2026-12-01T09:00:00Z" }`, `{ $numberDecimal: "19.90" }` or `{ $numberLong: "…" }`. Only values take `${...}`, never a key, and a reference may stand for a whole value or inside a string, such as `{ $oid: "${order_id}" }`. `$where`, `$function`, `$accumulator` and `$code`, which run JavaScript on the server, are refused anywhere in `filter` or `projection` (exit 3, MONGO-01), and the filter is checked again once values are inserted.
- The driver gets a filter's keys without their order, and sends them sorted. MongoDB matches an embedded document given as a whole value only when its fields come in the same order, so match its fields with dot notation, as `{ "address.city": Berlin }`, rather than `{ address: { city: Berlin, zip: "10115" } }`.
- `projection` chooses the fields `mongodb.find` returns, as MongoDB takes it. `sort` is a list of one-field entries, each `1` or `-1`, such as `[{ created_at: -1 }, { _id: 1 }]`, since a mapping's keys have no order. `limit` is 1 to 1000. None of the three takes `${...}`.
- `mongodb.find`'s fact is `count`, the documents it returned, and `documents`, each in relaxed Extended JSON: a string, boolean, null, array or embedded document as JSON; a 32- or 64-bit integer or a double as a JSON number, and a 64-bit integer exactly; an ObjectId as `{ "$oid": "665f1c2e9b1e8a3d4c5b6a71" }`; a date from 1970 to 9999 as `{ "$date": "2026-11-30T10:00:00.123Z" }` (UTC, with milliseconds when they aren't zero), and another as `{ "$date": { "$numberLong": "<milliseconds>" } }`; a Decimal128 as `{ "$numberDecimal": "19.90" }`, as stored; binary data, a UUID included, as `{ "$binary": { "base64": "AQID", "subType": "00" } }` (subtype `04` for a UUID); and a double that is `NaN` or infinite as `{ "$numberDouble": "NaN" }`. Claim on such a value through its key in brackets, as `$.documents[0]._id['$oid']`. `mongodb.count`'s fact is `count`.
- Without `limit`, more than 1,000 matching documents is ERROR `unsupported_result`; with it, the step returns at most `limit` documents and `count` says how many. Documents that come to more than 8 MiB as Extended JSON are ERROR `unsupported_result` too: read fewer fields with `projection`.
- A `mongodb.find` step can save values only when it expects exactly one document (`expect.equal[$.count]: 1`), from a field of it, as `$.documents[0].<field>`; a `mongodb.count` step can save only `$.count` (EXE-02).
- Both reads are verification steps, refused in setup (FIX-03), and need an expectation (EXE-03). Each reports its target as `collection/<connection>/<collection>`, for a `relations` entry such as `{ driver: mongo, target: collection/app/orders }`. Every declared collection must be read by a step (MONGO-02).
- A collection that doesn't exist reads as empty, as MongoDB reads it, since the application creates a collection when it first writes to it: check the name, since a misspelled one passes every absence claim.
- `timeout` (default 5s, at most 1m; DB-08 refuses another) is the most a call on the connection takes, connecting included. It is the deadline of a step without a `timeout` of its own, and validation refuses a longer step `timeout` (exit 3, TIME-13). The driver gives the server the time that is left as `maxTimeMS`, ending the query 250 ms before the step's deadline.
- Every read goes to the primary with read concern `local`, so it sees each write the primary acknowledged, whatever write concern the application used. A secondary may lag behind, and read concern `majority` hides a write that isn't on most members yet.

The binding gives each connection's URI through the environment, never from YAML:

```yaml
drivers:
  mongo:
    app_uri_env: MONGO_READER_URI
```

The URI (`mongodb://` or `mongodb+srv://`) names the user, as `mongodb://proctor_reader:…@127.0.0.1:27017/shop?authSource=shop`. It may not set `readPreference`, `readPreferenceTags`, `maxStalenessSeconds` or `readConcernLevel`, since the driver sets how it reads; `tlsInsecure`, `tlsAllowInvalidCertificates`, `tlsAllowInvalidHostnames`, `tlsDisableCertificateRevocationCheck` or `tlsDisableOCSPEndpointCheck`; `tlsCAFile`, since the binding's `ca_bundle` gives the CA; or an option the Go driver doesn't know, which it would ignore. `tls=true` connects over TLS (1.2 or later), trusting the system's roots or, with `ca_bundle`, the certificates of an absolute path to a PEM file of at most 1 MiB, for every connection whose URI uses TLS. A bad binding exits 3 (MONGO-04). Connecting and finding a server time out after 5 s.

At the start of a run the driver checks each connection's user (`proof connection <name>: read-only user (MONGO-05)`). It runs `connectionStatus` with `showPrivileges`, and reports `proven` when every privilege the user holds, through every role it inherits, is `find`, `collStats` or `listIndexes` on a declared collection of the connection's database, or `listCollections` or `dbStats` on that database. Any other action, such as `insert`, `update`, `remove`, `createIndex` or `dropCollection`, a read of a collection that isn't declared, every collection of a database (as the built-in `read` role grants), another database, the cluster or any resource, is `failed`, and nothing runs (exit 4). A server that doesn't enforce access control is `failed` too, since nothing would stop the connection from writing: a connection authenticated as no user, or one whose user proves but whose `listDatabases` with `authorizedDatabases: false`, which needs a privilege the user doesn't hold, succeeds. The redis driver reports a user it can't prove `unproven` and goes ahead; the mongodb driver refuses it, as the postgres driver does (DB-04). A user that proves:

```js
use shop
db.createRole({ role: "proctor_reader", roles: [], privileges: [
  { resource: { db: "shop", collection: "orders" }, actions: ["find"] },
  { resource: { db: "shop", collection: "users" }, actions: ["find"] } ] })
db.createUser({ user: "proctor_reader", pwd: passwordPrompt(), roles: ["proctor_reader"] })
```

The ready check sends `ping` to each connection's database.

- `mongodb.find` (`connection`, `collection`, `filter`, `projection`, `sort`, `limit`; fact `count`, `documents`) and `mongodb.count` (`connection`, `collection`, `filter`; fact `count`). Policy `connections: { <name>: { database, collections, timeout } }`, with `database` and `collections` required; binding `<name>_uri_env` and `ca_bundle`. See [MongoDB checks](#mongodb-checks).

## Cassandra checks

The `cassandra` driver reads what the application stored in Apache Cassandra: `cassandra.query` runs one CQL `SELECT` on a table the policy declares and answers with its rows. It never writes. It refuses any other statement before sending it, and before the first scenario it proves that its role can only read the declared tables (DB-04). Its policy names, for each connection, a keyspace and the tables its steps may read:

```yaml
drivers:
  cassandra:
    official: cassandra
    policy:
      connections:
        shop: { keyspace: shop, tables: [users, orders_by_user] }
```

```yaml
- id: stored
  do: cassandra.query
  with:
    connection: shop
    query: SELECT email, tags FROM users WHERE id = ?
    args: ["${user_id}"]
  expect:
    equal:
      $.row_count: 1
      "$.rows[0].email": "ada-${run.id}@example.com"
      "$.rows[0].tags": [admin, beta]
```

- `cassandra.query`: `connection`, `query`, `args`; fact `row_count`, `rows`. Policy `connections: { <name>: { keyspace, tables, timeout, consistency } }`, with `keyspace` and `tables` required: `tables` lists 1 to 200 tables or materialized views of that keyspace (DB-07 refuses none), and the names are lower-case and unquoted, without the keyspace; a keyspace of Cassandra's own, `system` or `system_*`, is refused (CASSANDRA-03). Binding `hosts`, `datacenter`, `username` or `username_env`, `password_env`, `tls` and `ca_bundle` (see [The cassandra binding and role](#the-cassandra-binding-and-role)).
- The query is one `SELECT`, `SELECT DISTINCT` or `SELECT JSON` from one table, written `table` or `<keyspace>.table` with the connection's keyspace, unquoted or in double quotes as Cassandra stores it. Any other statement, such as `INSERT`, `UPDATE`, `DELETE`, `BATCH`, `TRUNCATE` or a schema, role or `USE` statement, and a second statement after `;`, is refused (exit 3, CASSANDRA-01), and so is a table the connection doesn't declare or one in another keyspace (CASSANDRA-02); a keyspace of Cassandra's own, `system` or `system_*`, can't be read at all. The driver reads strings, `$$` strings, quoted names and comments as CQL does, so a `FROM` or `;` inside one doesn't count, and checks the query again before sending it: a query it refuses then is ERROR `invalid_request`, with nothing sent.
- Values go in `args`, one for each `?` in the query (DB-01 counts them), and the query can't hold `${...}` (DB-01). Each value is converted to the type Cassandra expects at its `?`: text for text, ascii and varchar, a uuid or timeuuid, an inet, a date (`2026-01-02`), a time (`15:04:05.123`), a blob (standard base64) and a timestamp (RFC 3339, or a number of milliseconds since 1970); a number, or digits as text, for the integer types, varint, float, double and decimal; `true` or `false` for boolean; and a list of such values for `IN ?` or a list or set column. A `?` of a map, tuple, user-defined type, duration or vector can't be bound, and a value of the wrong type is ERROR `invalid_request`, with nothing read.
- Each declared table must be read by a step of the suite (CASSANDRA-02), so the policy reaches no table the checks don't need.
- A read is sent at the connection's `consistency`, `each_quorum` by default: a majority of the replicas in every data center. Such a read sees what a `QUORUM` write left, since that write holds a majority in at least one data center, and what a `LOCAL_QUORUM` write in any data center left; on one data center it is `QUORUM`. `quorum` and `local_quorum` see those writes only when the cluster has one data center, or, for `local_quorum`, when the application writes in the binding's `datacenter`. `all` waits for every replica, so one node down fails the read. `one`, `local_one`, `two` and `three` can miss a write the application has just made, so a claim that a row is absent could pass on a replica that hasn't seen it. `local_quorum` and `local_one` need the binding's `datacenter` (CASSANDRA-04), and the step's summary names the level.
- `timeout` (default 5s, at most 1m; DB-08 refuses another) is the most a query call on the connection takes, connecting included; it is the deadline of a step without a `timeout` of its own, and validation refuses a step `timeout` longer than it (exit 3, TIME-13), since the driver stops the query 250 ms before the deadline anyway. Connecting times out after 5 s.
- The driver reads 1,000 rows a page and keeps at most 10,000 rows and 12 MiB of them as JSON: more rows is ERROR `unsupported_result`, and more bytes `response_too_large`, so narrow the query with `WHERE` or `LIMIT`. Two columns of the same name are ERROR `unsupported_result`; tell them apart with `AS`.
- `cassandra.query` is a verification step, refused in setup (FIX-03), and needs an expectation (EXE-03); it saves values only when it expects exactly one row (EXE-02). Its target is `<connection>/<table>`, so it counts as an act's state check through a `relations` entry that names the table or the whole connection, such as `{ driver: cassandra, target: shop/users }` or `{ driver: cassandra, target: shop }` ([Database targets](#database-targets)).

### Cassandra values

| CQL type | In the fact |
|---|---|
| `text`, `ascii`, `varchar` | text |
| `tinyint`, `smallint`, `int`, `bigint`, `counter`, `varint` | a number, every digit kept |
| `float`, `double`, `decimal` | a number; a decimal keeps its scale (`19.990`), and `NaN`, `Infinity` and `-Infinity` read as text |
| `boolean` | `true` or `false` |
| `uuid`, `timeuuid` | lower-case text, `123e4567-e89b-12d3-a456-426614174000` |
| `timestamp` | text in UTC with milliseconds, `2026-01-02T03:04:05.678Z`, the form of `${time.now:rfc3339_ms}` |
| `date` | `2026-01-02` |
| `time` | `07:30:00.25`, with a fraction of up to nine digits only when it isn't zero |
| `duration` | `1mo2d3h4m5s6ms`, as CQL writes it, with `-` before a negative one |
| `inet` | `10.0.0.1` |
| `blob` | standard base64 |
| `list`, `set` | an array; a set in the order Cassandra keeps it, sorted |
| `map` | an object, each key as text, so the key `1` of a `map<int, text>` reads as `"1"` |
| `tuple` | an array; a tuple whose elements are all null reads as `null` |
| user-defined type | an object by field name, a field the value lacks as `null` |
| `vector` | an array |

A missing value reads as `null`, and so does an empty collection, which Cassandra stores as no value. A column of another type, such as a custom type, is ERROR `unsupported_result`; cast it with `CAST(... AS text)`.

### The cassandra binding and role

The binding names the cluster and the role. The password comes only from the environment, never from YAML:

```yaml
drivers:
  cassandra:
    hosts: ["127.0.0.1:9042"]
    datacenter: datacenter1
    username: proctor_reader
    password_env: CASSANDRA_PASSWORD
```

`hosts` lists 1 to 16 nodes as `host` or `host:port`, port 9042 by default. `datacenter` sends every read to that data center's nodes. `username`, or `username_env`, and `password_env` are required. `tls: true` connects over TLS 1.2 or later and checks each node's certificate against its host name, trusting the system's roots or, with `ca_bundle`, the certificates of an absolute path to a PEM file of at most 1 MiB. A bad binding exits 3 (CASSANDRA-04).

Before the first scenario the driver checks its role (`proof read-only role (DB-04)`). It reads `LIST ROLES OF` and `LIST ALL PERMISSIONS OF` the role, which include the roles it holds, and the declared keyspaces' tables and materialized views from `system_schema`. The proof is `proven` when no role in that chain is a superuser, every permission is `SELECT` or `DESCRIBE`, and `SELECT` reaches only declared tables: it is granted on a declared table, or on a keyspace whose tables and views are all declared. Otherwise it is `failed` and nothing runs (exit 4), naming each problem: `MODIFY`, `CREATE`, `ALTER`, `DROP`, `AUTHORIZE`, `EXECUTE`, `UNMASK` or `SELECT_MASKED` on any resource; `SELECT` on a table the policy doesn't declare, on a keyspace with such a table, or on all keyspaces; a superuser; and a declared table that doesn't exist. A cluster that lets the driver in without asking for a password (`AllowAllAuthenticator`), or refuses to list permissions (`AllowAllAuthorizer`), lets any client write, so the proof fails there too: the check never goes ahead unproven, as the postgres driver's doesn't. A role that proves:

```sql
CREATE ROLE proctor_reader WITH LOGIN = true AND PASSWORD = '…';
GRANT SELECT ON TABLE shop.users TO proctor_reader;
GRANT SELECT ON TABLE shop.orders_by_user TO proctor_reader;
```

The ready check connects to each connection's keyspace and reads `system.local`. A wrong username or password isn't retried; a keyspace that doesn't exist yet is retried until `--ready-timeout`, so an application that creates its schema as it starts can be waited for. Cassandra caches roles and permissions, for 2 s by default (`roles_validity` and `permissions_validity`), so a grant changed just before the run may show only after that.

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
- Both are destructive (EXE-09). Their target is the table alias and the key, such as `incidents/{"created_at":"2026-01-01T00:00:00Z","id":"incident-1"}`. A key that holds `${run.id}` or a saved value belongs to the run. Any other key is a fixed target, which needs an earlier `dynamodb.get` of the same key on the same table, with an expectation, or a waiver; a `query` guards nothing. A cleanup act on a fixed target is sent after a failure only when its guard passed ([Cleanup](../guides/specifications.md#cleanup)). In setup, each needs a verification step in the set that does the same operation with the same outcome (FIX-08). The values in `set` count as data the step writes (FIX-05); a `delete` writes none.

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

- `ses.sent` (`to`, matched against to, cc and bcc, and `from`, both ignoring case; fact `count`, `emails` with `message_id`, `from`, `to`, `cc`, `bcc`, `reply_to`, `subject`, `text`, `html`, `sent_at`) reads `GET <endpoint>/__proctor/sent`; a 404 isn't retried and an answer over 15 MiB is ERROR. Binding `endpoint`, `ca_bundle`; no policy. `proctor-sim-ses [--addr 127.0.0.1:18193] [--identity SENDER]` answers SESv2 `POST /v2/email/outbound-emails` and `/__proctor/sent`, and keeps the newest 10,000 emails, each with at most 50 recipients and a 40 MiB raw message.

## totp

`totp.code` computes a time-based one-time code (RFC 6238), as an authenticator app does, so a scenario can sign in to an application that asks for one. It is of kind [compute](../concepts.md#acts-observations-and-state-checks): it reaches no system, needs no expectation, and may stand in setup or steps.

```yaml
# proctor/proctor.yaml
secrets: [alice_totp]
drivers:
  totp: { official: totp }
# the binding
secrets:
  alice_totp: { env: ALICE_TOTP_SEED }
drivers:
  totp: {}
# a specification
- id: code
  do: totp.code
  with: { seed: "${secret.alice_totp}" }
  timeout: 35s
  save: { code: $.code }
- id: verify
  do: http.request
  with: { method: POST, path: /mfa/verify, body: { code: "${code}" } }
  expect: { equal: { $.status: 200 } }
```

- Arguments: exactly one of `seed`, the shared secret in base32 (RFC 4648; either case, spaces and `=` padding ignored, at least 80 bits), and `uri`, an `otpauth://totp/` URI that carries it as `secret=` and may set `algorithm` (`SHA1`, `SHA256` or `SHA512`), `digits` (6 to 8) and `period` (1 to 3600 seconds), its other parameters ignored, such as a value an enrolment step saved with `secret: true`. With `seed`, `algorithm`, `digits` and `period` are arguments of their own, written as values; they default to `SHA1`, 6 and 30. Both `seed` and `uri` take a [declared secret](specifications.md#where-a-secret-may-stand), which reaches the driver in the clear and is hidden everywhere Proctor writes; a secret in any other argument is refused (exit 3, AUTH-07).
- Fact: `code` (text, with its leading zeros), `step` (the time step it is for, the Unix time divided by the period) and `waited_ms`. `code` is hidden in the report as a credential is, so saving it needs no `secret: true`.
- A literal `seed` or `uri` is checked during `validate`: one that isn't base32, holds fewer than 80 bits, isn't an `otpauth://totp/` URI (an `otpauth://hotp/` one counts requests, not time), has no `secret` or gives a parameter twice, or asks for another algorithm, digits or period is refused (exit 3, TOTP-01), and so are both or neither of `seed` and `uri`, and `algorithm`, `digits` or `period` beside `uri`. A reference is checked the same way when the step runs (ERROR `invalid_request`, TOTP-01). No message repeats the secret or the URI.
- Each time step's code is handed out at most once per run for each secret and period, since a server may refuse a code used before. A second code for the same secret in the same period waits for the next period to start, so give such a step a `timeout` above the period, such as `timeout: 35s` for 30 s; when the next unused period starts after the step's deadline, the step is ERROR `timeout` at once, saying when it starts, why (this run handed out the code before it, or the binding's `used_until.<name>`, and whether that time is later than now) and the timeout it needs (TOTP-02). A step that waited says why in its summary. A code is never for a period that hasn't started. The memory is the driver's: each [instance](../guides/parallel-instances.md) has its own, and a driver restarted after it overran its deadline or crashed starts empty ([Step timeouts](../guides/specifications.md#step-timeouts)); a code the environment's scripts used before the run counts only through `used_until`.
- Binding: `used_until`, optional, `{ <name>: <Unix time in seconds> }`, with `<name>_env` naming the environment variable that holds that shared secret, in base32 or as an `otpauth://totp/` URI, such as `alice_totp_env: ALICE_TOTP_SEED` beside `used_until: { alice_totp: 1767225600 }` when a setup script used a code of the seed `${secret.alice_totp}` reads. For that secret, given to a step as `seed` or in a `uri` and with any period, the driver hands out only codes of periods that start after the time, so a code the environment's scripts used to set up an account isn't handed out again. A secret no entry names, such as an `otpauth://` URI an enrolment step saved during the run, isn't held back: its first code is the current period's. The driver gets a step's `seed` or `uri` as a value, not where it came from, so it knows the secret by the value `<name>_env` gives. `run` and `validate --binding` refuse (exit 3) an entry without its `<name>_env`, a `<name>_env` without an entry, a value that isn't base32 of at least 80 bits or a valid `otpauth://totp/` URI, and two names for the same secret, in messages that don't repeat the secret. No policy.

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
  with: { function: api, path: /v1/status.json, query: { component: api } }
  expect: { equal: { $.status: 200, $.body.overall_status: operational } }
```

- `lambda.invoke` (act): `function`, an alias from the policy, and `event`, any JSON value, `{}` when left out. Fact `status`, the emulator's HTTP status, and then one of `result`, the JSON value the function returned (a returned string is a JSON string), `result_text`, an answer that isn't JSON, or `error`, with `type` and `message`. Its target is `function/<alias>`, which a later `lambda.url` read of the same function, a read whose policy `shows` names it, or a [relation](specifications.md#state-checks-across-drivers) checks (EXE-07).
- `lambda.url`: `function`, `method` (`GET` by default, `HEAD`, `OPTIONS`, `POST`, `PUT`, `PATCH` or `DELETE`), `path`, `query`, `headers` and at most one of `body` (JSON, sent as text with `content-type: application/json` unless `headers` sets one) and `body_text`. The driver builds the payload version 2.0 event that a Function URL sends: `rawPath`, `rawQueryString`, `queryStringParameters`, `headers` (with `host` `<alias>.lambda-url.localhost`, `x-forwarded-proto: https` and the step's own, a `cookie` header moved to `cookies`), `body`, `isBase64Encoded: false` and a `requestContext` with `http.method`, `http.path`, `requestId` and the time. A step's identity is sent as `authorization` (`Bearer <token>` or the header value), and `headers` can't set it then. Fact `status`, `headers` (names in lower case), `cookies`, `body` or `body_text`, `body_invalid` and `error`, read from the function's answer as a Function URL reads it: an object with `statusCode` gives the status, `headers`, `cookies` and `body` (decoded when `isBase64Encoded`), any other JSON answer is a 200 `application/json` body, and an answer that isn't JSON a 200 `text/plain` one. A body is read by what it holds, as in [http](#http). A function error is a 502 with `error`. `cookies` and a `set-cookie` header are hidden in the report.
- A `lambda.url` with `GET`, `HEAD` or `OPTIONS` reads, and the other methods act; `PUT`, `PATCH` and `DELETE` are destructive (EXE-09). Its target is `function/<alias><path>`, such as `function/api/v1/items/{}`, so a read counts for an act on the same function at that path or one above or below it, or for an invocation of the function. Every `lambda.url` step expects `$.status` (EXE-03), and a read counts as a state check with a 2xx, 3xx, 404, 409, 410, 412 or 423 status. A path must start with `/`, and can't hold `?`, `#`, `\`, a space, a control character or a `.` or `..` segment; header names are written in lower case (LAMBDA-01). A function without `url: true` in the policy can't be called this way (LAMBDA-02).
- A declared secret may stand in an invocation's `event`, and in a `lambda.url`'s `headers`, `body` and `body_text` ([Where a secret may stand](specifications.md#where-a-secret-may-stand)).
- `${fill(N)}` may stand in a `lambda.invoke`'s `event`, in any text at any depth, and in a `lambda.url`'s `headers` values, `body` and `body_text`, and nowhere else in a lambda step's `with` (HTTP-02), so a step can check the size a function accepts. An event over 6 MiB as JSON, the most a synchronous invocation takes, is ERROR `invalid_request` with nothing sent (LAMBDA-01).
- Policy: `functions: { <alias>: { url, shows, timeout } }`, with at least one alias, each lower case. `url: true` lets `lambda.url` call the function. `shows` lists other functions whose invocations a `lambda.url` read of this one shows, such as a status API that reads what a probe wrote, and needs `url: true`. `timeout` is the function's own timeout, a whole number of seconds from 1s to 15m, as its emulator's `AWS_LAMBDA_FUNCTION_TIMEOUT` sets it: a step on the function without a `timeout` of its own waits that long and 2 s more for the answer, and validation refuses a step `timeout` above that (TIME-13). Without it, a step waits `--call-timeout`. A bad policy is refused (LAMBDA-04), and so is an alias no step uses (LAMBDA-03).
- Binding: `functions: { <alias>: { endpoint } }`, one for each alias in the policy, such as `http://127.0.0.1:9001` for an emulator whose port 8080 is published there, or `http://api:8080` when Proctor runs on the emulator's network. No key may end in `_env`.

### Lambda endpoints

The binding names where each function runs, so it is what keeps a run from invoking a real function. An endpoint must be `http://<host>[:<port>]`, with nothing after it, whose host is a loopback address, `localhost`, a name under `.localhost` or `.internal`, such as `host.docker.internal`, or a single-label name, such as a Compose service. Validation with a binding, and `run`, refuse anything else (exit 3, LAMBDA-05), and name an AWS address, such as one under `amazonaws.com`, `amazonaws.com.cn`, `api.aws` or `on.aws`, as one. A name is checked again where it leads: the driver connects only to loopback and private addresses, and before the first scenario reports `proof local_endpoints: proven` when every endpoint's name resolves only to them, or `failed`, which stops the run (`trust_violation`). Link-local addresses, such as the cloud metadata service's, are refused. Proxy settings are ignored and redirects aren't followed.

### Function errors and timeouts

The emulator answers a thrown error, an error at start-up and a runtime that exits as a JSON object with `errorType` and `errorMessage`, with status 200 or 502 and no `X-Amz-Function-Error` header. So an answer is a function error when its status isn't 200, it has that header, or it is an object that holds only `errorType` and `errorMessage` as text and `trace`, `stackTrace`, `requestId` or `cause`: `error.type` is `errorType` and `error.message` is `errorMessage`. A function that returns such an object as its result reads as an error too, which the function itself can't tell apart through the emulator. Other answers that aren't 200 read as type `Unhandled`, with their text, cut at 1 KiB, as the message.

A function that runs past its own timeout is stopped by the emulator, which answers `Task timed out after 3.00 seconds`; the driver reads it as `error.type: Sandbox.Timedout`, with that text as the message. A step whose deadline comes first is ERROR `timeout`, and the function keeps running until it ends or reaches its own timeout.

The emulator runs one invocation at a time and stops working when it gets a second, even after the first step gave up waiting. So the driver sends each function's emulator one invocation at a time: a step whose function is still running an earlier one, its own or an earlier step's, waits for it, and is ERROR `timeout` if its deadline comes first, naming what still runs (LAMBDA-06). Set each function's `timeout` in the policy, and give a step that may wait a `timeout` above it.

### What the emulator doesn't do

- **Qualifiers.** The emulator serves one version of one function, answers only for the name `function` and ignores `Qualifier`, so the driver takes no qualifier or function name: a version check would pass whatever it named.
- **`log_type: Tail`.** The emulator sends no `X-Amz-Log-Result`, so a fact can't hold the function's log. The function writes its log to the container's output instead: send that to the file [`app_logs`](../guides/specifications.md#application-logs) reads, where a line at a failing level fails the scenario and a line holding a credential or secret Proctor knows fails it with `secret_in_app_log`. With `AWS_LAMBDA_LOG_FORMAT=JSON`, a Node.js function's lines are JSON with `level` and `message` (`app_logs.message_field: message`), and a logged error's `message` is an object with `errorType`, `errorMessage` and `stackTrace`, which an `expect_logs` mapping matches by `errorType` and `errorMessage`. Set `app_logs.unparsed: allow`, since the emulator writes its own lines as text.
- **`invocation_type: Event`.** The emulator ignores `X-Amz-Invocation-Type` and answers when the function ends, so an asynchronous invocation can't be made: an act that returned before the function ended would leave the emulator busy for the next step. Invoke the function as the trigger would, with `lambda.invoke`, and check what it did.

## mcp

The mcp driver is a Model Context Protocol client: it opens a session with an MCP server over the Streamable HTTP transport, lists the server's tools, resources and prompts, calls tools and reads resources, so a scenario can check an MCP server, or a gateway in front of MCP servers, as an agent uses it. Its policy declares each tool a step may call and what the tool reads or changes, since the annotations a server gives its tools are hints that a change to the server can make wrong.

```yaml
# proctor/proctor.yaml
drivers:
  notes:
    official: mcp
    policy:
      tools:
        add_note: { kind: act, targets: [notes, resources] }
        list_notes: { kind: observe, targets: [notes] }
        delete_note: { kind: act, targets: [notes], destructive: true }
# the binding
drivers:
  notes:
    base_url: http://127.0.0.1:8080
    user_agent: proctor-e2e
# a specification
- id: connect
  do: notes.connect
  identity: agent
  as: session
  with: { path: /mcp }
  expect: { equal: { $.connected: true, $.server_info.name: notes-server } }
- id: add
  do: notes.call_tool
  on: session
  with: { name: add_note, arguments: { title: "note-${run.id}" } }
  expect: { equal: { $.is_error: false } }
  save: { note: $.json.id }
- id: listed
  do: notes.call_tool
  on: session
  with: { name: list_notes }
  expect:
    equal: { $.is_error: false }
    any: { $.structured.notes: { id: "${note}", title: "note-${run.id}" } }
```

- `mcp.connect` (act, with `as`): `path`, the MCP endpoint below `base_url`, such as `/mcp`, which must start with `/` and can't hold `?`, `#`, `\`, a space, a control character or a `.` or `..` segment; `protocol_version`, the version the driver offers, written as a date (`2025-11-25` by default); and `headers`, sent on every request of the session, which can't set `Authorization`, `Cookie`, `Mcp-Session-Id`, `MCP-Protocol-Version`, `Content-Type`, `Accept`, `Host`, `User-Agent` or a header the HTTP client sets (MCP-01). It sends `initialize`, declaring no client capabilities, then `notifications/initialized`, and keeps the `Mcp-Session-Id` the server gave and the version it answered, which it sends, with the step's identity as `Authorization` (`Bearer <token>`, or the header value), on every later request of the session. Fact `status`, `connected`, `session` (whether the server gave a session id, which isn't shown), `protocol_version`, `server_info`, `capabilities`, `instructions`, `error`, and `body_text` with `body_truncated`. A connect the server refuses, such as with a 401, is a fact with `connected: false` and opens no session, so a later step on it is ERROR `invalid_request`. It changes no state on the server that a scenario checks, so it needs no state check and refuses `no_state_check` ([Validation](specifications.md#validation)). When the scenario ends, the driver ends the session with a `DELETE`.
- Every mcp fact also has `headers`, the response headers of the answer it reports (for `mcp.connect`, the answer to `initialize`; for a list read over several pages, the last page's), each name in lower case mapped to the list of its values in the order the server sent them, as in [http](#http). So a step can check how a server refuses: under MCP's authorization, a 401 carries `WWW-Authenticate` with the `resource_metadata` URL of the server's protected resource metadata, and a 403 on a request whose token lacks a scope carries one with `error="insufficient_scope"`, checked with `expect: { equal: { $.status: 401, $.connected: false }, contains: { "$.headers.www-authenticate[0]": "resource_metadata=" } }`. `mcp-session-id` is left out, since the session id is never shown (`session` says whether the server gave one), and `set-cookie` is redacted; the report and the terminal hide `authorization`, `proxy-authorization` and `cookie` ([Security model](../security-model.md#what-proctor-enforces)) and the headers [`redaction.headers`](configuration.md#configuration-keys) lists. A server's `date` changes every run, so a scenario with a transcript needs a scrub rule for `$.headers.date` ([Approved transcripts](../guides/approvals.md#approved-transcripts)). A path in `expect` or `save` that names a header with capital letters or `mcp-session-id` is refused (MCP-05).
- `mcp.list_tools`, `mcp.list_resources` and `mcp.list_prompts` (observe, with `on`; `meta`): fact `status`, `error`, `count` and `names` (`uris` for resources), and `tools` (`name`, `title`, `description`, `input_schema`, `output_schema`, `annotations`), `resources` (`uri`, `name`, `title`, `description`, `mime_type`, `size`) or `prompts` (`name`, `title`, `description`, `arguments` with `name`, `description` and `required`). The driver follows `nextCursor` for at most 100 pages, so the list is the whole one; a server that still gives a cursor after that is ERROR `response_too_large`. Their targets are `tools`, `resources` and `prompts`.
- `mcp.read_resource` (observe, with `on`): `uri` and `meta`; fact `status`, `error`, `contents` as the server sent them, `text`, their texts joined with line breaks, and `json`, the text parsed when there is one and it is JSON. Its target is `resources`.
- `mcp.call_tool` (with `on`): `name`, `arguments`, an object (`{}` when left out), and `meta`; fact `status`, `error`, `is_error`, `text` (the text content, joined with line breaks), `json` (the text parsed when there is one text content and it is JSON), `content`, `structured` (`structuredContent`) and `meta` (`_meta`). A tool reports its own failure in the result, with `isError`, so a step expects `$.is_error` in `equal`, or in `absent` for an answer with no result, a JSON-RPC error at `$.error`, or a `$.status` other than 200 (EXE-03). The tool's kind, targets and whether it is destructive are the policy's.
- `mcp.request` (with `on`): `method` and `params`, sent as written; fact `status`, `error` and `result`. A read the driver knows observes: `ping`, with no target, and `tools/list`, `resources/list`, `resources/templates/list`, `resources/read`, `prompts/list` and `prompts/get`, on `tools`, `resources` or `prompts`, so a step can get a prompt or read one page of a list with its `cursor`. Any other method must be declared in the policy's `methods`, which gives its kind and targets (MCP-02). `initialize`, `tools/call` and notifications have their own operations or get no answer, so `mcp.request` can't send them (MCP-01).
- `meta` is sent as the request's `_meta`, such as a progress token or a trace id.
- An answer the server gives as a JSON-RPC error is a fact: `error` holds its `code`, `message` and `data`, and the result's fields are absent; otherwise `error` is `null`. An answer that isn't JSON-RPC, such as a 500 in text or a 404 for a session the server ended, gives `status` and `body_text`, cut at 64 KiB (`body_truncated`); a JSON-RPC error in any answer, such as a 400 or 404 with `id: null` as some servers send, is `error` too, but a result counts only in a 200 answer of type `application/json` or `text/event-stream`, as the transport has it. A read that expects an error, `$.is_error: true` or a status other than 200 isn't a state check. A 200 `application/json` answer that isn't the request's, such as one with another `id`, is ERROR `unreadable_response`.
- The server may answer a request with `application/json` or a `text/event-stream`. On a stream, the driver reads events until the request's answer: it keeps up to 1,000 notifications, such as progress or log messages, in `notifications` (`method`, `params`), answers a `ping` the server sends, and declines any other request the server sends, such as `sampling/createMessage` or `elicitation/create`, with error -32601, since it declares no client capabilities; the step's summary names each request it answered. A stream that ends before the answer is ERROR `unreadable_response`, since the driver doesn't resume a stream, and an answer or stream over 10 MiB is ERROR `response_too_large`.
- A tool or method that acts has the policy's targets, and a later read with one of them, or one above or below it in `/` segments, is its state check (EXE-07): a tool or method that observes them, `mcp.list_*` or `mcp.read_resource` for an act whose targets include `tools`, `resources` or `prompts`, or a read on another driver that a [relation](specifications.md#state-checks-across-drivers) names. A tool that observes without `targets` reads `tool/<name>`, and a method `method/<name>`. A destructive tool or method on a fixed target, one whose `name`, `arguments` and `params` hold neither `${run.id}` nor a saved value, needs an earlier read of one of its targets that guards it (EXE-09), and FIX-05 checks the values in `arguments` and `params`.
- A declared secret may stand in `mcp.connect`'s `headers`, `mcp.call_tool`'s `arguments` and `mcp.request`'s `params` ([Where a secret may stand](specifications.md#where-a-secret-may-stand)).
- Policy: `tools` and `methods`, each `{ <name>: { kind, targets, destructive } }`, at most 200 of each. `kind` is `act` or `observe`; an act needs `targets`, and an observe may have them, at most 16, each a name without a space, a control character, `${...}` or an empty `/` segment, such as `notes` or `notes/archive`; only an act can be `destructive`. A tool name is at most 128 characters, without a space or a control character, and `{}` in it stands for a reference in the name a step calls: `"{}_echo"` declares the tool a step calls as `"${server}_echo"`, whose name, with each `${...}` written `{}`, must be a declared name as it is. `methods` can't name a read the driver knows, `initialize`, `tools/call` or a notification. A suite that only connects, lists and reads needs no policy. `sim_target: true` lets `base_url` be a Proctor sim ([Fakes standing in for the application](#fakes-standing-in-for-the-application)). A bad policy is refused (MCP-03), and so are a tool or method a step names that the policy doesn't declare and a declared one no step uses (MCP-02).
- Binding: `base_url`, `http` or `https`, which may hold a path but no user, query or fragment; `user_agent` (required); and `ca_bundle`, as in [The http binding](#the-http-binding). No key may end in `_env`: a credential comes from the step's identity, and a header the server needs beside it from `mcp.connect`'s `headers` (MCP-04). Redirects aren't followed, proxies are ignored and compression is off. The driver is ready once `GET base_url` gets any HTTP answer.
- The driver speaks only the Streamable HTTP transport. It doesn't start a server that speaks stdio: that would run a program, which only the cli driver does, under its policy, `network: none` and `wrapper` ([CLI checks](#cli-checks)); to test one, run it behind a bridge that serves it over Streamable HTTP. It doesn't speak the older HTTP+SSE transport of protocol version 2024-11-05, open the `GET` stream for messages outside a request, or resume a stream.

## grpc

The grpc driver calls an application's gRPC API the way [http](#http) calls an HTTP API. Its policy names the `.proto` files that define the API, inside `proctor/`, and declares each method a step may call and what the method reads or changes, so neither what a call sends nor whether it acts comes from the application under test.

```yaml
# proctor/proctor.yaml
drivers:
  orders:
    official: grpc
    policy:
      proto_root: protos
      protos: [shop/v1/orders.proto, shop/v1/types.proto]
      health: { service: shop.v1.Orders }
      methods:
        shop.v1.Orders/CreateOrder: { kind: act, targets: [orders] }
        shop.v1.Orders/CancelOrder: { kind: act, targets: [orders], destructive: true }
        shop.v1.Orders/GetOrder: { kind: observe, targets: [orders] }
        shop.v1.Catalog/*: { kind: observe, targets: [catalog] }
# the binding
drivers:
  orders:
    target: 127.0.0.1:50051
    plaintext: true
    user_agent: proctor-e2e
# a specification
- id: create
  do: orders.call
  identity: alice
  with:
    service: shop.v1.Orders
    method: CreateOrder
    message: { customer: "c-${run.id}", items: [{ sku: A1, quantity: 2 }] }
  expect:
    equal: { $.code: OK, $.response.customer: "c-${run.id}", $.response.total_cents: "500" }
  save: { order: $.response.id }
- id: read
  do: orders.call
  identity: alice
  with: { service: shop.v1.Orders, method: GetOrder, message: { id: "${order}" } }
  expect:
    equal: { $.code: OK, $.response.id: "${order}", $.response.status: STATUS_OPEN }
- id: missing
  do: orders.call
  identity: alice
  with: { service: shop.v1.Orders, method: GetOrder, message: { id: "none-${run.id}" } }
  expect:
    equal: { $.code: NOT_FOUND, "$.details[0].reason": ORDER_NOT_FOUND }
```

- `grpc.call`: `service`, the fully qualified service name, and `method`, the method's name, both written out, since they decide whether the step reads or acts; `message`, the request as JSON, for a unary or server streaming method (`{}` when left out); `messages`, the list of requests to send in order, for a client or bidirectional streaming method; `metadata`, sent with the call; `max_responses`, from 1 to 1,000 (1,000 when left out), for a method that streams its answers; and `timing` (true adds `duration_ms`, as for [http](#response-time)). A message is read with protojson, as the protos define it: a field may be written by its proto or JSON name, an unknown field or a value of the wrong type is refused (GRPC-01) during `validate`, with each `${...}` standing for a value of the field's type, and again with the values inserted, when the step is an ERROR and nothing is sent.
- Fact `code`, the canonical name of the status code, such as `OK`, `NOT_FOUND` or `UNAUTHENTICATED`; `code_number`, from 0 to 16; `message`, the status message (empty for `OK`); `details`, the status's `google.rpc.Status` details, each written by protojson with its `@type`, such as `type.googleapis.com/google.rpc.ErrorInfo`, when its type is one the protos define or a `google.rpc` error detail, and otherwise as `@type` and `value_base64`; `headers` and `trailers`, the response's metadata, each key mapped to the list of its values, a `-bin` key's values as base64 (`grpc-status-details-bin` is left out, since `details` holds it decoded); and with `timing: true` `duration_ms`. A method that answers once adds `response`, when the code is `OK`; one that streams its answers adds `responses`, `count`, `overflow` and, when it overflowed, `overflow_reason`.
- A response is written by protojson with field names as the proto spells them (`total_cents`), and every field that isn't set written with its default (`0`, `false`, `""`, `[]` or `{}`), so `equal: { $.response.paid: false }` checks a zero value; an unset message field is `null`, and an unset `optional` field or `oneof` member is left out, so `absent` checks that it isn't set. Enums are their names, 64-bit integers are decimal text (`"500"`), `bytes` are base64, and well-known types are written as protojson writes them, such as a `Timestamp` as RFC 3339 text.
- A call that the server answers with an error status is a fact, not an ERROR: every step expects `$.code` (or `$.code_number`) in `equal` (EXE-03), and a step expecting `OK`, except in setup, must also assert what the call answered, such as a field of `$.response` or `$.responses`, a header or a trailer; for an empty message, `equal: { $.response: {} }`. A step with a credential variant expects `UNAUTHENTICATED` or `PERMISSION_DENIED`, gRPC's 401 and 403 (AUTH-06). A path that names a metadata key with capital letters, `$.responses` on a method that answers once and `$.response` on one that streams are refused (GRPC-01).
- A server streaming or bidirectional method's answers are collected until the stream ends, up to `max_responses` and 8 MiB of them as JSON. Past either, the driver keeps what it read, cancels the call, and reports `overflow: true` with `overflow_reason`, `code: CANCELLED` and a `message` saying why; as for [streams](#streams), every claim on `$.responses` or `$.count` but `any` and `present` then fails, while a check on a response that is there, such as `"$.responses[2].id"`, is judged. So the first answers of a stream that never ends, such as a watch, are read with `max_responses` and `equal: { $.code: CANCELLED }`. A bidirectional method gets all of `messages`, then the end of the client's stream, while its answers are read, so a step can't answer a response with a later message.
- An answer of more than 4 MiB, or a response over 8 MiB as JSON, is ERROR `response_too_large`. A call that gets no answer by the step's deadline, which is the call's gRPC deadline, is ERROR `timeout`, and a server that can't be reached, such as one refusing the connection or failing the TLS handshake, ERROR `unreachable`, naming `ca_bundle`, `server_name` or `plaintext` when the cause points to one; a server's own `UNAVAILABLE` or `DEADLINE_EXCEEDED` answer is a fact.
- `${fill(N)}` may stand in `message`, `messages` and `metadata` values, and nowhere else in a grpc step's `with` (HTTP-02), so a step can check the server's size limit. The driver sends a request message of up to 16 MiB, so the server's own limit, 4 MiB by default in gRPC, is what refuses a larger one, and its `RESOURCE_EXHAUSTED` answer is a fact; a message over 16 MiB is ERROR `invalid_request`, with nothing sent (GRPC-01).
- The step's identity is sent as `authorization` metadata (`Bearer <token>`, or the header value), and the report shows it as `[hidden]`. Metadata keys are lower case, as gRPC sends them; a specification can't set `authorization`, `proxy-authorization` or `cookie` (AUTH-02), `user-agent`, a key starting with `grpc-`, or one the client sets (`content-type`, `te`, `host`, `connection`, `transfer-encoding`, `content-length`), and a value must be printable ASCII, except under a key ending in `-bin`, whose value is the base64 of the bytes to send (GRPC-01). A step's key replaces the binding's key of the same name for that step. A declared secret may stand in `metadata`, `message` and `messages` ([Where a secret may stand](specifications.md#where-a-secret-may-stand)).
- A method that acts has the policy's targets, and a later read with one of them, or one above or below it in `/` segments, is its state check (EXE-07): a method that observes them, or a read on another driver that a [relation](specifications.md#state-checks-across-drivers) names. A read is a state check only when it expects `OK`, `NOT_FOUND`, `ALREADY_EXISTS` or `FAILED_PRECONDITION`, the codes that describe the resource. A method that observes without `targets` reads `method/<service>/<method>`. A destructive method on a fixed target, one whose `message`, `messages` and `metadata` hold neither `${run.id}` nor a saved value, needs an earlier read of one of its targets that guards it (EXE-09), and FIX-05 checks the values in `message` and `messages`.
- Policy: `protos`, the `.proto` files to compile, at most 200 and 8 MiB together, as clean paths relative to `proto_root`, a folder relative to `proctor/` (`proctor/` itself when left out), written out rather than through `${...}`. Imports are resolved among the files `protos` names, by their path relative to `proto_root`, so list every file an import reaches, except those the driver has built in: `google/protobuf/*.proto`, `google/api/annotations.proto`, `google/api/http.proto`, `google/rpc/status.proto` and `google/rpc/error_details.proto`. Proctor reads the files from the commit or working tree it validates, records their sha256 in the report's `provenance.sha256`, and passes them to the driver, which compiles them as it starts with a pure-Go compiler; a file that isn't there, protos that don't compile and `proto_files`, the key Proctor passes them in, written in `proctor.yaml` are refused (GRPC-03). `methods` maps `<service>/<method>`, or `<service>/*` for every method of a service that no entry of its own names, to `{ kind, targets, destructive }`, at most 200 entries, written as for [mcp](#mcp)'s tools: `kind` is `act` or `observe`, an act needs `targets`, and only an act can be `destructive`. An entry naming a service or method the protos don't define is refused (GRPC-03), and so are a call on a method no entry declares and an entry no step uses (GRPC-02). `health: { service: <name> }` makes the driver ready once `grpc.health.v1.Health/Check` for that service, or for the whole server with `health: {}`, answers `SERVING`; a server that doesn't serve the health service keeps it not ready, saying so. Without `health`, the driver is ready at once. `sim_target: true` lets `target` be a Proctor sim ([Fakes standing in for the application](#fakes-standing-in-for-the-application)).
- The driver never asks the server to describe its API through gRPC server reflection: the protos under `proctor/` are what review approves, and a server that describes itself would let a change to the application decide what its checks send and expect. Steps are checked against the protos during `validate`, with no server running.
- The driver calls only the methods the protos define, over HTTP/2 with or without TLS. It doesn't fake an upstream gRPC service the application calls; use an [HTTP fake](#http-fakes) only for services the application reaches over HTTP.

### The grpc binding

```yaml
drivers:
  orders:
    target: orders.local.test:8443
    ca_bundle: /tmp/env/orders-ca.pem
    server_name: orders.local.test
    user_agent: proctor-e2e
    metadata: { x-tenant: acme }
    secret_metadata: { x-origin-verify: origin_secret }
    origin_secret_env: PROCTOR_ORIGIN_SECRET
```

- `target` is the server's `<host>:<port>`, such as `127.0.0.1:50051`, `[::1]:50051` or a Compose service name with its port, without a scheme or path; the driver connects to that address as written, with no name-resolver scheme, load balancing or proxy, since proxy settings are ignored, and keeps one connection for the run, reconnecting within a second after the server restarts. `user_agent` is required and starts the `user-agent` the server sees, followed by the gRPC library's own.
- The driver speaks TLS 1.2 or later unless `plaintext: true`, and trusts the system's certificates, or with `ca_bundle` only those of the PEM file it names, as in [The http binding](#the-http-binding). `server_name` is the host name the certificate is checked against, when `target` names the server another way, such as by its IP address. `plaintext: true` sends unencrypted HTTP/2 (h2c) to any host, as an `http://` `base_url` does for http, so a credential crosses the network in the clear: use it only on loopback or a network of the environment's own. `ca_bundle` and `server_name` are refused with it.
- `metadata` is sent, as written, with every call and the health check, and shows in the report's request excerpts; `secret_metadata` maps a key to the name of a `<name>_env` variable that holds its value, which Proctor scrubs from its whole output and the request excerpt shows as `[hidden]`, as `secret_headers` does for http. A key follows a step's rules for metadata, and the binding can't set `authorization` either, since credentials come from identities. A key given twice, an empty value or one gRPC metadata can't carry, more than 32 keys, a `secret_metadata` key whose `_env` isn't set, a secret shorter than 4 characters and an `_env` key no `secret_metadata` entry names are refused (exit 3, GRPC-04).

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

After every sample of `stub.received` or `wsstub.sessions`, Proctor looks in what the application sent, as the sim kept it, for every credential and secret it knows, as it does in [telemetry](#telemetry): each request's `path`, `query`, `headers`, `body` and `body_text`, and each session's `path`, `query`, `headers` and its messages' `text` and `json`. A hit FAILs the step at once with reason `secret_sent_to_fake`, without sampling again, since the service the sim stands for would get it; a request or session is searched in the first scenario that reads it, and a session's later messages in the scenario that reads them, as for [telemetry](#telemetry); the report names the path, such as `$.sessions[0].messages[0].json.token`, and whose value it holds, counting a message's `text` and its `json` as one place, and shows the value only as `[redacted]` (features `stub.secret_scan` and `wsstub.secret_scan`). A value the application is meant to send there, such as the credential of the user it acts for in a header the sim doesn't already hide, belongs under `redact`, which the sim applies before it keeps anything.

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
- Validation refuses a wrong combination of `fail`'s or `respond`'s arguments (STUB-01), `stub.received` in setup (FIX-03), and `${fill(...)}` and `${secret...}` in any of them. `stub.fail` and `stub.respond` act on `routes/<id>` (`routes` for `"*"`) and need a later `stub.received` on the same driver as their state check (EXE-07); TIME-14 applies to `stub.received` (see [Streams](#streams)).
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

A `network: none` cli command can't reach the sim either, since loopback is cut too ([CLI checks](#cli-checks)): use the proxy to see what a command tries, and `network: none` to show that it works without any of it.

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
- An authoritative run, and its rehearsal, refuses a stub, wsstub or grpcstub driver without `routes` and an oidcstub or mailstub driver without `config` before any driver starts (`integrity_violation`, exit 4, SIM-01), naming the key to add: a result for a commit can't rest on a fake that may answer from a file no one reviewed. An authoritative run has one instance, so a file that would hold an instance's ports can be committed with that instance's values. `proctor validate` doesn't know the mode and accepts the driver; rehearse the run ([Rehearsing a run](../guides/ci-github.md#rehearsing-a-run)) to see the refusal before a pull request does. Feature `sim01.authoritative_file_required`.
- `proctor diff` reads a file these keys name as that sim's file, and lists a key removed as `sim_file_unbound` ([Simulator route files](diff.md#simulator-route-files)).

### Fakes standing in for the application

A sim stands in for a service the application calls, never for the application. Before the first scenario, the `browser`, `grpc`, `http`, `mcp` and `ws` drivers each send one `GET /__proctor/routes` to their `base_url`'s origin (`ws://` read as `http://` and `wss://` as `https://`), or a grpc driver's `target`, over HTTP/1.1 and, when that fails, over HTTP/2, since a gRPC server answers only HTTP/2:

- An answer as `proctor-sim-http`, `proctor-sim-ws`, `proctor-sim-oidc`, `proctor-sim-mail` (its control API) or `proctor-sim-grpc` fails `proof not_a_sim` and stops the run (`trust_violation`, exit 4, SIM-02), so a binding or script that points the application's driver at a fake, such as a sim started on the application's port, can't pass. Any other answer, a 404 included, proves it; a request that fails leaves it `unproven`.
- A sim adds `forwarded: true` to its answer when the request carried `Forwarded`, `X-Forwarded-For`, `X-Forwarded-Host`, `X-Forwarded-Proto` or `Via`, as when an application passes paths it doesn't serve on to a faked service; the proof is then `unproven`, since the target may only be forwarding (features `sim_http.forwarded`, `sim_ws.forwarded`, `sim_oidc.forwarded` and `sim_mail.forwarded`, and `sim_grpc` for `proctor-sim-grpc`).
- A program that is itself a sim, as in Proctor's own checks and the [environment example](../../examples/environment/README.md), says so with `sim_target: true` in its driver's policy, and the proof is then `unproven` (features `browser.sim_target`, `grpc.sim_target`, `http.sim_target`, `mcp.sim_target` and `ws.sim_target`). An authoritative run checks the application itself, so it refuses the key (exit 4, SIM-02), and `proctor diff` lists it gained as `sim_target_allowed`.
- The check finds Proctor's own sims only; a fake written by hand doesn't answer as one. `proctor diff` also lists a sim route, added or changed, that could answer what a step sends to the application, as `sim_route_answers_app` ([Simulator route files](diff.md#simulator-route-files)).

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
- `wsstub.sessions` takes `route` and `after` (a number, or a saved `"${mark}"`), both optional. Its fact has `count`, `sessions` (oldest first), `unmatched` (handshakes no route matched after `after`, whatever `route` says), `last_seq`, `overflow` and `overflow_reason`. `overflow` is true when sessions in scope were dropped from the log, when more than 100 are in scope, or when a session in scope has `messages_truncated` or a cut text message; then every claim on `$.sessions` or `$.count` but `any` and `present` fails, naming the reason. TIME-14 applies (see [Streams](#streams)).
- `wsstub.script` acts on `routes/<id>` and needs a later `wsstub.sessions` on the same driver as its state check (EXE-07). `wsstub.sessions` reads `routes/<id>`, or `routes` without `route`, and counts as the state check of a step on the application only through a relation: `{ act: { driver: cli, target: dictate }, shows: [{ driver: stream, target: routes/stream }] }`.

### The WebSocket sim

- `proctor-sim-ws --routes FILE [--addr 127.0.0.1:18195] [--cert FILE --key FILE | --tls-name NAMES --ca-out FILE]` serves the routes and, on the same address, `GET /__proctor/routes`, `GET /__proctor/sessions` (`route`, `after`), `POST /__proctor/scripts`, `DELETE /__proctor/scripts/<id>` and `POST /__proctor/reset`, which clears the sessions and the scripts for scripts between runs (`seq` keeps counting); a route path under `/__proctor/` is refused. It logs one line per handshake and per session end, without headers or messages, exits 2 on any problem with the route file or flags, and on SIGINT or SIGTERM closes each open session with 1001 and stops within 5 s.
- `--tls-name` and `--ca-out`, or `--cert` and `--key`, serve TLS as for `proctor-sim-http` ([HTTP fakes](#http-fakes)): clients connect with `wss://`, and the driver's endpoint is `https://` with the CA as `ca_bundle`, as is a [ws](#ws) driver's `base_url` that connects to the sim itself. A client that calls a fixed `wss://` host reaches the sim through a hosts entry or a network alias for that name, with a certificate `--tls-name` makes for it; `proctor-sim-http --proxy` doesn't pass a WebSocket handshake on ([Fixed HTTPS hosts](#fixed-https-hosts)).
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
- `oidcstub.received` takes `endpoint` (one of the endpoint names above), `client` and `after` (a number, or a saved `"${mark}"`), all optional. Its fact has `count`, `requests` (oldest first), `unmatched` (requests to a path that isn't an endpoint, after `after`), `last_seq`, `overflow` and `overflow_reason`, as `stub.received` has. A request has `seq`, `at`, `endpoint` (`""` when unmatched), `method`, `host`, `path`, `tls`, `query`, `headers` and `form` (each name mapped to the list of its values, header names in lower case), `body_text` for a body that isn't a form, `body_bytes`, `body_truncated`, `client` (the client it named or authenticated as), `user` (the user it logged in or acted for), `status`, `error` (the OAuth error the sim answered or redirected with, `""` for none) and `login` (the id of the login that answered it, `""` for the configuration's own answer). `overflow` is true when requests in scope were dropped from the log, when more than 100 are in scope, or when a body was cut; then every claim on `$.requests` or `$.count` but `any` and `present` fails. TIME-14 applies (see [Streams](#streams)).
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
- `overflow` is true when entries in scope were dropped from the log, when more than 100 are in scope, or when an email's text or HTML was cut at 256 KiB; then every claim on the list or `$.count` but `any` and `present` fails, naming the reason. TIME-14 applies to both reads (see [Streams](#streams)).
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
- Validation refuses a wrong `method`, a wrong combination of `fail`'s arguments, `message` without `method`, a reference in `method`, `code`, `delay`, `times`, `for` or a field name (GRPCSTUB-01), `grpcstub.received` in setup (FIX-03), and `${fill(...)}` and `${secret...}` anywhere. References such as `${run.id}` and saved values may stand in `message` values and a fault's `message`. `grpcstub.fail` acts on `methods/<method>` (`methods` for `"*"`) and needs a later `grpcstub.received` on the same driver as its state check (EXE-07); `grpcstub.received` reads `methods/<method>`, or `methods` without `method`, and counts as the state check of a step on the application only through a relation: `{ act: { driver: http, target: /api/checkout }, shows: [{ driver: payments, target: methods/payments.v1.Payments/Charge }] }`. TIME-14 applies to `grpcstub.received` (see [Streams](#streams)).

### The gRPC sim

- `proctor-sim-grpc --routes FILE [--addr 127.0.0.1:18198] [--cert FILE --key FILE | --tls-name NAMES --ca-out FILE]` serves gRPC and, on the same address, over HTTP/1.1 or HTTP/2, `GET /__proctor/routes` (the route file's sha256, each `.proto` file's as `files`, the routes and every method `protos` define as `methods`), `GET /__proctor/received` (`method`, `message` as JSON, `after`), `GET` and `POST /__proctor/faults`, `DELETE /__proctor/faults/<id>` and `POST /__proctor/reset`, which clears the log and the faults for scripts between runs (`seq` keeps counting). It logs one line per call, with its method, route and code but no metadata or messages, exits 2 on any problem with the route file, its `.proto` files or the flags, and stops within 5 s on SIGINT or SIGTERM.
- Without TLS it serves gRPC over cleartext HTTP/2 with prior knowledge (h2c), as a client that dials with insecure credentials speaks. `--tls-name` and `--ca-out`, or `--cert` and `--key`, serve TLS as for `proctor-sim-http` ([HTTP fakes](#http-fakes)), offering HTTP/2 and HTTP/1.1: the application trusts the CA file and dials the name the certificate holds, and the driver's endpoint is `https://` with the CA as `ca_bundle`. Client certificates aren't supported.
- It serves the standard health service, `grpc.health.v1.Health`, answering `SERVING` for `""` and for each service `protos` define (`NOT_SERVING` while it stops), so a gRPC health client, such as `grpc_health_probe` or a load balancer, sees it ready. Health calls aren't logged and take no fault.
- It answers the unary method `/proctor.sim.v1.Sim/Routes` with a `google.protobuf.StringValue` holding the JSON of `GET /__proctor/routes`, with `forwarded: true` when the call carried `forwarded`, `x-forwarded-for`, `x-forwarded-host`, `x-forwarded-proto` or `via` metadata, so a gRPC client can tell the sim from the application without speaking HTTP ([Fakes standing in for the application](#fakes-standing-in-for-the-application)). It isn't logged and takes no fault.
- The grpcstub driver's binding is `endpoint`, the sim's address as `http://` or `https://`, `ca_bundle`, and `sim_file`, which Proctor sets; its policy is `routes` ([The file a sim serves](#the-file-a-sim-serves)). It is ready when `GET /__proctor/routes` answers as `proctor-sim-grpc`; an endpoint that answers as another sim, such as `proctor-sim-http`, or with 404, or can't be reached as written, isn't retried.
- The sim keeps the newest 10,000 calls and 128 MiB of them, the first 64 KiB of each message's JSON, and answers at most 100 calls (12 MiB) per read. It reads messages of at most 16 MiB, gzip-compressed ones included. A route file holds at most 1,000 routes. Not supported: client-streaming and bidirectional methods, a server-streaming route that waits between messages, answer sequences (for "the first call fails and the retry succeeds", use a fault with `times: 1`), templates that copy the request into the answer, response metadata, server reflection, gRPC-Web, forwarding to a real service, and reloading the route file.

## Home-made fakes

A fake you write yourself, in any language, for a service Proctor has no simulator for, such as an SMS gateway, a payment provider's SOAP API or a device protocol, is checked without a driver of your own: the fake writes down each message the application sends it, one JSON line per message, in a file, its notebook, and the `notebook` driver reads that file with the expectations of any other step. Declare one driver per fake, such as `sms: { official: notebook }` in `proctor.yaml`, and give it the notebook's path in the binding, `sms: { file: <absolute path> }`.

### The notebook format

A notebook is UTF-8 text with one JSON object per line, each line ending in a line feed (JSON Lines, `.jsonl`):

```json
{"at":"2026-12-04T13:33:32.462Z","to":"POST /v1/messages","headers":{"content-type":"application/json"},"body":{"to":"+15550100","text":"Your code is 1234"}}
```

| Key | Required | Value |
|---|---|---|
| `to` | yes | Text, 1 to 4,096 bytes: where the message went, as the fake tells its endpoints apart, such as `POST /v1/messages`, a queue's name or a recipient |
| `at` | no | When the fake got it, as RFC 3339 text with a time zone, such as `2026-12-04T13:33:32.462Z` |
| `from` | no | Text: who sent it, as the fake knows, such as a client id or a sender address |
| `headers` | no | An object mapping each name to a text or a list of texts: the metadata the message carried, such as HTTP headers or gRPC metadata |
| `body` | no | Any JSON value: what the message held, as the parsed value when it was JSON, else as its text |
| `body_base64` | no | Standard base64 with padding, for content that isn't UTF-8 text; not with `body` |
| `meta` | no | An object: anything else the fake notes, such as the status it answered with or whether the credential it got was the expected one |

- Any other key, a key repeated at any depth, text that isn't UTF-8 and a value of the wrong type make the line unreadable, so a typo such as `bdy` can't make a message look bodiless and a `none` claim on the body pass without looking. Put anything else under `meta`. There is no version field.
- The driver reads header names in lower case and each value as a list, as `stub.received` does, so `{"Accept": "a", "accept": ["b"]}` reads as `"accept": ["a", "b"]` and the same specification holds against fakes in languages that keep a header's case and ones that don't.
- The last line is still being written until it ends in a line feed: it isn't read or counted, and the read's `partial_bytes` says how many bytes wait, which shows a fake that forgets the line break. A `\r` before the line feed is dropped, and a blank line is skipped.
- Open the notebook for appending and write each line, line feed included, in one write. A fake that handles messages at once must write one line at a time; two programs never share a notebook.
- Never truncate, rotate or replace a notebook during a run: make it empty before the fake starts, as below. A driver that finds its notebook shorter, replaced or rewritten keeps counting `seq` from where it was, and every read whose scope reaches back before that point has `overflow: true` naming it, since what the old file held after the driver's last read is lost.

### Writing a fake

This fake, in Node.js, answers `POST` requests with 202 and writes each one into the notebook that `SMS_NOTEBOOK` names; one in Python's `http.server`, or any other language, is as short:

```js
const http = require("node:http"), fs = require("node:fs");
const notebook = process.env.SMS_NOTEBOOK;
fs.appendFileSync(notebook, "");
http.createServer((req, res) => {
  let data = "";
  req.on("data", (chunk) => (data += chunk));
  req.on("end", () => {
    fs.appendFileSync(notebook, JSON.stringify({ at: new Date().toISOString(), to: `${req.method} ${req.url}`, headers: req.headers, body: data ? JSON.parse(data) : null }) + "\n");
    res.writeHead(202).end();
  });
}).listen(Number(process.argv[2]), "127.0.0.1");
```

Keep the fake's source under `proctor/environments/`, such as `proctor/environments/fakes/sms.js`, so a change to what it writes is protected and `proctor diff` shows it. An `up` script ([Environments](../guides/environments.md)) makes each instance's notebook, empty, in the instance's folder, starts the fake and gives the driver the path:

```sh
notebook="$(proctor_instance_dir fakes)/sms.jsonl"
: > "$notebook"
sms_port=$(proctor_port 2)
proctor_start sms env SMS_NOTEBOOK="$notebook" node proctor/environments/fakes/sms.js "$sms_port"
proctor_wait_tcp "127.0.0.1:$sms_port" 30 sms
nb=$(proctor_yaml "$notebook")
proctor_write "$PROCTOR_INSTANCE_DIR/binding.yaml" <<YAML
environment: myapp-$PROCTOR_INSTANCE
drivers:
  sms: { file: $nb }
YAML
```

- Each instance needs its own notebook, as above ([Parallel instances](../guides/parallel-instances.md#give-each-instance-its-own-state)): two instances writing one file read each other's messages, and Proctor doesn't check for it.
- Run in a container, the fake writes the notebook through a mounted folder, as the user Proctor runs as (`user:`, as for [Simulators in containers](#simulators-in-containers)). Mount that folder into the fake's container only, never the application's: the driver can't tell who wrote a line, so an application that could write the notebook could write the message a check expects.
- Proctor can't prove which program wrote the notebook either. That the fake records what it gets rests on its source, which review of `proctor/environments/` vouches for.

### Reading a notebook

Every scenario on an instance shares its notebook, so a scenario marks where it starts and reads after the mark, as with the sims:

```yaml
steps:
  - id: mark
    do: sms.received
    expect: { present: [$.last_seq] }
    save: { mark: $.last_seq }
  - id: remind
    do: cli.run
    with: { command: remind, args: ["o-${run.id}"] }
    expect: { equal: { $.exit_code: 0 } }
  - id: texted
    do: sms.received
    with: { to: "POST /v1/messages", after: "${mark}" }
    eventually: { within: 5s, every: 200ms }
    expect:
      equal: { $.count: 1, "$.messages[0].body.to": "+15550100" }
      contains: { "$.messages[0].body.text": "o-${run.id}" }
```

A scenario whose message holds `${run.id}` needs no mark: `with: { to: "POST /v1/messages", text_contains: "o-${run.id}" }`.

- `notebook.received` takes `to` (exact text), `to_matches` (an RE2 pattern the whole `to` must match, written out; not with `to`), `from` (exact text), `text_contains` (keeps a message when a text, number or key under its `from`, `to`, `headers`, `body` or `meta` holds the text, after redaction) and `after` (a number, or a saved `"${mark}"`), all optional. Validation refuses a wrong combination (NOTEBOOK-01), the read in setup (FIX-03), and `${fill(...)}` and `${secret...}`; TIME-14 applies (see [Streams](#streams)).
- Its fact has `count`, `messages` (oldest first), `last_seq` (the last complete line's `seq`, whatever the filters keep; 0 for an empty notebook), `partial_bytes`, `overflow` and `overflow_reason`. A message has `seq`, which is its line number for as long as the notebook is only appended to, and the keys the line has, with `headers` read as above.
- `overflow` is true when more than 100 messages or 12 MiB of them are in scope, when a line in scope is over 1 MiB (listed as `{seq, too_large: true, bytes}`, neither read nor searched for secrets), when the scope reaches back before a truncation or replacement, or when it holds a line an earlier step was ERROR NOTEBOOK-04 for. Then every claim on `$.messages` or `$.count` but `any` and `present` fails, naming the reason.
- A line in scope that breaks the format is ERROR NOTEBOOK-04 (cause `unreadable_response`) in the first step that reads it, naming the notebook, the line and the problem, but no value from the line, which is what the application sent. Lines before `after` aren't parsed, so a broken line written in one scenario doesn't stop a later one that reads after its own mark.
- The read reports `messages` as its target, so it counts as the state check of a step on the application only through a relation: `{ act: { driver: cli, target: remind }, shows: [{ driver: sms, target: messages }] }`.

After every sample, Proctor looks in each message's `from`, `to`, `headers`, `body` and `meta` for every credential and secret it knows, as in [HTTP fakes](#http-fakes): a hit FAILs the step with reason `secret_sent_to_fake`, since the service the fake stands for would get it, and a message is searched in the first scenario that reads it (feature `notebook.secret_scan`). A message no read covers isn't searched. The driver hides, before anything else sees the message, the `headers` the sims hide (`authorization`, `proxy-authorization`, `cookie`, `set-cookie`, `x-auth-token`, `x-subject-token`, `private-token` and `x-api-key`), and each place the policy's `redact` lists, at most 32 paths in a message under `$.from`, `$.to`, `$.headers`, `$.body` or `$.meta`, with indexes and `[*]` but no filters, such as `sms: { official: notebook, policy: { redact: [$.body.card.number] } }`: each value there reads as `[redacted]`. List a place the application is meant to send a credential to, and have the fake check that credential itself and note the result in `meta`, such as `"meta": {"key_ok": true}`. `proctor diff` lists a changed `redact` as `driver_policy_changed`.

### The notebook binding

- The binding's `file` is the notebook's clean absolute path, and `repository`, which Proctor sets; the driver takes no `<key>_env` secrets. `validate --binding` and `run` refuse a missing `file`, a path that isn't clean and absolute, and a notebook inside the repository, compared as written and with links resolved, since the tested commit could commit one that already holds the message a step expects (exit 3, NOTEBOOK-02).
- The notebook must be there when the run starts, or the driver isn't ready, and isn't waited for: a wrong path can't read as a notebook with no messages, where every `none` claim would pass.
- When the driver becomes ready it resolves the notebook's folder once, which the report's `proof rooted_reads: proven` names. Every read walks from the file system's root to that folder one name at a time, and reads only a regular file with one hard link that isn't a symbolic link: anything else is ERROR NOTEBOOK-03, at readiness or in the step.
- A read takes only the bytes written since the last one and the lines in its scope, at most 256 MiB of them; the step's deadline bounds it.

## Telemetry

`proctor-sim-otel` is a local OpenTelemetry receiver, and the `otel` driver reads what it received: `otel.spans` for traces and `otel.logs` for log records. Declare `otel: { official: otel }` under `drivers`, and point both the application's OTLP exporter and the driver's binding `endpoint` at the receiver, such as `http://127.0.0.1:4318`.

`trace: true` on an `http.request` sends a fresh sampled `traceparent` (`00-<random trace id>-<random span id>-01`) and puts its `trace_id` in the fact. Save it and read that trace:

```yaml
- id: call
  do: http.request
  identity: alice
  with: { method: GET, path: /api/v1/orders, query: { customer: "c-${run.id}" }, trace: true }
  expect: { equal: { $.status: 200, $.body.count: 1 } }
  save: { trace: $.trace_id }
- id: one-trace
  do: otel.spans
  with: { trace_id: "${trace}" }
  expect:
    length: { $.traces: 1 }
    unordered: { "$.traces[0].services": [orders-api, orders-worker] }
    equal: { "$.traces[0].root_count": 1 }
  eventually: { within: 10s, every: 250ms }
- id: error-status
  do: otel.spans
  with: { trace_id: "${trace}", kind: server }
  expect:
    any: { $.spans: { status.code: error, "attributes['http.response.status_code']": 500 } }
  eventually: { within: 10s, every: 250ms }
```

- The sampled flag makes a parent-based sampler (the SDK default, `parentbased_always_on`, or `ParentBased(TraceIDRatioBased(…))`) keep the trace whatever its ratio. Validation refuses `trace: true` together with a `traceparent` in `headers`, and `$.trace_id` in `save` or `expect` without `trace: true` (exit 3). Without `trace: true` the request is sent as before.
- Every `otel.*` step must set `trace_id`, or filter on a value that holds `${run.id}` or a saved value (exit 3, OTEL-01): the receiver keeps every scenario's and every run's telemetry, so an unscoped read would match other people's records. `${run.id}` can't be a trace id (it isn't 32 hex characters), so without `trace: true` save a `trace_id` the application returns, or filter on an attribute that holds `${run.id}`.
- Both reads are verification steps, refused in setup (FIX-03), and count as an act's state check only through a `relations` entry (targets `spans` and `logs`). TIME-14 applies to both (see [Streams](#streams)).
- Exporters send in batches, so read with `eventually`. In the test environment set `OTEL_BSP_SCHEDULE_DELAY=200` and `OTEL_BLRP_SCHEDULE_DELAY=200` (the SDK defaults wait up to 5 s for spans and 1 s for logs), `OTEL_TRACES_SAMPLER=parentbased_always_on`, and `OTEL_EXPORTER_OTLP_ENDPOINT=http://<receiver>:4318` with `OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf` or `http/json`. A `none` read straight after the act passes before anything arrived, so assert what must be there first.
- The receiver speaks OTLP/HTTP only. An exporter that uses gRPC sends through a test-only collector ([Exporters that speak gRPC](#exporters-that-speak-grpc)).
- The receiver never resets: start it in the environment's `up` script, and restart it to empty it. Once it refuses anything (a request it can't read, one too large or of another media type, or records past its limits), every later `otel.*` fact has `overflow: true` and an `overflow_reason`, and so does a read matching more than 1,000 records. Then every claim on `$.spans`, `$.logs` or `$.count` but `any` and `present` fails, since a refused record could be the one `none` rules out.
- `excludes` on a list forbids attribute names: `excludes: { $.attribute_keys: [authorization, cookie, password] }`.

After every sample of `otel.spans` or `otel.logs`, Proctor looks in the text of `$.spans` or `$.logs`, keys included, for every credential and secret it knows, of 4 characters or more: each bound identity's token or variant, each declared secret the binding sets, each binding `drivers.<name>.<key>_env` value, used by a step or not, and each value a `secret: true` save captured in an earlier step, whether or not that step passed. A hit FAILs the step at once with reason `secret_in_telemetry`, without sampling again under `eventually`, `consistently` or `never`; the report names the path, such as `$.spans[0].attributes['url.query']`, and whose value it holds, and shows the value only as `[redacted]`. Each record, known by its `seq`, is searched in the first scenario or table case that reads it, and in none after it: a later scenario whose read still returns the record, such as a read without `after`, isn't failed for what an earlier one sent, but a record no scenario read before is searched in the first one that does. A record that grows, such as an open WebSocket session, has what arrived since searched in the scenario that reads it.

### Operations and the receiver

- `otel.spans` (`trace_id`, `service`, `name`, `kind` `unspecified|internal|server|client|producer|consumer`, `status` `unset|ok|error`, `attributes` matched equal with their JSON type, `attribute_contains` text in a text attribute; fact `count`, `spans`, `traces` with `trace_id`, `span_count`, `services`, `root_count` and `error_count` over every received span of the trace, `services`, `attribute_keys`, `overflow`, `overflow_reason`) and `otel.logs` (`trace_id`, `service`, `severity_at_least` `TRACE` to `FATAL`, `body_contains`, `attributes`, `attribute_contains`; fact `count`, `logs`, `services`, `attribute_keys`, `overflow`, `overflow_reason`) read `POST <endpoint>/__proctor/spans` and `/__proctor/logs`. A span has `seq`, `received_at`, `service` (`unknown_service` without `service.name`), `scope`, `resource`, `attributes`, `trace_id`, `span_id`, `parent_span_id` (lower-case hex, `""` for none), `name`, `kind`, `status.code` and `status.message`, `start_time`, `end_time`, `duration_ms`, `events`, `links` and `dropped`; a log record `time`, `observed_time`, `severity_number`, `severity` (from the number, else the text in upper case), `severity_text`, `body` (text, or the JSON value), `trace_id`, `span_id` and `event_name`. Attributes are flattened (`parent.child` for nested maps, integers past ±2^53 as decimal text, bytes as base64); write a dotted key in brackets, `"$.spans[0].attributes['http.route']"`. `attribute_keys` lists the keys over the matched records, resource, event and link attributes included. Ready when `GET /__proctor/stats` answers as `proctor-sim-otel`; a 404, or an answer from something else such as a collector, isn't retried, and an answer over 15 MiB is ERROR. Binding `endpoint`; no policy.
- `proctor-sim-otel [--http 127.0.0.1:4318]` answers OTLP/HTTP `POST /v1/traces`, `/v1/logs` and `/v1/metrics` (metrics are counted and discarded) in `application/x-protobuf` or `application/json`, gzip or not. Any other media type, OTLP/gRPC included, or another encoding is 415, data it can't read 400 with a `google.rpc.Status` (in OTLP/JSON, ids must be hex, not base64), and a request over 64 MiB after decompression 413. It keeps the oldest 100,000 spans, 100,000 log records and 256 MiB of records, and refuses newer ones with a partial success (`rejectedSpans` or `rejectedLogRecords`), which clients don't retry. `GET /__proctor/stats` shows the counts, the refusals since it started and each service's last export.

### Exporters that speak gRPC

An application whose exporter speaks only OTLP/gRPC sends to a collector that passes its traces and logs on to the receiver over OTLP/HTTP. The collector's own image runs this configuration as it is:

```yaml
# proctor/environments/otel-collector.yaml
receivers:
  otlp:
    protocols:
      grpc: { endpoint: "0.0.0.0:4317" }
processors:
  batch: { timeout: 200ms }
exporters:
  otlphttp: { endpoint: "http://otel-sim:4318" }
service:
  pipelines:
    traces: { receivers: [otlp], processors: [batch], exporters: [otlphttp] }
    logs: { receivers: [otlp], processors: [batch], exporters: [otlphttp] }
```

```yaml
# compose.yaml
services:
  otel-sim:
    image: gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
    command: [/opt/proctor/proctor-sim-otel, --http, "0.0.0.0:4318"]
    volumes: ["./.proctor-sims/proctor-sim-otel:/opt/proctor/proctor-sim-otel:ro"]
    ports: ["127.0.0.1:4318:4318"]
  otel-collector:
    image: otel/opentelemetry-collector:0.140.0@sha256:6852803128c97a37fd2bafb989a04a10e3af920737d8eee998eefdfcebc698be
    command: [--config=/etc/otelcol/config.yaml]
    volumes: ["./proctor/environments/otel-collector.yaml:/etc/otelcol/config.yaml:ro"]
```

- Point the application's exporter at `http://otel-collector:4317` with `OTEL_EXPORTER_OTLP_PROTOCOL=grpc`, and the otel driver's binding `endpoint` at `http://127.0.0.1:4318`. [Simulators in containers](#simulators-in-containers) says where `proctor-sim-otel` comes from; a receiver on the host works too, with the collector's exporter pointed at it.
- The batch processor adds up to its `timeout` (200 ms here) to the SDK's own delay, so allow for it in `within`. Metrics need no pipeline: the receiver counts and discards them.
- The images are the ones this recipe was checked with; pin and update them like any image the environment uses.

## Simulators in containers

Each release's linux archives (`proctor-<version>-linux-amd64.tar.gz` and `proctor-<version>-linux-arm64.tar.gz`) hold `proctor-sim-grpc`, `proctor-sim-http`, `proctor-sim-mail`, `proctor-sim-oidc`, `proctor-sim-otel`, `proctor-sim-ses` and `proctor-sim-ws` as static programs, so a sim can run in a container on the application's own network, from a Mac too. A release's `proctor` writes the ones of its own release for the platform Docker runs (Docker Desktop on Apple silicon runs `linux/arm64`), with `proctor-spy`, into an ignored folder such as `.proctor-sims/`:

```sh
proctor kit --sims "linux/$(docker version --format '{{.Server.Arch}}')" .proctor-sims
```

It downloads that release's archive and writes a program only when its SHA-256 is the one the running `proctor` holds, which its release build recorded, so the sims match the `proctor` that reads them and need no other check; nothing is written unless every one matches (exit 2), and the archive itself isn't kept (feature `kit.sims`). Or download and check the archive yourself as [Other ways to install](../guides/install.md#other-ways-to-install) shows. Keep the programs outside the repository's tree or in an ignored folder, and mount the one you need read-only into a small image without a shell:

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
- The same archives hold `proctor-spy`, static too, which goes into the application's container the same way; `proctor kit --sims` writes it, and the recipe below builds it too ([Watching a subprocess](../guides/environments.md#watching-a-subprocess)).
- `docker version --format '{{.Server.Arch}}'` prints the architecture the containers run, `arm64` or `amd64`, whatever the host's own. A build that isn't a release, such as a checkout you changed, has no release to download and holds no checksums to check one with, so `proctor kit --sims` refuses it (exit 2). Cross-build the sim from the source it was built from with Go instead, from your repository's root with `src` set to Proctor's checkout; each sim is a module of its own, and `CGO_ENABLED=0` makes it static:

  ```sh
  arch=$(docker version --format '{{.Server.Arch}}')
  (cd "$src/simulators/http" && CGO_ENABLED=0 GOOS=linux GOARCH="$arch" GOWORK=off go build -trimpath -o "$OLDPWD/.proctor-sims/proctor-sim-http" ./cmd/proctor-sim-http)
  (cd "$src" && CGO_ENABLED=0 GOOS=linux GOARCH="$arch" GOWORK=off go build -trimpath -o "$OLDPWD/.proctor-sims/proctor-spy" ./cmd/proctor-spy)
  ```

  `proctor` doesn't carry the Linux sims itself: that would multiply its size, while the release archive is already the checked, attested way to get them, and `--sims` reads it with the checksums the release build gave `proctor`.

### SSRF-guarded clients

An application that refuses to call private addresses, such as a gateway, a webhook sender or a link previewer, refuses a sim on `127.0.0.1` or on a default Compose network (`172.16.0.0/12` and the like). Give the sim an address such a guard allows: a Compose network in `192.88.99.0/24`, the former 6to4 relay anycast block, which RFC 7526 deprecated and no host should use, with the sim on that network alone. The kit's [`proctor_fake_subnet`](../guides/environments.md#addresses-for-guarded-clients) gives each instance a `/28` of it and its addresses, such as `192.88.99.0/28` with the sim on `192.88.99.2` for instance 1:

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
subnet=$(proctor_fake_subnet)
sim=$(proctor_fake_subnet 1)
hosts=$(proctor_extra_hosts "$sim" api.vendor.example.test accounts.vendor.example.test)
proctor_write "$PWD/compose.net.yaml" <<YAML
networks:
  vendors: { ipam: { config: [{ subnet: $subnet }] } }
services:
  vendor-sim: { networks: { vendors: { ipv4_address: $sim } } }
  app: { networks: [default, vendors], extra_hosts: $hosts }
YAML
SIM_USER="$(id -u):$(id -g)"
export SIM_USER
proctor_compose_up "$PWD/compose.yaml" "$PWD/compose.net.yaml"
```

- [`proctor_fake_subnet`](../guides/environments.md#addresses-for-guarded-clients) gives the network an address range a guard against private addresses allows ([SSRF-guarded clients](#ssrf-guarded-clients)), and `proctor_extra_hosts` prints the `extra_hosts` list, `['api.vendor.example.test:192.88.99.2', 'accounts.vendor.example.test:192.88.99.2']`, which Docker writes into the container's `/etc/hosts`. Every route matches its own name with `host`, as in [Fixed HTTPS hosts](#fixed-https-hosts), and the stub driver reads the sim on `https://127.0.0.1:18443`, the name `--tls-name` ends with, with the CA as `ca_bundle`.
- `/etc/hosts` reaches a client that resolves through the C library, Go's resolver, Python, Java, `curl` and Node.js's `dns.lookup`, which `http` and `fetch` use, but not one that asks a DNS server itself, such as Node.js's `dns.resolve` or a client with DNS over HTTPS: give such a client a network alias for each name on the sim's network instead (`vendors: { ipv4_address: $sim, aliases: [api.vendor.example.test] }`), which Docker's DNS server answers.
- The sim listens on 443 as a user without privileges, since Docker (20.10 and later) lets a container's users bind any port. Its certificate holds only the `--tls-name` names, so a client that sends it another name fails the handshake (curl exits 60) instead of reaching a route by mistake.
- A client that trusts only the sim's CA fails its handshake with any real host it reaches (curl exits 60), so a host left out of `extra_hosts` shows as a TLS error, not as a call to the real service. `SSL_CERT_FILE` replaces the roots of OpenSSL, `curl`, Go and Python's `ssl`, and `REQUESTS_CA_BUNDLE` those of Python's `requests`; `NODE_EXTRA_CA_CERTS` only adds the CA to Node.js's own roots, so TLS doesn't stop a Node.js client from reaching a real host that `extra_hosts` leaves out: list every host it calls, and check with `stub.received` that each call reached the sim. A client with its own pinned key or certificate can't be faked this way and needs a test-only setting.
- A restarted sim makes a new CA valid for 30 days ([HTTP fakes](#http-fakes)), so mount its folder, as above, and start the sim before the application reads the file.

## Docker checks

The `docker` driver reads containers, networks and volumes from Docker's Engine API, with six operations: `container`, `network` and `volume` take a `name`, and `containers`, `networks` and `volumes` take optional `labels` and `has_labels`. Its policy in `proctor.yaml` names the labels that make an object visible:

```yaml
drivers:
  docker:
    official: docker
    policy:
      scope:
        - { label: com.docker.compose.project, value: shop-proctor }
        - { label: com.example-shop.environment, value: shop-proctor }
```

An object is visible when it carries at least one listed label with exactly that value; a value can hold `${instance.name}` or `${instance.index}`, which Proctor fills in before the driver starts, and no other reference ([References](specifications.md#references-and-tables)), and must hold one of them for a run on several [instances](../guides/parallel-instances.md#give-each-instance-its-own-state) (ENV-03). Everything else reads as not found, and a visible object's reference to one outside the scope (a network member, a network, a mounted volume) is shown without its name. The binding names Docker's Unix socket, with no default and no fallback to `DOCKER_HOST`:

```yaml
drivers:
  docker:
    socket: /var/run/docker.sock
```

A fact holds a fixed projection of each object's settings (user, read-only root, capabilities, security options, limits, restart policy, networks with their addresses, mounts, labels as `{ key, value }` lists), and never its environment, command, entrypoint, healthcheck command, log options or host paths. A bind shows only as `source: docker_socket` or `host_path`; it reads `docker_socket` (and the container `docker_socket: true`) when its destination is `/var/run/docker.sock` or `/run/docker.sock`, its source is a Docker socket (Docker Desktop's `/run/host-services/docker.proxy.sock` included) or a folder that holds one, and the rule errs towards `docker_socket`. Each step's `request_excerpt` lists every request it sent, inspects included. The report states `proof read_only: unproven`: Docker has no read-only socket, so the driver limits itself to GET requests on a fixed list of paths, and a run needs the same trust as `docker ps`. `proctor diff` lists a scope entry added or removed as a `docker_scope_widened` or `docker_scope_narrowed` weakening, and an added driver as `driver_added`.

A volume mount reads `source: docker_socket` (and the container `docker_socket: true`) when it's mounted at one of those socket destinations, or when its volume is a `local` bind (`-o type=none -o o=bind -o device=…`) whose device, or the mount's `subpath`, is a socket or a folder that holds one. The driver reads the device only to decide this and never shows it. A container that mounts a volume outside the scope, or a volume whose driver isn't `local`, makes the step ERROR (`unsupported_result`): the driver can't read a volume outside the scope and doesn't know other volume drivers, so it can't tell whether the mount reaches the socket, and guessing `false` could pass a check that should fail. Compose doesn't give the anonymous volumes it creates (an image's `VOLUME`, or a bare `- /path` under `volumes:`) the project label, so give the containers your specifications read named volumes instead.

The socket rule reads only paths, so Docker's socket under another name and destination (`-v /srv/x.sock:/tmp/y.sock`), or bound through a folder DKR-07 doesn't list, such as the home folder, reads `host_path`. The driver can't look at what a source path names: Docker reports only the path, and on Docker Desktop that path is resolved inside Docker's VM, not on the machine running Proctor. A check like "only one container holds Docker's socket" can then pass while another container holds it too, so also assert that a container has no host bind you don't expect:

```yaml
        expect:
          equal: { "$.container.docker_socket": false }
          none: { "$.container.mounts": { source: host_path } }
```

- `docker`: ready when `/_ping` answers `OK` and Docker accepts API 1.44; `labels` takes at most 20 keys, `has_labels` 1 to 20, and both together 39; the policy's `scope` takes at most 16 entries; more than 200 objects in scope is ERROR.

## Compose jobs

The `compose` driver runs a one-shot job, such as a nightly invoice run, an import or a report, as a service of the environment's Docker Compose project, and checks its exit code, its output and, through other drivers, what it changed (feature `compose`). The driver makes the `docker` call itself, so the same specification runs in a local run and in an [authoritative one](../guides/ci-github.md#a-suite-with-one-shot-jobs), where the tested commit chooses only the job's image, which the binding pins, and the arguments its specifications pass. Its policy in `proctor.yaml` declares each job:

```yaml
drivers:
  jobs:
    official: compose
    policy:
      jobs:
        invoices: { service: invoices, kind: act, targets: [invoices], extra_args: 1, timeout: 1m }
```

```yaml
- id: invoices
  do: jobs.run
  with: { job: invoices, args: ["${run.id}"] }
  expect: { equal: { $.exit_code: 3, $.stdout_json.sent: 2, $.stdout_json.failed: 1 } }
```

The binding, which the environment's `up` writes for each instance, names the instance's Compose project, the files `up` started it with, and the variables those files interpolate, and pins the job's image by its ID, the one the build gave:

```yaml
drivers:
  jobs:
    project: shop-proctor-1
    files: [/tmp/proctor-instances/shop-proctor/base-x1y2/proctor/environments/compose.yaml]
    values: { APP_IMAGE: shop:tested, APP_PORT: "20000" }
images:
  invoices: { built_digest: "sha256:<the image ID>" }
```

- A job names a `service` of the Compose files, which may be in a profile of its own (`profiles: [jobs]`) so `up` doesn't start it. Its `kind` is `act`, with `targets` (EXE-07) and optionally `destructive: true` (EXE-09); `observe` is refused (COMPOSE-01), since a job runs the tested image, so what it reports is no check of the application: read what it changed with another driver, which a relation in `proctor.yaml` ties to the job's targets ([State checks across drivers](specifications.md#state-checks-across-drivers)). `args` are fixed and a step adds at most `extra_args` (0 to 64) after them; together they replace the service's `command`, and without any the service's own runs. `timeout` (at most 10m) and `grace` (0s to 1m, 2s by default, at most half the `timeout`) work as a cli command's do (TIME-13), and `log_level` (`INFO` by default) is the level of a stderr line that isn't JSON in the application log.
- `<name>.run` takes `job`, `args` and `stdin` (text, at most 1 MiB). `${secret...}` in `args` or `stdin`, a control character other than tab, line feed and carriage return in an argument, and a step that doesn't expect `$.exit_code` in `equal` are refused (exit 3, COMPOSE-04); a job's secrets come from its service's environment. FIX-05 applies to what `args` and `stdin` send, as for any act.
- The binding: `project` (the instance's Compose project, such as `$PROCTOR_INSTANCE_NAME`), `files` (clean absolute paths to regular files), `project_directory` (the first file's folder by default), and `values: { <NAME>: <value> }` or `<NAME>_env: <VARIABLE>` for each variable the files interpolate, a secret one scrubbed from the report. A variable named `PATH`, `HOME` or `TMPDIR` or starting with `DOCKER_`, `COMPOSE_`, `BUILDKIT_`, `LD_` or `DYLD_` is refused (exit 3, COMPOSE-02), since it would change how `docker` runs rather than what the files say. In authoritative mode the files and `project_directory` must be outside the checkout (MODE-01), as the [base commit's environment](../guides/ci-github.md#the-environment-from-the-base-commit) gives them. Proctor adds `images`, from the binding's `images.<service>.built_digest`, and `app_log`, from `app_logs.file`; a binding that sets either itself exits 3.
- When the driver starts, `docker compose config` resolves each job's service from the files and values, and the service may have only settings that keep the job inside its container (COMPOSE-03, exit 3). It may set `command`, `entrypoint`, `environment`, `env_file`, `working_dir`, `user`, `group_add`, `labels`, `annotations`, `hostname`, `domainname`, `extra_hosts`, `dns`, `dns_search`, `dns_opt`, `expose`, `healthcheck`, `init`, `stop_signal`, `stop_grace_period`, `read_only`, `tmpfs`, `shm_size`, the memory, CPU and process limits, `ulimits`, `platform`, `cap_drop`, `mac_address`, `security_opt` only as `no-new-privileges`, `deploy` only as `resources` limits and reservations of `cpus`, `memory` and `pids`, and `logging` only with the `json-file`, `local` or `none` driver; `image`, `build`, `pull_policy`, `profiles`, `depends_on`, `ports`, `restart`, `container_name`, `scale`, `tty` and `stdin_open` are taken or left out as below. Its mounts may be a `tmpfs`, a named volume of the files without `driver`, `driver_opts` or `external`, or a read-only bind of a regular file that isn't a symbolic link; its `secrets` and `configs` may come from `environment`, `content` or such a file; its networks may be any of the files' but Docker's `host` network. Every other setting is refused by name, such as `privileged`, `cap_add`, `devices`, `network_mode`, `pid`, `ipc`, `userns_mode`, `sysctls`, `volumes_from`, `runtime` and `use_api_socket`, and so is a bind of a folder or of Docker's socket: a read-only bind of the socket, a folder that holds it and a secret read from it all still reach Docker. A setting Compose adds in a later version is refused until the driver knows it.
- Each step runs the resolved service, from a file the driver writes in its own temporary folder and removes afterwards, with `docker compose run -T --no-deps`, as a container named `proctor-job-<16 hex digits>` with the label `proctor.job=<job>`. The driver sets `no-new-privileges`, and a 2 GiB memory limit and a 512-process limit when the service gives none. It never starts, recreates or changes another service and publishes none of the job's ports, and the driver is ready only once each network the job joins exists and, unless it is external, belongs to the project, so no job runs before the environment is up.
- With `images.<service>.built_digest` in the binding, the job runs that image ID in place of the service's `image`, without `build` and never pulled: a pinned image that isn't on the machine refuses the run (COMPOSE-03), and a container that ran another image makes the step ERROR. An authoritative run requires the pin for every job's service (REP-11). Without it, in a local run, the job runs the service's image as Compose resolves it, `build` and `pull_policy` included, and the fact's `image` names what ran.
- A job is stopped by the driver, not through Compose, whose client doesn't pass a signal on: at its deadline less its `grace`, the driver sends the service's `stop_signal` (SIGTERM by default) to the container, and at the deadline SIGKILL. The container is removed after every run, however it ended, and a watcher, `proctor-driver-compose -container-watch` in `ps`, removes every job container when the driver ends without doing so, such as when Proctor stops it after a call timed out or is killed itself.
- The fact is `job`, `service`, `image` (the ID that ran), `exit_code` (from Docker, not from Compose, whose own failures also exit 1: a job Compose couldn't start is ERROR `query_error`, with Compose's message), `duration_ms` (from the container's start to its exit, as Docker records them, so Compose's own start of about half a second doesn't count), `timed_out`, `killed` (still running at the deadline, so SIGKILL stopped it), `oom_killed`, and `stdout_text`, `stdout_json`, `stderr_text`, `stdout_truncated`, `stderr_truncated`, `overflow` and `overflow_reason`, kept as a [cli command's](#cli-checks) are. Compose writes a line feed on stderr after a job that exits with another code than 0, which the driver drops.
- When `proctor.yaml` has `app_logs` and the binding gives `app_logs.file`, each line the job writes on stderr is appended to that file as it arrives: a JSON object as it is, any other line as `{"level":"<log_level>","msg":"<the line>","service":"<service>","stream":"stderr"}`, and an empty line not at all. The scenario's [app-log check](../guides/specifications.md#application-logs) reads them, so an `ERROR` line fails it unless `expect_logs` lists it, and `stderr_text` holds the same text.
- The driver runs `docker` only from a fixed place, the first of `/usr/bin/docker`, `/usr/local/bin/docker`, `/opt/homebrew/bin/docker` and `/Applications/Docker.app/Contents/Resources/bin/docker`, never one on `PATH`, with a fixed `PATH` and the Docker configuration under Proctor's `HOME`, so Docker Desktop's context works. It needs Compose v2.20 or later.
- The report has `proof job_container: proven`, naming each service's networks, mounts and limits: the driver resolved the service itself and asks Docker for nothing outside the list above. It doesn't prove Docker's own isolation, since the container shares the host's kernel, what the image holds, or where the networks reach: cut a job's internet with an `internal: true` network in the Compose files. `proof pinned_image` is `proven` when every job's service ran the binding's `built_digest`, and `unproven` otherwise, naming the services that ran unpinned. [`proctor report verdict --proof job_container --proof pinned_image`](../guides/ci-github.md#the-verdict) requires both.

- `<name>.run` (`job`, `args` up to the job's `extra_args`, `stdin` up to 1 MiB; act; fact `job`, `service`, `image`, `exit_code`, `duration_ms`, `timed_out`, `killed`, `oom_killed`, `stdout_text`, `stdout_json`, `stderr_text`, `stdout_truncated`, `stderr_truncated`, `overflow`, `overflow_reason`). Policy `jobs: { <name>: { service, kind (act), targets, destructive, args, extra_args (0 to 64), timeout (at most 10m), grace (0s to 1m, default 2s), log_level } }`, at most 100 jobs; binding `project`, `files`, `project_directory`, `values`, `<NAME>_env`, and `images` and `app_log`, which Proctor sets.

## Redis checks

The `redis` driver reads what the application stored in Redis, such as a cache entry, a session or a rate-limit counter, and when it expires: `redis.key` reads one key and `redis.keys` lists the keys that match a pattern. It also receives what the application publishes on Pub/Sub channels, such as a cache invalidation sent to every instance (see [Pub/Sub](#pubsub)). Every operation observes, and the driver sends only read commands, `SUBSCRIBE` and `PSUBSCRIBE`; it never publishes. Its policy lists the key patterns, in Redis's glob syntax, that steps may read, and the channel patterns they may subscribe to; give `keys`, `channels` or both:

```yaml
drivers:
  redis:
    official: redis
    policy:
      keys: ["session:*", "ratelimit:*"]
      channels: ["cache.invalidate", "orders.*"]
```

```yaml
- id: session-stored
  do: redis.key
  with: { key: "session:${sid}" }
  expect:
    equal: { $.exists: true, $.type: hash, $.value.user_id: "${alice.id}" }
    differs: { $.ttl_ms: -1 }
- id: counters
  do: redis.keys
  with: { match: "ratelimit:${run.id}:*" }
  expect:
    equal: { $.count: 1, $.overflow: false }
```

- A `key` or `match` must lie inside one policy pattern whatever text each `${...}` stands for (exit 3, REDIS-03): `session:${sid}` is inside `session:*`, and `*${sid}` isn't. At run time the key, or the match with its values inserted, is checked again, and one outside is ERROR `invalid_request` with nothing read. Every pattern must be used by a step (REDIS-03), and a malformed `key` or `match` is refused (REDIS-01).
- A `redis.keys` match must hold `${run.id}` or a saved value (exit 3, REDIS-02), so it can't list other runs' keys. It uses `SCAN`, never `KEYS`, and stops at 1,000 keys or at the step's deadline with `overflow: true`; then every claim on `$.keys` or `$.count` but `any` and `present` fails.
- In `redis.key`'s fact, a string's `value` is text, with `value_json` when it parses as JSON (`"5"` gives `5`); a hash is an object; a list is an array in order; a set is a sorted array; a zset is an array of `{ member, score }` by score (`inf` and `-inf` as text). `size` is a string's bytes or the number of elements, and `ttl_ms` is −1 without an expiry. A missing key has `exists: false`, `type: none`, `value: null` and `ttl_ms: -2`. Another type, such as a stream, or a value that isn't UTF-8 is ERROR `unsupported_result`.
- A value over 64 KiB sets `value_truncated` and `overflow`. A list or zset keeps the elements before the cut, so every claim on the whole `$.value` but `any` and `present` fails; a string, hash or set reads `value: null`, so every claim on its content fails, and the step's response excerpt shows a string's first 4 KiB.
- Both reads are verification steps, refused in setup (FIX-03), and need an expectation (EXE-03). They count as an act's state check through a `relations` entry, such as `{ driver: redis, target: "key/session:{}" }`.
- `ttl_ms` changes between runs, so a transcript needs a `scrub` rule with `path: $.ttl_ms`.

The binding names the server and the user. The password comes only from the environment, never from YAML:

```yaml
drivers:
  redis:
    address: 127.0.0.1:6379
    username: proctor
    password_env: REDIS_PASSWORD
```

Instead of `address`, `sentinel: { addresses: ["127.0.0.1:26379"], master: mymaster }` finds the master through Sentinel. `db` selects a database, and `tls: true` connects over TLS (1.2 or later), trusting the system's roots or, with `ca_bundle`, the certificates of an absolute path to a PEM file. A bad binding exits 3 (REDIS-04).

At the start of a run the driver checks that its user can't write (`proof read_only (REDIS-05)`). With Redis 6 or later it reads the user's rules with `ACL WHOAMI` and `ACL GETUSER`, so the user needs `+acl|whoami +acl|getuser` besides `+@read`, and `+select` for a `db` other than 0. It reports `proven` when the rules allow only `@read`, `SUBSCRIBE`, `PSUBSCRIBE` and a few connection commands, every key pattern lies inside the policy's `keys`, and, for a user that may subscribe, every channel pattern lies inside its `channels`; selectors are checked the same way. A user that can do more, a user that may not run those two commands and a server without ACL are `unproven`, and the run goes ahead; an error from the check is `failed`, and the run stops (exit 4). Rules such as `+@all -@write`, which still allow `CONFIG SET` and `ACL SETUSER`, are `unproven`, and so is a user that may publish, with `+publish` or `+@pubsub`, which holds it.

To subscribe, the user needs `+subscribe`, `+psubscribe` for patterns, and the channels as `&<pattern>` (Redis 6.2 or later; from 7.0 a new user has none). Redis takes a `PSUBSCRIBE` pattern only when it is one of the user's `&` patterns as written, so `&orders.*` allows `patterns: ["orders.*"]` and not `orders.eu.*`. A subscription the user may not open is ERROR `query_error`, naming what to grant. A user that proves:

```sh
ACL SETUSER proctor on >… resetkeys ~session:* ~ratelimit:* resetchannels &cache.invalidate &orders.* -@all +@read +acl|whoami +acl|getuser +subscribe +psubscribe
```

The ready check sends `PING` and counts a `NOPERM` answer to it as the server being up, so the user needs no `+ping`.

- `redis.key` (`key`; fact `exists`, `type`, `value`, `value_json`, `size`, `ttl_ms`, `value_truncated`, `overflow`, `overflow_reason`), `redis.keys` (`match`; fact `count`, `keys`, `overflow`, `overflow_reason`), `redis.subscribe` (with `as`; `channels`, `patterns`; fact `subscribed`, `channels`, `patterns`) and `redis.messages` (with `on`; `text_contains`; fact `count`, `messages` with `channel`, `pattern`, `text`, `base64`, `json`, `overflow`, `overflow_reason`, `closed`, `close_reason`). Policy `keys` and `channels`, at least one of them, each 1 to 64 patterns of at most 1,024 bytes; binding `address` or `sentinel` (`addresses`, at most 16, and `master`), `db`, `username` (needs `password_env`), `password_env`, `tls` and `ca_bundle` (at most 1 MiB, with `tls` only). Connections time out after 3 s, and each command after 5 s or at the step's deadline; the step's deadline bounds the whole read, so a longer step `timeout` lets `redis.keys` scan longer or a large value finish reading, and isn't refused; a key that changes type while it is read is read again once. See [Redis checks](#redis-checks).

### Pub/Sub

A message published on a channel reaches only the clients subscribed at that moment, so subscribe before the act: `redis.subscribe` opens a subscription, a handle named with `as`, and `redis.messages` on it (`on`) answers with what it has received since.

```yaml
- id: listen
  do: redis.subscribe
  as: invalidations
  with: { channels: [cache.invalidate] }
  expect: { equal: { $.subscribed: true } }
- id: change-role
  do: http.request
  identity: admin
  with: { method: PUT, path: "/api/roles/r-${run.id}", body: { permissions: [orders.read] } }
  expect: { equal: { $.status: 200 } }
- id: broadcast
  do: redis.messages
  on: invalidations
  with: { text_contains: "r-${run.id}" }
  eventually: { within: 5s, every: 200ms }
  expect:
    any: { $.messages: { channel: cache.invalidate, json.event: role.changed, json.role: "r-${run.id}" } }
```

- `redis.subscribe` takes `channels`, subscribed with `SUBSCRIBE`, and `patterns`, Redis glob patterns subscribed with `PSUBSCRIBE`: 1 to 16 entries together, none repeated (exit 3, REDIS-01). It returns once the server has confirmed each one, so the subscription receives every message published after the step. Its fact is `subscribed`, `channels` and `patterns`.
- A channel must lie inside one `channels` pattern of the policy whatever text each `${...}` stands for, and so must every channel a pattern can match (exit 3, REDIS-03): `orders.${id}` and `orders.eu.*` lie inside `orders.*`, and `*` doesn't. At run time the channels and patterns, with their values inserted, are checked again, and one outside is ERROR `invalid_request` with nothing subscribed. Every `channels` pattern must be used by a step (REDIS-03).
- `redis.messages` answers at once with every message the subscription has kept, oldest first: `count`, `messages`, `overflow` and `overflow_reason`, `closed` and `close_reason`. A message has `channel`, `pattern` when a pattern matched it, `text`, or `base64` for a payload that isn't UTF-8 text, and `json` when the text parses as JSON. `text_contains` keeps only the messages whose payload holds that text. Wait for messages with `eventually`, `consistently` or `never`; TIME-14 applies (see [Streams](#streams)).
- A channel is shared: the subscription receives what every client publishes on it while it is open, other scenarios' and other runs' included. Scope the read with `text_contains` holding `${run.id}` or a saved value, or require such a value in `any`. A value the act publishes and the read matches without either is refused (FIX-05), and a `text_contains` that holds one satisfies it.
- A subscription keeps the first 10,000 messages and 12 MiB of them, each counting the larger of its size and its size in the fact, so an answer always fits the driver protocol's 16 MiB message. Past a limit, or once its connection is lost (`closed: true`, with the cause in `close_reason`; the driver doesn't connect again), `overflow` is true and every claim on `$.messages` or `$.count` but `any` and `present` fails, naming the reason, since a message left out could hold what `none` rules out.
- The subscription closes at the end of its scenario, passed, failed or errored, and the driver keeps at most 16 open at once. A message published before the subscription opened isn't received, so subscribe before the act: a `none` on a read of a later subscription would pass whatever the act published. Pub/Sub doesn't depend on `db`, and through Sentinel the driver subscribes on the master.
- Both steps are verification steps, refused in setup (FIX-03), and need an expectation (EXE-03). `redis.subscribe` never counts as a state check. `redis.messages` reads its subscription's `channel/<channel>` and `pattern/<pattern>` (each `${...}` as `{}`) and counts as an act's state check through a `relations` entry, such as `{ driver: redis, target: channel/cache.invalidate }`.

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
- `kafka.produce` writes one message to `topic`, with an optional `key` (text, not empty) and `headers` (text values, at most 64), and `value`: text is sent as it is, and any other JSON value as compact JSON, object keys sorted. A `null` value, a tombstone that deletes its key from a compacted topic, is refused (KAFKA-01), so the driver never deletes. The key, value and headers together hold at most 8 MiB (KAFKA-01, an ERROR step when the size is known only once values are inserted), and the driver sends them uncompressed, so the broker checks the size the step gives. `${fill(N)}` may stand in `key`, `value` and header values, and nowhere else in a kafka step's `with` (HTTP-02), so a step can send a message over a topic's `max.message.bytes` (about 1 MiB by default): the broker refuses it, and the step is ERROR `query_error`, naming `MESSAGE_TOO_LARGE`. A keyed message goes to the partition Kafka's Java client picks for that key (murmur2), so it keeps the application's per-key order. The driver waits for every in-sync replica to acknowledge it (`acks=all`) and writes idempotently, so a retry never writes it twice; its fact is `partition` and `offset`. With no acknowledgement by the step's deadline the step is ERROR `timeout`, and the message may or may not have been written. `value` and `headers` may take a declared secret ([Where a secret may stand](specifications.md#where-a-secret-may-stand)), and both, with `key`, count as data the step writes (FIX-05).
- `kafka.produce` acts on `topic/<topic>`, and isn't destructive: Kafka only appends. It needs a state check (EXE-07): a later `kafka.messages` on a subscription that reads its topic and opened before it, a later `kafka.group_offsets` whose `topics` hold it ([Consumer groups](#consumer-groups)), or, for what the consumer it starts does, a read on another driver that a relation declares, such as `{ act: { driver: kafka, target: topic/orders.commands }, shows: [{ driver: db, target: app }] }`. A read of another topic on the same driver doesn't count, since targets on one driver compare only with each other; subscribe to both topics in one subscription, as above, or declare the topics the application publishes to under a second driver name and a relation to it. In setup it needs a verification step of its scenario that checks its state (FIX-08).
- `kafka.subscribe` takes `topics`, 1 to 16, none repeated (KAFKA-01). It lists each partition's end, the last stable offset, before it returns, and reads from there with `read_committed` isolation, so the subscription receives every message committed after the step: a transaction's messages arrive once it commits, and an aborted one's never. A partition added while it is open isn't read. Its fact is `subscribed`, `topics` and `partitions`, the number of partitions it reads, and its request excerpt lists the offset each one starts at.
- `from: { timestamp: <time> }` starts each partition at its first message whose timestamp is at or after the time instead, or at its end when there is none, so a scenario can read what was written before it began, such as the event an application publishes when it starts. The time is RFC 3339 text, such as `${time.now-2m}`, or a whole number of milliseconds since 1970, such as `${time.now-2m:epoch_ms}` (KAFKA-01). Kafka stamps a message with the time its producer gives, or the broker's when the topic's `message.timestamp.type` is `LogAppendTime`. The trade-off is isolation: a message from before the scenario is as likely another scenario's, another instance's or an earlier run's against a kept environment as this one's, and a start-up event carries no value of the run that `text_contains` or `key` could scope it with. Use the latest time that still covers the message, claim what tells this application's message apart, such as its key or a field only it writes, and use `from` only for messages written before the scenario: for an act of the scenario, subscribe before it.
- `kafka.messages` answers at once with every message the subscription has kept, in the order it received them, which keeps each partition's order: `count`, `messages`, `overflow` and `overflow_reason`, `closed` and `close_reason`. A message has `topic`, `partition`, `offset`, `timestamp` (RFC 3339 in UTC, to the millisecond), `key`, or `key_base64` for a key that isn't UTF-8 text, `headers` with each text value (a repeated header keeps its last value) and `headers_base64` with each other one, `text`, or `base64` for a value that isn't UTF-8 text, `json` when the text parses as JSON, and `tombstone: true` for a null value. `text_contains` keeps only the messages whose value holds that text, and `key` only those with that key. Wait for messages with `eventually`, `consistently` or `never`; TIME-14 applies (see [Streams](#streams)).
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

The ready check reads the policy topics' metadata, without letting the broker create a topic, and asks the broker what the user may do on each. It is ready when every policy topic exists with at least one partition and the user may `Describe` each, `Read` each of `read_topics` and `Write` each of `produce_topics`, the user may describe each group of `read_groups` and `ready_groups`, and each group of `ready_groups` is `Stable` with members. A topic that doesn't exist yet, or a group of `ready_groups` without members, keeps it waiting, so the environment or the application can create it while Proctor waits ([`--ready-timeout`](cli.md)); a missing ACL and a refused SASL login fail it at once, naming what to grant. A broker without an authorizer allows everything, and so does the check. The check covers only the policy topics: what else the user may write, Kafka's ACLs decide, so keep them to these.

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
      bind_exchanges: [events]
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
- `rabbitmq.messages` answers at once with every message the queue has received, oldest first: `count`, `messages`, `overflow` and `overflow_reason`, `closed` and `close_reason`. A message has `exchange` (`""` for the default exchange), `routing_key`, `redelivered`, `properties`, `text`, or `base64` for a body that isn't UTF-8 text, and `json` when the text parses as JSON. `properties` holds only the properties the message has: `content_type`, `content_encoding`, `correlation_id`, `message_id`, `reply_to`, `type`, `app_id`, `user_id`, `expiration`, `delivery_mode`, `priority`, `timestamp` (RFC 3339, UTC) and `headers`, where a byte array reads as text when it is UTF-8 and as base64 otherwise, a timestamp as RFC 3339 text and a decimal as a number. `text_contains` keeps only the messages whose body holds that text. Wait for messages with `eventually`, `consistently` or `never`; TIME-14 applies (see [Streams](#streams)).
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

No AMQP client can read its own permissions, so before the first scenario the driver probes them, and `proof scoped_permissions (RABBITMQ-04)` reports what the probes show, with the command that limits the user to what the policy needs. Each probe asks RabbitMQ for one permission on a name outside the policy and expects it refused (403 ACCESS_REFUSED): configure, by deleting an exchange with a random name; write, by publishing to an exchange with a random name, to `amq.direct` with a random routing key, unless `publish_exchanges` lists it, and to the default exchange with a random routing key, unless `publish_queues` is given; and read, by getting a message from a queue with a random name, from `amq.direct` and from `amq.rabbitmq.trace`, unless `bind_exchanges` lists them. Without `bind_exchanges` it probes configure and read on a random `amq.gen-` name too. No queue or exchange a probe deletes, publishes to or reads from exists, except `amq.direct`, and every routing key matches no binding, so a probe RabbitMQ allows creates, changes and delivers nothing. The proof is `proven` when RabbitMQ refuses every probe, which rules out a wildcard grant such as `.*` but not a grant on another name the probes don't try; `failed` when it allows one, which stops the run (exit 4, `trust_violation`), naming the permission; and `unproven` when a probe doesn't answer. With `management_url_env`, the driver also asks the management API who the AMQP user is, with its own user name and password, and the proof fails when it signs in with the `administrator` or `policymaker` tag, which would let it change the broker over HTTP; it skips this when the AMQP URI uses TLS and the management URL doesn't, so the password never crosses the network in the clear.

A second proof, `monitoring_user (RABBITMQ-04)`, checks the management user when `management_url_env` is given: it fails when the user's tags include `administrator` or `policymaker`, or lack `monitoring`, or when RabbitMQ allows it any of the same probes in the vhost, and is `proven` when none does.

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

## CLI checks

The `cli` driver runs a command the application ships, such as an admin tool or a migration status check, and checks its exit code and output, or starts one, such as a daemon, and works with it while it runs ([Processes](#processes)). Its policy declares each command by name:

```yaml
drivers:
  cli:
    official: cli
    policy:
      commands:
        user-count:
          program: proctor/checks/user-count.sh
          kind: observe
          targets: [users]
        reset-password:
          program: bin/admin
          args: [users, reset]
          kind: act
          targets: [users]
          extra_args: 1
          env: [DATABASE_URL]
          timeout: 30s
```

```yaml
- id: count
  do: cli.run
  with: { command: user-count }
  expect:
    equal: { $.exit_code: 0, $.stdout_json.count: 1 }
```

- `program` is a name looked up on `PATH`, an absolute path, or a path from the repository root; `args` are fixed, and a step adds at most `extra_args` more (0 by default), after them. `cli.run` takes `command`, `args`, `env` (below) and `stdin` (text, at most 1 MiB), and its kind is the command's `kind`, so one driver both acts and observes. An undeclared command, too many arguments, and `${secret...}` in `args`, `env` or `stdin` are refused (exit 3, CLI-03), and `${fill(N)}` anywhere in a cli step's `with` (exit 3, HTTP-02). A step's argument or `env` value can hold a tab, a line feed or a carriage return, so a step can pass a real multi-line argument, which the program gets as written (feature `cli.args_line_breaks`); a NUL, which no argument can hold, and every other control character are refused (exit 3, CLI-03). A value a reference fills in when the step runs, such as a saved one, is passed as it is, except that one holding a NUL makes the step ERROR `invalid_request`. The request excerpt quotes each argument and value with these characters escaped (`"a\tb\nc"`), as the terminal, the report's JSON and transcripts do with every value they show, so a value can't start a line of its own in any of them.
- An `act` command needs `targets` and a later state check like any act (EXE-07), through a cli `observe` command with one of those `targets` or a relation; an observe command without `targets` reports `command/<name>`. `destructive: true` puts an act under EXE-09, its target being each target with the step's arguments. Every step expects `$.exit_code` in `equal` (CLI-05), and an observe step something more (EXE-03). Every declared command must be used by a step (CLI-01).
- The program runs directly, never through a shell, in its `dir`: the repository root without one, a folder below it, the instance's own folder `${instance.dir}` or a folder below it (`dir: ${instance.dir}/work`), or another absolute path (feature `cli.dir_outside_repository`). Proctor fills in `${instance.dir}`, which may stand only at the start of `dir` (exit 3, ENV-01), with the folder [the instance](../guides/parallel-instances.md#give-each-instance-its-own-state) has in that run. A `dir` in the repository must be reached without a symbolic link inside it and be there when the driver starts (exit 3, CLI-01); one outside it, such as a folder an earlier step makes, must be a folder when the command runs, or the step is ERROR `invalid_request`. `dir` only chooses where the program starts: the program and the files CLI-04 checks are still found as below.
- The program gets only `PATH`, `HOME`, `TMPDIR` and the variables its command gives, at most 64, each from one of three places, which the policy, and so review of `proctor.yaml`, decides:
  - `env: [<NAME>, ...]`: each value comes from the binding, once: as `<NAME>_env: <VARIABLE>` (`DATABASE_URL_env: APP_DATABASE_URL`) for a secret, read from that environment variable and scrubbed from the report, or as plain text in `values: { <NAME>: <value> }` (`values: { WORK_DIR: /tmp/work }`) for a value that isn't secret, such as a path, which the report shows as it is. A listed variable without a value, one given both ways, and one no command lists are refused by `run` and `validate --binding` (exit 3, CLI-02).
  - `fixed_env: { <NAME>: <value> }`: a value written in the policy, such as `CI: "1"` or `HOME: ${instance.dir}/home`, for what is the same on every run and needs no wrapper script to export (feature `cli.fixed_env`). It may set `PATH`, `HOME` and `TMPDIR` in place of Proctor's own (the driver still looks the program up on its own `PATH`), and hold `${instance.dir}`, `${instance.name}` and `${instance.index}`.
  - `step_env: [<NAME>, ...]`: the variables a step may set itself, as `with: { command: build, env: { CI: "${row.switch}" } }`, such as one value per table row (feature `cli.step_env`); a variable the step leaves out isn't set. A step's `env` naming a variable its command's `step_env` doesn't list is refused (exit 3, CLI-03), so the policy stays the list of what a specification can change. `step_env` can't list `PATH`, `HOME`, `TMPDIR` or a variable starting with `LD_` or `DYLD_`, which choose the programs and libraries that run (exit 3, CLI-01): give those a fixed value in `fixed_env`. The step's request excerpt ends with the variables it set, `with CI="1"`, and a transcript holds them in the step's `with`.

  A variable listed in two of the three, or twice, isn't a variable name, or holds a NUL or a control character other than tab, line feed and carriage return in `fixed_env`, is refused (exit 3, CLI-01).
- Proctor gives the driver the repository: the checkout for `run` and authoritative `run`, and the mutant's copy for `mutate`, so an act runs the mutated build. A binding that sets `drivers.<name>.repository` exits 3.
- An `observe` program must be outside the repository, or under the protected root or a `protected_paths` folder, reached without a symbolic link inside the repository, and so must every repository file a fixed or step argument names, so a pull request can't change what the check reports (CLI-04). The driver takes an argument as an absolute path or a path from the command's `dir` (the repository root without one), and checks it when a regular file is there. An argument starting with `-` is a flag and names no file, unless it is `-x=value` or `--name=value`, whose value after the first `=` is checked like any other argument. When the program reads its arguments as something else, such as names in a folder of its own, `file_args` lists the positions of the ones that do name repository files, counting from 1 through `args` and then the step's arguments, and only those are checked; `file_args: []` checks none, which review of `proctor.yaml` then vouches for, and a position past `args` and `extra_args`, or a repeated one, is refused (exit 3, CLI-01). A step's `env` value on an observe command is checked the same way, so a step can't give a variable the path of a file a pull request controls. CLI-04 covers only files in the repository: what the program reads elsewhere, such as a work folder an act filled, is what the check is about, so the driver doesn't check it. An `act` program may be the application's own build output.
- `validate` refuses (exit 3) an `observe` program in the unprotected tree (CLI-04), a program under the protected root that isn't in the repository (CLI-01), and one under it or a `protected_paths` folder that isn't a regular, executable file (CLI-01), read from the commit with `--commit`. A program on `PATH` or at an absolute path, and the files arguments name, depend on the machine and the working tree, so `validate --binding` checks them as `run` does before sending anything: it starts the driver with the binding and the repository, which refuses a program that isn't there or isn't executable (CLI-01), a missing `<NAME>_env` (CLI-02), and a program, fixed argument or step argument without `${...}` that names a file a pull request can change (CLI-04). The driver checks again before every call, where a step argument that names such a file once its references are filled in makes the step ERROR `invalid_request`.
- A command's `timeout` (at most 10m) is the deadline of each step that runs it without a `timeout` of its own, in place of `--call-timeout`, so a slow command needs it set only once. A step's own `timeout` still wins, but can't be longer than its command's (exit 3, TIME-13), since the driver stops the command at its `timeout` anyway; and a command `timeout` longer than `time_limits.max_call` is refused for each step that would wait for it (exit 3, TIME-13). Each command runs in its own process group, and its deadline is the longest it runs: the group gets SIGTERM the command's `grace` before the deadline (default 2s; 0s to 1m and at most half its `timeout`; never more than half the deadline), so the command can clean up, and SIGKILL at the deadline if anything in it still runs; `grace: 0s` skips the SIGTERM. The group is killed again when the command exits, so nothing it started outlives the step. A step with a short `timeout` can check a command's interrupt handling: `timed_out: true` with `killed: false` means everything in the group ended within the grace. A stopped command's step summary names the limit that stopped it, the step's deadline or the command's `timeout`, with its value, the grace and the key that raises it, and whether it ended within the grace or was killed. The fact is `command`, `exit_code` (-1 when a signal stopped it), `duration_ms`, `timed_out` (stopped at its deadline), `killed` (still running at the deadline, so SIGKILL stopped it), `stdout_text`, `stdout_json` when stdout is one JSON value, `stderr_text`, `stdout_truncated` and `stderr_truncated`, and `overflow` with `overflow_reason` when a stream passes 1 MiB, of which the first 1 MiB is kept; a claim on a cut text fails (HTTP-13). JSON writes `<`, `>`, `&` and control characters in six bytes each, so when `stdout_text`, `stdout_json` and `stderr_text` together would make the answer larger than the driver protocol's 16 MiB message, stdout is kept as it is and `stderr_text` is cut sooner, with `stderr_truncated`, `overflow` and a reason that says so; an answer always fits. `duration_ms` runs from the program's start to its exit as the driver sees them, so when the program runs through a wrapper, such as the binding's `wrapper` starting a container (about a second each), the wrapper's own time counts too, and Proctor can't tell the two apart: keep a timing claim on it loose enough for the slowest environment it runs in, or have the command measure the work itself and print the time on stdout. For approved transcripts, scrub `$.duration_ms`.
- `network: none` on a command runs it without network, enforced by the operating system, so a command that is meant to work offline fails where it reaches out, such as a tool that quietly looks something up on the internet, instead of passing on a machine that happens to be online. No IP connection, listener or datagram gets through, loopback included, so neither a local service nor a host name works: on macOS the program runs under `/usr/bin/sandbox-exec` with a profile that denies IP and the name service's socket, and on Linux in a new network namespace whose only interface is a loopback that is down, inside a new user namespace that maps only Proctor's user and group (as root, in a network namespace alone). Everything the program starts stays inside. Unix sockets at a path stay open, so a program that asks another process to connect for it, such as `docker` through Docker's socket, or on Linux a name lookup a local service such as `nscd` answers through one, isn't stopped. A setuid program gains no privileges on Linux, and a file another user owns shows as owned by `nobody`. Before the first scenario, with the repository known (`run`, `validate --binding`), the driver starts a probe the same way and checks that it can't connect to a listener the driver opened on 127.0.0.1; when the probe can't be started or gets through, such as where unprivileged user namespaces are turned off (Ubuntu's AppArmor does by default; `sysctl kernel.apparmor_restrict_unprivileged_userns=0` allows them), in a container without the seccomp profile or capabilities to create them, or on a system other than Linux and macOS, it refuses to run, naming the commands (exit 3, CLI-06); nothing lets such a command run with the network instead. The step's request excerpt ends `without network`. To see which hosts a command tries to reach, run it with network through a [proxy sim](#http-fakes) instead. Removing `network: none` is a weakening in `proctor diff` (`network_allowed`).
- The binding's `wrapper: [<absolute path>, <args>...]` runs every command of the driver through a program the job chooses, such as a script that starts a container without network: the driver starts the wrapper with its arguments, then the command's program as the path it resolved and checked, then the command's arguments, so `wrapper: [/opt/sandbox/run, --]` runs `user-count` as `/opt/sandbox/run -- /repo/proctor/checks/user-count.sh`. The program, `dir`, `env`, the checks before every run (CLI-01, CLI-04), `timeout` and `grace` stay as they are: the wrapper starts in the command's folder, with exactly the command's environment, which it must pass on itself, such as `docker run --env NAME`, and as the leader of the process group the deadline stops, so a wrapper that hands the command to a daemon, such as `docker run`, must pass SIGTERM on (`docker run` does) and stop what it started itself, since SIGKILL at the deadline reaches only the processes in the group. `network: none` cuts the wrapper's network too; a wrapper that starts a container through Docker's socket still works, and then the container's network is the wrapper's to cut (`docker run --network none`). The wrapper must be a clean absolute path to an executable regular file, not looked up on `PATH`, with at most 64 arguments, and outside the repository's unprotected tree, since observe commands run through it too (exit 3, CLI-02 and CLI-04); in authoritative mode it must be given (MODE-06) and outside the checkout altogether (MODE-01). The driver hashes it when it starts and before every run, and a wrapper whose SHA-256 changed makes the step ERROR `invalid_request` (CLI-02). [`proctor-sandbox`](#proctor-sandbox), shipped with `proctor`, is a wrapper that runs each command in a locked-down container, and the only one whose isolation the driver proves.
- The report has `proof observe_files: proven`: each `observe` command's program file, and each file its arguments or a step's `env` values name, is where the tested commit can't change it, as above. It doesn't prove what the program reads or runs beyond those files: the code `sh -c` is given is fixed text, but a file that text names, or a program a protected script starts, such as the repository's own build, can change with the commit. With a wrapper, `proof wrapper: proven` names it, its arguments and its SHA-256. With a `network: none` command, `proof network_none: proven` names those commands and how their network is cut. The report also has `sandbox: unproven`: a command runs as Proctor's user, with that user's files, and with its network unless it has `network: none`; through a wrapper, the driver can't tell what the wrapper takes away, unless the wrapper is `proctor-sandbox`, and then `sandbox: proven` says what its container takes away ([The sandbox proof](#the-sandbox-proof)). In authoritative mode the job isolates the commands with a wrapper; see [A cli suite](../guides/ci-github.md#a-cli-suite).

- `cli.run` (`command`, `args` up to the command's `extra_args`, `env` for the command's `step_env`, `stdin` up to 1 MiB; kind from the command; fact `command`, `exit_code`, `duration_ms`, `timed_out`, `killed`, `stdout_text`, `stdout_json`, `stderr_text`, `stdout_truncated`, `stderr_truncated`, `overflow`, `overflow_reason`). `cli.start` (`as`; `with` as `cli.run`, on a command with `start: true`; act; fact `command`, `pid`, `started`), `cli.output` (`on`; observe, accumulates; fact `command`, `exited`, `exit_code`, `signal`, `duration_ms`, `timed_out`, `killed`, `stdout_text`, `stdout_json`, `stderr_text`, `stdout_truncated`, `stderr_truncated`, `overflow`, `overflow_reason`), `cli.signal` (`on`; `signal`: TERM, INT, HUP, QUIT, KILL, USR1 or USR2; act; fact `command`, `signal`, `running`) and `cli.stdin` (`on`; `text` up to 1 MiB, `close`; act; fact `command`, `bytes`, `closed`), at most 16 processes open at once; see [Processes](#processes). Policy `commands: { <name>: { program, args, kind, targets, destructive, extra_args (0 to 64), dir, env, fixed_env, step_env, timeout (at most 10m), grace (0s to 1m, default 2s; at most 5s with start), file_args, network (none), start } }`, at most 200 commands; binding `<NAME>_env` or `values.<NAME>` for each variable a command lists, `wrapper`, and `repository`, which Proctor sets. Output is cut at 1 MiB per stream; process groups and SIGTERM are Unix only, elsewhere only the program is killed, at the deadline. See [CLI checks](#cli-checks).

### Processes

`start: true` on an `act` command lets a step start it and work with it while it runs, such as a daemon, a server or a program that waits for input: `cli.start` opens a handle the step names with `as`, and later steps of the scenario read its output, signal it and write to its stdin with `on` (feature `cli.processes`). A daemon that prints a banner, refuses a second copy of itself and shuts down cleanly on SIGTERM:

```yaml
        serve:
          program: bin/server
          args: [--foreground]
          kind: act
          targets: [server]
          extra_args: 1
          grace: 3s
          start: true
```

```yaml
- id: start
  do: cli.start
  as: server
  with: { command: serve, args: ["--name=${run.id}"] }
  expect:
    equal: { $.started: true }
- id: ready
  do: cli.output
  on: server
  eventually: { within: 10s, every: 200ms }
  expect:
    contains: { $.stdout_text: listening }
- id: second
  do: cli.start
  as: second
  with: { command: serve, args: ["--name=${run.id}"] }
  expect:
    equal: { $.started: true }
- id: refused
  do: cli.output
  on: second
  eventually: { within: 10s, every: 200ms }
  expect:
    equal: { $.exited: true, $.exit_code: 1 }
    contains: { $.stderr_text: already running }
- id: stop
  do: cli.signal
  on: server
  with: { signal: TERM }
  expect:
    equal: { $.running: true }
- id: stopped
  do: cli.output
  on: server
  eventually: { within: 10s, every: 200ms }
  expect:
    equal: { $.exited: true, $.exit_code: 0 }
    contains: { $.stdout_text: shut down }
```

- `cli.start` takes what `cli.run` takes and goes through the same checks before the program starts, CLI-01 to CLI-06 included: its `dir`, `env`, `fixed_env` and `step_env`, the binding's `wrapper`, and `network: none`. It returns once the program has started, with fact `command`, `pid` and `started`; a program that can't start makes the step ERROR `invalid_request`. A command without `start: true` is refused (exit 3, CLI-07), and so is `start: true` on an `observe` command, since a process that runs on after its step changes what later steps see. A `start: true` that no `cli.start` uses is refused like an unused command (exit 3, CLI-07).
- `cli.start`, `cli.signal` and `cli.stdin` act, and need a later state check (EXE-07): a step on the handle takes its command's `targets`, so a `cli.output` on it counts, and so does a cli `observe` command with one of those targets. Since the program starts at `cli.start`, in the state earlier acts left, a `cli.output` on it also counts for an act before the start, on a related target or through a relation ([State checks across drivers](specifications.md#state-checks-across-drivers), feature `exe07.started_handle`). A program that prints only what arrives after it starts, such as `tail -n0 -f`, can't show such an act: an expectation that only claims absence on its output proves nothing about it, so expect what the act made appear, or check the act with another read. `destructive: true` puts `cli.start` under EXE-09 as it does `cli.run`. FIX-05 treats the output like any other read: a literal sent in `args`, `stdin` or a `cli.stdin` `text` and expected later needs `${run.id}` or a waiver, since a program can print what an earlier run left. In a table, a handle is refused in `setup` and `teardown` and in a table whose rows are one step (HND-08), and a multi-step row's handles close when the row ends.
- `cli.output` reads what the process has written so far and observes, so sample it with `eventually`: its fact is `command`, `exited`, `exit_code` and `signal` once the program has exited (`exit_code` -1 and `signal`, such as `TERM` or `KILL`, when a signal ended it), `duration_ms` since the start, `timed_out` and `killed` as for `cli.run`, `stdout_text`, `stderr_text`, `stdout_truncated`, `stderr_truncated`, `overflow` with `overflow_reason`, and `stdout_json` once the program has exited and stdout, closed, holds one JSON value. Each stream keeps its first 1 MiB and counts the rest, as `cli.run` does, and a text that ends inside a character ends before it until the rest arrives. What it reports only grows, so `eventually` needs an expectation that holds only once something arrived (TIME-14): pair `$.exit_code: 0` with `$.exited: true`. With a wrapper, `pid`, `exited` and `exit_code` are the wrapper's.
- `cli.signal` sends `TERM`, `INT`, `HUP`, `QUIT`, `KILL`, `USR1` or `USR2` to the process group, as Ctrl-C in a terminal sends SIGINT to everything a command started; its fact is `command`, `signal` and `running`, false when the program had already exited, so only what it left running in the group got the signal. With a wrapper, the wrapper's group gets it, so a wrapper that hands the command to a daemon must pass the signal on, as `docker run` does.
- `cli.stdin` writes `text` (at most 1 MiB, without a NUL) to the program's stdin and, with `close: true`, closes it, so the program reads the end of its input; its fact is `command`, `bytes` and `closed`. Stdin stays open until then: `cli.start`'s `stdin` is written to it at the start. A write the program doesn't read before the step's deadline makes the step ERROR `timeout`, and the rest is written as the program reads; a write while that one waits, or after stdin was closed, is ERROR `invalid_request` (CLI-07), and one to a program that closed its stdin or exited is ERROR `query_error`.
- A process runs until its scenario ends: after the cleanup and teardown steps, which can still use it, its handle closes, and the driver sends its process group SIGTERM, waits up to the command's `grace` for the program to exit (default 2s; at most 5s with `start: true`, since Proctor waits for the close no longer than its call timeout, exit 3, CLI-07), then kills the group with SIGKILL and waits for the program; `grace: 0s` kills it at once. A command's `timeout` is the longest it runs, as for `cli.run`: SIGTERM its `grace` before, SIGKILL at it, and `timed_out` and `killed` in the fact. Each group also holds a keeper, a copy of the driver that only waits, `proctor-driver-cli -process-keeper` in `ps`: when the driver ends without closing the handle, however it ends, such as when Proctor stops it after a call timed out or Proctor itself is killed, the keeper kills the group. So nothing in the group outlives the scenario, a failed step or a stopped driver. A process that leaves its group, as `setsid` and daemons that detach themselves do, isn't stopped, so run a daemon in the foreground; when such a process still holds the output open after the group was killed, the handle's close is reported `failed`, saying so, and a passing scenario becomes ERROR `handle_close_failed` (CLI-07, [Handles](driver-protocol.md#handles)).
- A scenario has at most 16 processes open at once, and a 17th `cli.start` is ERROR `invalid_request` (CLI-07). Process groups are Unix only, so elsewhere `start: true` is refused (exit 3, CLI-07).
- The report lists each process under the scenario's `handles`, with its close result, and has `proof processes: proven`, naming the commands with `start: true` and saying how their groups are stopped, and that a process that left its group isn't. `proctor diff` lists a command gaining `start: true` as a weakening (`start_allowed`), and in authoritative mode a change to it is a protected change like any to `proctor.yaml` (INT-23).

### proctor-sandbox

`proctor-sandbox`, shipped with `proctor` (feature `sandbox`), runs one program in a Docker container that has no network and can change nothing outside the folders it is given. It is the cli driver's `wrapper` for an authoritative run ([A cli suite](../guides/ci-github.md#a-cli-suite)), and runs by hand too:

```sh
proctor-sandbox --image docker.io/library/debian:bookworm-slim@sha256:<digest> \
  --ro "$(pwd -P)" --rw /srv/work --env GOFLAGS -- /bin/sh -c 'ls; id'
```

It takes these options, then `--`, then the program and its arguments, and no other, so no Docker option such as `--privileged`, `--network` or `--volume` can be given:

- `--image`, required: the image, pinned by digest (`<name>@sha256:<digest>`) or an image ID (`sha256:<digest>`). It must be on the machine already (`docker pull` it first): the sandbox never pulls.
- `--ro PATH` and `--rw PATH`, each as often as needed: a folder or a regular file, mounted at its own path, read-only or writable.
- `--env NAME`, as often as needed: a variable passed to the program, its value read from the sandbox's own environment, never written on a command line.
- `--memory SIZE` (`2g` by default, in `m` or `g`) and `--pids N` (512 by default, 16 to 65536): the container's memory, with no swap, and how many processes it may run.

The container has no network, a read-only root, every capability dropped, `no-new-privileges`, the caller's user and group, Docker's init as its first process, so a signal reaches the program, and a private `/tmp` as large as the memory limit. The program gets `HOME=/tmp`, `TMPDIR` the caller's when it is inside a `--rw` folder and `/tmp` otherwise, the image's `PATH`, and no other variable that `--env` doesn't name. It runs as given, with the image's entrypoint cleared, in the caller's current folder, which, its links resolved, must be inside a `--ro` or `--rw` folder. stdin, stdout and stderr pass through, and the exit code is the program's: 125 when the sandbox or Docker couldn't start it, 126 or 127 when the program couldn't be run, and 128 plus the signal's number when a signal stopped it. A signal sent to the sandbox, or to its process group, reaches the program once.

The container is named `proctor-sandbox-<16 hex digits>` and removed when the program ends. When the sandbox is killed instead, such as by the cli driver's SIGKILL at a deadline, which leaves a plain `docker run`'s container running, a watcher in a session of its own removes the container within a second or two.

Before Docker runs, it refuses (exit 125):

- an option it doesn't know, a value missing, an image without a digest, `--memory` or `--pids` out of range, and no `--`;
- a path that isn't clean and absolute, `/`, one holding a comma, a quote, a backslash or a control character, one with a symbolic link anywhere on it, one that is neither a folder nor a regular file, such as Docker's socket, one given twice, and any path inside a `--rw` folder, where a command could swap it for a link to elsewhere before the next container mounts it;
- `--env HOME` or `TMPDIR`, which it sets itself, and a `DOCKER_`, `LD_` or `DYLD_` variable, which would change how `docker` runs on the host;
- a current folder outside the mounted folders.

It runs `docker` from a fixed place, the first of `/usr/bin/docker`, `/usr/local/bin/docker`, `/opt/homebrew/bin/docker` and `/Applications/Docker.app/Contents/Resources/bin/docker` that is there, never one on `PATH`, with only a fixed `PATH`, an empty Docker configuration and the variables `--env` names. So a command's own `PATH`, `HOME` or `DOCKER_HOST` can't choose which program or which Docker runs it: it uses Docker's default socket, `/var/run/docker.sock`. Rootless Docker, and a Docker reached through `DOCKER_HOST` or a context, aren't supported.

It is built for Linux with Docker, such as a CI runner. On macOS it works with Docker Desktop, with the default socket allowed (Settings, Advanced, "Allow the default Docker socket to be used") and each mounted path in a folder Docker Desktop shares (`/Users`, `/Volumes`, `/private` and `/var/folders` by default). Paths are given without links there too, so `/private/tmp/x` rather than `/tmp/x`. An image for another platform than Docker's prints Docker's platform warning on stderr.

#### The sandbox proof

When the binding's `wrapper` is `proctor-sandbox`, as `[<folder>/proctor-sandbox, --image, <image>, ..., --]`, the cli driver checks its options when it starts, as the sandbox would, and that they end with `--`, after which the driver gives each command's program and arguments (CLI-02). It also refuses a command whose `fixed_env` sets an `LD_` or `DYLD_` variable, which would load a library into the sandbox on the host (CLI-02). The report then has `proof sandbox: proven`, naming the image, the folders, the variables and the limits.

The driver knows the sandbox by its SHA-256 alone. `scripts/build.sh` and the release build `proctor-sandbox` first and build its SHA-256 into the cli driver, whose own SHA-256 is built into `proctor` (INT-17), so nothing a pull request controls sits between the `proctor` the job pinned and the program that starts each container: the binding, which the job writes, names the wrapper and its options; the driver hashes the program when it starts and before every run; and the sandbox takes from a command only its program, arguments, folder and the variables `--env` names, never which Docker runs it or what Docker is asked for. A `proctor-sandbox` from another build, or any other wrapper, stays `sandbox: unproven`, and so does every wrapper under a cli driver built without `scripts/build.sh`.

`proven` covers what the driver asks Docker for. It doesn't prove Docker's own isolation, since the container shares the host's kernel, nor what the image holds beyond its digest, nor what the mounted folders hold, such as a token left in the checkout, which the job keeps out of them. A command with `network: none` runs the sandbox under the driver's restriction too, which `docker` doesn't mind, since it reaches Docker through its socket.

## File checks

The `fs` driver reads what a command or the application left on disk, such as a project a cli command generated, so a check needs no shell script that prints files as JSON: `fs.tree` lists the entries under a path, and `fs.read` reads one file as text, lines, JSON, YAML or a `.env` file. Both observe; the driver never writes. Its policy names the roots steps may read, and the binding gives each root its folder:

```yaml
# proctor/proctor.yaml
drivers:
  files:
    official: fs
    policy:
      roots: [work]
relations:
  - act: { driver: cli, target: project }
    shows:
      - { driver: files, target: root/work }
```

```yaml
# the binding
drivers:
  files:
    roots: { work: /tmp/proctor-work }
```

```yaml
- id: layout
  do: files.tree
  with: { root: work, path: "app-${run.id}", exclude: [.git] }
  expect:
    any: { $.entries: { path: go.mod, type: file } }
    none: { $.entries: { type: symlink } }
- id: compose
  do: files.read
  with: { root: work, path: "app-${run.id}/compose.yaml", format: yaml }
  expect:
    equal: { $.yaml.services.api.image: "app:dev", "$.yaml.services.api.ports[0]": "8080:8080" }
- id: no-local-env
  do: files.read
  with: { root: work, path: "app-${run.id}/.env.local" }
  expect:
    equal: { $.exists: false }
```

- A root is a name such as `work`; the policy names 1 to 16, each used by a step (FS-01). The binding's `roots` gives each of them a clean absolute path, and no other (FS-02), such as a folder under the instance's that `up` writes into the binding, as it gives a cli command's `values` ([Parallel instances](../guides/parallel-instances.md#give-each-instance-its-own-state)). `validate --binding` and `run` refuse a root inside the repository, the repository itself and a folder that holds it, compared as written and with links resolved, since the tested commit could plant there the files a step reads (exit 3, FS-02). Proctor gives the driver the repository; a binding that sets `drivers.<name>.repository` exits 3. A root must be a folder when the run starts, or the driver isn't ready, and isn't waited for.
- `root` is written as the policy names it, and `path` is relative to the root, `/`-separated, without `..`, `.`, an empty name, a backslash or a control character; validation refuses another (exit 3, FS-03), reading each `${...}` as one name, and at run time a path that breaks these rules once values are inserted is ERROR `invalid_request`. A path can hold `${run.id}`, saved values, identity values, `${instance.name}` and `${instance.index}`, but not `${secret...}` (FS-03) or `${fill(N)}`, which an fs step refuses anywhere in its `with` (HTTP-02). Without `path` a step reads the root itself.
- When the driver becomes ready it resolves each root's real path once, which the report's `proof rooted_reads: proven` names; a driver started again must find the same. Every read walks from the file system's root to that path and then to the step's path one name at a time, checking that each name is a folder, not a symbolic link, and that the folder it opened is the one it checked. A path that is a symbolic link reads as `type: symlink`, with the link's text in `target`, and is never followed; a path through one (`a/b`, with `a` a link) is ERROR `unsupported_result`, since the driver can't tell what it is without following it, and a root, or a folder on its way, that became a link is ERROR `query_error` (FS-04). A pipe, socket or device reads as `type: other`.
- The driver reads the content only of a regular file with one link. A file with more hard links (`links`) may share its content with a file outside the root, such as one of yours the tested program linked in, so `fs.read` of it is ERROR `unsupported_result` (FS-04), and `fs.tree` lists it without `sha256`. Hard links are counted on Unix only.
- `fs.read` takes `format`: `text` (the default), `lines`, `json`, `yaml` or `dotenv`. Its fact has `root`, `path`, `exists` and, for a path that is there, `type`, `mode` (four octal digits, such as `0644`, for a file or folder) and `target` (for a link); a file also has `size`, `links`, the `sha256` of the whole file and its content under the format's name: `text` with `text_truncated`, `lines` (each line without its `\n`; a `\r` stays), `json`, `yaml`, or `dotenv`, an object of texts. A path that isn't there, or that names something inside a file, has `exists: false`. A claim on another format's field, such as `$.text` with `format: yaml`, could never pass and is refused (exit 3, FS-03).
- `json` takes one JSON value with no repeated key. `yaml` takes one YAML document read by YAML 1.2's core schema, so `yes` and `2001-12-14` are texts and `0o17`, `0x1F` and `007` the numbers 15, 31 and 7, with no anchors, aliases, merge keys (`<<`), explicit tags or repeated keys, and no `.inf` or `.nan`, which JSON can't hold. `dotenv` takes lines of `NAME=value`, optionally after `export` and a space, with `#` comments and blank lines: a value is plain text, cut before a space followed by `#`, which starts a comment, `'single-quoted'` as written, or `"double-quoted"` with `\n`, `\t`, `\r`, `\"`, `\\` and `\$`, on one line, and `${...}` stays as written; a name set twice is refused. A file that doesn't parse that way, or isn't UTF-8, has `parse_error`, which says where and why, and no content, so every claim on its content fails, with the reason in the step's summary; `absent: [$.parse_error]` checks that it parses.
- Content is read up to 1 MiB. Past that, `text` keeps the first 1 MiB with `text_truncated: true`, `lines` lists the lines that end before the cut, and `json`, `yaml` and `dotenv` aren't parsed; each sets `overflow` and `overflow_reason`. A claim on a cut text fails (HTTP-13), and on a cut `lines` only `any`, `present` and checks on a line that is there are judged. `size` and `sha256` always cover the whole file.
- A value under a [sensitive name](../security-model.md#what-proctor-enforces) in `json`, `yaml` or `dotenv` is hidden and scrubbed from the run's output like any fact's ([Security model](../security-model.md#what-proctor-enforces)), so read a `.env` file with `format: dotenv`, not as text. The step's response excerpt holds the first 1 KiB of the file, except for `dotenv`, and its request excerpt the root's real path.
- `fs.tree` takes `depth` (1 to 64; 1 lists the folder's own entries), `sha256` and `exclude`, at most 32 names, each skipped with all it holds wherever it appears, such as `.git`. Its fact has `root`, `path`, `exists`, `type`, `mode` and `target` as `fs.read`'s, and for a folder `entries`, sorted by path, and `count`. Each entry has `path` (relative to the step's `path`), `type`, `size` and `links` for a file, `mode` for a file or folder, `target` for a link, and with `sha256: true` the `sha256` of each file with one link. Past 10,000 entries, past 12 MiB of answer, or, without `depth`, below 64 levels, the listing stops with `overflow: true` and `overflow_reason`, and every claim on `$.entries` or `$.count` but `any` and `present` fails.
- `fs.tree` also takes `after`, a path: it then lists only the entries whose path sorts after it, byte by byte, as `entries` are sorted, and `count` counts those. Its fact's `last_path` is the path of the last entry under the step's `path`, with `after` or without, `""` for an empty folder. Save it as a mark before an act and give it as `after` to read only what came after, such as the [`proctor-spy`](../guides/environments.md#watching-a-subprocess) records a run wrote, which are named by the time they were written (feature `fs.tree_after`):

  ```yaml
  - id: mark
    do: files.tree
    with: { root: spy }
    save: { mark: $.last_path }
  # ... the act that runs the program ...
  - id: new-records
    do: files.tree
    with: { root: spy, after: "${mark}" }
    expect: { equal: { $.count: 1 } }
  ```

- Both reads are verification steps, refused in setup (FIX-03), and need an expectation (EXE-03). They report `root/<root>` as their target, so they count as an act's state check through a relation, as above (INT-20). They read files, not the application, so an [invariant](../guides/specifications.md#environment-invariants) on them adds no app-log wait. The step's deadline bounds the read: hashing a large tree may need a longer step `timeout`. `proctor diff` lists a changed `roots` as `driver_policy_changed`.

- `fs.tree` (`root`, `path`, `depth`, `sha256`, `exclude`, `after`; fact `root`, `path`, `exists`, `type`, `mode`, `target`, `entries`, `count`, `last_path`, `overflow`, `overflow_reason`) and `fs.read` (`root`, `path`, `format`; fact `root`, `path`, `exists`, `type`, `size`, `mode`, `links`, `target`, `sha256`, `format`, `text`, `text_truncated`, `lines`, `json`, `yaml`, `dotenv`, `parse_error`, `overflow`, `overflow_reason`). Policy `roots`, 1 to 16 names; binding `roots: { <name>: <absolute path> }` for each, and `repository`, which Proctor sets. See [File checks](#file-checks).

## Desktop checks

The `desktop` driver works a native application the way a person does, in an X11 session inside a container: it presses and holds keys, types, plays a sound into a virtual microphone, reads and writes the clipboard, finds a window, and reads a window's text through AT-SPI, the accessibility interface GTK, Qt and other toolkits expose. It reaches the session through the binding's `wrapper`, such as `docker exec -i <container>`, and keeps one session open for the whole run, so a step costs a round trip over that session, about 10 ms, instead of a `docker exec` of its own, which takes 100 ms to several seconds on a loaded machine. Starting the application, reading its output and stopping it are the cli driver's [processes](#processes), through a cli `wrapper` that runs the command in the container, such as through `docker exec -i <container>` when the container mounts the program at the path the cli driver checks. `docker exec` doesn't pass SIGTERM on or stop the program when it is stopped itself, so such a wrapper must stop what it started in the container, as [CLI checks](#cli-checks) says. Files it writes are the [fs driver's](#file-checks).

```yaml
# proctor/proctor.yaml
drivers:
  desktop:
    official: desktop
    policy:
      windows:
        editor: { title: Notes, class: notes }
# the binding
drivers:
  desktop:
    wrapper: [/usr/bin/docker, exec, -i, notes-desktop]
```

```yaml
- id: type
  do: desktop.type
  with: { window: editor, text: "note ${run.id}" }
  expect: { equal: { $.window: editor } }
- id: shown
  do: desktop.text
  with: { window: editor }
  expect:
    equal: { $.found: true, $.focused.text: "note ${run.id}" }
- id: dictate
  do: desktop.keys
  timeout: 10s
  with:
    window: editor
    keys: [{ down: ctrl+shift }, { wait_ms: 1500 }, { up: ctrl+shift }]
    audio: { file: sounds/speech.wav, start_ms: 100 }
  expect:
    equal: { $.audio_finished: true }
```

### The desktop image

[`drivers/desktop/image/`](../../drivers/desktop/image/Dockerfile) is the recipe of an image to build the application's on. Build it from the release you run, then install the application on top of it:

```sh
docker build -t proctor-desktop "https://github.com/bezmoradi/proctor.git#v$VERSION:drivers/desktop/image"
```

```dockerfile
FROM proctor-desktop
USER root
RUN apt-get update && apt-get install -y --no-install-recommends notes && rm -rf /var/lib/apt/lists/*
USER desktop
```

- It is Debian 12 with Xvfb, xdotool, xclip, PulseAudio, a session D-Bus with AT-SPI, and Python 3 with python3-xlib and the AT-SPI bindings, which the driver's helper uses. It runs as the user `desktop` (uid 1000).
- Its entry point runs under tini, which reaps the processes the session leaves, such as the `xclip` that held an earlier clipboard text, and starts the X server on `DISPLAY=:99` at `PROCTOR_DESKTOP_SCREEN` (`1280x800x24`), the session bus at `DBUS_SESSION_BUS_ADDRESS`, and PulseAudio with two null sinks: `proctor_mic`, the virtual microphone, whose monitor is the default source `proctor_mic_source`, so an application that records from the default source hears what the driver plays, and `proctor_speaker`, the default sink. It writes `/tmp/proctor-desktop/ready` once all three answer, then runs the image's command (`sleep infinity` by default), such as the application.
- There is no window manager: a window gets the keyboard when a step names it in `window`, and the window keeps the size and place the application gives it.
- GTK 3 applications expose their text through AT-SPI without more setup. A Qt application needs `QT_LINUX_ACCESSIBILITY_ALWAYS_ON=1` in its environment, and Chromium and Electron need `--force-renderer-accessibility`; without it, `desktop.text` finds the window with `found: false`.
- An image of your own works too when it has these programs and modules, sets the same variables and reaps orphaned processes, such as with `docker run --init`: the driver sends its helper with each session, so the image holds none of the driver's code, and an image built from an earlier release's recipe keeps working.

### The binding and the session

- `wrapper: [<absolute path>, <args>...]` is required: the program that reaches the session, then its arguments, such as `[/usr/bin/docker, exec, -i, notes-desktop]`. The driver starts it once with `python3 -u -c` and a short loader after the arguments, and sends its helper, sha256 in `proof helper`, over the wrapper's stdin, so the wrapper must pass stdin and stdout through unchanged, as `docker exec -i` does (without `-t`). The wrapper must be a clean absolute path to an executable regular file, not looked up on `PATH`, with at most 64 arguments, and outside the repository's unprotected tree, since it runs on Proctor's machine (exit 3, DESKTOP-04); in authoritative mode it must be outside the checkout altogether (MODE-01). It runs with only `PATH`, `HOME` and `TMPDIR`, so `docker` finds its context in `HOME`; give a wrapper script for anything else, such as `DOCKER_HOST`. The driver hashes it when it starts and each time it starts a session, and `proof wrapper` names it with its arguments and SHA-256; a wrapper whose SHA-256 changed makes the step ERROR `invalid_request` (DESKTOP-04).
- `audio_sink`, optional, is the PulseAudio sink that feeds the virtual microphone, `proctor_mic` by default. No key may end in `_env`, since the driver takes no secret from the binding (DESKTOP-04), and Proctor sets `repository`, as for the cli driver.
- The session starts when Proctor waits for the driver to be ready, which it is once the helper answers and the X display and xdotool work; its detail names what is missing, such as xclip or AT-SPI, whose steps then fail. A session that can't start, such as through `docker exec` to a container that isn't running, keeps the driver not ready, and the message quotes what the wrapper wrote, such as `No such container: notes-desktop` (DESKTOP-05). Each [instance](../guides/parallel-instances.md) has its own driver and so its own session, through its own binding's wrapper.
- A session that ended, such as when the container restarted, is started again by the next step, and so is one the driver ended because the helper didn't answer by a step's deadline (ERROR `timeout`, DESKTOP-05). The helper stops what it runs at the step's deadline itself, so a step that overruns, such as a sound longer than the step's `timeout`, is ERROR `timeout` and the session goes on.

### Desktop operations

- A step names a window by an alias of the policy's `windows`, each with at least one of `title` (the whole title), `title_prefix` and `class` (the instance or class name of `WM_CLASS`), all of which a window must match. Only windows that are showing match. `desktop.keys` and `desktop.type` with `window` give that window the keyboard first, and refuse to send anything when no window or more than one matches (ERROR `query_error`); without `window` they go to whichever window has it. A window written through `${...}` is refused (DESKTOP-01), and so are an alias the policy doesn't have and one no step uses (DESKTOP-02).
- `desktop.keys` (act): `keys`, a list of 1 to 64 entries, each exactly one of `press` (press and release), `down`, `up` and `wait_ms` (1 to 60,000); a key is an X keysym name, such as `Return`, `BackSpace`, `F5` or `a`, or a combination joined with `+`, such as `ctrl+shift+a`, written as a value. Every `down` needs a later `up` of the same keys, and an `up` an earlier `down`, so no key stays held after the step; the waits add up to at most 60 s (DESKTOP-01). The whole chain runs as one xdotool command in the session, so a hold lasts what its waits say, however long a step takes to reach the session. `audio`, optional, plays `file` into the virtual microphone `start_ms` (0 by default) after the chain starts, such as speech while a push-to-talk key is held, and stops it when the chain ends; `start_ms` must be below the chain's waits (DESKTOP-01). Fact `keys` (the number of entries), `window`, `duration_ms` (how long the chain ran in the session), and with `audio` also `audio_started_ms`, `audio_ms` (how long the sound played) and `audio_finished` (whether it played to its end before the chain ended). A step whose deadline comes before the chain's waits plus 500 ms is ERROR `timeout` at once, pressing nothing, and says the `timeout` it needs; a chain stopped at the deadline has its held keys released.
- `desktop.type` (act): `text` (1 to 10,000 characters), `window`, and `delay_ms` between characters (0 to 1,000, 12 by default). Fact `chars`, `window` and `duration_ms`. `text` takes a [declared secret](specifications.md#where-a-secret-may-stand), such as a password, which reaches the driver in the clear and appears in no fact, summary or excerpt: the request excerpt says only how many characters it typed.
- `desktop.audio` (act): plays `file` into the virtual microphone and returns when it has played. Fact `file`, `sound_ms` (the sound's length from its header) and `duration_ms`. A sound, here and in `desktop.keys`, is a WAV file inside `proctor/`, named relative to it and ending in `.wav` (DESKTOP-01), of at most 8 MiB, which Proctor reads and hashes before the run as it does an http `body_file` (INT-13); one without a RIFF WAVE header is ERROR `invalid_request` when the step runs.
- `desktop.clipboard` (observe): `selection`, `clipboard` (the default) or `primary`. Fact `selection`, `text` (cut at 1 MiB, with `text_truncated`), `empty`, and `owned`, false when no program holds the selection or it offers no text.
- `desktop.set_clipboard` (act): `text` (at most 1 MiB, which may be empty) and `selection`; fact `selection` and `chars`. It replaces what the selection held, such as what the application copied, so it is destructive on a fixed target, and needs an earlier `desktop.clipboard` read of the same selection that guards it (EXE-09). `text` takes a declared secret, as `desktop.type`'s does.
- `desktop.window` (observe): `window`. Fact `window`, `found`, `count` (how many showing windows match) and, for the first match, `title`, `class`, `instance`, `x`, `y`, `width`, `height` and `focused`, whether it or a window inside it has the keyboard.
- `desktop.text` (observe): `window`. It finds the window as `desktop.window` does, failing when none or several match (ERROR `query_error`), then the application's frame with that title on the AT-SPI bus, from the window's process when the window names it, and walks the frame's accessible tree, up to 64 levels deep, until 2,000 nodes or 4 MiB of text, with each node's text cut at 65,536 characters. Fact `window`, `found` (false when no such frame is on the bus, such as an application whose accessibility is off), `title`, `nodes`, each with `role` (such as `text`, `label` or `push button`), `name`, `text` for a node with text, such as an entry's content or a label's, and `focused`, `editable`, `checked` and `showing`; `text`, the showing nodes' texts joined with line feeds; `focused`, the node that has the keyboard, or `null`; and `truncated`, when the walk stopped before the end of the tree. Match a node with `any`, such as `any: { $.nodes: { role: label, text: "Saved" } }`.
- Targets: `desktop.keys` and `desktop.type` with `window` act on `display/window/<alias>`, and `desktop.keys` also on `display/clipboard` and `display/primary`, since a key such as Ctrl+C can copy; without `window`, and for `desktop.audio`, on `display`, the whole session, since what they change can show anywhere. `desktop.window` and `desktop.text` read `display/window/<alias>`, and `desktop.clipboard` and `desktop.set_clipboard` `display/clipboard` or `display/primary`. So a read of the window, or of any window or selection after an act on `display`, is the act's state check (EXE-07); an effect that shows elsewhere, such as in the application's output, needs a [relation](specifications.md#state-checks-across-drivers). The reads are verification steps, refused in setup (FIX-03), and `desktop.type`'s and `desktop.set_clipboard`'s `text` is data FIX-05 checks.
- The driver acts only on the session the wrapper reaches. It doesn't speak Wayland, and works with one display, the `DISPLAY` the image sets.

- `desktop.keys` (`keys`, `window`, `audio` with `file` and `start_ms`; act; fact `keys`, `window`, `duration_ms`, `audio_ms`, `audio_started_ms`, `audio_finished`), `desktop.type` (`text`, `window`, `delay_ms`; act; fact `chars`, `window`, `duration_ms`), `desktop.audio` (`file`; act; fact `file`, `sound_ms`, `duration_ms`), `desktop.clipboard` (`selection`; observe; fact `selection`, `text`, `empty`, `owned`, `text_truncated`), `desktop.set_clipboard` (`text`, `selection`; act, destructive; fact `selection`, `chars`), `desktop.window` (`window`; observe; fact `window`, `found`, `count`, `title`, `class`, `instance`, `x`, `y`, `width`, `height`, `focused`) and `desktop.text` (`window`; observe; fact `window`, `found`, `title`, `nodes`, `text`, `focused`, `truncated`). Policy `windows: { <alias>: { title, title_prefix, class } }`, at most 32, optional; binding `wrapper`, `audio_sink`, and `repository`, which Proctor sets. See [Desktop checks](#desktop-checks).
