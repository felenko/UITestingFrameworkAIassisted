# UiHooks

A small, opt-in .NET library for driving a running WPF/WinForms app deterministically, as an
alternative to OS-level UI Automation (UIA). It has three pieces:

1. **`UiHookControlAttribute`** — marks a *custom control class* whose value/click/selection/
   options semantics aren't standard, so the walker knows how to read/write/invoke it. Standard
   controls (Button, TextBox, CheckBox, ComboBox, DateTimePicker, ...) never need this.
2. **`UiTreeWalker`** — walks a live control tree and produces a plain-data `ElementSnapshot`
   tree, plus get/set/click/options actions against the live controls. It switches strategy
   whenever it crosses a `WindowsFormsHost` (WinForms embedded in WPF) or `ElementHost` (WPF
   embedded in WinForms) boundary, so a hybrid tree — nested arbitrarily deep — is fully
   walkable.
3. **`UiHookServer`** — serves the walker over an in-process named pipe as newline-delimited
   JSON, so an external driver (script, test runner, or AI agent) can attach to a *running*
   instance of the app and snapshot/interact with it without UIA.

Built to let two builds of the same app (e.g. two points along a WinForms→WPF migration) be
compared for feature regressions without relying on flaky screen-coordinate/UIA-tree automation.

## Project layout

```
src/UiHooks/            The library (net9.0-windows, WPF + WinForms)
tests/UiHooks.Tests/     NUnit tests (walker boundary-crossing, attribute resolution, dropdown options)
demo/UiHooksDemo/        A small hybrid WPF/WinForms app for manually exercising the pipe
```

## Usage in the host app

### 1. Marking a custom control (only needed for non-standard controls)

```csharp
using UiHooks;

[UiHookControl(
    ValueProperty = nameof(Note),
    ClickMethod = nameof(Activate),
    SelectedProperty = nameof(IsActive),
    OptionsProperty = nameof(Choices))]
public class CustomNoteControl : ContentControl
{
    public string Note { get; set; } = "";
    public bool IsActive { get; private set; }
    public List<string> Choices { get; set; } = new();
    public void Activate() { IsActive = true; /* ... */ }
}
```

`Inherited = true`, so subclasses pick it up too. Any slot left unset (`ValueProperty`,
`ClickMethod`, `SelectedProperty`, `OptionsProperty`) falls back to the built-in
convention/reflection default for that slot. `[UiHookControl(Ignore = true)]` excludes a
container's entire subtree from descent (the ignored node itself still appears in the
snapshot/`list`, with no children).

### 2. Walking a tree directly (in-process)

```csharp
using UiHooks;

var walker = new UiTreeWalker();
var snapshot = walker.WalkWpf(someWindowOrPanel); // or walker.WalkWinForms(someControl)

string? value = walker.Get(snapshot, "SaveButton");
walker.Set(snapshot, "NotesBox", "new text");
walker.Click(snapshot, "SaveButton");
var roles = walker.GetOptions(snapshot, "RoleCombo");
```

