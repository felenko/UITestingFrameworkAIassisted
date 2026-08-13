using System;
using System.IO;
using System.IO.Pipes;
using System.Linq;
using System.Text;
using System.Text.Json.Nodes;
using System.Threading;
using System.Windows;
using System.Windows.Threading;
using UiHooks;
using WinForms = System.Windows.Forms;

namespace UiHooks.Tests;

// Exercises the "windows"/"focus_window"/"close_window" ops end to end over a
// real named pipe — unlike the rest of this suite (which drives UiTreeWalker
// directly), these ops live entirely in UiHookServer's request dispatch, so
// there's no lower-level seam to unit test them through. This is exactly the
// protocol surface internal/core/crawl's Engine uses (via the Go uihooks
// client) to explore a dialog/modeless form a fixed root can never see and
// close it afterward, so it's worth the extra weight of a live server+pipe
// per test.
//
// The default root here is a plain WPF Window, never Show()n and with no
// System.Windows.Application constructed — constructing an Application is
// process-global and singleton-guarded, too easy to destabilize the rest of
// this test assembly for what it would buy here. That means the root itself
// never appears in a live "windows" listing (Application.Current is null, so
// AllOpenWindows' WPF branch yields nothing) — these tests cover the
// WinForms Form side of window enumeration/focus/close instead, plus
// focus/reset round-tripping back to the default root, which together
// exercise the same code paths a real dialog (WinForms, in both VC apps'
// case) would.
[TestFixture]
public class WindowOpsTests
{
    private Thread? _uiThread;
    private Dispatcher? _dispatcher;
    private Window? _root;
    private UiHookServer? _server;
    private string _pipeName = "";
    private NamedPipeClientStream? _pipe;
    private StreamReader? _reader;
    private StreamWriter? _writer;

    [SetUp]
    public void SetUp()
    {
        _pipeName = "UiHooksTest_" + Guid.NewGuid().ToString("N");

        var ready = new ManualResetEventSlim();
        _uiThread = new Thread(() =>
        {
            _root = new Window { Title = "Root" };
            _dispatcher = Dispatcher.CurrentDispatcher;
            Environment.SetEnvironmentVariable("UIHOOKS_PIPE_NAME", _pipeName);
            _server = UiHookServer.StartIfEnabled(() => _root);
            Environment.SetEnvironmentVariable("UIHOOKS_PIPE_NAME", null);
            ready.Set();
            Dispatcher.Run();
        });
        _uiThread.SetApartmentState(ApartmentState.STA);
        _uiThread.IsBackground = true;
        _uiThread.Start();

        if (!ready.Wait(TimeSpan.FromSeconds(5)))
        {
            throw new TimeoutException("UI thread did not start the UiHookServer in time.");
        }

        _pipe = new NamedPipeClientStream(".", _pipeName, PipeDirection.InOut, PipeOptions.Asynchronous);
        _pipe.Connect((int)TimeSpan.FromSeconds(5).TotalMilliseconds);
        _reader = new StreamReader(_pipe, Encoding.UTF8, false, 4096, leaveOpen: true);
        _writer = new StreamWriter(_pipe, new UTF8Encoding(false), 4096, leaveOpen: true) { AutoFlush = true };
    }

    [TearDown]
    public void TearDown()
    {
        _reader?.Dispose();
        _writer?.Dispose();
        _pipe?.Dispose();
        _dispatcher?.InvokeShutdown();
        _uiThread?.Join(TimeSpan.FromSeconds(5));
        _server?.Dispose();
    }

    private JsonObject Send(object request)
    {
        _writer!.WriteLine(System.Text.Json.JsonSerializer.Serialize(request));
        var line = _reader!.ReadLine() ?? throw new InvalidOperationException("Pipe closed with no response.");
        var response = JsonNode.Parse(line)!.AsObject();
        if (response["ok"]!.GetValue<bool>() != true)
        {
            throw new InvalidOperationException("Request failed: " + response["error"]);
        }
        return response["data"]!.AsObject();
    }

    // Unlike Send/SendForArray, does not throw on ok:false — needed to assert
    // on a timeout's error response itself, rather than treating it as a test
    // failure.
    private JsonObject SendRaw(object request)
    {
        _writer!.WriteLine(System.Text.Json.JsonSerializer.Serialize(request));
        var line = _reader!.ReadLine() ?? throw new InvalidOperationException("Pipe closed with no response.");
        return JsonNode.Parse(line)!.AsObject();
    }

