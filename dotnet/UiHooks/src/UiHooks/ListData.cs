using System.Collections.Generic;

namespace UiHooks;

/// <summary>
/// Full row/column data for a list-like control (ListView, DataGridView, WPF ListView with a
/// GridView, DataGrid), returned by <see cref="UiTreeWalker.GetListData"/>. Unlike
/// <see cref="ElementSnapshot"/>'s <c>RowCount</c>/<c>ColumnCount</c>, this materializes every
/// cell's display text, so it is fetched on demand rather than embedded in every snapshot.
/// </summary>
public sealed class ListData
{
    public required IReadOnlyList<string> Columns { get; init; }
    public required IReadOnlyList<IReadOnlyList<string>> Rows { get; init; }
    public required IReadOnlyList<int> SelectedIndices { get; init; }
}
