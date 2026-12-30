# HTTP, WebSocket, gRPC and MCP drivers

The drivers for the interfaces an application serves: `http` (with server-sent events and long polling), `ws`, `grpc` and `mcp`.

## http

- `http.request`: `method` (`GET`, `HEAD`, `OPTIONS`, `POST`, `PUT`, `PATCH`, `DELETE`), `path`, `query`, `headers`, `header_lines` and `chunked` (see [Headers and chunked bodies](#headers-and-chunked-bodies)), a body, `trace` (true sends a fresh sampled `traceparent`), `timing` (true adds `duration_ms`, see [Response time](#response-time)), `host` and `replay_cookie` (see [Host names and cookies](#host-names-and-cookies)), and optionally `as` or `on` for a cookie jar; fact `status`, `headers`, `header_lists` (each value list split at commas), `set_cookies` (see [Host names and cookies](#host-names-and-cookies)), `body` or `body_text`, `body_truncated`, and `body_invalid`, why a body that looks or claims to be JSON wasn't read as JSON, with `trace: true` `trace_id`, and with `timing: true` `duration_ms`. Binding `base_url`, `user_agent` (required), `ready_path`, `virtual_hosts`, `ca_bundle`, `headers` and `secret_headers` (see [The http binding](#the-http-binding)).
- `http.burst`: several requests sent at once, for what only happens when they race ([Requests at once](#requests-at-once)).
- http limits: a response body over 10 MiB is ERROR `response_too_large`; redirects aren't followed, proxies are ignored and compression is off; a `HEAD` step asserts only status and headers; specifications can't set `Host`, `User-Agent`, `Authorization`, `Proxy-Authorization`, `Cookie`, `Content-Length` or `Transfer-Encoding`; a path with `?`, `#`, `\`, a space, a control character, `%2F`, `%5C` or a `.` or `..` segment is refused; a header name with capital letters in an `expect` or `save` path is refused, since facts hold them in lower case (HTTP-08); `set-cookie` is redacted.

The driver reads a response body by what it holds, not by its `Content-Type`: a body that parses as JSON is `$.body`, whatever type it claims, and any other body is `$.body_text`. So a JSON error sent as `text/plain` is `$.body`, with no `$.body_text`, and a text answer such as `42` or `true` is the JSON number or boolean. To check the type an answer claims, assert `$.headers.content-type`.

A body that claims to be JSON but isn't valid JSON, has a duplicate key or holds bytes that aren't UTF-8 text or an escape for half a character, such as `\ud800` without its other half, is kept as `$.body_text` with the reason in `$.body_invalid`, and every assertion on a `$.body` path then fails, `absent` and `never` included (HTTP-10).

Every `http.request` step expects its status in `equal`, `equal: { $.status: <code> }`, a whole number from 100 to 599; a step with only `matches`, `excludes`, `differs` or another matcher is refused (EXE-03, `expect.equal["$.status"] is required`). A 2xx step must also claim what the response holds (EXE-03): `equal`, `contains`, `keys`, `length`, `unordered`, `any`, `none`, `count`, `at_least` or `at_most` on `$.body`, `$.body_text` or a path below them, or on a header (`$.headers.<name>`, `$.header_lists.<name>` or `$.set_cookies.<name>`); a `matches` there whose pattern doesn't match every one of a few unrelated short texts (`x`, `7`, `-`, `{}`, `aZ_9` and `é`), so `.+` and `(?s).*` don't count; or `present` of a path below `$.body` or of a header other than `connection`, `content-length`, `content-type`, `date`, `keep-alive`, `server` and `transfer-encoding`, which nearly every response carries. `absent`, `excludes` and `differs`, `present` of `$.body` or `$.body_text`, and claims on `$.status`, `$.body_invalid`, `$.body_truncated`, `$.trace_id` or `$.duration_ms` pass for almost any answer, so they don't count. For a response without a body, such as a `DELETE` answering 204, assert that the body is absent with both paths, `absent: ["$.body", "$.body_text"]`: a JSON body is `$.body` and any other is `$.body_text`, so the pair fails on any body, and it counts as the claim. Either path alone is refused, since `absent: [$.body]` passes a text body. A 304 needs only its status, like every 3xx.

A claim about a whole list on a `GET`, or on a POST the policy declares a read (`reads`, below), is refused unless the request is scoped to the scenario's own records (HTTP-09): `length`, `unordered`, `count` (except one whose `where` holds `${run.id}`, a `${uuid.<label>}` or a saved value), and `equal` with a value that is or holds a list, on `$.body` or below it. The request is scoped when its path, query, `host` or body holds `${run.id}`, a `${uuid.<label>}` or a saved value, such as `GET /api/lists/l-${run.id}/items` or `query: { owner: "${user_id}" }`, and so is a claim whose path has a filter holding one. A literal query, such as `page: "1"`, doesn't scope it: the list can still hold records other runs made, which can make the claim pass or fail. Only when the API can't filter, waive HTTP-09 on the step with the reason, which weakens the check.

When an `equal` on `$.status` fails, the report shows the response's top-level `error` and `message`, or the start of the body, scrubbed and cut at 4096 bytes (`response` in the JSON report). Progress lines name a table's row as `<table>/<case>`.

An http request sends at most one body: `body` (JSON), `body_text` (text as written), or one of three forms for bytes that aren't JSON or text (HTTP-14):

```yaml
- { method: POST, path: /api/images, headers: { Content-Type: image/png }, body_base64: iVBORw0KGgoA//4A }
- { method: POST, path: /api/catalog/import, headers: { Content-Type: application/gzip }, body_fill: { bytes: 314572800, pattern: x } }
- { method: POST, path: /api/catalog/import, headers: { Content-Type: application/gzip }, body_file: fixtures/malicious-catalog.tar.gz }
```

- `body_base64` is standard base64 with `=` padding; spaces and line breaks are ignored, so a long value can be a YAML block. Validation refuses invalid base64, an empty body and more than 8 MiB.
- `body_fill` repeats a pattern of 1 to 64 bytes, `pattern` as text or `pattern_base64` for any bytes, to exactly `bytes`. The driver streams it, so a 1 GiB fill never sits in memory, and hashes it for the report while the request is sent; when the answer arrives but the hash isn't done by the step's deadline, the step is ERROR `timeout` and the driver keeps running.
- `body_file` is a file inside `proctor/`, named relative to it, of 1 byte to 8 MiB. Its path can't be absolute, hold `..` or `${...}`, or end in `.yaml` or `.yml`, and neither the file nor a folder above it can be a symbolic link, even one that stays inside `proctor/` (INT-13). Proctor reads it from the commit or working tree it validates, records its sha256 in the report's `provenance.sha256`, reads it again before the step and refuses the step, sending nothing, if its bytes changed since validation.

These three need a `Content-Type` in `headers` or `header_lines`. Every body is bounded by `max_body_bytes` in the http driver's policy (16 MiB when absent, at most 1 GiB); validation refuses one of these three over it, and a `body` or `body_text` over it is ERROR when sent, since its size is known only once values are inserted:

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

A step whose method and path, as written in the specification, equal an entry is a read: it can be the state check after a write, `eventually`, `consistently` and `never` can poll it, HTTP-09 applies to it, and it can't waive EXE-07. Entries take only method POST (PUT, PATCH and DELETE change state, so they can't be declared reads) and a path without a query string; a bad entry fails `validate` and `run` with exit 3. `proctor diff` lists each added entry as a `read_declared` weakening. Without `reads`, every request is judged by its method.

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

A write's state check must read what the write changed (EXE-07): a later read on the same driver of the same path, or of a path above or below it by whole segments (`GET /things/${id}` after `POST /things`), expecting a status that describes the resource (2xx, 3xx, 404, 409, 410, 412 or 423, not 400, 401, 403, 405, 422 or 5xx), and [tied to the write](../specifications.md#reads-tied-to-the-act). A read that shows a write on another path says so with `shows`, on a `reads` entry or, for a GET, in the policy's own `shows` list, writing `{}` where a step's path has `${...}`:

```yaml
policy:
  reads:
    - { method: POST, path: /api/cart, shows: [/api/add-item, /api/remove-item] }
  shows:
    - { path: "/v1/users/{}/messages", acts: [/v1/messages/mark-read] }
```

Here `{}` stands for one whole `${...}` and nothing beside it: a step that reads `/shelves/s-${run.id}` needs the entry `/shelves/s-{}`, and `/shelves/{}` isn't used by it (HTTP-12). In a [relation's target](../specifications.md#state-checks-across-drivers), `{}` matches any text within a segment.

`proctor diff` lists each added path as a `state_check_declared` weakening.

A POST that deletes or overwrites what it names can be declared in the policy's `destructive` list, so EXE-09 guards it like a DELETE:

```yaml
policy:
  destructive:
    - { method: POST, path: /api/remove-item }
```

Such a request still acts and needs its state check. Its target is its path and its body, so it is fixed unless one of them refers to `${run.id}` or a saved value. Entries take only method POST and a path without a query string, and can't also be in `reads`. `proctor diff` lists an added entry as `destructive_declared` and a removed one as a `destructive_removed` weakening.

A driver whose target is itself a Proctor simulator, as in Proctor's own checks, takes `sim_target: true` in its policy, which an authoritative run refuses ([Simulators standing in for the application](fakes.md#simulators-standing-in-for-the-application)).

Every entry must be used by a step of the listed specifications, or `validate` and `run` fail with exit 3 (HTTP-12), so an entry left behind after a route is renamed can't quietly apply to a route added later on its path. A `reads` or `destructive` entry is used when some step, a table's row included, sends that request. A `shows` path is used when, in one scenario, a read that shows it checks an act on that path: after the act as its state check (not necessarily the first one), or before a destructive act on a fixed target as its guard, with an expectation and an outcome that reads state. Drivers sharing a policy through `policy_from` share its uses.

### Headers and chunked bodies

`headers` maps each name to one value. `header_lines` is a list of `{ name, value }`, each sent as a line of its own, so a header can be repeated, and a table's column can give a name (feature `http.header_lines`):

```yaml
with:
  method: POST
  path: /api/orders
  headers: { Connection: "${row.header}" }
  header_lines:
    - { name: X-Forwarded-For, value: 10.0.0.1 }
    - { name: X-Forwarded-For, value: 10.0.0.2 }
    - { name: "${row.header}", value: spoofed }
  body: { id: "${run.id}" }
  chunked: true
```

- Lines of one name keep their order. A name can't also be in `headers`, and takes `${row.<column>}` but no other reference (EXE-01). What `headers` can't set, `header_lines` can't either. Its lines replace a binding header of the same name.
- `Connection` can be set, to check that the application or a proxy drops the headers it names (feature `http.connection_header`). An answer over HTTP/2, which has no such header, needs it left out: the client refuses to send any value but `close` and `keep-alive`, and the step is ERROR.
- `chunked: true` sends the body with `Transfer-Encoding: chunked` and no `Content-Length`, as a client that doesn't know the length does (feature `http.chunked`). It needs a body (HTTP-14). Over HTTP/2 the body only loses its `Content-Length`.

### Requests at once

`http.burst` sends 2 to 50 copies of a request at once, over HTTP/1.1 each on a connection of its own, and answers once all are answered (feature `http.burst`). Use it to check that two orders can't take the last item, or that a repeated idempotency key makes one payment:

```yaml
- id: race
  do: api.burst
  identity: customer
  with:
    method: POST
    path: /api/orders
    copies:
      - { body: { item: last, by: "a-${run.id}" } }
      - { body: { item: last, by: "b-${run.id}" } }
  expect:
    count:
      $.answers:
        - { where: { status: 201 }, is: 1 }
        - { where: { status: 409 }, is: 1 }
```

- It takes `method`, `path`, `query`, `headers`, `header_lines`, `body` or `body_text`, `chunked` and `host`, as `http.request` does, and `copies`: how many to send, or a list with what each copy changes. A copy may give `query`, `headers`, `header_lines` and `body` or `body_text`, each replacing the whole of the step's; `{}` changes nothing.
- A copy may also be a different request: `method`, `path`, `identity` and `on` replace the step's (feature `http.burst_requests`; [an example with two people](../../guides/specifications.md#two-people-at-once)). A copy with an `identity` sends only that identity's credential. All copies go to the step's `host`. A copy can't leave out a body the step gives, so when only some copies have one, give it in those.
- The rules look at each copy on its own. A copy that deletes or overwrites a fixed target needs its own guard (EXE-09), and what each copy changes needs a later read that is tied to the step (EXE-07). The policy's `destructive` list and [relations](../specifications.md#state-checks-across-drivers) apply to each copy's own request.
- The fact is `answers`, a list in the copies' order, each with what a request's fact holds, such as `$.answers[0].status`. The answers' bodies together are at most 10 MiB, split evenly. One request without an answer makes the step ERROR, though the others may have been handled.
- It must claim a status: `any` or `count` on `$.answers` with `status`, or `equal` on one answer's (EXE-03). Which copy wins a race isn't fixed, so prefer `count`.
- When copies differ in `method`, `path`, `identity` or `on`, the status of every answer must be claimed (EXE-03), so none goes unseen: `equal` on each answer's status, or `count` claims on different statuses whose `is` adds up to the number of copies. When an answer may rightly be one of several, name them with `matches`, such as `matches: { "$.answers[1].status": "201|403" }`; a pattern that a 5xx status meets doesn't count.
- When every copy is a `GET`, `HEAD` or `OPTIONS`, it observes, but is never a state check. Otherwise it acts, so a later step must read what it changed (EXE-07), and `reads` doesn't apply to it.
- With `on: <jar>`, every copy without an `on` of its own sends the cookies the [cookie jar](#host-names-and-cookies) held before the burst, and the jar keeps what the answers set (feature `http.burst_jar`). The answers' cookies go in as they arrive, so when several set the same cookie, the last to arrive stays, as in a browser. `as` can't open a jar on a burst: sign in with an `http.request` first.
- It takes no credential variant (AUTH-06), `trace`, `timing` or raw body.
- **What a pass means:** all are sent within moments of each other, but nothing makes the application handle them at the same time, so a pass shows only that the race didn't happen this time. Proctor opens every connection before it sends the first request, for at most 1 second, so on one machine ten copies arrive within about a millisecond; over a network, the copies are as far apart as it carries them. Over HTTP/2, which an `https` server may choose, all copies share one connection, so a load balancer that spreads connections sends them all to one replica. When the moment that matters is short, give more copies, or make that moment longer in the test environment, such as with a pause the application takes only there.

### Response time

`timing: true` on an `http.request` adds `$.duration_ms` to its fact: the whole milliseconds, rounded down, from just before the request is sent to the last byte of the response body, on the driver's monotonic clock. It includes opening the connection and the TLS handshake when the request needs a new one, sending the request body, the network both ways and the driver's own scheduling, so it is never less than the server's time in whole milliseconds, and on a loaded machine it can be noticeably more. An `at_least` that fails shows that the answer came sooner, such as a timing pad that a path skips; an `at_most` that fails may come from the machine. The value changes on every run, so a transcript of such a step needs a `scrub` rule with `path: $.duration_ms` (see [Approved transcripts](../../guides/approvals.md#approved-transcripts)):

```yaml
- id: unknown-email
  do: http.request
  identity: anonymous
  with: { method: POST, path: /api/sign-up, body: { email: "taken-${run.id}@example.test" }, timing: true }
  expect:
    equal: { $.status: 202, $.body.status: check_your_inbox }
    at_least: { $.duration_ms: 2000 }
# ... and a later step that reads what the sign-up changed (EXE-07)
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

- `ca_bundle` is the absolute path of a PEM file, at most 1 MiB, holding the CA certificates that sign the server's certificate, such as `proctor-sim http`'s `--ca-out` file. With it, an `https` `base_url` trusts only those certificates, not the system's; without it, the system's. It is refused for an `http` `base_url`, and a file that can't be read, isn't a regular file or holds no certificate is refused (exit 3). TLS 1.2 is the minimum. A certificate the driver doesn't trust is ERROR `unreachable`, naming `ca_bundle`.
- `headers` are sent, as written, on every request, stream and `ready_path` check of the driver, and show in the report's request excerpts. `secret_headers` maps a header name to a key, in lower-case letters, digits and `_`, whose `<key>_env` names the variable that holds the value, which Proctor scrubs from its whole output like every binding `_env` value: the report shows it nowhere, the request excerpt shows `[hidden]`, and a fact that holds it shows `[redacted]`; a fake service's record of a request the application sent that holds it fails the read ([HTTP simulator](fakes.md#http-simulator)). Use them for what an environment requires of every request, such as an edge or gateway secret, a tenant header or an API version, not for who is calling.
- A step's own header of the same name, in any case, replaces a binding header for that step, such as a wrong edge secret to check that the edge refuses it; a header named in `secret_headers` is still shown as `[hidden]`.
- The binding can't set `Authorization`, `Proxy-Authorization` or `Cookie` (AUTH-02: credentials come from identities, cookies from a jar), `Host` (HTTP-05), `User-Agent` (HTTP-04, use `user_agent`), `Content-Length`, `Transfer-Encoding` or `Connection` (EXE-01), `Content-Type`, which belongs to the step's body, or `traceparent`, which `trace: true` sends. A header given twice in any case, an empty one, one with a line break or control character, more than 32 of them, a `secret_headers` key whose `_env` isn't set, a secret shorter than 4 characters (it couldn't be hidden), and an `_env` key no `secret_headers` entry names are refused (exit 3), the messages naming the variable, never its value.

## Host names and cookies

An application that serves each resource at a host name of its own, such as `http://<id>.localhost:8080`, behind a one-time code exchanged for a cookie, is checked with `host`, `virtual_hosts` and a cookie jar. The policy's `shows` entry makes the page's read the state check of the request that made the box:

```yaml
# proctor/proctor.yaml
drivers:
  http:
    official: http
    policy:
      shows:
        - { host: "{}.localhost", path: /, acts: [/api/boxes] }
```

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
    identity: anonymous
    as: tab
    with: { method: GET, host: "${box}.localhost", path: /, query: { code: "${code}" } }
    expect: { equal: { $.status: 303 }, present: [$.headers.set-cookie] }
  - id: page
    do: http.request
    identity: anonymous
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
# ... a step that signs in with as: browser, so the jar holds a refresh token
- id: refresh
  do: http.request
  identity: anonymous
  on: browser
  with: { method: POST, path: /api/auth/refresh }
  expect: { equal: { $.status: 200, $.body.token_type: Bearer } }
- id: reuse-old-token
  do: http.request
  identity: anonymous
  on: browser
  with: { method: POST, path: /api/auth/refresh, replay_cookie: { name: refresh_token } }
  expect: { equal: { $.status: 401, $.body.error: session_revoked } }
# ... and a later step that reads the session, to check that the refused token changed nothing (EXE-07)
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
- `http.frames`, `ws.messages`, `redis.messages`, `kafka.messages`, a fake's `received`, `otel.spans`, `otel.logs` and `browser.page` report what has arrived so far. `eventually` on one of them with only `none`, `absent`, `excludes`, `at_most`, a zero `count` or `length`, `equal` to false, 0 or an empty value, or `differs` from anything else is refused (exit 3, TIME-14): it would pass at the first sample, before anything arrived. A lower bound on a time, a fact whose name ends in `_ms` such as `duration_ms`, doesn't count as a claim that waits: it holds once time goes by, whether or not anything arrived. Use `consistently` or `never`, or add a claim that waits, such as `equal: { $.closed: true }` or `length: { $.traces: 1 }`.
- The stream is closed at the end of the scenario, passed, failed or errored. A value at a sensitive path in a frame (`json.api_token`) is scrubbed from the frame's `text`, `body_text` and the excerpt too.

## ws

- `ws.connect` (with `as`): `path`, `query`, `headers`, `subprotocols`, `auth` (where the credential goes: `subprotocol`, the default, `query:<name>` or `header:<name>`) and `no_origin`; fact `connected`, `status`, `subprotocol`, `headers`, `body_text`, the first 1,024 bytes of the body a refused handshake answers with, and `body_truncated`, true when the body goes on, or may go on because its length isn't given and 1,024 bytes came. `ws.send` (with `on`) takes exactly one of `json` and `text`; fact `sent`. `ws.messages` (with `on`): `count`, `messages` (`type` `text` or `binary`, `text`, `json`), `closed`, `close_code`, `close_reason` and `overflow`, set past 10,000 frames or 12 MiB (see [Streams](#streams)). Binding `base_url` (`ws`, `wss`, `http` or `https`), `origin` (sent as `Origin` unless `no_origin`), `ready_path` and `ca_bundle`, as in [The http binding](#the-http-binding) but refused unless `base_url` is `wss` or `https` (feature `ws.ca_bundle`); policy `sim_target` ([Simulators standing in for the application](fakes.md#simulators-standing-in-for-the-application)). A connection always speaks HTTP/1.1, which a WebSocket handshake needs.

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
```

```yaml
# the binding
drivers:
  orders:
    target: 127.0.0.1:50051
    plaintext: true
    user_agent: proctor-e2e
```

```yaml
# a scenario's steps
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
- An answer of more than 4 MiB, or a response over 8 MiB as JSON, is ERROR `response_too_large`. A call that gets no answer by the step's deadline, which is the call's gRPC deadline, is ERROR `timeout`, and a server that can't be reached, such as one refusing the connection or failing the TLS handshake, ERROR `unreachable`, naming `ca_bundle`, `server_name` or `plaintext` when the cause points to one; a server that ends the connection before it sent its status, headers or responses included, is ERROR `unreachable` too; only a server's own `UNAVAILABLE` or `DEADLINE_EXCEEDED` answer, or the `UNAVAILABLE` gRPC reads from a proxy's HTTP status, such as 503, is a fact. So is the status every gRPC client reads from a stream that was reset or that ended without one while the connection stayed up, such as `INTERNAL`, except a refused stream, which is `unreachable`.
- `${fill(N)}` may stand in `message`, `messages` and `metadata` values, and nowhere else in a grpc step's `with` (HTTP-02), so a step can check the server's size limit. The driver sends a request message of up to 16 MiB, so the server's own limit, 4 MiB by default in gRPC, is what refuses a larger one, and its `RESOURCE_EXHAUSTED` answer is a fact; a message over 16 MiB is ERROR `invalid_request`, with nothing sent (GRPC-01).
- The step's identity is sent as `authorization` metadata (`Bearer <token>`, or the header value), and the report shows it as `[hidden]`. Metadata keys are lower case, as gRPC sends them; a specification can't set `authorization`, `proxy-authorization` or `cookie` (AUTH-02), `user-agent`, a key starting with `grpc-`, or one the client sets (`content-type`, `te`, `host`, `connection`, `transfer-encoding`, `content-length`), and a value must be printable ASCII, except under a key ending in `-bin`, whose value is the base64 of the bytes to send (GRPC-01). A step's key replaces the binding's key of the same name for that step. A declared secret may stand in `metadata`, `message` and `messages` ([Where a secret may stand](../specifications.md#where-a-secret-may-stand)).
- A method that acts has the policy's targets, and a later read with one of them, or one above or below it in `/` segments, is its state check (EXE-07): a method that observes them, or a read on another driver that a [relation](../specifications.md#state-checks-across-drivers) names. A read is a state check only when it expects `OK`, `NOT_FOUND`, `ALREADY_EXISTS` or `FAILED_PRECONDITION`, the codes that describe the resource. A method that observes without `targets` reads `method/<service>/<method>`. A destructive method on a fixed target, one whose `message`, `messages` and `metadata` hold neither `${run.id}` nor a saved value, needs an earlier read of one of its targets that guards it (EXE-09), and FIX-05 checks the values in `message` and `messages`.
- Policy: `protos`, the `.proto` files to compile, at most 200 and 8 MiB together, as clean paths relative to `proto_root`, a folder relative to `proctor/` (`proctor/` itself when left out), written out rather than through `${...}`. Imports are resolved among the files `protos` names, by their path relative to `proto_root`, so list every file an import reaches, except those the driver has built in: `google/protobuf/*.proto`, `google/api/annotations.proto`, `google/api/http.proto`, `google/rpc/status.proto` and `google/rpc/error_details.proto`. Proctor reads the files from the commit or working tree it validates, records their sha256 in the report's `provenance.sha256`, and passes them to the driver, which compiles them as it starts with a pure-Go compiler; a file that isn't there, protos that don't compile and `proto_files`, the key Proctor passes them in, written in `proctor.yaml` are refused (GRPC-03). `methods` maps `<service>/<method>`, or `<service>/*` for every method of a service that no entry of its own names, to `{ kind, targets, destructive }`, at most 200 entries, written as for [mcp](#mcp)'s tools: `kind` is `act` or `observe`, an act needs `targets`, and only an act can be `destructive`. An entry naming a service or method the protos don't define is refused (GRPC-03), and so are a call on a method no entry declares and an entry no step uses (GRPC-02). `health: { service: <name> }` makes the driver ready once `grpc.health.v1.Health/Check` for that service, or for the whole server with `health: {}`, answers `SERVING`; a server that doesn't serve the health service keeps it not ready, saying so. Without `health`, the driver is ready at once. `sim_target: true` lets `target` be a Proctor simulator ([Simulators standing in for the application](fakes.md#simulators-standing-in-for-the-application)).
- The driver never asks the server to describe its API through gRPC server reflection: the protos under `proctor/` are what review approves, and a server that describes itself would let a change to the application decide what its checks send and expect. Steps are checked against the protos during `validate`, with no server running.
- The driver calls only the methods the protos define, over HTTP/2 with or without TLS. It calls the application; to stand in for a gRPC service the application calls, use the [gRPC simulator](fakes.md#grpc-simulator).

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
```

```yaml
# the binding
drivers:
  notes:
    base_url: http://127.0.0.1:8080
    user_agent: proctor-e2e
```

```yaml
# a scenario's steps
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

- `mcp.connect` (act, with `as`): `path`, the MCP endpoint below `base_url`, such as `/mcp`, which must start with `/` and can't hold `?`, `#`, `\`, a space, a control character or a `.` or `..` segment; `protocol_version`, the version the driver offers, written as a date (`2025-11-25` by default); and `headers`, sent on every request of the session, which can't set `Authorization`, `Cookie`, `Mcp-Session-Id`, `MCP-Protocol-Version`, `Content-Type`, `Accept`, `Host`, `User-Agent` or a header the HTTP client sets (MCP-01). It sends `initialize`, declaring no client capabilities, then `notifications/initialized`, and keeps the `Mcp-Session-Id` the server gave and the version it answered, which it sends, with the step's identity as `Authorization` (`Bearer <token>`, or the header value), on every later request of the session. Fact `status`, `connected`, `session` (whether the server gave a session id, which isn't shown), `protocol_version`, `server_info`, `capabilities`, `instructions`, `error`, and `body_text` with `body_truncated`. A connect the server refuses, such as with a 401, is a fact with `connected: false` and opens no session, so a later step on it is ERROR `invalid_request`. It changes no state on the server that a scenario checks, so it needs no state check and refuses an EXE-07 waiver ([Validation](../specifications.md#validation)). When the scenario ends, the driver ends the session with a `DELETE`.
- Every mcp fact also has `headers`, the response headers of the answer it reports (for `mcp.connect`, the answer to `initialize`; for a list read over several pages, the last page's), each name in lower case mapped to the list of its values in the order the server sent them, as in [http](#http). So a step can check how a server refuses: under MCP's authorization, a 401 carries `WWW-Authenticate` with the `resource_metadata` URL of the server's protected resource metadata, and a 403 on a request whose token lacks a scope carries one with `error="insufficient_scope"`, checked with `expect: { equal: { $.status: 401, $.connected: false }, contains: { "$.headers.www-authenticate[0]": "resource_metadata=" } }`. `mcp-session-id` is left out, since the session id is never shown (`session` says whether the server gave one), and `set-cookie` is redacted; the report and the terminal hide `authorization`, `proxy-authorization` and `cookie` ([Security model](../../security-model.md#what-proctor-enforces)) and the headers [`redaction.headers`](../configuration.md#configuration-keys) lists. A server's `date` changes every run, so a scenario with a transcript needs a scrub rule for `$.headers.date` ([Approved transcripts](../../guides/approvals.md#approved-transcripts)). A path in `expect` or `save` that names a header with capital letters or `mcp-session-id` is refused (MCP-05).
- `mcp.list_tools`, `mcp.list_resources` and `mcp.list_prompts` (observe, with `on`; `meta`): fact `status`, `error`, `count` and `names` (`uris` for resources), and `tools` (`name`, `title`, `description`, `input_schema`, `output_schema`, `annotations`), `resources` (`uri`, `name`, `title`, `description`, `mime_type`, `size`) or `prompts` (`name`, `title`, `description`, `arguments` with `name`, `description` and `required`). The driver follows `nextCursor` for at most 100 pages, so the list is the whole one; a server that still gives a cursor after that is ERROR `response_too_large`. Their targets are `tools`, `resources` and `prompts`.
- `mcp.read_resource` (observe, with `on`): `uri` and `meta`; fact `status`, `error`, `contents` as the server sent them, `text`, their texts joined with line breaks, and `json`, the text parsed when there is one and it is JSON. Its target is `resources`.
- `mcp.call_tool` (with `on`): `name`, `arguments`, an object (`{}` when left out), and `meta`; fact `status`, `error`, `is_error`, `text` (the text content, joined with line breaks), `json` (the text parsed when there is one text content and it is JSON), `content`, `structured` (`structuredContent`) and `meta` (`_meta`). A tool reports its own failure in the result, with `isError`, so a step expects `$.is_error` in `equal`, or in `absent` for an answer with no result, a JSON-RPC error at `$.error`, or a `$.status` other than 200 (EXE-03). The tool's kind, targets and whether it is destructive are the policy's.
- `mcp.request` (with `on`): `method` and `params`, sent as written; fact `status`, `error` and `result`. A read the driver knows observes: `ping`, with no target, and `tools/list`, `resources/list`, `resources/templates/list`, `resources/read`, `prompts/list` and `prompts/get`, on `tools`, `resources` or `prompts`, so a step can get a prompt or read one page of a list with its `cursor`. Any other method must be declared in the policy's `methods`, which gives its kind and targets (MCP-02). `initialize`, `tools/call` and notifications have their own operations or get no answer, so `mcp.request` can't send them (MCP-01).
- `meta` is sent as the request's `_meta`, such as a progress token or a trace id.
- An answer the server gives as a JSON-RPC error is a fact: `error` holds its `code`, `message` and `data`, and the result's fields are absent; otherwise `error` is `null`. An answer that isn't JSON-RPC, such as a 500 in text or a 404 for a session the server ended, gives `status` and `body_text`, cut at 64 KiB (`body_truncated`); a JSON-RPC error in any answer, such as a 400 or 404 with `id: null` as some servers send, is `error` too, but a result counts only in a 200 answer of type `application/json` or `text/event-stream`, as the transport has it. A read that expects an error, `$.is_error: true` or a status other than 200 isn't a state check. A 200 `application/json` answer that isn't the request's, such as one with another `id`, is ERROR `unreadable_response`.
- The server may answer a request with `application/json` or a `text/event-stream`. On a stream, the driver reads events until the request's answer: it keeps up to 1,000 notifications, such as progress or log messages, in `notifications` (`method`, `params`), answers a `ping` the server sends, and declines any other request the server sends, such as `sampling/createMessage` or `elicitation/create`, with error -32601, since it declares no client capabilities; the step's summary names each request it answered. A stream that ends before the answer is ERROR `unreadable_response`, since the driver doesn't resume a stream, and an answer or stream over 10 MiB is ERROR `response_too_large`.
- A tool or method that acts has the policy's targets, and a later read with one of them, or one above or below it in `/` segments, is its state check (EXE-07): a tool or method that observes them, `mcp.list_*` or `mcp.read_resource` for an act whose targets include `tools`, `resources` or `prompts`, or a read on another driver that a [relation](../specifications.md#state-checks-across-drivers) names. A tool that observes without `targets` reads `tool/<name>`, and a method `method/<name>`. A destructive tool or method on a fixed target, one whose `name`, `arguments` and `params` hold neither `${run.id}` nor a saved value, needs an earlier read of one of its targets that guards it (EXE-09), and FIX-05 checks the values in `arguments` and `params`.
- A declared secret may stand in `mcp.connect`'s `headers`, `mcp.call_tool`'s `arguments` and `mcp.request`'s `params` ([Where a secret may stand](../specifications.md#where-a-secret-may-stand)).
- Policy: `tools` and `methods`, each `{ <name>: { kind, targets, destructive } }`, at most 200 of each. `kind` is `act` or `observe`; an act needs `targets`, and an observe may have them, at most 16, each a name without a space, a control character, `${...}` or an empty `/` segment, such as `notes` or `notes/archive`; only an act can be `destructive`. A tool name is at most 128 characters, without a space or a control character, and `{}` in it stands for a reference in the name a step calls: `"{}_echo"` declares the tool a step calls as `"${server}_echo"`, whose name, with each `${...}` written `{}`, must be a declared name as it is. `methods` can't name a read the driver knows, `initialize`, `tools/call` or a notification. A suite that only connects, lists and reads needs no policy. `sim_target: true` lets `base_url` be a Proctor simulator ([Simulators standing in for the application](fakes.md#simulators-standing-in-for-the-application)). A bad policy is refused (MCP-03), and so are a tool or method a step names that the policy doesn't declare and a declared one no step uses (MCP-02).
- Binding: `base_url`, `http` or `https`, which may hold a path but no user, query or fragment; `user_agent` (required); and `ca_bundle`, as in [The http binding](#the-http-binding). No key may end in `_env`: a credential comes from the step's identity, and a header the server needs beside it from `mcp.connect`'s `headers` (MCP-04). Redirects aren't followed, proxies are ignored and compression is off. The driver is ready once `GET base_url` gets any HTTP answer.
- The driver speaks only the Streamable HTTP transport. It doesn't start a server that speaks stdio: that would run a program, which only the cli driver does, under its policy, `network: none` and `wrapper` ([CLI checks](programs.md#cli-checks)); to test one, declare it as a cli command with `rpc: lines`, which sends it requests and reads what it sends ([JSON-RPC programs](programs.md#json-rpc-programs)). To test an application whose MCP client starts a stdio server, have it start `proctor-sim mcp`'s relay in the server's place ([MCP simulator](fakes.md#mcp-simulator)). It doesn't speak the older HTTP+SSE transport of protocol version 2024-11-05, open the `GET` stream for messages outside a request, or resume a stream.