    private JsonArray SendForArray(object request)
    {
        _writer!.WriteLine(System.Text.Json.JsonSerializer.Serialize(request));
        var line = _reader!.ReadLine() ?? throw new InvalidOperationException("Pipe closed with no response.");
        var response = JsonNode.Parse(line)!.AsObject();
        if (response["ok"]!.GetValue<bool>() != true)
        {
            throw new InvalidOperationException("Request failed: " + response["error"]);
        }
        return response["data"]!.AsArray();
    }

    // Shows a WinForms Form on the UI thread (same thread the server's ops
    // run on), so no cross-thread control access issues.
    private WinForms.Form ShowForm(string text, Action<WinForms.Form>? build = null)
    {
        WinForms.Form? form = null;
        _dispatcher!.Invoke(() =>
        {
            form = new WinForms.Form { Text = text };
            build?.Invoke(form);
            form.Show();
        });
        return form!;
    }

    private Window ShowWpfWindow(string title)
    {
        Window? window = null;
        _dispatcher!.Invoke(() =>
        {
            window = new Window { Title = title, Width = 100, Height = 100 };
            window.Show();
        });
        return window!;
    }

    [Test]
    public void Windows_ListsOpenWinFormsFormsWithDistinctIds()
    {
        var a = ShowForm("Dialog A");
        var b = ShowForm("Dialog B");

        var windows = SendForArray(new { op = "windows" });

        Assert.That(windows.Count, Is.EqualTo(2));
        var titles = new System.Collections.Generic.List<string>();
        var ids = new System.Collections.Generic.HashSet<string>();
        foreach (var w in windows)
        {
            var obj = w!.AsObject();
            titles.Add(obj["title"]!.GetValue<string>());
            ids.Add(obj["id"]!.GetValue<string>());
            Assert.That(obj["framework"]!.GetValue<string>(), Is.EqualTo("WinForms"));
            Assert.That(obj["isMain"]!.GetValue<bool>(), Is.False, "a WinForms Form is never the WPF default root");
        }
        Assert.That(titles, Is.EquivalentTo(new[] { "Dialog A", "Dialog B" }));
        Assert.That(ids, Has.Count.EqualTo(2), "each open window must get a distinct id");

        _dispatcher!.Invoke(() => { a.Close(); b.Close(); });
    }

    [Test]
    public void FocusWindow_RetargetsSnapshotAtTheFormThenResetsToRootOnNull()
    {
        var form = ShowForm("Focused Dialog", f => f.Controls.Add(new WinForms.TextBox { Name = "txtNotes" }));
        var windows = SendForArray(new { op = "windows" });
        var formId = windows[0]!.AsObject()["id"]!.GetValue<string>();

        Send(new { op = "focus_window", window = formId });
        var focused = Send(new { op = "snapshot", rootId = (string?)null });
        Assert.That(focused["TypeName"]!.GetValue<string>(), Does.Contain("Form"),
            "snapshot after focus_window must walk the focused Form, not the default root");

        Send(new { op = "focus_window", window = (string?)null });
        var reset = Send(new { op = "snapshot", rootId = (string?)null });
        Assert.That(reset["TypeName"]!.GetValue<string>(), Does.Contain("Window"),
            "focus_window(null) must reset ops back to the default WPF root");

        _dispatcher!.Invoke(() => form.Close());
    }

    [Test]
    public void CloseWindow_RemovesFormFromWindowsList_AndReportsFalseForUnknownId()
    {
        var form = ShowForm("Closable Dialog");
        var windows = SendForArray(new { op = "windows" });
        var formId = windows[0]!.AsObject()["id"]!.GetValue<string>();

        var closed = Send(new { op = "close_window", window = formId });
        Assert.That(closed["closed"]!.GetValue<bool>(), Is.True);

        var remaining = SendForArray(new { op = "windows" });
        Assert.That(remaining.Count, Is.EqualTo(0));

        var closedAgain = Send(new { op = "close_window", window = "not-a-real-id" });
        Assert.That(closedAgain["closed"]!.GetValue<bool>(), Is.False);
    }

