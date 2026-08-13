# 06 — Comprehensive Test Coverage Strategy

## 1. Purpose

UiTestFramework now has two valuable sources of information:

- The UiHooks crawler can discover a strong representation of the application's user-facing
  structure: screens, windows, menus, buttons, tabs, inputs, lists, grids, and the transitions
  caused by user actions.
- Existing regression YAML test cases contain human knowledge about workflows and what results
  should be checked.

The goal is to combine these into a comprehensive, measurable test solution that misses no more
than approximately 0–5% of supported user functionality.

The crawl by itself cannot prove that the application behaved correctly. It supplies an inventory
of reachable surfaces and actions. The YAML suite supplies expected behavior and business meaning.
The intended solution is therefore a model-based testing system in which the crawler builds the
application model, generated tests provide broad mechanical coverage, and YAML cases provide the
behavioral oracle.

## 2. Define what “95–100% covered” means

Coverage must have an explicit denominator. Otherwise, “95% covered” is only a subjective
assessment.

For this project, comprehensive functional coverage should mean that:

- Every supported user role can reach every screen and window available to that role.
- Every visible tab is activated and its user-facing controls are inventoried.
- Every actionable control is exercised or has a documented exclusion.
- Every action's expected transition, state change, or external side effect is verified.
- Every meaningful enabled, disabled, visible, and hidden state is covered.
- Every important validation rule has positive, negative, and boundary cases.
- Every supported permission and configuration variant is covered.
- Every data-changing workflow verifies persistence and cleanup.
- Every untested item is visible in a coverage report and has an owner or explanation.

Coverage should be reported across several independent dimensions:

| Dimension | Example measurement |
| --- | --- |
| Screen coverage | Screens exercised / screens discovered |
| Window coverage | Top-level windows exercised / windows discovered |
| Tab coverage | Tab values activated / tab values discovered |
| Control coverage | User-facing controls checked / controls discovered |
| Action coverage | Actions invoked / safe or testable actions discovered |
| Transition coverage | Verified state transitions / transitions discovered |
| Workflow coverage | Verified business workflows / workflows in the product inventory |
| Validation coverage | Validation rules tested / known validation rules |
| Role coverage | Role and permission cases tested / supported combinations |
| Persistence coverage | Data-changing operations verified end-to-end / known operations |
| Code coverage | Methods and branches executed / instrumented application code |

The final percentage should not hide these dimensions inside one average. A suite can have high
control coverage but weak business-rule or permission coverage. The dashboard should show both the
individual measures and an overall release threshold.

## 3. Turn the crawl into an application model

The crawler should evolve from producing only a display tree into producing an application state
and transition graph.

Each application state should describe:

- Its stable semantic identity.
- The route required to reach or restore it.
- Its owning screen, window, and tab.
- The controls available in that state.
- Input fields and any known constraints.
- Actions available in that state.
- The state, window, or side effect produced by each action.
- Preconditions such as role, data state, feature flag, or external service availability.

Transitions should be classified as:

- A same-screen state change.
- Navigation to another application screen.
- Opening a modal window.
- Opening a modeless window.
- Selecting a tab or other reversible view state.
- Changing data without navigation.
- Producing an external side effect.
- Closing the current scope and returning to its parent.

For example:

```text
Daily Logs
  └─ New
      └─ New Daily Log
          ├─ General
          ├─ Persons Involved
          ├─ Links
          ├─ Attachments
          └─ Audit Log
```

Every state and action needs a stable identity that is independent of a temporary HWND, visual-tree
position, or process run. UiHooks semantic roles, regions, paths, application type names, captions,
and the route from the application shell can be combined to form that identity.

The crawler can automatically establish broad structural facts:

- A screen or window is reachable.
- Expected user-facing controls exist.
- Every advertised tab can be selected.
- An action does not crash or permanently hang the application.
- A transition produces a plausible user-facing state.
- A window can be closed and its parent state restored.
- A new crawl does not unexpectedly remove or radically change previously known application
  surfaces.

These are useful structural contracts, but they are not substitutes for business expectations.

## 4. Build a coverage ledger

