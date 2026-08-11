using System;
using System.Diagnostics;

namespace UiHooks.Logging;

/// <summary>Default <see cref="IUiHookLogger"/>: writes to <see cref="Trace"/> so nothing is silently lost.</summary>
public sealed class TraceUiHookLogger : IUiHookLogger
{
    public static readonly TraceUiHookLogger Instance = new();

    public void Log(string category, string message, Exception? exception = null) =>
        Trace.WriteLine($"[UiHooks:{category}] {message}{(exception is null ? string.Empty : " " + exception)}");
}
