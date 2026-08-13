using System;
using System.Collections.Generic;
using System.IO;
using System.IO.Pipes;
using System.Linq;
using System.Runtime.InteropServices;
using System.Security.AccessControl;
using System.Security.Principal;
using System.Text;
using System.Text.Json;
using System.Text.Json.Nodes;
using System.Text.Json.Serialization;
using System.Threading;
using System.Threading.Tasks;
using System.Windows;
using System.Windows.Threading;
using UiHooks.Logging;

namespace UiHooks;

/// <summary>
/// In-process automation server: exposes <see cref="UiTreeWalker"/> over a named pipe as
/// newline-delimited JSON, so an external driver can attach to a *running* instance of the
/// host app and snapshot/get/set/click its controls without OS-level UI Automation.
///
/// Completely inert unless explicitly started — <see cref="StartIfEnabled"/> only listens
/// when the <c>UIHOOKS_PIPE_NAME</c> environment variable is set, so embedding this in a
/// host app has zero effect on normal/production runs.
///
/// Protocol: one JSON object per line, request in, response out.
/// Requests:  {"op":"snapshot","rootId":null} | {"op":"list"} | {"op":"get","id":".."}
///          | {"op":"set","id":"..","value":".."} | {"op":"click","id":".."}
///          | {"op":"options","id":".."} | {"op":"rows","id":".."}
///          | {"op":"select_rows","id":"..","indices":[0,1]}
///          | {"op":"windows"} | {"op":"focus_window","window":".."|null}
///          | {"op":"close_window","window":".."}
/// Responses: {"ok":true,"data":...} | {"ok":false,"error":".."}
///
/// All ops except windows/focus_window/close_window operate against whichever
/// window is currently focused (see <see cref="FocusWindow"/>) — the root
/// passed to <see cref="StartIfEnabled"/> until focus_window changes it. This
/// lets a driver walk into a second top-level window (a dialog or modeless
/// form the main root can't see — a real, if rare, gap since WPF's visual
/// tree only covers one root) without any other op needing a window
/// parameter: snapshot/get/set/click/options/rows/select_rows are unchanged.
/// </summary>
public sealed class UiHookServer : IDisposable
{
    private readonly string _pipeName;
    private readonly Func<DependencyObject> _rootProvider;
    private readonly Dispatcher _dispatcher;
    private readonly IUiHookLogger _logger;
    private readonly UiTreeWalker _walker;
    private readonly CancellationTokenSource _cts = new();
    private Task? _acceptLoopTask;

    /// <summary>
    /// The window/form ops (get/set/click/snapshot/...) currently target, set
    /// via <see cref="FocusWindow"/>. Null means "the default root" (whatever
    /// <see cref="_rootProvider"/> returns) — a WPF <see cref="Window"/> or a
    /// WinForms <see cref="System.Windows.Forms.Form"/> once focused elsewhere.
    /// Only ever read/written from dispatcher-marshaled request handling, so
    /// (like the rest of this class's per-connection state) it needs no
    /// separate locking: the pipe accepts one client at a time and requests
    /// on that client are handled strictly one at a time.
    /// </summary>
    private object? _currentWindow;

    /// <summary>
    /// <c>MaxDepth</c> is raised well past System.Text.Json's default of 64: a real app's WPF
    /// visual tree routinely nests deeper than that in control-template chrome alone (see the
    /// demo app's own ListView, ~15 levels by itself) long before reaching actual controls —
    /// the walker builds a strict tree via top-down recursion with no back-references, so this
    /// is never an actual cycle, just legitimate depth.
    /// </summary>
    internal static readonly JsonSerializerOptions JsonOptions = new()
    {
        Converters = { new JsonStringEnumConverter() },
        MaxDepth = 1024
    };

    private UiHookServer(string pipeName, Func<DependencyObject> rootProvider, Dispatcher dispatcher, IUiHookLogger logger)
    {
        _pipeName = pipeName;
        _rootProvider = rootProvider;
        _dispatcher = dispatcher;
        _logger = logger;
        _walker = new UiTreeWalker(logger);
    }

