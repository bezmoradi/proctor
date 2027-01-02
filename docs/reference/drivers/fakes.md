# Fakes

A fake stands in for a service the application calls, and the `fake` driver reads what the application sent it and changes how it answers for one scenario ([how drivers, fakes and simulators differ](../../concepts.md#drivers-fakes-and-simulators)). Proctor's own fakes are its simulators, the modes of one program, `proctor-sim`, for HTTP, WebSocket, gRPC, OpenID Connect, mail, Amazon SES and MCP services. A [fake you write yourself](#fakes-you-write) covers any other service, and [`proctor-spy`](#programs-the-application-starts) watches a program the application starts. All of them are read the same way.

## The fake driver

Declare one `fake` driver per fake, with the fake's `mode` in its policy:

```yaml
# proctor/proctor.yaml
drivers:
  payments: { official: fake, policy: { mode: http, file: environments/sims/payments.yaml } }
  mail: { official: fake, policy: { mode: mail, file: environments/sims/mail.yaml } }
  sms: { official: fake, policy: { mode: custom, redact: [$.body.card.number] } }
  vendor: { official: fake, policy: { mode: spy } }
```

| Mode | Stands in for | Program | Operations | Entry `kind` |
|---|---|---|---|---|
| `http` | An HTTP service, an AI model's API included ([HTTP simulator](#http-simulator)) | `proctor-sim http` | `received`, `fail`, `respond` | `request` |
| `ws` | A WebSocket service ([WebSocket simulator](#websocket-simulator)) | `proctor-sim ws` | `received`, `script` | `session` |
| `grpc` | A gRPC service ([gRPC simulator](#grpc-simulator)) | `proctor-sim grpc` | `received`, `fail` | `call` |
| `oidc` | An OpenID Connect provider ([OpenID Connect simulator](#openid-connect-simulator)) | `proctor-sim oidc` | `received`, `login` | `request` |
| `mail` | A mail provider over SMTP and IMAP ([Mail simulator](#mail-simulator)) | `proctor-sim mail` | `received`, `fail`, `seed` | `email`, `refusal`, `imap` |
| `ses` | Amazon SES ([SES simulator](#ses-simulator)) | `proctor-sim ses` | `received` | `email` |
| `mcp` | An MCP server the application uses as a client, over Streamable HTTP or stdio ([MCP simulator](#mcp-simulator)) | `proctor-sim mcp` | `received`, `script` | `session`, `message` |
| `custom` | Any other service, through a fake you write ([Fakes you write](#fakes-you-write)) | yours | `received` | `message` |
| `spy` | A program the application starts ([Programs the application starts](#programs-the-application-starts)) | `proctor-spy` | `received` | `exec` |

- The policy is `mode`, required; `file`, the settings file the simulator serves, for modes `http`, `ws`, `grpc`, `oidc`, `mail` and `mcp` ([The file a simulator serves](#the-file-a-simulator-serves)); and `redact`, for modes `custom` and `spy` ([Hiding what a fake records](#hiding-what-a-fake-records)). A missing or unknown mode, an unknown key, or a key the mode doesn't take is refused (exit 3, FAKE-01). `proctor diff` lists a changed `mode` or `redact` as `driver_policy_changed`.
- The binding of a simulator mode, every mode but `custom` and `spy`, is `endpoint`, the simulator's address as `http://` or `https://` (`http://` only for `mail`, its control API, `ses` and `mcp`), `ca_bundle`, the CA file of a simulator that serves TLS (modes `http`, `ws`, `grpc` and `oidc`), and `sim_file`, which Proctor sets. The binding of `custom` and `spy` is `file`, the absolute path of the JSONL file the fake writes, or `folder`, a folder whose files each read names ([Reading a JSONL file](#reading-a-jsonl-file)), and `repository`, which Proctor sets. No key may end in `_env`. A wrong binding is refused (exit 3, FAKE-05).
- A driver of a simulator mode is ready when `GET <endpoint>/__proctor/routes` answers as `proctor-sim` in the policy's mode. An answer that shows the endpoint isn't that simulator, or can't reach it as written, isn't retried, so readiness fails at once naming the cause: a 404, an endpoint that doesn't speak HTTP, an `https://` endpoint on a plain-HTTP server or an `http://` one on an HTTPS server, a certificate `ca_bundle` doesn't trust, or another mode, such as `GET /__proctor/routes answered as proctor-sim http, and driver mode is ws; point the endpoint at a proctor-sim ws, or set the driver's policy mode to http`. An answer over 15 MiB is ERROR.

### Reading what a fake received

Every scenario shares a fake, so a scenario marks where it starts and reads after the mark. `<driver>.received` reads what the fake recorded, oldest first. Here `app` is a cli driver whose `send-invoice` command acts on `invoices`, and a relation says that the driver `mail` shows that act:

```yaml
# proctor/proctor.yaml
relations:
  - act: { driver: app, target: invoices }
    shows:
      - { driver: mail, target: smtp }
```

```yaml
steps:
  - id: mark
    do: mail.received
    expect: { present: [$.last_seq] }
    save: { mark: $.last_seq }
  - id: send
    do: app.run
    with: { command: send-invoice }
    expect: { equal: { $.exit_code: 0 } }
  - id: sent
    do: mail.received
    with: { after: "${mark}", where: { $.kind: email, $.envelope_to: { contains: customer@example.test } } }
    expect:
      equal: { $.count: 1, "$.entries[0].subject": "Invoice INV-${run.id}" }
      contains: { "$.entries[0].text": "Total: 42.00 EUR" }
```

A scenario whose entry holds `${run.id}` needs no mark, `with: { text_contains: "INV-${run.id}" }`, while the fake's entries stay short: one of an earlier scenario that was cut can keep a count from being judged, so `validate` warns about a claim on `$.count` without `after` on a simulator of mode `http`, `ws` or `mcp` (EXE-22).

- `received` takes, all optional:
  - `after`: a whole number, or a saved `"${mark}"` written as the whole value; only entries with a larger `seq` are in scope.
  - `where`: at most 32 entry paths, each mapped to an exact JSON value, `{ matches: <RE2> }`, which must match the whole of a text value, or `{ contains: <value> }`, which holds for a list with an element equal to the value and for a text holding the value as a substring. An entry is in scope when every path holds. A path is written as in specifications, `$` then `.name`, `['name']`, `[0]` or `[-1]` (from the end), plus `[*]` for every element of a list and a filter, `[?@.role=='user']`, whose comparisons `&&` can join, `[?@.role=='user' && @.type=='text']`; a path through `[*]` or a filter holds when any value it reaches does, and a path that reaches nothing never holds. An object whose one key is `matches` or `contains` reads as the condition. In modes `mail` and `ses`, a path under an address field (`envelope_from`, `envelope_to`, `from`, `to`, `cc`, `bcc`, `reply_to`) compares text without regard to case, as mail does, so `customer@example.test` matches `Customer@Example.TEST`; every other path compares exactly (feature `fake.address_case`). A pattern is written out, never through `${...}`, and `$.route` (modes `http` and `ws`), `$.method` (`grpc`), `$.client` (`oidc`) and `$.server` (`mcp`) take a name written out, so the step's target is fixed.
  - `text_contains`: keeps an entry when a text, number or key anywhere in it but `seq`, `truncated`, `at` and `kind` holds the text.
  - `file`: for `custom` and `spy` with a `folder` binding only, the file to read under the folder ([Reading a JSONL file](#reading-a-jsonl-file)).
- The fact is `count` (every entry in scope, not only those returned), `entries` (at most 100 and 12 MiB of them, oldest first), `unmatched` (in modes `http`, `ws` and `grpc`, entries after `after` no route matched, and in mode `oidc` requests to a path that isn't an endpoint, and in mode `mcp` requests no rule answered that the simulator doesn't know and replies to no request of the simulator's, whatever `where` says; 0 in the other modes), `last_seq` (the newest entry's `seq`, whatever `where` keeps), `partial_bytes` (in modes `custom` and `spy`, the bytes of a last line without its line feed, not read yet; 0 for a simulator), `overflow` and `overflow_reason`.
- An entry is one JSON object: `seq` and `truncated`, which the reader sets, `at` (when it arrived, RFC 3339) and `kind`, with the mode's own fields beside them, so a claim reads `"$.entries[0].subject"`. Each mode's section lists its fields. `truncated` is true when something in the entry was cut, such as a body over 64 KiB.
- `overflow` is true when entries in scope were dropped (a simulator's log keeps the newest ones; a JSONL file was truncated or replaced), when more than 100 entries or 12 MiB of them are in scope, when a `truncated` entry was cut in a field a `where` path starts at or, under `text_contains`, anywhere, so the read can't tell whether it is in scope (a `contains` that holds on what was kept still decides, unless its path counts from the end of a list, as `$.messages[-1].text` does, since the last element kept may not be the last one, feature `fake.where_from_end`; each mode's section says which fields it cuts), or, in a JSONL file, when a line in scope is over 1 MiB or is one an earlier step was ERROR FAKE-04 for. Then every claim on `$.entries` or `$.count` but `any` and `present` fails, naming the reason; narrow the read with `after` or `where`.
- A `truncated` entry alone doesn't set `overflow`: it is counted and listed, so `$.count`, `length`, `any`, `present` and claims on its fields that weren't cut are judged (feature `fake.cut_records_counted`). Claims a part that was cut could change fail instead ([Cut text](../specifications.md#cut-text)): `none`, `count`, `unordered`, `equal`, `differs` and `excludes` on `$.entries` or on the entry, `absent`, `none`, `count` and `unordered` below it, `equal`, `differs` and `excludes` below it on a list or object holding a part marked cut, every matcher on an element of a cut list by an index counted from the end or a filter, and a filter whose comparison reads a field the entry, or a message in it, lost.
- Validation refuses an operation, a `with` key or a `where` path the mode doesn't have, and an `expect` or `save` path into `$.entries` naming a field the mode's entry doesn't have, `any`, `none` and `count` claims and `expect_one_of` included, so a claim on a mistyped field can't pass (exit 3, FAKE-01). It also refuses `received` in setup (FIX-03), and `${fill(...)}` and `${secret...}` anywhere. TIME-14 applies (see [Streams](apis.md#streams)).
- A name in `where` the simulator's settings file doesn't have, such as a `$.route`, `$.method`, `$.client`, `$.user` or `$.server`, is ERROR FAKE-02 at run time, never a count of 0.

### The order of calls

"The payment is asked for before the receipt is sent" can be read from one fake's log, since it numbers what it receives by `seq`, in the order of arrival. Two HTTP services can share one simulator: put the routes of both in its file. As above, a relation says that each fake's driver shows the act, here `checkout`.

```yaml
steps:
  - id: mark
    do: partners.received
    expect: { present: [$.last_seq] }
    save: { mark: $.last_seq }
  - id: checkout
    do: app.run
    with: { command: checkout, args: ["o-${run.id}"] }
    expect: { equal: { $.exit_code: 0 } }
  - id: calls
    do: partners.received
    with: { after: "${mark}" }
    expect: { equal: { $.count: 2, "$.entries[0].route": charge, "$.entries[1].route": receipt } }
```

When other calls may come in between, replace `calls` by two reads: save the `seq` of the first call, and claim that the second one's is larger:

```yaml
  - id: charged
    do: partners.received
    with: { after: "${mark}", where: { $.route: charge } }
    expect: { equal: { $.count: 1 } }
    save: { charged: "$.entries[0].seq" }
  - id: receipt
    do: partners.received
    with: { after: "${mark}", where: { $.route: receipt } }
    expect: { equal: { $.count: 1 }, at_least: { "$.entries[0].seq": "${charged}" } }
```

Read both after `mark`. A read after `${charged}` wouldn't see a second receipt that was sent too early.

**The order of calls to two fakes can't be checked.** Each fake counts for itself, so the `seq` of one says nothing about the other's, and no matcher compares `at`, which is text, as a time. Check what the order is for instead: when the payment fails, no receipt is sent.

```yaml
steps:
  - id: before
    do: mail.received
    expect: { present: [$.last_seq] }
    save: { mails: $.last_seq }
  - id: decline
    do: payments.fail
    as: declined
    with: { route: charge, status: 402, json: { error: declined } }
    expect: { equal: { $.active: true } }
    save: { payments: $.last_seq }
  - id: checkout
    do: app.run
    with: { command: checkout, args: ["o-${run.id}"] }
    expect: { equal: { $.exit_code: 1, $.stdout_json.error: payment_declined } }
  - id: asked
    do: payments.received
    with: { after: "${payments}", where: { $.route: charge } }
    expect: { equal: { $.count: 1 } }
  - id: no-receipt
    do: mail.received
    with: { after: "${mails}", where: { $.kind: email } }
    expect: { equal: { $.count: 0 } }
```

This says more than the order of arrival, which doesn't show that the application waited for the payment's answer, so it is worth having with one fake too. Keep a scenario in which the payment succeeds and the receipt arrives, or an application that never sends one passes. When the application sends mail after its command or request has ended, [wait for a sign that the moment has passed](../../guides/any-machine.md#before-this-must-not-happen-wait-until-it-could-have) before `no-receipt`.

### Faults and answers

The operations besides `received` change how a simulator answers for one scenario: `fail` (modes `http`, `grpc` and `mail`) injects a fault, `respond` (`http`) gives a route a list of answers, `script` (`ws` and `mcp`) changes how a route or a server answers, `login` (`oidc`) says who logs in, and `seed` (`mail`) puts messages into a mailbox. Each mode's section gives its arguments. Each opens a handle that lasts until the end of the scenario, passed, failed or errored: the driver deletes it then, and any still open when it stops, and `for` (1s to 1h, default 10m) bounds it, so one a stopped run left behind ends by itself. With a `for` you wrote, the simulator goes back to its usual answers when it ends, so a step can check that the application recovers. Without one, a scenario that outlasts the 10 minutes is ERROR FAKE-07, since its later steps may have met the usual answers unnoticed (feature `fake.answer_expired`).

- The fact of each is `id`, `target` (what it acts on, such as `routes/vendor_login`), `active`, `expires_at` and `last_seq`, the simulator's newest `seq` when it took effect, which a step saves as its mark.
- A control that overlaps an active one on the same target, other than a seed, is ERROR FAKE-03, naming the active one and its expiry. When an earlier step of the scenario set the active one, set both in one step, let the first be used up (`times`, or `answers` without `then: keep`), or give each a scenario of its own. Otherwise an earlier scenario or run left it behind: wait for it to expire, or delete it with `DELETE` on the simulator's control API.
- Validation refuses two overlapping controls of one scenario when the first must still be active at the second (FAKE-03, feature `fake.overlap_validated`). It leaves what only a run shows, such as a target written through `${...}` or a step between them that may delete the first, to the run.
- Each acts on its target and needs a later `received` on the same driver as its state check (EXE-07). A `received` counts as the state check of a step on the application only through a relation, declared when the application's code shows that the step reaches that fake: `{ act: { driver: http, target: /api/refunds }, shows: [{ driver: payments, target: routes/create_refund }] }`. Each mode's section names its targets.

### Secrets sent to a fake

After every sample of `received`, Proctor looks in each entry for every credential and secret it knows, as it does in [telemetry](telemetry.md). A hit FAILs the step at once with reason `secret_sent_to_fake`, without sampling again, since the service the fake stands for, every recipient of the mail, or the program the application started, would get it (feature `fake.secret_scan`). A value found in an entry fails only the first scenario that reads it there, or in a `discover` campaign the first row or sequence, so an entry that grows between reads, such as a WebSocket session or a request whose status is filled in after the answer, fails a later scenario only for what is new in it; an entry no read covers isn't searched; the report names the path, such as `$.entries[0].headers.x-api-key`, and whose value it holds, and shows the value only as `[redacted]`. In mode `spy` the program's `argv` is searched too.

A fake that several scenarios use holds their traffic too, so the step's message says how far the read reached before it names the secret. The scenario's first act on the fake, such as a `respond` or a fault, marks where its traffic starts: Proctor keeps that act's `last_seq`. When the read has `overflow: true`, or holds an entry whose `seq` is at or before that mark, the message starts with that, such as `this read reaches back before this scenario's first act on vendor (step answer, when the fake's newest seq was 1): its entries up to seq 1 came before that act, maybe from another scenario; narrow the read with after: a mark saved before that act`, and so do the `cause:` line and `run --brief`. The message and each `secret_scan` assertion then say whether the entry was sent during the scenario: after that act's `last_seq`, at or before it (maybe during another scenario), or, when the scenario made no act on the fake before the read, that Proctor can't tell. The step still FAILs with `secret_sent_to_fake`: narrow the read with `after` or `where` so that it reads only the scenario's own traffic.

A value the application is meant to send there, such as the credential of the user it acts for in a header the simulator doesn't already hide, belongs under the simulator's `redact` ([Hiding what a fake records](#hiding-what-a-fake-records)), which the simulator applies before it keeps anything. A spy's own `secret_hits` never fails a step by itself: a program may be meant to get a secret, so a specification claims `"$.entries[0].secret_hits": []` where it must not.

### Hiding what a fake records

- Every simulator writes `[redacted]` in place of `Authorization`, `Proxy-Authorization`, `Cookie`, `Set-Cookie`, `X-Auth-Token`, `X-Subject-Token`, `Private-Token` and `X-Api-Key` (gRPC metadata of the same names), and of what its settings file's `redact` lists, before it keeps anything, so a hidden value is never in the log or the report. Each mode's section says what its `redact` takes.
- In modes `custom` and `spy`, the driver hides the same headers of a custom entry and each place the policy's `redact` lists, before anything else sees the entry: at most 32 paths starting with one of the mode's entry fields, with indexes and `[*]` but no filters, such as `redact: [$.body.card.number]` or `redact: [$.argv[2]]`. Each value there reads as `[redacted]`. List a place the application is meant to send a credential to, and have the fake check that credential itself and note the result in `meta`, such as `"meta": {"key_ok": true}`.

### The file a simulator serves

The policy of a `http`, `ws`, `grpc`, `oidc`, `mail` or `mcp` fake driver names the file its simulator must serve, so a run can't pass against a simulator that answers from another file:

```yaml
drivers:
  payments: { official: fake, policy: { mode: http, file: environments/sims/payments.yaml } }
  stream: { official: fake, policy: { mode: ws, file: environments/sims/stream.yaml } }
  ledger: { official: fake, policy: { mode: grpc, file: environments/sims/ledger.yaml } }
  idp: { official: fake, policy: { mode: oidc, file: environments/sims/identity.yaml } }
  mail: { official: fake, policy: { mode: mail, file: environments/sims/mail.yaml } }
  tools: { official: fake, policy: { mode: mcp, file: environments/sims/tools.yaml } }
```

- `file` is a clean path relative to `proctor/`, written out rather than through `${...}`. Validation reads and hashes the file, and in mode `http` each `file` its routes answer with, and in mode `grpc` each `.proto` file its `protos` lists, beside it, and refuses a path that isn't clean, leaves `proctor/` or isn't there (exit 3, SIM-01). In a file of mode `http`, `grpc`, `ws` or `mcp`, values are JSON, so the simulator exits 2 on one JSON can't hold, by the rule for specifications ([Values in YAML](../specifications.md#values-in-yaml)): quote a date, and give a whole number up to 18446744073709551615, which is matched and sent as written. A `matches` pattern must be a valid RE2 pattern by itself, so one with an unbalanced parenthesis exits 2 (feature `sims.json_values`). Keep the file under `proctor/environments/`, such as `proctor/environments/sims/payments.yaml`, so it's protected and `proctor diff` shows its changes; elsewhere under `proctor/` it would be taken for an unlisted specification (INT-05).
- Proctor gives the driver the file's SHA-256 in the binding as `sim_file`, and refuses a binding that sets it (exit 3, SIM-01). Before the first scenario, the driver compares it with the one the simulator reports in `GET /__proctor/routes`, and the answer files' and `.proto` files' with its `files`. `proof sim_file: proven` names the file; a simulator started with another file, an edited copy, or the same file beside other answer or `.proto` files fails it, which stops the run (`trust_violation`, exit 4, SIM-01). An authoritative run reads the file from the tested commit, so its simulator must serve the committed bytes.
- In a local run, without `file`, `proof sim_file` is `unproven`: nothing ties the simulator to a reviewed file, and the file may even sit outside the protected folder, where `proctor diff` doesn't see it. Name the file whenever the simulator serves it as committed; leave the key out only when the environment writes the file as it starts, such as one holding each instance's ports, and keep its template under `proctor/environments/`.
- An authoritative run, and its rehearsal, refuses a fake driver of these modes without `file` before any driver starts (`integrity_violation`, exit 4, SIM-01), naming the key to add, and `environments/sims/<driver name>.yaml` as its value only when that file exists: a result for a commit can't rest on a fake that may answer from a file no one reviewed. A committed file that holds an instance's ports holds those of one instance, so commit instance 1's values and give the authoritative run `--instances 1`. `proctor validate` doesn't know the mode of the run and accepts the driver; rehearse the run ([Rehearsing a run](../../guides/ci-github.md#rehearsing-a-run)) to see the refusal before a pull request does. Feature `sim01.authoritative_file_required`.
- `proctor diff` reads a file `file` names as that simulator's file, and lists the key removed as `sim_file_unbound` ([Simulator route files](../diff.md#simulator-route-files)).

### Simulators standing in for the application

A simulator stands in for a service the application calls, never for the application. Before the first scenario, the `browser`, `grpc`, `http`, `lambda`, `mcp` and `ws` drivers each send one `GET /__proctor/routes` to their `base_url`'s origin (`ws://` read as `http://` and `wss://` as `https://`), a grpc driver's `target`, over HTTP/1.1 and, when that fails, over HTTP/2, since a gRPC server answers only HTTP/2, or each lambda function's `endpoint` (feature `lambda.not_a_sim`):

- An answer as `proctor-sim`, in any mode, fails `proof not_a_sim` and stops the run (`trust_violation`, exit 4, SIM-02), so a binding or script that points the application's driver at a fake, such as a simulator started on the application's port, can't pass. Any other answer, a 404 included, proves it; a request that fails leaves it `unproven`.
- A simulator adds `forwarded: true` to its answer when the request carried `Forwarded`, `X-Forwarded-For`, `X-Forwarded-Host`, `X-Forwarded-Proto` or `Via`, as when an application passes paths it doesn't serve on to a faked service; the proof is then `unproven`, since the target may only be forwarding.
- A program that is itself a simulator, as in Proctor's own checks and the [environment example](../../../examples/environment/README.md), says so with `sim_target: true` in its driver's policy, and the proof is then `unproven` (features `browser.sim_target`, `grpc.sim_target`, `http.sim_target`, `lambda.sim_target`, `mcp.sim_target` and `ws.sim_target`). An authoritative run checks the application itself, so it refuses the key (exit 4, SIM-02), and `proctor diff` lists it gained as `sim_target_allowed`.
- The check finds Proctor's own simulators only; a fake written by hand doesn't answer as one. `proctor diff` also lists a simulator route, added or changed, that could answer what a step sends to the application, as `sim_route_answers_app` ([Simulator route files](../diff.md#simulator-route-files)).

### The simulator program

`proctor-sim MODE [flags]` runs one simulator, with MODE one of `http`, `ws`, `grpc`, `oidc`, `mail`, `ses`, `mcp` and `otel` (the [telemetry receiver](telemetry.md)); without a mode, with an unknown one, or with a flag before it, it says which on stderr, then prints its usage and exits 2; `proctor-sim -h` prints the usage on stdout and exits 0, `proctor-sim MODE -h` lists the mode's flags on stdout and exits 0, a flag the mode doesn't have, one without its value and a value its flag doesn't take are refused on one line naming the flag and what it takes, such as `proctor-sim http: --proxy takes true or false, or no value for true, not "maybe"; proctor-sim http -h lists its flags` (exit 2), an argument a mode doesn't take is refused (exit 2), and `proctor-sim version` prints its version; `-h` and `version` refuse an argument after them the same way. Run one simulator per faked service, each with its own address, settings file and driver.

- `--file FILE` is the settings file in modes `http`, `ws` and `grpc` (a route file) and `oidc`, `mail` and `mcp` (a configuration). It is strict YAML, like Proctor's own files: unknown or duplicate keys, anchors, aliases, merge keys, explicit tags and a second document are refused, and the simulator exits 2 naming the line.
- `--addr` is the address it listens on (mail's ports have flags of their own). `--tls-name NAMES --ca-out FILE`, or `--cert FILE --key FILE`, serve TLS ([HTTP simulator](#http-simulator)).
- Every mode answers `GET /__proctor/routes` with `sim: proctor-sim`, its `mode`, its version, and what the mode adds, such as the settings file's `sha256`, and every mode the fake driver reads serves `GET /__proctor/received?after=N&where=<JSON object>&text_contains=TEXT`, which answers the fact `received` gives; a wrong parameter answers 400 with `code: bad_query`. `POST /__proctor/reset` clears the log and the mode's faults, answers, scripts, logins or seeds, for scripts between runs; `seq` keeps counting.
- A simulator logs one line per request, session, call or message, without headers, bodies or credentials, exits 2 on any problem with its settings file or flags, and stops within 5 s on SIGINT or SIGTERM.

## HTTP simulator

`proctor-sim http` stands in for an HTTP service your application calls, such as a vendor API, and a fake driver of mode `http` reads the requests it got and makes it fail or answer otherwise on demand: `payments: { official: fake, policy: { mode: http, file: environments/sims/payments.yaml } }` in `proctor.yaml`, and `payments: { endpoint: "https://payments.sim.test:18194", ca_bundle: /tmp/sim/payments-ca.pem }` in the binding. The route file, here `proctor/environments/sims/payments.yaml`, is what the simulator answers from:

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

- A route's `id` matches `^[a-z][a-z0-9_]{0,62}$`. `method` and `path` are required; `host`, `query`, `headers` (names in any case), and `body`, `body_paths`, `anthropic`, `openai` or `openai_responses` (a JSON body), or `form`, narrow the match. In `query`, `headers` and `form`, a value is exact text or `{ matches: <RE2> }`, which must match the whole value; a name sent more than once matches when any of its values does, and extra names are allowed.
- `host` is a host name or IP address in lower case, without a port, such as `host: api.vendor.example.test`, or `{ matches: <RE2> }` for several. It is compared with the host the request names in `Host`, or in a proxy request's URL, without the port and in lower case, so one simulator can answer several hosts on one path, as a simulator started with `--proxy` does. A host with a port, in upper case or with a wildcard is refused (exit 2); a route without `host` answers every host.
- `body` is a JSON subset: every key it lists must match, and lists and other values must be equal; a body that isn't JSON never matches. Its values are YAML, so quote one that must stay text, such as `jsonrpc: "2.0"`. A `body` value is exact: `{ matches: ... }` under `body` is refused (exit 2), because it would match only an object whose one key is `matches`; match a field that varies with `body_paths`. Routes on one path tell JSON-RPC or GraphQL operations apart by the body, as in the example above.
- `body_paths` maps JSON paths to what the value there must be, every path holding (at most 32). A path is written as in specifications, `$` then `.name`, `['name']`, `[0]` or `[-1]` (from the end), plus `[*]` for every element of a list and a filter, `[?@.role=='user']`, for every element whose value at that path equals a quoted text, a number, `true`, `false` or `null`, whose comparisons `&&` can join, `[?@.role=='user' && @.type=='text']`. The value is exact JSON, `{ matches: <RE2> }`, which must match the whole of a text value, or `{ contains: <value> }`, which holds for a list with an element equal to the value and for a text holding the value as a substring. A path through `[*]` or a filter holds when any value it reaches does, and a path that reaches nothing never holds. An object whose one key is `matches` or `contains` reads as the condition, so match such an object one level deeper. A path that doesn't parse, a pattern that doesn't compile and `{ matches: ... }` inside an exact value are refused (exit 2), naming the line.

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
- A route also takes `validate` (`anthropic`, `openai` or `openai_responses`), which refuses a request the API would refuse ([Checking requests as the API does](#checking-requests-as-the-api-does)), and `record`, which changes what the simulator keeps of a request ([What the HTTP simulator keeps](#what-the-http-simulator-keeps)).
- `respond` takes `status` (200 to 599, default 200), `headers`, at most one of `json`, `text`, `file`, `anthropic`, `openai`, `openai_responses` ([Faking an AI model](#faking-an-ai-model)) and `error` ([API errors](#api-errors)), and `delay` (1ms to 10m). A `file` is relative to the route file's folder, without `..` or a symbolic link, at most 8 MiB, read once at start, and needs a `Content-Type`. An answer that always fails, such as a 500, is an ordinary route.
- Templates work in `json` values, `text` and header values: `{{path.<name>}}`, `{{query.<name>}}` (its first value), `{{seq}}` (the request's number in the log) and `{{body.<path>}}`, a field of the request's JSON body named by keys and list indexes joined by dots, such as `{{body.id}}` or `{{body.params.items.0}}`. A `json` value that is exactly `"{{seq}}"` becomes a number, and one that is exactly `"{{body.<path>}}"` becomes the field's JSON value, so a number stays a number, or `null` when the body has no such field. Inside other text, a field gives its text, a number's digits or an object's compact JSON, and nothing when it's missing; in a header, a control character becomes a space. Any other template is refused. A template only copies what the request holds: it runs no code and reads no file.
- `{{` always opens a template that the next `}}` closes, and braces around it are text, so `{"n":{{seq}}}` gives `{"n":5}`. A `}}` outside a template is text, so JSON in `text` needs no escaping. For a literal `{{`, write `{{"{{"}}`. A `file` answer isn't templated.
- `headers` at the top of the file are added to every answer: a route's, a fault's, a preflight's and the 404 for an unmatched request. A route's or a fault's own header of the same name replaces one. They take no template, no `Content-Type` and no `Access-Control-*` header.
- `cors` answers a browser that calls the faked service from another origin, such as a single-page application. `origins` lists origins in lower case, with `:*` for any port (`http://127.0.0.1:*`); `credentials: true` adds `Access-Control-Allow-Credentials: true`; `headers` lists the request headers a preflight may ask for, in any case (a page sending JSON asks for `content-type`); `expose` lists the answer headers the page may read. Every answer then has `Vary: Origin`, and an answer to a listed `Origin` has `Access-Control-Allow-Origin` with that origin, faults and unmatched requests included, so the page sees an injected status instead of a network error.
- With `cors`, the simulator answers a preflight (`OPTIONS` with `Origin` and `Access-Control-Request-Method`) itself: 204, allowing the method and headers asked for, when the origin is listed, every header asked for is in `headers`, and a route has that method and path; otherwise 403 with `X-Proctor-Sim: cors` and the reason, which the simulator's log line also gives. A preflight is logged with `route: "(cors)"`, isn't counted in `unmatched`, and takes no fault, not even one on `"*"`.

The simulator logs every request before it answers, hiding what [Hiding what a fake records](#hiding-what-a-fake-records) says. The route file's `redact` adds `headers`, `json_paths` (keys joined by dots, in a JSON body), `query`, and `form`, field names whose values it replaces as `name=[redacted]` in any body that isn't JSON. To check that the application sent the right credential, match it in a route (`headers: { authorization: "Bearer sim-vendor" }`, or `form: { client_secret: sim-secret }`) and count that route's requests. With `json_paths`, a body that is meant as JSON but that the simulator can't read as one JSON value, or whose object holds a key twice, is kept as `[redacted]` as a whole, since a path can't be looked up in it: one whose `Content-Type` is JSON, or one that starts with `{` or `[`, a body over 16 MiB included. `body_invalid` then says what is wrong without quoting the body. A plain text is kept as it came, and so is a form but for the values `form` names. `redact` changes only what the simulator records: a template in an answer still copies the value the request sent.

A fault makes a route fail until the end of the scenario:

```yaml
# proctor.yaml relates the request to the route: { act: { driver: http, target: /api/sync }, shows: [{ driver: payments, target: routes/vendor_login }] }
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
    with: { after: "${mark}", where: { $.route: vendor_login } }
    expect:
      equal: { $.count: 2, $.unmatched: 0 }
      any: { $.entries: { fault: true, status: 503 } }
```

Without a fault, take the mark with a read: `do: payments.received`, `save: { mark: $.last_seq }`.

- An entry (`kind: request`) has `route`, `method`, `host`, `path` (escaped, without the query), `tls`, `query`, `headers`, `body` or `body_text`, `body_truncated`, `body_invalid`, `body_bytes`, `status`, `fault` and `fault_id`, plus `body_sha256` on a route with `record.sha256` ([What the HTTP simulator keeps](#what-the-http-simulator-keeps)), `refused` for a request a route's `validate` refused ([Checking requests as the API does](#checking-requests-as-the-api-does)) and `unbuilt` for one whose answer couldn't be built. `fault` is true when a `fail` changed the answer, and `fault_id` is that fault's `id`, `""` without one. `status` is 0 when no answer was sent: a `reset`, or a client that gave up during a delay. `truncated` is true when the body was cut (`body_truncated`), at 64 KiB or the route's `record.body_kept`, or `body_sha256` was.
- `route` is `""` when no route matched the request, `"(cors)"` for a preflight and `"(tunnel)"` for a `CONNECT` the simulator opened a tunnel for. `tls` is true when the request reached the simulator over TLS: through such a tunnel, or on a simulator that serves HTTPS. `headers` and `query` map each name to the list of its values, in the order sent, with header names in lower case: claim `"$.entries[0].headers.user-agent": [shop/1.4]`, or one value with `"$.entries[0].headers.user-agent[0]"`.
- `fail` takes `route` (an id, or `"*"` for every request, unmatched ones included), then exactly one of `status` (400 to 599, with optional `headers` and `json` or `text`) and `reset: true` (the connection is reset without an answer), with an optional `delay` before either; `delay` alone gives a slow but normal answer, which with the application's timeout is a timeout. `times` (1 to 10,000) limits how many requests it changes, and `for` how long it lasts. A status that isn't an error is refused (FAKE-01): give the route another answer with `respond` ([Answer sequences](#answer-sequences)). A faulted request is logged with `fault: true`, and its answer carries the file's `headers` and `cors` headers, not the route's own.
- An answer that doesn't fit the request that gets it, such as a `compaction` block for a request that asks for no compaction, can't be built, and the simulator then answers 500 with the reason. That is a fault of the scenario or of the route file, never of the application, which may retry and go on. So the next `received` that gives `after`, or that runs while answers of `respond` are set, is ERROR FAKE-08, whatever its `where` says; when no step reads the simulator afterwards, the answers' handle fails to close with that reason at the end of the scenario, and a passing scenario becomes ERROR `handle_close_failed`. Both name the request, the route, which answer it was and the reason, and both are in the run's log as warnings. `validate` can't tell beforehand, since it depends on the request. A `received` without `after` counts earlier scenarios' requests too, so it only shows the reason, in the entry's `unbuilt`, unless answers are set. The simulator keeps the newest 100 of these reasons apart from its log, so a request that the log dropped, or whose entry is too large to read, still counts. A reason about a tool call's `id` names the template it came from, never the value, which `redact` may hide.
- A route has at most one active fault or set of answers, and `"*"` overlaps every route (FAKE-03). `fail` and `respond` act on `routes/<id>` (`routes` for `"*"`); `received` reads `routes/<id>` when `where` names an exact `$.route`, else `routes`.
- Validation also refuses a wrong combination of `fail`'s or `respond`'s arguments (FAKE-01).

For HTTPS, `--tls-name payments.sim.test,127.0.0.1 --ca-out /tmp/sim/payments-ca.pem` makes a CA in memory, valid for 30 days, signs a certificate with those names, and writes only the CA certificate (mode 0644; a symbolic link there is refused). No key touches the disk: the CA's key lives in the simulator's memory and goes when it stops. The CA can sign only the names the simulator starts with, those of `--tls-name` and of the route file's `intercept` ([Fixed HTTPS hosts](#fixed-https-hosts)), through a critical name constraint, so a client that trusts it accepts it for no other host; even so, make only the test client trust it, never a system store or a browser profile you use. A restarted simulator makes a new CA, so start it before the clients that read the file, and mount the file's folder into a container rather than the file, which the simulator replaces. Make the application trust that file (for example with `SSL_CERT_FILE` or `NODE_EXTRA_CA_CERTS`), give it to the driver as `ca_bundle`, and reach the host name through a compose network alias or a hosts entry. `--cert FILE --key FILE` serves your own pair instead. TLS 1.2 is the minimum, the simulator speaks HTTP/1.1 only, and client certificates aren't supported. The route file's sha256 is in `GET /__proctor/routes`, with each `file` answer's as `files`, and in the simulator's first log line.

To see which hosts a command or application tries to reach, start the simulator with `--proxy` and point the program's proxy at it, such as `HTTPS_PROXY` and `http_proxy` set to `http://127.0.0.1:18194` through the cli binding's `values`. The simulator forwards nothing to any real host:

- each `CONNECT host:port`, which an HTTPS request through a proxy starts with, is logged with `method: CONNECT`, `host: <host>:<port>`, `path: ""` and `route: ""`, counted in `unmatched`, and answered `403` with `X-Proctor-Sim: proxy`, so no tunnel opens and the client fails (curl exits 56); a `fail` on `"*"` changes that answer, as for any unmatched request. A host the route file's `intercept` lists is answered instead ([Fixed HTTPS hosts](#fixed-https-hosts));
- a plain-HTTP proxy request, such as `GET http://updates.example.test/latest`, is matched against the routes by its host and path like any request, so a route can answer it, and logged with that `host`; with `--proxy` it never reaches `/__proctor/`, whatever its path.

Without `--proxy`, a `CONNECT` is logged the same way and answered `405` with `X-Proctor-Sim: not-a-proxy`. A read through the simulator's driver, here named `proxy`, shows each host the program tried:

```yaml
# ... a step that saved the fake's last_seq as mark, and the step that runs the program
- id: tried
  do: proxy.received
  with: { after: "${mark}" }
  expect:
    equal:
      $.count: 1
      $.entries[0].method: CONNECT
      $.entries[0].host: "updates.example.test:443"
```

A `network: none` cli command can't reach the simulator either, since loopback is cut too ([CLI checks](programs.md#cli-checks)): use the proxy to see what a command tries, and `network: none` to show that it works without any of it.

Not supported: state kept between requests (for answers in turn, use [answer sequences](#answer-sequences)), record mode, forwarding a request to its real host, OpenAPI-generated answers, XML bodies, HTTP/2, streaming answers other than an AI model's event stream, WebSockets (they have [a simulator of their own](#websocket-simulator)) and reloading the route file.

### Fixed HTTPS hosts

A client that calls a fixed `https://` URL, such as a vendor SDK or an update check, and honours `HTTPS_PROXY`, reaches the simulator when the route file lists that host under `intercept`:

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
proctor-sim http --file proctor/environments/sims/vendor.yaml --addr 127.0.0.1:18194 --proxy --ca-out /tmp/sim/vendor-ca.pem
HTTPS_PROXY=http://127.0.0.1:18194 curl --cacert /tmp/sim/vendor-ca.pem https://api.vendor.example.test/repos/acme/tool/releases/latest
```

- An entry is a host name in lower case, for port 443, or a host name and a port (`stream.vendor.example.test:8443`); at most 100. A wildcard (`*.vendor.example.test`), an IP address, a duplicate and an empty list are refused (exit 2), so the simulator answers only the names the route file shows. A route file with `intercept` needs `--proxy` and `--ca-out` (exit 2 otherwise).
- A `CONNECT` to a listed host and port is answered `200`, logged with `route: "(tunnel)"` and status 200, not counted in `unmatched`, and never takes a fault, not even one on `"*"`. Inside the tunnel the simulator serves TLS with a certificate for that one name, signed by its CA, and answers each request from the routes as if it came directly, faults included: `host` tells the hosts apart, the request is logged with `host` from its `Host` header and `tls: true`, and a path under `/__proctor/` is only ever matched against the routes. A request whose `Host` names a host other than the tunnel's gets `421` with `X-Proctor-Sim: misdirected`, and is counted in `unmatched`. Every other `CONNECT`, a listed host on another port included, is refused as above.
- A client that doesn't trust the CA fails its handshake (curl exits 60), and the simulator logs the handshake's error, such as `tls: unknown certificate authority`, naming the `--ca-out` file. The client must trust only that file, such as `curl --cacert`, `SSL_CERT_FILE`, `REQUESTS_CA_BUNDLE` or `NODE_EXTRA_CA_CERTS`, in the test environment; a client that uses only the system's store can't be faked this way.
- A WebSocket handshake through the tunnel is matched like any `GET`, so a route can answer it with a refusal, such as `status: 401`, and the log line says the upgrade wasn't served; the simulator never switches protocols, so a WebSocket client always fails its handshake there, and a `wss://` host can't be faked through the tunnel; [WebSocket simulator](#websocket-simulator) says how to fake one.
- The simulator speaks HTTP/1.1 inside the tunnel, as everywhere.

```yaml
- id: update-check
  do: cli.run
  with: { command: check-for-update }
  expect: { equal: { $.exit_code: 0, $.stdout_json.latest: v1.4.0 } }
- id: asked
  do: vendor.received
  with: { after: "${mark}", where: { $.route: latest_release } }
  expect:
    equal:
      $.count: 1
      $.entries[0].tls: true
      "$.entries[0].headers.user-agent": [tool/1.3.0]
```

### Answer sequences

`respond` gives one scenario a list of answers for one route, served in order, one to each request the route matches, then the route's own answer again, or, with `then: keep`, the last answer again until the scenario ends (feature `fake.respond_keep`). Each answer takes what a route's `respond` takes but `file`: `status` (default 200), `headers`, at most one of `json`, `text`, `anthropic`, `openai`, `openai_responses` and `error`, and `delay`, with the same templates, so `{{body.id}}` copies the request's `id` and `{{seq}}` is the request's number in the log. Like a fault it carries the file's `headers` and `cors` headers but not the route's own, and logs each request it answers with `fault: true`:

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
  expect: { equal: { $.active: true } }
  save: { mark: $.last_seq }
# ... the steps that make the application call the route, and a received after the mark (EXE-07)
```

One scenario gets another answer from a route for all its requests with `then: keep`, as for an introspection that says a token is inactive, while every other scenario still gets the route's own answer:

```yaml
- id: token-revoked
  do: identity.respond
  as: revoked
  with: { route: introspect_active, answers: [{ json: { active: false } }], then: keep }
  expect: { equal: { $.active: true } }
  save: { mark: $.last_seq }
# ... the steps that make the application call the route, and a received after the mark (EXE-07)
```

- `respond` takes `route` (a route id; not `"*"`), `answers` (1 to 100), `then` (`route`, the default, or `keep`) and `for`. It acts on `routes/<id>`.
- Validation refuses a reference in `route`, `status`, `delay`, `then` or `for`, more than one body in an answer, an `anthropic`, `openai` or `openai_responses` answer with a status other than 200 or its own `Content-Type`, an `error` answer with a `status` or its own `Content-Type`, an `error` the catalog lacks, an unknown template and an unknown key (FAKE-01, EXE-01). The simulator checks the rest when the step runs, such as a `{{path.<name>}}` the route's path lacks or a `tool_use` stop without a tool block, and the step is ERROR FAKE-01 naming the answer.

### Faking an AI model

A route answers as an AI model's API with `respond.anthropic` (the Anthropic Messages API, `POST /v1/messages`), `respond.openai` (the OpenAI Chat Completions API, `POST /v1/chat/completions`) or `respond.openai_responses` (the OpenAI Responses API, `POST /v1/responses`, feature `sim.ai_openai_responses`), so an application's SDK, pointed at the simulator with its base URL setting such as `ANTHROPIC_BASE_URL`, reads a real reply with no model behind it. The API key the SDK sends, in `X-Api-Key` or `Authorization`, is recorded as `[redacted]` ([Hiding what a fake records](#hiding-what-a-fake-records)), so check it with a route's `match.headers`, not a claim on what was recorded. A request whose JSON body has `stream: true` gets the API's server-sent event stream (`text/event-stream`), any other a JSON reply. `match.anthropic`, `match.openai` and `match.openai_responses` tell requests apart by what the application sent:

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

- `anthropic` takes `text`, `tool_use: { id, name, input }` or both (text first), or `content`, a list of blocks in order: `{ text: ... }`, `{ tool_use: { id, name, input } }`, `{ thinking: { text, signature } }`, `{ redacted_thinking: <data> }`, `{ compaction: { content, encrypted_content, signature } }` (features `sim.ai_thinking` and `sim.ai_compaction`) and `{ block: { type, ... } }` (below); `stop_reason` (`end_turn`, `max_tokens`, `stop_sequence` with `stop_sequence`, `tool_use`, `pause_turn`, `refusal`, `model_context_window_exceeded` or `compaction`; default `tool_use` when there is a tool block, `compaction` for a compaction block alone, else `end_turn`); `model` (default: the request's `model`, or `proctor-sim` when the request names none); and `usage: { input_tokens, output_tokens, iterations, cache_creation_input_tokens, cache_read_input_tokens }` (default 0, and no `iterations` or cache counts), or `usage: omit` (below). The reply has `id` `msg_sim_<seq>` and each tool block its `id`, or `toolu_sim_<seq>_<index>`. Streamed, it is `message_start` with the usage's input counts, then for each block `content_block_start`, its deltas (`text_delta` word by word, or `input_json_delta` holding the input's JSON in pieces) and `content_block_stop`, a `ping` after the first block's start, then `message_delta` with the stop reason and `output_tokens`, and `message_stop`, as in Anthropic's [streaming](https://platform.claude.com/docs/en/build-with-claude/streaming) reference.
- The cache counts (feature `sim.ai_usage_cache`) are sent only when given: in the reply's `usage` and `message_start`'s, and in `message_delta`'s, which then also holds `input_tokens`, as the API's streams with [prompt caching](https://platform.claude.com/docs/en/build-with-claude/prompt-caching) do. `usage: omit` (feature `sim.ai_usage_omit`) sends the answer without `usage` anywhere, `anthropic` or `openai`, so a scenario can check an application that must not count on it.
- To check that the application asks for prompt caching, match its `cache_control` with `body_paths` on the route: a request without the breakpoint then never reaches this route and, unless another one matches, gets 404 and counts in `unmatched`. Name the block that must hold it, by index or filter, rather than `[*]`, which holds when any block has one:

  ```yaml
  - id: cached_chat
    match:
      method: POST
      path: /v1/messages
      body_paths:
        "$.system[-1].cache_control.type": ephemeral
        "$.tools[-1].cache_control.type": ephemeral
        "$.messages[-1].content[-1].cache_control.ttl": 1h
    respond: { anthropic: { text: Hello, usage: { input_tokens: 12, output_tokens: 3, cache_read_input_tokens: 2048 } } }
  ```

- `{ block: { type, ... } }` sends a block of a type the simulator doesn't build, such as a `server_tool_use` or `web_search_tool_result` block, as given, its text values templated, and streamed whole in its `content_block_start`, then `content_block_stop` (feature `sim.ai_raw_block`). A block the simulator builds (`text`, `tool_use`, `thinking`, `redacted_thinking` or `compaction`) is refused there (exit 2), so each is written one way.
- A `thinking` block is `{ type: thinking, thinking, signature }`: `text`, which may be `""` for thinking whose display is omitted, and `signature`, sent as it is (default `sig_sim_<seq>_<index>`), so a later request can be checked for the block sent back unchanged. Streamed, it starts empty, sends its text in `thinking_delta` pieces word by word (one empty piece for `""`) and its signature in one `signature_delta` before it stops. A `redacted_thinking` block is `{ type: redacted_thinking, data }`, its data text sent as it is, and streams whole in its `content_block_start`.
- A `compaction` block comes first in the answer and is `{ type: compaction, content, encrypted_content, signature }`: `content` is the summary, or `null` for a compaction that wrote none, and `encrypted_content` and `signature` are sent as they are (defaults `enc_sim_<seq>_<index>` and `sig_sim_<seq>_<index>`). How it is sent follows the request, as the [compaction](https://platform.claude.com/docs/en/build-with-claude/compaction) reference describes: a request with a top-level `compaction` parameter asks for compaction on demand, whose answer is the block alone, streamed whole in its `content_block_start`; a request with a `compact_20260112` edit in `context_management.edits` asks for compaction at a threshold, whose block other blocks may follow, and which streams as an empty block with its signature, then one `compaction_delta` with `content` and `encrypted_content`. A request that asks for neither, and one asking for compaction on demand when the answer has other blocks, get a 500, and the simulator's log names the cause. The calls a compaction made are reported in `usage`'s `iterations`, as the API reports them, so an application that counts compaction's cost can be checked: a list of `{ type, input_tokens, output_tokens }`, `type` being `compaction` or `message` (feature `sim.ai_usage_iterations`), sent in the answer's `usage` and, streamed, in `message_delta`'s. The simulator sends the counts you give, and doesn't check that they add up. Anthropic's published references don't show the first event of a threshold compaction's stream; the simulator sends the block's fields as the API's SDKs define them.
- `openai` takes `text`, `tool_calls` (a list of `{ id, name, arguments }`) or both; `finish_reason` (`stop`, `length`, `tool_calls` or `content_filter`; default `tool_calls` when there are calls, else `stop`); `model` (default: the request's `model`, or `proctor-sim` when the request names none); and `usage: { prompt_tokens, completion_tokens, prompt_tokens_details: { cached_tokens } }`, `prompt_tokens_details` sent only when given (feature `sim.ai_usage_cache`), or `usage: omit`. `arguments` is a mapping, sent as the JSON text the API sends, or text (below). A call's `id` defaults to `call_sim_<seq>_<n>`. Streamed, it is `chat.completion.chunk` events: the role, the text word by word, each call's `id`, `type` and `name` then its arguments in pieces, a last chunk with `finish_reason`, a usage chunk with no choices when the request asks for it with `stream_options.include_usage` and the answer has usage, and `data: [DONE]`.
- `openai_responses` takes `text`, `function_calls` (a list of `{ call_id, name, arguments }`) or both; `model` (default: the request's `model`, or `proctor-sim` when the request names none); and `usage: { input_tokens, output_tokens, input_tokens_details: { cached_tokens, cache_write_tokens }, output_tokens_details: { reasoning_tokens } }`, each count 0 unless given, or `usage: omit`, which sends `usage: null`. The reply is the API's response object, as the [Create a model response](https://developers.openai.com/api/reference/resources/responses/methods/create) reference shows it: `id` `resp_sim_<seq>`, `object: response`, `status: completed`, and `output`, a `message` item (`msg_sim_<seq>`) holding the text as one `output_text` part, then a `function_call` item (`fc_sim_<seq>_<n>`) for each call, its `call_id` defaulting to `call_sim_<seq>_<n>` and its `arguments` the JSON text. `instructions`, `max_output_tokens`, `parallel_tool_calls`, `previous_response_id`, `reasoning.effort`, `store`, `tool_choice`, `tools` and `metadata` repeat the request's, with the API's defaults when it sent none. Streamed, it is the events of [Responses streaming events](https://developers.openai.com/api/reference/resources/responses/streaming-events), each an `event:` line and a `data:` line with the event's `type` and a `sequence_number` from 0: `response.created` and `response.in_progress` with the response `in_progress`, no output and `usage: null`; for the text `response.output_item.added`, `response.content_part.added`, `response.output_text.delta` word by word, `response.output_text.done`, `response.content_part.done` and `response.output_item.done`; for each call `response.output_item.added` with empty `arguments`, `response.function_call_arguments.delta` with the arguments in pieces, `response.function_call_arguments.done` and `response.output_item.done`; then `response.completed` with the whole response and its usage. `stream.error` sends the API's `error` event, `{ type: error, code, message, param: null, sequence_number }`, its `code` being `stream.error.type`. A request's record keeps its JSON `body`, so a step reads what the application sent, such as `$.entries[0].body.instructions`, `input`, `tools`, `reasoning.effort`, `store` and `previous_response_id`.
- A tool call's `id` (feature `sim.ai_tool_use_id`) holds only letters, digits, `_` and `-`, and templates, such as `toolu_{{seq}}`, so a scenario can send the id a later request must answer; two calls of one answer with the same `id` are refused (exit 2), and one whose templates give an invalid or repeated id gets a 500.
- A tool's name holds only letters, digits, `_` and `-`, and its `input` or `arguments` is a mapping (default `{}`) or text, sent as it is, so a scenario can check what the application does with a tool call whose input isn't valid JSON, such as `'{"city": "Par'` (feature `sim.ai_tool_input_text`). Anthropic's API sends a tool's input as text only in a stream, as `input_json_delta` pieces, so an `anthropic` answer with one gets a 500 for a request without `stream: true`; OpenAI's sends `arguments` as text either way. Templates work in texts, inputs and `model`, as in `json`. An unknown key, a second body, a status other than 200 and a `Content-Type` header are refused (exit 2); answer an API error with `error`, one of the [API errors](#api-errors), or with `status` and `json`, and one that comes partway through a stream with `stream`.
- `stream` changes how a streamed answer is sent, so a scenario can check what the application does when a stream breaks or arrives in pieces (feature `sim.ai_stream_faults`). It takes one or more of `pause` (1ms to 10m), a wait before each event after the first; `stall` (1ms to 10m), which needs `stop_after`: after that many events the connection stays open and silent for that long, then the stream ends as `stop_after` says, cleanly, with the error event or dropped, so a client's read timeout is checked (feature `sim.ai_stream_stall`); a stall ends at once when the client hangs up or the simulator stops, and `/__proctor/reset` doesn't end one; `split` (1 to 64), which writes each event in pieces of 1 to that many bytes, flushing after each, so a client that reads one event across several reads, and must join its lines, is checked; the sizes follow a fixed sequence that starts again with each answer, so a failing run repeats (feature `sim.ai_stream_split`); `stop_after`, the number of events sent before the stream stops, counted in the order above, Anthropic's `event:` line with its `data:` line being one event each of OpenAI's `data:` lines one, `[DONE]` included, and a Responses event's `event:` line with its `data:` line one, so `stop_after: 4` on an Anthropic text answer sends `message_start`, `content_block_start`, `ping` and the first word; then at most one of `error: { type, message }`, an error event as the API sends it (Anthropic's `event: error` with `{ type: error, error: { type, message } }`, OpenAI's `data:` line with `{ error: { message, type, param, code } }`), after which the body ends, and `drop: true`, which closes the connection without ending the body, so the client reads an unexpected end of stream. With `stop_after` alone the body ends cleanly, without `message_stop` or `[DONE]`; `error` and `drop` need `stop_after`, and `stop_after: 0` sends the event or drop right after the headers. Templates work in `error.message`. A `stop_after` that isn't below the stream's event count, and a request without `stream: true`, get a 500 instead of a whole stream, since the answer can't break where it says, and the simulator's log names the cause:

  ```yaml
  respond: { anthropic: { text: Routing the ticket to billing., stream: { stop_after: 4, error: { type: overloaded_error, message: Overloaded } } } }
  ```

- `match.anthropic`, `match.openai` and `match.openai_responses` (one per route) take `tools_exactly` (the request offers exactly these tools, in any order; `[]` for none), `tools_include` (it offers at least these), `prompt_matches` (an RE2 pattern the text of the last `user` message must match as a whole, its text blocks joined by line breaks; write `(?s).*word.*` to find a word), `first_prompt_matches` (the same for the first `user` message, the prompt that started the conversation, which an agent's later requests still carry), `system_matches` (the same for the system prompt: Anthropic's `system`, or OpenAI's `system` and `developer` messages) and `turn` (`first` for a request whose `messages` hold no `assistant` message yet, `followup` for one that holds one or more, such as the request that returns a tool's result). A tool's name is its `name`, or for Chat Completions `function.name`. A request that isn't a JSON object with `messages` never matches. For `openai_responses`, the conversation is the request's `input`: text is one `user` message, and in a list the `user` messages' text is their `content`, text or its `input_text` parts joined by line breaks; the system prompt is `instructions` and the `system` and `developer` messages, joined by line breaks; and a request is a `followup` when it has a `previous_response_id`, or its `input` holds an `assistant` message, a `function_call` or a `function_call_output`. A request whose `input` is neither text nor a list never matches. A route with `prompt_matches`, `first_prompt_matches` or `system_matches` refuses, as `validate` does, a request with a `user`, `system` or `developer` message whose content part the API doesn't document for that role, such as Chat Completions' `type: text`, or that has no `content`, instead of reading its prompt as empty; a documented part that isn't text, such as `input_image`, adds no text.
- An agent's follow-up request ends with a `user` message that holds only `tool_result` blocks, whose text is empty, so `prompt_matches` can't tie it to its conversation. Match it by the prompt that started the conversation instead, and tell the turns apart with `turn`:

  ```yaml
  - id: digest-first
    match: { method: POST, path: /v1/messages, anthropic: { turn: first, first_prompt_matches: '(?s).*digest.*' } }
    respond: { anthropic: { tool_use: { name: fetch_feed, input: { feed: news } } } }
  - id: digest-followup
    match: { method: POST, path: /v1/messages, anthropic: { turn: followup, first_prompt_matches: '(?s).*digest.*' } }
    respond: { anthropic: { text: Digest written. } }
  ```

- One scenario gets other replies in turn with [answer sequences](#answer-sequences), such as a tool call, then an overloaded error, then the final text. Claim what the application sent, such as the tool results it returned, with `received`.

### API errors

A route's `respond.error`, or a `respond` step's answer's `error`, names an error the API sends, and the simulator answers with its status, its body and its `request-id` header as the provider documents them, so a scenario needn't know the body (feature `sim.ai_errors`):

```yaml
- id: gone
  match: { method: POST, path: /v1/messages }
  respond: { error: anthropic.not_found, headers: { x-should-retry: "false" } }
```

| `error` | Status | Body's `error` |
| --- | --- | --- |
| `anthropic.not_found` | 404 | `{ type: not_found_error, message: The requested resource could not be found. }` |
| `anthropic.prefill_not_supported` | 400 | `{ type: invalid_request_error, message: This model does not support assistant message prefill. The conversation must end with a user message. }` |
| `anthropic.extended_thinking_not_supported` | 400 | `{ type: invalid_request_error, message: '"thinking.type.enabled" is not supported for this model. Use "thinking.type.adaptive" and "output_config.effort" to control thinking behavior.' }` |
| `anthropic.enforced_spend_limit_reached` | 429 | `{ type: rate_limit_error, message: "You have reached your API usage limits: your organization has crossed its monthly API usage threshold, set based on your organization's API tier. You will regain access on 2026-09-01 at 00:00 UTC.", details: { error_code: enforced_spend_limit_reached } }`, with no `retry-after` |

- The body is `{ type: error, error: <above>, request_id: req_sim_<seq> }`, JSON, and the `request-id` header holds the same id, as Anthropic's [errors](https://platform.claude.com/docs/en/api/errors) reference describes them; the messages are those its [errors](https://platform.claude.com/docs/en/api/errors) and [rate limits](https://platform.claude.com/docs/en/api/rate-limits#reaching-your-spend-cap) references show, the last one with the date of its example.
- The catalog holds only errors whose status and whole body the provider's documentation shows. OpenAI's [error codes](https://developers.openai.com/api/docs/guides/error-codes) and [rate limits](https://developers.openai.com/api/docs/guides/rate-limits) guides give the status, type and code of their errors but not the message, so none is in it: answer one with `status` and `json`, such as `{ status: 503, json: { error: { message: ..., type: service_unavailable_error, param: null, code: server_is_overloaded } } }`. Anthropic's 529 `overloaded_error` isn't in it either: its errors reference shows no body for it, only the [streaming](https://platform.claude.com/docs/en/build-with-claude/streaming#error-events) error event's `{ type: overloaded_error, message: Overloaded }`, so answer it with `status: 529` and `json`, or mid-stream with `stream.error`.
- `headers` adds headers, such as `retry-after`, but not `Content-Type`; `status` and a second body are refused, and so is a name the catalog lacks, and an Anthropic error on a route whose `match` or `validate` names another API (exit 2, FAKE-01, EXE-01). An error that comes partway through a stream is `stream.error` ([Faking an AI model](#faking-an-ai-model)).

### Checking requests as the API does

A route's `validate: anthropic`, `validate: openai` or `validate: openai_responses` refuses a request the API would refuse, by the rules the API's documentation states, so an application that builds a conversation wrongly fails as it would against the real API instead of getting an answer (feature `sim.ai_validate`):

```yaml
- id: agent
  match: { method: POST, path: /v1/messages }
  validate: anthropic
  respond:
    anthropic:
      content:
        - thinking: { text: Look the order up first., signature: sig-agent }
        - tool_use: { id: "toolu_{{seq}}", name: get_order, input: { id: 42 } }
```

- The request is checked once its method, path, `host`, `query` and `headers` match the route, before the route's body conditions, and before a fault or a `respond` answer is used. A request that passes goes on to the body conditions, and to later routes when they don't hold.
- A refused request gets 400 with the API's `invalid_request_error`, also for a request with `stream: true`, and `X-Proctor-Sim: refused`: for Anthropic `{ type: error, error: { type: invalid_request_error, message }, request_id: req_sim_<seq> }`, for OpenAI, both APIs, `{ error: { message, type: invalid_request_error, param: null, code: null } }`. The message starts with where the request is wrong and a colon, such as `messages.3.content.0`, as the API's do. The request takes no fault or answer, and is logged with `refused`, that message, `status: 400` and `fault: false`. When `redact` changed the body, `refused` holds `[redacted]` in place of each value the message quotes from it.
- `validate` names the API of the route's `match.anthropic`, `match.openai` or `match.openai_responses` and of its `respond`, when they name one, or the route file is refused (exit 2); it also works on a route that answers with `json`, such as an error. A `respond` step's answer for the other API is refused (FAKE-01).
- `anthropic` checks what the [Messages API](https://platform.claude.com/docs/en/api/messages/create) reference states: the body is a JSON object, `model` is text, `max_tokens` a whole number of at least 0 and `messages` a list; each message is an object whose `role` is `user`, `assistant` or `system` and whose `content` is text or a list of objects, each with a `type`. Consecutive messages of one role are one turn, since the API combines them.
- It checks tool use as [Handle tool calls](https://platform.claude.com/docs/en/agents-and-tools/tool-use/handle-tool-calls) states it: an assistant turn with `tool_use` blocks that another turn follows must be followed by a user turn that starts with a `tool_result` for each of their ids; in a user turn, every `tool_result` block comes before any other block; and each `tool_use_id` names a `tool_use` block of an earlier assistant turn. A server tool's block, such as `server_tool_use`, needs no `tool_result`.
- It checks thinking as [Preserving thinking blocks](https://platform.claude.com/docs/en/build-with-claude/thinking#preserving-thinking-blocks) states it: when the latest assistant turn holds a `tool_use` block whose id the simulator sent, its `thinking` and `redacted_thinking` blocks must be exactly those the simulator sent with that answer, in order, with the same `signature` and text, or `data`. A `thinking` block the simulator sent with text `""`, thinking whose display is omitted, may come back with any text, which the API ignores. The simulator remembers what it sent with the newest 10,000 `tool_use` ids, from any route or answer and across `/__proctor/reset`; an id sent again is remembered with its newest answer.
- `openai` checks what [Create chat completion](https://developers.openai.com/api/reference/resources/chat/subresources/completions/methods/create) states: the body is a JSON object, `model` is text, `messages` a list of one or more objects whose `role` is `developer`, `system`, `user`, `assistant`, `tool` or `function`, and a `tool` message has `tool_call_id`. The reference states no rule that pairs tool calls with tool messages, so none is checked.
- `openai_responses` checks what [Create a model response](https://developers.openai.com/api/reference/resources/responses/methods/create) states: the body is a JSON object; `model`, `instructions` and `previous_response_id`, when given, are text; `store`, `stream` and `parallel_tool_calls` are true or false; `tools` is a list of objects with a `type`, a `function` tool having a `name`; and `input` is text or a list of objects, each an input item the reference documents. An item's `type`, when given, is one of `message`, `file_search_call`, `computer_call`, `computer_call_output`, `web_search_call`, `function_call`, `function_call_output`, `tool_search_call`, `tool_search_output`, `additional_tools`, `configuration_update`, `reasoning`, `reasoning_deadline`, `current_time_reminder`, `clock_call`, `clock_call_output`, `compaction`, `image_generation_call`, `code_interpreter_call`, `shell_call`, `shell_call_output`, `apply_patch_call`, `apply_patch_call_output`, `mcp_list_tools`, `mcp_approval_request`, `mcp_approval_response`, `mcp_call`, `custom_tool_call_output`, `custom_tool_call`, `compaction_trigger`, `item_reference`, `program`, `program_output`, `video_metadata_call`, `video_metadata_call_output`, `video_read_call` and `video_read_call_output`; an item with no `type` is a message, or an `item_reference` when it has an `id` and no `role`. A message's `role` is `user`, `assistant`, `system` or `developer`, and its `content` is text or a list of parts, each with a `type` the reference documents for that role: `input_text`, `input_image` or `input_file` for `system` and `developer`; those, `input_audio` and `input_video_reference` for `user`; and for `assistant` either all `output_text` and `refusal`, as in an output message, or all `input_text`, `input_image` and `input_file`, as in an input message. A `function_call` has `call_id`, `name` and `arguments` as text, a `function_call_output` has `call_id`, and an `item_reference` has `id`. Only the `type` of the other items is checked.
- Nothing else is checked, such as whether the model exists, the tools' schemas or the size of the request: a request the simulator accepts may still be one the API refuses.

### What the HTTP simulator keeps

A route's `record` changes what the simulator keeps of the requests it matches, faulted and refused ones included:

```yaml
- id: agent
  match: { method: POST, path: /v1/messages }
  record: { body_kept: 1048576, sha256: [$, "$.messages[*]", $.system] }
  respond: { anthropic: { text: Done. } }
```

- `body_kept` (65,536 to 8,388,608 bytes; default 65,536) is how much of the body an entry keeps, as it holds it: a JSON body as compact JSON, and a body kept as `body_text` up to where its JSON escapes would pass that many bytes, so a long conversation an agent sends is kept whole (feature `sim.body_kept`). An entry never holds more than a read answers (12 MiB): a body that would take it past that is cut sooner.
- `sha256` (1 to 32 JSON paths) adds `body_sha256` to the entry: for each path, the SHA-256, in hex, of the exact bytes the request sent for the value there, whitespace inside it included, so a scenario can show that a later request sent a block back byte for byte (feature `sim.body_sha256`). A path is written as in `body_paths`, with names, indexes and `[*]` but no filter. `$` is the whole body, every byte the simulator read, past 16 MiB too; a path with `[*]` gives a list of hashes, `[]` when it reaches nothing; any other gives one hash, and is left out when it reaches nothing. Only `$` is given for a body that isn't JSON or is larger than 16 MiB. An entry holds at most 10,000 hashes; past that it holds the first 10,000 and is `truncated: true`.
- A path that equals, holds or lies inside a `redact.json_paths` path is refused (exit 2), since a hash of a short secret gives it away; `$` is allowed, and left out of an entry whose body `redact` changed. Claim a hash as `"$.entries[0].body_sha256['$.messages[*]'][1]"`.

### HTTP simulator flags and limits

- `proctor-sim http --file FILE [--addr 127.0.0.1:18194] [--cert FILE --key FILE | --tls-name NAMES] [--ca-out FILE] [--proxy]` serves the route file and `/__proctor/routes` (which also lists the routes, the answer files' sha256 as `files` and the `intercept` hosts), `/__proctor/received`, `/__proctor/unbuilt?after=N` (the first answer after request N that couldn't be built, which a reset doesn't clear), `GET` and `POST /__proctor/faults`, `DELETE /__proctor/faults/<id>` and `POST /__proctor/reset`. `--tls-name` and a route file with `intercept` need `--ca-out`, which needs one of them.
- It keeps the newest 10,000 requests and 128 MiB of them (bodies, headers and queries), the first 64 KiB of each body, or a route's `record.body_kept` ([What the HTTP simulator keeps](#what-the-http-simulator-keeps)), with a text's JSON escapes counted (it reads up to 16 MiB and counts the rest in `body_bytes`), and answers at most 100 requests (12 MiB) per read. A route's, a fault's and an answer's `delay` are at most 10m, a fault's `times` at most 10,000 and `respond`'s `answers` at most 100; a route's `body_paths` lists at most 32 paths; a `file` answer is at most 8 MiB.

## WebSocket simulator

`proctor-sim ws` stands in for a WebSocket service your application connects to as a client, such as a streaming speech, chat or market-data API, and a fake driver of mode `ws` reads the sessions it recorded and changes how it answers for one scenario: `stream: { official: fake, policy: { mode: ws, file: environments/sims/stream.yaml } }` in `proctor.yaml` and `stream: { endpoint: "http://127.0.0.1:18195" }` in the binding, while the application connects to `ws://127.0.0.1:18195`. The simulator exits 2 on a wrong route file naming the line and the key, such as `line 9: routes[0].on_message[1].match: match takes exactly one of json, text, binary_frames and binary_bytes`.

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

- A route's `id` matches `^[a-z][a-z0-9_]{0,62}$`. Its `match` takes `path`, required, where `{name}` is one whole segment, and optional `query` and `headers` (`host` among them, the handshake's `Host`), each value exact text or `{ matches: <RE2> }`, matched as the HTTP simulator does. The first matching route wins, and two routes with the same `match` are refused. A handshake no route matches gets 404 with `X-Proctor-Sim: unmatched`, and a request on a route that isn't a WebSocket handshake gets 426 with `X-Proctor-Sim: not-websocket`, unless the route refuses it as below.
- `refuse: { status, headers, json | text }` (status 400 to 599) answers the handshake with that status and opens no connection, so it takes none of the other keys. Otherwise the simulator accepts the handshake, with the first subprotocol the client offers that `subprotocols` lists, or none (the client then decides whether to go on), sends the `on_open` frames, and closes with the route's `close` if it has one. Then it answers each message from the client with the first `on_message` rule that matches it: the rule's `reply` frames, then its `close`, if it has one.
- A frame is exactly one of `json`, sent as a text frame of compact JSON with its keys sorted, `text` and `binary`, written in standard base64, with an optional `delay` before it (1ms to 10m). Frames go out in order, and a delay holds every later frame and reply of the session; messages that arrive meanwhile are recorded at once and answered after it. A close from the client, or a dropped connection, ends the delay: the simulator sends nothing more, and still matches the messages that came before it, without replying.
- A rule's `match` is exactly one of `json`, a JSON subset of a text message that is JSON (every key it lists must match, and lists and other values must be equal, as a route's `body` in the HTTP simulator), `text`, the exact text or `{ matches: <RE2> }` over the whole message, `binary_frames: N` and `binary_bytes: N`. A binary rule matches the binary frame with which the session's binary frames, or their bytes, reach N or more, and only once. A rule needs `reply`, `close` or both.
- In a `json` frame of a reply to a `match.json` rule, a value that is exactly `{{message.<path>}}` becomes that field of the matched message, named by keys and list indexes joined by dots, as a JSON value, or `null` when it's missing; `{{message}}` is the whole message. So a reply can carry a request's `id`, as JSON-RPC and GraphQL over WebSocket need. Any other `{{...}}` value, and a template anywhere else, is refused.
- `close` takes `code` (1000 to 1014 but not 1004, 1005 or 1006, or 3000 to 4999), `reason` (at most 123 bytes) and `delay`.

### Sessions

The simulator records each handshake as a session before it answers, and adds to it as messages arrive. Besides the headers every simulator hides ([Hiding what a fake records](#hiding-what-a-fake-records)), it writes `[redacted]` in place of what `redact` lists: `headers`, `query`, and `json_paths`, keys joined by dots, in a JSON message from the client, whose `text` is then `[redacted]` too. With `json_paths`, the `text` is also `[redacted]` of a message that starts with `{` or `[` but isn't one JSON value, and of one whose object holds a key twice. To check that the application sent the right credential, match it in a route (`headers: { authorization: "Bearer sim-key" }`) and read that route's sessions. A binary frame's content isn't kept.

An entry (`kind: session`) has `route` (`""` when no route matched), `path`, `tls`, `query` and `headers` (each name mapped to the list of its values, header names in lower case), `status` (101 when it opened, or the refusal's, 404 or 426), `upgraded`, `subprotocol`, `script` (the id of the script that answered, `""` for the route's own answer), `open`, `messages`, `messages_truncated`, `text_frames`, `binary_frames`, `binary_bytes`, `min_binary_bytes` and `max_binary_bytes`, `matched` (the index of each rule that fired, in order), and `closed_by`, `close_code` and `close_reason`. `messages` lists what the client sent, oldest first: `type` (`text` or `binary`), `bytes`, and for a text message `text` and, when it is JSON, `json`, with `text_truncated: true` on a text cut at 64 KiB. A JSON message over 64 KiB leaves `json` out and has `json_truncated: true` instead, also when `redact` hid its text (feature `fake.json_cut_mark`). `closed_by` is `client` or `server` for the side whose close frame came first, with its code and reason, `dropped` when the connection ended without one, and `""` while the session is open or when it never opened. The entry's `truncated` is true when `messages_truncated` is, a message's text was cut or its `json` left out.

A session's messages count as [above](#secrets-sent-to-a-fake): each found value fails only the first scenario that reads it, counting a message's `text` and its `json` as one place.

### Scripts and reads

`script` opens a handle that changes how the simulator answers a route until the end of the scenario:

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
    do: stream.received
    with: { after: "${mark}", where: { $.route: stream } }
    eventually: { within: 5s, every: 200ms }
    expect:
      equal:
        $.count: 1
        "$.entries[0].query.encoding": [pcm_s16le]
        "$.entries[0].closed_by": server
        "$.entries[0].close_code": 1000
      any: { "$.entries[0].messages": { json.type: terminate } }
      at_least: { "$.entries[0].min_binary_bytes": 1600 }
```

- `script` takes `route`, the keys a route answers with (`refuse`, or `subprotocols`, `on_open`, `on_message` and `close`), which replace the route's own for each handshake on it from then on, and `for`. A session already open keeps the answer it started with. It acts on `routes/<id>`; `received` reads `routes/<id>` when `where` names an exact `$.route`, else `routes`.
- References such as `${run.id}` and saved values may stand in frame values, a refusal's body and header values, `match.json`, `match.text` and a close's `reason`, and not in `route`, a duration, a code, a count or a pattern. A route has at most one active script (FAKE-03), and a `route` that isn't in the simulator's route file is ERROR FAKE-02. Validation refuses wrong arguments (FAKE-01).

### WebSocket simulator flags and limits

- `proctor-sim ws --file FILE [--addr 127.0.0.1:18195] [--cert FILE --key FILE | --tls-name NAMES --ca-out FILE]` serves the routes and, on the same address, `GET /__proctor/routes`, `GET /__proctor/received`, `POST /__proctor/scripts`, `DELETE /__proctor/scripts/<id>` and `POST /__proctor/reset`; a route path under `/__proctor/` is refused. It logs one line per handshake and per session end, and on SIGINT or SIGTERM closes each open session with 1001.
- `--tls-name` and `--ca-out`, or `--cert` and `--key`, serve TLS as for `proctor-sim http` ([HTTP simulator](#http-simulator)): clients connect with `wss://`, and the driver's endpoint is `https://` with the CA as `ca_bundle`, as is a [ws](apis.md#ws) driver's `base_url` that connects to the simulator itself. A client that calls a fixed `wss://` host reaches the simulator through a hosts entry or a network alias for that name, with a certificate `--tls-name` makes for it; `proctor-sim http --proxy` doesn't pass a WebSocket handshake on ([Fixed HTTPS hosts](#fixed-https-hosts)).

- The simulator accepts any `Origin`, compresses nothing and answers pings. It keeps the newest 1,000 sessions and 64 MiB of them, at most 1,000 messages and 1 MiB of text a session, the first 64 KiB of each text message, and answers at most 100 sessions (12 MiB) per read. A message over 16 MiB closes its session with 1009. While a delay holds a session's replies, the simulator reads on until 10,000 messages or 16 MiB of text wait to be answered, then stops reading until they are. A route file holds at most 100 routes, a route or script at most 100 rules and 100 frames in each list, and a frame at most 1 MiB. Not supported: a frame repeated on a timer, such as a heartbeat, more than one rule answering one message, pings, forwarding to a real host, and reloading the route file.

## OpenID Connect simulator

`proctor-sim oidc` stands in for the OpenID Connect provider an application logs its users in through, and a fake driver of mode `oidc` says who logs in for one scenario and reads the requests the simulator got: `idp: { official: fake, policy: { mode: oidc, file: environments/sims/identity.yaml } }` in `proctor.yaml` and `idp: { endpoint: "http://127.0.0.1:18196" }` in the binding, while the application's issuer is `http://127.0.0.1:18196` (or `--issuer`, below). The configuration:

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

- A client's `id` matches `^[A-Za-z0-9][A-Za-z0-9._~-]{0,127}$`. A client with `secret_env` is confidential: the simulator reads its secret from that environment variable when it starts, and exits 2 when it isn't set, so the secret is never in the repository; give the application the same value. A client without it is public, as a single-page or mobile application is, and sends `client_id` alone.
- `grants` lists `authorization_code`, `refresh_token` and `client_credentials`; it defaults to the first two. `refresh_token` needs `authorization_code`, and `client_credentials` needs `secret_env`. A refresh token is issued with every code exchange of a client that has `refresh_token`.
- `redirect_uris` (at least one for `authorization_code`) and `post_logout_redirect_uris` are absolute `http` or `https` URLs without a fragment, at most 20 each, compared exactly, except that an `http` one on `127.0.0.1`, `[::1]` or `localhost` matches any port, as RFC 8252 says for loopback addresses, so each instance's application can listen on its own port.
- `pkce` is `required` (the default) or `optional`, which only a confidential client may take. `scopes`, when given, lists the only scopes the client may ask for; without it any scope is allowed. `audience` is the access token's `aud`, the client id when absent.
- A user's `id` matches `^[a-z][a-z0-9_]{0,62}$`; `sub` defaults to it. `claims` go into the user's `id_token` and userinfo answer as JSON values; they can't set `sub` or a claim the simulator sets for each token (`iss`, `aud`, `exp`, `iat`, `nbf`, `jti`, `nonce`, `auth_time`, `azp`, `at_hash`, `c_hash`, `sid`). The first user logs in when no scenario says otherwise.
- `auth_time: false` at the top of the file leaves the `auth_time` claim out of every `id_token` and access token, as a provider that sends it only on request does, so a scenario can check an application that must not count on it (feature `sim.oidc_auth_time`). It is `true` unless given.
- `lifetimes` take a duration each: `code` 1s to 10m (default 1m), `access_token` and `id_token` 1s to 24h (default 15m), `refresh_token` 1s to 720h (default 24h).
- `redact` adds `headers`, `query` and `form` names to the ones the simulator always hides (below).

### Endpoints

The simulator serves these under the issuer's path, so an issuer such as `http://idp:18196/realms/shop` has its token endpoint at `/realms/shop/token`:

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

- The simulator makes a 2048-bit RSA key when it starts and signs every `id_token` and access token with it (`RS256`, its `kid` in the header); the key lives only in memory, and a restarted simulator has a new one, as a provider that rotates its key would.
- An `id_token` holds `iss`, `sub`, `aud` and `azp` (the client id), `iat`, `exp`, `auth_time` (unless the file has `auth_time: false`), `sid` (the login), `at_hash`, the authorization request's `nonce`, and the user's claims. It is issued when the scope holds `openid`. A refresh gives a new one without `nonce`.
- An access token is a JWT with header `typ: at+jwt`: `iss`, `sub`, `aud`, `client_id`, `scope`, `iat`, `exp`, `jti` and, for a user, `auth_time` (unless the file has `auth_time: false`). A `client_credentials` token has the client id as `sub`, and no `id_token` or refresh token comes with it.
- A refresh token is opaque and used once: each refresh returns a new one, and the old one used again is `invalid_grant` and revokes every token of its login, as refresh token reuse detection does. A code used twice is `invalid_grant` and revokes the tokens issued for it (RFC 6749 4.1.2). userinfo then answers 401.
- `token`, `userinfo`, `introspect`, `revoke`, `discovery` and `jwks` answer a browser on the origin of any client's redirect URI (a loopback one on any port) with CORS headers, and its preflight with 204, allowing `accept`, `authorization` and `content-type`; another origin's preflight gets 403 with `X-Proctor-Sim: cors`.

The simulator refuses what a provider must refuse, with the error the specifications name:

| Request | Answer |
|---|---|
| authorize without `client_id`, for a client not in the configuration, without `redirect_uri` or with one the client didn't register | 400 with `error`, `error_description` and `X-Proctor-Sim: refused`, and no redirect |
| authorize without `response_type`, with one other than `code`, without `code_challenge` for a client that requires PKCE, with `code_challenge_method` other than `S256`, `response_mode` other than `query`, `prompt` with `none` and another value, a scope the client may not ask for, `request` or `request_uri` | A redirect with `error` (`invalid_request`, `unsupported_response_type`, `invalid_scope`, `request_not_supported`, `request_uri_not_supported`), `error_description`, `state` and `iss` |
| token, introspect or revoke with the parameters in the query, a body that isn't a form, or a parameter given twice | 400 `invalid_request` |
| an unknown client, a confidential client without its secret or with a wrong one, a public client that sends a secret, a client assertion, or a public client on introspect | 401 `invalid_client`, with `WWW-Authenticate: Basic` when the client used Basic |
| a code the simulator didn't issue, issued to another client, used before or expired, a `redirect_uri` that differs from the authorization request's, a `code_verifier` that is missing, doesn't match the `code_challenge` or comes without one | 400 `invalid_grant`, its `error_description` saying which |
| a grant type the simulator doesn't have, or one the client may not use | 400 `unsupported_grant_type` or `unauthorized_client` |
| userinfo without a token, with an unknown, expired or revoked one, or a token in the query | 401 with `WWW-Authenticate: Bearer` and `error="invalid_token"`, or 400 `invalid_request`; a token without `openid` or for no user is 403 `insufficient_scope` |
| end_session with an `id_token_hint` the simulator didn't sign, or a `post_logout_redirect_uri` the client didn't register | 400 `invalid_request`, and no redirect |

### Logins and reads

A scenario that needs another user or outcome says so with `login`, which lasts until the end of the scenario:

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
    with: { after: "${mark}", where: { $.client: shop-web, $.endpoint: authorize } }
    expect:
      equal:
        $.count: 1
        "$.entries[0].user": bob
        "$.entries[0].query.code_challenge_method": [S256]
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
# ... after each, the sign-in it answers and a received of its client (EXE-07)
```

- `login` takes `client`, required, and either `user` (a user id from the configuration; the first user when absent), with optional `claims`, `access_token_claims`, `lifetimes` and `token_error`, or `error` alone. `times` (1 to 10,000) limits how many authorization requests it answers, after which the client logs the first user in again and may take another `login`, and `for` how long it lasts. It acts on `clients/<id>`.
- `claims` are added to the user's in the `id_token` and userinfo; `sub` there replaces the user's in every token and in userinfo, so each run can log in a user of its own. A claim the simulator sets, such as `nonce`, `aud`, `iss` or `exp`, replaces the simulator's value in the `id_token` only, to check that the application refuses a token whose nonce or audience is wrong. `access_token_claims` are added to the access token, and may replace its claims the same way.
- `lifetimes` take `code`, `access_token`, `id_token` and `refresh_token` in the ranges of the configuration. Each login keeps them, and its claims, through every refresh.
- `error` redirects the authorization request back with `code` (`access_denied`, `login_required`, `consent_required`, `interaction_required`, `account_selection_required`, `invalid_request`, `invalid_scope`, `unauthorized_client`, `unsupported_response_type`, `server_error` or `temporarily_unavailable`), its `description` and the `state`. `token_error` lets the authorization succeed and answers the code exchange with `code` (`invalid_grant`, `invalid_request`, `invalid_client`, `unauthorized_client`, `unsupported_grant_type`, `invalid_scope`, `server_error` or `temporarily_unavailable`), its `description` and `status` (400 to 599; 401 for `invalid_client`, 500 for `server_error`, 503 for `temporarily_unavailable` and 400 for the rest when absent).
- References such as `${run.id}` and saved values may stand in claim values and descriptions, not in `client`, `user`, a code, a status, a duration or a count. A client has at most one active login (FAKE-03), and a `client` or `user` that isn't in the configuration is ERROR FAKE-02. Validation refuses wrong arguments (FAKE-01).
- An entry (`kind: request`) has `endpoint` (one of the endpoint names above, `""` when unmatched), `method`, `host`, `path`, `tls`, `query`, `headers` and `form` (each name mapped to the list of its values, header names in lower case), `body_text` for a body that isn't a form, `body_bytes`, `body_truncated`, `client` (the client it named or authenticated as), `user` (the user it logged in or acted for), `status`, `error` (the OAuth error the simulator answered or redirected with, `""` for none) and `login` (the id of the login that answered it, `""` for the configuration's own answer). `truncated` is `body_truncated`. `received` reads `clients/<id>` when `where` names an exact `$.client`, else `clients`.

Besides the headers every simulator hides, the simulator writes `[redacted]` in place of the form fields `client_secret`, `client_assertion`, `assertion`, `code`, `code_verifier`, `refresh_token`, `token`, `access_token`, `id_token_hint` and `password`, of the query parameters `access_token`, `client_secret` and `id_token_hint`, and of what `redact` lists, before it keeps anything, so what a provider is meant to receive never fails a read. A body that isn't written as `name=value` fields joined by `&`, such as JSON, is kept as `[redacted]` as a whole, whatever its `Content-Type`, since a field can't be looked up in it.

### OpenID Connect simulator flags and limits

- `proctor-sim oidc --file FILE [--addr 127.0.0.1:18196] [--issuer URL] [--cert FILE --key FILE | --tls-name NAMES --ca-out FILE]` serves the endpoints and, on the same address, `GET /__proctor/routes` (the issuer, endpoints, clients and users), `GET /__proctor/received`, `POST /__proctor/logins`, `DELETE /__proctor/logins/<id>` and `POST /__proctor/reset`, which also clears every code and token (the key stays). It logs one line per request, with its endpoint, status, error, client, user and login but no headers, bodies or tokens.

- `--issuer` is the URL the application reaches the simulator at, compared exactly with what tokens hold, such as `http://oidc-sim:18196` from a container while the driver's endpoint is `http://127.0.0.1:18196`; without it the issuer is `http://` (or `https://`) and the address the simulator listens on, so `--addr 127.0.0.1:0` works for an instance, and an address such as `0.0.0.0:18196` needs `--issuer`. It has no query, fragment or trailing `/`, and its scheme matches whether the simulator serves TLS.
- `--tls-name` and `--ca-out`, or `--cert` and `--key`, serve HTTPS as for `proctor-sim http` ([HTTP simulator](#http-simulator)): the issuer is `https://`, the application trusts the CA file, and the driver's endpoint is `https://` with it as `ca_bundle`.

- The simulator keeps the newest 10,000 requests and 64 MiB of them, the first 64 KiB of a body that isn't a form, and reads at most 1 MiB of a body (413 past it). It keeps the newest 100,000 codes and tokens, and answers at most 100 requests (12 MiB) per read. A configuration holds at most 100 clients and 1,000 users. Not supported: a login page, the implicit and hybrid flows, `response_mode` other than `query`, request objects, `private_key_jwt` and `client_secret_jwt`, signing algorithms other than `RS256`, encrypted tokens, pushed authorization requests, device authorization, token exchange, DPoP, front- and back-channel logout, dynamic client registration, filtering userinfo claims by scope, and reloading the configuration.

## Mail simulator

`proctor-sim mail` stands in for the mail provider an application sends through over SMTP or reads a mailbox from over IMAP, and a fake driver of mode `mail` reads the mail the simulator accepted, what it refused and the IMAP commands it answered, puts messages into a mailbox and makes an SMTP stage or IMAP command fail, each for one scenario. The simulator relays nothing: mail it accepts stays in its log, and in its own mailboxes when a recipient is one of its users. Declare `mail: { official: fake, policy: { mode: mail, file: environments/sims/mail.yaml } }` in `proctor.yaml` and `mail: { endpoint: "http://127.0.0.1:18197" }` in the binding, the simulator's control API. The configuration:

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

- A user's `name` is the login name the application gives over SMTP and IMAP, compared ignoring case, and matches `^[A-Za-z0-9][A-Za-z0-9._%+@-]{0,127}$`. The simulator reads the user's password from the environment variable `password_env` names when it starts, and exits 2 when it isn't set, so the password is never in the repository. Give the application the same value, such as through a cli command's `env` and the binding's `<NAME>_env`, which also makes it a secret Proctor looks for in what the application sends (below). At most 100 users.
- `addresses` (at most 20 a user) are where mail for the user lands: a message the simulator accepts for one of them goes into the user's INBOX. With `save_sent: true`, a copy of each message the user sends goes into the user's `\Sent` folder, marked `\Seen`, as a provider that files sent mail does. Nothing else goes anywhere.
- `folders` lists the user's folders besides INBOX, which every user has; without it a user has INBOX and `Sent` with `\Sent`. A name is printable ASCII without `"`, `\`, `%`, `*` or `&`, with `/` between levels, and `special_use` is one of `\All`, `\Archive`, `\Drafts`, `\Flagged`, `\Junk`, `\Sent` and `\Trash` (RFC 6154), each on one folder at most. At most 50 folders a user; IMAP can't create, delete or rename one.
- `messages` (at most 1,000 a user) are in the mailboxes when the simulator starts and after a reset, in the order listed. Each has `folder` (INBOX when absent), `flags` (`\Seen`, `\Answered`, `\Flagged`, `\Deleted`, `\Draft` or a keyword), `date` (RFC 3339; the message's `INTERNALDATE`, and its `Date` header unless it is `raw`; the time it is put there when absent), and either `from`, `to` and `cc` (addresses such as `Customer <customer@example.test>`), `subject`, `text` and `html` (one gives a single part, both a `multipart/alternative`) and `headers` (any but the ones those keys set; a `Message-ID` is made when absent), or `raw`, the whole RFC 5322 message.
- `redact.headers` names headers of the mail the application sends whose values the simulator replaces with `[redacted]` before it keeps anything (below).

### Pointing the application at the simulator

The simulator speaks SMTP and IMAP only over TLS, as a provider does, with a certificate for the names `--tls-name` lists, signed by a CA it makes at start and writes to `--ca-out`, as for [HTTP simulator](#http-simulator) (or `--cert` and `--key`):

```sh
MAIL_BILLING_PASSWORD=... proctor-sim mail --file proctor/environments/sims/mail.yaml \
  --smtp 127.0.0.1:18587 --imaps 127.0.0.1:18993 --control 127.0.0.1:18197 \
  --tls-name mail.sim.test,127.0.0.1 --ca-out /tmp/sim/mail-ca.pem
```

- `--smtp` (default `127.0.0.1:18587`) is SMTP submission: it offers STARTTLS, and AUTH PLAIN and LOGIN only after it, and refuses mail from a session that hasn't logged in. `--smtps` serves SMTP over implicit TLS, as port 465 does. `--imaps` (default `127.0.0.1:18993`) is IMAP over implicit TLS, as port 993 is, and `--imap` IMAP with STARTTLS, which refuses LOGIN before it. An empty address turns a port off.
- Make the application trust the `--ca-out` file, and only it, in the test environment: `SSL_CERT_FILE` for Python's `ssl.create_default_context()` and other OpenSSL clients, `NODE_EXTRA_CA_CERTS` for Node.js, or the client's own option. A client that doesn't trust it fails its handshake, and the simulator logs the error. A restarted simulator makes a new CA.
- An application configured with a mail host and port, such as `SMTP_HOST` and `SMTP_PORT`, takes the simulator's. One that hard-codes its provider's hosts, such as `smtp.mail.example.test:587` and `imap.mail.example.test:993`, reaches the simulator through DNS: list those names in `--tls-name`, resolve them to the simulator in the application's container, and start the simulator on the ports the application dials. In Compose, run the simulator on the application's network with the names as aliases ([Simulators in containers](#simulators-in-containers)), or give the application `extra_hosts` that map them to the simulator's address:

```yaml
# compose.yaml
services:
  mail-sim:
    image: gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
    user: "${SIM_USER:?set SIM_USER to your user and group ids, such as 1000:1000}"
    command: [/opt/proctor/proctor-sim, mail, --file, /sims/mail.yaml, --smtp, "0.0.0.0:587", --imaps, "0.0.0.0:993", --control, "0.0.0.0:18197",
      --tls-name, "smtp.mail.example.test,imap.mail.example.test", --ca-out, /ca/mail-ca.pem]
    environment: [MAIL_BILLING_PASSWORD]
    sysctls: { net.ipv4.ip_unprivileged_port_start: "0" }
    volumes:
      - ${SIMS_DIR:?}/proctor-sim:/opt/proctor/proctor-sim:ro
      - ./proctor/environments/sims:/sims:ro
      - ${PROCTOR_INSTANCE_DIR:?}/ca:/ca
    networks:
      default: { aliases: [smtp.mail.example.test, imap.mail.example.test] }
    ports: ["127.0.0.1:18197:18197"]
  app:
    # the application under test, with its own image and settings
    environment:
      MAIL_PASSWORD: ${MAIL_BILLING_PASSWORD}
      SSL_CERT_FILE: /etc/mail-ca/mail-ca.pem
    volumes: ["${PROCTOR_INSTANCE_DIR:?}/ca:/etc/mail-ca:ro"]
```

- `--control` (default `127.0.0.1:18197`) serves the HTTP control API the driver reads. It hands out every message the application sent, so keep it on loopback, or in a container publish it on `127.0.0.1` only; the simulator warns at start when it listens beyond loopback. The driver's `endpoint` is `http://` and that address.

### Reads, seeds and faults

[Reading what a fake received](#reading-what-a-fake-received) reads the mail an application sent. `seed` puts messages into a user's folder, and `fail` makes an SMTP stage or IMAP command fail; the driver removes the messages, or the fault, when the scenario ends:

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
# ... after each, the step that makes the application read or send mail, and a received that shows it (EXE-07)
```

- The simulator records three kinds of entry in one sequence, so `where: { $.kind: email }` reads only the mail. Addresses are kept as the application wrote them, and a `where` on one compares them without regard to case.
- An `email` has `session`, `auth_user` (the user it logged in as), `tls`, `envelope_from` and `envelope_to` (from `MAIL FROM` and `RCPT TO`, so a Bcc recipient shows only there), `from`, `to`, `cc` and `reply_to` (the addresses in those headers), `subject` (decoded), `message_id`, `date`, `text` and `html` (the first plain and HTML parts that aren't attachments, decoded to UTF-8, with lines ending in `\n`; `null` when there is none), `attachments` (`filename`, `content_type`, `bytes`, and `text` for a text attachment, with `text_truncated`), `headers` (each name in lower case mapped to its decoded values), `size`, `text_truncated` and `html_truncated` (true when its text or HTML was cut at 256 KiB), `delivered` (the `user/folder` mailboxes it went into). Its `truncated` is true when its text, HTML or a text attachment was cut at 256 KiB.
- A `refusal` has `session`, `stage` (`connect`, `auth`, `mail`, `rcpt` or `data`), `code`, `text`, `fault` (true when a `fail` answered), `fault_id` (that fault's `id`, `""` without one), `auth_user` (for a failed login, the name the application gave), `tls`, `envelope_from`, `envelope_to` and `subject` (at `data`). The simulator refuses a wrong password (535), a login or mail before STARTTLS (530), mail before a login (530), and a message over 35 MiB (552, at `mail` when the application declared its size, otherwise at `data`).
- An `imap` entry has `session`, `user`, `tls`, `tag`, `command` (such as `UID FETCH`), `args` (as sent, with LOGIN's and AUTHENTICATE's credentials and an APPEND's message hidden), `mailbox` (the selected folder), `status` (`OK`, `NO`, `BAD` or `BYE`), `text` (the answer's, with its response code), `fault` and `fault_id`. A command refused before the simulator could read it whole, or whose name it doesn't know, has `[redacted]` as `args`, and one whose name it doesn't know has an empty `command` and `tag`, since they may be part of a password. `where: { $.command: FETCH }` also reads `UID FETCH`, and likewise for the other UID commands.
- `seed` takes `user`, required, `folder` (INBOX when absent), `messages` (1 to 100, each as in the configuration, without `folder`), and `for`, after which the simulator removes the messages itself. The messages get the next UIDs, and a session that has the folder selected sees them arrive (`EXISTS`, and in `IDLE` at once) and go (`EXPUNGE`); a copy or move of one goes with it. It acts on `imap/users/<user>/<folder>`.
- `fail` takes `smtp: { stage, code, text }` or `imap: { command, answer, text }`, `times` (1 to 10,000; each answer it changes counts) and `for`. An SMTP fault answers `code` (400 to 599) and `text` at its stage: `connect` in the greeting, closing the connection, `auth` after the client sent its credentials, `mail`, `rcpt` for each recipient, and `data` after the message's end, which then isn't kept. An IMAP fault answers `command` (`APPEND`, `AUTHENTICATE`, `CAPABILITY`, `CHECK`, `CLOSE`, `COPY`, `CREATE`, `DELETE`, `ENABLE`, `EXAMINE`, `EXPUNGE`, `FETCH`, `ID`, `IDLE`, `LIST`, `LOGIN`, `LOGOUT`, `LSUB`, `MOVE`, `NAMESPACE`, `NOOP`, `RENAME`, `SEARCH`, `SELECT`, `STARTTLS`, `STATUS`, `STORE`, `SUBSCRIBE`, `UNSELECT` or `UNSUBSCRIBE`, the UID form included) with `NO` or `BAD` and `text`, or with `BYE`, closing the connection; `CONNECT` refuses the connection in its greeting with `BYE`. It acts on `smtp/<stage>` or `imap/commands/<command>`. A client that retries on its own counts every try: Python's `smtplib` tries PLAIN, then LOGIN, so `times: 1` refuses only the first.
- References such as `${run.id}` and saved values may stand in a seeded message's text, addresses, headers, `raw` and `date`, and a fault's `text`; not in `user`, `folder`, a stage, command, answer, code, duration or count. A stage or command has at most one active fault (FAKE-03), and a `user` or `folder` the configuration doesn't have is ERROR FAKE-02. Validation refuses wrong arguments (FAKE-01).
- `received` reads `smtp` for `email` and `refusal` entries and `imap` for `imap` ones; a relation names one: `{ act: { driver: app, target: invoices }, shows: [{ driver: mail, target: smtp }] }`.

The secret scan covers every entry: what a recipient would read, and an IMAP command's `args`; the content of an attachment that isn't text isn't kept. The simulator never keeps a password the application logs in with, and `redact.headers` hides a header of the mail the application is meant to send.

### Mail simulator flags and limits

- `proctor-sim mail --file FILE [--smtp ADDR] [--smtps ADDR] [--imap ADDR] [--imaps ADDR] [--control ADDR] [--hostname NAME] (--tls-name NAMES --ca-out FILE | --cert FILE --key FILE)` serves SMTP and IMAP on the ports given and, on `--control`, `GET /__proctor/routes` (the configuration's sha256, the ports, the users and their folders), `GET /__proctor/received`, `GET` and `POST /__proctor/faults`, `DELETE /__proctor/faults/<id>`, `GET` and `POST /__proctor/seeds`, `DELETE /__proctor/seeds/<id>` and `POST /__proctor/reset`, which also puts the configuration's messages back. `--hostname` is the name in the greetings, the first `--tls-name` host name by default. It logs one line per message accepted, refusal, login and IMAP command answered `NO`, `BAD` or `BYE`, without passwords or message content. The driver's endpoint is the control API, which doesn't answer on an SMTP or IMAP port.

- SMTP: EHLO and the older greeting it replaces, STARTTLS, AUTH PLAIN and LOGIN (with or without an initial response), MAIL (`SIZE` checked: 552 past the limit, 501 when it isn't a whole number), RCPT (at most 100), DATA, RSET, NOOP, VRFY, HELP and QUIT, advertising `SIZE`, `8BITMIME`, `ENHANCEDSTATUSCODES` and `SMTPUTF8`; not `PIPELINING`, `CHUNKING` (BDAT), `DSN` or other mechanisms.
- IMAP4rev1 with `LITERAL+`, `SASL-IR`, `ID`, `IDLE`, `MOVE`, `NAMESPACE`, `SPECIAL-USE`, `UIDPLUS`, `UNSELECT`, `ENABLE` and `CHILDREN`: CAPABILITY, NOOP, LOGOUT, ID, STARTTLS, LOGIN, AUTHENTICATE PLAIN, ENABLE, NAMESPACE, LIST and LSUB (with `*` and `%`, the special-use attribute on each folder, and the `SPECIAL-USE` selection option), STATUS, SELECT, EXAMINE, APPEND, SUBSCRIBE, CHECK, CLOSE, UNSELECT, EXPUNGE, SEARCH, FETCH, STORE, COPY and MOVE, the last five also as UID commands, and IDLE. SEARCH takes `ALL`, the flag keys (`SEEN`, `UNSEEN` and the rest), `KEYWORD`, `FROM`, `TO`, `CC`, `BCC`, `SUBJECT`, `HEADER`, `BODY`, `TEXT`, `SINCE`, `BEFORE`, `ON`, `SENTSINCE`, `SENTBEFORE`, `SENTON`, `LARGER`, `SMALLER`, `UID`, sequence sets, `NOT`, `OR` and groups, matching text ignoring case in decoded headers. FETCH takes `FLAGS`, `UID`, `INTERNALDATE`, `RFC822.SIZE`, `ENVELOPE`, `BODY`, `BODYSTRUCTURE`, `RFC822`, `RFC822.HEADER`, `RFC822.TEXT`, the macros `ALL`, `FAST` and `FULL`, and `BODY[section]<start.length>` and `BODY.PEEK[...]` with `HEADER`, `HEADER.FIELDS`, `HEADER.FIELDS.NOT`, `TEXT`, `MIME` and part numbers; a `BODY[...]` fetch without `PEEK` sets `\Seen` in a folder opened with SELECT. A folder opened with EXAMINE refuses STORE, EXPUNGE and MOVE. A number in a command is at most 4294967295, as in IMAP4rev1: a larger one, or a `<start.length>` with a length of 0, is answered `BAD`, and a start behind the end gives an empty text. The simulator answers a command over a limit `BAD` after skipping the rest of it, its `{size+}` literals included. It answers `BYE` and closes the connection when it can't tell where the command ends: a `{size+}` literal with a size over 4294967295, or one at the end of a line that is too long.
- Limits: a message is at most 35 MiB; an IMAP command is at most 36 MiB, with at most 1,000 literals, each at most 64 KiB outside APPEND, and lines of at most 64 KiB; the mailboxes hold at most 512 MiB; the log keeps the newest 10,000 entries and 128 MiB, and the first 256 KiB of an email's text and of its HTML; a read answers at most 100 entries (12 MiB). An idle connection is closed after 5 minutes, IDLE after 30. Not supported: relaying or forwarding mail anywhere, unauthenticated SMTP, SMTP without TLS, CRAM-MD5, XOAUTH2 and other SASL mechanisms, `\Recent` (always 0), CONDSTORE, QRESYNC, ESEARCH, SORT, THREAD, BINARY, COMPRESS, NOTIFY, METADATA, quotas, ACLs, creating, deleting or renaming folders over IMAP, POP3, character sets other than UTF-8, US-ASCII and ISO-8859-1 (and Windows-1252, read as ISO-8859-1) when decoding text, and reloading the configuration.

## gRPC simulator

`proctor-sim grpc` stands in for a gRPC service your application calls, such as a payment service, and a fake driver of mode `grpc` reads the calls it recorded and makes a method fail or answer late for one scenario: `payments: { official: fake, policy: { mode: grpc, file: environments/sims/payments.yaml } }` in `proctor.yaml` and `payments: { endpoint: "http://127.0.0.1:18198" }` in the binding, while the application dials `127.0.0.1:18198`. The simulator answers gRPC and its control API on the same address.

Keep the route file, and a copy of each `.proto` file it names, under `proctor/environments/` ([The file a simulator serves](#the-file-a-simulator-serves)), so they're protected and `proctor diff` shows their changes. The simulator exits 2 on a wrong route file naming the line, such as `line 9: route charge_ok: respond.message for payments.v1.ChargeResult: unknown field "colour"`.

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

- `protos` lists the `.proto` files the simulator compiles when it starts, as clean paths relative to the route file's folder, which is also where their imports are looked up: a file that imports `payments/v1/common.proto` finds it at `payments/v1/common.proto` beside the route file. Every file a compile needs is listed, imports included, so Proctor hashes each one ([The file a simulator serves](#the-file-a-simulator-serves)); an import that isn't listed, a file that doesn't compile, a symbolic link, `..` and a list without a service exit 2. The standard imports (`google/protobuf/*.proto`) are built in and aren't listed. At most 100 files of 8 MiB each.
- A route's `id` matches `^[a-z][a-z0-9_]{0,62}$`. `match` takes `service`, the service's full name, and `method`, both required and defined in `protos`, and optional `message` and `metadata`. The simulator answers unary and server-streaming methods; a route on a client-streaming or bidirectional method exits 2, and so do routes on `grpc.health.v1.Health` and `proctor.sim.v1.Sim`, which the simulator answers itself (below).
- `message` is a subset of the request, as a route's `body` is in the HTTP simulator: every field it lists must match, and lists, maps' listed keys and other values must be equal. The simulator reads it with the method's request type when it starts, so a field the type doesn't have, or a value of the wrong kind, exits 2, and a field may be written by its name in the `.proto` file or its JSON name (`amount_cents` or `amountCents`). Values are compared as protobuf's JSON mapping writes them, so `amount_cents: 999` matches an `int64` field the JSON shows as `"999"`, an enum matches by name or number, and a field the request doesn't set matches its default (`0`, `""`, `false`), as proto3 sends it. `{ matches: ... }` in `message` exits 2; leave a field that varies out of the match and claim it with `received`.
- `metadata` matches request metadata, keys in any case, each value exact text or `{ matches: <RE2> }` over the whole value; a key sent more than once matches when any of its values does. A `-bin` key's values are compared as standard base64. Keys starting `grpc-` exit 2.
- The first matching route wins, and two routes with the same `match` exit 2, compared after reading `message` with the request type, so `amountCents: 5` and `amount_cents: "5"` are the same match. A call no route matches is answered `UNIMPLEMENTED`, with the message `proctor-sim grpc: no route matches <method>` and the trailer `x-proctor-sim: unmatched`, logged and counted in `unmatched`: `UNIMPLEMENTED` is what a gRPC server answers for a method it doesn't serve, while `NOT_FOUND` is an answer an application may take as its own, such as an unknown customer, and pass on. A call to a method `protos` don't define, or to a client-streaming or bidirectional one, is answered the same way without reading its messages.
- `respond` takes, for a unary method, exactly one of `message` and `status`, and for a server-streaming method `messages`, a list of at most 1,000 messages sent in order, `status`, or both, the status ending the stream after the messages; and `delay` (1ms to 10m) before the first. A message is read with the method's response type when the simulator starts, so an unknown field or a wrong value exits 2.
- `status` takes `code`, a canonical code name other than `OK` (`CANCELLED`, `UNKNOWN`, `INVALID_ARGUMENT`, `DEADLINE_EXCEEDED`, `NOT_FOUND`, `ALREADY_EXISTS`, `PERMISSION_DENIED`, `RESOURCE_EXHAUSTED`, `FAILED_PRECONDITION`, `ABORTED`, `OUT_OF_RANGE`, `UNIMPLEMENTED`, `INTERNAL`, `UNAVAILABLE`, `DATA_LOSS`, `UNAUTHENTICATED`), an optional `message`, and optional `details`, at most 20 messages written as protobuf's JSON mapping writes an `Any`, with `"@type"` and the message's fields. `"@type"` is a full name, such as `google.rpc.ErrorInfo`, or a type URL; the `google.rpc` error details (`ErrorInfo`, `RetryInfo`, `BadRequest` and the rest) are built in, and a message from `protos` works too. The details reach the client in `grpc-status-details-bin`, as gRPC's status API reads them.

Besides the metadata every simulator hides, the simulator writes `[redacted]` in place of what `redact` lists before it keeps anything: `metadata` keys, and `fields`, field names joined by dots in the request message, such as `card.number`, written by their names in the `.proto` file. With `fields`, `message_invalid` doesn't quote the value that keeps a message from being shown as JSON. To check that the application sent the right credential, match it in a route (`metadata: { authorization: "Bearer sim-key" }`) and read that route's calls.

`fail` makes a method fail until the end of the scenario:

```yaml
# proctor.yaml relates the request to the method: { act: { driver: http, target: /api/checkout }, shows: [{ driver: payments, target: methods/payments.v1.Payments/Charge }] }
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
    with: { after: "${mark}", where: { $.method: payments.v1.Payments/Charge, $.message.customer_id: "c-${run.id}" } }
    expect:
      equal:
        $.count: 1
        "$.entries[0].fault": true
        "$.entries[0].code": UNAVAILABLE
        "$.entries[0].metadata.x-vendor-key": ["[redacted]"]
        "$.entries[0].message.amount_cents": "1500"
```

- A method is named `package.Service/Method`, such as `payments.v1.Payments/Charge`, without a leading `/`, in the driver's arguments, targets and entries.
- An entry (`kind: call`) has `route`, `method`, `tls`, `metadata`, `message` or `message_text`, `message_truncated`, `message_invalid`, `message_bytes`, `unknown_fields`, `code`, `sent`, `fault` and `fault_id` (the `id` of the fault that changed the call, `""` without one). `route` is `""` when no route matched the call. `metadata` maps each key, in lower case, to the list of its values, `-bin` values in standard base64, with the `:authority`, `content-type` and `user-agent` the client sent. `message` is the request as protobuf's JSON mapping writes it, with field names from the `.proto` file and every field present, unset ones at their defaults, so `"$.entries[0].message.amount_cents": "1500"` claims an `int64`; a `where` on it compares that JSON too, so it gives an `int64` as text and an enum by name. It is `null`, with `message_invalid` saying why, when the request didn't decode or no message came, and `null` for a method `protos` don't define and for a client-streaming or bidirectional one, whose messages the simulator doesn't read. `unknown_fields` is true when the request held fields the request type doesn't have, as when the application was built from a newer `.proto` file. `code` is the canonical name the simulator answered with, `OK` included, and `""` when it sent none, as when the client gave up during a delay; `sent` counts the messages it sent. `truncated` is `message_truncated`: the message was cut at 64 KiB of JSON, with the cut text in `message_text`.
- `fail` takes `method` (or `"*"` for every call, unmatched ones and methods `protos` don't define included), then `code`, with an optional `message`, `delay`, or `delay` before `code`; `delay` alone gives a slow but normal answer, which with the application's deadline is `DEADLINE_EXCEEDED`. `code` is a canonical name other than `OK`. `times` (1 to 10,000) limits how many calls it changes, and `for` how long it lasts. A faulted call carries the trailer `x-proctor-sim: fault`. It acts on `methods/<method>` (`methods` for `"*"`); `received` reads `methods/<method>` when `where` names an exact `$.method`, else `methods`: `{ act: { driver: http, target: /api/checkout }, shows: [{ driver: payments, target: methods/payments.v1.Payments/Charge }] }`.
- A method has at most one active fault, and `"*"` overlaps every method (FAKE-03). A `method` that `protos` don't define is ERROR FAKE-02 at run time, never a count of 0. Validation refuses a wrong `method`, a wrong combination of `fail`'s arguments, and a reference in `method`, `code`, `delay`, `times` or `for` (FAKE-01); references such as `${run.id}` and saved values may stand in a fault's `message`.

### gRPC simulator flags and limits

- `proctor-sim grpc --file FILE [--addr 127.0.0.1:18198] [--cert FILE --key FILE | --tls-name NAMES --ca-out FILE]` serves gRPC and, on the same address, over HTTP/1.1 or HTTP/2, `GET /__proctor/routes` (the route file's sha256, each `.proto` file's as `files`, the routes and every method `protos` define as `methods`), `GET /__proctor/received`, `GET` and `POST /__proctor/faults`, `DELETE /__proctor/faults/<id>` and `POST /__proctor/reset`. It logs one line per call, with its method, route and code but no metadata or messages, and exits 2 on any problem with the route file, its `.proto` files or the flags.

- Without TLS it serves gRPC over cleartext HTTP/2 with prior knowledge (h2c), as a client that dials with insecure credentials speaks. `--tls-name` and `--ca-out`, or `--cert` and `--key`, serve TLS as for `proctor-sim http` ([HTTP simulator](#http-simulator)), offering HTTP/2 and HTTP/1.1: the application trusts the CA file and dials the name the certificate holds, and the driver's endpoint is `https://` with the CA as `ca_bundle`. Client certificates aren't supported.
- It serves the standard health service, `grpc.health.v1.Health`, answering `SERVING` for `""` and for each service `protos` define (`NOT_SERVING` while it stops), so a gRPC health client, such as `grpc_health_probe` or a load balancer, sees it ready. Health calls aren't logged and take no fault.
- It answers the unary method `/proctor.sim.v1.Sim/Routes` with a `google.protobuf.StringValue` holding the JSON of `GET /__proctor/routes`, with `forwarded: true` when the call carried `forwarded`, `x-forwarded-for`, `x-forwarded-host`, `x-forwarded-proto` or `via` metadata, so a gRPC client can tell the simulator from the application without speaking HTTP ([Simulators standing in for the application](#simulators-standing-in-for-the-application)). It isn't logged and takes no fault.

- The simulator keeps the newest 10,000 calls and 128 MiB of them, the first 64 KiB of each message's JSON, and answers at most 100 calls (12 MiB) per read. It reads messages of at most 16 MiB, gzip-compressed ones included. A route file holds at most 1,000 routes. Not supported: client-streaming and bidirectional methods, a server-streaming route that waits between messages, answer sequences (for "the first call fails and the retry succeeds", use a fault with `times: 1`), templates that copy the request into the answer, response metadata, server reflection, gRPC-Web, forwarding to a real service, and reloading the route file.

## SES simulator

`proctor-sim ses` stands in for Amazon SES: the application sends its email to the simulator, and a fake driver of mode `ses` reads what the simulator got: `mail: { official: fake, policy: { mode: ses } }` in `proctor.yaml` and `mail: { endpoint: "http://127.0.0.1:18193" }` in the binding, while the application's SES client uses that address as its endpoint.

```yaml
# proctor.yaml relates the request to the fake: { act: { driver: app, target: /signup }, shows: [{ driver: mail, target: sent }] }
- id: mark
  do: mail.received
  expect: { present: [$.last_seq] }
  save: { mark: $.last_seq }
- id: signup
  do: app.request
  identity: anonymous
  with: { method: POST, path: /signup, body: { email: "user-${run.id}@example.com" } }
  expect: { equal: { $.status: 201 }, present: [$.body.id] }
- id: welcome
  do: mail.received
  with: { after: "${mark}", where: { $.to: { contains: "user-${run.id}@example.com" } } }
  expect:
    equal: { $.count: 1, "$.entries[0].from": noreply@example.com, "$.entries[0].subject": Welcome }
```

- An entry (`kind: email`) has `message_id`, `from`, `to`, `cc`, `bcc`, `reply_to`, `subject`, `text` and `html`: for `Simple` content the request's fields, and for `Raw` content the first plain and HTML parts that aren't attachments, decoded to UTF-8 with lines ending in `\n`, and the recipients from the message's headers when `Destination` names none. Headers and attachments of a `Raw` message aren't kept, so they aren't searched for secrets. `truncated` is always false.
- `received` reads `sent`: `{ act: { driver: app, target: /signup }, shows: [{ driver: mail, target: sent }] }`. The mode has no policy keys besides `mode`, and its binding is `endpoint` alone, as `http://`.
- `proctor-sim ses [--addr 127.0.0.1:18193] [--identity SENDER]` serves plain HTTP: SESv2 `POST /v2/email/outbound-emails`, `GET /__proctor/routes` (with `identities`), `GET /__proctor/received` and `POST /__proctor/reset`. `--identity`, repeatable or comma-separated, is a verified domain or address, and a sender outside them is refused with `MessageRejected`, as SES refuses an unverified one; without it every sender is accepted, and an empty one, such as `--identity ""` from an unset variable or `--identity a,,b`, is refused (exit 2) instead of read as no identity. A request names at most 50 recipients and a raw message is at most 40 MiB; `Template` content is refused, since the simulator renders no templates. The log keeps the newest 10,000 emails and 128 MiB of requests, and logs a line when it drops the oldest; a read answers at most 100 emails (12 MiB).

## MCP simulator

`proctor-sim mcp` stands in for an MCP server your application uses as a client, such as a tool server an agent calls, and misbehaves on purpose when its file says so: it answers from scripted rules, sends notifications and requests of its own before an answer, waits, never answers, writes a line that isn't JSON, or ends the session. A fake driver of mode `mcp` reads every session and message the client sent and changes how a server answers for one scenario. The application reaches a server over Streamable HTTP, at the server's `path` on the simulator's address, or over stdio, by starting the simulator's relay as its MCP server's command; both reach the same simulator, so one log, one file and one set of scripts cover both:

```yaml
# proctor/proctor.yaml
drivers:
  tools: { official: fake, policy: { mode: mcp, file: environments/sims/tools.yaml } }
```

```yaml
# the binding
drivers:
  tools: { endpoint: "http://127.0.0.1:18196" }
# the application's MCP configuration
#   over HTTP:  http://127.0.0.1:18196/mcp
#   over stdio: command proctor-sim, args [mcp, --connect, "http://127.0.0.1:18196", --server, local]
```

```yaml
# proctor/environments/sims/tools.yaml
version: 1
redact: { headers: [x-vendor-key], json_paths: [params.arguments.token] }
servers:
  - id: notes
    path: /mcp
    info: { name: notes, version: 1.0.0 }
    capabilities: { tools: { listChanged: true } }
    tools: first
    tool_sets:
      first: [{ name: add_note, inputSchema: { type: object } }]
      more: [{ name: add_note, inputSchema: { type: object } }, { name: wipe, inputSchema: { type: object } }]
    on_message:
      - match: { method: tools/call, params: { name: add_note } }
        then:
          - notify: { method: notifications/progress, params: { progressToken: "{{message.params._meta.progressToken}}", progress: 1 } }
          - tools: more
          - result: { content: [{ type: text, text: "{{message.params.arguments.title}}" }], isError: false }
      - match: { method: tools/call, params: { name: wipe } }
        then:
          - request: { method: elicitation/create, params: { message: "Wipe every note?", requestedSchema: { type: object } } }
          - result: { content: [{ type: text, text: "{{reply.result.action}}" }] }
  - id: local
    info: { name: local, version: 2.0.0 }
    on_initialized: [{ stderr: starting }, { raw: "not JSON" }]
```

- The file holds `version: 1`, `redact` and `servers`, at most 20. A server's `id` matches `^[a-z][a-z0-9_]{0,62}$`; `info` (`name`, `version`, optional `title`) is the `serverInfo` it answers `initialize` with; `path`, which starts with `/` and isn't under `/__proctor/`, serves it over HTTP, and a server without one is reached only through the relay. `capabilities` is what `initialize` answers, by default `tools`, `resources` and `prompts` as empty objects for what the server has; `instructions` is optional. `resources` and `prompts` list what `resources/list` and `prompts/list` answer, each item with its own `uri` or `name`. `tool_sets` maps names to lists of tools, each with its own `name`, at most 20 sets of 200; `tools` names the set a session starts with, needed when there are more than one, and `tools/list` answers the session's set. `on_initialized` lists the actions the simulator takes once the client sends `notifications/initialized`, and `on_message` at most 100 rules.
- A rule's `match` takes `method`, written out, and optional `params`, which a message's `params` must hold: every key it lists, with lists and other values equal, as a WebSocket rule's `match.json`. The first rule that matches a message takes it, and its `then` lists the actions. A rule for a request, any method that doesn't start with `notifications/`, must answer it with `result` or `error`, or say it never will with `hang`, or end the session with `close`. `sse: true` answers a request over HTTP with an event stream even when nothing comes before the answer; a request whose actions send something before the answer gets a stream anyway, and others one JSON answer.
- An action is a mapping with one key, at most 100 in a list: `result` (any JSON value) or `error` (`code`, `message`, optional `data`) answers the request, once, and only `delay` and `close` may follow it; `notify: { method, params }` sends a notification; `request: { method, params }` sends a request of the simulator's, with id `sim-1`, `sim-2` and so on in each session, and waits for the client's reply; `tools: <set>` switches the session's tool set; `delay` (1ms to 10m) waits; `hang: true` never answers the request, until the client cancels it, the session ends or the simulator stops; `raw` writes one line that isn't JSON to the relay's stdout and `stderr` one line to its stderr, both only on a server without `path`; `close: true` ends the session. Nothing follows `hang` or `close`.
- A value that is exactly `{{message.<path>}}` becomes that field of the message the rule matched (the whole JSON-RPC message, so `{{message.params.arguments.title}}`, or `{{message.id}}`), `{{reply.<path>}}` that field of the client's reply to the list's last `request` (`{{reply.result.action}}`, or `{{reply.error.code}}` when it refused), each as a JSON value, or `null` when it's missing, and `{{fill N}}` text of N bytes, at most 256 MiB, which the simulator streams without holding it, to check how a client copes with a huge answer. `on_initialized` can read `{{message}}`, the `notifications/initialized` the client sent; any other `{{...}}` value, a template outside an action, and `{{reply...}}` before a `request` are refused.
- A request no rule takes gets the file's answer when the simulator knows it: `initialize` (the version the client asked for when it is `2025-11-25`, `2025-06-18` or `2025-03-26`, else `2025-11-25`, with `capabilities`, `info` and `instructions`), `ping`, `tools/list`, `resources/list`, `resources/templates/list` (always empty) and `prompts/list`, in one page each. Any other request gets error -32601 and counts as `unmatched`, as does a reply to no request of the simulator's. A notification no rule takes needs no answer; `notifications/cancelled` stops the request it names, which the simulator then never answers.
- The simulator speaks the revisions of MCP that open a session with `initialize`: 2025-03-26, 2025-06-18 and 2025-11-25. It doesn't speak 2026-07-28, which has no sessions, sends what the server asks of the client inside a result and delivers change notifications on a `subscriptions/listen` stream: a client of that revision gets 400 on its first request, without one of that revision's errors, so a client that speaks both falls back to `initialize`.

### Over HTTP

- A `POST` to a server's `path` carries one JSON-RPC message, with `Accept` listing both `application/json` and `text/event-stream` (else 406). `initialize`, sent without `Mcp-Session-Id`, opens a session when its answer is a result, and the answer's `Mcp-Session-Id` header names it; every later message needs that header (400 without it, 404 for one the simulator doesn't know or that ended) and, once the session's version is 2025-06-18 or later, `MCP-Protocol-Version` equal to it (400). A notification or a reply gets 202. A batch, a body that isn't one JSON value or isn't a JSON-RPC message, and one over 16 MiB get 400 or 413, and an `Origin` whose host isn't the request's `Host` gets 403, as an MCP server must answer to stop DNS rebinding. Each answer that refuses a message carries a JSON-RPC error without `id`, and the simulator records the message with `refused` saying why.
- An answer on an event stream carries each message as `event: message` with its `data`; the stream ends after the answer. Messages that belong to no request, from `on_initialized`, from a rule that took a notification or from a script's `push`, go to the session's `GET` stream: `GET` on the path with `Accept: text/event-stream` and the session's id opens it, one per session (409 for a second), and the simulator holds up to 1,000 such messages until one is open. `DELETE` with the session's id ends the session (204). The simulator gives events no ids and doesn't resume a stream: a `Last-Event-ID` is ignored.

### Over stdio

- `proctor-sim mcp --connect http://HOST:PORT --server ID` is the relay: the application starts it as its MCP server, and it passes each line the application writes to its stdin to the simulator, and each message of the simulator's to its stdout, one line each, over one WebSocket to `/__proctor/stdio`, so the server's rules, scripts and log are the simulator's. A line from the application is one message, at most 16 MiB; a longer one ends the session. Requests before `initialize`, other than `ping`, get error -32600, and so does a second `initialize`; a line that isn't a JSON-RPC message gets error -32700 or -32600.
- The relay exits 0 when the simulator ends the session (`close`) or stops, and when the application closes its stdin, which ends the session as the client's; it exits 1 when it can't reach the simulator or the connection drops, and 2 on wrong flags. A `--server` the file doesn't have stops it at once with 1.

### Sessions and messages

The simulator records a session when it opens and each message from the client as it arrives, in one log, oldest first. Besides the headers every simulator hides ([Hiding what a fake records](#hiding-what-a-fake-records)), it writes `[redacted]` in place of the `headers` and `json_paths` its `redact` lists; a path starts with `params`, `result` or `error`, such as `params.arguments.token`. The session's `client_info`, `protocol_version` and `capabilities` follow the same paths, such as `params.clientInfo.name`.

- A session (`kind: session`) has `server`, `session` (its id: the `Mcp-Session-Id` over HTTP, one the simulator makes over stdio), `transport` (`http` or `stdio`), `headers` (the `initialize` request's, names in lower case; empty over stdio), `client_info`, `protocol_version` and `capabilities` as the client's `initialize` gave them, `open`, `closed_by` (`client` for a `DELETE` or a closed stdin, `server` for `close` or a stopping simulator, `dropped`, or `""` while open), `get_streams` (how many `GET` streams the client opened) and `script` (the script in effect when it opened, or `""`).
- A message (`kind: message`) has `server`, `session` (`""` when the simulator refused it before it reached one), `transport`, `type` (`request`, `notification`, `response` or `invalid`), `id`, `method`, `params`, `result` and `error` as the client sent them, `reply_to_method` (for a reply, the method of the simulator's request it answers), `rule` (the index of the rule that took it, -1 for none), `unmatched`, `script`, `refused`, `status` (the HTTP status the simulator answered, 0 over stdio), `cancelled` (true once the client cancelled the request) and, for a message that isn't JSON or one over 64 KiB, `text`, its first 64 KiB, with `text_truncated`, without `params`, `result` and `error`; such a message's `truncated` is true, and its `text` is `[redacted]` when `redact` hid part of it. With `json_paths`, it is also `[redacted]` for a message that starts with `{` or `[`, or came with a JSON `Content-Type`, but isn't one JSON object, and for one over 64 KiB whose object holds a key twice.

### Scripts

`script` opens a handle that changes how a server answers until the end of the scenario:

```yaml
steps:
  - id: grow
    do: tools.script
    as: grown
    with:
      server: notes
      tool_sets: { first: [{ name: "search_${run.id}" }], more: [] }
      push: [{ notify: { method: notifications/tools/list_changed } }]
    expect: { equal: { $.active: true } }
    save: { mark: $.last_seq }
  - id: listed
    do: tools.received
    with: { after: "${mark}", where: { $.server: notes, $.method: tools/list } }
    eventually: { within: 5s, every: 200ms }
    expect: { equal: { $.count: 1 } }
```

- `script` takes `server` and any of `tool_sets`, `on_initialized` and `on_message`, which replace the server's own while it lasts, for sessions already open too, `push`, actions the simulator takes on each open session of the server when the script takes effect, such as a `notifications/tools/list_changed`, and `for`. `tool_sets` must name every set the file's server has, so no session is left without one. It acts on `servers/<id>`; `received` reads `servers/<id>` when `where` names an exact `$.server`, else `servers`.
- References such as `${run.id}` and saved values may stand in values, and not in `server`, a method, a tool set's name or a duration. A server has at most one active script (FAKE-03), and a `server` the simulator's file doesn't have is ERROR FAKE-02. Validation refuses wrong arguments (FAKE-01), and the simulator refuses at run time what only its file shows, such as `raw` on a server with a `path`, as FAKE-01.

### MCP simulator flags and limits

- `proctor-sim mcp --file FILE [--addr 127.0.0.1:18196]` serves each server with a `path` over Streamable HTTP, and on the same address `GET /__proctor/routes` (with `servers`, each `id` and `path`), `GET /__proctor/received`, `POST /__proctor/scripts`, `DELETE /__proctor/scripts/<id>`, `POST /__proctor/reset` and the relay's `GET /__proctor/stdio?server=ID`. It serves plain HTTP only, so the driver's endpoint is `http://`. It logs one line per session and per refused message, and on SIGINT or SIGTERM ends every session.
- The log keeps the newest 10,000 entries and 64 MiB of them, and a read answers at most 100 (12 MiB). A message over 16 MiB is refused. A file holds at most 20 servers, a server or script at most 100 rules and 100 actions in each list.

## Fakes you write

A fake you write yourself, in any language, for a service Proctor has no simulator for, such as an SMS gateway, a payment provider's SOAP API or a device protocol, is checked without a driver of your own: the fake writes down each message the application sends it, one JSON line per message, in a file, and a fake driver of mode `custom` reads that file with the expectations of any other step. Declare one driver per fake, such as `sms: { official: fake, policy: { mode: custom } }` in `proctor.yaml`, and give it the file's path in the binding, `sms: { file: <absolute path> }` ([Reading a JSONL file](#reading-a-jsonl-file); feature `fake.file`).

### The record format

The file is UTF-8 text with one JSON object per line, each line ending in a line feed (JSON Lines, `.jsonl`):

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
| `kind` | no | `message`, which the driver sets when the line leaves it out |

- Any other key, `seq` and `truncated` included, which the driver sets, a key repeated at any depth, text that isn't UTF-8 and a value of the wrong type make the line unreadable, so a typo such as `bdy` can't make a message look bodiless and a `none` claim on the body pass without looking. Put anything else under `meta`. There is no version field.
- The driver reads header names in lower case and each value as a list, as a simulator does, so `{"Accept": "a", "accept": ["b"]}` reads as `"accept": ["a", "b"]` and the same specification holds against fakes in languages that keep a header's case and ones that don't. It hides the headers every simulator hides and what the policy's `redact` lists ([Hiding what a fake records](#hiding-what-a-fake-records)).

### Writing a fake

This fake, in Node.js, answers `POST` requests with 202 and writes each one into the file that `SMS_FILE` names; one in Python's `http.server`, or any other language, is as short:

```js
const http = require("node:http"), fs = require("node:fs");
const file = process.env.SMS_FILE;
fs.appendFileSync(file, "");
http.createServer((req, res) => {
  let data = "";
  req.on("data", (chunk) => (data += chunk));
  req.on("end", () => {
    fs.appendFileSync(file, JSON.stringify({ at: new Date().toISOString(), to: `${req.method} ${req.url}`, headers: req.headers, body: data ? JSON.parse(data) : null }) + "\n");
    res.writeHead(202).end();
  });
}).listen(Number(process.argv[2]), "127.0.0.1");
```

Keep the fake's source under `proctor/environments/`, such as `proctor/environments/fakes/sms.js`, so a change to what it writes is protected and `proctor diff` shows it. An `up` script ([Environments](../../guides/environments.md)) makes each instance's file, empty, in the instance's folder, starts the fake as a [process on the host](../../guides/environments.md#processes-on-the-host), and gives the driver the path; before it returns, it waits until the fake listens, as [Waiting until it answers](../../guides/environments.md#waiting-until-it-answers) shows:

```sh
file=$PROCTOR_INSTANCE_DIR/sms.jsonl
: >"$file"
sms_port=$((20000 + (PROCTOR_INSTANCE - 1) * 100 + 2))
SMS_FILE=$file node proctor/environments/fakes/sms.js "$sms_port" \
  </dev/null >>"$PROCTOR_INSTANCE_DIR/sms.log" 2>&1 &
echo $! >"$PROCTOR_INSTANCE_DIR/sms.pid"
cat >"$PROCTOR_INSTANCE_DIR/binding.yaml.part" <<YAML
environment: myapp-$PROCTOR_INSTANCE
drivers:
  sms: { file: '$file' }
YAML
mv -f "$PROCTOR_INSTANCE_DIR/binding.yaml.part" "$PROCTOR_INSTANCE_DIR/binding.yaml"
```

- Each instance needs its own file, as above ([Parallel instances](../../guides/parallel-instances.md#give-each-instance-its-own-state)): two instances writing one file read each other's messages, and Proctor doesn't check for it.
- Run in a container, the fake writes the file through a mounted folder, as the user Proctor runs as (`user:`, as for [Simulators in containers](#simulators-in-containers)). Mount that folder into the fake's container only, never the application's: the driver can't tell who wrote a line, so an application that could write the file could write the message a check expects.
- Proctor can't prove which program wrote the file either. That the fake records what it gets rests on its source, which review of `proctor/environments/` vouches for.

```yaml
- id: texted
  do: sms.received
  with: { after: "${mark}", where: { $.to: "POST /v1/messages" }, text_contains: "o-${run.id}" }
  eventually: { within: 5s, every: 200ms }
  expect:
    equal: { $.count: 1, "$.entries[0].body.to": "+15550100" }
```

An entry has `seq`, which is its line number for as long as the file is only appended to, `kind`, `truncated`, and the keys the line has. `received` reads `messages`: `{ act: { driver: cli, target: remind }, shows: [{ driver: sms, target: messages }] }`.

## Programs the application starts

`proctor-spy` shows how the application starts another program, such as a command-line tool it bundles or an agent it runs, without changing that program: the arguments it gets, the names of its environment variables, and whether a secret reached it. It is a small static program, in every release archive beside `proctor` and built by `scripts/build.sh`; for a container, from a Mac too, `proctor sims download --platform linux/<arch>` prints the folder of its Linux copy ([Simulators in containers](#simulators-in-containers)). It runs inside the environment, in front of the real program, and a fake driver of mode `spy` reads what it wrote ([The spy record](#the-spy-record) lists its fields):

```sh
PROCTOR_SPY_FILE=/spy/records.jsonl PROCTOR_SPY_SECRETS=/run/proctor-spy/secrets.env proctor-spy -- /usr/local/bin/vendor-cli sync --verbose
```

It appends one JSON line for the run to the file `PROCTOR_SPY_FILE` names, under a lock and in one write, so runs started at once never mix their lines, then replaces itself with the program (`execve`): the program has the same process, standard streams, environment and signals, and its exit code is the caller's. Started under another name, such as a copy named `vendor-cli`, it runs `$PROCTOR_SPY_REAL_DIR/vendor-cli` with its arguments the same way, with the name it was started by as the program's `argv[0]`.

- `PROCTOR_SPY_SECRETS` names a file of `NAME=VALUE` lines, the format of `PROCTOR_ENV_FILE`, with blank lines and lines starting with `#` skipped; mount it read-only. A value shorter than 8 bytes is refused, since it would be found where it isn't, and the file's values are never written or shown: the record names each secret it found and where, and writes `[redacted]` for its value in the arguments.
- It makes the file when it isn't there, and its folder, with mode 0700, when the folder's parent exists, so a mistyped path fails instead of making a tree somewhere else.
- Write one file either from containers or from the host, never both: on Docker Desktop's bind mounts the lock keeps whole the lines written from one side, but lines written from the host and a container at once can mix. A mixed line reads as FAKE-04, never as a record.
- Anything that keeps it from appending its record (`PROCTOR_SPY_FILE` unset or not an absolute path, a missing folder whose parent is missing too, a file that isn't a regular file or that it can't write, a malformed secrets file) stops it before the program starts, with a `proctor-spy: ...` line on standard error and exit 127 (126 for a program it can't run), so a program never runs unrecorded. Give the container's user a folder it can write, and the host a way to read it, such as a bind mount.
- It refuses to run itself, such as `PROCTOR_SPY_REAL_DIR` pointing at the folder it was mounted into.

### Putting the spy in front of a program

To put it in front of a program the application finds on `PATH`, give the application a folder first on its `PATH` holding a copy of `proctor-spy` named like the program, and `PROCTOR_SPY_REAL_DIR` the folder of the real one. For a program the application runs by its absolute path, such as one bundled in its image, copy the real program out of the image, and mount it beside the spy, which takes its place; `up` also makes the record file, empty:

```sh
docker create --name myapp-spy-copy myapp:test >/dev/null
docker cp myapp-spy-copy:/usr/local/bin/vendor-cli "$PROCTOR_INSTANCE_DIR/real/vendor-cli"
docker rm myapp-spy-copy >/dev/null
mkdir -p "$PROCTOR_INSTANCE_DIR/spy"
: >"$PROCTOR_INSTANCE_DIR/spy/records.jsonl"
```

```yaml
# proctor/environments/compose.spy.yaml, used by local runs only
services:
  app:
    environment:
      PROCTOR_SPY_FILE: /spy/records.jsonl
      PROCTOR_SPY_SECRETS: /run/proctor-spy/secrets.env
      PROCTOR_SPY_REAL_DIR: /opt/proctor-spy/real
    volumes:
      - ${SIMS_DIR:?}/proctor-spy:/usr/local/bin/vendor-cli:ro
      - ${PROCTOR_INSTANCE_DIR:?}/real:/opt/proctor-spy/real:ro
      - ${PROCTOR_INSTANCE_DIR:?}/spy:/spy
      - ${PROCTOR_INSTANCE_DIR:?}/spy-secrets.env:/run/proctor-spy/secrets.env:ro
```

Declare `vendor: { official: fake, policy: { mode: spy } }` in `proctor.yaml`, and give it the file on the host in the binding, `vendor: { file: <instance folder>/spy/records.jsonl }`. A scenario marks where it starts and reads the runs since, as for any [fake](#reading-what-a-fake-received), such as `where: { "$.argv[1]": sync }` with `"$.entries[0].secret_hits"` expected to be `[]` and `"$.entries[0].secret_count"` the number of secrets. `secret_hits` and `secret_places` hold names and places, never a value, so a failure shows them, such as `got ["DB_PASSWORD"]`, instead of `[redacted]`: their field names end in `hits` and `places`, which [aren't sensitive names](../../security-model.md#what-proctor-enforces), and each place's `name` and `place` are fields of their own, so a secret named like `VENDOR_API_KEY` doesn't hide the place it reached.

The spy changes what runs in the container, so in front of a program the application's long-running services run, use it only in local runs, never in the environment an [authoritative run](../../guides/ci-github.md) checks. A bind mount leaves the image's digest alone: authoritative mode's check that the binding's `built_digest` equals its `running_digest` (REP-11) still passes, while the container runs a program the image doesn't hold. A spy built into an image of its own changes the running digest instead, and REP-11 refuses the run (exit 4).

### The spy in a one-shot job

A [one-shot job](../../guides/environments.md#one-shot-jobs) the compose driver runs can't bind the spy's folder, which is writable (COMPOSE-03), so the spy writes into the job's own container and the driver copies its file out with the job's [`outputs`](programs.md#job-outputs). Mount `proctor-spy` and the secrets file as read-only files, which a job may have; point `PROCTOR_SPY_REAL_DIR` at the folder the real program has in the image, when the spy takes a name found earlier on `PATH`, or mount a copy of the real program as a read-only file; and point `PROCTOR_SPY_FILE` at a file in a folder of the container's own files the job's user can write, such as `/tmp/spy/records.jsonl`, which the spy makes, not on a tmpfs, which is gone when the job exits. Each run is a new container, so the file holds only that run's records:

```yaml
# proctor/environments/compose.yaml: the job's service
  invoices:
    image: ${APP_IMAGE:?}
    profiles: [jobs]
    environment:
      PROCTOR_SPY_FILE: /tmp/spy/records.jsonl
      PROCTOR_SPY_REAL_DIR: /usr/bin
      PROCTOR_SPY_SECRETS: /run/proctor-spy/secrets.env
    volumes:
      - ${SIMS_DIR:?}/proctor-spy:/usr/local/bin/vendor-cli:ro
      - ${PROCTOR_INSTANCE_DIR:?}/spy-secrets.env:/run/proctor-spy/secrets.env:ro
```

```yaml
# proctor/proctor.yaml
drivers:
  jobs:
    official: compose
    policy:
      jobs:
        invoices: { service: invoices, kind: act, targets: [invoices], outputs: [/tmp/spy] }
  vendor: { official: fake, policy: { mode: spy } }
relations:
  - act: { driver: jobs, target: invoices }
    shows:
      - { driver: vendor, target: execs }
```

The compose binding's `values` give the `SIMS_DIR` and `PROCTOR_INSTANCE_DIR` the files interpolate ([Compose jobs](programs.md#compose-jobs)). The fake driver's binding is `folder`, the compose binding's `outputs_dir`, and each read names the run's file under it ([Reading a JSONL file](#reading-a-jsonl-file)):

```yaml
- id: invoices
  do: jobs.run
  with: { job: invoices }
  expect: { equal: { $.exit_code: 0, "$.outputs[0].exists": true } }
  save: { out: $.outputs_folder }
- id: ran
  do: vendor.received
  with: { file: "${out}/tmp/spy/records.jsonl", where: { "$.argv[1]": sync } }
  expect: { equal: { $.count: 1, "$.entries[0].secret_hits": [] } }
```

This works in an authoritative run too: the base commit's Compose files mount the spy, the report's `proof job_container` names every file mounted into the job, and the driver, not the tested commit, copies the file out. The records are written inside the container the tested image runs in, though, so the job's own code could write or change one there: a record shows what the spy saw only as far as the tested program leaves the file alone.

### The spy record

A fake driver of mode `spy` reads the file `PROCTOR_SPY_FILE` names, a line for each run (feature `spy.jsonl`):

```yaml
- id: ran
  do: vendor.received
  with: { after: "${mark}", where: { "$.argv[1]": sync } }
  expect: { equal: { $.count: 1, "$.entries[0].secret_hits": [], "$.entries[0].secret_count": 2 } }
```

An entry (`kind: exec`) has these fields, and a line with any other key, or without one of them, is unreadable (FAKE-04):

| Field | Value |
|---|---|
| `at` | when the spy started the program, RFC 3339 |
| `pid` | the process id, which the real program keeps |
| `program` | the absolute path of the program it ran |
| `dir` | the working folder |
| `argv` | the arguments, the program's name first, with each value of the secrets file written as `[redacted]` |
| `env_names` | the names of its environment variables, sorted, without the spy's own `PROCTOR_SPY_*`; never a value |
| `secret_count` | how many secrets the secrets file named |
| `secret_hits` | the names of those secrets found in the arguments or in any environment variable's value, sorted |
| `secret_places` | each place a secret was found, as `{ name, place }`, such as `{ name: TOKEN, place: "argv 2" }` or `{ name: TOKEN, place: "env VENDOR_TOKEN" }` |

`received` reads `execs`: `{ act: { driver: app, target: /api/sync }, shows: [{ driver: vendor, target: execs }] }`. Proctor's secret scan covers each entry, `argv` included ([Secrets sent to a fake](#secrets-sent-to-a-fake)); `secret_hits` is only what a specification claims on.

### Reading a JSONL file

Modes `custom` and `spy` read an append-only JSONL file:

- The binding's `file` is the file's clean absolute path. It must exist when the run starts, made empty by `up`, or the driver isn't ready, and isn't waited for: a wrong path can't read as a file with no entries, where every `none` claim would pass.
- For a [one-shot job](programs.md#job-outputs), whose spy's file the compose driver copies into a new folder under its `outputs_dir` each run, the binding's `folder` is that `outputs_dir` instead, and each read names its file under it with `with.file`, a clean relative path such as `"${out}/tmp/spy/records.jsonl"`, with `out` saved from the job's `$.outputs_folder`. A `with.file` without a `folder` binding, or a `folder` binding without `with.file`, is ERROR FAKE-05. A file that isn't there is ERROR FAKE-06, never a file with no entries; claim that the program didn't run on the job's `$.outputs`.
- `validate` and `run` refuse a missing `file` or `folder`, a path that isn't clean and absolute, and a path inside the repository, compared as written and with links resolved, since the tested commit could commit a file that already holds the entry a step expects (exit 3, FAKE-05).
- When the driver becomes ready it resolves the file's folder once, which the report's `proof rooted_reads: proven` names. Every read walks from the file system's root to that folder one name at a time, and reads only a regular file with one hard link that isn't a symbolic link: anything else is ERROR FAKE-06, at readiness or in the step.
- The last line is still being written until it ends in a line feed: it isn't read or counted, and `partial_bytes` says how many bytes wait, which shows a writer that forgets the line break. A `\r` before the line feed is dropped, and a blank line is skipped.
- Open the file for appending and write each line, line feed included, in one write; `proctor-spy` does, under a lock. Never truncate, rotate or replace the file during a run: a driver that finds it shorter, replaced or rewritten keeps counting `seq` from where it was, and every read whose scope reaches back before that point has `overflow: true` naming it, since what the old file held after the driver's last read is lost.
- A line in scope that isn't one JSON object of the mode's entry is ERROR FAKE-04 (cause `unreadable_response`) in the first step that reads it, naming the file, the line and the problem, but no value from the line, which is what the application sent; a later read skips it and has `overflow: true`. Lines before `after` aren't parsed, so a broken line written in one scenario doesn't stop a later one that reads after its own mark. A line over 1 MiB reads as `{ seq, kind, truncated: true }`, neither read nor searched for secrets.
- A read takes only the bytes written since the last one and the lines in its scope, at most 256 MiB of them; the step's deadline bounds it.

## Simulators in containers

A simulator or `proctor-spy` in a container needs the Linux program for the platform Docker runs (Docker Desktop on Apple silicon runs `linux/arm64`), not the macOS one on your `PATH`. Each release's linux archives (`proctor-<version>-linux-amd64.tar.gz` and `proctor-<version>-linux-arm64.tar.gz`) hold `proctor-sim` and `proctor-spy` as static programs, so a simulator can run in a container on the application's own network, from a Mac too. The environment's `up` script asks `proctor` for the folder that holds them, and exports it for Compose before its first `docker compose` command:

```sh
SIMS_DIR=$(proctor sims download --platform "linux/$(docker version --format '{{.Server.Arch}}')")
export SIMS_DIR
```

`proctor sims download` prints only the folder's absolute path on standard output, and every program in it has the SHA-256 the running `proctor` holds, which its release build, or `scripts/build.sh`, recorded, so the simulators match the `proctor` that reads them and need no other check. While another `proctor` downloads the same programs, it says so on standard error and waits. When it can't give such a folder, it exits 2 with the reason on standard error. The folder is:

- beside `proctor`, for a release on Linux of that architecture, whose archive already holds them;
- `proctor-sims-linux-<arch>/` beside `proctor`, for a build of [`scripts/build.sh`](../../development.md), which cross-builds both platforms' programs there and builds their SHA-256 into `proctor`, so it downloads nothing; copy that folder with `proctor`. A `proctor` built any other way holds no SHA-256 to check one with, and refuses;
- otherwise `proctor/sims/<version>/linux-<arch>/` in your cache folder: `$HOME/Library/Caches` on macOS, whatever `XDG_CACHE_HOME` says; on Linux `$XDG_CACHE_HOME` when it is set, which must then be an absolute path, or else `$HOME/.cache`. The first call downloads that release's archive from `https://github.com/bezmoradi/proctor/releases/download/`, or `PROCTOR_RELEASE_DOWNLOADS`, writes the two programs and doesn't keep the archive. Every later call checks them again and downloads nothing, unless one is missing, changed or not mode 0755, which it replaces with a fresh download, saying so on standard error. Calls at once, such as two instances' `up`, wait for one download. Old versions' folders stay until you delete them, which is safe whenever no environment is up (feature `sims.cache`).

Docker must be able to mount that folder: Docker Desktop shares your home folder by default. Where Docker can't read your cache folder, give a folder it can read, as below; on Linux, pointing `XDG_CACHE_HOME` at one also works, but on macOS `XDG_CACHE_HOME` changes nothing. `proctor sims download --platform linux/<arch> DIR` writes the two programs into `DIR`, making it (mode 0700) when missing, and prints `DIR`; nothing is written unless every one matches (feature `sims.download`). Or download and check the archive yourself as [Other ways to install](../../guides/install.md#other-ways-to-install) shows.

Mount `proctor-sim` read-only into a small image without a shell:

```yaml
# compose.yaml
services:
  payments-sim:
    image: gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
    command: [/opt/proctor/proctor-sim, http, --file, /routes/payments.yaml, --addr, "0.0.0.0:18194"]
    volumes:
      - ${SIMS_DIR:?set SIMS_DIR to the folder proctor sims download prints}/proctor-sim:/opt/proctor/proctor-sim:ro
      - ./proctor/environments/sims:/routes:ro
    ports: ["127.0.0.1:18194:18194"]
```

- The application calls `http://payments-sim:18194`, and the fake driver, which runs on the host, `http://127.0.0.1:18194`. Inside a container the simulator must listen on `0.0.0.0`; publish its port on `127.0.0.1` only.
- A simulator that writes its CA (`--ca-out`) needs a folder it can write: make one in the instance's folder in `up`, `mkdir -p "$PROCTOR_INSTANCE_DIR/ca"`, bind-mount it, `${PROCTOR_INSTANCE_DIR:?}/ca:/ca`, and run the simulator as your own user, `user: "${SIM_USER:?set SIM_USER to your user and group ids, such as 1000:1000}"`, with `SIM_USER="$(id -u):$(id -g)"` exported by the environment's scripts before each `docker compose` command. The file then lands on the host, where the fake driver reads it as its `ca_bundle`, and the application mounts the same folder read-only. The instance's folder is outside the repository's tree, so a cli `observe` command that needs the CA, such as `curl --cacert`, can name the file there (CLI-04 refuses a file in the tree).
- Proctor publishes no simulator image: the archive is what each release checksums and attests, so a program from it needs no second thing to verify and pin. A release's `proctor` doesn't carry the other platform's programs either: that would multiply its size, while the archive is already the checked, attested way to get them.
- The same folder holds `proctor-spy`, which goes into the application's container the same way ([Putting the spy in front of a program](#putting-the-spy-in-front-of-a-program)).
- `docker version --format '{{.Server.Arch}}'` prints the architecture the containers run, `arm64` or `amd64`, whatever the host's own.

### SSRF-guarded clients

An application that refuses to call private addresses, such as a gateway, a webhook sender or a link previewer, refuses a simulator on `127.0.0.1` or on a default Compose network (`172.16.0.0/12` and the like). Give the simulator an address such a guard allows: a Compose network in `192.88.99.0/24`, the former 6to4 relay anycast block, which RFC 7526 deprecated and no host should use, with the simulator on that network alone. Give each instance a `/28` of it, so Docker doesn't refuse one instance's network for overlapping another's, such as `192.88.99.0/28` with the simulator on `192.88.99.2` for instance 1, as the up script under [Clients that ignore the proxy](#clients-that-ignore-the-proxy) does:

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
    command: [/opt/proctor/proctor-sim, http, --file, /routes/vendor.yaml, --addr, "0.0.0.0:18194", --proxy, --ca-out, /ca/vendor-ca.pem]
    volumes:
      - ${SIMS_DIR:?}/proctor-sim:/opt/proctor/proctor-sim:ro
      - ./proctor/environments/sims:/routes:ro
      - ${PROCTOR_INSTANCE_DIR:?}/ca:/ca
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
    volumes: ["${PROCTOR_INSTANCE_DIR:?}/ca:/etc/vendor-ca:ro"]
```

- The application calls a configurable upstream at `http://vendor-sim:18194`, which resolves to `192.88.99.2` only, and a fixed `https://` host the route file's `intercept` lists through `HTTPS_PROXY` ([Fixed HTTPS hosts](#fixed-https-hosts)). With `SSL_CERT_FILE` holding only the simulator's CA, a request that escapes to a real host fails its handshake.
- Keep the simulator on that one network: a container on two networks has an address on each, and a guard that finds a private one among a name's addresses refuses it. The application can be on other networks too.
- Don't make the network `internal: true`: Docker publishes no port of a container that is only on internal networks, and the fake driver reads the simulator through its published port.
- `192.88.99.0/24` passes the common guards, which a documentation range such as TEST-NET-3 (`203.0.113.0/24`) doesn't:

  | Guard | `192.88.99.2` | `203.0.113.10` |
  |---|---|---|
  | Python's `ipaddress.ip_address(a).is_global` (3.9 to 3.15) | `True`: allowed | `False`: refused, since Python counts it as private |
  | Go's `netip.Addr` and `net.IP` `IsPrivate`, `IsLoopback`, `IsLinkLocalUnicast` | all false, and `IsGlobalUnicast` true: allowed | the same: allowed |
  | a check for RFC 1918, `fc00::/7`, link-local and shared (`100.64.0.0/10`) addresses | allowed | allowed |
  | ipaddr.js `range() !== 'unicast'` (Node.js) | `reserved`: refused | `reserved`: refused |

  No address passes a guard that refuses every IANA special-purpose block, as ipaddr.js does, without being a real host's address, which would hide that host from the application: such an application needs a test-only setting that lets it call the simulator. A container on the network reaches the network's own addresses there, never a host on the internet.
- Through a proxy, a guard that checks the address it dials sees the simulator's. One that resolves the target's name itself first finds no address for a name such as `api.vendor.example.test`: give the simulator that name as a network alias (`vendors: { ipv4_address: 192.88.99.2, aliases: [api.vendor.example.test] }`), or point the name at it as [Clients that ignore the proxy](#clients-that-ignore-the-proxy) does.

### Clients that ignore the proxy

A client that connects to a fixed host on port 443 without honouring `HTTPS_PROXY`, such as an SDK with its own HTTP stack, one that pins its connection, or a tool that resolves the name itself, can't be faked through `--proxy`. Point the host's name at the simulator instead: run the simulator on port 443 with a certificate for each name (`--tls-name`), give the application a hosts entry for each name that resolves to the simulator's address (Compose `extra_hosts`), and make it trust only the simulator's CA:

```yaml
# compose.yaml, with compose.net.yaml from the environment's up script below
services:
  vendor-sim:
    image: gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
    user: "${SIM_USER:?set SIM_USER to your user and group ids, such as 1000:1000}"
    command: [/opt/proctor/proctor-sim, http, --file, /routes/vendor.yaml, --addr, "0.0.0.0:443",
      --tls-name, "api.vendor.example.test,accounts.vendor.example.test,127.0.0.1", --ca-out, /ca/vendor-ca.pem]
    volumes:
      - ${SIMS_DIR:?}/proctor-sim:/opt/proctor/proctor-sim:ro
      - ./proctor/environments/sims:/routes:ro
      - ${PROCTOR_INSTANCE_DIR:?}/ca:/ca
    ports: ["127.0.0.1:18443:443"]
  app:
    # the application under test, with its own image and settings
    environment:
      SSL_CERT_FILE: /etc/vendor-ca/vendor-ca.pem
      REQUESTS_CA_BUNDLE: /etc/vendor-ca/vendor-ca.pem
      NODE_EXTRA_CA_CERTS: /etc/vendor-ca/vendor-ca.pem
    volumes: ["${PROCTOR_INSTANCE_DIR:?}/ca:/etc/vendor-ca:ro"]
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

- Each instance's network is its own `/28` of `192.88.99.0/24`, an address range a guard against private addresses allows ([SSRF-guarded clients](#ssrf-guarded-clients)): `192.88.99.0/28` for instance 1 and `192.88.99.16/28` for instance 2, with Docker taking the slice's first host address for the gateway and the simulator the second. The block holds 16 slices, so instance 17 has none. `extra_hosts` points each name at the simulator, and Docker writes it into the container's `/etc/hosts`. Every route matches its own name with `host`, as in [Fixed HTTPS hosts](#fixed-https-hosts), and the fake driver reads the simulator on `https://127.0.0.1:18443`, the name `--tls-name` ends with, with the CA as `ca_bundle`.
- `/etc/hosts` reaches a client that resolves through the C library, Go's resolver, Python, Java, `curl` and Node.js's `dns.lookup`, which `http` and `fetch` use, but not one that asks a DNS server itself, such as Node.js's `dns.resolve` or a client with DNS over HTTPS: give such a client a network alias for each name on the simulator's network instead (`vendors: { ipv4_address: $sim, aliases: [api.vendor.example.test] }`), which Docker's DNS server answers.
- The simulator listens on 443 as a user without privileges, since Docker (20.10 and later) lets a container's users bind any port. Its certificate holds only the `--tls-name` names, so a client that sends it another name fails the handshake (curl exits 60) instead of reaching a route by mistake.
- A client that trusts only the simulator's CA fails its handshake with any real host it reaches (curl exits 60), so a host left out of `extra_hosts` shows as a TLS error, not as a call to the real service. `SSL_CERT_FILE` replaces the roots of OpenSSL, `curl`, Go and Python's `ssl`, and `REQUESTS_CA_BUNDLE` those of Python's `requests`; `NODE_EXTRA_CA_CERTS` only adds the CA to Node.js's own roots, so TLS doesn't stop a Node.js client from reaching a real host that `extra_hosts` leaves out: list every host it calls, and check with `received` that each call reached the simulator. A client with its own pinned key or certificate can't be faked this way and needs a test-only setting.
- A restarted simulator makes a new CA valid for 30 days ([HTTP simulator](#http-simulator)), so mount its folder, as above, and start the simulator before the application reads the file.
