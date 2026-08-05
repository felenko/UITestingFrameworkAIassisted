# 03 — `TestSession.yaml` Format Specification

This is the file the Test Runner is fed (`TestSessionCases.yaml`). It is designed to be **read
top-to-bottom like a document**: a stakeholder should understand *what is being tested* from the
human-readable parts alone, while the runner uses the machine sections to actually execute.

> **Design principle — two faces, one source of truth.** Every step carries a `human` section
> (plain English) *and* a `machine` section (commands). The test case ends with a `validation`
> whose human description is paired with its machine equivalent, the `assert` section. The human
> and machine views live side by side so they cannot drift apart.

### Shape of a test case at a glance

```
testCase
├─ steps[]                 # ordered actions
│   ├─ human:   "..."      # what this step does, in plain English
│   └─ machine: [ ... ]    # the command(s) the runner executes
└─ validation              # how we decide pass/fail
    ├─ human:  "..."       # the acceptance criteria, in plain English
    └─ assert: [ ... ]     # machine equivalent: AI yes/no checks
```

---

## 1. Top-level structure

```yaml
version: 1                     # schema version (required)

session:                       # who/what is under test + global settings
  name: ...
  description: ...
  application: { ... }
  database: { ... }            # optional: direct SQL connection for query_sql/execute_sql/assert_sql
  ai: { ... }
  settings: { ... }

variables: { ... }             # optional: reusable values, interpolated as ${name}

testCases:                     # ordered list of scenarios
  - id: ...
    name: ...
    description: ...
    tags: [ ... ]
    setup:      [ ...steps... ]  # optional, runs before steps
    steps:      [ ...steps... ]  # the scenario (each step: human + machine)
    validation: { ... }          # how pass/fail is decided (human + assert)
    teardown:   [ ...steps... ]  # optional, always runs (legacy; prefer cleanup)
    cleanup:    [ ...steps... ]  # optional, always runs after teardown; restores UI state
```

---

## 2. `session`

```yaml
session:
  name: "Notepad smoke test"
  description: >
    Verifies that Notepad launches, accepts typed text, and can save a file.

  application:
    path: "C:\\Windows\\System32\\notepad.exe"  # executable to launch
    args: []                                     # command-line arguments
    workingDir: "C:\\temp"                       # optional working directory
    startupTimeout: 10s                          # max wait for readiness
    readyWhen:                                   # how we know the app is ready
      window: { title: "Untitled - Notepad" }    #   a matching window appeared
    shutdown: graceful                           # graceful | force | leaveOpen

  ai:
    provider: claude          # claude | codex | cursor
    model: default            # optional, provider-specific
    timeout: 30s              # per-question hard timeout
    retries: 1                # transient-failure retries
    samples: 1                # >1 enables majority-vote for flaky models

  settings:
    outDir: "./test-results"  # base output dir (a timestamped subfolder is created)
    defaultStepTimeout: 15s
    failFast: false           # stop session at first failed case
    screenshotOnFailure: true # always capture screen when a step fails
    windowMatch: title        # default window match strategy: title | process | class
    coordinateSpace: window   # default relativeTo for targets: window | screen
    dpiAware: true

    # --- self-correcting actuation (see 02 §3.5) ---
    autoSettle: true          # wait for visual stability before each action; auto-verify clicks
    settleTimeout: 5s         # max wait for readiness / verify
    settleInterval: 250ms     # poll / stability sampling interval
    defaultActionRetries: 2   # re-attempts of an action when verify fails
    aiEscalation: true        # on exhausted retries, ask the AI to diagnose what's blocking

    # --- input integrity (guard against accidental user interaction) ---
    focusGuard: true          # before each input action, make the bound window foreground and
                              # detect physical user input during the action; re-assert + retry
    forceTopmost: true        # keep the bound window above non-topmost windows so nothing occludes it
```