    /// <summary>
    /// Starts listening if <c>UIHOOKS_PIPE_NAME</c> is set; otherwise returns null and does nothing.
    /// <paramref name="rootProvider"/> is invoked fresh on every request (on <paramref name="dispatcher"/>),
    /// so it should just return the current root, e.g. <c>() =&gt; Application.Current.MainWindow</c>.
    /// Currently supports a single WPF root; snapshots descend into any hosted WinForms subtree
    /// automatically (see <see cref="UiTreeWalker"/>).
    /// </summary>
    public static UiHookServer? StartIfEnabled(Func<DependencyObject> rootProvider, IUiHookLogger? logger = null, Dispatcher? dispatcher = null)
    {
        var pipeName = Environment.GetEnvironmentVariable("UIHOOKS_PIPE_NAME");
        if (string.IsNullOrEmpty(pipeName))
        {
            return null;
        }

        var server = new UiHookServer(pipeName, rootProvider, dispatcher ?? Dispatcher.CurrentDispatcher, logger ?? TraceUiHookLogger.Instance);
        server.Start();
        return server;
    }

    private void Start()
    {
        _acceptLoopTask = Task.Run(() => AcceptLoopAsync(_cts.Token));
    }

    private async Task AcceptLoopAsync(CancellationToken token)
    {
        try
        {
            while (!token.IsCancellationRequested)
            {
                try
                {
                    using var pipe = CreatePipeServerStream();
                    await pipe.WaitForConnectionAsync(token);
                    await HandleClientAsync(pipe, token);
                }
                catch (OperationCanceledException)
                {
                    // shutting down
                }
                catch (Exception ex)
                {
                    _logger.Log("UiHookServer", "Client session failed", ex);
                }
            }
        }
        catch (Exception ex)
        {
            _logger.Log("UiHookServer", "Accept loop terminated unexpectedly", ex);
        }
    }

    private NamedPipeServerStream CreatePipeServerStream()
    {
        var security = new PipeSecurity();
        var currentUser = WindowsIdentity.GetCurrent().User;
        if (currentUser is not null)
        {
            security.AddAccessRule(new PipeAccessRule(currentUser, PipeAccessRights.ReadWrite, AccessControlType.Allow));
        }

        return NamedPipeServerStreamAcl.Create(
            _pipeName,
            PipeDirection.InOut,
            maxNumberOfServerInstances: 1,
            PipeTransmissionMode.Byte,
            PipeOptions.Asynchronous,
            inBufferSize: 0,
            outBufferSize: 0,
            pipeSecurity: security);
    }

    private async Task HandleClientAsync(NamedPipeServerStream pipe, CancellationToken token)
    {
        using var reader = new StreamReader(pipe, Encoding.UTF8, false, 4096, leaveOpen: true);
        await using var writer = new StreamWriter(pipe, new UTF8Encoding(false), 4096, leaveOpen: true) { AutoFlush = true };

        while (!token.IsCancellationRequested && pipe.IsConnected)
        {
            var line = await reader.ReadLineAsync(token);
            if (line is null)
            {
                break;
            }

            if (string.IsNullOrWhiteSpace(line))
            {
                continue;
            }

            var response = await HandleRequestAsync(line);
            await writer.WriteLineAsync(response);
        }
    }

    private async Task<string> HandleRequestAsync(string line)
    {
        try
        {
            var request = JsonNode.Parse(line)?.AsObject() ?? throw new InvalidOperationException("Empty request.");
            var op = request["op"]?.GetValue<string>() ?? throw new InvalidOperationException("Missing 'op'.");

            object? data = op switch
            {
                "snapshot" => await OnDispatcherAsync(() => Snapshot(request["rootId"]?.GetValue<string>())),
                "list" => await OnDispatcherAsync(() => (object?)CurrentSnapshot().LiveElementsById.Keys.ToArray()),
                "get" => await OnDispatcherAsync(() => (object?)_walker.Get(CurrentSnapshot(), RequireId(request))),
                "set" => await OnDispatcherAsync(() => (object?)new { supported = _walker.Set(CurrentSnapshot(), RequireId(request), request["value"]?.GetValue<string>()) }),
                "click" => await OnDispatcherAsync(() => (object?)new { supported = _walker.Click(CurrentSnapshot(), RequireId(request)) }),
                "options" => await OnDispatcherAsync(() => Options(RequireId(request))),
                "rows" => await OnDispatcherAsync(() => Rows(RequireId(request))),
                "select_rows" => await OnDispatcherAsync(() => (object?)new { supported = _walker.SetSelectedRows(CurrentSnapshot(), RequireId(request), RequireIndices(request)) }),
                "windows" => await OnDispatcherAsync(() => (object?)Windows()),
                "focus_window" => await OnDispatcherAsync(() => FocusWindow(request["window"]?.GetValue<string>())),
                "close_window" => await OnDispatcherAsync(() => CloseWindow(RequireWindowId(request))),
                _ => throw new InvalidOperationException($"Unknown op '{op}'.")
            };

            return JsonSerializer.Serialize(new { ok = true, data }, JsonOptions);
        }
        catch (Exception ex)
        {
            _logger.Log("UiHookServer", "Request failed", ex);
            return JsonSerializer.Serialize(new { ok = false, error = ex.Message }, JsonOptions);
        }
    }

