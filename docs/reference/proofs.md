# Proofs

A proof says what a Go function must do for every input it allows, and `proctor prove` settles it by calculation instead of by trying cases: the solver [Z3](https://github.com/Z3Prover/z3) looks for an input that breaks a rule or makes the function panic. Nothing is added to the Go code.

List the proof files in the manifest, and write one or more proofs in each:

```yaml
# proctor/manifest.yaml
proofs:
  - { id: billing, path: proofs/billing.yaml }
```

```yaml
# proctor/proofs/billing.yaml
proofs:
  - id: LIMIT-001
    name: a charge never takes spending over the limit
    function: internal/billing.Charge
    requires: ["spent >= 0", "limit >= spent"]
    ensures: ["result <= limit"]
```

| Key | Meaning |
|---|---|
| `id` | required: unique over all proof files; a letter or digit, then up to 127 letters, digits, `.`, `_` or `-` |
| `name` | required: what the proof shows, in words |
| `function` | required: the folder from the repository's top level, a dot, and the function's name, exported or not; `.Charge` for a function at the top level |
| `requires` | rules an input meets; every other input is left out of the proof. Leave it out when every input is allowed |
| `ensures` | required: rules that must hold for every input `requires` allows |

## Results

| Result | Meaning | Exit |
|---|---|---|
| PROVEN | no allowed input breaks a rule or makes the function panic | 0 |
| BROKEN | the input shown breaks the rule shown, or makes the function panic at the line shown | 1 |
| UNKNOWN | Proctor can't tell, and says why: the first thing in the function it doesn't translate with its file and line, a package that doesn't compile, or a question too hard for Z3 ([Limits](#limits)) | 2 |
| INVALID | a rule can't be read (PRF-03), the function isn't there (PRF-02), or no input meets `requires` (PRF-04) | 3 |

With several results, the exit code is 3 when one is INVALID, else 1 when one is BROKEN, else 2 when one is UNKNOWN. A mistake in the files themselves ends the command before any proof, with the exit code of its rule ([Rules](rules.md#proofs-prf)).

## Rules

A rule is an expression in Go's syntax that is true or false. It takes:

- the function's parameters by name, with the values the caller gave, even when the code changes them later;
- in `ensures`, the result: `result`, or its name when the function names it;
- whole numbers, `true` and `false`;
- `+`, `-`, `*`, `==`, `!=`, `<`, `<=`, `>`, `>=`, `&&`, `||`, `!` and parentheses.

**Numbers in a rule are exact and never overflow**, and numbers of different types can be compared. Numbers in the Go code wrap at their width, as Go's do. So `result == a + b` is BROKEN for `return a + b` until `requires` keeps the sum in range. A value in a rule that can need more than 1024 bits is refused.

## Go it translates

- any number of parameters and one result, of the types `bool`, `int`, `uint`, their sized forms such as `int8` and `uint64`, and types declared over them;
- constants, also of other packages;
- local variables, assignments, `++` and `--`, `if` and `else`, `return`, blocks, and `panic` with a constant or a translated value;
- the operators on whole numbers and truth values, and conversions between whole-number types.

A division by zero, a negative shift count and a reached `panic` make the function panic. Anything else, such as a loop, a call, text or a package-level variable, gives UNKNOWN, also in a branch that no input reaches.

`int` and `uint` count as 64 bits wide. The files are those a build for the machine's own system and architecture takes, without build tags. When the package imports others, Proctor runs `go list -export`, which compiles them, so it needs the `go` command.

## Z3

Proctor runs Z3 5.5.0 as a separate program, on Linux and macOS, for x64 and arm64. It takes the program named `proctor-z3` beside `proctor` when there is one, else the one in your user's cache folder, else it downloads it there once from Z3's release on GitHub. The program must match the SHA-256 this `proctor` holds: another `proctor-z3` beside `proctor` is refused (exit 2), and one in the cache is replaced. A `z3` you installed yourself is never used. On Linux it needs glibc: 2.26 or later on x64, 2.38 or later on arm64.

### Limits

Z3 stops after a fixed amount of work for each question, 20 million units of its own count (`rlimit`), and not after a time. A slower machine takes longer and gives the same answer; the whole amount takes 7 to 16 seconds on a Raspberry Pi 5. A proof that reaches the limit is UNKNOWN: split the function, or let `requires` allow fewer inputs.

Two other limits only stop a Z3 that went wrong or needs too much, and give UNKNOWN too: 2 GB of memory, and 2 minutes for one question.
