using System;
using System.Collections.Generic;
using System.Globalization;
using System.Reflection;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Controls.Primitives;
using System.Windows.Data;
using System.Windows.Documents;
using System.Windows.Media;

namespace UiHooks.Conventions;

/// <summary>
/// Built-in Get/Set/Click/Select strategies for standard WPF controls, keyed by type.
/// Checked most-specific-first (e.g. ToggleButton before its base ButtonBase) so a
/// CheckBox doesn't get treated as a plain button.
/// </summary>
internal static class WpfConventions
{
    public static ControlAccessor? Resolve(Type type)
    {
        if (typeof(ToggleButton).IsAssignableFrom(type))
        {
            return new ControlAccessor
            {
                GetValue = o => ((ToggleButton)o).IsChecked?.ToString(CultureInfo.InvariantCulture),
                SetValue = (o, v) => ((ToggleButton)o).IsChecked = ParseBool(v),
                GetSelected = o => ((ToggleButton)o).IsChecked,
                Click = o => WpfInvoke.Click((UIElement)o)
            };
        }

        if (typeof(ButtonBase).IsAssignableFrom(type))
        {
            return new ControlAccessor
            {
                GetValue = o => GetDisplayText((o as ContentControl)?.Content),
                Click = o => WpfInvoke.Click((UIElement)o)
            };
        }

        // MenuItem isn't a ButtonBase (it's a HeaderedItemsControl with its own OnClick), so it
        // falls through to here rather than the branch above — but it needs its own GetValue
        // since its caption lives in Header, not Content. WpfInvoke.Click already finds
        // MenuItem's own OnClick reflectively regardless of type hierarchy, so no special click
        // handling is needed here.
        if (typeof(MenuItem).IsAssignableFrom(type))
        {
            return new ControlAccessor
            {
                GetValue = o => GetDisplayText(((MenuItem)o).Header),
                Click = ClickMenuItem
            };
        }

        if (typeof(PasswordBox).IsAssignableFrom(type))
        {
            return new ControlAccessor
            {
                GetValue = o => ((PasswordBox)o).Password,
                SetValue = (o, v) => ((PasswordBox)o).Password = v ?? string.Empty
            };
        }

        if (typeof(TextBox).IsAssignableFrom(type))
        {
            return new ControlAccessor
            {
                GetValue = o => ((TextBox)o).Text,
                SetValue = (o, v) => ((TextBox)o).Text = v ?? string.Empty
            };
        }

        // DataGrid and ListView are both Selector subclasses (DataGrid via MultiSelector), so
        // they'd otherwise match the generic Selector branch below — checked first here to add
        // column-aware row data on top of the same single-selection Value/Set/Click/Options.
        if (typeof(DataGrid).IsAssignableFrom(type))
        {
            return new ControlAccessor
            {
                GetValue = o => GetSelectorItemText((Selector)o, ((Selector)o).SelectedItem),
                SetValue = SetSelectorValue,
                GetSelected = o => ((Selector)o).SelectedIndex >= 0,
                GetOptions = GetSelectorOptions,
                Click = o => WpfInvoke.Click((UIElement)o),
                RowCount = o => ((DataGrid)o).Items.Count,
                ColumnCount = o => ((DataGrid)o).Columns.Count,
                GetListData = GetDataGridData,
                SetSelectedRowIndices = SetDataGridSelectedIndices
            };
        }

        if (typeof(ListView).IsAssignableFrom(type))
        {
            return new ControlAccessor
            {
                GetValue = o => GetSelectorItemText((Selector)o, ((Selector)o).SelectedItem),
                SetValue = SetSelectorValue,
                GetSelected = o => ((Selector)o).SelectedIndex >= 0,
                GetOptions = GetSelectorOptions,
                Click = o => WpfInvoke.Click((UIElement)o),
                RowCount = o => ((ListView)o).Items.Count,
                ColumnCount = o => (((ListView)o).View as GridView)?.Columns.Count ?? 0,
                GetListData = GetListViewData,
                SetSelectedRowIndices = SetListViewSelectedIndices
            };
        }

        if (typeof(Selector).IsAssignableFrom(type))
        {
            return new ControlAccessor
            {
                GetValue = o => GetSelectorItemText((Selector)o, ((Selector)o).SelectedItem),
                SetValue = SetSelectorValue,
                GetSelected = o => ((Selector)o).SelectedIndex >= 0,
                GetOptions = GetSelectorOptions,
                Click = o => WpfInvoke.Click((UIElement)o)
            };
        }

        return null;
    }