    private UiSnapshotResult CurrentSnapshot() => _currentWindow switch
    {
        null => _walker.WalkWpf(_rootProvider()),
        Window w => _walker.WalkWpf(w),
        System.Windows.Forms.Form f => _walker.WalkWinForms(f),
        _ => throw new InvalidOperationException("Unsupported focused window type.")
    };

    [DllImport("user32.dll")]
    private static extern bool EnumWindows(EnumWindowsProc lpEnumFunc, IntPtr lParam);

    private delegate bool EnumWindowsProc(IntPtr hWnd, IntPtr lParam);

    [DllImport("user32.dll")]
    private static extern int GetWindowThreadProcessId(IntPtr hWnd, out int lpdwProcessId);

    [DllImport("user32.dll")]
    private static extern bool IsWindowVisible(IntPtr hWnd);

    [DllImport("user32.dll")]
    private static extern int GetWindowTextLength(IntPtr hWnd);

    [DllImport("user32.dll", CharSet = CharSet.Unicode)]
    private static extern int GetWindowText(IntPtr hWnd, StringBuilder lpString, int nMaxCount);

    [DllImport("user32.dll")]
    private static extern IntPtr PostMessage(IntPtr hWnd, uint msg, IntPtr wParam, IntPtr lParam);

    [DllImport("user32.dll")]
    private static extern IntPtr GetDlgItem(IntPtr hDlg, int nIDDlgItem);

    private const uint WM_CLOSE = 0x0010;
    private const uint BM_CLICK = 0x00F5;

    // Standard Win32 dialog control ids (winuser.h) — MessageBox.Show, both
    // the WinForms and WPF ones, ultimately create a native dialog with its
    // buttons at these exact ids regardless of which managed API called it,
    // so GetDlgItem reliably finds them without knowing anything about the
    // dialog's actual text/type. Preference order below picks the
    // non-destructive dismissal: "No"/"Cancel" over "Yes"/"OK" wherever a
    // dialog offers a choice, since a scratch crawl session should never
    // actually persist "unsaved changes" it triggered by clicking around.
    private const int IDNO = 7;
    private const int IDCANCEL = 2;
    private const int IDOK = 1;

    /// <summary>
    /// A top-level window found by <see cref="AllOpenWindows"/> that isn't a
    /// WPF <see cref="Window"/> or WinForms <see cref="System.Windows.Forms.Form"/> —
    /// confirmed live: <c>MessageBox.Show</c> and <c>OpenFileDialog.ShowDialog</c>
    /// both create real, visible, closeable top-level HWNDs that resolve to
    /// neither managed type (they're COM/common-dialog-hosted, not a Window
    /// or Form instance) — silently invisible to every op here before this,
    /// left accumulating on screen with no way for a caller to detect or
    /// close them. There's no managed control tree to walk for one of these
    /// (no snapshot/get/set/click support, by design), only enough to report
    /// its existence and force it closed.
    /// </summary>
    private sealed class NativeWindowHandle
    {
        public IntPtr Handle { get; }
        public NativeWindowHandle(IntPtr handle) => Handle = handle;
    }

