# Proofs

A proof says what a Go function must do for every input it allows, and `proctor prove` settles it by calculation instead of by trying cases: the solver [Z3](https://github.com/Z3Prover/z3) looks for an input that breaks a rule or makes the function panic. Proctor then compares its formulas with your compiled function, which it runs on this machine ([The comparison](#the-comparison)). Nothing is added to the Go code.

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

Proofs are settled only by `proctor prove`, in local mode. A local `proctor run` that passes notes on stderr that it settled none, and an authoritative run refuses a manifest that lists proofs ([PRF-05](rules.md#proofs-prf)). `proctor diff` lists each removed proof, removed or changed `ensures` rule, added or changed `requires` rule and changed `function` as a weakening ([Proofs in a diff](diff.md#proofs)).

## Results

| Result | Meaning | Exit |
|---|---|---|
| PROVEN | no allowed input breaks a rule or makes the function panic, and the formula and the compiled function agreed in the number of cases shown | 0 |
| BROKEN | the input shown breaks the rule shown, or makes the function panic at the line shown; the compiled function did so when Proctor ran it with that input | 1 |
| UNKNOWN | Proctor can't tell, and says why: the first thing in the function it doesn't translate with its file and line, a package that doesn't compile or can't be run, a question too hard for Z3 ([Limits](#limits)), or a formula that disagrees with the compiled function ([The comparison](#the-comparison)) | 2 |
| INVALID | a rule can't be read (PRF-03), the function isn't there (PRF-02), or no input meets `requires` (PRF-04) | 3 |

With several results, the exit code is 3 when one is INVALID, else 1 when one is BROKEN, else 2 when one is UNKNOWN. A mistake in the files themselves ends the command before any proof, with the exit code of its rule ([Rules](rules.md#proofs-prf)). `--json` prints the result as one JSON document, and `--report FILE` writes it ([The prove report](reports.md#the-prove-report)).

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

`int` and `uint` count as 64 bits wide.

Proctor needs the `go` command on `PATH`, and without it ends with exit 2. It asks `go list` for the package's files, for the machine's own system and architecture and with your environment, `GOFLAGS` included, so the files it translates are the files your build compiles. A module written for a newer Go than the one this `proctor` was built with is UNKNOWN, and so is code that only a newer `go` command takes. `GOFLAGS` can't hold `-overlay`, which Proctor needs itself.

## The comparison

PROVEN relies on two things: that Proctor translated the function and the rules into the right formulas, and that Z3 is right. Proctor tests the first one on chosen inputs before it says PROVEN:

- It builds the package with `go test -c`, once for all its proofs, with a small program around it, and runs the compiled function on chosen inputs. Z3 calculates the outcome of the formula for the same inputs, from the same text it was given for the proof. The value, or the kind of panic, must be the same.
- It calculates each rule, and each part of a rule, a second time, with exact numbers and without Z3, for those inputs and for chosen results. Both must agree.
- It checks what each operator the formula uses, such as a signed division of 64 bits, means to Z3, at the edges of its types.

A function with at most 512 possible inputs is compared on every one. For any other, the inputs are the edges of each parameter's type, the numbers in the function and the rules with their neighbours, numbers around the widths of shifts and conversions, mixtures of these, a fixed set of scattered numbers, and inputs Z3 finds:

- for each side of each `if` and each panic that the others rarely reach;
- for a division by zero, the least number divided by -1, a negative number divided by a positive one, and a negative shift count;
- that would break a rule if Proctor had misread one kind of operation, such as `<` as `<=`, a signed division as an unsigned one, `a - b` as `b - a`, or every number one off.

An input Z3 can't find quickly for the last two is left out. The choice is the same on every run. Inputs that `requires` leaves out are compared too.

**The comparison samples inputs. It doesn't make PROVEN certain:** for a function with more than 512 possible inputs, a mistake in Proctor's own translation that shows on very few inputs could go unnoticed, and PROVEN could then be wrong. Only the result is compared, not the values on the way to it, so this is most likely in a function whose result says little about what it calculated, such as one that is true for a single number out of 2^64.

When a comparison fails, the result is UNKNOWN, with the input and both outcomes: that is a mistake in Proctor, so please report it.

Before it says BROKEN, Proctor runs the compiled function with the input Z3 found, and checks the rule on the real result.

### Your code runs

`proctor prove` runs code of the repository on your machine, as your user, as `go test` does. Go first runs the `init` functions and package variables of the package and of everything it imports, then the functions you prove. The program gets only `PATH`, `HOME`, `TMPDIR` and `PWD`, a temporary folder as its working folder and home, and no input; what it prints is dropped. When it panics, exits or doesn't end within 10 seconds, the package's proofs are UNKNOWN with the reason.

The package's own tests, `TestMain` included, are left out. Nothing is written to the checkout, and the temporary folder is removed at the end, also after an interrupt. A package that declares `TestMain` outside its tests can't be compared.

## Z3

Proctor runs Z3 5.5.0 as a separate program, on Linux and macOS, for x64 and arm64. It takes the program named `proctor-z3` beside `proctor` when there is one, else the one in your user's cache folder, else it downloads it there once from Z3's release on GitHub. The program must match the SHA-256 this `proctor` holds: another `proctor-z3` beside `proctor` is refused (exit 2), and one in the cache is replaced. A `z3` you installed yourself is never used. On Linux it needs glibc: 2.26 or later on x64, 2.38 or later on arm64.

### Limits

Z3 stops after a fixed amount of work for each question, 20 million units of its own count (`rlimit`), and not after a time. A slower machine takes longer and gives the same answer; the whole amount takes 7 to 16 seconds on a Raspberry Pi 5. A proof that reaches the limit is UNKNOWN: split the function, or let `requires` allow fewer inputs. Looking for inputs to compare on gets a quarter of that work for each question.

Two other limits only stop a Z3 that went wrong or needs too much, and give UNKNOWN too: 1 GB of memory, and 2 minutes for one question.