> **Input integrity.** The runner **always** binds and activates the correct window before
> every `mouse_click` and keyboard action (`type_text`, `key_press`, …), including modals
> owned by the app under test. `focusGuard` (default `true`) adds an extra layer: it watches
> for physical user intervention during the action and re-asserts the target as the foreground
> window before every mouse/keyboard action and watches for *physical* user input during the
> action, re-asserting and retrying when a person interferes; `forceTopmost` (default `true`) pins
> the bound window above non-topmost windows so a stray window can't occlude a click. Disable both
> for **modal-heavy flows that manage focus themselves** (explicit `focus_window` steps plus owned
> dialogs such as a "Logon failed" message box): the guard can otherwise fail to foreground the
> parent window while its own modal child holds the foreground.

### Auto-recorded: `estimatedDuration` (session) / `lastDuration` (test case)

```yaml
session:
  estimatedDuration: 2m14s   # auto-written after the last full, uninterrupted run
testCases:
  - id: TC-001
    lastDuration: 8.2s       # auto-written after the last full, uninterrupted run
```

These two fields are **written by the runner, not authored by hand**. After a run that covers
every test case in the session and isn't cancelled or stopped early (e.g. by `failFast`), the
runner records the actual wall-clock time back into the file — `estimatedDuration` for the whole
session, `lastDuration` per case (§3). The GUI shows this as the "Estimated" time next to the
live elapsed timer before/during the next run.

Selecting only a subset of cases never touches these fields — a partial run can't say how long
the *whole* session takes. Its ETA is a heuristic instead: a selected case with a recorded
`lastDuration` uses that verbatim; a case never timed individually gets a share of
`estimatedDuration`'s unaccounted remainder, weighted by the sum of its steps' `timeout` values
(or `defaultStepTimeout` where unset).

### Field reference — `application`

| Field | Required | Description |
| --- | --- | --- |
| `path` | yes | Executable to launch. |
| `args` | no | List of CLI arguments. |
| `workingDir` | no | Working directory for the process. |
| `startupTimeout` | no | Max time to wait for `readyWhen` (default `10s`). |
| `readyWhen` | no | Readiness condition: a `window` match, a fixed `delay`, or `forAI` question. |
| `shutdown` | no | `graceful` (close window then kill if needed), `force` (kill), `leaveOpen`. |

### Field reference — `ai`

| Field | Required | Description |
| --- | --- | --- |
| `provider` | no | `claude` \| `codex` \| `cursor`. Default `claude`. |
| `model` | no | Provider-specific model selector. |
| `timeout` | no | Per-question timeout. Default `30s`. |
| `retries` | no | Retries on transient CLI/network failure. Default `1`. |
| `samples` | no | If `>1`, ask N times and take the majority verdict. Default `1`. |

### Field reference — `database`

Optional direct SQL connection used by the `query_sql`, `execute_sql`, and `assert_sql`
commands (§5) for deterministic backend checks alongside the UI-driven ones — e.g.
confirming a value typed into the UI was actually persisted, without relying on the AI
to read it back off a search screen.

```yaml
session:
  database:
    driver: mssql                    # currently only mssql
    server: "${dbServer}"            # host, host:port, or host\instance
    database: "VisualCasino"
    user: "${sqlUser}"
    password: "${sqlPass}"
    encrypt: disable                 # disable (default) | false | true | mandatory
```

| Field | Required | Description |
| --- | --- | --- |
| `driver` | no | Only `mssql` is supported. Default `mssql`. |
| `server` | yes | Host, `host:port`, or `host\instance` (e.g. `localhost\sqlexpress`). |
| `database` | no | Database name to connect to. |
| `user` / `password` | no | SQL login credentials. Prefer `${var}` referencing `variables:` or `credentials.yaml` over inline values. |
| `encrypt` | no | `disable` (default), `false`, `true`, or `mandatory`. Defaults to `disable` since most test targets are a local/LAN SQL Server without a configured TLS certificate. |
| `trustServerCertificate` | no | Skip TLS certificate validation. Defaults to `true` whenever `encrypt` is not `disable`. |
| `timeout` | no | Connection timeout (default `15s`). |