    /// <summary>
    /// Every currently open top-level window in the process, found via raw
    /// Win32 <c>EnumWindows</c> rather than <see cref="Application.Current"/>.Windows
    /// or <see cref="System.Windows.Forms.Application.OpenForms"/> — deliberately:
    /// a host that only ever calls the WinForms <c>Application.Run()</c> overload
    /// (as both VisualCasino builds do) never constructs a <see cref="System.Windows.Application"/>
    /// at all, so <c>Application.Current</c> stays null for the process's entire
    /// lifetime and its <c>.Windows</c> collection never exists — silently
    /// hiding every WPF dialog/form (confirmed live: DailyLogFormWpf, a WPF
    /// <see cref="Window"/>, was invisible this way even though it was
    /// genuinely open). Win32-level enumeration needs no cooperation from
    /// either framework's Application object, only that the window is a real,
    /// visible top-level HWND belonging to this process — true regardless of
    /// which message-pump overload the host happens to use.
    /// </summary>
    /// <summary>
    /// Every visible top-level HWND belonging to this process, in pure Win32
    /// terms — no WPF/WinForms interop calls, so (unlike <see cref="AllOpenWindows"/>)
    /// this is safe to call from a background thread, not just the UI
    /// thread. Used by the dialog-auto-dismiss watcher in
    /// <see cref="CloseWindow"/>, which necessarily runs concurrently with a
    /// window's own (possibly blocked) Close() call on the UI thread.
    /// </summary>
    private static List<IntPtr> EnumerateProcessTopLevelHandles()
    {
        var pid = Environment.ProcessId;
        var handles = new List<IntPtr>();
        EnumWindows((hWnd, _) =>
        {
            GetWindowThreadProcessId(hWnd, out var windowPid);
            if (windowPid == pid && IsWindowVisible(hWnd))
            {
                handles.Add(hWnd);
            }
            return true;
        }, IntPtr.Zero);
        return handles;
    }

    private static IEnumerable<object> AllOpenWindows()
    {
        foreach (var hWnd in EnumerateProcessTopLevelHandles())
        {
            // HwndSource maps a live WPF Window's HWND back to it directly —
            // no dependency on Application.Current existing. Checked first
            // since WindowsFormsHost means a WinForms Control.FromHandle
            // lookup could theoretically resolve *something* even under a
            // WPF-owned HWND in edge cases; a WPF root window itself never
            // has a WinForms Form as an alternate identity, so order is safe.
            if (System.Windows.Interop.HwndSource.FromHwnd(hWnd)?.RootVisual is Window w)
            {
                yield return w;
            }
            else if (System.Windows.Forms.Control.FromHandle(hWnd) is System.Windows.Forms.Form f)
            {
                yield return f;
            }
            else
            {
                yield return new NativeWindowHandle(hWnd);
            }
        }
    }

    private static string GetTitle(object window) => window switch
    {
        Window w => w.Title ?? string.Empty,
        System.Windows.Forms.Form f => f.Text,
        NativeWindowHandle n => GetNativeWindowText(n.Handle),
        _ => string.Empty
    };

    private static string GetNativeWindowText(IntPtr hWnd)
    {
        var length = GetWindowTextLength(hWnd);
        if (length <= 0)
        {
            return string.Empty;
        }

        var buffer = new StringBuilder(length + 1);
        GetWindowText(hWnd, buffer, buffer.Capacity);
        return buffer.ToString();
    }

    /// <summary>
    /// The window's HWND, hex-encoded — stable for the window's lifetime,
    /// globally unique within the process, and requires no bookkeeping on
    /// this class's part (unlike an incrementing counter, which would need
    /// its own cleanup when a window closes without going through
    /// <see cref="CloseWindow"/>, e.g. the user closing it manually).
    /// </summary>
    private static string WindowId(object window) => window switch
    {
        Window w => new System.Windows.Interop.WindowInteropHelper(w).Handle.ToInt64().ToString("X"),
        System.Windows.Forms.Form f => f.Handle.ToInt64().ToString("X"),
        NativeWindowHandle n => n.Handle.ToInt64().ToString("X"),
        _ => throw new InvalidOperationException("Unsupported window type.")
    };

    private static object? FindWindow(string windowId) =>
        AllOpenWindows().FirstOrDefault(w => WindowId(w) == windowId);

    private object[] Windows()
    {
        var main = _rootProvider();
        var result = new List<object>();
        foreach (var w in AllOpenWindows())
        {
            result.Add(new
            {
                id = WindowId(w),
                title = GetTitle(w),
                typeName = w switch
                {
                    NativeWindowHandle => "(native dialog)",
                    _ => w.GetType().FullName ?? w.GetType().Name
                },
                framework = w switch
                {
                    System.Windows.Forms.Form => "WinForms",
                    Window => "Wpf",
                    _ => "Native"
                },
                isMain = ReferenceEquals(w, main)
            });
        }

        return result.ToArray();
    }

    private object FocusWindow(string? windowId)
    {
        if (windowId is null)
        {
            _currentWindow = null;
            return new { focused = true };
        }

        _currentWindow = FindWindow(windowId) ?? throw new KeyNotFoundException($"No open window with id '{windowId}'.");
        return new { focused = true };
    }

