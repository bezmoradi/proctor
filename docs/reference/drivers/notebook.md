# Home-made fakes

A fake you write yourself, in any language, for a service Proctor has no simulator for, such as an SMS gateway, a payment provider's SOAP API or a device protocol, is checked without a driver of your own: the fake writes down each message the application sends it, one JSON line per message, in a file, its notebook, and the `notebook` driver reads that file with the expectations of any other step. Declare one driver per fake, such as `sms: { official: notebook }` in `proctor.yaml`, and give it the notebook's path in the binding, `sms: { file: <absolute path> }`.

## The notebook format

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

## Writing a fake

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

Keep the fake's source under `proctor/environments/`, such as `proctor/environments/fakes/sms.js`, so a change to what it writes is protected and `proctor diff` shows it. An `up` script ([Environments](../../guides/environments.md)) makes each instance's notebook, empty, in the instance's folder, starts the fake as a [process on the host](../../guides/environments.md#processes-on-the-host), and gives the driver the path; before it returns, it waits until the fake listens, as [Waiting until it answers](../../guides/environments.md#waiting-until-it-answers) shows:

```sh
notebook=$PROCTOR_INSTANCE_DIR/sms.jsonl
: >"$notebook"
sms_port=$((20000 + (PROCTOR_INSTANCE - 1) * 100 + 2))
SMS_NOTEBOOK=$notebook node proctor/environments/fakes/sms.js "$sms_port" \
  </dev/null >>"$PROCTOR_INSTANCE_DIR/sms.log" 2>&1 &
echo $! >"$PROCTOR_INSTANCE_DIR/sms.pid"
cat >"$PROCTOR_INSTANCE_DIR/binding.yaml.part" <<YAML
environment: myapp-$PROCTOR_INSTANCE
drivers:
  sms: { file: '$notebook' }
YAML
mv -f "$PROCTOR_INSTANCE_DIR/binding.yaml.part" "$PROCTOR_INSTANCE_DIR/binding.yaml"
```

- Each instance needs its own notebook, as above ([Parallel instances](../../guides/parallel-instances.md#give-each-instance-its-own-state)): two instances writing one file read each other's messages, and Proctor doesn't check for it.
- Run in a container, the fake writes the notebook through a mounted folder, as the user Proctor runs as (`user:`, as for [Simulators in containers](fakes.md#simulators-in-containers)). Mount that folder into the fake's container only, never the application's: the driver can't tell who wrote a line, so an application that could write the notebook could write the message a check expects.
- Proctor can't prove which program wrote the notebook either. That the fake records what it gets rests on its source, which review of `proctor/environments/` vouches for.

## Reading a notebook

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

- `notebook.received` takes `to` (exact text), `to_matches` (an RE2 pattern the whole `to` must match, written out; not with `to`), `from` (exact text), `text_contains` (keeps a message when a text, number or key under its `from`, `to`, `headers`, `body` or `meta` holds the text, after redaction) and `after` (a number, or a saved `"${mark}"`), all optional. Validation refuses a wrong combination (NOTEBOOK-01), the read in setup (FIX-03), and `${fill(...)}` and `${secret...}`; TIME-14 applies (see [Streams](apis.md#streams)).
- Its fact has `count`, `messages` (oldest first), `last_seq` (the last complete line's `seq`, whatever the filters keep; 0 for an empty notebook), `partial_bytes`, `overflow` and `overflow_reason`. A message has `seq`, which is its line number for as long as the notebook is only appended to, and the keys the line has, with `headers` read as above.
- `overflow` is true when more than 100 messages or 12 MiB of them are in scope, when a line in scope is over 1 MiB (listed as `{seq, too_large: true, bytes}`, neither read nor searched for secrets), when the scope reaches back before a truncation or replacement, or when it holds a line an earlier step was ERROR NOTEBOOK-04 for. Then every claim on `$.messages` or `$.count` but `any` and `present` fails, naming the reason.
- A line in scope that breaks the format is ERROR NOTEBOOK-04 (cause `unreadable_response`) in the first step that reads it, naming the notebook, the line and the problem, but no value from the line, which is what the application sent. Lines before `after` aren't parsed, so a broken line written in one scenario doesn't stop a later one that reads after its own mark.
- The read reports `messages` as its target, so it counts as the state check of a step on the application only through a relation: `{ act: { driver: cli, target: remind }, shows: [{ driver: sms, target: messages }] }`.

After every sample, Proctor looks in each message's `from`, `to`, `headers`, `body` and `meta` for every credential and secret it knows, as in [HTTP fakes](fakes.md#http-fakes): a hit FAILs the step with reason `secret_sent_to_fake`, since the service the fake stands for would get it, and a message is searched in the first scenario that reads it (feature `notebook.secret_scan`). A message no read covers isn't searched. The driver hides, before anything else sees the message, the `headers` the sims hide (`authorization`, `proxy-authorization`, `cookie`, `set-cookie`, `x-auth-token`, `x-subject-token`, `private-token` and `x-api-key`), and each place the policy's `redact` lists, at most 32 paths in a message under `$.from`, `$.to`, `$.headers`, `$.body` or `$.meta`, with indexes and `[*]` but no filters, such as `sms: { official: notebook, policy: { redact: [$.body.card.number] } }`: each value there reads as `[redacted]`. List a place the application is meant to send a credential to, and have the fake check that credential itself and note the result in `meta`, such as `"meta": {"key_ok": true}`. `proctor diff` lists a changed `redact` as `driver_policy_changed`.

## The notebook binding

- The binding's `file` is the notebook's clean absolute path, and `repository`, which Proctor sets; the driver takes no `<key>_env` secrets. `validate --reuse-instance` and `run` refuse a missing `file`, a path that isn't clean and absolute, and a notebook inside the repository, compared as written and with links resolved, since the tested commit could commit one that already holds the message a step expects (exit 3, NOTEBOOK-02).
- The notebook must be there when the run starts, or the driver isn't ready, and isn't waited for: a wrong path can't read as a notebook with no messages, where every `none` claim would pass.
- When the driver becomes ready it resolves the notebook's folder once, which the report's `proof rooted_reads: proven` names. Every read walks from the file system's root to that folder one name at a time, and reads only a regular file with one hard link that isn't a symbolic link: anything else is ERROR NOTEBOOK-03, at readiness or in the step.
- A read takes only the bytes written since the last one and the lines in its scope, at most 256 MiB of them; the step's deadline bounds it.
