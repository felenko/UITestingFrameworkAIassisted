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
    /// <summary>True when <see cref="Id"/> is unambiguous in this walk. Named ids are stable; positional ids can still move.</summary>
    public bool IsIdUnique { get; set; }
    /// <summary>Unique structural address used for remote operations.</summary>
    public required string Path { get; init; }
    public required string TypeName { get; init; }
    public required UiFramework Framework { get; init; }
    /// <summary>Framework-neutral semantic role (Button, MenuItem, Tab, ListView, ...).</summary>
    public required string Role { get; init; }
    /// <summary>Semantic application region inherited from a named host (Navigation, Content, Global, Status, or Application).</summary>
    public required string Region { get; init; }
    /// <summary>True when WPF generated this element from another control's template.</summary>
    public bool IsTemplatePart { get; init; }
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