`snapshot.Root` is the plain-data `ElementSnapshot` tree (safe to serialize/diff between two
app versions). See [Element ids](#element-ids) for how ids are assigned.

### 3. Serving it over a pipe (out-of-process)

In the host app's startup (e.g. `MainWindow` constructor or `App.OnStartup`):

```csharp
using UiHooks;

UiHookServer.StartIfEnabled(() => this /* the root to snapshot, e.g. the MainWindow */);
```

This is **completely inert** unless the `UIHOOKS_PIPE_NAME` environment variable is set —
normal/production runs are unaffected. To enable it:

```powershell
$env:UIHOOKS_PIPE_NAME = "MyApp.UiHooks"
& .\MyApp.exe
```

The rest of this document is the **automation-server protocol**: how an external process
discovers the live control tree and drives it.

---

# Automation server protocol

`UiHookServer` is an in-process named-pipe JSON RPC. The host app owns the UI thread; the
server marshals every request onto that dispatcher, walks the live tree, and replies with
plain JSON. The driver never needs UIA, HWND scraping, or screen coordinates.

## Enabling and connecting

| Piece | Value |
|---|---|
| Env var | `UIHOOKS_PIPE_NAME` — pipe name. If unset, the server does not start. |
| Transport | Windows named pipe `\\.\pipe\<name>` (`NamedPipeClientStream(".", name, InOut)`) |
| Direction | Duplex (`InOut`) |
| Mode | Byte stream, **newline-delimited JSON** (NDJSON) |
| Encoding | UTF-8, no BOM |
| Concurrency | **One client at a time.** The accept loop creates the next server pipe only after the current client disconnects. |
| ACL | Current Windows user, `ReadWrite` only |
| UI thread | Every op is invoked on the WPF `Dispatcher` that started the server |
| Root | `StartIfEnabled` takes a `Func<DependencyObject>` invoked **fresh on every request**, typically `() => Application.Current.MainWindow`. The server always walks that WPF root; hosted WinForms subtrees are descended automatically. |

Connect, then keep the pipe open for a session of request/response pairs:

```powershell
$pipe = New-Object System.IO.Pipes.NamedPipeClientStream(
    ".", "MyApp.UiHooks", [System.IO.Pipes.PipeDirection]::InOut)
$pipe.Connect(5000)
$reader = New-Object System.IO.StreamReader($pipe)
$writer = New-Object System.IO.StreamWriter($pipe)
$writer.AutoFlush = $true
```

Disconnect by closing the stream. Empty lines from the client are ignored.

## Framing and envelope

One JSON **object per line**. The client writes a request line; the server writes one response
line. There is no batching, no request id, and no push/events — it is strictly request/response.

**Success**

```json
{"ok":true,"data": ...}
```

**Failure** (unknown id, unknown op, missing field, attribute pointing at a missing
property/method, walk exception, etc.)

```json
{"ok":false,"error":"No element with id 'SaveButton' in this snapshot."}
```

Exceptions never cross the pipe as faults: they are caught, logged via `IUiHookLogger`, and
returned as `ok:false`. A bad client or a misbehaving control cannot take the host app down.

Property names on the **envelope** (`ok`, `data`, `error`) and on request objects (`op`, `id`,
`value`, `rootId`) are camelCase as written by the client / anonymous response types. Property
names **inside** an `ElementSnapshot` tree are **PascalCase** (`Id`, `TypeName`, `Framework`,
…). `Framework` is serialized as a string (`"Wpf"` / `"WinForms"`).

## Operations

Every operation **re-walks the live tree from the current root** before acting. There is no
cached snapshot across requests: after a click that opens a dialog or changes text, the next
`snapshot` / `list` / `get` / `options` sees the new state.

Every operation also has a **5-second timeout** waiting for the host's UI thread. Most control
handlers block the app's UI thread while running — that's normal and expected (WPF/WinForms are
single-threaded UI models) — but some never return control at all until a human acts: a modal
`ShowDialog()`, `MessageBox.Show()`, or any hand-rolled `Dispatcher.PushFrame()` pump. None of
these are visible from a control's id or label, so there is no way to avoid clicking one from the
outside. If the host doesn't respond within 5s, the request fails with
`{"ok":false,"error":"UI thread did not respond within 5s — …"}` — **the underlying action is not
cancelled**, it keeps running (or stays blocked) on the host's UI thread in the background, and
its eventual result is simply discarded. This is what keeps the *pipe connection itself* usable
afterward: a caller that gives up on one hung request can keep issuing new ones on the same
connection, they just won't be able to interact with whatever's now stuck behind that one blocked
call (a dialog it opened, for instance) until a human dismisses it.

| Request | `data` on success |
|---|---|
| `{"op":"list"}` | `["id1","id2",…]` — every known element id |
| `{"op":"snapshot","rootId":null}` | `ElementSnapshot` tree (full tree, or subtree if `rootId` is set) |
| `{"op":"get","id":".."}` | current value (`string` or `null`) |
| `{"op":"set","id":"..","value":".."}` | `{"supported":true\|false}` |
| `{"op":"click","id":".."}` | `{"supported":true\|false}` |
| `{"op":"options","id":".."}` | `{"supported":true\|false,"values":["…"]}` — dropdown/list choices |
| `{"op":"rows","id":".."}` | `{"supported":true\|false,"columns":["…"],"rows":[["…"],…],"selectedIndices":[0,…]}` — list/grid row data |
| `{"op":"select_rows","id":"..","indices":[0,1]}` | `{"supported":true\|false}` |
| `{"op":"windows"}` | `[{"id":"..","title":"..","typeName":"..","framework":"Wpf"\|"WinForms","isMain":true\|false},…]` — every open top-level window/form |
| `{"op":"focus_window","window":".."\|null}` | `{"focused":true}` |
| `{"op":"close_window","window":".."}` | `{"closed":true\|false}` |

### `list` — enumerate every known id

Use this first when exploring an unknown screen: it is cheaper to read than a full tree.

```json
{"op":"list"}
```

```json
{"ok":true,"data":["MainWindow","WpfButton","WpfCheckBox","WpfTextBox","WpfComboBox","WinFormsPanel","WinFormsButton","NestedTextBox", "..."]}
```

`data` is a JSON array of strings: every id in `LiveElementsById` for the current walk,
including containers and ignored nodes (ignored nodes are listed, their descendants are not).
If two elements share an id, that ambiguous short alias is omitted; their unique `Path` values remain available.

### `snapshot` — dump the control tree

```json
{"op":"snapshot","rootId":null}
```

```json
{"op":"snapshot","rootId":"WinFormsPanel"}
```

- `rootId` omitted or JSON `null` → the full tree from the host root.
- `rootId` set → the subtree rooted at that id. Unknown id → `ok:false`.

`data` is one `ElementSnapshot`:

| Field | Type | Meaning |
|---|---|---|
| `Id` | string | Human-facing AutomationId/Name, or a short positional fallback. See [Element ids](#element-ids). |
| `IsIdUnique` | bool | True when `Id` is unambiguous in this walk. Named ids are stable operation keys; positional ids can still move. |
| `Path` | string | Unique structural address. Use it when `IsIdUnique` is false. |
| `TypeName` | string | CLR full type name (`System.Windows.Controls.Button`, `System.Windows.Forms.TextBox`, …). |
| `Framework` | `"Wpf"` \| `"WinForms"` | Which walker produced this node. Changes at `WindowsFormsHost` / `ElementHost` boundaries. |
| `Role` | string | Framework-neutral role such as `Button`, `MenuItem`, `Tab`, `ComboBox`, `ListView`, `Group`, or `Other`. |
| `Region` | string | Inherited semantic shell region: `Application`, `Navigation`, `Content`, `Global`, or `Status`. Named hosts such as `navButtonsPanel`, `contentHost`, `menuBarHost`, and `statusBarHost` establish these boundaries. |
| `IsTemplatePart` | bool | True for a WPF element generated by another control's template rather than declared by the app. |
| `Value` | string \| null | Convention-specific readable value (button content, text, checked `"True"`/`"False"`, selected dropdown display text, …). `null` if the control has no value accessor or read failed. Dropdown *choices* are not here — use `options`. |
| `IsEnabled` | bool | WPF `UIElement.IsEnabled` / WinForms `Control.Enabled`. |
| `IsVisible` | bool | Effective ancestor-aware WPF visibility / WinForms `Control.Visible`. Hidden nodes can still appear in the raw tree. |
| `IsSelected` | bool \| null | Checked/selected state when the control has one; `null` otherwise. |
| `RowCount` | int \| null | Row count for a list/grid control (`ListView`, `DataGridView`, WPF `ListView`+`GridView`, `DataGrid`); `null` for everything else. Cheap — no cell text is read. Full cell data is a separate `rows` call. |
| `ColumnCount` | int \| null | Column count for the same list/grid controls; `null` otherwise. |
| `Children` | array | Visual children (WPF `VisualTreeHelper`) or `Control.Controls` (WinForms). Host boundaries contribute exactly one child: the hosted subtree. |

There is no separate `select` op on the pipe.

- **Checked/toggle state** is read from `IsSelected` (and often `Value`) and written with
  `set` (`"true"` / `"false"` on a `CheckBox`).
- **Dropdown/list selection** is the current `Value` (display text of the selected item).
  List the available choices with `options`, then `set` one of those strings.

### `get` — read the live value

```json
{"op":"get","id":"WpfTextBox"}
```

```json
{"ok":true,"data":"wpf text"}
```

`data` is a JSON string or `null`. Missing `id` → `ok:false`. Unknown id →
`No element with id '…' in this snapshot.`

### `set` — write the live value

```json
{"op":"set","id":"WpfTextBox","value":"hello from the driver"}
```

```json
{"ok":true,"data":{"supported":true}}
```

- `supported: true` — a setter exists and was invoked (the control may still ignore a value it
  cannot parse, e.g. a bad date string on `DateTimePicker`).
- `supported: false` — this control type has no setter (typical for a plain `Button`). This is
  **not** an error.
- `value` may be omitted/`null`; meaning depends on the setter (empty string for text, `null`
  for nullable bools, default value-type for required value types on `[UiHookControl]` properties).

### `click` — invoke the control

```json
{"op":"click","id":"WpfButton"}
```

```json
{"ok":true,"data":{"supported":true}}
```

Same `supported` flag as `set`. Click is **logical**, not a synthesized mouse event:

- **WPF:** protected `OnClick()` if present (fires `Click` + command), else automation-peer
  Invoke / Toggle / SelectionItem.
- **WinForms:** protected `OnClick(EventArgs)` (same path a real click uses, including
  CheckBox toggle-before-event).
- **`[UiHookControl(ClickMethod = …)]`:** that parameterless method.

### `options` — list dropdown / list values

Use this when you need to pick from a ComboBox, ListBox, ListView, or TabControl. Option
strings are **not** in the snapshot (closed dropdowns are not visual children).

```json
{"op":"options","id":"comboBoxRole"}
```

```json
{"ok":true,"data":{"supported":true,"values":["Dealer","Pit Boss","Supervisor"]}}
```

```json
{"ok":true,"data":{"supported":false,"values":[]}}
```

- `supported: true` — this control is a selector (or a custom control with
  `[UiHookControl(OptionsProperty = …)]`). `values` is the current `Items` list, in order,
  using the same display text that `set` matches.
- `supported: false` — not a dropdown/list (Button, TextBox, …). Do not treat an empty
  `values` array as “no choices” unless `supported` is true.
- Feed a listed value straight into `set` (exact ordinal match):

```json
{"op":"options","id":"comboBoxRole"}
{"op":"set","id":"comboBoxRole","value":"Pit Boss"}
{"op":"get","id":"comboBoxRole"}
```

Display text rules (get / set / options all share these):

- **WPF `Selector`:** `DisplayMemberPath` (simple property name), else `Header` on
  `HeaderedContentControl` (TabItem), else `Content` on `ContentControl` (ComboBoxItem),
  else `ToString()`.
- **WinForms `ComboBox` / `ListBox`:** `ListControl.GetItemText`, so `DisplayMember` is
  honored.
- Nested `DisplayMemberPath` (`Foo.Bar`) is not resolved; those items fall through to
  Header/Content/`ToString()`.
- No matching item → `set` still returns `supported: true` but the selection does not change.
  Confirm with `get`.

### `rows` / `select_rows` — list/grid row data

Use this for `ListView`, `DataGridView`, WPF `ListView` with a `GridView`, or `DataGrid` — any
control with multiple columns and/or rows a caller needs, rather than just the single selected
item's display text. Row data is **not** in the snapshot (it can be large); `RowCount`/
`ColumnCount` on the snapshot node tell you it's worth calling `rows`.

```json
{"op":"rows","id":"employeeList"}
```

```json
{"ok":true,"data":{"supported":true,"columns":["Name","Status"],"rows":[["Alice","Active"],["Bob","Inactive"]],"selectedIndices":[1]}}
```

```json
{"ok":true,"data":{"supported":false,"columns":[],"rows":[],"selectedIndices":[]}}
```

- `supported: true` — this control has row data (`ListView`, `DataGridView`, WPF `ListView`
  with a `GridView`, `DataGrid`). `columns` are header text in column order; `rows[i][j]` is
  row `i`, column `j`'s display text; `selectedIndices` are the currently selected row indices
  (ascending, multiple when the control allows multi-select).
- `supported: false` — not a list/grid control, or a WPF `ListView` with no `GridView` (falls
  back to one cell per row instead — see conventions below). Plain `ListBox`/`ComboBox` are
  `supported: false` here; use `options` for those.
- Cell text: WinForms `ListView`/`DataGridView` read native item/cell text directly. WPF
  `ListView`+`GridView`/`DataGrid` resolve each column's simple bound property name (same rule
  `options`/`get` use for `DisplayMemberPath` — no nested paths), falling back to the row
  item's `ToString()`.

```json
{"op":"select_rows","id":"employeeList","indices":[0,2]}
```

```json
{"ok":true,"data":{"supported":true}}
```

`select_rows` replaces the current row selection with exactly the given indices (empty array
clears selection). Same `supported` semantics as `set`/`click`: `false` means this control has
no row-selection setter, not an error. Out-of-range indices are ignored rather than erroring.

### `windows` / `focus_window` / `close_window` — a second top-level window

Every other op (`snapshot`/`get`/`set`/`click`/`options`/`rows`/`select_rows`) walks and acts on
whichever window is **currently focused**, not always the host's default root — a click that
opens a dialog or modeless form is a *separate* top-level window the default root's tree can
never see (WPF's `VisualTreeHelper`/WinForms' `Control.Controls` only walk downward from one
root). These three ops let a driver find that window, walk into it with every existing op
unchanged, and close it again.

```json
{"op":"windows"}
```

```json
{"ok":true,"data":[
  {"id":"1F04B2","title":"VisualCasino","typeName":"BiometricaVisualCasino6UI.MainShellWindow","framework":"Wpf","isMain":true},
  {"id":"2A88E0","title":"New Daily Log","typeName":"DailyLogForm","framework":"WinForms","isMain":false}
]}
```

Lists every open top-level WPF `Window` (`Application.Current.Windows`) and WinForms `Form`
(`Application.OpenForms`) in the process — regardless of which one the host passed as its
default root. `id` is that window's HWND, hex-encoded: stable for its lifetime, unique within
the process, and what `focus_window`/`close_window` take. `isMain` is `true` for exactly the
window the host's root provider currently returns.

```json
{"op":"focus_window","window":"2A88E0"}
```

```json
{"op":"focus_window","window":null}
```

Retargets every subsequent op at the given window's id (from `windows`) until the next
`focus_window` call; `window: null` resets back to the default root. Unknown id → `ok:false`.

```json
{"op":"close_window","window":"2A88E0"}
```

```json
{"ok":true,"data":{"closed":true}}
```

Closes the window via its own `Close()` — not a raw `WM_CLOSE` — so any `Closing`/`FormClosing`
handler the host wired up still runs normally (including one that cancels the close; `closed`
reflects whether a matching window was found and asked to close, not whether it actually did).
If it was the focused window, focus resets to the default root. Unknown id → `{"closed":false}`,
not an error.

A `Closing`/`FormClosing` handler can itself show a blocking confirmation (found live in
VisualCasino's SIN Alert forms: "Do you want to save your changes?", a `MessageBox.Show` inside
`FormClosing`) — meaning `Close()` blocks on it the same way a click can block on a modal dialog.
While `Close()` runs, a background watcher (a plain thread-pool task, not the UI thread) polls for
any *new* top-level HWND and auto-dismisses it by clicking its No/Cancel/OK button (first found,
in that order — both `System.Windows.Forms.MessageBox` and `System.Windows.MessageBox` create a
native dialog with identical standard Win32 control ids underneath, so this works for either) —
picking the non-destructive answer wherever there's a choice, since a caller driving this over the
pipe should never end up persisting "unsaved changes" a scratch click triggered. The watcher only
ever acts on a genuinely new native dialog it can find a No/Cancel/OK button on; anything else is
left alone.

Unknown `op` → `{"ok":false,"error":"Unknown op '…'."}`.

## Element ids

Every node gets an id, even with no naming pass.

| Source | When it wins |
|---|---|
| WPF `AutomationProperties.AutomationId` | Non-empty on a `DependencyObject`. |
| WPF `FrameworkElement.Name` (`x:Name`) | Non-empty when no AutomationId is set. |
| WinForms `Control.Name` | Non-empty. |
| Positional fallback | `{TypeName}[{index}]`, 0-based among walked siblings. Root fallback is the root's short type name (e.g. `MainWindow`). |

Examples:

```
Id = WpfButton                       ← explicit AutomationId
Id = WinFormsButton                  ← explicit Name
Id = TextBlock[6]                    ← unnamed WPF TextBlock
Path = MainWindow/StackPanel[0][0]/TextBlock[6][6]  ← unique operation key
```

**Implications for drivers**

- Prefer controls that the app tagged with `AutomationId` / `x:Name` / WinForms `Name`.
- Use `Id` when `IsIdUnique` is true; it survives visual-tree reordering. Fall back to `Path` for duplicate ids.
- A short `Id` remains accepted while unique. If reusable controls produce duplicates, that
  ambiguous short alias is disabled instead of silently targeting the last duplicate walked.
- `[UiHookControl(Ignore = true)]` nodes keep their id but contribute no children.

## How to explore an unknown app

A reliable agent/driver loop:

1. **Confirm the server is up.** Connect with a timeout (the pipe does not exist until the
   host has constructed the window and called `StartIfEnabled`).
2. **`list`** to see named vs positional ids. Named ids (`WpfButton`, `textBoxFirstName`) are
   the ones you want to drive.
3. **`snapshot`** with `rootId: null` and search the tree:
   - filter `IsVisible == true` and `IsEnabled == true` for “what the user can use now”;
   - use `TypeName` to distinguish buttons vs text vs lists;
   - use `Value` / `IsSelected` as the current state;
   - use `Framework` to know which convention table applies.
4. **Narrow.** Once you know a container id (`WinFormsPanel`, a tab host, a dialog root),
   `snapshot` that `rootId` instead of the whole window.
5. **Act** with `get` / `set` / `click` / `options` using the ids you chose. For a
   ComboBox/ListBox/TabControl: `options` → pick a string from `data.values` → `set` that
   string → `get` to confirm.
6. **Re-snapshot** after any action that mutates the tree (navigation, dialogs, enabling
   panels). Do not reuse positional ids from an older walk.

Suggested filters when reading a snapshot:

```
interesting = nodes where
    Id does not look like TypeName[index]     # named controls
    or TypeName contains Button|TextBox|CheckBox|ComboBox|ListBox|RadioButton|PasswordBox|DateTimePicker|ListView|DataGrid
```

`list` is enough when you already know the id. `snapshot` is required to learn type/value/
enabled/visible/children. `options` is required to learn a dropdown’s available values —
they are not children of the combo in the snapshot. `rows` is required for a list/grid's cell
data — a non-null `RowCount`/`ColumnCount` on the snapshot node means it's worth calling.

## Interaction semantics by control type

`get` / `set` / `click` / `options` / `rows` / `select_rows` dispatch through a cached
`ControlAccessor` resolved in this order:

1. `[UiHookControl]` on the class (or a base class), slot-by-slot
2. Built-in convention table for that framework
3. Generic reflection fallback (`Text`/`Content`, `IsChecked`/`Checked`, click via invoke helpers)

### WPF conventions

| Control | `Value` (`get` / snapshot) | `set` | `click` | `IsSelected` | `options` | `rows` |
|---|---|---|---|---|---|---|
| `ToggleButton` (CheckBox, RadioButton, ToggleButton) | `"True"` / `"False"` / `"True"`-nullable via `IsChecked` | `"true"` / `"false"` (unparsable → `null` `IsChecked`) | `OnClick` | `IsChecked` | — | — |
| `ButtonBase` (Button, RepeatButton, …) | `Content.ToString()` | not supported | `OnClick` | null | — | — |
| `TextBox` | `Text` | replaces `Text` (`null` → `""`) | fallback click | null | — | — |
| `PasswordBox` | `Password` | replaces `Password` | — | null | — | — |
| `DataGrid` | display text of `SelectedItem` | selects the item whose display text equals `value` | `OnClick` | `SelectedIndex >= 0` | `options` lists every item's display text | columns from `Columns[i].Header`; cells from each bound column's simple property path, else `ToString()`; `select_rows` sets `SelectedItems` |
| `ListView` (with `GridView`) | display text of `SelectedItem` | selects the item whose display text equals `value` | `OnClick` | `SelectedIndex >= 0` | `options` lists every item's display text | columns from `GridViewColumn.Header`; cells from `DisplayMemberBinding`'s simple property path, else `ToString()`; `select_rows` sets `SelectedItems`. No `GridView` → `supported:false`, falls back to one cell per row (same display text as `Value`) |
| `Selector` (ComboBox, ListBox, TabControl, …) | display text of `SelectedItem` (see `options`) | selects the item whose display text equals `value` (ordinal); no-op if no match | `OnClick` | `SelectedIndex >= 0` | `options` lists every item’s display text | — |

Anything else uses the generic fallback: read `Text` then `Content`; read `IsChecked` then
`IsSelected`; click via `OnClick` / automation peer.

### WinForms conventions

| Control | `Value` | `set` | `click` | `IsSelected` | `options` | `rows` |
|---|---|---|---|---|---|---|
| `CheckBox` / `RadioButton` | `"True"` / `"False"` | `"true"` sets checked; anything else false | `OnClick` (toggles CheckBox) | `Checked` | — | — |
| `DateTimePicker` | round-trip ISO (`"o"`, invariant) | `DateTime.Parse` round-trip; invalid string is ignored | — | null | — | — |
| `ComboBox` / `ListBox` | `GetItemText(SelectedItem)` (honors `DisplayMember`) | select item whose `GetItemText` equals `value` (ordinal) | — | `SelectedIndex >= 0` | every item’s `GetItemText` | — |
| `TabControl` | `SelectedTab.Text` | selects the page whose `Text` equals `value` (ordinal) | — | `SelectedIndex >= 0` | every page's `Text` | — |
| `ToolStripItem` (ToolStripButton, ToolStripMenuItem, ToolStripLabel, ...) | `Text` | replaces `Text` | `PerformClick()` | — | — | — |
| `ListView` | — | — | — | — | — | columns from `Columns[i].Text`; cells from `Items[i].SubItems[j].Text` (no columns/Details view → one cell = `Items[i].Text`); `select_rows` sets `Items[i].Selected` |
| `DataGridView` | — | — | — | — | — | columns from `Columns[i].HeaderText`; cells from `Rows[i].Cells[j].Value` (`ToString()`), new-row placeholder skipped; `select_rows` sets `Rows[i].Selected` |
| `TextBoxBase` (TextBox, RichTextBox, …) | `Text` | replaces `Text` | — | null | — | — |

Anything else: read `Text`; read `Checked` then `Selected`; click via `OnClick(EventArgs)`.
A WinForms `Button` therefore `get`s its `Text` caption and `click`s via `OnClick`.

### ToolStrip / MenuStrip items

`ToolStripItem` (the base of `ToolStripButton`, `ToolStripMenuItem`, `ToolStripLabel`,
`ToolStripDropDownButton`, `ToolStripSplitButton`, and the `ToolStripComboBox`/`ToolStripTextBox`
wrappers) isn't a `Control` — its items live in a `ToolStrip`'s own `Items` collection, not
`Controls`, and a `ToolStripMenuItem`'s submenu lives in *its* `DropDownItems`. The walker
descends into both automatically whenever it crosses a `ToolStrip`/`MenuStrip`/`StatusStrip`
(or a subclass of one), so a toolbar's buttons and a menu's cascading items appear as ordinary
snapshot children — get/set/click/id-resolution (`Name`) all work exactly the same as any other
WinForms node. Before this, a `ToolStrip` subclass showed up as a childless leaf regardless of
how many buttons/menu items it actually held.

### WPF menus and closed context menus

A WPF `ContextMenu` is hosted in a separate `Popup`, so it is absent from its owner's visual
tree until somebody opens it. The walker treats the assigned `FrameworkElement.ContextMenu`
as a semantic child of that element and descends through `ContextMenu.Items` and nested
`MenuItem.Items` even while the menu is closed. Menu items inherit the owner's semantic region
(for example `Content`), and `click` raises their routed `Click` event and executes their WPF
command without needing to render the popup first. This makes right-click-only commands part
of the crawlable application structure instead of invisible implementation data.

Ordinary WPF `Menu.Items` are walked by the same semantic-items path because closed submenus
are also absent from the visual tree. Items that are already realized beneath an
`ItemsPresenter` are reference-deduplicated, so each command appears exactly once. A `Menu`
inside a `Content` region remains screen-owned even when its local XAML name is `menuBar`;
only shell-level menus/toolbars under `Application` are classified as `Global`.

### Custom controls

```csharp
[UiHookControl(ValueProperty = "Note", ClickMethod = "Activate", SelectedProperty = "IsActive", OptionsProperty = "Choices")]
```

- `get`/`set` go through that property (`set` converts the JSON string: bool, enum,
  DateTime round-trip, or `Convert.ChangeType` invariant).
- `click` invokes the named parameterless method (public or non-public).
- Snapshot `IsSelected` comes from the bool `SelectedProperty`.
- `options` enumerates `OptionsProperty` (an `IEnumerable`; each item `ToString()`).

A missing property/method name fails the request with `ok:false` and a message naming the type
and member.

## Hybrid trees

The walker switches framework at hosting boundaries, which is the whole point for apps mid
WinForms→WPF migration:

```
WPF Window
 └─ WindowsFormsHost          Framework=Wpf
     └─ WinForms Panel        Framework=WinForms
         ├─ WinForms Button   Framework=WinForms
         └─ ElementHost       Framework=WinForms
             └─ WPF TextBox   Framework=Wpf
```

`get` / `set` / `click` / `options` still key off **id only**; the server picks the right
convention from the live object's type. Drivers should not care which side of the host a
control lives on, as long as the id is stable.

The demo (`demo/UiHooksDemo`) reproduces exactly this 3-level nesting
(`SpellBox`/`TextBoxSpellCheck` shape) and exposes:

| Id | What it is |
|---|---|
| `WpfButton` | native WPF button; click sets the status line |
| `WpfCheckBox` | native WPF checkbox |
| `WpfTextBox` | native WPF text box |
| `WpfComboBox` | native WPF combo (`Dealer` / `Pit Boss` / `Supervisor`) |
| `WpfListView` | native WPF `ListView`+`GridView`, two columns (`Name`, `Role`), two rows |
| `WinFormsPanel` | WinForms panel inside `WindowsFormsHost` |
| `WinFormsListView` | WinForms `ListView` (Details view) inside that panel, two columns, two rows |
| `WinFormsButton` | WinForms button; click sets the status line |
| `NestedTextBox` | WPF `TextBox` inside `ElementHost` inside that panel |

## End-to-end examples

### PowerShell session against the demo

```powershell
dotnet build UiHooks.sln
$env:UIHOOKS_PIPE_NAME = "UiHooksDemoTest"
Start-Process .\demo\UiHooksDemo\bin\Debug\net9.0-windows\UiHooksDemo.exe

Start-Sleep -Seconds 2
$pipe = New-Object System.IO.Pipes.NamedPipeClientStream(
    ".", "UiHooksDemoTest", [System.IO.Pipes.PipeDirection]::InOut)
$pipe.Connect(5000)
$reader = New-Object System.IO.StreamReader($pipe)
$writer = New-Object System.IO.StreamWriter($pipe)
$writer.AutoFlush = $true

function Invoke-UiHook([string]$json) {
    $writer.WriteLine($json)
    $reader.ReadLine()
}

Invoke-UiHook '{"op":"list"}'
Invoke-UiHook '{"op":"snapshot","rootId":null}'
Invoke-UiHook '{"op":"get","id":"WpfTextBox"}'
Invoke-UiHook '{"op":"set","id":"WpfTextBox","value":"from pipe"}'
Invoke-UiHook '{"op":"get","id":"NestedTextBox"}'
Invoke-UiHook '{"op":"click","id":"WpfButton"}'
Invoke-UiHook '{"op":"set","id":"WpfCheckBox","value":"true"}'
Invoke-UiHook '{"op":"options","id":"WpfComboBox"}'
Invoke-UiHook '{"op":"set","id":"WpfComboBox","value":"Pit Boss"}'
Invoke-UiHook '{"op":"rows","id":"WpfListView"}'
Invoke-UiHook '{"op":"select_rows","id":"WpfListView","indices":[1]}'
Invoke-UiHook '{"op":"rows","id":"WinFormsListView"}'
Invoke-UiHook '{"op":"snapshot","rootId":"WinFormsPanel"}'
```

### Python session

```python
import json
from pathlib import Path

# pip install pywin32  — or use a tiny ctypes/win32 named-pipe helper.
# The protocol itself is just UTF-8 lines on a duplex pipe.

def rpc(writer, reader, **request):
    writer.write(json.dumps(request) + "\n")
    writer.flush()
    return json.loads(reader.readline())

# After connecting:
ids = rpc(w, r, op="list")["data"]
tree = rpc(w, r, op="snapshot", rootId=None)["data"]
rpc(w, r, op="set", id="WpfTextBox", value="hello")
roles = rpc(w, r, op="options", id="WpfComboBox")["data"]["values"]
rpc(w, r, op="set", id="WpfComboBox", value=roles[1])
rpc(w, r, op="click", id="WpfButton")
```

### Typical “fill a form and submit” sequence

```
{"op":"snapshot","rootId":null}          → find ids for the fields + submit button
{"op":"set","id":"textBoxFirstName","value":"John"}
{"op":"set","id":"textBoxLastName","value":"Smith"}
{"op":"options","id":"comboBoxRole"}     → pick a string from data.values
{"op":"set","id":"comboBoxRole","value":"Dealer"}
{"op":"set","id":"checkBoxActive","value":"true"}
{"op":"click","id":"buttonSave"}
{"op":"snapshot","rootId":null}          → assert new Value / IsVisible (dialog, status, grid row)
```

Always check `ok` before reading `data`. For `set` / `click` / `options`, check
`data.supported` if you need to know whether the control actually had a setter, click
handler, or options list.

## Logging

`UiHookServer` / `UiTreeWalker` take an optional `IUiHookLogger`. The default
(`TraceUiHookLogger`) writes to `System.Diagnostics.Trace`. A host app can supply its own to
route into its existing logging (UiHooks has no reference to any specific host's logging
framework). Walk failures (a node that throws while enumerating children or reading value)
are logged per-node and do not fail the whole snapshot.

## Security notes

- The pipe is ACL-restricted to the current Windows user.
- The named pipe carries element ids and values **already visible in the running UI**.
- Exception: `PasswordBox.Password` is readable via `get` / snapshot `Value`. Do not point a
  driver at a password field unless that is intentional.
- Production runs stay inert if `UIHOOKS_PIPE_NAME` is unset.

## Build & test

```powershell
dotnet build UiHooks.sln
dotnet test tests/UiHooks.Tests/UiHooks.Tests.csproj
```

## Out of scope here (future, separate work)

- Wiring `UiHookServer.StartIfEnabled()` into a specific host app's startup, and annotating
  that app's actual custom controls with `[UiHookControl(...)]` — deliberately a separate
  commit per app/version, since the set of custom controls needing annotation differs between
  versions.
- Hooking the `uitest` Go tooling in this repo up to consume this pipe as an alternative to its
  current UIA-only `platform.Driver` — it has no pluggable backend today, so that's a larger,
  separate effort.
- A `select` / `getSelected` pipe op. Selection is already on the snapshot (`IsSelected`) and
  writable via `set` for toggle/list controls. Dropdown choices are listed with `options`.
- Multi-client pipes, request ids, or event push (focus-changed, tree-changed).
