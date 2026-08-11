using System.Collections.Generic;

namespace UiHooks;

/// <summary>
/// A point-in-time snapshot of one control, produced by <see cref="UiTreeWalker"/>.
/// Two snapshots (e.g. from two app versions) can be diffed directly since the shape
/// is plain data, not live control references.
/// </summary>
public sealed class ElementSnapshot
{
    public required string Id { get; init; }
    public required string TypeName { get; init; }
    public required UiFramework Framework { get; init; }
    public string? Value { get; init; }
    public bool IsEnabled { get; init; }
    public bool IsVisible { get; init; }
    public bool? IsSelected { get; init; }
    public List<ElementSnapshot> Children { get; init; } = new();
}
