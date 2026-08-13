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

    /// <summary>Cheap row/column counts for list-like controls (ListView, DataGridView, WPF
    /// ListView+GridView, DataGrid); <c>null</c> for controls with no row accessor. Full cell
    /// text is not embedded here — use the <c>rows</c> pipe op / <see cref="UiTreeWalker.GetListData"/>.</summary>
    public int? RowCount { get; init; }
    public int? ColumnCount { get; init; }

    public List<ElementSnapshot> Children { get; init; } = new();
}