    private static void ClickMenuItem(object node)
    {
        var item = (MenuItem)node;
        if (!item.IsEnabled)
        {
            return;
        }

        // MenuItem.OnClick behaves inconsistently when the item belongs to a
        // closed, detached ContextMenu (its normal state during a snapshot).
        // Raise the same routed Click event directly and execute its command,
        // which preserves both common WPF menu binding styles without needing
        // to render/open the popup first.
        if (item.IsCheckable)
        {
            item.IsChecked = !item.IsChecked;
        }
        item.RaiseEvent(new RoutedEventArgs(MenuItem.ClickEvent, item));

        if (item.Command is System.Windows.Input.RoutedCommand routed)
        {
            var target = item.CommandTarget ?? item;
            if (routed.CanExecute(item.CommandParameter, target))
            {
                routed.Execute(item.CommandParameter, target);
            }
        }
        else if (item.Command?.CanExecute(item.CommandParameter) == true)
        {
            item.Command.Execute(item.CommandParameter);
        }
    }

    /// <summary>Column headers (<see cref="DataGridColumn.Header"/>), per-row cell text, and
    /// selected indices for a <see cref="DataGrid"/>. Cell text prefers a bound column's simple
    /// property path (same rule as <see cref="GetSelectorItemText"/>'s DisplayMemberPath),
    /// falling back to the row item's <c>ToString()</c>.</summary>
    private static ListData GetDataGridData(object o)
    {
        var grid = (DataGrid)o;
        var columns = new List<string>(grid.Columns.Count);
        foreach (var column in grid.Columns)
        {
            columns.Add(column.Header?.ToString() ?? string.Empty);
        }

        var rows = new List<IReadOnlyList<string>>(grid.Items.Count);
        foreach (var item in grid.Items)
        {
            var cells = new List<string>(columns.Count);
            foreach (var column in grid.Columns)
            {
                cells.Add(GetDataGridCellText(column, item));
            }

            rows.Add(cells);
        }

        return new ListData { Columns = columns, Rows = rows, SelectedIndices = SelectedIndicesOf(grid.Items, grid.SelectedItems) };
    }

    private static void SetDataGridSelectedIndices(object o, IReadOnlyList<int> indices)
    {
        var grid = (DataGrid)o;
        grid.SelectedItems.Clear();
        foreach (var index in indices)
        {
            if (index >= 0 && index < grid.Items.Count)
            {
                grid.SelectedItems.Add(grid.Items[index]);
            }
        }
    }

    private static string GetDataGridCellText(DataGridColumn column, object item)
    {
        if (column is DataGridBoundColumn { Binding: Binding binding })
        {
            var text = GetSimplePropertyText(item, binding.Path.Path);
            if (text is not null)
            {
                return text;
            }
        }

        return item.ToString() ?? string.Empty;
    }

    /// <summary>Column headers (<see cref="GridViewColumn.Header"/>), per-row cell text, and
    /// selected indices for a <see cref="ListView"/> using a <see cref="GridView"/>. A ListView
    /// with no GridView (e.g. plain item template) falls back to one cell per row, same display
    /// text <see cref="GetSelectorItemText"/> already uses for the single-selection Value.</summary>
    private static ListData GetListViewData(object o)
    {
        var listView = (ListView)o;
        var gridView = listView.View as GridView;
        var columns = new List<string>(gridView?.Columns.Count ?? 0);
        if (gridView is not null)
        {
            foreach (var column in gridView.Columns)
            {
                columns.Add(column.Header?.ToString() ?? string.Empty);
            }
        }

        var rows = new List<IReadOnlyList<string>>(listView.Items.Count);
        foreach (var item in listView.Items)
        {
            if (gridView is null || columns.Count == 0)
            {
                rows.Add(new[] { GetSelectorItemText(listView, item) ?? string.Empty });
                continue;
            }

            var cells = new List<string>(columns.Count);
            foreach (var column in gridView.Columns)
            {
                cells.Add(GetGridViewCellText(column, item));
            }

            rows.Add(cells);
        }

        return new ListData { Columns = columns, Rows = rows, SelectedIndices = SelectedIndicesOf(listView.Items, listView.SelectedItems) };
    }

    private static void SetListViewSelectedIndices(object o, IReadOnlyList<int> indices)
    {
        var listView = (ListView)o;
        listView.SelectedItems.Clear();
        foreach (var index in indices)
        {
            if (index >= 0 && index < listView.Items.Count)
            {
                listView.SelectedItems.Add(listView.Items[index]);
            }
        }
    }

