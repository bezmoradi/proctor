# totp

`totp.code` computes a time-based one-time code (RFC 6238), as an authenticator app does, so a scenario can sign in to an application that asks for one. It is of kind [compute](../../concepts.md#acts-observations-and-state-checks): it reaches no system, needs no expectation, and may stand in setup or steps.

```yaml
# proctor/proctor.yaml
secrets: [alice_totp]
drivers:
  totp: { official: totp }
```

```yaml
# the binding
secrets:
  alice_totp: { env: ALICE_TOTP_SEED }
drivers:
  totp: {}
```

```yaml
# a scenario's steps
- id: code
  do: totp.code
  with: { seed: "${secret.alice_totp}" }
  timeout: 35s
  save: { code: $.code }
- id: verify
  do: http.request
  identity: anonymous
  with: { method: POST, path: /mfa/verify, body: { code: "${code}" } }
  expect: { equal: { $.status: 200, $.body.verified: true } }
# ... and a later step that reads the session the code started
```

- Arguments: exactly one of `seed`, the shared secret in base32 (RFC 4648; either case, spaces and `=` padding ignored, at least 80 bits), and `uri`, an `otpauth://totp/` URI that carries it as `secret=` and may set `algorithm` (`SHA1`, `SHA256` or `SHA512`), `digits` (6 to 8) and `period` (1 to 3600 seconds), its other parameters ignored, such as a value an enrolment step saved with `secret: true`. With `seed`, `algorithm`, `digits` and `period` are arguments of their own, written as values; they default to `SHA1`, 6 and 30. Both `seed` and `uri` take a [declared secret](../specifications.md#where-a-secret-may-stand), which reaches the driver in the clear and is hidden everywhere Proctor writes; a secret in any other argument is refused (exit 3, AUTH-07).
- Fact: `code` (text, with its leading zeros), `step` (the time step it is for, the Unix time divided by the period) and `waited_ms`. `code` is hidden in the report as a credential is, so saving it needs no `secret: true`.
- A literal `seed` or `uri` is checked during `validate`: one that isn't base32, holds fewer than 80 bits, isn't an `otpauth://totp/` URI (an `otpauth://hotp/` one counts requests, not time), has no `secret` or gives a parameter twice, or asks for another algorithm, digits or period is refused (exit 3, TOTP-01), and so are both or neither of `seed` and `uri`, and `algorithm`, `digits` or `period` beside `uri`. A reference is checked the same way when the step runs (ERROR `invalid_request`, TOTP-01). No message repeats the secret or the URI.
- Each time step's code is handed out at most once per run for each secret and period, since a server may refuse a code used before. A second code for the same secret in the same period waits for the next period to start, so give such a step a `timeout` above the period, such as `timeout: 35s` for 30 s; when the next unused period starts after the step's deadline, the step is ERROR `timeout` at once, saying when it starts, why (this run handed out the code before it, or the binding's `used_until.<name>`, and whether that time is later than now) and the timeout it needs (TOTP-02). A step that waited says why in its summary. A code is never for a period that hasn't started. The memory is the driver's: each [instance](../../guides/parallel-instances.md) has its own, and a driver restarted after it overran its deadline or crashed starts empty ([Step timeouts](../../guides/specifications.md#step-timeouts)); a code the environment's scripts used before the run counts only through `used_until`.
- Binding: `used_until`, optional, `{ <name>: <Unix time in seconds> }`, with `<name>_env` naming the environment variable that holds that shared secret, in base32 or as an `otpauth://totp/` URI, such as `alice_totp_env: ALICE_TOTP_SEED` beside `used_until: { alice_totp: 1767225600 }` when a setup script used a code of the seed `${secret.alice_totp}` reads. For that secret, given to a step as `seed` or in a `uri` and with any period, the driver hands out only codes of periods that start after the time, so a code the environment's scripts used to set up an account isn't handed out again. A secret no entry names, such as an `otpauth://` URI an enrolment step saved during the run, isn't held back: its first code is the current period's. The driver gets a step's `seed` or `uri` as a value, not where it came from, so it knows the secret by the value `<name>_env` gives. `run` and `validate --reuse-instance` refuse (exit 3) an entry without its `<name>_env`, a `<name>_env` without an entry, a value that isn't base32 of at least 80 bits or a valid `otpauth://totp/` URI, and two names for the same secret, in messages that don't repeat the secret. No policy.
