using System.Collections.Generic;

namespace UiHooks;

/// <summary>
/// Output of one <see cref="UiTreeWalker"/> walk: the plain-data tree (safe to serialize/diff)
/// plus a lookup back to the live control instances the tree was built from, so callers can
/// still Get/Set/Click by id against the running app.
/// </summary>
public sealed class UiSnapshotResult
{
    public required ElementSnapshot Root { get; init; }
    internal IReadOnlyDictionary<string, object> LiveElementsById { get; init; } = new Dictionary<string, object>();
}