    private static string GetGridViewCellText(GridViewColumn column, object item)
    {
        if (column.DisplayMemberBinding is Binding binding)
        {
            var text = GetSimplePropertyText(item, binding.Path.Path);
            if (text is not null)
            {
                return text;
            }
        }

        return item.ToString() ?? string.Empty;
    }

    private static IReadOnlyList<int> SelectedIndicesOf(ItemCollection items, System.Collections.IList selectedItems)
    {
        var selected = new List<int>(selectedItems.Count);
        foreach (var item in selectedItems)
        {
            var index = items.IndexOf(item);
            if (index >= 0)
            {
                selected.Add(index);
            }
        }

        selected.Sort();
        return selected;
    }

    private static IReadOnlyList<string> GetSelectorOptions(object o)
    {
        var selector = (Selector)o;
        var values = new List<string>(selector.Items.Count);
        foreach (var item in selector.Items)
        {
            values.Add(GetSelectorItemText(selector, item) ?? string.Empty);
        }

        return values;
    }

    private static void SetSelectorValue(object o, string? value)
    {
        var selector = (Selector)o;
        foreach (var item in selector.Items)
        {
            if (string.Equals(GetSelectorItemText(selector, item), value, StringComparison.Ordinal))
            {
                selector.SelectedItem = item;
                return;
            }
        }
    }

    /// <summary>
    /// Display text used by get/set/options so a value listed by <c>options</c> can be
    /// fed straight back into <c>set</c>. Prefers <see cref="Selector.DisplayMemberPath"/>,
    /// then Header/Content for item containers, then <c>ToString()</c>.
    /// </summary>
    internal static string? GetSelectorItemText(Selector selector, object? item)
    {
        if (item is null)
        {
            return null;
        }

        if (item is string text)
        {
            return text;
        }

        if (!string.IsNullOrEmpty(selector.DisplayMemberPath))
        {
            var displayed = GetSimplePropertyText(item, selector.DisplayMemberPath);
            if (displayed is not null)
            {
                return displayed;
            }
        }

        if (item is HeaderedContentControl headered)
        {
            return GetDisplayText(headered.Header);
        }

        if (item is ContentControl contentControl)
        {
            return GetDisplayText(contentControl.Content);
        }

        return item.ToString();
    }

    /// <summary>
    /// Resolves a control's actual visible caption when its Content/Header is a UI element
    /// tree rather than a plain string — the common "icon + text via DockPanel/StackPanel"
    /// pattern for real-world buttons/menu items/tabs. <c>Content.ToString()</c> on a
    /// FrameworkElement just returns its CLR type name (e.g. <c>"System.Windows.Controls.DockPanel"</c>),
    /// which is useless for identification, so this walks the visual tree for the first
    /// non-empty TextBlock/AccessText/Run and uses that instead.
    /// </summary>
    internal static string? GetDisplayText(object? content) => content switch
    {
        null => null,
        string text => text,
        TextBlock textBlock => textBlock.Text,
        AccessText accessText => accessText.Text,
        Run run => run.Text,
        DependencyObject visual => FindFirstText(visual) ?? content.ToString(),
        _ => content.ToString()
    };

    private static string? FindFirstText(DependencyObject node)
    {
        var childCount = VisualTreeHelper.GetChildrenCount(node);

        // Breadth-first: prefer a text run that's a direct child over one buried deeper
        // in a sibling branch, so a "<Icon/><TextBlock/>" pair picks the label, not
        // some incidental deeply-nested text elsewhere in a complex template.
        for (var i = 0; i < childCount; i++)
        {
            var text = TextOf(VisualTreeHelper.GetChild(node, i));
            if (!string.IsNullOrEmpty(text))
            {
                return text;
            }
        }

        for (var i = 0; i < childCount; i++)
        {
            var found = FindFirstText(VisualTreeHelper.GetChild(node, i));
            if (!string.IsNullOrEmpty(found))
            {
                return found;
            }
        }

        return null;
    }

    private static string? TextOf(DependencyObject node) => node switch
    {
        TextBlock textBlock => textBlock.Text,
        AccessText accessText => accessText.Text,
        Run run => run.Text,
        _ => null
    };

    private static string? GetSimplePropertyText(object item, string propertyName)
    {
        if (propertyName.Contains('.', StringComparison.Ordinal))
        {
            return null;
        }

        var property = item.GetType().GetProperty(propertyName, BindingFlags.Public | BindingFlags.Instance);
        return property?.GetValue(item)?.ToString();
    }

    private static bool? ParseBool(string? value) =>
        bool.TryParse(value, out var result) ? result : null;
}
