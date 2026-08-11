using System;
using System.Collections.Generic;
using System.IO;
using System.IO.Pipes;
using System.Linq;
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
/// Responses: {"ok":true,"data":...} | {"ok":false,"error":".."}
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

    private static readonly JsonSerializerOptions JsonOptions = new()
    {
        Converters = { new JsonStringEnumConverter() }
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

    private UiSnapshotResult CurrentSnapshot() => _walker.WalkWpf(_rootProvider());

    private ElementSnapshot Snapshot(string? rootId)
    {
        var result = CurrentSnapshot();
        if (rootId is null)
        {
            return result.Root;
        }

        return FindSnapshotById(result.Root, rootId)
               ?? throw new KeyNotFoundException($"No element with id '{rootId}'.");
    }

    private static ElementSnapshot? FindSnapshotById(ElementSnapshot node, string id)
    {
        if (node.Id == id)
        {
            return node;
        }

        foreach (var child in node.Children)
        {
            if (FindSnapshotById(child, id) is { } found)
            {
                return found;
            }
        }

        return null;
    }

    private static string RequireId(JsonObject request) =>
        request["id"]?.GetValue<string>() ?? throw new InvalidOperationException("Missing 'id'.");

    private Task<T> OnDispatcherAsync<T>(Func<T> action) => _dispatcher.InvokeAsync(action).Task;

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