The central artifact should be a generated, machine-readable coverage ledger. It joins the latest
crawl model to the YAML suite and records the status of every discovered user-facing item.

An illustrative entry is:

```yaml
id: daily-log.new.general.short-description
kind: text-input
screen: New Daily Log/General
route:
  - click: Nav_DailyLog
  - click: menuItemNew
reachable: true
coverage:
  existence: generated
  interaction: generated
  validation: daily-log-description-required
  persistence: create-daily-log
permissions:
  - supervisor
status: covered
```

Every inventory item should have one of these statuses:

- Automatically covered by a generated structural or semantic test.
- Covered by a named YAML business test.
- Partially covered, with the missing coverage dimension identified.
- Missing an expected-result definition.
- Intentionally excluded, with a reason and owner.
- Currently unreachable, with the failed route recorded.
- Blocked by hardware, configuration, data, permission, or an external dependency.
- Newly discovered and not yet classified.

This makes coverage continuous. When a developer adds a new button, tab, menu item, form, or
transition, the next crawl automatically introduces a visible coverage gap instead of letting the
new functionality silently escape testing.

The coverage report should support answering questions such as:

- Which discovered controls have no test?
- Which actions are invoked but have no behavioral assertion?
- Which tabs are visited but have no tab-specific checks?
- Which YAML cases refer to controls or routes that no longer exist?
- Which screens are only tested under one role or one data state?
- Which data-changing actions lack persistence verification?
- Which items were intentionally excluded, and are those exclusions still valid?

## 5. Generate safe baseline tests

A large amount of coverage can be generated from the control roles and transition graph.

### 5.1 Tests generated for every state

For each screen, window, and tab state, generated tests should:

- Restore the exact route to the state.
- Verify that its defining controls exist and are visible.
- Activate each contained tab.
- Verify that switching tabs does not crash or corrupt the parent window.
- Verify that Cancel or Close returns to the expected parent state.
- Verify modal ownership, focus, and window lifetime.
- Detect controls that disappear unexpectedly.
- Compare the current semantic control shape to the approved structural baseline.

### 5.2 Tests generated by control role

Common control types can provide reusable semantic test factories:

| Control type | Generated behavior |
| --- | --- |
| CheckBox | Toggle it, verify its state, and restore the original value. |
| RadioButton group | Select each enabled value and verify mutual exclusion. |
| ComboBox | Enumerate choices and select representative or all values where practical. |
| TextBox | Exercise empty, normal, Unicode, apostrophe, length-boundary, and invalid input. |
| Date control | Exercise valid dates, relevant boundaries, and invalid values. |
| List or grid | Cover empty/populated states, selection, sorting, filtering, and paging where available. |
| TabControl | Select every tab and capture its unique visible control subtree. |
| Button or menu item | Invoke it and classify the resulting transition or state change. |
| Save or Create | Verify persistence in an isolated environment. |
| Delete | Create disposable data, delete it, and verify that it is gone. |

Generated tests provide breadth. They should never invent a business assertion that cannot be
derived reliably from the control contract.

## 6. Separate navigation checks from business verification

The suite should be layered so a failure clearly identifies what kind of contract was broken.

### 6.1 Structural contract tests

These are generated primarily from crawl data:

- Expected screens, windows, controls, menus, and tabs exist.
- Controls retain compatible roles and hierarchy.
- Every tab can be opened.
- Every window can be reached and dismissed.
- Routes remain replayable.
- The application does not crash or hang during traversal.

These tests are broad, relatively inexpensive, and suitable for every build.

### 6.2 Control interaction tests

These apply reusable semantics:

- Controls accept input of the expected type.
- Selector options can be selected.
- Check and radio state changes correctly.
- Lists and grids can be operated.
- Enabled controls respond and disabled controls remain unavailable.
- Actions produce an observable transition or state change.

### 6.3 Business workflow tests

These remain explicit, human-reviewed YAML cases with meaningful expectations. Examples include:

- Create, edit, search, and send SIN alerts.
- Enroll a person and verify that the new person is searchable.
- Create and edit Daily Logs.
- Create an Incident and associate people, notes, attachments, videos, and investigations.
- Verify role-specific and permission-specific behavior.
- Verify validation, failure, recovery, and cancellation paths.

