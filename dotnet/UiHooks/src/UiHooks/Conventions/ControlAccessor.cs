using System;
using System.Collections.Generic;

namespace UiHooks.Conventions;

/// <summary>
/// Resolved strategy for reading/writing/invoking one control instance. Built once per
/// runtime <see cref="Type"/> and cached by <see cref="UiHooks.AccessorResolver"/> — never
/// constructed per-instance.
/// </summary>
internal sealed class ControlAccessor
{
    public static readonly ControlAccessor Ignored = new() { Ignore = true };

    public bool Ignore { get; init; }
    public Func<object, string?>? GetValue { get; init; }
    public Action<object, string?>? SetValue { get; init; }
    public Action<object>? Click { get; init; }
    public Func<object, bool?>? GetSelected { get; init; }
    public Func<object, IReadOnlyList<string>>? GetOptions { get; init; }

    /// <summary>Cheap row/column counts for a list-like control (no cell text built). Used to
    /// populate <see cref="ElementSnapshot.RowCount"/>/<see cref="ElementSnapshot.ColumnCount"/>
    /// on every walk without paying for full cell text on every node.</summary>
    public Func<object, int>? RowCount { get; init; }
    public Func<object, int>? ColumnCount { get; init; }

    /// <summary>Full columns/rows/selection for a list-like control (ListView, DataGridView,
    /// WPF ListView+GridView, DataGrid). Fetched on demand, not embedded in every snapshot.</summary>
    public Func<object, ListData>? GetListData { get; init; }
    public Action<object, IReadOnlyList<int>>? SetSelectedRowIndices { get; init; }
}