    // Regression test for a real crawl incident: VisualCasino calls only the
    // WinForms Application.Run() overload and never constructs a
    // System.Windows.Application (see MainMenuBar's DoNewDailyLog, which opens
    // DailyLogFormWpf — a genuine WPF Window — via .Show()). Application.Current
    // therefore stays null for the process's whole lifetime, so an
    // Application.Current.Windows-based enumeration silently sees nothing —
    // the crawler's exploreNewWindows found no new window at all and
    // DailyLogFormWpf was simply left open. This fixture's SetUp already
    // never constructs a System.Windows.Application (matching VC8 exactly);
    // this test is the one that would have caught the bug before it shipped.
    [Test]
    public void Windows_FindsAWpfWindowEvenWithNoApplicationInstanceConstructed()
    {
        Assert.That(Application.Current, Is.Null, "this test is only meaningful if no System.Windows.Application exists, like the real VisualCasino process");

        var dialog = ShowWpfWindow("New Daily Log");

        var windows = SendForArray(new { op = "windows" });

        Assert.That(windows.Count, Is.EqualTo(1));
        var obj = windows[0]!.AsObject();
        Assert.That(obj["title"]!.GetValue<string>(), Is.EqualTo("New Daily Log"));
        Assert.That(obj["framework"]!.GetValue<string>(), Is.EqualTo("Wpf"));
        Assert.That(obj["isMain"]!.GetValue<bool>(), Is.False);

        _dispatcher!.Invoke(() => dialog.Close());
    }

    [Test]
    public void Click_OnFocusedFormButtonInvokesItsHandler()
    {
        var clicked = false;
        var form = ShowForm("Actionable Dialog", f =>
        {
            var button = new WinForms.Button { Name = "btnGo", Text = "Go" };
            button.Click += (_, _) => clicked = true;
            f.Controls.Add(button);
        });
        var windows = SendForArray(new { op = "windows" });
        var formId = windows[0]!.AsObject()["id"]!.GetValue<string>();

        Send(new { op = "focus_window", window = formId });
        var result = Send(new { op = "click", id = "btnGo" });

        Assert.That(result["supported"]!.GetValue<bool>(), Is.True);
        Assert.That(clicked, Is.True, "click must reach the real handler on the focused (non-root) window");

        _dispatcher!.Invoke(() => form.Close());
    }

    // Regression test for a second real incident, distinct from the window-
    // enumeration bug above: VisualCasino's "New Daily Log" button's click
    // handler (DailyLogFormWpf.DoAddDailyLog -> ShowModal) does
    // Dispatcher.PushFrame(frame) and never returns until a human closes that
    // window — no ellipsis, no denylist word, nothing observable from outside
    // to catch it. Without a per-request timeout, that one "click" wedges
    // HandleClientAsync's read loop forever, since it can't move on to the
    // next line until this request's response is written — every later
    // request on the *same connection* (including the crawler's own
    // "windows"/"close_window" recovery calls) would hang too. This
    // reproduces exactly that shape with a hand-rolled PushFrame click
    // handler that never releases, and proves both halves of the fix: the
    // hung request itself gets a timely error instead of hanging forever, and
    // the connection is still usable afterward.
    [Test]
    [CancelAfter(20_000)]
    public void Click_ThatBlocksTheDispatcherForeverTimesOutWithoutWedgingTheConnection()
    {
        var form = ShowForm("Stuck Modal", f =>
        {
            var button = new WinForms.Button { Name = "btnHang" };
            button.Click += (_, _) => Dispatcher.PushFrame(new DispatcherFrame()); // never given Continue = false — mirrors ShowModal()'s hand-rolled block exactly
            f.Controls.Add(button);
        });
        var windows = SendForArray(new { op = "windows" });
        var formId = windows[0]!.AsObject()["id"]!.GetValue<string>();
        Send(new { op = "focus_window", window = formId });

        var sw = System.Diagnostics.Stopwatch.StartNew();
        var hungResponse = SendRaw(new { op = "click", id = "btnHang" });
        sw.Stop();

        Assert.That(hungResponse["ok"]!.GetValue<bool>(), Is.False,
            "a click whose handler never returns must surface as a timeout error, not hang the response");
        Assert.That(sw.Elapsed, Is.LessThan(TimeSpan.FromSeconds(15)),
            "must give up on its own timeout, not hang until the test's own CancelAfter kills it");

        // The real point of the fix: the SAME connection must still work for
        // a completely unrelated later request, even though the click above
        // never actually finished (its DispatcherOperation is still stuck,
        // forever, in the background).
        Send(new { op = "focus_window", window = (string?)null });
        var stillWorks = SendForArray(new { op = "windows" });
        Assert.That(stillWorks, Is.Not.Null);
    }

