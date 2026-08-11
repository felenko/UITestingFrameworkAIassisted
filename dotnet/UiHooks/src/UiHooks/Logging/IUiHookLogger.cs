using System;

namespace UiHooks.Logging;

/// <summary>
/// Pluggable logging sink for UiHooks' own background work (the pipe accept-loop, per-node
/// walk failures). UiHooks lives outside the host app's solution, so it can't call the host's
/// own logger directly — the host wires one in via <see cref="UiHookServer.StartIfEnabled"/>.
/// The default (<see cref="TraceUiHookLogger"/>) is a safe do-nothing-visible sink so background
/// work is never silently swallowed even if the host doesn't configure anything.
/// </summary>
public interface IUiHookLogger
{
    void Log(string category, string message, Exception? exception = null);
}