    /// <summary>
    /// Closes a window by id via its own Close() — not a raw WM_CLOSE — so any
    /// Closing/FormClosing handler the host wired up still runs normally. If it
    /// was the focused window, focus resets to the default root so a caller
    /// that forgets to explicitly call focus_window(null) afterward doesn't
    /// keep talking to a now-disposed window.
    ///
    /// Closing a window can itself trigger a blocking confirmation — found
    /// live crawling VisualCasino's SIN Alert forms: their Closing handler
    /// shows its own "Do you want to save your changes?" MessageBox, which
    /// blocks Close() (and therefore this whole call, and without the watcher
    /// below, every open window behind it too) until a human answers it. A
    /// background watcher runs concurrently with Close() — on a thread pool
    /// thread, not the UI thread Close() is blocking — and auto-dismisses any
    /// *new* native dialog that appears while closing, picking the
    /// non-destructive answer (see DismissIfDialog): a scratch crawl session
    /// should never actually persist "unsaved changes" it triggered by
    /// clicking around.
    /// </summary>
    private object CloseWindow(string windowId)
    {
        var target = FindWindow(windowId);
        if (target is null)
        {
            return new { closed = false };
        }

        if (ReferenceEquals(target, _currentWindow))
        {
            _currentWindow = null;
        }

        var knownHandles = new HashSet<IntPtr>(EnumerateProcessTopLevelHandles());
        using var watcherCts = new CancellationTokenSource();
        _ = Task.Run(() => AutoDismissNewDialogs(knownHandles, watcherCts.Token));

        try
        {
            switch (target)
            {
                case Window w:
                    w.Close();
                    break;
                case System.Windows.Forms.Form f:
                    f.Close();
                    break;
                case NativeWindowHandle n:
                    // No managed Close() exists for a native common dialog
                    // (MessageBox, OpenFileDialog, ...) — WM_CLOSE is what its
                    // own X button / Cancel effectively sends. Posted, not
                    // sent, so this doesn't block waiting for the dialog's
                    // own (likely modal) message loop to process it.
                    PostMessage(n.Handle, WM_CLOSE, IntPtr.Zero, IntPtr.Zero);
                    break;
            }
        }
        finally
        {
            watcherCts.Cancel();
        }

        return new { closed = true };
    }

    /// <summary>
    /// Polls for new top-level HWNDs (not in <paramref name="knownHandles"/>)
    /// for a few seconds and dismisses each one found — pure Win32, safe from
    /// any thread. Bounded below <see cref="DispatcherTimeout"/> so this
    /// watcher itself doesn't outlive the CloseWindow call that started it by
    /// much (harmless if it does — <paramref name="token"/> and the loop's
    /// own deadline both end it either way).
    /// </summary>
    private static void AutoDismissNewDialogs(HashSet<IntPtr> knownHandles, CancellationToken token)
    {
        try
        {
            var deadline = DateTime.UtcNow.AddSeconds(4);
            while (DateTime.UtcNow < deadline && !token.IsCancellationRequested)
            {
                foreach (var hWnd in EnumerateProcessTopLevelHandles())
                {
                    if (knownHandles.Add(hWnd))
                    {
                        DismissIfDialog(hWnd);
                    }
                }
                Thread.Sleep(150);
            }
        }
        catch
        {
            // Best-effort background watcher — nobody awaits this Task, so an
            // unhandled exception here must not escape and become an
            // unobserved task exception. Worst case: a dialog goes
            // un-dismissed, same as before this watcher existed.
        }
    }

    /// <summary>
    /// Best-effort: if hWnd is a native MessageBox-style dialog, click its
    /// No/Cancel/OK button (first one found, in that preference order) via
    /// GetDlgItem + BM_CLICK — standard Win32 dialog control ids that both
    /// System.Windows.Forms.MessageBox and System.Windows.MessageBox create
    /// identically under the hood, regardless of which one a caller used. A
    /// non-dialog window (no child at any of these ids) is silently left
    /// alone — this only ever acts on genuine native dialogs.
    /// </summary>
    private static void DismissIfDialog(IntPtr hWnd)
    {
        foreach (var buttonId in new[] { IDNO, IDCANCEL, IDOK })
        {
            var button = GetDlgItem(hWnd, buttonId);
            if (button != IntPtr.Zero)
            {
                PostMessage(button, BM_CLICK, IntPtr.Zero, IntPtr.Zero);
                return;
            }
        }
    }

    private static string RequireWindowId(JsonObject request) =>
        request["window"]?.GetValue<string>() ?? throw new InvalidOperationException("Missing 'window'.");

