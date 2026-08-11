# UiHooks

A small, opt-in .NET library for driving a running WPF/WinForms app deterministically, as an
alternative to OS-level UI Automation (UIA). It has three pieces:

1. **`UiHookControlAttribute`** — marks a *custom control class* whose value/click/selection
   semantics aren't standard, so the walker knows how to read/write/invoke it. Standard
   controls (Button, TextBox, CheckBox, ComboBox, DateTimePicker, ...) never need this.
2. **`UiTreeWalker`** — walks a live control tree and produces a plain-data `ElementSnapshot`
   tree, plus get/set/click/select actions against the live controls. It switches strategy
   whenever it crosses a `WindowsFormsHost` (WinForms embedded in WPF) or `ElementHost` (WPF
   embedded in WinForms) boundary, so a hybrid tree — nested arbitrarily deep — is fully
   walkable.
3. **`UiHookServer`** — serves the walker over an in-process named pipe as newline-delimited
   JSON, so an external driver can attach to a *running* instance of the app and
   snapshot/interact with it without UIA.

Built to let two builds of the same app (e.g. two points along a WinForms→WPF migration) be
compared for feature regressions without relying on flaky screen-coordinate/UIA-tree automation.

## Project layout

```
src/UiHooks/            The library (net9.0-windows, WPF + WinForms)
tests/UiHooks.Tests/     NUnit tests (walker boundary-crossing, attribute resolution)
demo/UiHooksDemo/        A small hybrid WPF/WinForms app for manually exercising the pipe
```

## Usage

### 1. Marking a custom control (only needed for non-standard controls)

```csharp
using UiHooks;

[UiHookControl(
    ValueProperty = nameof(Note),
    ClickMethod = nameof(Activate),
    SelectedProperty = nameof(IsActive))]
public class CustomNoteControl : ContentControl
{
    public string Note { get; set; } = "";
    public bool IsActive { get; private set; }
    public void Activate() { IsActive = true; /* ... */ }
}
```

`Inherited = true`, so subclasses pick it up too. Any slot left unset (`ValueProperty`,
`ClickMethod`, `SelectedProperty`) falls back to the built-in convention/reflection default for
that slot. `[UiHookControl(Ignore = true)]` excludes a container's entire subtree from both the
snapshot and the live id lookup — useful for decorative/internal panels.

### 2. Walking a tree directly (in-process)

```csharp
using UiHooks;

var walker = new UiTreeWalker();
var snapshot = walker.WalkWpf(someWindowOrPanel); // or walker.WalkWinForms(someControl)

string? value = walker.Get(snapshot, "SaveButton");
walker.Set(snapshot, "NotesBox", "new text");
walker.Click(snapshot, "SaveButton");
```

`snapshot.Root` is the plain-data `ElementSnapshot` tree (safe to serialize/diff between two
app versions). Ids come from `AutomationProperties.AutomationId` (WPF) / `Control.Name`
(WinForms) when set, else a positional fallback path like
`MainWindow/Grid[0]/StackPanel[2]/Button[1]` — every element gets an id even before any
explicit naming pass.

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

Then from a driver process, connect and send newline-delimited JSON:

```powershell
$pipe = New-Object System.IO.Pipes.NamedPipeClientStream(".", "MyApp.UiHooks", [System.IO.Pipes.PipeDirection]::InOut)
$pipe.Connect(5000)
$reader = New-Object System.IO.StreamReader($pipe)
$writer = New-Object System.IO.StreamWriter($pipe)
$writer.AutoFlush = $true

$writer.WriteLine('{"op":"snapshot","rootId":null}')
$reader.ReadLine()
```

**Protocol** — one JSON object per line, request in, response out:

| Request | Response |
|---|---|
| `{"op":"list"}` | `{"ok":true,"data":["id1","id2",...]}` — every known element id |
| `{"op":"snapshot","rootId":null}` | `{"ok":true,"data":{ElementSnapshot tree}}` — full tree, or the subtree rooted at `rootId` |
| `{"op":"get","id":".."}` | `{"ok":true,"data":"current value"}` |
| `{"op":"set","id":"..","value":".."}` | `{"ok":true,"data":{"supported":true\|false}}` |
| `{"op":"click","id":".."}` | `{"ok":true,"data":{"supported":true\|false}}` |

Failures (unknown id, bad op, an attribute referencing a missing property/method, etc.) come
back as `{"ok":false,"error":"..."}` instead of throwing across the pipe.

The pipe is ACL-restricted to the current Windows user, and the accept loop and every request
handler are wrapped in try/catch with logging (see `IUiHookLogger`) — a bad client or a
misbehaving control can't take the host app down. The named pipe carries only element ids and
values already visible in the running UI — no credentials or secrets flow over it.

### Logging

`UiHookServer`/`UiTreeWalker` take an optional `IUiHookLogger`. The default
(`TraceUiHookLogger`) writes to `System.Diagnostics.Trace`. A host app can supply its own to
route into its existing logging (UiHooks has no reference to any specific host's logging
framework, since it's meant to be embedded in different apps).

## Build & test

```powershell
dotnet build UiHooks.sln
dotnet test tests/UiHooks.Tests/UiHooks.Tests.csproj
```

Try the demo end-to-end:

```powershell
$env:UIHOOKS_PIPE_NAME = "UiHooksDemoTest"
& .\demo\UiHooksDemo\bin\Debug\net9.0-windows\UiHooksDemo.exe
# then connect with a NamedPipeClientStream as shown above and send:
#   {"op":"list"}
#   {"op":"get","id":"WpfTextBox"}
#   {"op":"click","id":"WpfButton"}
```

The demo reproduces the real 3-level hybrid nesting this library was built for (WPF Window →
`WindowsFormsHost` → WinForms `Panel` → `ElementHost` → WPF `TextBox`), matching
BiometricaVisualCasino6UI's `SpellBox`/`TextBoxSpellCheck` pattern.

## Out of scope here (future, separate work)

- Wiring `UiHookServer.StartIfEnabled()` into a specific host app's startup, and annotating
  that app's actual custom controls with `[UiHookControl(...)]` — deliberately a separate
  commit per app/version, since the set of custom controls needing annotation differs between
  versions.
- Hooking the `uitest` Go tooling in this repo up to consume this pipe as an alternative to its
  current UIA-only `platform.Driver` — it has no pluggable backend today, so that's a larger,
  separate effort.
