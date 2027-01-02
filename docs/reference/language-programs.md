# Language programs

[`proctor prove`](proofs.md) translates Go itself. For any other language, a program of yours does two things: it translates a function into the form on this page, and it runs the real function. Proctor does the rest: it reads the rules, asks the solver, chooses inputs, and compares the translation with the real function on them.

A language program is a [repository driver](../guides/repository-drivers.md) with two operations, `translate` and `run`. It can be written in any language, and speaks the [driver protocol](driver-protocol.md) like every driver. [`examples/language-python/`](../../examples/language-python/proctor/proctor.yaml) is a whole project with one for Python, in one file without dependencies: copy it to start.

**A PROVEN from a language program is worth as much as the review of that program.** It gives both the translation and the outcomes, so nothing else notices when it leaves the same thing out of both ([What Proctor can't catch](#what-proctor-cant-catch)). Its source lies in the protected `proctor/drivers/<name>/` for that reason.

## Declare it and name a function

```yaml
# proctor/proctor.yaml
drivers:
  python:
    command: [python3, reader.py]
    operations: { translate: observe, run: observe }
```

```yaml
# proctor/proofs/prices.yaml
proofs:
  - id: DISCOUNT-1
    name: a discount never makes the price negative
    function: python:shop/price.py:discount
    requires: ["price >= 0"]
    ensures: ["result >= 0"]
```

In `function`, the text before the first colon names the driver. What follows is for the program alone: Proctor passes it on as it is, and only refuses an empty one. A rule is written the same way for every language ([Rules](proofs.md#rules)).

A repository that holds nothing but proofs needs these files too:

```yaml
# proctor/manifest.yaml
proofs:
  - { id: prices, path: proofs/prices.yaml }
```

```yaml
# proctor/proctor.yaml, beside drivers
project: shop
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
requires: { proctor: "<series>" }
```

`<series>` is the release series of your `proctor`, such as `"0.32"` ([Requirements](../guides/install.md#requirements)).

The two scripts must exist and be executable, but `proctor prove` never runs them. With [specifications](#test-the-program), the manifest also lists those.

- The driver needs a `command`. Proctor always runs it on this machine, as your user, because a driver's container doesn't hold the source. A driver with only an `image` is refused ([INT-12](rules.md)).
- It gets its `policy` in `configure`, but no connection and no secrets.
- It gets few of your environment variables ([A command on this machine](../guides/repository-drivers.md#a-command-on-this-machine)). Fix whatever picks the code that runs, such as a build tag or a mode in a variable, in the program or its `policy`; otherwise it proves another build than the one you mean.
- `proctor prove` starts it once, for the first proof that names it. A program that stops or doesn't answer in time makes that proof UNKNOWN and is started again for the next one. One that can't be started isn't tried again.
- Each call may take as long as `time_limits.max_call` in `proctor.yaml` allows, 60 seconds when it isn't set.

## The two operations

Both get their arguments in `args` of a `call`, and answer with `fact` ([Messages](driver-protocol.md#messages)).

| Operation | `args` | `fact` |
|---|---|---|
| `translate` | `root`: the repository's top level, from the driver's folder, such as `../../..`; `function`: the text after the colon | exactly one of `function`, the translation, and `missing`, which says why there is no such function. A missing function is INVALID ([PRF-02](rules.md#proofs-prf)) |
| `run` | `root` and `function` as above, and `cases`, the inputs | `outcomes`, one for each case, in their order |

An `error` instead of a `fact` makes the proof UNKNOWN with the error's message. Give it the `data.cause` `query_error`. Never leave out something the program can't translate: answer an error, or put an `unsupported` step where it stands. Either is UNKNOWN; a silent gap can be a wrong PROVEN. The steps may be a single `unsupported` one, but still give `params` and `results`, so that Proctor can read the rules.

In `hello`, `policy_schema` is `null` unless the program takes a `policy`, and `connection_schema` is always `null`. Both operations need an `args_schema` and a `fact_schema`; `{"type": "object"}` is enough, since Proctor checks the answers itself. `validate` may answer `{}`.

## A complete example

This function counts the prices below a limit:

```python
def count_low(prices, limit):
    low = 0
    for price in prices:
        if price < limit:
            low += 1
    return low
```

This is the whole `fact` that `translate` answers for it:

```json
{"function": {
  "assumes": "limit and every price lie between -2^63 and 2^63-1",
  "params": [
    {"name": "start of prices", "type": "int64"},
    {"name": "length of prices", "type": "int64"},
    {"name": "room of prices", "type": "int64"},
    {"name": "prices is set", "type": "bool"},
    {"name": "limit", "type": "int64"}],
  "results": [{"name": "result", "type": "int64"}],
  "memories": [{"name": "numbers", "type": "int64[]"}],
  "free": "first free address",
  "given": [
    {"name": "prices", "start": "start of prices", "length": "length of prices", "capacity": "room of prices",
     "set": "prices is set", "most": 1099511627776, "items": [{"memory": "numbers"}]}],
  "steps": [
    {"kind": "assign", "file": "shop/price.py", "line": 2,
     "targets": [{"name": "low", "type": "int64"}, {"name": "turns", "type": "int64"}],
     "values": [{"op": "const", "type": "int64", "number": "0"}, {"op": "const", "type": "int64", "number": "0"}]},
    {"kind": "branch", "file": "shop/price.py", "line": 3,
     "condition": {"op": "not", "args": [{"op": "var", "name": "prices is set"}]},
     "then": [{"kind": "panic", "file": "shop/price.py", "line": 3, "what": "TypeError"}]},
    {"kind": "loop", "file": "shop/price.py", "line": 3,
     "condition": {"op": "lt", "args": [{"op": "var", "name": "turns"}, {"op": "var", "name": "length of prices"}]},
     "body": [
       {"kind": "assign", "file": "shop/price.py", "line": 3,
        "targets": [{"name": "price", "type": "int64"}],
        "values": [{"op": "item", "args": [
          {"op": "var", "name": "numbers"},
          {"op": "add", "args": [{"op": "var", "name": "start of prices"}, {"op": "var", "name": "turns"}]}]}]},
       {"kind": "branch", "file": "shop/price.py", "line": 4,
        "condition": {"op": "lt", "args": [{"op": "var", "name": "price"}, {"op": "var", "name": "limit"}]},
        "then": [
          {"kind": "assign", "file": "shop/price.py", "line": 5,
           "targets": [{"name": "low", "type": "int64"}],
           "values": [{"op": "add", "args": [{"op": "var", "name": "low"}, {"op": "const", "type": "int64", "number": "1"}]}]}]}],
     "loop": {
       "line": "for price in prices",
       "after": [
         {"kind": "assign", "file": "shop/price.py", "line": 3,
          "targets": [{"name": "turns", "type": "int64"}],
          "values": [{"op": "add", "args": [{"op": "var", "name": "turns"}, {"op": "const", "type": "int64", "number": "1"}]}]}],
       "left": {"op": "sub", "args": [{"op": "var", "name": "length of prices"}, {"op": "var", "name": "turns"}]},
       "variables": [
         {"name": "low", "type": "int64"}, {"name": "turns", "type": "int64"}, {"name": "limit", "type": "int64"},
         {"name": "start of prices", "type": "int64"}, {"name": "length of prices", "type": "int64"},
         {"name": "room of prices", "type": "int64"}, {"name": "prices is set", "type": "bool"}],
       "lists": [
         {"name": "prices", "start": "start of prices", "length": "length of prices", "capacity": "room of prices",
          "set": "prices is set", "most": 1099511627776, "items": [{"memory": "numbers"}]}]}},
    {"kind": "return", "file": "shop/price.py", "line": 6, "values": [{"op": "var", "name": "low"}]}]}}
```

And this is the `fact` of a `run` with the one case `{"values": ["0", "2", "2", "1", "2"], "memories": [["1", "5"]]}`, which is `count_low([1, 5], 2)`:

```json
{"outcomes": [{
  "values": ["1"],
  "memories": [["1", "5"]],
  "turns": [
    {"loop": 0, "values": ["0", "0", "2", "0", "2", "2", "1"], "items": [["1", "5"]], "memories": [["1", "5"]]},
    {"loop": 0, "values": ["1", "1", "2", "0", "2", "2", "1"], "items": [["1", "5"]], "memories": [["1", "5"]]}]}]}
```

With these answers, `requires: ["prices != nil", "len(prices) <= 3"]` and `ensures: ["result <= len(prices)"]` are PROVEN. Without `prices != nil` the result is BROKEN: Python can't loop over `None`, which is what this program makes of a nil list, so the call ends with a `TypeError`. The first `branch` says so, and `run` answers `{"panic": "TypeError"}` for such a case.

## The form

- A member that is empty may be left out. `null`, a member this page doesn't name and a member given twice are refused.
- **The function's numbers are text** in decimal, such as `"-1"`, because many JSON libraries round large numbers. A truth value is `"0"` or `"1"`. Only `line`, `most` and `loop` in a turn are JSON numbers.
- **A type** is `bool`, `int1` to `int128` or `uint1` to `uint128`. `int8` holds -128 to 127, and `uint8` 0 to 255. With `[]` behind it, as in `int64[]`, it is a memory, which holds one such item at every address. An address is an `int64`.
- A name has one type in the whole function. It may hold any characters, so a name with a space, such as `length of prices`, is one no rule can write.
- **Name the results as rules expect them:** by their own names if the language gives them some, else `result`, or `result1`, `result2` and so on when there are several. When a parameter has that name already, give the result another one, such as `returned`.

### The function

| Member | Meaning |
|---|---|
| `assumes` | required: what the translation takes for granted, in words, such as how large a number can be. It is printed under PROVEN and BROKEN |
| `params`, `results` | [variables](#variables): what the function takes and returns, without memories |
| `memories` | variables whose types are memories: one for each type of item the lists hold |
| `free` | the name of an `int64` variable: the first address that no list uses. Required with `memories`, and left out without them. Don't declare it elsewhere. Only a `room` step raises it: a step that names it as a target is refused |
| `given` | the [lists](#lists-and-text) the parameters hold |
| `returned` | the lists the results hold, and `after(x)` for a list `x` the function can change. They are read in the memories as the function leaves them |
| `unread` | parts a rule can't read, each with its `name` and, in `is`, what it is |
| `steps` | the [steps](#steps) |

### Variables

| Member | Meaning |
|---|---|
| `name`, `type` | required |
| `aliases` | other names a rule may use |
| `unnamed` | `true` when no rule may name it |
| `nilable` | `true` only for a `bool` that says whether something is there: 1 is not nil, and 0 is nil. A rule compares it with `nil` |
| `within` | the name of the `nilable` truth this value belongs to, such as the pointer whose field it is. When that is nil, a rule reads the value as 0, and a truth as false. The steps still read the value itself, and Proctor tries every value it can have. It must name a `nilable` truth, for a parameter one of `params`, and at a loop one of the loop's `variables`. A truth can't lie within itself, also not by way of others |

### Steps

Every step has a `kind`, the `file`, as a path from the repository's top level, and the `line`, from 1. Messages show both. The other members depend on the kind:

| `kind` | Members | Meaning |
|---|---|---|
| `assign` | `targets`: variables; `values`: as many expressions | sets all targets at once, from the values before the step |
| `branch` | `condition`, `then`, `else` | takes the steps of `then` or `else` |
| `loop` | `condition`, `body`, `loop` | [a loop](#loops) |
| `break`, `continue` | | leaves the innermost loop, or goes on with its next turn |
| `return` | `values`: one for each of `results` | ends the function, or the `call` it stands in |
| `panic` | `what` | the function fails here, as with an exception nobody catches. `run` must give the same text |
| `unsupported` | `what` | the program can't translate what stands here. `what` names it, such as `a call of min`, and the message says `a call of min isn't supported yet`. The proof is UNKNOWN, even when no input gets here |
| `call` | `targets`, `body` | the steps of a called function, written in place. Its `return` sets `targets` |
| `any` | `targets`: one `int64`; `values`: the least and the greatest | sets the target to any number between the two, both included, when the language doesn't say which one. The proof is UNKNOWN when an input can put the least above the greatest |
| `room` | `targets`: two `int64`, where a new list starts and how many items it has room for; `values`: how many items it needs room for, and the most items the language allows | sets the first target to `free` and the second to any number between the two `values`, then raises `free` by that number. An input that needs more than the most, or more than the addresses from `free` on leave (they end at 2^55), is left out, because no machine has that much memory. The proof is UNKNOWN when an input can need less than 0, or can be left out while `free` is under 2^31: with so little in use, memory can't have run out, so `values` are wrong or a `panic` before the step is missing. It needs `free` |

- Every path ends in a `return` or a `panic`.
- The steps may assign to a parameter. A rule of `ensures` still sees the value the caller gave.
- **A variable that a branch or a loop sets, and a later step reads, needs a value before that branch or loop**, such as 0, even when every path through it sets the variable. Otherwise the proof is UNKNOWN: `reads x before it has a value`.
- `targets` are written in full, with their type, each time.
- **What a rule can write stands for one thing.** The names and aliases of `params`, `results`, `given` and `returned` all differ, unless `unnamed`, but for a list and its own `set`, and so do those of one loop's `variables` and `lists`, and the fields of one list.

### Expressions

An expression is an object with `op`. Three of them have members of their own:

- `{"op": "const", "type": "int64", "number": "5"}`
- `{"op": "var", "name": "limit"}`
- `{"op": "convert", "type": "int8", "args": [...]}`, from one type of number to another

The others have only `op` and `args`. Proctor works out their types. Both numbers of an operation have the same type, so convert one first when they differ; a shift's count may have a type of its own.

| `op` | `args` | Result |
|---|---|---|
| `add`, `sub`, `mul`, `neg` | two numbers; `neg` one | the exact result, wrapped to the type |
| `div`, `rem` | two numbers | division **towards zero**: -7 by 2 is -3, with the rest -1. The rest has the sign of the first number. The least number of a signed type divided by -1 wraps to itself |
| `and`, `or`, `not` | truths, or numbers bit by bit | |
| `xor` | two numbers | bit by bit |
| `shl`, `shr` | a number and a count | bits shifted out are lost. A count as large as the width or larger gives 0, or -1 for `shr` of a negative number. `shr` of a signed number keeps its sign |
| `eq` | two numbers or two truths | a truth |
| `lt`, `le` | two numbers | a truth: less than, and less than or equal. The type says whether they are compared with a sign |
| `choose` | a truth, and two values of one type | the first value when the truth holds, else the second |
| `item` | a memory, an address | the item there |
| `put` | a memory, an address, an item | the memory with that one item changed |
| `copy` | a memory, an address, a source memory, an address in it, a count | the first memory with that many items of the source written at the address. The source is read as it was before |
| `fill` | a memory, an address, a count, an item | the memory with that item at that many addresses |
| `every` | a `var` that also has its `type`, a first and an end number, a truth | whether the truth holds for every value of the variable from the first up to, but not including, the end. The variable's name is used nowhere else |

**Numbers wrap.** Where the language's numbers don't, use types wide enough for each result: the sum of two `int64` fits `int65`, and their product `int128`. Mark what could need more than 128 bits `unsupported`. Keep types as narrow as is right, since wide multiplications and divisions are hard for the solver.

**Nothing in an expression fails by itself.** Where the real function fails, put a `branch` with a `panic` before the step:

- **division:** when the divisor can be 0;
- **a shift:** when the count can be negative;
- **a list:** when an index can lie outside it. No operator checks an address.

Proctor asks the solver whether an unguarded divisor can be 0 and an unguarded count negative. When one can, or the solver can't tell, the proof is UNKNOWN. A `choose`, `and` or `or` guards as well as a `branch` does: the second value of `and`, for one, is only worked out when the first holds.

### Lists and text

A list is a stretch of a memory. Its item `i` is at the address `start` + `i`. Two lists of one type share a memory, and can overlap.

| Member | Meaning |
|---|---|
| `name` | required: the name rules use, such as `prices` in `len(prices)` and `prices[0]` |
| `start`, `length`, `capacity` | the names of `int64` variables: where it starts, how many items it has, and for how many it has room, which is `length` or more. A list in `given` has them among `params`, one in `returned` among `params` or `results`, and one at a loop among the loop's `variables` |
| `set` | the name of a `bool` variable: 0 when the list is nil. Then the other three are 0. It may have the name of its list, which a rule then reads as the list |
| `most` | required: the greatest capacity the list can have, from 1 to 281474976710656 (2^48) |
| `items` | required: one entry for a list of plain values, `{"memory": "numbers"}`. For a list of objects, one for each field, with the field's `name` after a dot, as `.price`, and a memory of its own. An item of an array in such an object is a field too, with its index in brackets, as `.rates[0]` |
| `unread` | for a list of objects: the names of the fields that `items` leaves out, such as `[".price"]`, so that no rule compares two objects with `==` as if those fields weren't there. It can't stand beside items that are single values. Give every name a rule could use for such a field |
| `aliases`, `unnamed`, `within` | as for a variable |

- **A list without spare room**, as in most languages, still needs a `capacity`. For a parameter, take it as a value of its own and ignore the items behind the list. For a new list, make it equal to the length.
- **A text** is a list of its bytes, in a `uint8[]` memory, without `capacity` and `set`.
- **An item that is text** has three memories: `memory` for where each text starts and `length` for how long it is, both `int64[]`, and `text` for the bytes, `uint8[]`.
- **An item that is a list** has `memory` for where each list starts, `length` and `capacity`, all three `int64[]`, `set`, a `bool[]`, and `most` and `items`, with the meaning they have for a list. `unread` may stand there too. `items` can hold lists in turn, up to 8 deep. Lists that items hold and that share a type share its memory, with the other lists of that type too. A memory holds one kind of value in the whole answer: single values, the starts of texts or lists, lengths, capacities or nil marks. Wherever a memory of starts is named, the same `length`, `text`, `capacity`, `set`, `most` and memories of `items` go with it.
- **To write an item**, assign the memory: `numbers` becomes `put(numbers, address, item)`.
- **To make a new list**, take its `start` and `capacity` from a `room` step, then write its items from `start` on. When the language gives no spare room, both `values` of `room` are the length. Use `room` for the memory a new list takes, and `any` for every other number the language leaves open.

### Loops

A turn runs `test`, then checks `condition`, and leaves the loop when it is false. Otherwise it runs the step's `body` and then `after`. `continue` goes to `after`, and `break` leaves without it. The step's `loop` holds:

| Member | Meaning |
|---|---|
| `line` | required: the loop's first line as the source has it. A proof names the loop by it ([Rules at a loop](proofs.md#rules-at-a-loop)) |
| `test`, `after` | steps, as above |
| `left` | a number that is never negative at the start of a turn and falls with each, when the program knows one. Proctor proves it when it needs it to show that the loop ends. When it can't, the proof is UNKNOWN and names the loop and your program |
| `variables`, `lists` | what a rule at the loop may name. They must have values before the loop. The four parts of each list, or the two of a text, must be among the `variables` |
| `called` | for a loop in a called function: that function's name. It takes no rules, and `run` doesn't report its turns |

Give each loop a variable `turns` that is 0 before it and grows by 1 at the end of `after`, and list it in `variables`: rules at a loop use that name for the number of turns that have ended.

## Running the real function

`run` gets `cases`. In each, `values` holds one number for each of `params`, and `memories` one list of items for each of `memories`. All memories of a case have the same number of items, at the addresses from 0. So a list is the items from `start` to `start` + `length`, and those behind it, up to `start` + `capacity`, are its spare room.

Call the real function with exactly that input and report what it did. **Never calculate an outcome from the translation**: the comparison would then only compare the program with itself. An input can break `requires`, be nil, or hold two lists that overlap. When the language has no such value:

- **nil:** pass what the language has instead, such as `None`, and translate what the function does with it, as the example does.
- **spare room:** leave out the items behind the list, unless the function could see them.
- **a value `within` a nil pointer:** it can be any number in a case, not only 0. Pass it on when the function takes it as a parameter of its own, and leave it out when it can't exist then.
- **lists that overlap:** when the function only reads them, separate lists will do. When it writes to one and another has the same type of item, make it `unsupported`.

| Member of an outcome | Meaning |
|---|---|
| `values` | one for each of `results`. One `within` a nil pointer isn't compared |
| `items` | for each list of `returned`, and each entry of its `items`, the list's items now. An item that is text gives two entries: the lengths, then the bytes of all texts in one list. An item that is a list gives the lengths, then 1 or 0 for whether each is set, then the entries of its own `items`, each with the items of all these lists one after another |
| `memories` | for each of `memories`, the caller's items after the call, as many as the case gave |
| `panic` | instead of these three, when the function failed: the `what` of the `panic` step it corresponds to |
| `turns` | for each turn of each loop without `called`, in the order they ran, at most the first 64: `loop`, and `values`, `items` and `memories` as above, for the loop's `variables` and `lists`. They are taken after `test`, when the condition holds and before `body` starts. A function that panics still reports the turns before |

`loop` is the loop's number. Loops count from 0 in the order of the steps: a loop comes before those in its `test`, then its `body`, then its `after`.

For the variable a list names as its `start`, report the address the case gave, or `"-1"` when the list lies in new memory, has no room or is a text. Report a list's `capacity` as the case gave it, too; for new memory it isn't compared. The same holds for the start and the capacity of a list that an item holds, in `memories`.

**To observe the turns,** use what a debugger uses, such as `sys.settrace` in Python or `debug.sethook` in Lua, which call you at each line with the local variables. Or run a copy of the source with a call added at the start of the loop's body. A program that can't observe the turns must answer `unsupported` for the loop.

**A call that takes long:** Proctor asks only for inputs on which the translated steps end. When the real function doesn't end, or all cases together take longer than one call may, Proctor stops the program and the proof is UNKNOWN. There is nothing to answer.

## What Proctor checks

- **The answer's form:** every name, type, member and number, before anything is calculated. What is wrong makes the proof UNKNOWN, with its place, such as `function.steps[0].values[0]: add doesn't take int64, int8`.
- **The translation:** it is compared with the real function on many inputs, turns of loops included ([The comparison](proofs.md#the-comparison)). When they differ, the proof is UNKNOWN and the message shows the input and both results. Your program gave both, so look at how it translates the function and at how it runs it.
- **A broken rule:** before Proctor says BROKEN, the real function runs with the input found.

| Limit | Value |
|---|---|
| one answer | 16 MiB |
| values in a translation | 100,000 |
| values in the outcomes of one `run` | 1,000,000 |
| bytes in one text, such as a name | 4,096 |
| operators inside one another in an expression | 1,000 |
| JSON inside JSON | 4,000 levels |
| turns followed, and items of a list | as for Go ([Loops](proofs.md#loops), [Limits](proofs.md#limits)) |

### What Proctor can't catch

- **A mistake that shows on few inputs**, or only with long lists. The comparison tries a sample. A failure the translation leaves out, such as an exception for one number of 2^64, can go unnoticed, and PROVEN is then wrong. So can a `room` step that asks for far more items than the function does once a list is long: Proctor then takes the memory for used up and leaves out the longer lists.
- **A program that doesn't run the real function**, or runs another one.
- **Wrong names**, such as two lists with each other's name: a rule then speaks of the other one.
- **A false `assumes`.** It is text for people, and Proctor doesn't check it.
- **A forgotten `start`**, in a function with one list: the lists Proctor chooses then all start at 0. Keep a proof of a function that takes two lists of one type, where the second starts later.
- **A wrong `most`**, when it is lower than the language allows.

## Test the program

Both operations are ordinary steps, so specifications test them like any driver's. Here the function `split` divides by its second parameter:

```yaml
# proctor/specs/reader.yaml
scenarios:
  - id: READ-001
    name: the reader says when a function isn't there
    steps:
      - id: missing
        do: python.translate
        with: { root: ../../.., function: "shop/price.py:refund" }
        expect:
          equal: { $.missing: "shop/price.py has no function refund" }
  - id: RUN-001
    name: the reader runs the real function, a division by zero included
    steps:
      - id: run
        do: python.run
        with:
          root: ../../..
          function: "shop/price.py:split"
          cases:
            - { values: ["7", "2"], memories: [] }
            - { values: ["1", "0"], memories: [] }
        expect:
          equal:
            $.outcomes[0].values[0]: "4"
            $.outcomes[1].panic: division by zero
```

Steps show what the program answers, but only `proctor prove` checks the form. So also keep proofs of small functions, one for each construct the program translates: a PROVEN for a rule that holds, and a BROKEN for one that doesn't.
