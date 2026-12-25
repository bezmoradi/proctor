# Specification reference

## Validation

Every validation finding fails the command, except EXE-19's warning on a `contains` that checks part of a sentence, which changes neither the result nor the exit code ([Rules](rules.md)). A step can waive EXE-07, EXE-09, FIX-05 or HTTP-09, and only with a written reason, `waive: { <rule>: <reason> }`, such as `waive: { EXE-07: the session it opens lives only in the page }`. The reason must say why the rule doesn't matter there: validation refuses one shorter than 10 characters, not counting spaces around it, under the waived rule's ID. `proctor diff` lists each added waiver as a weakening.

Validation requires:

- an `identity` on every step whose operation can send a credential (its driver's `credential` is `optional` or `required`), such as every `http.request`, `grpc.call`, `mcp.connect`, `lambda.url`, `ws.connect` and `browser.open`, so a step never sends as nobody by omission: name the identity it acts as, or, to send no credential, an identity of type `none`, such as `anonymous: { type: none }` (AUTH-05);
- a later state check after every request that changes state, a read of what it changed that is [tied to the act](#reads-tied-to-the-act) (EXE-07). An official driver can say that an act changes no state, as `browser.open`, `browser.fill`, `browser.navigate` and `browser.authenticator` do, since they change nothing on the server; such a step needs no state check and refuses an EXE-07 waiver (EXE-07), and a repository driver that says so is refused (exit 3, INT-21);
- `${run.id}`, a [`${uuid.<label>}`](#uuids) or a saved value in every value a scenario writes and later matches, or in the inputs of the step that matches it, such as the name of the file it reads, so what an earlier run left can't match (FIX-05, see [Values an earlier run left](#values-an-earlier-run-left)). The waiver goes on the step that writes the value;
- every setup operation to also appear as a verification step, with the same outcome, unless it is a non-destructive act whose state a later verification step of its scenario checks, since that step then reads what it did (FIX-08). The operation is the `do` with every text, number or boolean in `with`, such as an http `method` and `path` or a cli `command`;
- a destructive request (PUT, PATCH, DELETE, or a POST declared destructive) on a target that refers to neither `${run.id}`, a `${uuid.<label>}` nor a value saved earlier in the scenario to follow an earlier read of the same target, or an earlier destructive request on it that EXE-09 accepted without a waiver, or to waive EXE-09 with a reason. A waived request guards nothing, so each later request on the same target needs its own waiver, which `proctor diff` lists as `rule_waived`. A path built from an identity value, such as `/things/${alice.id}`, is a fixed target, and a read counts only when it reads that target as written, a path above or below it, or a path its policy `shows`, expecting an outcome that reads state; a read on another driver counts only through a relation that names the target as written ([Guards across drivers](#guards-across-drivers)) (EXE-09);
- every path in an expectation, a claim's keys and every `save` path to be one the operation's fact can hold, as its driver's `fact_schema` describes it, and each matcher to name the right kind of value: a list for `length`, `any`, `none` and `count`, an object for `keys`, text for `contains`, a number for `at_least` and `at_most`, text or a number for `matches`, and a value that can hold text (text, a number, a list or an object) for `excludes` (EXE-11). A [filter](#paths)'s key must be one an element can hold, and its value of a kind that key can be, and a claim that is a value must be of a kind the elements can be. Inside a free-form part, such as an http `body`, any path is accepted, so a misspelt `absent` there still can't be caught.

At run time, a `none` claim, or a `count` whose `is` reference holds 0, fails when the list has elements but none of them has one of the claim's keys, since such a claim could never fail (EXE-11). That holds when no element has the key's parent, too: `none: { "$.messages": { json.type: error } }` fails when every frame is plain text, because "no JSON frame of type error" would then also pass when the server starts sending its errors as plain text. The message names the missing part; add a claim that some element has it (`any`, or `count` above 0), or assert what the elements are instead. A `none` claim that is a value, such as `none: { $.roles: admin }`, fails the same way when the list has elements but none of them is of the value's kind, here text, as when the roles become objects.

A `waive` on a table's step written as its reason alone must apply in every row. A waiver for some rows names them, `waive: { EXE-09: { rows: [t01_remove_item], reason: <text> } }`: validation refuses a named row the rule doesn't apply to, a row it applies to that the list leaves out, and an unknown case id, and `proctor diff` reports each row the list newly covers as `rule_waived`.

### How findings read

A finding from reading a file names its line and the place in the file as a path of keys and list indexes, such as `line 12: unknown key "absnet" in scenarios[0].steps[0].expect, did you mean "absent"?` or `line 11: scenarios[0].steps[0].expect.keys["$.body"]: expected a list, got the text "a"`, and quotes a value of the wrong kind whole; a finding names only its line when another value on that line could be the one meant, such as the same wrong value given twice in one flow mapping. An unknown key close to an allowed one names it. A step with an unknown key, or whose `with` its driver refuses, gets no further findings that follow from it, such as a missing expectation or a missing state check (EXE-07), since what the step meant can't be known; fixing the key brings them back if they hold. When several steps get the same explanation from a driver, `proctor validate` prints it once, followed by the steps it applies to, and the checks a file that doesn't read whole holds back are named once, in a `Note:` after the findings; the JSON report keeps each finding's whole message.

### Durations

Every duration in a specification or `proctor.yaml`, such as `timeout`, `wait`, `eventually.within`, `every`, `time_limits.max_window`, `fixtures.refresh.before_expiry`, `app_logs.flush_wait` and the discovery file's `budget.wall`, is one or more numbers each followed by a unit, `ms`, `s`, `m` or `h`, such as `500ms`, `10s`, `2m` or `1h30m`; each key's own bounds still apply. A bare number, such as `10` or `"10"`, is refused with the unit to add. The same grammar holds for every other duration Proctor reads: a driver's policy, such as a cli command's `timeout` and `grace` or a database connection's `timeout`, a step's `with`, such as a fake's `for` and `delay` or the browser's `advance`, a sim's settings file, and a flag such as `--up-timeout`; another unit, such as `us`, a sign, such as `-1s`, and a number without digits before its point, such as `.5s`, are refused (feature `durations.one_grammar`). Messages and the terminal show durations in the same grammar, with no zero part, such as `1h`, `10m`, `1m30s`, `1.5s` or `0.4ms`: a duration you gave is shown exactly, so `1m1.118s` reads `1m1.118s` and parses back to the same value, and a time Proctor measured, such as how far into a window a sample came, is rounded to the millisecond (feature `durations.shown`).

## Values an earlier run left

FIX-05 takes each text an act sends, in its driver's `data` paths or anywhere in `with` for a driver without them, except the name of a repository file it sends, and each later step that expects it. A step expects a value when it is the text of an `equal`, an `unordered` member or a claim of `any`, `none` or `count`, when a `contains` text is part of it, or when a `matches` pattern matches it and spells part of it: text every match must hold, such as `widget-` in `^widget-[0-9]+$`, is part of the value, as a `contains` text would be. A pattern of only classes and repeats, such as `[0-9]{6}`, checks the value's form, which `${run.id}` in the value wouldn't change, so it doesn't expect the value. A claim that rules a value out, a `none` claim such as `none: { $.body.projects: { name: demo-2 } }`, `absent`, `excludes` or `differs`, doesn't expect it: what an earlier run left can only make it fail, never pass (feature `fix05.positive_claims`).

The expectation is scoped to the run, and FIX-05 doesn't apply to it, when `${run.id}`, a [`${uuid.<label>}`](#uuids) or a saved value shows that what it reads is this run's:

- the step's inputs hold one, such as the name of what it reads, or, for a step `on` a handle, the inputs of the step that opened the handle do, such as a `ws.connect` to `/rooms/${run.id}`;
- another key of the same `any`, `none` or `count` claim holds one, since that claim judges one element: in `any: { $.body.items: { id: "t-${run.id}", state: p1 } }`, `p1` is scoped;
- a [filter](#paths) on its path holds one: `"$.body.items[?@.id=='t-${run.id}'].state": p1`;
- an `equal` of the same step expects one at a field of the object that holds the value, below the top of the fact: `$.body.event.id: "evt-${run.id}"` scopes `$.body.event.type` and everything else below `$.body.event`, while `$.trace_id` beside `$.body` scopes nothing, since the fact's top fields describe the call, not a record.
  An `equal` on a whole object counts field by field the same way: in `"$.stdout_jsonl[4]": { method: notifications/tools/list_changed, params: { _meta: { run: "${run.id}" } } }`, `${run.id}` scopes `$.stdout_jsonl[4].params._meta` alone, not `method`; put one in a field beside the value, or match the element with an `any` claim, which judges it as one.

A field of another object (`$.body.newest.name` beside `$.body.mine.id`), another list element (`$.items[1].name` beside `$.items[0].id`), another claim, and a `contains` of `${run.id}` in a text, which can hold earlier runs' data beside it, don't scope it. Nor does reading on a handle the scenario opened, by itself: a WebSocket or stream can send what the application kept from earlier runs as it opens, and a page shows what the application holds. Such a read is still [tied to an act](#reads-tied-to-the-act) for EXE-07, which asks only that something arrived after the handle opened, while FIX-05 asks which value it was.

FIX-05 doesn't apply either when, before the act, a step of the scenario without `never` makes the same read, the same `do`, `on` and `with`, and expects each place the later step expects the value to hold something else: another literal in an `equal`, `absent` of that path or one above it, a `none` claim whose keys and values the later claim holds, or an empty list (`length` 0, `length: { at_most: 0 }`, `equal` to `[]`) where the value is in a claim on that list or in one of its elements. Data an earlier run left would then fail the earlier read.

## Matchers

| Matcher | Passes when the value at the path |
|---|---|
| `equal` | equals the expected value, with its JSON type |
| `present`, `absent` | exists, or doesn't |
| `keys` | is an object with exactly these keys |
| `length` | is a list with exactly this many elements, or with `at_least` and `at_most` elements: `length: { $.stdout_json.files: { at_least: 1 } }` |
| `unordered` | is a list of exactly these values, in any order |
| `contains` | is text that contains this text, or every text of a list, none of them empty; a `${...}` in it that turns out empty is an ERROR, since every text contains it: `contains: { $.stdout_text: [created, "id=${id}"] }`; through a filter that picks several elements, `{ each: … }` or `{ some: … }` says which of them must |
| `at_least`, `at_most` | is a JSON number no smaller, or no larger, than this one; both on one path give a range: `at_least: { $.stdout_json.files: 1 }`, `at_most: { $.duration_ms: 3000 }` |
| `any`, `none` | is a list where some element, or no element, has every claimed value; a claim that is a value, not a mapping, claims the element itself: `any: { $.body.permissions: groups }`, and `null` claims an element that is `null`; an empty claim, `{}`, is refused (exit 3, EXE-03), since every element has it |
| `count` | is a list where exactly `is` elements have every `where` value: `count: { $.items: { where: { state: done }, is: 2 } }`. It is for how many elements match a filter, so `is: 0` is refused (use `none`), and so is `where: {}` (use `length`) (exit 3, EXE-03) |

- `absent` on a path of two or more parts, in any driver's fact, passes only when the field just above the path is there and is an object without the last key, or a list too short for the last index. When that field is missing, or is another kind of value, the assertion fails as one that can't be judged, as a `none` on a missing list does: `absent: [$.body.data.password]` fails when the response has no `data`, or `data` is `null`, since a response that lost `data` would otherwise pass it, `absent: [$.body.error]` fails on a text body, which has no `$.body`, and `absent: [$.stdout_json.error]` fails when a command prints no JSON. Under `never` such a sample can't be judged, so the step fails. `absent` on a top-level field, such as `absent: [$.body]` or `absent: [$.error]`, passes whenever the fact lacks it. Features `matchers.absent_parent` (below `$.body`) and `matchers.absent_parent_facts` (every fact).
- A list a step says is empty, with `length` 0, `length: { at_most: 0 }` or `equal` to `[]`, has no element, so validation refuses (exit 3, EXE-03) a claim of the same step that needs one, naming both: an `any` or a `count` with `is` above 0 on the list, a matcher on a path through one of its elements, such as `equal: { $.body.data[0].id: a }`, and an `absent` whose parent is an element or below one, such as `absent: [$.body.data[0].secret]` beside `length: { $.body.data: 0 }`, which fails since `$.body.data[0]` is missing. Drop the `absent`, which the empty list already covers, and for the others drop whichever claim is wrong. `absent: [$.body.data[0]]` beside it can hold, since its parent is the list (feature `exe03.empty_list_claims`).
- `any`, `none` and `count` take a list of claims on one path, each judged as an assertion of its own, `claim[<n>]` in the report, so one step can count two kinds of element: `count: { $.items: [{ where: { state: done }, is: 2 }, { where: { state: failed }, is: 1 }] }`. A path can appear only once in a mapping, so this is the way to give it several claims.
- `contains` with a list judges each text as an assertion of its own, `claim[<n>]` in the report, so a failure names each text that's missing. An empty text, which every text contains, is refused alone or in a list, and so are an empty list and a repeated text (exit 3, EXE-03). Feature `matchers.contains_lists`. `validate` warns, without refusing, about a text of eight or more words of a sentence that isn't the whole sentence, such as `contains: "can't change what the app allows the user to"`, since a wrong word before or after it still passes: claim the whole sentence with `equal`, or use `matches` with what it must start and end with (EXE-19). A text that starts with a lower-case letter counts as part of a sentence even when it is a whole one, and a `contains` under `never` or in `retry.while` isn't judged.
- A [filter](#paths) picks exactly one element, so `contains` through one that picks several fails. To judge every element it picks, or one of them, say which: `{ each: <text or list> }` passes when the filter picks at least one element and each of them contains each text, and `{ some: <text or list> }` when, for each text, at least one of them does. A filter that picks none fails both, so neither passes on an empty list. A failed `each` names the first element that doesn't contain the text in `at`; a failed `some` gives the picked texts as `actual`. The path must hold a filter (exit 3, EXE-03), and `proctor diff` lists a change from the plain form to `each`, or from either to `some`, as `assertion_weakened` (feature `matchers.contains_each_some`):

  ```yaml
  contains:
    "$.json.messages[?@.role=='user'].content": { each: "${run.id}" }
    "$.json.messages[?@.role=='assistant'].content": { some: [digest, weekly] }
  ```

- `at_least` and `at_most` are inclusive and take a JSON number, or one `${name}` reference to a saved number (a whole `${row.<column>}` cell is the cell's number). The value at the path must be a JSON number, so text such as `"12"` fails as not a number. Validation refuses (exit 3, EXE-03) a bound that is neither, `at_least` above `at_most` on one path, and an `equal` number on that path outside them; a reference that holds no number at run time makes the step ERROR. Features `matchers.at_least` and `matchers.at_most`.
- `length` takes a whole number, or `at_least`, `at_most` or both, inclusive, each a whole number or one `${name}` reference to a saved one. Validation refuses (exit 3, EXE-03) another key, neither bound, `at_least` above `at_most`, and `at_least: 0` alone, which every list meets. Feature `matchers.length_bounds`.
- A claim of `any` and `none` maps relative paths to values, such as `"probes[0].probe": p1` or `headers.user-agent: [x/1]`, each read from one element. A claimed object or list is compared whole, as `equal` compares it, so `headers: { user-agent: [x/1] }` fails on an element whose headers have other keys; claim the key's path instead. A claim that is a value is `{ $: <value> }`, `$` being the element: `any: { $.tags: [blue, red] }` is two claims, some element is `blue` and some is `red`. Feature `matchers.value_claims`.
- A failed `equal` on a list, an object or a long or multi-line text, `unordered` and `matches` say where the value differs, in the assertion's [`differences`](reports.md): the first differing paths, a list's missing and unexpected elements, or the line and column where a pattern stops matching. A failed `any` names the closest element, the one with most of the claimed values, and the claim keys it differs at, and says in `differences` where its values differ (feature `report.claim_differences`). For a failed `equal` or `unordered`, the terminal and `--brief` print the two values, or, when one is too long to show whole, the first difference instead. A step's claims on `$.status` are judged and listed first, so the line that gives a failure's cause names the status of a refused request before what its body lacks.

Besides those, three matchers check text and change:

```yaml
expect:
  equal: { $.status: 200 }
  matches: { "$.headers.x-request-id[0]": "[0-9a-f]{16}", "$.body.order": "o-${run.id}-[0-9]+" }
  excludes: { "$.body_text": [/workspace, "https://", "@"] }
  differs: { "$.headers.x-request-id[0]": "${first_id}" }
```

- `matches` takes an RE2 pattern that must match the whole text, as if written `^(?:…)$`. Each `${...}` in it is replaced by its value as literal text, inserted as `(?:…)` with every metacharacter escaped, so it can't stand inside `[...]` or `\Q...\E` or right after a backslash (EXE-12): a saved `a.b+c` matches only `a.b+c`, and a `+` or `{2}` after the reference repeats the whole value. A saved secret inserted this way stays hidden in the output. Validation refuses (exit 3, EXE-12) an invalid pattern, one longer than 1 KiB as written, and one that matches empty text (`.*`, `[0-9]*`, `${id}?`), counting each reference as one character; a value that makes the pattern match empty text at run time makes the step ERROR. Match a literal `${` with `\$\{`. A JSON number is matched as the fact's JSON writes it, so `[0-9]{13}` checks a time sent as epoch milliseconds (`1795274282478`) and `1.50` or `1e3` is matched as that text. Any other value that isn't text fails. Feature `matchers.matches_references`.
- `excludes` takes one text or a list; the text at the path must contain none of them. On a list or an object, such as `$.attribute_keys` or a whole JSON `$.body`, no text, key or number in it, at any depth, may contain any of them, a number as the fact's JSON writes it: `excludes: { $.body: "${password}" }` checks that a response echoes the password nowhere. The message names the place that holds one. An empty list, and a list or object with no text, key or number, fail, since nothing could hold them; so do a missing path, `true`, `false` and `null`. An empty text, an empty list of texts to exclude and a repeated text are refused (EXE-12). Feature `matchers.excludes_values`.
- `differs` takes any value, usually a saved one; the value at the path must be present and not equal to it, compared as `equal` compares (`7` differs from `"7"`).
- A path whose value `equal` fixes takes no other matcher that the fixed value fails, which would make the step never pass (or leave a `never` step nothing to catch), or already meets, which would check nothing `equal` doesn't: validation refuses both, judging `differs`, `contains`, `matches`, `excludes`, `keys`, `length`, `unordered`, `at_least` and `at_most` on the value as a run would (EXE-03, feature `exe03.equal_pinned`). It leaves a claim alone when either value holds a `${...}` reference, a `contains` with `each` or `some`, a `matches` or `excludes` on a value that is or holds a number, since `equal` doesn't fix how a number is written (`3` and `3.0` are equal), and an `excludes` on a value that holds no text or key.

`proctor diff` lists a removed assertion as `assertion_removed`, and these changes as `assertion_weakened`: a `contains` text that no remaining text holds (`created` dropped from the list, `id=7` shortened to `id=`, or `v1.3.0` replaced by `v1.4.0`, since Proctor can't tell whether a new text matches more output), any change to a `matches` pattern (Proctor can't tell whether the new one accepts more), an `excludes` text that no remaining text rules out (`/workspace` to `/workspace/x`, or a text dropped from the list), any change to a `differs` value, a lower `at_least` or a higher `at_most`, a `length` that now lets through a length it refused (`3` became `{ at_least: 3 }`, a lower `at_least`, a higher or removed `at_most`), and any change to a bound written as a reference. An added `contains` text, a higher `at_least`, a lower `at_most`, a narrower `length` range and another exact `length` are listed with the other changes.

## Paths

A path is `$` followed by `.name`, `[index]`, quoted names and, in an expectation, a claim key and `save`, a negative index or a filter. A quoted name, `['…']` or `["…"]`, names a key a `.name` can't, such as one with a dot, a slash or a leading digit; inside it `\\`, `\'` and `\"` stand for a backslash and the quotes. Claim keys are relative to one element, so `['dev.x']` there means `$['dev.x']`:

```yaml
expect:
  equal:
    "$.body.labels['com.example-shop.environment']": shop-proctor
    '$["body"]["ports"]["8080/tcp"]': open
    "$.headers['x.trace']": [t1]
  none: { "$.body.items": { "['dev.x']": gone } }
save: { environment: "$.body.labels['com.example-shop.environment']" }
```

Inside a YAML flow mapping `{ }`, quote a path that holds `[`, as in `{ "$.rows[0].name": Ada }`: unquoted, `[` and `]` end the key there, and the YAML error (INT-15) says to quote it.

Without the brackets, `$.body.labels.com.example-shop.environment` reads three nested names. Proctor reads every path in one spelling (`$['body']['id']` is `$.body.id`, `[?@.id == "x"]` is `[?@.id=='x']`), in the drivers, the report and `proctor diff` too, and refuses a matcher that names one path twice in two spellings (EXE-13), in `expect`, each `expect_one_of` expectation, `retry.while`, invariants and fixture steps alike (feature `exe13.every_expectation`).

A negative index counts from the end of a list: `[-1]` is the last element, `[-2]` the one before it. A filter picks the one element of a list whose value at a path equals a value: `[?@.id=='c-${run.id}']`, where `@` is the element, followed by the path of one of its values (`@` alone for the element itself), `==`, and a quoted text, a number, `true`, `false` or `null`, compared as `equal` compares (`'7'` doesn't pick `7`). Comparisons joined by `&&` pick the one element that holds them all: `[?@.type=='action_result' && @.status=='completed']`. Each compares another path, and Proctor writes them in one order, sorted by path, so two orders are one path (EXE-13) (feature `paths.filter_conditions`). Every matcher can then check that element, and `save` can take a value from it:

```yaml
expect:
  equal: { "$.body.components[?@.id=='days-${run.id}'].state": degraded, "$.requests[-1].path": /tools/call }
  absent: ["$.body.components[?@.id=='days-${run.id}'].last_sample_at"]
  at_most: { "$.body.components[?@.id=='days-${run.id}'].stale_after_seconds": 5 }
save: { link: "$.messages[?@.body.to=='u-${run.id}@example.com'].body.link" }
```

- A filter's text can hold references, replaced at run time as in an expected value: a text that is one reference, such as `'${count}'`, compares as the saved value, with its type. It can't hold `${row.…}`, which can't be in a key (TBL-05). Pick by values only the wanted element has, which `${run.id}` usually gives, or by every value that tells it apart, joined by `&&`. `[*]`, `||`, a path compared twice and other operators are refused (exit 3, EXE-03, or EXE-02 in `save`); `any`, `none` and `count` claim things of some, no or a number of elements.
- A filter must pick exactly one element, except for a `contains` with [`each` or `some`](#matchers). When it picks none, or several, the assertion fails with a message that says how many of the list's elements it picked, and where, whatever the matcher: `equal`, `contains`, `matches`, `excludes`, `differs`, `at_least`, `at_most`, `keys`, `length`, `unordered`, `present`, `any`, `none` and `count` on a path through it fail, and so does `absent`, which can be judged only on the element the filter picks, as `present` is. A path that ends in a filter is the element: `present` of it checks that exactly one element matches, and `absent` of it is refused, since it would pass whenever no element matches; write `none: { "$.items": { id: x } }` for that (exit 3, EXE-03). `length` of it is refused too, since it would measure that one element, not count the matches: write `count: { "$.items": { where: { id: x }, is: 2 } }`. It is accepted when the filter reads the element by index, as `[?@[0]=='a']` does, so the element is a list, and on a path below the element, such as `$.items[?@.id=='a'].tags` (feature `exe03.length_of_element`). A `save` through a filter that picks none or several fails the step, as a missing value does. Under `never`, `absent` through a filter that picks none, and any claim through one that picks several, can't be judged, so the step fails; any other claim through a filter that picks none doesn't hold, as one on a missing path doesn't (feature `matchers.filter_unjudged`).
- A negative index past the start of the list is a missing path, as an index past its end is. On a list whose driver left elements out (`overflow: true`), a claim through a filter fails as a claim on that list does, since an element left out could match the filter too, unless it is `any`, `present` or `contains` with `some` and the filter picks an element that is there; so does a negative index, since the elements left out are at the end, so the last element there isn't the last one (feature `matchers.overflow_from_end`). A `save` through a negative index or a filter on such a list, or on a [cut list](#cut-text), fails the step for the same reason (feature `matchers.cut_from_end`). An `any`, a `present` or a `contains` with `some` that finds nothing on such a list, and a claim on an element past its end, fail as claims that can't be judged: what they look for may be among the elements left out, so under `never` they fail the step too (feature `matchers.unfound_unjudged`).
- The report's assertion keeps the path as written in `target` and gives the path the filter or negative index resolved to, such as `$.body.components[3].state`, in `at`. Redaction, the report's `redacted` and the messages read that path.
- `proctor diff` compares paths in their one spelling, so a changed filter, value or index is a different path: the old assertion is listed as `assertion_removed`, whether the new filter picks more elements, fewer or others, and the new one with the other changes.
- Features `paths.filters` and `paths.negative_indexes`.

## Cut text

The http driver keeps the first 64 KiB of a body that isn't JSON as `$.body_text` and says whether it cut it in `$.body_truncated` (the ws driver does the same for a refused handshake's body, cut at 1 KiB). `equal`, `contains`, `matches`, `excludes` and `differs` on a cut `$.body_text` fail, naming the cut and its size (`cut_at` in the report), and so does `save` from it; under `never` they fail the step instead of counting as not holding. `present` and `absent` still work (HTTP-13). The same rule holds for every text a driver marks as cut: any `<x>_text` beside `<x>_truncated: true`, such as the cli driver's `stdout_text` and `stderr_text` or a repository driver's `value_text`, and `text` or `html` beside `text_truncated: true` or `html_truncated: true`, such as a browser selector's, a desktop window's or a mail sim entry's. A claim on such a text fails rather than judge only its start. `contains` with `some` or `each` judges what it can: it can't be judged only when a cut text decides it.

A fake's `received` read marks an entry it cut short, such as one whose body passed 64 KiB, with `truncated: true` on the entry ([Reading what a fake received](drivers/fakes.md#reading-what-a-fake-received)). A part that was cut could change a claim on the whole entry or on a list holding it, so `none`, `count`, `unordered`, `equal`, `differs` and `excludes` on `$.entries` with a cut entry among its elements, or on a cut entry, fail as claims that can't be judged, naming the cut elements. Below a cut entry, `absent`, `none`, `count` and `unordered` fail the same way, and so do `equal`, `differs` and `excludes` on a list or object that holds a part marked cut, such as a message or attachment with `truncated: true` or a text with its `_truncated` mark, and on a list the driver marks as cut with `<list>_truncated: true` beside it, such as a ws session's `messages` with `messages_truncated`, or its elements through `[*]`, a filter or an index counted from the end (feature `matchers.cut_lists`). Every other matcher on an element of such a list fails too when the path counts from the end, since the last element kept isn't the last one, or goes through a filter, which could pick a part that was cut as well; only `present` of the element itself, such as `present: ["$.entries[0].messages[-1]"]`, is judged from the end, and `any`, `present` and `contains` with `some` through a filter. An `any` on `$.entries` whose claim counts from the end of such a list, or goes through a filter on it, can't be judged on that entry (feature `matchers.cut_from_end`). A claim on an element by an index counted from the start is judged. A filter on `$.entries`, or below a cut entry, whose comparison reads a field a cut element lost fails too, since which elements it picks can't be told. `any`, `present`, `length`, `$.count` and claims on the entry's fields that weren't cut are judged (feature `matchers.cut_records`), but an `any` that finds nothing where a cut part could match, and a claim on a field a cut entry doesn't hold, can't be (feature `matchers.unfound_unjudged`). Only a fake's read marks records this way: a `truncated` field in the application's own data, in any driver's fact or inside an entry the fake recorded whole, is data like any other.

The application's own data is never read as a driver's mark. Inside a value the driver's `fact_schema` declares as any value (`true`, or a schema with no type or other constraint), as a named field or as a list's `items`, such as an http response's `body`, a cli step's `stdout_json`, or a ws message's `json` in a fake's read, an `<x>_text` beside `<x>_truncated: true`, and a `truncated: true`, are data like any other, judged even inside an entry that was cut (feature `matchers.app_data_marks`). A driver without a `fact_schema` declares no such field, so every such pair in its fact counts as a cut.

## Saving part of a value

`save` keeps the whole value at a path, which can go through a [filter](#paths) to take a value from the one element that matches, once its step passes: a step that doesn't pass saves none of its values. To keep part of a text, give `from` and `capture`, a pattern with exactly one group; the group's first match is saved:

```yaml
save:
  box: $.body.id
  code: { from: $.body.url, capture: "[?&]code=([0-9a-f]+)" }
```

The pattern is RE2, searched anywhere in the text (anchor it with `^` and `$` if it must match all of it), at most 1 KiB, and can't hold `${...}`; write `(?:...)` for a group that isn't saved. Validation refuses (exit 3) a pattern that doesn't compile or has no group or more than one (EXE-02), and a mapping without `from`, with none of `capture`, `secret` and `credential_for`, with an empty `capture` or `credential_for` or with any other key. At run time a value that isn't text, a pattern that doesn't match and a group that matches empty text fail the step, as a missing value does; a cut text fails as above. When the whole value is redacted, the saved part is scrubbed too. Feature `save.capture`.

A value that must not appear in the output, such as a one-time code in a field the driver doesn't redact, takes `secret: true`, with or without `capture`: `code: { from: $.body.url, capture: "code=([0-9a-f]+)", secret: true }`. It is scrubbed like a credential, `[redacted]` in the terminal, the report and transcripts, wherever it appears, the request that later sends it included. Proctor captures it from each sample's fact before it judges the step, so it is hidden whatever the step's result: a step that fails, times out, runs out its `eventually` window or is interrupted hides what it captured, from every sample, in its own evidence too, as do the steps and scenarios after it (feature `save.secret_on_failure`). Only a step that passes saves it, so a later step that uses it after its step didn't pass is NOT_RUN `missing_saved_value`. On a step that didn't pass, each secret save adds a NOT_RUN `save` assertion saying that the text is hidden, or why there was nothing to hide, such as a capture pattern that doesn't match the text, without showing it. A secret value with text of fewer than 4 characters, or with no text or number, fails the step, since it couldn't be hidden; on a step that didn't pass, its `save` assertion says so, since that step's evidence then shows the text. Feature `save.secret`.

## Credentials a step obtains

A credential the application issues during a scenario, such as the access token a sign-in returns or an API key a create call returns, can authenticate the scenario's later steps. Declare an identity with `minted: true`, and save the credential with `secret: true` and `credential_for: <identity>`; every later step of the scenario with that identity sends it:

```yaml
# proctor/proctor.yaml
identities:
  anonymous: { type: none }
  new_user: { type: bearer, minted: true }
  new_key: { type: bearer, minted: true }
```

```yaml
steps:
  - id: sign-in
    do: http.request
    identity: anonymous
    with: { method: POST, path: /api/sessions, body: { email: "u-${run.id}@example.test" } }
    expect: { equal: { $.status: 201, $.body.token_type: Bearer } }
    waive: { EXE-07: the session it opens is what the next steps use }
    save:
      access: { from: $.body.access_token, secret: true, credential_for: new_user }
  - id: create-key
    do: http.request
    identity: new_user
    with: { method: POST, path: /api/keys, body: { name: "ci-${run.id}" } }
    expect: { equal: { $.status: 201 }, present: [$.body.id] }
    save:
      key: { from: $.body.key, secret: true, credential_for: new_key }
  - id: keys
    do: http.request
    identity: new_user
    with: { method: GET, path: /api/keys }
    expect: { equal: { $.status: 200, "$.body.keys[0].name": "ci-${run.id}" } }
  - id: data
    do: http.request
    identity: new_key
    with: { method: GET, path: /api/data }
    expect: { equal: { $.status: 200 }, present: [$.body.rows] }
```

- A minted identity's credential is sent as a bearer token, the way a bound identity's is: `Authorization: Bearer <value>` over http, and where a ws or browser step's `auth` puts it. An API key the application reads from another header is sent with the saved value in `headers`, such as `X-Api-Key: "${key}"`. The value is a secret save, so it is `[redacted]` wherever Proctor writes, as above, and the report's `action.credential_from` names the save the step's credential came from, never the value.
- It lasts for its scenario: its setup, steps and cleanup after the step that saves it, or for a table row, the row's steps and the table's cleanup after that row. Validation refuses (exit 3, AUTH-08) a step that uses a minted identity before a step of its scenario or row saves its credential, which includes one in another scenario or row; a `credential_for` without `secret: true`, naming an identity `proctor.yaml` doesn't declare or doesn't mark `minted`, or naming one the scenario already saves a credential for, since each minted identity has one source per scenario (declare a second one for a refreshed token); a minted identity, or a `credential_for`, in a table's `setup` or `teardown`, which run once for all its rows; a minted identity in an invariant, which runs outside every scenario, unless a fixture step saves its credential; `${<identity>.<key>}` for a minted identity, which has no binding values; and `minted` on a type other than `bearer`. `variants` and `accepted_variants` are refused on it (AUTH-06): to check that a revoked or expired credential is refused, revoke it and send it again, expecting 401 or 403. A binding that lists a minted identity is refused (exit 3, AUTH-08).
- At run time the save fails its step, which then saves nothing, when the value isn't text, holds a line break or another control character, or has fewer than 4 characters, or when a bound identity, a variant or another minted identity of the scenario already sends it (AUTH-03). A step that uses the identity after the saving step didn't pass is NOT_RUN `missing_saved_value`, cleanup included, and nothing is sent.
- The other rules stay as they are. A specification still can't set `Authorization` (AUTH-02). The step that obtains the credential is an act like any other and needs its state check (EXE-07). A minted credential doesn't count as a saved value in a step's inputs (FIX-05) and doesn't lift HTTP-09, since the user it signs in as may hold what earlier runs left; it adds no fixed targets (EXE-09). A handle opened with `as` keeps the credential it was opened with until the scenario ends. `identity_check` doesn't check a minted identity, whose credential doesn't exist before the first scenario (`NOT_RUN`, cause `minted`), so a scenario that must prove whose credential it holds asserts it, such as with `GET /api/me`.
- A [fixture](../guides/specifications.md#fixtures) step can save the credential instead, once per environment instance: every scenario, table setup and teardown, and invariant of the instance then sends it, and [`refresh`](../guides/specifications.md#refreshing-a-credential-before-it-expires) obtains a new one before it expires.
- `proctor diff` lists a step whose credential comes from elsewhere, such as from another save, another minted identity or the binding, and an identity that became minted or no longer is, as `credential_source_changed` (see [diff kinds](diff.md#proctor-diff-kinds)). Feature `identities.minted`.

## Values in YAML

A specification compares JSON values, so `validate` refuses a value or key that YAML reads as something JSON can't hold (exit 3, INT-15), in `with`, `expect`, a table's cells and everywhere else in a specification:

- an unquoted date or time, such as `2026-01-02`, which equals no JSON value: quote it, `"2026-01-02"`;
- a number a float can't hold exactly, such as `123456789012345678901234567890`, which would be compared or sent as another number: give a whole number up to 18446744073709551615 or a number of at most 15 digits, or quote it where text is meant;
- a key that isn't text, such as `1:`, since an object's keys are text: quote it, `"1":`.

## References and tables

- References: `${run.id}` (its form is in [The run id](#the-run-id)), `${uuid.<label>}` (a random UUID, [UUIDs](#uuids)), `${instance.index}` and `${instance.name}` (the [instance](../guides/environments.md#instance-names-and-folders)'s number and name, also in invariants and driver policies), `${instance.dir}` (its own folder, also in invariants and a cli command's `program`, `dir`, `args` and `fixed_env`), `${repeat.index}` (the number of a [repeated step](../guides/specifications.md#pacing-and-repeating-a-step)'s repetition, in its `with` and `expect`), `${<saved>}`, `${fixture.<name>}` (a value a [fixture](../guides/specifications.md#fixtures) step saved), `${<identity>.<key>}`, `${secret.<name>}` ([where](#where-a-secret-may-stand)), `${time.now}` and `${time.today}` ([times](#times)), `${hmac.sha256(...)}` ([signatures](#signatures)) and `${fill(N)}` (N `x` characters, only in an http request's body or headers, a `ws.connect`'s headers or a `ws.send`'s `json` or `text`, at most 16 MiB, a `browser.fill` value, at most 1 MiB, or the message a step sends on another official driver, up to the size that driver sends: a `kafka.produce`'s `key`, `value` and header values, a `rabbitmq.publish`'s `body` and header values, an `sqs.send`'s `body` and attribute values, a `grpc.call`'s `message`, `messages` and `metadata` values, a `lambda.invoke`'s `event`, and a `lambda.url`'s `headers`, `body` and `body_text` (feature `references.fill_messages`); a step whose `with`, once filled in, is larger than the driver protocol's 16 MiB message is ERROR `invalid_request`; the other official drivers and arguments refuse it, exit 3, HTTP-02). A `${` without its `}` is refused (exit 3, EXE-02). A reference that is a whole value, such as `"${count}"`, keeps its value's type, so a saved number is sent as a number; where the operation's `args_schema` takes only text at that place, such as a cli argument, a number or a boolean is sent as its text (feature `references.text_where_text`).
- A literal `${` is written `$${`: right before `{`, each `$$` stands for one `$`, and an odd `$` left over starts a reference. So `"--requirepass $${REDIS_PASSWORD}"` is the text `--requirepass ${REDIS_PASSWORD}`, `$$${id}` is `$` followed by the saved `id`, and `$$$${id}` is the text `$${id}`; a `$` or `$$` not right before `{` stays as written. It holds wherever Proctor replaces references: `with`, `expect` (in a `matches` pattern it gives RE2 the text `${`), [`expect_logs`](../guides/specifications.md#application-logs), cleanup, tables, invariants, driver policies and the `binding` templates. `proctor diff` compares the specifications as written, and the report shows each expected value as compared. In a driver policy Proctor fills in `${instance.name}` and `${instance.index}`, turns each `$${` into `${` and refuses any other reference (exit 3, ENV-01), so the driver reads plain text there: a cli command with the fixed `args: [-c, "echo $${HOME}"]` runs `echo ${HOME}`. A step's `with` reaches its driver as written when Proctor checks the step, and with every reference replaced when it runs, so each `$${` is read once. A target is compared with a policy's entries and with `relations` as the text it stands for, `$${` as `${` and each reference as `{}`. The official drivers read the escape; a repository driver that doesn't ([What a driver gets](driver-protocol.md#what-a-driver-gets)) may read `$${x}` in a step's `with` as a reference when it checks the step. Feature `references.escape`.
- Tables: the first column is the case id, every other column must be used by `identity`, `variant`, `with` or `expect` (of one of the steps, for a table with `steps`), `${row.<column>}` can't be in `do`, a key, another field of a step or the case id, a cell can't refer to another, and `${row.x}` inside longer text needs a single-value cell. A table has `do` and `expect` for rows of one step, or `steps` for rows of several ([Rows of several steps](../guides/specifications.md#rows-of-several-steps)). `setup` runs once, before the first row, `cleanup` after each row, where `${row.<column>}` can also be in `expect_one_of` and `retry`'s `while`, and `teardown` once, after the last row, without `${row...}` ([Setup, cleanup and teardown](../guides/specifications.md#setup-cleanup-and-teardown)).

Every table needs an `id`, as a scenario does (INT-02); its cases, the report and `--only` name it by that id.

### The run id

`${run.id}` is a value unique to each scenario in each run. It is the run's id (12 lower-case hex digits, the `Run ID:` that `proctor run` prints), a `-`, and the scenario's id as written, letter case kept: `3f9c0a1b2d4e-BAS-004`. A table's rows share one, made from its first row's id. Scenario ids are unique across the manifest, and none is `fixtures` in any letter case, the name the fixtures run under (INT-02), so no two scenarios or tables share one within a run, and none shares a fixture's. Each run, `--only` and `--rerun-failed` included, and each copy a `proctor mutate` run checks, the baseline and every mutant, draws a new run id; the instances of one run share its run id. A scenario in a file [placed on every instance](../guides/parallel-instances.md#keep-files-together-or-place-them-on-every-instance) runs on each, so its `${run.id}` adds an `i` and the instance's number in two digits to the run id, `3f9c0a1b2d4ei02-BAS-004` on instance 2, and is unique on each instance, as every other scenario's is. It has that form on any number of instances, one included, so its length doesn't change with the instance count, and an [approved transcript](../guides/approvals.md) of a response that counts it, such as a `Content-Length`, holds on one instance and on several (feature `run.id_fixed_width`); placing a file, or no longer placing it, changes the length by 3 characters. The run id always comes first, followed by a `-` or an `i`, so no scenario's id can make two run ids the same. What comes before the scenario's id holds only lower-case letters and digits, so `${run.id}` holds the scenario id's characters, lower-case letters, digits and `-` on any number of instances, and a `.` or `_` only when the scenario's id has one (feature `run.id_placed_letters`). It holds at most 144 characters; its exact form may change, so reach it only through `${run.id}`. Since the case is kept, a program that lower-cases what it is given, such as a file or folder name built from it, makes a name that a step spelling `${run.id}` won't find; a file system that ignores case, the default on macOS, hides the mismatch until the suite runs on Linux. Keep the case, or give such scenarios lower-case ids. A fixture's `${run.id}` is the run id, an `i`, the instance's number in two digits and `-fixtures`, `3f9c0a1b2d4ei01-fixtures`, on any number of instances, so what a [fixture](../guides/specifications.md#fixtures) writes is unique to the run and the instance, and has the same length on any number of instances.

### Times

`${time.now}` is the instant the scenario started, in UTC, and `${time.today}` that instant's date, from midnight UTC. Either takes one offset of whole seconds, minutes, hours or days, such as `${time.now-90s}`, `${time.now+15m}` or `${time.today-89d}` (`time.today` moves in whole days only), of at most 36,600 days, and a format after a `:`:

| Format | Example | Default for |
|---|---|---|
| `rfc3339` | `2026-11-29T14:03:07Z` | `time.now` |
| `rfc3339_ms` | `2026-11-29T14:03:07.123Z` | |
| `epoch` | `1795960987`, seconds | |
| `epoch_ms` | `1795960987123`, milliseconds | |
| `date` | `2026-11-29` | `time.today` |

So `${time.now-30s:epoch_ms}` is a time 30 seconds before the scenario started, in milliseconds, and `${time.today:epoch}` the start of its day. An `epoch` or `epoch_ms` reference that is a whole value is a JSON number. A time reference can stand wherever a saved value can, in `with`, expectations and cleanup's `retry`, but not in a driver policy (ENV-01). Validation refuses any other form (exit 3, EXE-02), and an identity named `time` (INT-12).

The instant is read once, when a scenario starts, before its setup, so every step of the scenario sees the same values and a value one step writes is the value a later step expects. A table's rows share their table's instant, as they share its `${run.id}`, and each environment invariant check reads its own. The report gives the instant as the scenario's `time_now` when one of its steps uses a time reference, and a transcript or approved log shows each time value as the reference that made it, such as `${time.today-89d}`, so it reads the same in every run. A time isn't unique to the run, so FIX-05 counts it as a fixed value. Proctor doesn't set the application's clock; [Dates and times](../guides/specifications.md#dates-and-times) shows how to check behaviour that depends on it. Feature `references.time`.

### UUIDs

`${uuid.<label>}` is a random version-4 UUID in lower case, such as `0b6f3c1e-8f2a-4d7b-9c41-5e2a7d9f1c08`, for an application that requires one, such as a worker that takes only a UUID as an event's id. The label starts with a letter or `_` and holds only letters, digits and `_`, and each label is its own value, so `${uuid.event}` and `${uuid.order}` differ. Proctor makes the value once per run of a scenario, before its setup, and it is the same in every step, expectation, cleanup step, `expect_logs` entry and `${hmac...}` part of that scenario that names the label, so a step can send it and a later step expect it. It can be a whole value or part of a text, such as `"urn:uuid:${uuid.event}"`. A [repeated step](../guides/specifications.md#pacing-and-repeating-a-step) sends the same value each time, so it can deliver one event twice; use `${repeat.index}` for a value that differs on each repetition.

Each run makes new values: every scenario run, a rerun, each instance a [placed](../guides/parallel-instances.md#keep-files-together-or-place-them-on-every-instance) scenario runs on, and each copy `proctor mutate` checks. In a table, a label that the table's `setup`, `teardown` or `expect_logs` uses is made once for the table and shared by its rows; every other label is made for each row, so rows that each send `${uuid.event}` send different events. The [fixtures](../guides/specifications.md#fixtures) make their own values, shared by every fixture step and kept when a credential is refreshed; a scenario's label of the same name is another value, so a fixture saves the value a scenario needs and the scenario reads it as `${fixture.<name>}`.

A UUID is made for this run alone, so it counts as `${run.id}` does: in a written value for FIX-05 ([Values an earlier run left](#values-an-earlier-run-left)), in a destructive act's target for EXE-09, and wherever an official driver asks for `${run.id}` or a saved value, such as a `redis.keys` match (REDIS-01) or an `otel` filter (OTEL-01). An invariant, which belongs to no scenario, can't use one (exit 3, INV-01). `${uuid}` alone is a saved value named `uuid`, and any other form starting `uuid.`, such as `${uuid.}` or `${uuid.a.b}`, is refused (exit 3, EXE-02), as an identity named `uuid` is (INT-12). The report shows each value where it was sent and expected; a transcript or approved log shows it as the reference that made it, such as `${uuid.event}`, so it reads the same in every run. Feature `references.uuid`.

### Signatures

`${hmac.sha256(secret.<name>, <part>, ...)}` is the HMAC-SHA256, in lower-case hex, of its parts joined without a separator, keyed by the text of a declared secret. `hmac.sha512` uses SHA-512, and `:base64` after the `)` gives standard base64 instead of hex. A part is one of:

- a text in double quotes, which can't hold `"` or `}`, such as `"."`;
- `with.<argument>`: the text of one of the step's own arguments, with its references replaced and before any escaping, such as `with.body_text` or `with.headers.X-Timestamp`;
- a reference without its `${` and `}`, such as `time.now:epoch`, `run.id` or a saved value; a secret, `${fill(N)}`, `${row...}` and another signature can't be parts.

A webhook signed the way Stripe signs one, over its timestamp and its exact body:

```yaml
- id: deliver
  do: http.request
  identity: anonymous
  with:
    method: POST
    path: /v1/billing/webhook
    headers:
      Stripe-Signature: 't=${time.now:epoch},v1=${hmac.sha256(secret.webhook_key, time.now:epoch, ".", with.body_text)}'
    body_text: '{"id":"evt_${run.id}","type":"invoice.paid"}'
  expect: { equal: { $.status: 200, $.body.received: true } }
# ... and a later step that reads what the event changed (EXE-07)
```

The `with.body_text` part signs the text the http driver sends as it is; a JSON `body` is serialized by the driver, so sign a `body_text` instead. GitHub's `X-Hub-Signature-256` is `sha256=${hmac.sha256(secret.<name>, with.body_text)}`. Proctor computes a signature just before the step is sent, so the key reaches no driver, and hides the signature like a secret in the terminal, the report and transcripts (`[redacted]`), though it isn't searched for in telemetry or the application's log. A signature may stand only in `with`. Validation refuses (exit 3) a malformed signature, a key that isn't `secret.<name>` and a `with.<argument>` that the step's `with` doesn't hold as text, or that holds a signature itself (EXE-02), and a secret `proctor.yaml` doesn't declare (AUTH-07). The key is the secret's text as it is: a scheme that signs with a decoded key, such as base64 after a prefix, needs the decoded key as the secret. Feature `references.hmac`.

### Where a secret may stand

`${secret.<name>}` may stand only:

- in `with`, at an argument the operation takes a secret in, whose driver gets the value in the clear: an `http.request`'s and an `http.burst`'s `headers`, `header_lines`, `body` and `body_text`, a burst's `copies`, an `http.open`'s and a `ws.connect`'s `headers`, a `ws.send`'s `json` and `text`, a `browser.fill`'s `value`, a `desktop.type`'s and a `desktop.set_clipboard`'s `text`, a `grpc.call`'s `metadata`, `message` and `messages`, a `kafka.produce`'s `value` and `headers`, a `lambda.invoke`'s `event`, a `lambda.url`'s `headers`, `body` and `body_text`, an `mcp.connect`'s `headers`, an `mcp.call_tool`'s `arguments`, an `mcp.request`'s `params`, a `rabbitmq.publish`'s `body` and `properties.headers`, a `totp.code`'s `seed` and `uri`, and each argument a repository driver lists in its operation's `secret_args` ([Repository drivers](driver-protocol.md#operations)), with what lies below it;
- as the key of a [signature](#signatures), in any argument;
- in `excludes` and `differs`, which check that a value doesn't hold the secret or isn't it, such as `excludes: { $.item.api_key: "${secret.provider_key}" }` to check that a stored key isn't kept in the clear (feature `references.secret_matchers`).

Validation refuses it anywhere else, a key of `with` included (exit 3, AUTH-07, or the driver's own rule where the driver refuses it first, such as HTTP-02 or CLI-03), and a secret `proctor.yaml` doesn't declare (AUTH-07). Its value is hidden wherever Proctor writes ([Security model](../security-model.md#what-proctor-enforces)), in the expectations that name it too. Feature `drivers.secret_args`.

## Reads tied to the act

A later read of what an act changed, on the same target, a related one or through a relation, counts as the act's state check (EXE-07) only when it is tied to the act, so that what an earlier run left can't pass it. It is tied when at least one of these holds:

- its `with`, or the `with` of the step that opened the handle it reads on, or its expectations (paths, values, claims, texts and bounds) refer to `${run.id}`, a `${uuid.<label>}`, any saved value, or an identity value, `${<identity>.<value>}`, that the act's target as written or the data it sends holds, such as `${alice.id}` in both `PUT /v1/preferences/${alice.id}` and the read's key;
- it expects a text the act sends as data (an http `body` or `body_text`, a cli command's `args` or `stdin`, or for a driver that names no data the act's whole `with`) the way FIX-05 matches one, or in a `none` claim, but whole: an `equal` value, an `unordered` member, a value in an `any`, `none` or `count` claim, a `contains` text that is all of it, or a `matches` pattern whose literal text holds all of it, such as `^note-abc123$` for `note-abc123`. A `contains` text or a pattern that holds only part of it, such as `contains: "e"` or `matches: ".*e.*"`, ties the read only when FIX-05 accepts it because an earlier identical read before the act expected something else there ([Values an earlier run left](#values-an-earlier-run-left)): what an earlier run left holds that part as easily, and a FIX-05 waiver vouches for the value, not for a read that checks only part of it (feature `exe07.whole_value_ties`); or as one whole line of an expected text, such as `"boom\n"` for a command that printed `boom`; or that text is one of the read's own inputs, or a `/` segment of its path;
- it expects a number, boolean or `null` the act sends under a key at a path or claim key with the same last name, such as `dark_mode: true` sent and `$.body.settings.dark_mode: true` expected;
- it reads on a handle the act opened, such as `cli.output` after the `cli.start` that opened it;
- it reads what has arrived on a handle that a step of the scenario opened at or before the act, such as `ws.messages` after a `ws.send` on a socket the scenario connected, or `kafka.messages` on a subscription it opened before a produce: an operation whose driver says it `accumulates` ([Operations](driver-protocol.md#operations)), whose fact holds only what arrived after the handle opened, which an earlier run's data didn't (feature `exe07.handle_ties`). What arrives can still be another scenario's, another run's or what the source sends as the handle opens, such as a topic other runs write to or a socket that replays recent messages, so claim what tells this act's answer apart where the source is shared or replays, as FIX-05 asks for a value the act writes;
- before the act, an earlier step of the scenario without `never` made the same read, the same `do`, `on` and `with`, and expected something the later read doesn't: another value in an `equal` or `length` on the same path, or an `any` claim with the same keys and another value; or one of the two says a thing isn't there and the other that it is, in either order, so the read finds something the act made or no longer finds what it removed (feature `exe07.absence_ties`):
  - `absent` of a path, and any other matcher on that path or below it, such as `present`, `equal` or `matches`, since each fails when the path is missing;
  - an empty list, `length` 0, `length: { at_most: 0 }`, `equal` to `[]` or an empty `unordered`, and a list that holds an element: `length` 1 or more, `length: { at_least: 1 }` or more, `equal` to or `unordered` of a list that isn't empty, an `any` claim, a `count` whose `is` is 1 or more, or any matcher but `absent` on a path through an element, such as `$.body.items[0].name` or `$.body.items[?@.id=='a'].state`;
  - a `none` claim, and an `any` claim or a `count` `where` on the same list that holds each of its keys with the same value, so an element the one requires is one the other forbids: `none: { $.body.items: { name: widget } }` before the act and `any: { $.body.items: { name: widget, kind: tool } }` after it.

  The two claims must be on the same path, written in any spelling of it; a claim on another path, or an `any` with another value, such as `none` of `widget` before and `any` of `gadget` after, doesn't tie the read.

A read with only literal inputs and claims that any earlier run's data meets, such as `GET /api/items` expecting `$.status: 200` and `absent: [$.body.error]`, or `length: { at_least: 1 }`, isn't tied, and EXE-07 names it under `not counted`. This holds for an act the application is expected to refuse too: [Checking that a refused act changed nothing](../guides/specifications.md#checking-that-a-refused-act-changed-nothing) shows how to tie its read. Feature `exe07.tied_reads`.

## State checks across drivers

Every driver reports what a step reads or changes, and on one driver a read counts after an act only when their targets relate: http and ws compare paths as above (`ws.send` and `ws.messages` take their connection's path, `http.frames` its stream's), dynamodb compares table aliases, sqs queue aliases, mysql and postgres read `<connection>/<object>` and sqlite `<database>/<object>` for each declared table or view the query names, and cassandra `<connection>/<table>` ([Database targets](drivers/databases.md#database-targets)), mongodb reads `collection/<connection>/<collection>`, a fake reports its mode's targets ([Faults and answers](drivers/fakes.md#faults-and-answers)): in modes `http` and `ws` it reads, fails, answers and scripts `routes/<id>` (a read without an exact `$.route` in `where` reads `routes`), in mode `grpc` it reads and fails `methods/<package.Service/Method>` (`methods` without an exact `$.method`), in mode `oidc` it reads and logs in on `clients/<id>` (`clients` without an exact `$.client`), in mode `mail` it reads `smtp` (its `email` and `refusal` entries) or `imap`, fails `smtp/<stage>` or `imap/commands/<command>` and seeds `imap/users/<user>/<folder>`, and in modes `ses`, `custom` and `spy` it reads `sent`, `messages` and `execs`, otel reads `spans` or `logs`, docker reads `container/<name>`, `network/<name>`, `volume/<name>` or `containers`, `networks`, `volumes`, redis reads `key/<key>` (its key or match with each `${...}` as `{}`) and, on `redis.messages`, its subscription's `channel/<channel>` and `pattern/<pattern>` (`redis.subscribe` never counts as a state check), kafka produces to and, on `kafka.messages`, reads its subscription's `topic/<topic>` (`kafka.subscribe` never counts as a state check), and `kafka.group_offsets` reads `group/<group>` and shows `topic/<topic>` for each of its topics, rabbitmq publishes to `exchange/<exchange>/<routing key>` or, through the default exchange, `queue/<queue>`, `rabbitmq.messages` reads its subscription's `exchange/<exchange>/<routing key>`, or `exchange/<exchange>` for a key holding `*` or `#`, and `queue/<queue>` too for the firehose's `deliver.<queue>` (`rabbitmq.subscribe` never counts as a state check), and `rabbitmq.queue` reads `queue/<queue>`, cli reports its command's `targets`, or `command/<name>` for an observe command without them, grpc its method's `targets`, or `method/<service>/<method>` for an observe method without them, fs reads `root/<root>`, lambda invokes `function/<alias>` and a `lambda.url` reaches `function/<alias><path>`, mcp reads `tools` (`mcp.list_tools`), `resources` (`mcp.list_resources` and `mcp.read_resource`) or `prompts` (`mcp.list_prompts`), an `mcp.request` of a read the driver knows, such as `prompts/get`, the target of its list (`ping` reads none), and an `mcp.call_tool` or a declared `mcp.request` method reports its policy `targets`, or `tool/<name>` or `method/<method>` without them (`mcp.connect` reports `session` and never needs a state check), desktop's `desktop.keys` and `desktop.type` act on `display`, or `display/window/<alias>` with a `window` (`desktop.keys` with a window on `display/clipboard` and `display/primary` too), `desktop.audio` acts on `display`, `desktop.window` and `desktop.text` read `display/window/<alias>`, and `desktop.clipboard` reads and `desktop.set_clipboard` changes `display/clipboard`, or `display/primary` for the primary selection, and browser acts on `page/<path>` of its `browser.open` (`browser.fill`, `browser.click`, `browser.navigate`, `browser.authenticator` and `browser.clock` take their handle's), while `browser.page`, `browser.credentials` and `browser.storage` never count as a state check. A read of what has arrived on a handle, such as `ws.messages` or `http.frames`, counts only for an act at or after the step that opened the handle, since it can't see what arrived before: connect before the act it checks. A read on a handle whose opening operation starts what sends to it, as `cli.start` starts a program (`starts_source`), counts for an act before the opening step too, since everything on the handle comes after that act, from something that started in the state it left; a program that prints only what arrives after it starts, such as `tail -n0 -f`, can't show an earlier act, so an expectation that only claims absence on its output proves nothing about it (feature `exe07.started_handle`). A read on another driver counts only when `proctor.yaml` declares that the act shows there (INT-20):

```yaml
# proctor/proctor.yaml
relations:
  - act: { driver: http, target: "/v1/messages/preferences/{}" }
    shows:
      - { driver: dynamodb, target: preferences }
  - act: { driver: sqs, target: outbox }
    shows:
      - { driver: mail, target: sent }
```

Declare a relation only when the application's code shows that the act changes what the read reads. EXE-07's message names the relation that would make a refused read on another driver count. Each `{}` in a relation's target matches any text within one `/` segment, `{}` included, so `"/v1/things/{}"` names the act on `/v1/things/{}` and on `/v1/things/t1`, and `"tools/{}"` names `tools/{}_echo`; a read counts when its target is a `shows` target or lies below one by whole segments, so `{ driver: payments, target: routes }` covers a fake's `received` of `routes/charge`. A relation must name targets that steps report, and every `shows` entry must be used by an act and a later read, or by a destructive act and an earlier read that [guards](#guards-across-drivers) it, in some scenario, or `validate` and `run` fail with exit 3; quote a target holding `{}`. `proctor diff` lists each added `shows` entry as a `state_check_declared` weakening.

A second driver of the same official program, or the same `program`, that reaches the same application takes the first one's policy with `policy_from: http` instead of its own `policy` (INT-18), so the two lists can't drift apart, and a read on either can be the state check of a write on the other.

### Guards across drivers

A relation also lets a read on its `shows` driver guard a destructive act on a fixed target (EXE-09), under a narrower match than a state check's, since the read must look at the very thing the act destroys:

- the relation's `act` names one of the act's exact targets, its arguments included, with each reference written `{}` ([`exact_targets`](driver-protocol.md#what-validate-answers)), and not a target above it. A cli command with `targets: [config]` and no step arguments acts on `config`; one that takes a folder as its argument, such as `args: [cache]`, acts on `data/cache` when its target is `data`, which a relation names as `data/cache` or `"data/{}"`. A relation on `data` alone is the state check of each of these acts, and the guard of none;
- one of the read's targets is a `shows` target itself, not one below it;
- the read comes earlier, as on one driver: it has at least one expectation and an outcome its driver counts as reading state, and isn't a refused credential variant.

```yaml
# proctor/proctor.yaml
relations:
  - act: { driver: cli, target: config }
    shows:
      - { driver: files, target: root/data }
```

```yaml
- id: before
  do: files.tree
  with: { root: data, path: config }
  expect:
    equal: { $.exists: true }
    any: { $.entries: { path: settings.json, type: file } }
- id: remove
  do: cli.run
  with: { command: remove-config }
  expect:
    equal: { $.exit_code: 0 }
- id: after
  do: files.tree
  with: { root: data, path: config }
  expect:
    equal: { $.exists: false }
```

Here `remove-config`, a destructive command with `targets: [config]` that removes the folder `config` in the fs root `data`, is guarded by the read before it, and the read after it is its state check. The fs driver reports only its root, `root/data`, not the path it reads, so validation can't tell a read of `config` from a read of another folder in the root: read the folder the act removes, as here. A cleanup act a relation guards is sent after a failure as any guarded act is ([Cleanup](../guides/specifications.md#cleanup)), and EXE-09's message suggests the relation that would make a refused read on another driver count. Feature `exe09.relation_guard`.