### 6.4 Persistence and integration tests

Data-changing workflows should verify more than the visible UI:

- The expected database record was created or modified.
- Search can find the new or updated entity.
- Audit Log contains the expected action.
- Attachments and relationships remain associated after reopening the entity.
- A message was sent to the correct test destination.
- Restarting or reopening the application retains the committed state.

The UI tree cannot supply these oracles automatically. They must come from YAML expectations,
database assertions, service assertions, or approved domain-specific test adapters.

## 7. Make destructive functionality safely testable

The exploration crawler should remain conservative around Save, Send, Delete, and other
potentially destructive actions. A comprehensive test suite, however, must test them.

This requires a controlled test environment with:

- A disposable database restored from a known snapshot.
- Unique test data such as `UITEST-${run.id}`.
- Test-only email, SMS, alert, and message destinations.
- Fake or simulated cameras, biometric scanners, printers, and external services.
- Explicit cleanup after each case.
- A full environment reset when cleanup cannot be trusted.
- Guardrails that prevent a test configuration from targeting production systems.

Once these protections exist, destructive actions can be moved from “never crawl” to “execute in a
declared sandbox workflow.” The coverage ledger should distinguish between safe exploratory actions
and sandbox-only actions.

## 8. Cover meaningful state combinations

A control tree captured in one state does not represent all functionality. Crawls and tests should
run against controlled state profiles, including:

- A new entity and an existing entity.
- Empty and populated lists.
- Valid and invalid form input.
- Different logged-in roles and permissions.
- Enabled and disabled feature flags.
- Online and unavailable external services.
- A person with and without images, incidents, alerts, and prior activity.
- An Incident with and without people, attachments, notes, videos, and investigations.
- A Daily Log before saving and after persistence.

Exhaustively testing every Cartesian combination is normally impractical. Use pairwise or
constraint-based generation for broad combination coverage, and reserve exhaustive combinations
for critical business rules.

State profiles should be explicit and reproducible. A failure report must say which role,
configuration, data fixture, and dependency profile produced the failure.

## 9. Use independent runtime coverage

The clickable application model should be one source of coverage evidence, not the only source.
UI test runs should also collect application runtime coverage where possible:

- .NET method coverage.
- Branch coverage.
- Event-handler and command-handler coverage.
- Backend endpoint or service-operation coverage.
- Database stored procedure or operation coverage where relevant.

Runtime coverage exposes functionality that a visual crawl cannot discover, including:

- Timers and background processing.
- Error handling and recovery branches.
- Import and export processing.
- Hardware events.
- External service callbacks.
- Permission and configuration branches.
- Domain operations that do not produce a new control tree.

Application code coverage should be joined back to the coverage ledger. A user action with a YAML
test but no execution of its expected handler is suspicious. Conversely, substantial business code
that no UI test ever executes indicates an inventory gap or a need for lower-level integration
tests.

High code coverage alone is not proof of correct functionality. It is an independent signal used
to find blind spots in the user-action model.

## 10. Evolve the YAML suite into the oracle layer

The existing regression YAML should not be replaced. It should be extended so that generated
coverage and human-authored expectations meet in one format.

An illustrative future case is:

```yaml
screen: New Daily Log
route:
  - click: Nav_DailyLog
  - click: menuItemNew

states:
  - tab: General
    expect:
      controls:
        - shortDescription
        - detailDescription

actions:
  - set:
      shortDescription: "UITEST-${run.id}"
  - click: Save
  - expect:
      windowClosed: true
      database:
        dailyLog.shortDescription: "UITEST-${run.id}"
      searchable: true
      auditEntry: Created
```

A generated test can establish that a button opened a window. The YAML oracle establishes that it
opened the correct window, accepted the correct data, created the correct record, became searchable,
and produced the expected audit entry.

YAML cases should reference stable semantic state and action identities from the crawl model rather
than fragile screen coordinates wherever possible. Coordinate and image-driven interaction should
remain available when an application surface cannot be addressed through UiHooks.

## 11. Proposed architecture

