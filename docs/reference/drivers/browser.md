# Browser checks

The `browser` driver checks a page the way a user sees it, in headless Chrome or Chromium driven over the DevTools protocol. It uses a Chrome or Chromium on `PATH` or in the usual places (`/Applications/Google Chrome.app` on macOS, `/usr/bin/google-chrome` or `/usr/bin/chromium` on Linux), the binding's `chrome_path`, or the browser at the binding's `remote_url`, a DevTools address such as `http://chrome:9222` in the compose file. Declare it as `web: { official: browser }`, and give it `base_url` (and optionally `ready_path`) in the binding:

- `browser.open` (with `as`): `path`, `query`, `auth` (`header`, the default, as `Authorization`, `header:<name>` or `cookie:<name>`), `clock` (`install`); fact `url`, `status`, `title`. `browser.fill` (with `on`): `selector`, `value`; fact `filled`. `browser.click` (with `on`): `selector`, `wait_for` (a selector, or a path starting with `/`); fact `url`, `title`, `navigated`, `status`, `wait_for_met` (with `wait_for`). `browser.hover` (with `on`): `selector`; fact `hovered`. `browser.page` (with `on`): `selectors` and `counts`, together at most 100 names (`^[a-z][a-z0-9_]{0,62}$`) of selectors; fact `url`, `title`, `selectors.<name>` (`count`, 0 or 1, `text`, `text_truncated`, `visible`, `attributes`), `counts.<name>`, `console_errors` (`source` `console`, `exception` or `log`, `text`, `url`), `failed_requests` (`url`, `method`, `type`, `status`, 0 when none, `error`, `blocked`), `overflow`, `overflow_reason`. `browser.navigate` (with `on`): `path` and `query`, or `reload: true`; fact `url`, `status`, `title`. `browser.authenticator` (with `on`): `transport`, `resident_key`, `user_verification`, `user_verified`, `presence`, `credential` (`user_handle`, `rp_id`); fact those settings and `credential_id`. `browser.credentials` (with `on`): fact `count`, `credentials` (`credential_id`, `rp_id`, `resident`, `sign_count`, `user_handle`, `user_handle_text`, `user_name`, `user_display_name`). `browser.storage` (with `on`): fact `origin`, `local_storage`, `session_storage`, `cookies` (`name`, `domain`, `path`, `secure`, `http_only`, `same_site`, `expires`, `session`, `partitioned`). `browser.clock` (with `on`): `advance` or `set`; fact `now`, `fired`. Binding `base_url`, `chrome_path` or `remote_url`, `ready_path`; policy `origins` and `sim_target` ([Simulators standing in for the application](fakes.md#simulators-standing-in-for-the-application)). See [Browser checks](browser.md).

```yaml
steps:
  - id: open
    do: web.open
    identity: anonymous
    as: page
    with: { path: /signup }
    expect: { equal: { $.status: 200, $.title: Sign up } }
  - id: name
    do: web.fill
    on: page
    with: { selector: "#name", value: "Ada ${run.id}" }
    expect: { equal: { $.filled: true } }
  - id: submit
    do: web.click
    on: page
    with: { selector: "button[type=submit]", wait_for: "#thanks" }
    expect: { equal: { $.wait_for_met: true, $.navigated: true, $.status: 200 } }
  - id: saved
    do: db.query
    with: { connection: app, query: "select count(*) as n from users where name = $1", args: ["Ada ${run.id}"] }
    expect: { equal: { "$.rows[0].n": 1 } }
  - id: thanks
    do: web.page
    on: page
    with: { selectors: { thanks: "#thanks" } }
    expect: { equal: { $.selectors.thanks.text: "Thanks, Ada ${run.id}", $.selectors.thanks.visible: true } }
```

- `browser.open`, `browser.fill`, `browser.click` and `browser.hover` act on `page/<path>`, the path `open` was given (`page/signup` above, with `{}` for a `${...}`). `open`, `fill` and `hover` change nothing on the server, so they need no state check and refuse an EXE-07 waiver (EXE-07). A `click` does need one: `browser.page` reads the browser, not the application, so it never counts as a state check, and a click's state check is a read on another driver through a relation, such as `{ act: { driver: web, target: page/signup }, shows: [{ driver: db, target: app }] }`, or an EXE-07 waiver with the reason, for a click that changes nothing on the server. TIME-14 applies to `browser.page` (see [Streams](apis.md#streams)).
- Each `open` gets its own tab in its own browser context, so handles share no cookies or storage. An identity's credential goes to `base_url`'s origin only: in the `Authorization` header by default (`Bearer <token>`), or `auth: header:<name>` or `auth: cookie:<name>` (an HTTP-only cookie for `base_url`'s host, which a browser sends to every port of that host). A bad `path` or query name is refused (BROWSER-01), and so is a bad `auth` or one without an identity (BROWSER-02).
- `fill` waits until its selector picks one visible element ([One element per selector](#one-element-per-selector)), clears it and types the value as text input, then fires `change`; a select or a date, time, color or range input gets the value set directly, with `input` and `change`. It clears and sets a value through the element's own value setter, as a user's edit would, so a field a framework such as React controls takes the new value; a second `fill` of a field replaces what the first typed. It refuses buttons, checkboxes, radios and file inputs (click those), and a value over 1 MiB or with a control character other than a tab or a line break (BROWSER-05). `filled` says whether the field then holds exactly the value. `${secret.<name>}` and `${fill(N)}` may be used in a `fill` value, and nowhere else in a browser step's `with` (HTTP-02).
- `hover` waits until its selector picks one visible element that stays in place, as `click` does, scrolls it into view and moves the pointer to its center without pressing anything, so a menu or tooltip that opens under the pointer opens (feature `browser.hover`). The pointer stays there until the next `hover` or `click`; read what it opened with `browser.page`. `hovered` says whether the browser counts the pointer as over the element, which is false when another element covers it, so expect it to be `true`.
- `click` waits until its selector picks one visible element, then until that element stays in place over three animation frames, so it doesn't miss a button in a panel that is still sliding in (feature `browser.waits_until_still`), and clicks its center. `wait_for` waits for a CSS selector to be visible, or, starting with `/`, for the page's path under `base_url` to be that path. A selector already visible before the click is met at once. A path the page is already on is met only once the page has navigated, to a new document or through its history, and is back on it, so a round trip such as a sign-in redirect that ends where it started isn't met before it begins.
- A click with `wait_for` must expect `$.wait_for_met: true` in `expect.equal`, and only such a click may claim it (BROWSER-04, which also refuses an empty or bad `wait_for`). A `fill`'s, a `hover`'s or a click's waits end 1 s before the step's timeout, or a fifth of the timeout before it when that is shorter, to leave time to answer; when `wait_for` isn't met by then, the answer has `wait_for_met: false` and the step FAILs, so a defect that keeps an element or a page from appearing fails the scenario, and kills a mutant, instead of being ERROR. To check that something doesn't appear, read it with `browser.page` and `never`. A click or `fill` whose own element never becomes visible is ERROR `timeout`, a click or `hover` whose element never stops moving is too, and so is a page that doesn't finish loading. Without `wait_for`, a click that starts loading a page waits for that load. `navigated` says whether the main frame loaded a new document, and `status` is that document's status. A link the server answers with 204 or 205, or with a download, which the driver refuses, loads none: the page stays, `navigated` is false and there is no `status`.
- Each answer's response excerpt shows the page as it was: its URL, title, the first 1 KiB of its visible text with runs of white space folded, and the number of console errors and failed requests with the last of each. An ERROR because an element never became visible or went away carries the same in its message, with the text cut at 300 bytes. The driver hides the step's credential in both, and the run scrubs every secret it knows from the report.
- The page may load only `base_url`'s origin and the policy's `origins` (`policy: { origins: [https://cdn.example.com] }`; a bad or repeated one exits 3, BROWSER-06). Every other request, a WebSocket and a new window included, is blocked and listed in `failed_requests` with `blocked: true`. A launched browser reaches the network only through the driver's network gate, which refuses other hosts and ports; a page that doesn't load through it is ERROR `unreachable`, with a message saying what the gate refused or couldn't connect to. With `remote_url` the requests are stopped in the browser, and a WebSocket to another origin can't be stopped, so it is listed with `blocked: false`.
- `localhost`, and a name ending in `.localhost`, works as `base_url`'s host or an origin's, as WebAuthn and other secure-context checks over plain HTTP need: a launched browser's gate connects to it on `127.0.0.1`, then `::1`. It is still another origin than `http://127.0.0.1` on the same port, as in the browser, so list both when the page uses both. Downloads are refused, and dialogs are dismissed (an alert or a beforeunload is accepted).
- `failed_requests` also lists requests that answered 4xx or 5xx, or failed (the browser's own `/favicon.ico` request is left out). `console_errors` lists `console.error` and failed `console.assert` calls, uncaught exceptions and the browser's error messages, such as a CORS refusal. Both grow for the life of the handle and keep the first 1,000 entries.
- `text` is the element's visible text (`innerText`), cut at 64 KiB with `text_truncated: true`, and a claim on a cut `text` fails (HTTP-13); an attribute value is cut at 4 KiB. A step names at most 100 selectors under `selectors` and `counts` together, each name matching `^[a-z][a-z0-9_]{0,62}$` (BROWSER-03). A cut, or a list past 1,000 entries, sets `overflow` with `overflow_reason`.
- Every page is 1280 by 800 CSS pixels at a device scale factor of 1, in a launched browser and a `remote_url` one alike, so an application shows the same layout in both.
- Readiness waits until the browser has started or answers at `remote_url`, opens and closes one page to check that it can (once for each browser it starts or connects to), and then GETs `ready_path` when one is set. A page left open by a step that failed is closed in the background, so the step's answer isn't held up.
- Each ready attempt answers within 3 s, but starting the browser and opening that first page carry on between attempts instead of starting over, so on a slow or heavily loaded machine they have all of `--ready-timeout` to finish. Until the page opens, the attempt says how long it has been opening and, when an earlier try failed, why; a failed try starts again on the next attempt.
- A launched browser runs headless with a new profile, a folder `proctor-browser-profile-*` in `TMPDIR` (when `TMPDIR` is longer than 50 characters, Chrome's own temporary files go in that folder too, since Chrome can't start with its socket at a long path), and in the driver's process group, which Proctor kills when the driver ends (on Unix), so no browser outlives the run. When the driver shuts down, it closes the browser, kills it if it hasn't exited within about a second, and removes the profile, all within the 2 s Proctor waits for a driver to exit. A keeper, a copy of the driver that only waits (`proctor-driver-browser -profile-keeper <folder>` in `ps`), removes the profile once the driver has ended, however it ends, such as when Proctor kills it, trying for up to 10 s. With `remote_url`, the driver opens and closes its own browser contexts and leaves the browser running; point it at a browser kept for testing, never at one with your own profile.

## Role and text selectors

Every place that takes a selector, `fill`'s, `click`'s and `hover`'s `selector`, `click`'s `wait_for` and `page`'s `selectors`, takes a CSS selector or one of these (feature `browser.role_text_selectors`):

- `role=<role>` matches elements by their ARIA role, as the browser's accessibility tree computes it, explicit or implicit: `role=button` matches a `<button>`, an `<input type=submit>` and a `<div role="button">`. `role=<role>[name="<name>"]` also needs that accessible name, from `aria-label`, `aria-labelledby`, a `<label>` or the element's text, with runs of white space folded and the case kept, such as `role=button[name="Log out"]` or `role=textbox[name="Email"]`. Write a `"` or `\` in the name as `\"` or `\\`. The role is in lower case, and nothing but `[name="..."]` may follow it. Elements the accessibility tree leaves out, such as hidden ones and those under `aria-hidden="true"`, don't match, and shadow DOM is searched.
- `text=<text>` matches the innermost visible elements whose visible text (`innerText`, white space folded) contains the text, in any case; `text="<text>"` matches only text that equals it exactly. `text=saved` matches a `<p>Draft saved at 10:02</p>`, `text="Save draft"` only an element whose whole text is `Save draft`. Hidden elements, and text inside shadow DOM, an `<input>`'s value or a `<script>`, don't match.

A malformed role or text selector, such as `role=Button` or `text=` with nothing after it, is refused (BROWSER-03, BROWSER-04 for `wait_for`). Each of them, like a CSS selector, must pick one element ([One element per selector](#one-element-per-selector)).

```yaml
# ... a step that opened the page with as: page
- id: log-out
  do: web.click
  on: page
  with: { selector: 'role=button[name="Log out"]', wait_for: 'text="Signed out"' }
  waive: { EXE-07: signing out is checked by the next request }
  expect: { equal: { $.wait_for_met: true } }
```

## One element per selector

A browser step never chooses among several elements for you. `fill`'s, `click`'s and `hover`'s `selector`, `click`'s `wait_for` and each of `page`'s `selectors` must match exactly one element when the step acts or reads, so a page that gains a second match, such as a new button with the same name earlier in the page, makes the step ERROR instead of acting on, or reading, the wrong one (feature `browser.strict_selectors`):

- A selector that matches several elements is ERROR `query_error` at once, without waiting. The message says how many matched and shows the first three, each with its tag, `id`, classes and visible text, or its `aria-label`, `placeholder`, `name` or `title` when it has no text, and `(hidden)` when it isn't visible, with the step's credential hidden. A CSS selector counts hidden matches too; `role=` and `text=` match only what the accessibility tree or the visible text shows.
- `<selector> >> nth=<index>` picks one of several matches: 0 is the first in document order (in the accessibility tree's order for `role=`), 1 the second and -1 the last, from -9999 to 9999, as in `li >> nth=0`, `role=button[name="Save"] >> nth=-1` or `text=Remove >> nth=2`. Only `nth=` may follow `>>`, at the end (BROWSER-03, BROWSER-04 for `wait_for`); write text that holds `>>` as `text="..."`.
- The waits stay as they were: a `fill`, `click`, `hover` or `wait_for` whose selector matches nothing yet, or whose element isn't visible yet, waits for it, and so does an `nth` past the matches. When it never comes, a `fill`, `click` or `hover` is ERROR `timeout`, with a message saying whether nothing matched, `nth` picked nothing or the element stayed hidden, and a `wait_for` answers `wait_for_met: false`.
- Each of `page`'s `selectors` reads one element: `count` is 1 when the selector picks its element and 0 when it picks none, and `text`, `visible` and `attributes` are that element's. To count a list, or to check that every match is gone, name the selector under `counts` instead: it counts every match, never reads one, and takes no `nth` (BROWSER-03). Under `eventually`, a sample in which one of `selectors` matches several elements ends the step ERROR, as any driver error does.

```yaml
# ... a step that opened the page with as: page
- id: cart
  do: web.page
  on: page
  with:
    selectors: { total: "#total", newest: "tbody tr >> nth=-1" }
    counts: { rows: "tbody tr", errors: ".error" }
  expect: { equal: { $.counts.rows: 3, $.counts.errors: 0, $.selectors.total.text: "Total: 30", $.selectors.newest.text: "Socks 10" } }
```

## Navigating a handle

`browser.navigate` loads another page in the same handle, so the page keeps its cookies, local and session storage, its virtual authenticator and its fake clock, which a second `open`, a new browser context, loses (feature `browser.navigate`). `path` and `query` follow the rules of `open`'s, so the page stays under `base_url` (BROWSER-01), and `reload: true` loads the current page again. It takes exactly one of `path` and `reload` (BROWSER-01), and answers as `open` does once the page has loaded; an address that the page being left, or a frame, changes in place meanwhile, as `history.replaceState` does, doesn't end the wait. Like `open`, it changes nothing on the server, so it needs no state check and refuses an EXE-07 waiver (EXE-07); the identity's credential stays as `open` set it.

## Passkeys

Without an authenticator, a page's `navigator.credentials.create` or `get` waits for a user who never comes. `browser.authenticator` adds a virtual authenticator to the handle's page, which answers WebAuthn registrations and sign-ins at once (feature `browser.authenticator`):

- `transport` is `internal`, the default, `usb`, `nfc`, `ble` or `hybrid`. `resident_key` (discoverable credentials), `user_verification` (the authenticator can verify its user), `user_verified` (verification succeeds) and `presence` (the user is taken to touch it at once) each default to `true`. `user_verified: false` makes a sign-in that needs verification fail, and `presence: false` makes every ceremony wait for a touch that never comes, as a user who walks away does.
- `credential: { user_handle: <text> }` puts a discoverable credential in it first, with a new random key, for the relying party `rp_id`, by default `base_url`'s host; `user_handle` is at most 64 bytes, and the credential needs `resident_key: true` (BROWSER-07). The answer's `credential_id` is its ID in base64url. The application has never seen the key, so the credential is for checking what the page does with a passkey its server doesn't know.
- A handle has at most one authenticator; a second `browser.authenticator` on it is ERROR `invalid_request`. The authenticator lasts as long as the handle, across `navigate` and reloads. Add it before the step that makes the page ask: a page that asks as it loads, such as conditional mediation for autofill, asks again after `navigate` with `reload: true`.
- `browser.credentials` reads the credentials it holds, never their private keys: `credential_id` and `user_handle` in base64url, `user_handle_text` when the handle is UTF-8 text, `rp_id`, `resident`, `sign_count`, which grows with each sign-in, and `user_name` and `user_display_name` when the browser gives them. On a handle without an authenticator it is ERROR `invalid_request`.
- `browser.authenticator` changes nothing on the server, so it needs no state check and refuses an EXE-07 waiver (EXE-07). Like `browser.page`, `browser.credentials` reads the browser, so it never counts as a state check.

```yaml
# ... a step that opened the page with as: page, signed in as ada-${run.id}
- id: authenticator
  do: web.authenticator
  on: page
  expect: { equal: { $.transport: internal, $.user_verified: true } }
- id: register
  do: web.click
  on: page
  with: { selector: 'role=button[name="Add a passkey"]', wait_for: 'text=Passkey added' }
  expect: { equal: { $.wait_for_met: true } }
- id: in-the-authenticator
  do: web.credentials
  on: page
  expect: { equal: { $.count: 1, "$.credentials[0].rp_id": localhost } }
- id: on-the-server
  do: db.query
  with: { connection: app, query: "select count(*) as n from passkeys where rp_id = 'localhost' and user_name = $1", args: ["ada-${run.id}"] }
  expect: { equal: { "$.rows[0].n": 1 } }
```

## Storage and cookies

`browser.storage` reads what the handle's page keeps in the browser (feature `browser.storage`): `origin`, the current page's origin, `local_storage` and `session_storage`, each an object of that origin's keys and their values, and `cookies`, every cookie the handle holds, sorted by domain, path and name, with `name`, `domain`, `path`, `secure`, `http_only`, `session`, `partitioned`, and, when set, `same_site` (`Strict`, `Lax` or `None`) and `expires` (RFC 3339, in UTC). A cookie's value is never read, so `excludes: { $.local_storage: "${secret.password}" }` and `equal: { "$.cookies[?@.name=='session'].http_only": true }` check how the page keeps data without exposing it.

- After every read, Proctor searches `local_storage` and `session_storage`, keys included, for every credential and secret it knows, as for [telemetry](telemetry.md): one there FAILs the step with reason `secret_in_storage`, since every script the page runs can read it. The driver also hides the step's credential in the values, as in page text.
- Local and session storage together are read up to 8 MiB, and cookies up to 1,000; past either, the step is ERROR `unreadable_response`.
- `browser.storage` reads the browser, so it never counts as a state check.

## Fake clock

`clock: install` on `browser.open` replaces the page's clock before any of its scripts runs, so a timer of minutes or hours, such as a silent token refresh 13 minutes after sign-in, can be reached without waiting (feature `browser.clock`). `Date`, `Date.now()`, `performance.now()`, `setTimeout`, `setInterval` and their `clear` functions then follow the fake clock, which runs at real speed from the real time until moved. `browser.clock` moves it on the handle:

- `advance: <duration>`, such as `13m` or `1h30m`, more than 0 and at most 8784h, moves the clock forward and runs, in order, each timer that comes due, once: an interval runs once and then keeps its period from the new time. The answer's `fired` counts them.
- `set: <time>`, an RFC 3339 time such as `2030-01-01T00:00:00Z`, makes `Date` read that time from now on, forward or back, and runs no timer; a timer keeps the delay it has left.
- `now` is the page's `Date` afterwards, RFC 3339 in UTC with milliseconds. Exactly one of `advance` and `set` is given, a duration or time it can't read is refused (BROWSER-08), and `browser.clock` on a handle opened without `clock: install` is ERROR `invalid_request`.
- The clock covers the page and its same-origin frames, and keeps its time across `navigate` and reloads; a new page starts its timers afresh. It doesn't cover workers, `requestAnimationFrame`, CSS animations, other origins' frames or the server, which keep real time, so what a fired timer starts, such as a request, runs at real speed: read its effect with `eventually`.
- A timer the clock fires may change state on the server, as a token refresh does, so `browser.clock`, like `click`, needs a state check or an EXE-07 waiver.

```yaml
- id: open
  do: web.open
  identity: anonymous
  as: page
  with: { path: /, clock: install }
  expect: { equal: { $.status: 200 } }
- id: thirteen-minutes-later
  do: web.clock
  on: page
  with: { advance: 13m }
  waive: { EXE-07: "the refreshed token lives only in the page, which the next step reads" }
  expect: { at_least: { $.fired: 1 } }
- id: refreshed
  do: web.page
  on: page
  with: { selectors: { toast: 'text="Session refreshed"' } }
  eventually: { within: 5s, every: 100ms }
  expect: { equal: { $.selectors.toast.count: 1 } }
```

## Browser screenshots

`proctor run --browser-screenshots <folder>` saves a PNG of the page when a browser step on a page fails or errors (feature `run.browser_screenshots`), so you can see what the page showed. It is off by default.

- A step on a page is one with `on`, or a `browser.open` with `as` whose page loaded; an `open` that is ERROR has no page. After the step's result is known, Proctor asks the driver for the page's 1280 by 800 viewport as the step left it, and writes it to `<folder>/<run id>-<scenario>[-<case>][-<phase>]-<step>.png` (the phase when it isn't `steps`, `fixtures` for a fixture; `-2`, `-3` and on when the name is taken), with mode 0600.
- The step's `evidence.screenshot` in the report holds the file's path, and the terminal prints it on a `screenshot:` line under the step. When no screenshot could be taken, such as when the driver had stopped, `evidence.screenshot_error` says why; either way the step's result stays as it was.
- The folder must be outside the repository and another repository's protected paths ([Output folders](../cli.md#output-folders)), a real folder of your own that no other user can read or write; it is created with mode 0700 when its parent exists. It works in every local run, with `--instances` or `--reuse-instance` too. An authoritative run and its rehearsal refuse it (MODE-08).
- A screenshot isn't redacted: it shows whatever the page showed, including values the run typed, such as a `${secret...}` in a `fill`, and the application's data ([What Proctor doesn't guarantee](../../security-model.md#what-it-doesnt-guarantee)). Keep the folder to yourself and delete it when you are done.