    private object Options(string id)
    {
        var values = _walker.GetOptions(CurrentSnapshot(), id);
        return new { supported = values is not null, values = values ?? Array.Empty<string>() };
    }

    private object Rows(string id)
    {
        var data = _walker.GetListData(CurrentSnapshot(), id);
        return new
        {
            supported = data is not null,
            columns = data?.Columns ?? Array.Empty<string>(),
            rows = data?.Rows ?? Array.Empty<IReadOnlyList<string>>(),
            selectedIndices = data?.SelectedIndices ?? Array.Empty<int>()
        };
    }

    private ElementSnapshot Snapshot(string? rootId)
    {
        var result = CurrentSnapshot();
        if (rootId is null)
        {
            return result.Root;
        }

        return FindSnapshot(result.Root, rootId)
               ?? throw new KeyNotFoundException($"No element with id '{rootId}'.");
    }

    private static ElementSnapshot? FindSnapshot(ElementSnapshot node, string idOrPath)
    {
        if (node.Path == idOrPath || node.Id == idOrPath)
        {
            return node;
        }

        foreach (var child in node.Children)
        {
            if (FindSnapshot(child, idOrPath) is { } found)
            {
                return found;
            }
        }

        return null;
    }

    private static string RequireId(JsonObject request) =>
        request["id"]?.GetValue<string>() ?? throw new InvalidOperationException("Missing 'id'.");

    private static IReadOnlyList<int> RequireIndices(JsonObject request)
    {
        var array = request["indices"]?.AsArray() ?? throw new InvalidOperationException("Missing 'indices'.");
        var indices = new List<int>(array.Count);
        foreach (var value in array)
        {
            indices.Add(value?.GetValue<int>() ?? throw new InvalidOperationException("'indices' must be an array of integers."));
        }

        return indices;
    }

    /// <summary>
    /// How long a single request waits for the UI thread before giving up.
    /// Real, confirmed cause this defends against: a control's click handler
    /// can block the dispatcher indefinitely without ever calling the "obvious"
    /// blocking APIs (<c>MessageBox.Show</c>, <c>Window.ShowDialog</c>) — found
    /// live in VisualCasino's "New Daily Log": its handler calls a hand-rolled
    /// <c>ShowModal()</c> that does <c>Dispatcher.PushFrame(frame)</c> and only
    /// returns once a human closes that window. Neither the ellipsis heuristic
    /// nor a denylist word can catch this from the outside — it isn't visible
    /// in the control's label at all, only in its handler's implementation.
    /// </summary>
    private static readonly TimeSpan DispatcherTimeout = TimeSpan.FromSeconds(5);

    /// <summary>
    /// Runs <paramref name="action"/> on the UI thread and waits up to
    /// <see cref="DispatcherTimeout"/> for it to finish. On timeout this
    /// throws (surfaced to the caller as a normal <c>{"ok":false,...}</c>
    /// response) rather than waiting forever — critically, it does NOT cancel
    /// or await the underlying <see cref="DispatcherOperation"/> further; that
    /// operation keeps running (or stays permanently blocked, e.g. inside a
    /// hand-rolled modal pump) on the dispatcher in the background, and its
    /// eventual result/exception is simply never observed. This is what keeps
    /// the *pipe connection* itself usable afterward: without this, the one
    /// request that hangs would keep <see cref="HandleClientAsync"/>'s loop
    /// from ever reading the next line, wedging every future request on this
    /// connection too — confirmed live, not theoretical.
    /// </summary>
    private async Task<T> OnDispatcherAsync<T>(Func<T> action)
    {
        var dispatcherTask = _dispatcher.InvokeAsync(action).Task;
        var completed = await Task.WhenAny(dispatcherTask, Task.Delay(DispatcherTimeout));
        if (completed != dispatcherTask)
        {
            throw new TimeoutException(
                $"UI thread did not respond within {DispatcherTimeout.TotalSeconds:0}s — " +
                "the action may have opened a dialog or otherwise blocked the dispatcher.");
        }

        return await dispatcherTask;
    }

    public void Dispose()
    {
        _cts.Cancel();
        try
        {
            _acceptLoopTask?.Wait(TimeSpan.FromSeconds(2));
        }
        catch (Exception ex) when (ex is AggregateException or OperationCanceledException)
        {
            // expected on cancellation during shutdown
        }

        _cts.Dispose();
    }
}