```text
UiHooks crawler
      ↓
Application state/transition model
      ├─ Generated structural tests
      ├─ Generated control-semantic tests
      └─ Discovered coverage inventory
                    ↓
Coverage ledger ← Existing YAML + business expectations
                    ↓
Test generator and executor
                    ↓
UI assertions + database assertions + service assertions
                    ↓
Coverage and regression report
      ├─ Discovered
      ├─ Exercised
      ├─ Behavior verified
      ├─ Runtime code reached
      └─ Unexplained gaps
```

The core release criterion should be:

> Every discovered user action has either a verified behavioral contract or a documented
> exclusion, and independent runtime coverage shows no substantial untested business paths.

## 12. Recommended implementation roadmap

### Phase 1 — Coverage inventory

- Assign stable semantic identities to screens, windows, tabs, controls, actions, and transitions.
- Normalize successive crawl results into one application model.
- Parse existing YAML cases and associate their steps and assertions with model identities.
- Produce an initial HTML/JSON coverage report.
- Report untested controls, unverified actions, stale YAML references, and exclusions.

This is the highest-value next feature because it converts unknown missing coverage into a visible,
actionable queue.

### Phase 2 — Structural test generation

- Generate reachability, existence, tab activation, window lifetime, and close/restore tests.
- Introduce approval and change-review workflows for structural baselines.
- Run the generated structural suite on every build.

### Phase 3 — Semantic control factories

- Implement reusable tests for toggles, selectors, text inputs, dates, lists, grids, and tabs.
- Add per-control policies so expensive or unsafe exhaustive option testing can be constrained.
- Record generated test results in the same report as handwritten YAML cases.

### Phase 4 — Sandbox business workflows

- Build reproducible database and test-data reset support.
- Add test adapters for messaging, files, hardware, and external services.
- Move Save, Send, Delete, attachment, and other side-effecting operations into isolated end-to-end
  tests.

### Phase 5 — State and permission matrix

- Define reusable role, permission, configuration, data, and dependency profiles.
- Generate pairwise combinations subject to application constraints.
- Track coverage for each profile independently.

### Phase 6 — Runtime coverage correlation

- Collect method and branch coverage from VisualCasino during UI runs.
- Correlate application handlers and domain operations with model actions and YAML cases.
- Add release gates for unexplained business-code gaps as well as user-action gaps.

## 13. Practical success criteria

The comprehensive solution is successful when:

- A new user-facing control automatically appears as a coverage gap.
- A deleted or renamed control automatically identifies affected YAML tests.
- Every discovered tab has at least a structural test and a declared behavioral status.
- Every data-changing action has a sandbox workflow or an approved exclusion.
- Every critical workflow has UI, persistence, and audit verification.
- Role and data-state gaps are visible rather than implicit.
- Failures identify the broken state, action, expectation, and environment profile.
- Coverage reports can defend the claimed 95–100% figure with explicit evidence.

The objective is not merely to click every button. It is to ensure that every supported user action
has a known contract, that the contract is verified in the relevant states, and that anything not
verified is visible and intentional.

## 14. Differential regression: “make sure we do not make it worse”

If the currently released version is accepted by users, it can serve as a behavioral baseline for
the next version. This changes the main question from “is every behavior independently correct?” to:

> Given the same starting data, role, configuration, and action sequence, does the candidate behave
> at least as well as the approved release?

This is differential regression testing. It substantially reduces the amount of behavior that must
be specified manually, while preserving YAML for business meaning and intentional changes.

### 14.1 Baseline and candidate workflow

Run the same model-derived route against two equivalent environments:

```text
Approved release                         Candidate build
        ↓                                      ↓
Clean equivalent data                    Clean equivalent data
Same role/configuration                   Same role/configuration
        ↓                                      ↓
Replay identical action route             Replay identical action route
        ↓                                      ↓
Semantic observations  ← compare →       Semantic observations
                         ↓
                 Classified differences
```

The two versions should normally use separate database clones or resettable fixtures. Sharing one
database sequentially can contaminate the second run with data created by the first.

For each state and action, capture and compare:

