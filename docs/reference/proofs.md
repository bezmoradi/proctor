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
| `function` | required: the folder from the repository's top level, a dot, and the function's name, exported or not; `.Charge` for a function at the top level. A method has its type's name before its own, as in `internal/billing.Account.Charge`, whether its receiver is a value or a pointer; a promoted method is named with the type that declares it |
| `requires` | rules an input meets; every other input is left out of the proof. Leave it out when every input is allowed |
| `ensures` | required: rules that must hold for every input `requires` allows |

Proofs are settled only by `proctor prove`, in local mode. A local `proctor run` that passes notes on stderr that it settled none, and an authoritative run refuses a manifest that lists proofs ([PRF-05](rules.md#proofs-prf)). `proctor diff` lists each removed proof, removed or changed `ensures` rule, added or changed `requires` rule and changed `function` as a weakening ([Proofs in a diff](diff.md#proofs)).

## Results

| Result | Meaning | Exit |
|---|---|---|
| PROVEN | no allowed input breaks a rule or makes the function panic, and the formula and the compiled function agreed in the number of cases shown | 0 |
| BROKEN | the input shown breaks the rule shown, or makes the function panic at the line shown; the compiled function did so when Proctor ran it with that input | 1 |
| UNKNOWN | Proctor can't tell, and says why: the first thing in the function it doesn't translate with its file and line, a loop it can't follow to its end ([Loops](#loops)), a package that doesn't compile or can't be run, a question too hard for Z3 ([Limits](#limits)), `requires` that none of the inputs Proctor tries meets ([The comparison](#the-comparison)), or a formula that disagrees with the compiled function ([The comparison](#the-comparison)) | 2 |
| INVALID | a rule can't be read or reads outside a list (PRF-03), the function isn't there (PRF-02), or no input meets `requires` (PRF-04) | 3 |

With several results, the exit code is 3 when one is INVALID, else 1 when one is BROKEN, else 2 when one is UNKNOWN. A mistake in the files themselves ends the command before any proof, with the exit code of its rule ([Rules](rules.md#proofs-prf)). `--json` prints the result as one JSON document, and `--report FILE` writes it ([The prove report](reports.md#the-prove-report)).

## Rules

A rule is an expression in Go's syntax that is true or false. It takes:

- the function's parameters by name, and a method's receiver by its own name, with the values the caller gave, even when the code changes them later;
- in `ensures`, the result: its name when the function names it, else `result`. When the function has several, one without a name is `result1`, `result2` and so on, by its place;
- a field of a struct, as `account.limit` or `result.spent`, unexported ones too. A field of an embedded struct has its short name and its full one, as in Go: `shop.limit` and `shop.Account.limit`;
- in `ensures`, `after(account.spent)`: a field of the struct a pointer parameter or receiver points to, as the function leaves it. `account.spent` stays the value before the call;
- `nil`, which an error, a pointer or a list is compared with: `err == nil`, `account != nil`, `x == nil`. A rule can't read an error's text, or compare two errors;
- items of a list and bytes of a text, and the words for them ([Rules about lists and text](#rules-about-lists-and-text));
- whole numbers, `true` and `false`;
- `+`, `-`, `*`, `==`, `!=`, `<`, `<=`, `>`, `>=`, `&&`, `||`, `!` and parentheses.

**Numbers in a rule are exact and never overflow**, and numbers of different types can be compared. Numbers in the Go code wrap at their width, as Go's do. So `result == a + b` is BROKEN for `return a + b` until `requires` keeps the sum in range. A value in a rule that can need more than 1024 bits is refused.

**A field read through a nil pointer is 0, `false`, a nil list or an empty text in a rule.** A function that reads such a field panics, so a method with a pointer receiver mostly needs `account != nil` under `requires`:

```yaml
  - id: LIMIT-002
    name: a charge that is refused changes nothing
    function: internal/billing.Account.Charge
    requires: ["account != nil"]
    ensures: ["err == nil || after(account.spent) == account.spent"]
```

### Rules about lists and text

A list is a Go slice. These words work on a list, on a list in a struct, such as `order.lines`, and on a text:

| In a rule | Meaning |
|---|---|
| `len(x)` | how many items the list has, or how many bytes the text |
| `x[i]` | an item, or a byte of a text as its number. `x[i].price` is a field of an item that is a struct |
| `x[a:b]` | a part of the list, as in Go; `x[a:]` and `x[:b]` work too. It ends at `len(x)` at the latest, not at the capacity |
| `every(i, a, b, rule)` | the rule holds for every `i` from `a` up to, but not including, `b` |
| `some(i, a, b, rule)` | the rule holds for at least one such `i` |
| `sorted(x)` | no item is larger than a later one |
| `count(x, v)` | how many items equal `v` |
| `sameItems(x, y)` | both hold the same items, each as often, in any order |
| `apart(x, y)` | the two lists share no memory |
| `after(x)` | in `ensures`: the items of the parameter `x` when the function ends. `x` stays the list the caller gave |
| `'a'`, `"abc"` | a character is its number, and a text is compared with a constant by `==` and `!=` |

```yaml
  - id: FIND-001
    name: a search in at most three items finds every item that is there
    function: internal/index.Find
    requires: ["sorted(x)", "len(x) <= 3"]
    ensures:
      - "result == -1 || 0 <= result && result < len(x) && x[result] == t"
      - "result != -1 || every(i, 0, len(x), x[i] != t)"
```

**A rule that can read outside a list is INVALID** ([PRF-03](rules.md#proofs-prf)), and the message shows a list for which it does. Put a condition before the read: `len(x) > 0 && x[0] > 0` or `len(x) == 0 || x[0] > 0`. An earlier rule of `requires` guards the later ones, all of `requires` guards `ensures`, and the ends of `every` and `some` guard the rule in them.

**Two lists can share memory**, as in Go: `Copy(m[1:3], m[0:2])` gives a function two lists with one item in common. A proof covers such calls too, unless `requires` says `apart(x, y)`.

A list that breaks a rule is shown as `x = [1, 0]`, one of structs as `x = [{Price: 1, Paid: true}]`, and a text quoted, as `s = "a\xff"`. `x = nil` is a nil list and `x = []` an empty one that isn't nil. What Go code can't see from the items is said behind them: `x = [1, 0] (spare [7])` has room for one more item, which holds 7, and `y = [0, 3] (y[0] is x[1])` shares memory with `x`. Proctor looks for short lists with small items first.

## Go it translates

- functions and methods with any number of parameters and results, of the types `bool`, `int`, `uint`, their sized forms such as `int8` and `uint64`, `string`, slices, types declared over them, structs, and `error`. A function without results is translated when a pointer or a slice parameter lets its caller see what it did;
- constants, also of other packages;
- local variables, assignments, `++` and `--`, `if` and `else`, `switch` with `fallthrough`, `return`, blocks, and `panic` with a constant or a translated value;
- the operators on whole numbers and truth values, and conversions between whole-number types;
- structs: literals, fields, copies, embedded structs, and `==` between structs whose fields it can all compare ([Structs](#structs));
- calls of functions and methods of the same module, whose source it reads ([Calls](#calls));
- one pointer to a struct as a parameter or receiver, and the address of a local struct passed to a call ([Pointers](#pointers));
- errors made by `errors.New` and `fmt.Errorf`, and `nil` ([Errors](#errors));
- slices and text: `len`, indexes, slicing, and `==` of a slice with `nil` and of a text with a text ([Lists and text](#lists-and-text));
- `for` loops, `range` over a number or a slice, `break` and `continue`, followed for a limited number of turns ([Loops](#loops)).

A division by zero, a negative shift count, a field read or written through a nil pointer, an index or a slice outside its bounds and a reached `panic` make the function panic. Anything else, such as a map, a label, `defer`, an interface other than `error` or a package-level variable, gives UNKNOWN, also in a branch that no input reaches.

Go leaves open whether a value is read before or after a call in the same statement that changes it, as in `a.spent + a.Charge(5)`, and which of the two comes first when a division and a later call can both panic. So does an assignment such as `a, b = a << n, a / b`, where two values can panic and one reads what the assignment changes. Such a statement is UNKNOWN: give the first part a statement of its own.

`int` and `uint` count as 64 bits wide.

### Lists and text

A slice or a text can have any length: a function that reads its items without a loop is settled for all of them. nil and an empty slice are told apart, and slices that share memory share it in the formula too.

Slices are only read so far. These give UNKNOWN:

- writing an item, `append`, `copy`, `make`, `cap` and slices written out, such as `[]int{1}`;
- slices of slices, slices of text or errors or of structs that hold them, arrays, and pointers to an item;
- a pointer beside a slice whose items hold the pointer's struct, such as `func Put(p *point, x []point)`: the pointer could point to an item;
- `range` over a text, which gives characters and not bytes, joining two texts, `<` between texts, and a conversion between text and a slice.

Text is its bytes: `s[i]` and `len(s)` count bytes, also in a text that isn't valid UTF-8.

### Loops

Proctor follows a loop turn by turn, at most 64 turns for one function with all it calls, loops in loops included. When Z3 shows that no allowed input needs more, the proof covers the whole function. So these are settled:

- a loop with a fixed number of turns, such as `for i := range 8`, or `for a != 0 { a &= a - 1 }` for a `uint8`;
- a loop over a list whose length `requires` limits, as `len(x) <= 3` does. The more turns, the harder the question, so keep the limit small.

Any other loop is UNKNOWN when nothing breaks a rule in the turns Proctor followed, on lists of up to a few items. The reason names the loop with its place, how many turns and items were tried, and says that this doesn't prove the rule for the others: **a limited look is never a PROVEN**. An input found on the way is BROKEN as always.

### Structs

A struct may hold fields of types Proctor doesn't translate, such as fractions, maps or pointers. They can be set from a constant and copied with the struct. Reading one, comparing it or naming it in a rule isn't possible, and the comparison with the compiled function gives it its zero value and doesn't look at it afterwards. The same holds for an unexported field of a type of another module. A struct with more than 256 values isn't translated.

### Calls

A called function counts as if it were written where it is called, and a panic in it is shown at its own line. A call of a function of the standard library or another module, of a function that is recursive, generic or variadic, through an interface or of a function in a variable is UNKNOWN. So is a function that takes more than 2000 steps with all it calls.

### Pointers

A pointer is followed only where Proctor knows that nothing else points to the same struct. A second pointer parameter, a pointer in a variable or a field, and a pointer as a result are UNKNOWN.

### Errors

An error is nil or not nil, and nothing else is known of it: its text, `errors.Is` and a comparison of two errors are UNKNOWN. A package-level error variable counts as not nil when its name is unexported, it is set by `errors.New` or `fmt.Errorf` with constants, and nothing in its package assigns to it or takes its address. An exported one, such as `ErrNotFound`, is UNKNOWN, since any other package can assign to it.

`fmt.Errorf` runs the methods of the values it is given. So a value whose type has methods is UNKNOWN there, and so is an error when the function gets an error from its caller.

### The `go` command

Proctor needs the `go` command on `PATH`, and without it ends with exit 2. It asks `go list` for the package's files, for the machine's own system and architecture and with your environment, `GOFLAGS` included, so the files it translates are the files your build compiles. A module written for a newer Go than the one this `proctor` was built with is UNKNOWN, and so is code that only a newer `go` command takes. `GOFLAGS` can't hold `-overlay`, which Proctor needs itself.

## The comparison

PROVEN relies on two things: that Proctor translated the function and the rules into the right formulas, and that Z3 is right. Proctor tests the first one on chosen inputs before it says PROVEN:

- It builds the package with `go test -c`, once for all its proofs, with a small program around it, and runs the compiled function on chosen inputs. Z3 calculates the outcome of the formula for the same inputs, from the same text it was given for the proof. Every result, every field of a struct a pointer points to after the call, or the kind of panic, must be the same. A method is called with a real receiver, and unexported fields are set as the input says.
- It calculates each rule, and each part of a rule, a second time, with exact numbers and without Z3, for those inputs and for chosen results. Both must agree.
- It checks what each operator the formula uses, such as a signed division of 64 bits, means to Z3, at the edges of its types.

For a function that takes slices or text, the inputs are also slices with spare capacity and slices of one type that share memory, lists of different lengths, nil and empty ones included, with equal items, items at the edges of their type and the numbers of the function and the rules, and texts with bytes that aren't valid UTF-8. For a loop, the values of the function's variables at the start of each turn are compared too, not only the result.

A function with at most 512 possible inputs is compared on every one. For any other, the inputs are the edges of each parameter's type, the numbers in the function and the rules with their neighbours, numbers around the widths of shifts and conversions, mixtures of these, a fixed set of scattered numbers, and inputs Z3 finds:

- for each side of each `if` and each panic that the others rarely reach;
- for a division by zero, the least number divided by -1, a negative number divided by a positive one, and a negative shift count;
- that would break a rule if Proctor had misread one kind of operation, such as `<` as `<=`, a signed division as an unsigned one, `a - b` as `b - a`, or every number one off.

An input Z3 can't find quickly for the last two is left out. The choice is the same on every run. Inputs that `requires` leaves out are compared too.

PROVEN also needs one real input that meets `requires` by exact numbers, without Z3. When none of the inputs Proctor tries does, the result is UNKNOWN: rules that contradict each other would let anything be proven. Make `requires` simpler, or check that some input meets it.

**The comparison samples inputs. It doesn't make PROVEN certain:** for a function with more than 512 possible inputs, a mistake in Proctor's own translation that shows on very few inputs could go unnoticed, and PROVEN could then be wrong. Outside loops only the results are compared, not the values on the way to them, so this is most likely in a function whose results say little about what it calculated, such as one that is true for a single number out of 2^64.

When a comparison fails, the result is UNKNOWN, with the input and both outcomes: that is a mistake in Proctor, so please report it.

Before it says BROKEN, Proctor runs the compiled function with the input Z3 found, and checks the rule on the real result.

### Your code runs

`proctor prove` runs code of the repository on your machine, as your user, as `go test` does. Go first runs the `init` functions and package variables of the package and of everything it imports, then the functions you prove. The program gets only `PATH`, `HOME`, `TMPDIR` and `PWD`, a temporary folder as its working folder and home, and no input; what it prints is dropped. When it panics, exits or doesn't end within 10 seconds, the package's proofs are UNKNOWN with the reason.

The package's own tests, `TestMain` included, are left out. Nothing is written to the checkout, and the temporary folder is removed at the end, also after an interrupt. A package that declares `TestMain` outside its tests can't be compared.

## Z3

Proctor runs Z3 5.5.0 as a separate program, on Linux and macOS, for x64 and arm64. It takes the program named `proctor-z3` beside `proctor` when there is one, else the one in your user's cache folder, else it downloads it there once from Z3's release on GitHub. The program must match the SHA-256 this `proctor` holds: another `proctor-z3` beside `proctor` is refused (exit 2), and one in the cache is replaced. A `z3` you installed yourself is never used. On Linux it needs glibc: 2.26 or later on x64, 2.38 or later on arm64.

### Limits

Z3 stops after a fixed amount of work for each question, 20 million units of its own count (`rlimit`), and not after a time. A slower machine takes longer and gives the same answer; the whole amount takes 7 to 16 seconds on a Raspberry Pi 5. A proof that reaches the limit is UNKNOWN: split the function, or let `requires` allow fewer inputs. Looking for inputs to compare on gets a quarter of that work for each question.

**Rules about every item** go to Z3 only for the items the function and the rules name, unless the length is fixed. That can't make a wrong rule look proven, but a rule can stay UNKNOWN although it holds.

**Memory:** a list takes at most 2^48 bytes, more than any machine gives a Go program, and one call never uses addresses beyond 2^55. Proctor relies on both, so `(lo + hi) / 2` can't overflow an `int` for two indexes of one list, and doesn't check them.

A question longer than 8 MB isn't asked, and gives UNKNOWN too.

Two other limits only stop a Z3 that went wrong or needs too much, and give UNKNOWN too: 1 GB of memory, and 2 minutes for one question.