The connection is opened lazily on the first `query_sql`/`execute_sql`/`assert_sql` command
and reused for the rest of the run.

### Session lifecycle hooks — `setup` / `beforeEach` / `afterEach`

Steps that run **outside any single test case**, to bootstrap or restore shared
state. They live directly under `session:` (siblings of `settings`).

```yaml
session:
  # ...application / ai / settings...

  setup:                       # runs ONCE, after the app is ready, before any case
    - human: "..."
      machine: [ ... ]

  beforeEach:                  # runs before EVERY test case (before its own setup)
    - human: "Pin the main window to the calibration geometry"
      machine:
        - action: focus_window
          target: { window: "MyApp", exact: true }
        - action: move_window
          target: { window: "MyApp", exact: true }
          x: 0
          y: 0
        - action: resize_window
          target: { window: "MyApp", exact: true }
          width: 1920
          height: 1023

  afterEach:                   # runs after EVERY test case (after its teardown)
    - human: "..."
      machine: [ ... ]
```

| Hook | When | Failure behaviour |
| --- | --- | --- |
| `session.setup` | Once, after the app is ready, before the first case. | **Best-effort:** step failures are logged, never abort the run. |
| `session.beforeEach` | Before every test case (ahead of the case's own `setup`). | **Best-effort:** logged; never changes a case verdict. |
| `session.afterEach` | After every test case (after its `teardown`). | **Best-effort:** logged; never changes a case verdict. |

> **Why best-effort?** Hooks bootstrap state and may legitimately no-op — e.g. a
> geometry-pinning `beforeEach` that targets the main shell window will simply do
> nothing during the login cases (before that window exists). Pair it with
> `target: { ..., exact: true }` (see §6) so it never acts on the wrong window.
>
> **Geometry & coordinates.** With `coordinateSpace: window`, pixel coordinates
> are relative to the window's top-left, so only the window **size** must match
> what the coordinates were captured at. A `beforeEach` that `resize_window`s the
> shell to the capture size (and `move_window`s it fully on-screen) keeps brittle
> pixel coordinates valid regardless of how/where the app launches.

### Case-failure recovery — `recoverOnCaseFailure` / `recoverSteps`

When a case fails, the runner can eliminate dirty UI state by killing the app,
relaunching, restoring session state, and retrying the case **once**:

```yaml
session:
  settings:
    recoverOnCaseFailure: true   # default false

  recoverSteps:                  # strict; runs after relaunch, before beforeEach
    - human: "Log in after clean restart"
      machine:
        - action: focus_window
          target: { window: "Please Login" }
        # ... credential entry, wait for main shell ...
```

| Piece | When | Failure behaviour |
| --- | --- | --- |
| `settings.recoverOnCaseFailure` | After a failed case (before recording the verdict). | Off by default. Ignored with `--no-app-launch`. |
| `session.recoverSteps` | After kill-and-relaunch, before `beforeEach` on the recovery retry. | **Strict:** recovery aborts; the original case failure is kept. May be empty (relaunch + `beforeEach` only). |

Recovery runs **instead of** per-case `retries` when enabled. Use `recoverSteps` to
re-establish logged-in state; pair with a geometry-pinning `beforeEach` so pixel
coordinates stay valid on the retry.

---

## 3. Test case

```yaml
testCases:
  - id: TC-001                 # stable, unique identifier
    name: "User can type and see text"
    description: >
      A short paragraph describing the scenario and its acceptance criteria,
      written for a human reviewer.
    tags: [smoke, editor]      # used by --filter
    failFast: false            # optional per-case override
    retries: 0                 # optional per-case retry of the whole case

    setup:    []               # optional pre-steps (same shape as steps)
    steps:                     # required: the ordered human+machine steps
      - human: "Focus the editor and type 'Hello'"
        machine:
          - action: focus_window
            target: { window: "Untitled - Notepad" }
          - action: type_text
            text: "Hello"
    validation:                # required: how pass/fail is decided
      human: "The text 'Hello' is visible in the editor and no error is shown."
      assert:
        - action: assert_ai
          question: "Does the editor contain the text 'Hello'?"
          target: { window: "Untitled - Notepad" }
          expect: yes
    teardown: []               # optional (legacy; prefer cleanup)
    cleanup:  []               # optional state restoration (always runs, even on failure)
```

| Field | Required | Description |
| --- | --- | --- |
| `id` | yes | Unique, stable ID (e.g. `TC-001`). |
| `name` | yes | Short human title. |
| `description` | no | Longer plain-English explanation / acceptance criteria. |
| `folder` | no | Optional `/`-separated group path (e.g. `"Auth/Login"`) for organizing large suites. Purely organizational metadata: the runner ignores it, but the GUI renders cases as a collapsible folder tree. |
| `tags` | no | Labels for filtering. |
| `setup` / `teardown` / `cleanup` | no | Step lists; `teardown` and `cleanup` always run, even after failure. Prefer `cleanup` for dismissing modals and resetting UI state. |
| `steps` | yes | The ordered steps that make up the scenario (each has `human` + `machine`). |
| `validation` | yes | The pass/fail decision: a `human` description + a machine `assert` list. |
| `lastDuration` | no | Auto-recorded by the runner after the last full, uninterrupted run — see §2 "Auto-recorded" above. Never set by hand. |

---

## 4. Step — the two-faced unit (`human` + `machine`)

Every step has a **`human`** section (plain English) and a **`machine`** section (the command(s)
the runner executes). The `machine` section may be a **single command** or a **list of commands**
that together accomplish the human-described step.

```yaml
# Single machine command
- human: "Type the word 'Hello' into the editor"
  machine:
    action: type_text
    text: "Hello"

# Multiple machine commands for one human step
- human: "Open the File menu and choose Save"
  machine:
    - action: mouse_click
      target: { x: 24, y: 40 }      # File menu
    - action: mouse_click
      target: { x: 60, y: 120 }     # Save item

# Optional per-step controls live alongside human/machine
- human: "Type the greeting"
  machine:
    action: type_text
    text: "${greeting}"
  timeout: 10s
  retries: 0
  continueOnFailure: false
```

### Step fields

| Field | Required | Description |
| --- | --- | --- |
| `human` | yes | Plain-English intent — the readable layer reviewers approve. |
| `machine` | yes | One command (mapping) **or** a list of commands the runner executes. |
| `timeout` | no | Overrides `defaultStepTimeout` for this step. |
| `retries` | no | Re-run the step before failing. |
| `continueOnFailure` | no | If true, a failed step does not abort the case. |

Each command inside `machine` is `{ action: <name>, ...args }` drawn from the
[command catalog](02-test-runner-spec.md#3-command-catalog).

> **Readability rule:** `human` should read like a line from a manual test plan ("Click Save").
> `machine` is the mechanical translation. Reviewers read `human`; the runner runs `machine`.

---

## 4a. Validation — the `assert` section

The test case ends with a **`validation`**: a human statement of the acceptance criteria and its
machine equivalent, the **`assert`** list. Every entry in `assert` is an observation command
(usually `assert_ai`) that yields pass/fail.

```yaml
validation:
  human: >
    The greeting is visible in the editor and no error dialog is shown.
  assert:
    - id: greeting-visible                         # optional stable id (keys the baseline)
      human: "Greeting is visible"                 # optional per-assert label
      action: assert_ai
      question: "Does the editor contain 'Hello, world!'?"
      target: { window: "Untitled - Notepad" }
      expect: yes
      baseline: "baselines/TC-001/greeting.png"    # optional "what should be" reference image
    - human: "No error dialog"
      action: assert_ai
      question: "Is any error dialog or red error message visible on screen?"
      target: screen
      expect: no
```

| Field | Required | Description |
| --- | --- | --- |
| `human` | yes | The acceptance criteria in plain English. |
| `assert` | yes | Ordered list of assertion commands. |

Per-assert entry fields:

| Field | Required | Description |
| --- | --- | --- |
| `action` | yes | Usually `assert_ai` (also `read_text_ai`). |
| `question` | yes (for `assert_ai`) | The yes/no question posed to the AI. |
| `target` | no | What to capture (defaults to whole screen). |
| `expect` | no | `yes` (default) or `no`. |
| `id` | no | Stable id; keys this assertion's approved baseline at `baselines/<case-id>/<id>.png`. |
| `human` | no | Short label shown on the assertion card in the report. |
| `baseline` | no | Path to the **expected ("what should be")** reference image (see below). |
| `timeout` / `retries` / `provider` | no | Per-assert overrides. |

**Pass/fail rule:** the case **passes** only if **every** entry in `assert` passes. A failed
assert fails the case.

**Expected vs actual:** the runner always captures the **actual** screenshot when evaluating an
assert. The **expected** image is resolved as `baseline:` → an approved image in `baselines/` →
(first run) the captured actual as an unverified *candidate*. Both appear side by side in
[`report.html`](05-report-spec.md). The AI still decides pass/fail; the images are for human
review. See [05 — Report Spec](05-report-spec.md).

> Validation runs after `steps` complete. Use `setup`/`steps` to *act*, and `validation.assert`
> to *check*. (You may still place mid-scenario `assert_ai` commands inside a step's `machine`
> list when a check must happen partway through — but the case verdict is decided by
> `validation.assert`.)

---

## 5. Action arguments by command

> Full semantics are in [02 — Test Runner Spec §3](02-test-runner-spec.md#3-command-catalog).
> This section shows the YAML shape of each command's arguments **as it appears inside a
> `machine` list** (or inside `assert` for observation commands).

### Mouse

```yaml
- human: "Move the pointer to the Save toolbar button"
  machine:
    action: mouse_move
    target: { x: 412, y: 88 }

- human: "Click the Save toolbar button"
  machine:
    action: mouse_click
    target: { x: 412, y: 88 }
    button: left          # left | right | middle  (default left)
    count: 1              # 2 = double-click

- human: "Drag the slider from left to right"
  machine:
    action: mouse_drag
    from: { x: 100, y: 300 }
    to:   { x: 400, y: 300 }

- human: "Scroll the document down"
  machine:
    action: mouse_scroll
    target: { window: "Untitled - Notepad" }
    dy: 5                 # positive = down
```

### Keyboard

```yaml
- human: "Type a greeting"
  machine:
    action: type_text
    text: "Hello, world!"

- human: "Save with Ctrl+S"
  machine:
    action: key_press
    keys: "Ctrl+S"

- human: "Select all then delete"
  machine:
    action: key_press
    keys: ["Ctrl+A", "Delete"]   # sequence
```

### Application & window

```yaml
- human: "Bring the editor window to the front"
  machine:
    action: focus_window
    target: { window: "Untitled - Notepad" }

- human: "Wait for the splash screen to disappear"
  machine:
    action: wait
    ms: 2000

- human: "Wait until the main grid has finished loading"
  machine:
    action: wait
    forAI:
      question: "Has the data grid finished loading (no spinner visible)?"
      target: { window: "MyApp" }
      pollEvery: 1s
      timeout: 30s
```

### Observation & assertions

Observation commands appear either inside a step's `machine` list (mid-scenario checks) or, more
commonly, inside the case's `validation.assert` list.

```yaml
# screenshot inside a step's machine list (capture for the record):
- human: "Capture the whole screen for the record"
  machine:
    action: screenshot
    target: screen
    save: "after-login.png"

# assertions inside validation.assert (decide pass/fail):
validation:
  human: "The greeting is shown and no error dialog appears."
  assert:
    - human: "Greeting visible"
      action: assert_ai
      question: "Does the editor area contain the text 'Hello, world!'?"
      target: { window: "Untitled - Notepad" }
      expect: yes            # yes (default) | no

    - human: "No error dialog"
      action: assert_ai
      question: "Is an error dialog or red error message visible anywhere on screen?"
      target: screen
      expect: no             # passes when the AI answers 'no'

# read_text_ai can run in a step's machine list to capture a value for later asserts:
- human: "Read the displayed account balance"
  machine:
    action: read_text_ai
    question: "What numeric balance is shown in the top-right corner? Reply with digits only."
    target: { rect: { x: 900, y: 0, width: 380, height: 80 }, relativeTo: screen }
    store: balance           # later steps/asserts can use ${balance}
```

---

### Synchronization fields (per command)

Any actuation command may add `waitBefore`, `verify`, and `actionRetries` to make it
self-correcting (full semantics in [02 §3.5](02-test-runner-spec.md#35-synchronization--self-correction-closed-loop-actions)):

```yaml
- human: "Open the File menu, waiting until it's actually shown"
  machine:
    action: mouse_click
    target: { x: 24, y: 40 }
    waitBefore: { stable: true }          # don't click while the UI is animating
    verify:     { changed: true }         # re-click if the menu didn't open
    actionRetries: 3

- human: "Type the filename once the Save dialog is up"
  machine:
    action: type_text
    text: "report.txt"
    waitBefore: { window: { title: "Save As" } }   # wait for the dialog before typing
```

### Element targeting: `uia` and `find`

Mouse/keyboard commands can locate their target at run time instead of using a pixel point
(full semantics in [02 §3.6](02-test-runner-spec.md#36-find--ai-element-location-with-self-healing-locators-phase-3)):

```yaml
# Deterministic: resolve a control via the UI Automation tree.
- human: "Open the Search view"
  machine:
    action: mouse_click
    target: { window: "MyApp" }
    uia: { automationId: "Nav_Search" }      # automationId | name | controlType

# By description: cached locator first; on a miss the AI locates it on screen,
# and the harvested UIA selector is cached in <session>.locators.yaml so the
# next run resolves deterministically (self-healing locators).
- human: "Click the Save button"
  machine:
    action: mouse_click
    target: { window: "MyApp" }
    find: "the Save button in the toolbar"

# Both: uia is tried first; find heals it if the selector ever goes stale.
- human: "Click the Save button"
  machine:
    action: mouse_click
    target: { window: "MyApp" }
    uia: { name: "Save" }
    find: "the Save button in the toolbar"
```

Harvested locators start as unapproved candidates; review them with
`uitest locators <session.yaml>` (`--approve`, `--approve-all`, `--rm`). Commit the
`.locators.yaml` next to the session so locator churn is visible in version control.

### Scripting: `execute_script`

Runs a PowerShell, `cmd`, or Python script — inline or from an external file — and can
capture its stdout into a variable via `store:`. Every variable currently in the bag
(session `variables:`, `credentials.yaml`, and anything already `store:`d) is passed to
the child process as `UITEST_VAR_<name>` environment variables, so scripts can read
credentials without them appearing in argv or process listings.

```yaml
# Inline PowerShell, capturing stdout into a variable:
- human: "Generate a unique order id"
  machine:
    action: execute_script
    interpreter: powershell        # powershell (default) | cmd | python
    script: |
      $id = [guid]::NewGuid().ToString().Substring(0,8)
      Write-Output $id
    store: orderId

# ...used later as:
- human: "Type the generated order id"
  machine:
    action: type_text
    text: "${orderId}"

# Inline Python:
- human: "Compute a checksum"
  machine:
    action: execute_script
    interpreter: python
    script: |
      import hashlib
      print(hashlib.sha256(b"${orderId}").hexdigest()[:8])
    store: checksum

# External script file with arguments (interpreter inferred from the extension):
- human: "Seed the test database"
  machine:
    action: execute_script
    path: "scripts/seed-db.ps1"
    args: ["${dbServer}", "${orderId}"]
    workingDir: "scripts"
    timeout: 60s
    ignoreExitCode: false           # default: a non-zero exit fails the step
    hideWindow: false               # default: interpreter console stays visible
```

`script` and `path` are mutually exclusive — exactly one is required. `timeout` defaults
to 30s. Set `ignoreExitCode: true` when a script's exit code is informational only (its
stdout is still captured via `store:` either way). Set `hideWindow: true` to suppress the
interpreter's console window (e.g. a long-running or noisy script you don't need to watch);
it defaults to `false` since scripts sometimes expect to be visible or interacted with.

### Database: `query_sql`, `execute_sql`, `assert_sql`

Run SQL directly against `session.database` (see §2 above) instead of relying on the AI to
read a value back off the UI. `params:` binds values as **named SQL parameters** (never
string-concatenated into the query text), so test values can't break out of the query.

```yaml
# query_sql: run a SELECT and capture the first row's value into a variable.
- human: "Look up the dispatch type count"
  machine:
    action: query_sql
    query: "SELECT COUNT(*) AS n FROM DispatchTypes"
    store: dispatchTypeCount     # first column of the first row, as a string

# ...with a named parameter and an explicit column:
- human: "Look up the patron ID for the test patron"
  machine:
    action: query_sql
    query: "SELECT PatronID, Name FROM Patrons WHERE Name = @name"
    params: { name: "${patronName}" }
    column: PatronID              # which column to store (default: the first)
    store: patronId

# execute_sql: run a non-query statement (INSERT/UPDATE/DELETE/DDL).
- human: "Seed a test row"
  machine:
    action: execute_sql
    query: "DELETE FROM Patrons WHERE Name = @name"
    params: { name: "${patronName}" }
    store: rowsDeleted            # optional: rows affected, as a string

# assert_sql: deterministic pass/fail against a query's result (usable in
# validation.assert, or mid-scenario inside a step's machine list).
validation:
  human: "The Other Arrival name typed in the UI was persisted to the database."
  assert:
    - action: assert_sql
      query: "SELECT TOP 1 DispatchGuid FROM Dispatches WHERE OtherArrivalName = @name"
      params: { name: "${otherArrivalTestName}" }
      expect: yes                 # yes = at least one row returned (default check)

    - human: "Exactly one matching row exists"
      action: assert_sql
      query: "SELECT DispatchGuid FROM Dispatches WHERE OtherArrivalName = @name"
      params: { name: "${otherArrivalTestName}" }
      rowCount: 1                 # exact row count

    - human: "The looked-up status column has the expected value"
      action: assert_sql
      query: "SELECT DispatchStatus FROM Dispatches WHERE OtherArrivalName = @name"
      params: { name: "${otherArrivalTestName}" }
      column: DispatchStatus      # default: first column
      equals: "Open"              # or: contains: "Op"
```

| Field | Required | Description |
| --- | --- | --- |
| `query` | yes | The SQL statement to run. |
| `params` | no | Named parameters bound into the query (map of name → value, `${var}` expanded). |
| `store` | no (`query_sql`/`execute_sql`) | Variable to store the result in: `query_sql` stores the checked column of the first row; `execute_sql` stores rows-affected. |
| `column` | no | Which result column a scalar `store`/`equals`/`contains` check reads. Default: the first column. |
| `rowCount` | no (`assert_sql`) | The query must return exactly this many rows. |
| `equals` / `contains` | no (`assert_sql`) | The checked column's value must equal / contain this. |
| `expect` | no (`assert_sql`) | `yes` (default) or `no`. With none of `rowCount`/`equals`/`contains` set, the check is simply "rows were returned"; `expect` flips that (and any of the other checks) the same way it does for `assert_window`/`assert_element`. |

`query_sql` errors if `store` is set but the query returns no rows (a missing row is
usually a bug, not a valid "empty" result) — use `assert_sql` with `expect: no` if the
absence of a row is itself what you're checking.

## 6. Targets (recap)

| Form | Use | Example |
| --- | --- | --- |
| Point | mouse actions | `{ x: 120, y: 64 }` |
| Window | focus/close/screenshot/assert | `{ window: "Untitled - Notepad" }` |
| Rectangle | screenshot/assert | `{ rect: { x:0, y:0, width:400, height:200 }, relativeTo: window }` |
| Screen | full-screen capture/assert | `screen` |

- `relativeTo` defaults to `settings.coordinateSpace` (`window`).
- Coordinates are DPI-aware logical pixels unless `raw: true`.
- `exact: true` (window targets) requires the match to belong to the **app under
  test**. A title/class match owned by a foreign process (e.g. a File Explorer
  window whose title merely contains the app name) is rejected, and **no
  app-window fallback** is used — the action errors cleanly instead of driving
  the wrong window. Ideal for best-effort hooks that must no-op when their target
  window does not exist yet. Without `exact`, the runner still prefers the app's
  own window (by the process that owns its UI) and falls back to it on a foreign
  collision.

---

## 7. Variables

```yaml
variables:
  username: "qa_user"
  greeting: "Hello, world!"

# ...used later as:
- human: "Type the configured greeting"
  machine:
    action: type_text
    text: "${greeting}"
```

- Interpolation (`${name}`) works across most command string fields — targets, text,
  questions, DOM selectors/values, script text/args/paths, and more. Unknown names are
  left untouched (so typos are visible) and fall back to OS environment variables.
- `store:` adds run-time variables from several sources: `read_text_ai` (an AI answer),
  `read_dom`/`js_exec` (a DOM value / JS result), and `execute_script` (a script's
  stdout, trimmed).
- Built-ins: `${session.outDir}`, `${case.id}`, `${step.index}`, `${timestamp}`.
- A `var` condition rung (usable in `waitBefore`/`verify`/`wait_for`/`repeat while|until`)
  checks a variable's value without any I/O — the cheapest rung, evaluated first:
  `until: { var: { name: status, equals: done } }`. Sub-fields: `name` (required),
  `equals`, `contains`, `exists` (true = must be set and non-empty).
- `execute_script` also injects the full variable bag into the child process as
  `UITEST_VAR_<name>` environment variables (see §5 Scripting) — useful for passing
  secrets without putting them in argv.

---

## 8. Durations & types

| Type | Format | Examples |
| --- | --- | --- |
| Duration | number + unit | `500ms`, `2s`, `1m` (bare number = milliseconds) |
| Coordinate | integer (logical px) | `412` |
| Boolean | `true`/`false` (or `yes`/`no` for `expect`) | |
| Glob (filter/tags) | shell-style | `TC-00*`, `smoke` |

---

## 9. Validation rules

The runner rejects a session (exit `2`) when:

- `version` is missing or unsupported.
- `session.application.path` is missing.
- A test case lacks `id`, `name`, `steps`, or `validation`, or `id` is duplicated.
- A step lacks `human` or `machine`.
- A `machine` command lacks `action` or uses an unknown `action`.
- `validation` lacks `human` or a non-empty `assert` list.
- A command is missing required arguments (e.g., `mouse_click` without a point `target`,
  `assert_ai` without `question`, `query_sql`/`execute_sql`/`assert_sql` without `query`).
- A `query_sql`/`execute_sql`/`assert_sql` command is used but `session.database` is not configured.
- `expect` is not `yes`/`no`, `provider` is not a known provider, or a duration is malformed.

`uitest validate <session.yaml>` performs all of the above without launching anything.

---

## 10. Authoring conventions (recommended)

- Keep `id`s stable and ordered (`TC-001`, `TC-002`, …) so reports are easy to scan.
- Write each step's `human` in the imperative voice the way a manual tester would ("Click Save").
- Keep `steps` focused on *acting*; put the pass/fail checks in `validation.assert`.
- Make `assert_ai` questions **specific and binary** ("Is a green success toast visible?")
  rather than open-ended ("Does this look right?").
- Prefer `expect: no` for negative checks instead of phrasing the question in the negative.
- Take a `screenshot` (in a step's `machine` list) before a risky action so failures have
  before/after context.
- Group related cases with `tags` for selective `--filter` runs.

See [examples/TestSessionCases.yaml](../examples/TestSessionCases.yaml) for a complete sample.