- Reachable screens, windows, menus, and tabs.
- Visible user-facing controls and their roles.
- Enabled/disabled and visible/hidden state.
- Tab contents and available options.
- Action transitions and window/modal behavior.
- Validation messages and error states.
- List and grid contents using stable row keys.
- Created or modified database records.
- Audit entries and external-service effects.
- Stability, hangs, and relevant performance thresholds.
- Visual appearance where visual compatibility is required.

The released version's crawl becomes the initial master model. Every discovered state is replayed on
both versions, every tab is selected on both versions, and every safe reversible action is compared
on both versions. A route that cannot be replayed on the candidate is itself a regression candidate.

### 14.2 Compare normalized semantics, not raw trees

Raw visual trees contain too much unstable implementation detail. Before comparison, normalize:

- HWNDs, process-specific identifiers, and runtime-generated paths.
- Timestamps, generated record IDs, current-user values, and other volatile data.
- Layout-only objects such as Grid, Border, presenters, and control-template chrome.
- Irrelevant child ordering where order is not user-visible.
- List and grid rows by stable domain keys.
- Visual differences according to an explicit tolerance where exact pixels are unnecessary.

Prefer stable semantic identities, roles, captions, regions, and user-facing paths. The comparison
should distinguish a control moving within a compatible layout from a control disappearing or
changing role.

Example report:

```text
New Daily Log / Attachments

Approved release:
  Add Attachment button — visible, enabled
  Attachment list — visible, 0 rows

Candidate:
  Add Attachment button — missing
  Attachment list — visible, 0 rows

Result:
  Unexpected regression: actionable control removed
```

### 14.3 Classify differences instead of failing on every difference

Every difference should receive a category:

- `unexpected_regression` — existing behavior disappeared, stopped working, or changed
  incompatibly.
- `intentional_change` — an approved product change.
- `new_functionality` — candidate-only screen, tab, control, or action requiring a new contract.
- `bug_fix` — a deliberate correction to behavior that was wrong in the baseline.
- `non_deterministic` — a timestamp, generated identifier, ordering, or other expected variation.
- `comparison_blocked` — the route or required state could not be reproduced.

Intentional differences must be stored in a versioned compatibility manifest rather than silently
ignored:

```yaml
approvedDifferences:
  - path: incident.new.general.priority
    change: added
    classification: new_functionality
    reason: "Priority introduced in VC 8.4"
    approvedBy: product-owner
```

Only unexplained differences should automatically fail the regression gate.

### 14.4 Keep YAML as the business oracle

Baseline comparison answers:

> Did existing behavior change?

YAML expectations answer:

> Is the behavior correct and acceptable for the business?

The released version may contain an accepted or undiscovered defect. Pure differential testing would
preserve that defect in the candidate. YAML must be able to override the baseline when behavior is
intentionally corrected, add requirements for new functionality, and verify domain effects that the
control tree cannot see.

An illustrative future case is:

```yaml
screen: New Daily Log
route:
  - click: Nav_DailyLog
  - click: menuItemNew

states:
  - tab: General
    expect:
      controls:
        - shortDescription
        - detailDescription

actions:
  - set:
      shortDescription: "UITEST-${run.id}"
  - click: Save
  - expect:
      windowClosed: true
      database:
        dailyLog.shortDescription: "UITEST-${run.id}"
      searchable: true
      auditEntry: Created
```

### 14.5 What differential testing does and does not simplify

It simplifies broad regression coverage because the baseline supplies expected structure and many
expected transitions automatically. It does not eliminate the need to cover:

- Roles and permission combinations absent from the baseline run.
- Data states not present in the baseline fixture.
- Hardware and external-service failure modes.
- Bugs already present in the released version.
- New functionality with no baseline equivalent.
- Incorrect business behavior that looks structurally identical.
- Performance, accessibility, and data-integrity requirements not represented in the tree.

For these areas, retain state profiles, runtime coverage, sandbox workflows, and explicit YAML
assertions.

### 14.6 Revised release criterion

The most practical release gate becomes:

> For every user-facing state and action reachable in the approved release under supported roles and
> test-data profiles, the candidate must reproduce an equivalent or explicitly approved behavior.
> Every candidate-only behavior must have a new or updated contract.

This provides a defensible “do not make it worse” standard while still allowing intentional product
improvements and bug fixes.
