# Proofs

A proof says what a function must do for every input it allows, and `proctor prove` settles it by calculation instead of by trying cases: the solver [Z3](https://github.com/Z3Prover/z3) looks for an input that breaks a rule or makes the function panic. Proctor then compares its formulas with your compiled function, which it runs on this machine ([The comparison](#the-comparison)). Nothing is added to your code.

Proctor translates Go itself. For another language, a repository driver of yours translates the function and runs it ([Language programs](language-programs.md)). What this page says of the compiled function then holds for the function that driver runs.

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
    requires: ["limit >= spent"]
    ensures: ["result <= limit"]
```

| Key | Meaning |
|---|---|
| `id` | required: unique over all proof files; a letter or digit, then up to 127 letters, digits, `.`, `_` or `-` |
| `name` | required: what the proof shows, in words |
| `function` | required: the folder from the repository's top level, a dot, and the function's name, exported or not; `.Charge` for a function at the top level. A method has its type's name before its own, as in `internal/billing.Account.Charge`, whether its receiver is a value or a pointer; a promoted method is named with the type that declares it. For another language, the name of its driver, a colon, and what that driver finds the function by, such as `python:shop/price.py:discount` ([Language programs](language-programs.md)) |
| `requires` | rules an input meets; every other input is left out of the proof. Leave it out when every input is allowed |
| `ensures` | required: rules that must hold for every input `requires` allows |
| `refuses` | wrong results that the rules of `ensures` must reject ([Wrong results](#wrong-results)) |
| `loops` | rules at the function's loops, for a loop Proctor can't settle without them ([Rules at a loop](#rules-at-a-loop)). They say how the proof is found, never what is proven |
| `mutants` | defects of the code that the proof must notice, which `proctor prove --mutate` plants in a copy ([Mutants](#mutants)) |

Proofs are settled only by `proctor prove`, in local mode. A local `proctor run` that passes notes on stderr that it settled none, and an authoritative run refuses a manifest that lists proofs ([PRF-05](rules.md#proofs-prf)). `proctor diff` lists each removed proof, removed or changed rule of `ensures` or `refuses`, added or changed `requires` rule, removed or changed mutant and changed `function` as a weakening ([Proofs in a diff](diff.md#proofs)).

The manifest may list proofs beside specifications, or proofs alone, as above. Only `validate` and `prove` take one with proofs alone; `run` and `discover` refuse it ([INT-04](rules.md)). A repository with authoritative runs keeps its proofs in such a project of their own, whose `proctor.yaml` needs only `project` and `manifest`, and no `environment`, since nothing is started. Add `requires.proctor` to say which release series it was written for.

## Results

| Result | Meaning | Exit |
|---|---|---|
| PROVEN | no allowed input breaks a rule or makes the function panic, and the formula and the compiled function agreed in the number of cases shown. For another language, it is worth as much as the review of its driver, and `assumes` shows what the translation takes for granted, also under BROKEN | 0 |
| BROKEN | the input shown breaks the rule shown, or makes the function panic at the line shown; the compiled function did so when Proctor ran it with that input. Or the rules of `ensures` accept a wrong result that `refuses` names | 1 |
| UNKNOWN | Proctor can't tell, and says why: the first thing in the function it doesn't translate with its file and line, a loop that needs a rule or whose rule doesn't hold ([Rules at a loop](#rules-at-a-loop)), a package that doesn't compile or can't be run, a question too hard for Z3 ([Limits](#limits)), `requires` that none of the inputs Proctor tries meets ([The comparison](#the-comparison)), or a formula that disagrees with the compiled function ([The comparison](#the-comparison)) | 2 |
| INVALID | a rule can't be read, is [too long](#limits), reads outside a list or divides by zero, an entry of `refuses` describes no wrong result, or an entry of `loops` names no loop (PRF-03), the function isn't there (PRF-02), or no input meets `requires` (PRF-04) | 3 |

With several results, the exit code is 3 when one is INVALID, else 1 when one is BROKEN, else 2 when one is UNKNOWN. A mistake in the files themselves ends the command before any proof, with the exit code of its rule ([Rules](rules.md#proofs-prf)). `--json` prints the result as one JSON document, and `--report FILE` writes it ([The prove report](reports.md#the-prove-report)).

### What a proof trusts

A line `trusts:` under PROVEN says what the result rests on that Proctor doesn't check in this proof. A proof that rests on nothing of the kind has no such line:

```text
PROVEN   ROUTE-1  a route is never longer than its line
  compared: the formula and the compiled function agree in 231 cases
  trusts: callers keep to "len(line) > 0"; strings.Cut works as Go documents it
```

| Text | Meaning |
|---|---|
| `callers keep to "len(line) > 0"` | the rules of `requires`: the proof says nothing about a call that breaks one, and Proctor doesn't look at the callers, apart from those with a proof of their own ([Notes](#notes)) |
| `strings.Cut works as Go documents it` | the function, or one it calls, uses this function of Go's standard library. Proctor doesn't read its code, but uses its own description of what it does. [The comparison](#the-comparison) runs the real one |
| `limit keeps its first value in your build, not changed by big.go, which this build leaves out` | the function reads the package-level variable `limit`. Nothing in this build writes it, but a file that a build tag or a platform leaves out names it, in Go, in assembly or as a compiled `.syso`. For a variable of type `string`, the line names `-ldflags -X`, with which the linker can set it. When `GOFLAGS` sets it that way, the result is UNKNOWN |
| `there is memory for the list made at internal/box/box.go:12, which may take more than 1 GB` | `requires` lets a `make` there ask for more than 1 GB, or Proctor can't show that it doesn't. Go ends the program when the machine hasn't got it, and nothing can catch that. A size that depends only on the lengths of lists the caller gave counts as if each held at most 1,048,576 items. To end the line, keep the size small in `requires` or in the code |
| `the function may set a.seen, which no rule can read yet` | the function, or one it calls, has an assignment to this field, whose type a rule can't read, such as a map or a float. Neither the proof nor the comparison looks at the value it leaves there. `r[i].tags` is the field of an item of the list `r` |

What holds for every proof isn't repeated there. That `int` and `uint` count as 64 bits wide stands once, below the totals.

### Notes

A line `note:` under PROVEN names a rule that checks nothing or that the proof doesn't need, something the function changes that no rule speaks of, or a call that another proof doesn't cover. It never changes a result or the exit code. How the rule is written makes no difference: Proctor asks whether any result at all could break it, and whether the proof still holds without it.

| Note | Meaning |
|---|---|
| `"result == result" holds for any result, …` | whatever the function returned, the rule would hold for every input `requires` allows. So does `true`, which is a fair way to say only that the function never panics |
| `"result <= limit \|\| result == 7" holds without "result == 7"; …` | a part of an `\|\|` lets a result pass that the rest refuses, and the function never gives such a result. Without that part the rule asks for more, and still holds. A part that speaks of another result than the rest, such as `err != nil` in `err != nil \|\| result > 0`, gets no such note |
| `"err != nil \|\| result > 0" never asks for "result > 0", …` | the function returns an error for every input `requires` allows, so the rule says nothing about `result`. The same goes for a truth, such as `!ok \|\| result > 0` of a function that never gives `ok` |
| `"every(i, 0, len(result), result[i] > 0)" never looks at an item, …` | the list is empty for every input `requires` allows |
| `the proof holds without requires "amount <= 1000000"; …` | every rule of `ensures` holds, and the function doesn't panic, for the inputs this rule leaves out too, so the proof can cover them. A rule that the others already say, such as `n <= 20` beside `n <= 10`, gets no note. With several notes, all the rules they name can go at once |
| `the function can change a.seen, and no ensures of a proof of it names after(a.seen); …` | for an input Proctor ran it with, the function left another value in this field, or in the items of this list, and no proof of the same function says a word about it. So a proof that a refused charge keeps `a.spent` doesn't hide that it wipes `a.seen`. A rule in any proof of the function ends the note. A proof whose rules all hold for any result, such as `true`, gets no such note |
| `for x = 0, the call of calc.Half at calc/calc.go:7:9 breaks the requires of every proof of calc.Half; …` | for this input, which `requires` allows, the function calls another one that has a proof with values that none of its proofs allows. This proof still holds, since it follows the call itself, but what `calc.Half` promises doesn't cover the call. Proctor ran the translated function with the input, so the call does happen |

Proctor looks for them with a small amount of work for each proof, the same on every run, and gives a note only when Z3 is sure. So a rule without a note may still check little or be needless.

## Rules

A rule is an expression in Go's syntax that is true or false. It takes:

- the function's parameters by name, and a method's receiver by its own name, with the values the caller gave, even when the code changes them later;
- in `ensures` and `refuses`, the result: its name when the function names it, else `result`. When the function has several, one without a name is `result1`, `result2` and so on, by its place;
- a field of a struct, as `account.limit` or `result.spent`, unexported ones too. A field of an embedded struct has its short name and its full one, as in Go: `shop.limit` and `shop.Account.limit`;
- in `ensures` and `refuses`, `after(account.spent)`: a field of the struct a pointer parameter or receiver points to, as the function leaves it. `account.spent` stays the value before the call;
- `nil`, which an error, a pointer or a list is compared with: `err == nil`, `account != nil`, `x == nil`. A rule can't read an error's text, or compare two errors;
- an item that is a struct, or a struct in one, compared with another by `==` or `!=`, as in `after(p)[0] == p[1]`. As in Go, they are equal when every field is, so the rule is INVALID when a rule can't read one of the fields, such as a fraction, or when one is a list, for which Go has no `==`. Compare the other fields one by one then. A parameter or result that is a struct itself has no `==` in a rule: compare its fields, as in `door.kind == doors[0].kind && door.target == doors[0].target`;
- items of a list and bytes of a text, and the words for them ([Rules about lists and text](#rules-about-lists-and-text));
- whole numbers, `true` and `false`;
- `+`, `-`, `*`, `/`, `%`, `==`, `!=`, `<`, `<=`, `>`, `>=`, `&&`, `||`, `!` and parentheses.

**Numbers in a rule are exact and never overflow**, and numbers of different types can be compared. Numbers in the Go code wrap at their width, as Go's do. So `result == a + b` is BROKEN for `return a + b` until `requires` keeps the sum in range. A value in a rule that can need more than 1024 bits is refused.

**`/` and `%` cut toward zero, as Go's do**, in a rule about a function of any language: `-7 / 2` is `-3` and `-7 % 2` is `-1`. Since a rule is exact, the smallest `int64` divided by -1 is 2^63 there, while Go wraps it back to the smallest `int64`. So `result == a / b` is BROKEN for `return a / b` until `requires` keeps that input out, as `b != -1 || a > -9223372036854775808` does. A rule that can divide by zero is INVALID ([PRF-03](rules.md#proofs-prf)), and the message shows an input for which it does. Put a condition before it: `b == 0 || result == a / b`. An earlier rule of `requires`, such as `b != 0`, does as well.

**A field read through a nil pointer is 0, `false`, a nil list or an empty text in a rule.** A function that reads such a field panics, so a method with a pointer receiver mostly needs `account != nil` under `requires`:

```yaml
  - id: LIMIT-002
    name: a charge that is refused changes nothing
    function: internal/billing.Account.Charge
    requires: ["account != nil"]
    ensures: ["err == nil || after(account.spent) == account.spent"]
```

### Arithmetic that wraps

A number that passes the end of its type wraps in Go, without an error. A rule about the result can miss that inside the function: `(lo + hi) / 2` wraps for large numbers. `noOverflow()`, alone in a rule of `ensures`, asks for more: no `+`, `-`, `*`, `/`, `++`, `--`, unary `-` or assignment such as `+=` of the function, or of one it calls, leaves the range of its type for any input `requires` allows.

```yaml
  - id: MIDDLE-001
    name: the middle of two positions never wraps
    function: internal/index.middle
    requires: ["0 <= lo", "lo <= hi"]
    ensures: ["noOverflow()", "lo <= result && result <= hi"]
```

```
BROKEN   MIDDLE-001  the middle of two positions never wraps
  breaks: noOverflow(): lo + hi leaves the range of int, at internal/index/middle.go:4
  with: lo = 9223371968135299071, hi = 9223372036854775807
```

- It counts unsigned numbers too: `a - b` of two `uint8` leaves the range when `b` is larger.
- **Shifts and conversions don't count**, since code uses them to drop bits on purpose: `int8(n)` and `n << 1` pass. Nor does arithmetic inside a function of Go's standard library.
- Code that wraps on purpose, such as a hash, can't have this rule. Without it, a wrap is what Go says it is, and only the other rules judge it.
- It works for a function in Go only. For another language it is INVALID, since the program that translates it doesn't say which numbers wrap.
- For an input that wraps, there is nothing to compare: the compiled function goes on where the rule is already broken.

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
| `apart(x, y)` | the two lists share no memory. The room a slice has to spare counts too: `m[:1]` and `m[1:2]` have no item in common, but aren't apart, since `append` to the first writes the second. `m[:1:1]` has no room to spare. Both are parameters, results or fields of one, not lists that an item holds, such as `rules[0].words` |
| `after(x)` | in `ensures` and `refuses`: the items of the parameter `x` when the function ends. `x` stays the list the caller gave |
| `before(x)` | only in a [rule at a loop](#rules-at-a-loop): the parameter `x` as the caller gave it. There `x` is the list at that moment |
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

**A rule that can read outside a list is INVALID** ([PRF-03](rules.md#proofs-prf)), and the message shows a list for which it does. When Proctor first finds an input that breaks a rule or makes the function panic, it answers BROKEN with that input instead. Put a condition before the read: `len(x) > 0 && x[0] > 0` or `len(x) == 0 || x[0] > 0`. An earlier rule of `requires` guards the later ones, all of `requires` guards `ensures`, and the ends of `every` and `some` guard the rule in them.

**Two lists can share memory**, as in Go: `Copy(m[1:3], m[0:2])` gives a function two lists with one item in common. A proof covers such calls too, unless `requires` says `apart(x, y)`. So can two lists that items hold, such as `rules[0].words` and `rules[1].words`, and no rule can rule that out: say under `requires` what you need to know of their items instead.

A list that breaks a rule is shown as `x = [1, 0]`, one of structs as `x = [{Price: 1, Paid: true}]`, and a text quoted, as `s = "a\xff"`. `x = nil` is a nil list and `x = []` an empty one that isn't nil. What Go code can't see from the items is said behind them: `x = [1, 0] (spare [7])` has room for one more item, which holds 7, `y = [0, 3] (y[0] is x[1])` shares memory with `x`, and `y = [6] (y[0] is the spare x[0])` with the room `x` has to spare. Proctor looks for short lists with small items first: up to 3 items or bytes each, or fewer when a function has many lists and texts. When that shows no break, it lets Z3 choose the lengths, with room for 64 items and bytes in all, and then looks for a shorter case. The input shown isn't always the shortest, and a break that only longer lists show can stay UNKNOWN. The same is said of lists that items hold, as in `rules = [{words: ["a"]}, {words: ["a"]}] (rules[1].words[0] is rules[0].words[0])`, for the first three of them.

### Wrong results

Rules can be true and still say too little: `result <= limit` also holds for a charge that sets spending to 3. Under `refuses` you name wrong results, and the proof is PROVEN only when the rules of `ensures` reject each of them:

```yaml
  - id: LIMIT-002
    name: a charge that fits is added in full
    function: internal/billing.Charge
    requires: ["limit >= spent"]
    ensures: ["result <= limit"]
    refuses: ["limit == 9 && spent == 4 && amount == 5 && result == 3"]
```

```text
BROKEN   LIMIT-002  a charge that fits is added in full
  breaks: refuses "limit == 9 && spent == 4 && amount == 5 && result == 3": the rules of ensures accept result = 3; make them ask for more
  with: spent = 4, limit = 9, amount = 5
  gives: result = 9
```

An entry is one rule in the form of `ensures`, and describes an input together with a result the function must not give for it. It may describe many, as `amount <= 0 && result != spent` does: then `ensures` must reject all of them. A result for which a rule of `ensures` would read outside a list is rejected.

- Proctor looks at `refuses` only when everything in `ensures` is proven, and stops at the first entry the rules accept. `with` is an input the entry describes, and `gives` what the function really returns for it.
- An entry is a mistake, and INVALID ([PRF-03](rules.md#proofs-prf)), when `requires` allows no input it describes, or when the function gives the result it describes for an input Proctor ran.
- When Z3 can't tell whether the rules reject an entry, the proof is UNKNOWN. Name exact numbers to make the question easier.

### Another result

What else would the rules let pass? For one proof you name, `proctor prove --another-result PAY-001` settles only that proof and, when it is PROVEN, looks for a result the function doesn't give that the rules of `ensures` accept too:

```text
PROVEN   PAY-001  a payment stays under the limit
  compared: the formula and the compiled function agree in 265 cases
  another result: the rules of ensures accept this one too; if it is wrong, make them ask for more
    with: a != nil, a.spent = 0, a.limit = 2, a.seen = 0, amount = 1
    gives: result = nil, after(a.spent) = 1, after(a.limit) = 2, after(a.seen) = 0
    accepted too: after(a.spent) = 0
    no rule of ensures names result or after(a.limit) or after(a.seen), so any value passes there
```

It is a question for you, and no fault by itself: a rule may leave a choice open on purpose. So it changes neither the verdict nor the exit code. When the result is wrong, make `ensures` ask for more, or name it under [`refuses`](#wrong-results).

- `with` is the input, `gives` what the function really returns for it, and `accepted too` only what the other result has different.
- What no rule of `ensures` names is listed instead of shown, since any value passes there, and so is a field that no rule can read yet and that a result holds or the function sets. The answer is then `none in what the rules name`.
- Proctor asks about at most 32 of the inputs it ran the function with, from the shortest to the longest, and stops at the first that has another result. `none` speaks of those inputs only.
- An empty list and a nil one count as the same result.
- `Proctor can't tell` gives the reason. It stops after three inputs it can't tell about.

### Mutants

Would this proof notice if the function were wrong? Declare a wrong version of the code under `mutants`, and `proctor prove --mutate` tries it. The entries have the form of a [mutants file](../guides/mutation-testing.md): an `id`, unique in the proof, a `title`, `edits`, and, when you want, `killed_by`, which here lists rules of `ensures`, or `harmless`.

```yaml
  - id: PAY-001
    name: a payment stays under the limit
    function: internal/billing.Account.Pay
    requires: ["a != nil", "a.limit >= a.spent"]
    ensures: ["after(a.spent) <= a.limit"]
    mutants:
      - id: NO-LIMIT
        title: the limit isn't checked
        killed_by: ["after(a.spent) <= a.limit"]
        edits:
          - { file: internal/billing/account.go, find: " || amount > a.limit-a.spent" }
      - id: NO-RESET
        title: seen isn't reset
        edits:
          - { file: internal/billing/account.go, find: "a.seen = 0" }
```

```text
PROVEN   PAY-001  a payment stays under the limit
  compared: the formula and the compiled function agree in 265 cases
  killed            NO-LIMIT  the limit isn't checked
    breaks: after(a.spent) <= a.limit
    with: a != nil, a.spent = 15, a.limit = 16, a.seen = 0, amount = 6
    gives: result = true, after(a.spent) = 21, after(a.limit) = 16, after(a.seen) = 0
  survived          NO-RESET  seen isn't reset
    why: the proof is PROVEN with this edit too: make ensures ask for more, or, if the edit changes nothing the function does, remove the mutant
```

With `--mutate`, Proctor settles only the proofs that list mutants, first unchanged and then once with each mutant, each time in a new copy of the working tree with the files Git tracks and those it doesn't ignore, as `proctor mutate` [copies it](../guides/mutation-testing.md). Your own files are only read. The mutants run one after another. Without `--mutate`, `prove` checks only the form of the entries, and `validate` also that the edits apply.

| Verdict | Meaning | Exit |
|---|---|---|
| `killed` | with the edit, the input shown breaks the rule of `ensures` shown | 0 |
| `killed_by_panic` | with the edit, the function panics, and Proctor finds no input that breaks a rule. Any proof notices a panic, even one with the rule `true`, so this doesn't show that a rule checks anything. Where Proctor can't tell whether a rule breaks too, `why` says so | 0 |
| `survived` | with the edit, the proof is PROVEN too, or at least every rule `killed_by` names holds | 1 |
| `killed_elsewhere` | with the edit, every rule `killed_by` names holds, and another rule breaks or the function panics, which is shown | 1 |
| `harmless` | the edit says `harmless: true`, and with it the proof is PROVEN too | 0 |
| `false_alarm` | the edit says `harmless: true`, and with it a rule breaks or the function panics, which is shown | 1 |
| `unknown` | Proctor can't tell, and says why: with the edit the proof is UNKNOWN, for example since a loop no longer ends, or INVALID, since the function or the line of a loop is gone. Plant a smaller defect | 2 |
| `invalid` | the edited code doesn't compile: correct the edit | 3 |
| `not_run` | the proof isn't PROVEN without the edit, or the command was interrupted | 2 |

`killed_by` lists the rules that must catch the mutant, each written as `ensures` has it; one that breaks is enough. Name the rule you wrote for the defect: without `killed_by`, any rule that breaks counts, also when the one you meant asks for nothing. Proctor then asks about the named rules alone first, so another rule or a panic can't hide them.

`harmless: true`, never beside `killed_by`, declares an edit callers can't notice, such as two checks in another order, and turns the verdict round: the proof must accept it. A `false_alarm` means that a rule asks for more than the function must do, so loosen it, or that callers would notice the edit, so remove `harmless`. It isn't needed; use it where a rule could follow the code too closely.

The exit code is the worst of the proofs and the mutants: 3, else 1, else 2. A line number in a mutant's result counts the lines of the edited file. An edit that doesn't apply, because its text isn't there or is there more often than `count` says, is refused before anything runs ([PRF-01](rules.md#proofs-prf)). `refuses` isn't looked at with a mutant: it is about the rules, not about the code.

### Rules at a loop

A loop over a list of any length has no fixed number of turns, so Proctor can't follow it to its end. It then needs to know what stays true from turn to turn. Proctor finds simple rules itself, such as `0 <= lo`, `lo <= hi` and `hi <= len(x)`, and that a slice keeps the room it had before the loop and has enough for the turns left, when each turn appends at most one item. You write the others under `loops`:

```yaml
  - id: FIND-002
    name: a search in a sorted list of any length finds every item that is there
    function: internal/index.Find
    requires: ["sorted(x)"]
    ensures:
      - "result == -1 || 0 <= result && result < len(x) && x[result] == t"
      - "result != -1 || every(i, 0, len(x), x[i] != t)"
    loops:
      - loop: "for lo < hi"
        keeps:
          - "every(k, 0, lo, x[k] < t)"
          - "every(k, hi, len(x), x[k] > t)"
        decreases: "hi - lo"
```

| Key | Meaning |
|---|---|
| `loop` | required: the first line of the loop as the code has it, from `for` to before the `{`. White space doesn't count. When several loops of the function have the same line, give one entry for each, in the order of the code |
| `keeps` | rules that are true before the first turn and after every turn |
| `decreases` | a whole number that is never negative at the start of a turn and smaller after it, so the loop ends. A `range` loop and a counting loop, such as `for i := 0; i < n; i++`, don't need it |

An entry has `keeps`, `decreases` or both.

- A rule at a loop names what Go code could name just before the loop's condition: parameters, local variables and named results, with their values at that moment. The result of a `return` isn't there yet.
- `turns` is the number of turns that have ended. In a `range` loop that declares its key, as `for i, v := range x`, the key names the same number, so `every(k, 0, i, x[k] <= m)` speaks of the items already seen. The value `v` can't be named. A variable of the code named `turns` wins over the counter.
- `before(x)` is the parameter `x` as the caller gave it, so a loop that writes can say what it keeps: `sameItems(x, before(x))` for a sort, and `every(k, i, len(x), x[k] == before(x)[k])` for the items it hasn't reached.
- The rules count from the first to the last: an earlier one guards an item a later one or `decreases` reads.
- A loop in a called function takes no rules. There Proctor has only the rules it finds itself, and `requires` can limit the turns.

**A rule at a loop is proven, not believed.** Proctor asks Z3 three things: whether the rule is true before the first turn, whether every turn keeps it when all the rules were true before, and whether the rules are enough for `ensures` and the rest of the code. So a wrong rule can never give a wrong PROVEN. The result is then UNKNOWN, and the reason says which rule failed and shows the values:

- `keeps "every(k, 0, lo, x[k] < t)" is false before turn 2 for x = [1, 3], t = 2; there lo = 1, hi = 2`: a real call breaks the rule, so correct it.
- `a turn may not keep "at != 7": from n = 1000, at = 5, turns = 2, which the loop may never reach`: the rule may be true in every real call, but the rules don't say enough to show it. Add a rule that leaves out the state shown, such as `at == 2 * turns`.
- `keeps isn't enough to show result == n`, with such a state: the same, for a rule of `ensures` or a panic. When `loops` has no entry for the loop, it says `it needs a rule under loops to show result == n`.
- `it isn't shown that it ends`: give `decreases`. A loop that never ends is never PROVEN.
- One of the last two, with `a loop in a called function takes no rules`: let `requires` limit its turns, or prove the function that holds the loop.
- A reason in place of the state, as in `a turn may not keep "r != 7": Z3 found no answer within the work Proctor allows for one question`: Proctor doesn't know whether the rule is kept. The question was too hard, so a simpler rule or a stricter `requires` can help ([Limits](#limits)).
- `every turn of its loops was followed, but not settled: whether result == n holds: ...`: `requires` limits the turns, so no rule at the loop is missing. The question about all the turns together was too hard. Let `requires` allow fewer turns, or give rules under `loops`.

An entry whose line no loop of the function has is INVALID ([PRF-03](rules.md#proofs-prf)), and the message lists the lines the function has. So a changed loop line can't leave its rules behind unnoticed.

## Go it translates

What another language's driver translates is up to that driver.

- functions and methods with any number of parameters and results, of the types `bool`, `int`, `uint`, their sized forms such as `int8` and `uint64`, `string`, slices, arrays, types declared over them, structs, and `error`. A function without results is translated when a pointer or a slice parameter lets its caller see what it did;
- constants, also of other packages;
- local variables, assignments, `++` and `--`, `if` and `else`, `switch` with `fallthrough`, `return`, blocks, and `panic` with a constant or a translated value;
- the operators on whole numbers and truth values, and conversions between whole-number types;
- structs: literals, fields, copies, embedded structs, and `==` between structs whose fields it can all compare ([Structs](#structs));
- calls of functions and methods of the same module, whose source it reads ([Calls](#calls));
- `min` and `max` of whole numbers;
- calls of `strings.HasPrefix`, `strings.HasSuffix`, `strings.CutPrefix`, `strings.TrimPrefix`, `strings.TrimSuffix`, `strings.Contains`, `strings.Cut`, `slices.Contains` and `slices.Equal` ([Calls](#calls));
- package-level variables that nothing writes ([Package-level variables](#package-level-variables));
- one pointer to a struct as a parameter or receiver, and the address of a local struct passed to a call ([Pointers](#pointers));
- errors made by `errors.New` and `fmt.Errorf`, and `nil` ([Errors](#errors));
- slices and text: `len`, `cap`, indexes, slicing, writing an item or a field of one, `append`, `copy`, `make`, `clear`, slices written out, `+` and `+=` between texts, conversions between a text and `[]byte`, and `==` of a slice with `nil` and of a text with a text ([Lists and text](#lists-and-text));
- arrays ([Arrays](#arrays));
- `for` loops, with a condition or without one, `range` over a number, a slice or an array, `break` and `continue` ([Loops](#loops)).

A division by zero, a negative shift count, a field read or written through a nil pointer, an index or a slice outside its bounds, a length or capacity `make` can't take and a reached `panic` make the function panic. Anything else, such as a map, a label, `defer`, or an interface other than `error`, gives UNKNOWN, also in a branch that no input reaches.

Go leaves open whether a value is read before or after a call in the same statement that changes it, as in `a.spent + a.Charge(5)`, and which of the two comes first when a division and a later call can both panic. So does an assignment such as `a, b = a << n, a / b`, where two values can panic and one reads what the assignment changes. The same holds for an item read before a call or an `append` in the same statement that writes to such a list, as in `x[0] + set(x)`. Such a statement is UNKNOWN: give the first part a statement of its own.

`int` and `uint` count as 64 bits wide.

### Lists and text

A slice or a text can have any length: a function that reads its items without a loop is settled for all of them. nil and an empty slice are told apart, and slices that share memory share it in the formula too. The items of a slice can be slices, or structs that hold some, as deep as you like: `grid[0][1]` and `rules[0].words[1]` are items too.

A write to an item is seen by every slice that shares it, the caller's too, and `after(x)` shows it to a rule. `append` works as in Go:

- while the slice has room, it writes behind the last item, into memory other slices can share. So `append(x[:0], v)` changes the caller's `x[0]`;
- beyond the room, it copies the items to new memory, and a later write no longer reaches the old slice.

**Go doesn't promise how much room `append` or `[]byte(s)` adds**, so a proof covers every capacity that is large enough. A rule that depends on the one Go picks may stay UNKNOWN. To be sure that `append` copies, give it `x[:len(x):len(x)]`.

**`append(x, make([]T, n)...)` with an `n` that is too large has two panic texts:** `growslice: len out of range` in a normal build, and `makeslice: len out of range` in one with `-gcflags=-N` or `-race`. Proctor takes them as the same panic, for this form only, and names both.

**`make([]T, len(s))` for a text or slice `s` of any length is UNKNOWN when an item of `T` is larger than one of `s`.** Go panics when a list needs more than 2^48 bytes, and nothing in Go says that `s` can't be long enough for that. Let `requires` limit the length, as `len(s) <= 1000` does.

These give UNKNOWN:

- slices of errors or pointers, slices of structs that hold an error, slices of a generic struct, such as `[]Box[int]`, a slice whose items hold more of itself, such as `[]Tree` for `type Tree struct{ Kids []Tree }`, slices of `struct{}`, and pointers to an item;
- a write of a whole struct that holds an array, when a slice the function takes could be a part of that array ([Structs](#structs));
- a pointer beside a slice whose items hold the pointer's struct, such as `func Put(p *point, x []point)`: the pointer could point to an item;
- `range` over a text, which gives characters and not bytes, `<` between texts, `[]rune(s)` and `string(r)` of a character;
- a `range` loop that sets an item, such as `for _, x[0] = range y`;
- `min` and `max` of texts;
- a slice written out with more than 256 items;
- a constant text of more than 1,024 bytes. The texts a function uses without joining them count together.

Text is its bytes: `s[i]` and `len(s)` count bytes, also in a text that isn't valid UTF-8.

### Loops

Proctor follows a loop turn by turn, at most 64 turns for one function with all it calls, loops in loops included. When Z3 shows that no allowed input needs more, the proof covers the whole function. So these are settled:

- a loop with a fixed number of turns, such as `for i := range 8`, or `for a != 0 { a &= a - 1 }` for a `uint8`;
- a loop over a list whose length `requires` limits, as `len(x) <= 3` does. The more turns, the harder the question, so keep the limit small.

When a question about all ways through the function at once is too hard, Proctor asks about each way alone, up to 64 of them. That settles rules such as `every(i, 0, len(x), x[i] != v || some(j, 0, len(result), result[j] == x[i]))` for a loop that keeps some items of a short list.

Any other loop is settled by [rules at the loop](#rules-at-a-loop), those Proctor finds itself and yours, together with a proof that the loop ends. Without enough of them the result is UNKNOWN, however many turns were followed: **a limited look is never a PROVEN**. An input that breaks a rule in the turns followed is BROKEN as always.

### Structs

A struct may hold fields of types Proctor doesn't translate, such as fractions, maps or pointers. They can be set from a constant and copied with the struct. Reading one, comparing it or naming it in a rule isn't possible, and the comparison with the compiled function gives it its zero value and doesn't look at it afterwards. The same holds for an unexported field of a type of another module. A struct with more than 256 values isn't translated.

A caller can give a function a slice of an array that sits in a struct, such as `q.small[:1]`. Writing the whole struct then changes the items of that slice, and Proctor doesn't follow a slice into the array it is a part of. So such a write is UNKNOWN when it reaches the caller's memory, through the pointer or an item of a slice, with an assignment, `copy`, `append` or `clear`, and the items of the array have the type of the items of a slice the function takes. Write the fields that change one by one, as in `q.items = nil`, or leave the array out of the struct.

### Calls

A called function counts as if it were written where it is called, and a panic in it is shown at its own line. A call of a function of another module or of the standard library, apart from those below, of a function that is recursive, generic or variadic, through an interface or of a function in a variable is UNKNOWN. So is a function that takes more than 2000 steps with all it calls.

Of the standard library, Proctor knows what these nine give, and what `errors.New` and `fmt.Errorf` do ([Errors](#errors)):

- `strings.HasPrefix(s, prefix)`, `strings.CutPrefix(s, prefix)` and `strings.TrimPrefix(s, prefix)`;
- `strings.HasSuffix(s, suffix)` and `strings.TrimSuffix(s, suffix)`;
- `strings.Contains(s, part)` and `strings.Cut(s, separator)`, which take the first match. An empty part is found at the start of every text;
- `slices.Contains(x, v)` and `slices.Equal(x, y)`, for slices whose items Proctor can compare with `==`. An empty slice equals nil.

It doesn't read their source: it holds its own meaning of each, which the [comparison](#the-comparison) checks against the compiled function as it does the rest. Texts are compared byte by byte, also ones that aren't valid UTF-8. The package's path decides and not its name in the file, so a package of your own called `strings` is read like any other. One of the nine in a variable is UNKNOWN. A rule can't call them: `every`, `some` and a part such as `s[0:len(p)] == p` say the same ([Rules about lists and text](#rules-about-lists-and-text)).

### Package-level variables

A package-level variable counts as its first value when Proctor sees that nothing can change it:

- its name is unexported, since any other package can write an exported one;
- its first value is written out with constants: a number, a truth, a text, a struct of these, or a slice or an array of any of them, such as `var closed = []string{"exec", "write"}`;
- nothing in its package assigns to it or a part of it, or takes its address;
- no file of the module can write it without Go's syntax: no assembly names it, in its package or another one, no `//go:linkname` gives it a second name or another package's name, and no `.syso` or C file holds its full name. Proctor compares names, so assembly that only reads the variable counts too, and assembly that doesn't name it doesn't count. A file it can't judge, such as assembly that includes a file that isn't there, counts as one that writes it;
- a slice is only read: with an index, `range`, `len` or `cap`, copied with `copy` or `append(x, closed...)`, compared with `nil`, or given to a function of the module that only reads it in turn, to `slices.Contains`, `slices.Equal`, `BinarySearch`, `Clone`, `Compare`, `Concat`, `Index`, `IsSorted`, `Max`, `Min` or `Repeat`, or to `strings.Join`. Returning it, putting it in another variable or field, or a part such as `closed[1:]` is enough to refuse it, since that memory could be written later.

Any other one is UNKNOWN, and the reason names the line that could change it. "Nothing" means nothing in the build that `go build` makes here: `-tags`, another platform and `-ldflags -X` can change the variable without a trace in it, so PROVEN then has a line `trusts:` that says by what ([What a proof trusts](#what-a-proof-trusts)). Of the module's own files Proctor reads those that a build can take in: the ones in folders with Go code, and every C file and header too once a package uses cgo. That includes folders whose name starts with a dot, and the folder behind a link, since `go build` takes both when a package imports them. A folder you may not read is passed over. A folder with a `go.mod` of its own is another module, and counts only when `go.work` uses it or a `replace` names its folder, wherever that folder lies: the reason gives a file outside your module by its path from there, such as `../other/other.go:5`. The files of downloaded modules aren't read: one that names your module's variable in a `//go:linkname` or in assembly can change it unseen. To prove another build, set its flags in `GOFLAGS`, which Proctor passes on. An error variable has [rules of its own](#errors).

### Arrays

An array counts as one value for each of its items, and a rule names them one by one with a whole number: `rates[0]`, `tiers[0].rates[1]`, `after(house.doors[1].kind)`. A rule can't read `rates[i]`, `len(rates)` or a whole array by its name, except that items of a list compare their arrays with `==`, as in `tiers[0].rates == tiers[1].rates`.

The function may read an item at any index, write one at a constant index, go through an array with `range`, which reads none of it, as in Go, when the loop takes only the index and no call stands in the array's expression, write one out, and compare two. These give UNKNOWN:

- a write at an index that isn't a constant;
- a part of an array, such as `rates[1:]`, and a pointer to an array;
- an array with more than 256 values, or whose items a slice couldn't hold, such as errors;
- a loop over an array of more than about 50 items, since comparing each of its turns with the compiled function would take too much memory. A proof with a loop over 48 items takes about 2.5 GB;
- a write to an array in an item of a list or behind a pointer while the function also takes a list that could be a part of that array, and a write to such a list. Given `tiers[0].rates[:]` for that list, one write changes both.

### Numbers with fractions

`float32`, `float64` and complex numbers aren't translated, so a function that calculates with them is UNKNOWN. This is on purpose. They round at every step, and the solver then has to follow each bit of every rounding: for three amounts, it couldn't decide in 20 seconds that their mean is at most the largest amount allowed, or that a higher price never makes a product smaller. Nearly every such proof would end UNKNOWN after a long wait. Count in whole numbers instead, such as cents, or check the function with a [table](../guides/specifications.md#tables).

### Pointers

A pointer is followed only where Proctor knows that nothing else points to the same struct. A second pointer parameter, a pointer in a variable or a field, and a pointer as a result are UNKNOWN.

### Errors

An error is nil or not nil, and nothing else is known of it: its text, `errors.Is` and a comparison of two errors are UNKNOWN. A package-level error variable counts as not nil when its name is unexported, it is set by `errors.New` or `fmt.Errorf` with constants, and nothing in its package assigns to it or takes its address. An exported one, such as `ErrNotFound`, is UNKNOWN, since any other package can assign to it.

`fmt.Errorf` runs the methods of the values it is given. So a value whose type has methods is UNKNOWN there, and so is an error when the function gets an error from its caller.

### The `go` command

When a proof names a Go function, Proctor needs the `go` command on `PATH`, and without it ends with exit 2. It asks `go list` for the package's files, for the machine's own system and architecture and with your environment, `GOFLAGS` included, so the files it translates are the files your build compiles. A module written for a newer Go than the one this `proctor` was built with is UNKNOWN, and so is code that only a newer `go` command takes. `GOFLAGS` can't hold `-overlay`, which Proctor needs itself. When something else empties Go's build cache while `go` runs, such as `go clean -cache` in another terminal, the proof is UNKNOWN and the reason says so: run it again, or give the run a `GOCACHE` of its own.

## The comparison

PROVEN relies on two things: that Proctor translated the function and the rules into the right formulas, and that Z3 is right. Proctor tests the first one on chosen inputs before it says PROVEN:

- It builds the package with `go test -c`, once for all its proofs, with a small program around it, and runs the compiled function on chosen inputs. Z3 calculates the outcome of the formula for the same inputs, from the same text it was given for the proof. Every result, every field of a struct a pointer points to after the call, or the kind of panic, must be the same. A method is called with a real receiver, and unexported fields are set as the input says.
- It calculates each rule, and each part of a rule, a second time, with exact numbers and without Z3, for those inputs and for chosen results. Both must agree.
- When it asked Z3 about each way through the function alone, it checks that each input takes exactly one of these ways and ends there as the run does.
- It checks each rule at a loop at the start of the turns those runs take, so a wrong one is mostly found in a real call.
- It checks what each operator the formula uses, such as a signed division of 64 bits, means to Z3, at the edges of its types.

For a function that takes slices or text, the inputs are also slices with spare capacity and slices of one type that share memory, lists of different lengths, nil and empty ones included, with equal items, items at the edges of their type and the numbers of the function and the rules, and texts with bytes that aren't valid UTF-8. For a loop, the values of the function's variables at the start of each turn are compared too, not only the result.

**The values on the way** are compared as well, for a function in Go: each number and truth it calculates, expression by expression and in order, in the function and in those of its package it calls. For that, Proctor builds a copy of each function that reports these values, and checks that the copy gives the same results as the function. When a value differs, the message names the expression and its line. Not compared on the way are:

- lists, text, structs and pointers as a whole; the numbers read from them are;
- what a function of another package calculates; its results are, when they are numbers or truths;
- a comparison or shift that takes a type of your own from its place, such as `a < b` in `var ok Valid = a < b`; `ok` is, where it is read;
- anything after the first 512 values of one call.

For a function in another language, only the results and the turns of loops are compared.

**The capacity Go picks** when `append` or `[]byte(text)` needs a new list is one of these values. Proctor proves the rules for every capacity that is large enough, and compares the function at the one Go really picked. So when the results differ, it is a mistake in Proctor and not a matter of the capacity. Proctor can't see a capacity picked in a function of another package, or after the first 512 values. There it tries several, and when none gives what the function gives, the result is UNKNOWN and says so.

A function with at most 512 possible inputs is compared on every one. For any other, the inputs are the edges of each parameter's type, the numbers in the function and the rules with their neighbours, numbers around the widths of shifts and conversions, mixtures of these, a fixed set of scattered numbers, and inputs Z3 finds:

- for each side of each `if`, what stands after each `&&` and `||`, and each panic, when the others rarely reach it;
- for a division by zero, the least number divided by -1, a negative number divided by a positive one, and a negative shift count;
- that would break a rule if Proctor had misread one kind of operation, such as `<` as `<=`, a signed division as an unsigned one, `a - b` as `b - a`, or every number one off;
- for each list the function may write into, itself or through a function it calls, one on which an item of that list isn't the same afterwards. For a list it writes into only through another one, that is an input where the two share memory.

An input Z3 can't find quickly for the last three is left out. The choice is the same on every run. Inputs that `requires` leaves out are compared too.

Each side of an `if` is compared on at least four inputs where Proctor can make them: when few of the chosen inputs reach it, Proctor changes the other numbers and items of one that does, as long as it still takes that side. For a function in another language, this covers both sides of each `choose` too, but not one inside an `every`.

PROVEN also needs one real input that meets `requires` by exact numbers, without Z3. When none of the inputs Proctor tries does, the result is UNKNOWN: rules that contradict each other would let anything be proven. Make `requires` simpler, or check that some input meets it.

**The comparison samples inputs. It doesn't make PROVEN certain:** for a function with more than 512 possible inputs, a mistake in Proctor's own translation that shows on very few inputs could go unnoticed, and PROVEN could then be wrong. In Go that takes a mistake in something not compared on the way, or one that shows only for a rare number that no `if`, `&&` or `||` leads to. In another language it is more likely, most of all in a function whose results say little about what it calculated, such as one that is true for a single number out of 2^64.

When Proctor can't finish the comparison, for example because Z3 finds no input that takes a branch, the result is UNKNOWN. The reason starts with `not proven: the rules hold in Proctor's formulas, but it couldn't finish comparing the formulas with the compiled function`, and names what is missing. That is no weaker kind of PROVEN: a wrong formula would say the same.

An input that takes more than 50,000 steps, where every item written counts as one, isn't compared. Nor is one that needs over 100 items and bytes more than the shortest that `requires` allows, unless the function was settled by rules at its loops. When every input Proctor tries takes too many steps, or every one that takes some branch, the result is UNKNOWN. So it is when Z3 finds an input that may break a rule and that input takes too many steps to check.

When a comparison fails, the result is UNKNOWN, with the input and both outcomes: that is a mistake in Proctor, so please report it. For a function a [language driver](language-programs.md) translates, it is one in the driver, and the message names it.

Before it says BROKEN, Proctor runs the compiled function with the input Z3 found, and checks the rule on the real result.

### Your code runs

`proctor prove` runs code of the repository on your machine, as your user, as `go test` does. A language driver and the functions it runs are such code too, with what [a command on this machine](../guides/repository-drivers.md#a-command-on-this-machine) gets. The rest of this section is about Go: it first runs the `init` functions and package variables of the package and of everything it imports, then the functions you prove. The program gets only `PATH`, `HOME`, `TMPDIR` and `PWD`, a temporary folder as its working folder and home, and no input; what it prints is dropped. When it panics, exits or runs too long, the proof is UNKNOWN with the reason, and the next proof of the package runs the program again ([Limits](#limits)).

The package's own tests, `TestMain` included, are left out. Nothing is written to the checkout, and the temporary folder is removed at the end, also after an interrupt. A package that declares `TestMain` outside its tests can't be compared.

## Z3

Proctor runs Z3 5.5.0 as a separate program, on Linux and macOS, for x64 and arm64. It takes the program named `proctor-z3` beside `proctor` when there is one, else the one in your user's cache folder, else it downloads it there once from Z3's release on GitHub. The program must match the SHA-256 this `proctor` holds: another `proctor-z3` beside `proctor` is refused (exit 2), and one in the cache is replaced. A `z3` you installed yourself is never used. On Linux it needs glibc: 2.26 or later on x64, 2.38 or later on arm64.

### Several proofs at once

`proctor prove` settles several proofs at once and prints them in the order of the files, each as soon as those before it are settled. It chooses how many by itself, and at least one: no more than there are processors for it and proofs, and no more than fit in the available memory with 1.25 GB for each, since Z3 may use 1 GB, and 1 GB to spare. In a Linux container the container's own limits count. Where Proctor can't tell how much memory is available, it settles one at a time and says so on stderr.

The verdicts don't depend on that number:

- Your code never runs for two proofs at once, so an `init` that uses a port or a file isn't disturbed. Which proof's run comes first isn't fixed, so an `init` or a function whose behavior depends on what an earlier run left behind can change a verdict. A package is built once for all its proofs.
- When a proof meets a lack of memory, processes, open files or disk space, or a program can't be started, Proctor lets the others end and settles it again alone. Only what happens then counts, also when the proof was PROVEN or BROKEN before, since the lack may have cost it an input to compare on. Z3 reaching its own 1 GB is no such lack: it happens at the same place on every machine, so the proof goes on without that answer and isn't settled again. Z3 says the same when the system refuses it memory, so where that can happen (a `ulimit` on memory, strict overcommit on Linux, a Linux before 5.2, or less than 1 GB in all) Proctor takes it for a lack.

### Limits

Z3 stops after a fixed amount of work for each question, 20 million units of its own count (`rlimit`), and not after a time. A slower machine takes longer and gives the same answer; the whole amount takes 7 to 16 seconds on a Raspberry Pi 5. A proof that reaches the limit is UNKNOWN: split the function, or let `requires` allow fewer inputs. Multiplying two unknown numbers, or dividing by one, is a usual cause: let `requires` keep one of them small. Looking for inputs to compare on gets a quarter of that work for each question.

**Numbers** go to Z3 as bits. In rules at a loop they go as whole numbers that wrap where Go's do, which means the same. A question that reaches the limit in one form is asked once more in the other, unless more than two unknown numbers are multiplied in it. That is often far less work: dividing by a large constant is hard in bits and easy in whole numbers. Whole numbers can't say what `^`, `|`, `&` with a number other than 0, 1, 3, 7 and so on, and a shift by a variable give. There Proctor lets the value be anything, so a rule about such a value can stay UNKNOWN although it holds.

**Long rules:** a rule can hold 1,000 names, numbers and operators, and is INVALID above that ([PRF-03](rules.md#proofs-prf)). Split it: all rules of `ensures` have to hold, as the parts of an `&&` do.

**Goroutines:** a proof takes for granted that nothing else writes the memory the function reads while it runs. Another goroutine that does so can make the function give what no rule allows; Go's race detector finds that, and Proctor doesn't look for it.

**Rules about every item** go to Z3 only for the items the function and the rules name, unless the length is fixed. That can't make a wrong rule look proven, but a rule can stay UNKNOWN although it holds.

**Memory:** a list takes at most 2^48 bytes, more than any machine gives a Go program, and one call never uses addresses beyond 2^55. PROVEN never says that the machine has enough memory: what a call allocates in all isn't checked, and only a large `make` is named under `trusts:`. Proctor relies on both limits, so `(lo + hi) / 2` can't overflow an `int` for two indexes of one list, and doesn't check them.

A question longer than 8 MB isn't asked, and gives UNKNOWN too.

Other limits only stop what went wrong or needs too much, and give UNKNOWN too:

| What | Limit | Last guard, for one that waits and does nothing |
|---|---|---|
| Z3 for one question | 1 GB of memory, and 10 minutes of processor time, for a question that hangs without reaching the limit on work | 1 hour |
| Z3 for one proof | 4 billion units of its work over all questions, at least 20 minutes on the machines measured; a question that hangs counts as 1 billion | |
| Proctor's own calculations for one proof | 20 minutes, not counting the time it waits for Z3, the `go` command or the compiled function | |
| one run of the compiled function | 10 seconds of processor time | 1 minute |
| one `go` command | 10 minutes | |
| one call of a language driver | `time_limits.max_call`, by the clock ([Language programs](language-programs.md)) | |

The reason names the limit, and for a whole proof what Proctor was doing. The proofs after it go on.

So other programs that keep the machine busy make a proof slower and don't change its verdict: work is counted, and time a program waits for a processor isn't. Three things can still differ from one machine or run to another. A function or an `init` that needs close to 10 seconds of processor time can end within it on one machine and not on another. One that waits, such as for a network, can take less than a minute once and more the next time. And a machine that gives a program almost no processor time reaches the last guards, or the limits by the clock for Proctor's own calculations, the `go` command and a language driver, which are far above what those usually take.

[An interrupt](cli.md#how-an-interrupt-ends-a-command) ends the whole command soon, also in the middle of a calculation: each proof that wasn't settled yet is UNKNOWN, with what Proctor was doing. One that was settled before keeps its verdict, also when an earlier one in the list wasn't, so a BROKEN one shows its input and makes the command exit 1. `--mutate` shows the proofs without their edits in the same way, and each mutant it hadn't settled as `not_run`.