    // Regression test for a third real incident, same root cause as the
    // "New Daily Log" window-enumeration bug but a different symptom:
    // MessageBox.Show (and OpenFileDialog.ShowDialog, found the same way)
    // creates a real, visible, closeable top-level HWND that is neither a
    // WPF Window nor a WinForms Form — AllOpenWindows originally only
    // recognized those two managed types, so a MessageBox was completely
    // invisible to "windows"/"close_window", left open on screen forever
    // with no way for a caller to detect or dismiss it. Proves the native
    // fallback: it's found (framework "Native"), and WM_CLOSE genuinely
    // dismisses a real MessageBox the same way clicking its own Cancel/X
    // would.
    [Test]
    [CancelAfter(20_000)]
    public void MessageBox_IsFoundAsNativeWindowAndActuallyClosesOnCloseWindow()
    {
        var form = ShowForm("Has A MessageBox", f =>
        {
            var button = new WinForms.Button { Name = "btnAlert" };
            button.Click += (_, _) => WinForms.MessageBox.Show(f, "Are you sure?", "Confirm", WinForms.MessageBoxButtons.OKCancel);
            f.Controls.Add(button);
        });
        var windows = SendForArray(new { op = "windows" });
        var formId = windows[0]!.AsObject()["id"]!.GetValue<string>();
        Send(new { op = "focus_window", window = formId });

        // MessageBox.Show blocks synchronously until dismissed, so this
        // click times out the same way the PushFrame test above does — the
        // point here isn't the timeout itself, it's what's discoverable
        // afterward on the same connection.
        SendRaw(new { op = "click", id = "btnAlert" });
        Send(new { op = "focus_window", window = (string?)null });

        var afterClick = SendForArray(new { op = "windows" });
        var native = afterClick.Select(w => w!.AsObject()).FirstOrDefault(w => w["framework"]!.GetValue<string>() == "Native");
        Assert.That(native, Is.Not.Null, "the open MessageBox must be discoverable as a Native-framework window");
        Assert.That(native!["title"]!.GetValue<string>(), Is.EqualTo("Confirm"));

        var nativeId = native["id"]!.GetValue<string>();
        var closed = Send(new { op = "close_window", window = nativeId });
        Assert.That(closed["closed"]!.GetValue<bool>(), Is.True);

        // Give the posted WM_CLOSE a moment to actually be processed —
        // PostMessage queues it, it doesn't apply it synchronously.
        System.Threading.Thread.Sleep(200);
        var afterClose = SendForArray(new { op = "windows" });
        Assert.That(afterClose.Select(w => w!.AsObject()["id"]!.GetValue<string>()), Does.Not.Contain(nativeId),
            "WM_CLOSE must have actually dismissed the real MessageBox, not just been posted");

        _dispatcher!.Invoke(() => form.Close());
    }

    // Regression test for a fourth real incident: VisualCasino's SIN Alert
    // forms (SinAlertForm.AllowedToClose) show their own "Do you want to
    // save your changes?" MessageBox.Show from inside FormClosing — so
    // Close() itself blocks on a confirmation dialog, not just a click
    // handler. Without a watcher, close_window would hang the same way a
    // click can (timing out after DispatcherTimeout, but leaving the window
    // AND its new confirmation dialog both stuck open forever — confirmed
    // live: this is what caused windows to visibly accumulate even after
    // the click-timeout and native-dialog-detection fixes landed). Proves
    // close_window auto-dismisses the confirmation (answering "No" per
    // SinAlertForm's own logic: No lets the close proceed, only Cancel would
    // block it) and the form actually finishes closing.
    [Test]
    [CancelAfter(20_000)]
    public void CloseWindow_AutoDismissesItsOwnClosingConfirmationAndActuallyCloses()
    {
        var form = ShowForm("Unsaved SIN Alert", f =>
        {
            f.FormClosing += (_, e) =>
            {
                var result = WinForms.MessageBox.Show(f, "Do you want to save your changes?", "Confirmation", WinForms.MessageBoxButtons.YesNoCancel);
                if (result == WinForms.DialogResult.Cancel)
                {
                    e.Cancel = true;
                }
            };
        });
        var windows = SendForArray(new { op = "windows" });
        var formId = windows[0]!.AsObject()["id"]!.GetValue<string>();

        var sw = System.Diagnostics.Stopwatch.StartNew();
        var response = Send(new { op = "close_window", window = formId });
        sw.Stop();

        Assert.That(response["closed"]!.GetValue<bool>(), Is.True);
        Assert.That(sw.Elapsed, Is.LessThan(TimeSpan.FromSeconds(4.5)),
            "the watcher should dismiss the confirmation well within DispatcherTimeout, not make the caller wait for it to expire");

        var remaining = SendForArray(new { op = "windows" });
        Assert.That(remaining.Select(w => w!.AsObject()["id"]!.GetValue<string>()), Does.Not.Contain(formId),
            "the form itself must have actually finished closing, not just gotten its confirmation dismissed");
    }
}
