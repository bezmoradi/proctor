# Proofs

`proctor prove` shows by calculation that a function keeps its rules for every input, or finds an input that breaks one. [Proofs](../../../../docs/reference/proofs.md) has the format, the rules' syntax, the results and the Go it translates. This page is about the part Proctor can't do for you: writing rules that say enough. [The skill of your release](../SKILL.md#the-skill-of-your-release) says where the links to `docs/` lead.

## When a proof fits

| Use | When |
|---|---|
| a proof | one function decides, on whole numbers, truths, texts or lists, and one rare input would hurt: a limit, a split, an index, a permission |
| a [table](../../../../docs/guides/specifications.md#tables) | a person can list the cases that matter, or the answer comes from the running application, with its database and network |
| [`discover`](../../../../docs/guides/discovery.md) | the cases are too many to list and only the running application gives the answer |

A proof says nothing about the code that calls the function. Keep a scenario that reaches it through the application.

Proofs run only locally. A project with authoritative runs keeps them in [a project of their own](../../../../docs/reference/proofs.md).

## Write the rules from the requirement

Don't read the function first. Rules copied from the code agree with its bugs. Take each sentence of the requirement and write what the result must be. When the requirement doesn't say, ask the user.

"A charge that fits under the limit is added in full. Any other changes nothing" is two rules. `result <= limit` is true too, but says far less:

```yaml
proofs:
  - id: CHARGE-001
    name: a charge that fits is added in full, and any other changes nothing
    function: internal/billing.Charge
    requires: ["0 <= spent", "spent <= limit"]
    ensures:
      - "amount <= 0 || amount > limit - spent || result == spent + amount"
      - "amount > 0 && amount <= limit - spent || result == spent"
    refuses: ["spent == 4 && limit == 9 && amount == 5 && result == 4"]
    mutants:
      - id: LIMIT-REACHED
        title: a charge that reaches the limit exactly is refused
        killed_by: ["amount <= 0 || amount > limit - spent || result == spent + amount"]
        edits:
          - { file: internal/billing/billing.go, find: "amount > limit-spent", replace: "amount >= limit-spent" }
```

## Ask a second reader

Proctor checks the function against your rules. Nobody checks the rules, so have someone try to get past them: a person, or an agent that starts fresh. Give them the requirement and the rules, not the code and not your reasons, and ask:

> Describe a wrong function that these rules accept. Give one input and its wrong result.

With `result <= limit` alone, a function that never charges anything is PROVEN. Turn each answer into one of these:

- a rule in `ensures`, when the requirement says it for every input. Prefer this one.
- an entry in [`refuses`](../../../../docs/reference/proofs.md#wrong-results), an input with its wrong result, so the rules can't be loosened later without notice.
- a [mutant](../../../../docs/reference/proofs.md#mutants), when it is a mistake someone could make in the code. Run `proctor prove --mutate`.

`proctor prove --another-result CHARGE-001` looks for such a result too. It asks about a few inputs only, so it doesn't replace the reader.

## Read the result

- **PROVEN**: the rules hold. It isn't finished while a `note:` stands under it. No note doesn't mean the rules say enough, since Proctor looks for weak ones only [with a small amount of work](../../../../docs/reference/proofs.md#notes). And each promise after `trusts: callers keep to` is yours to check at the callers, as is each field that `the function may set` in the same line: no rule can read it, so read the code.
- **BROKEN**: the input shown is real. Decide from the requirement whether the code or the rule is wrong. A `refuses` entry that breaks means the rules say too little.
- **UNKNOWN**: nothing is shown, neither way. It is never a pass. The `why:` line says what is missing.
- **INVALID**: the proof itself is wrong, and nothing was checked.

**Arithmetic that must not wrap:** when the requirement speaks of amounts, sizes or positions, add `noOverflow()` alone as a rule of `ensures`: it finds a sum or a product that leaves the range of its type inside the function, also when the result happens to be right ([Arithmetic that wraps](../../../../docs/reference/proofs.md#arithmetic-that-wraps)).

**Never weaken a rule to get PROVEN.** Don't remove a rule, a `refuses` entry or a mutant, don't loosen one, and don't add a `requires` that leaves out the input that failed, unless the requirement rules that input out. `proctor diff` lists each of these as a weakening. If the function can't meet the requirement, stop and tell the user.

## What Proctor says, and what to write

| Proctor says | Why | Write |
|---|---|---|
| `note: "result == result" holds for any result, so it shows only that the function doesn't panic; to show more, say what the result must be` | the rule checks nothing | what the result must be |
| `note: "result <= limit \|\| result == 7" holds without "result == 7"; leave that part out, since it only lets wrong results pass` | a loophole the function never needs | the rule without that part |
| `note: "err != nil \|\| result > 0" never asks for "result > 0", …` or `… never looks at an item, …` | the function always fails, or the list is always empty, so the rule checks nothing | whether the function is meant to do that; if so, a rule that says it |
| `note: the proof holds without requires "amount <= 1000000"; leave it out, so callers needn't keep to it` | the proof covers less than it could | `requires` without that rule |
| `note: the function can change a.seen, and no ensures of a proof of it names after(a.seen); say there what may become of it` | a change nobody agreed to can hide there | what the requirement says of the field, such as `err == nil \|\| after(a.seen) == a.seen`. If the requirement says nothing of it, ask |
| `note: for x = 0, the call of calc.Half at calc/calc.go:7:9 breaks the requires of every proof of calc.Half; correct the call, or let a proof of calc.Half allow it` | a caller that doesn't keep to what a proof takes for granted | the call, if the requirement of the called function rules the input out; else a proof of that function for these inputs |
| `breaks: refuses "…": the rules of ensures accept result = 4; make them ask for more` | the rules let a wrong result pass | a stricter rule, and keep the entry |
| `survived` … `why: the proof is PROVEN with this edit too: make ensures ask for more, or, if the edit changes nothing the function does, remove the mutant` | no rule notices the defect | a rule about what the edit changes |
| `killed_by_panic` | the edit makes the function panic, which breaks any proof, so no rule was tested | a mutant that returns a wrong result |
| `breaks: it panics: invalid memory address or nil pointer dereference, at …` | nil is an allowed input | a check in the code, or `a != nil` under `requires` when no caller may pass nil |
| `it needs a rule under loops to show result == 2 * n: …` | Proctor can't follow the loop to its end | what stays true after each turn, as `keeps` under [`loops`](../../../../docs/reference/proofs.md#rules-at-a-loop) |
| `PRF-03: ensures[0] "…": prices[0] reads outside prices for prices = []; put a condition before it, such as len(prices) > 0 &&` | the rule itself reads outside the list | the condition, before the read |
| `PRF-03: ensures[0] "…": total / people divides by zero for total = 0, people = 0; put a condition before it, such as people != 0 &&` | the rule itself divides by zero | the condition, before the division, or `people != 0` in `requires` if the function may take it for granted |
| `PRF-04: no input meets requires, so any rule would hold; correct requires` | the rules of `requires` contradict each other | `requires` that a real call meets |
