using System;
using System.Collections;
using System.Collections.Generic;
using System.Globalization;
using System.Windows.Forms;

namespace UiHooks.Conventions;

/// <summary>
/// Built-in Get/Set/Click/Select strategies for standard WinForms controls, keyed by type.
/// Checked most-specific-first so CheckBox/RadioButton (which are also ButtonBase) don't
/// fall through to the generic Text-based fallback.
/// </summary>
internal static class WinFormsConventions
{
    public static ControlAccessor? Resolve(Type type)
    {
        if (typeof(CheckBox).IsAssignableFrom(type) || typeof(RadioButton).IsAssignableFrom(type))
        {
            return new ControlAccessor
            {
                GetValue = o => GetChecked(o).ToString(CultureInfo.InvariantCulture),
                SetValue = (o, v) => SetChecked(o, ParseBool(v)),
                GetSelected = o => GetChecked(o),
                Click = o => WinFormsInvoke.Click((Control)o)
            };
        }

        if (typeof(DateTimePicker).IsAssignableFrom(type))
        {
            return new ControlAccessor
            {
                GetValue = o => ((DateTimePicker)o).Value.ToString("o", CultureInfo.InvariantCulture),
                SetValue = (o, v) =>
                {
                    if (DateTime.TryParse(v, CultureInfo.InvariantCulture, DateTimeStyles.RoundtripKind, out var dt))
                    {
                        ((DateTimePicker)o).Value = dt;
                    }
                }
            };
        }

        // ListControl (the common base of ComboBox/ListBox) does not itself declare
        // SelectedItem/Items — each subclass has its own item-storage type — so these
        // are handled per concrete type instead of via the shared base class.
        if (typeof(ComboBox).IsAssignableFrom(type) || typeof(ListBox).IsAssignableFrom(type))
        {
            return new ControlAccessor
            {
                GetValue = GetSelectedItemText,
                SetValue = SetListControlValue,
                GetSelected = o => GetSelectedIndex(o) >= 0,
                GetOptions = GetListControlOptions
            };
        }

        if (typeof(TextBoxBase).IsAssignableFrom(type))
        {
            return new ControlAccessor
            {
                GetValue = o => ((TextBoxBase)o).Text,
                SetValue = (o, v) => ((TextBoxBase)o).Text = v ?? string.Empty
            };
        }

        if (typeof(TabControl).IsAssignableFrom(type))
        {
            return new ControlAccessor
            {
                GetValue = o => ((TabControl)o).SelectedTab?.Text,
                SetValue = SetTabControlValue,
                GetSelected = o => ((TabControl)o).SelectedIndex >= 0,
                GetOptions = GetTabControlOptions
            };
        }

        // Covers every ToolStripItem subtype uniformly (ToolStripButton, ToolStripMenuItem,
        // ToolStripLabel, ToolStripDropDownButton, ToolStripSplitButton, the ToolStripComboBox/
        // ToolStripTextBox wrappers, ...): Text/Enabled/Visible and PerformClick() are declared
        // directly on the ToolStripItem base class itself, so one branch is enough — no need for
        // ButtonBase-style per-subtype handling the way WPF needs.
        if (typeof(ToolStripItem).IsAssignableFrom(type))
        {
            return new ControlAccessor
            {
                GetValue = o => ((ToolStripItem)o).Text,
                SetValue = (o, v) => ((ToolStripItem)o).Text = v ?? string.Empty,
                Click = o => ((ToolStripItem)o).PerformClick()
            };
        }

        if (typeof(ListView).IsAssignableFrom(type))
        {
            return new ControlAccessor
            {
                RowCount = o => ((ListView)o).Items.Count,
                ColumnCount = o => ((ListView)o).Columns.Count,
                GetListData = GetListViewData,
                SetSelectedRowIndices = SetListViewSelectedIndices
            };
        }

        if (typeof(DataGridView).IsAssignableFrom(type))
        {
            return new ControlAccessor
            {
                RowCount = o => DataGridRowCount((DataGridView)o),
                ColumnCount = o => ((DataGridView)o).Columns.Count,
                GetListData = GetDataGridViewData,
                SetSelectedRowIndices = SetDataGridViewSelectedIndices
            };
        }

        return null;
    }

    /// <summary>Column headers, per-row cell text, and selected indices for a <see cref="ListView"/>.
    /// Non-Details views (no columns) fall back to one cell per item (<see cref="ListViewItem.Text"/>).</summary>
    private static ListData GetListViewData(object o)
    {
        var listView = (ListView)o;
        var columns = new List<string>(listView.Columns.Count);
        foreach (ColumnHeader column in listView.Columns)
        {
            columns.Add(column.Text);
        }

        var rows = new List<IReadOnlyList<string>>(listView.Items.Count);
        foreach (ListViewItem item in listView.Items)
        {
            if (columns.Count == 0)
            {
                rows.Add(new[] { item.Text });
                continue;
            }

            var cells = new List<string>(columns.Count);
            for (var i = 0; i < columns.Count; i++)
            {
                cells.Add(i < item.SubItems.Count ? item.SubItems[i].Text : string.Empty);
            }

            rows.Add(cells);
        }

        var selected = new List<int>(listView.SelectedIndices.Count);
        foreach (int index in listView.SelectedIndices)
        {
            selected.Add(index);
        }

        return new ListData { Columns = columns, Rows = rows, SelectedIndices = selected };
    }

    private static void SetListViewSelectedIndices(object o, IReadOnlyList<int> indices)
    {
        var listView = (ListView)o;
        foreach (ListViewItem item in listView.Items)
        {
            item.Selected = false;
        }

        foreach (var index in indices)
        {
            if (index >= 0 && index < listView.Items.Count)
            {
                listView.Items[index].Selected = true;
            }
        }
    }

    /// <summary>Row count excluding the trailing "new row" placeholder WinForms adds when
    /// <see cref="DataGridView.AllowUserToAddRows"/> is true.</summary>
    private static int DataGridRowCount(DataGridView grid)
    {
        var count = grid.Rows.Count;
        if (count > 0 && grid.Rows[count - 1].IsNewRow)
        {
            count--;
        }

        return count;
    }

    private static ListData GetDataGridViewData(object o)
    {
        var grid = (DataGridView)o;
        var columns = new List<string>(grid.Columns.Count);
        foreach (DataGridViewColumn column in grid.Columns)
        {
            columns.Add(column.HeaderText);
        }

        var rows = new List<IReadOnlyList<string>>();
        foreach (DataGridViewRow row in grid.Rows)
        {
            if (row.IsNewRow)
            {
                continue;
            }

            var cells = new List<string>(row.Cells.Count);
            foreach (DataGridViewCell cell in row.Cells)
            {
                cells.Add(cell.Value?.ToString() ?? string.Empty);
            }

            rows.Add(cells);
        }

        var selected = new List<int>();
        foreach (DataGridViewRow row in grid.SelectedRows)
        {
            selected.Add(row.Index);
        }

        selected.Sort();
        return new ListData { Columns = columns, Rows = rows, SelectedIndices = selected };
    }

    private static void SetDataGridViewSelectedIndices(object o, IReadOnlyList<int> indices)
    {
        var grid = (DataGridView)o;
        grid.ClearSelection();
        foreach (var index in indices)
        {
            if (index >= 0 && index < grid.Rows.Count && !grid.Rows[index].IsNewRow)
            {
                grid.Rows[index].Selected = true;
            }
        }
    }

    private static string? GetSelectedItemText(object o) => o switch
    {
        ComboBox comboBox => comboBox.SelectedIndex >= 0 ? comboBox.GetItemText(comboBox.SelectedItem) : null,
        ListBox listBox => listBox.SelectedIndex >= 0 ? listBox.GetItemText(listBox.SelectedItem) : null,
        _ => null
    };

    private static int GetSelectedIndex(object o) => o switch
    {
        ComboBox comboBox => comboBox.SelectedIndex,
        ListBox listBox => listBox.SelectedIndex,
        _ => -1
    };

    private static IReadOnlyList<string> GetListControlOptions(object o) => o switch
    {
        ComboBox comboBox => ItemTexts(comboBox, comboBox.Items),
        ListBox listBox => ItemTexts(listBox, listBox.Items),
        _ => Array.Empty<string>()
    };

    private static IReadOnlyList<string> ItemTexts(ListControl control, IEnumerable items)
    {
        var values = new List<string>();
        foreach (var item in items)
        {
            values.Add(control.GetItemText(item) ?? string.Empty);
        }

        return values;
    }

    private static void SetListControlValue(object o, string? value)
    {
        switch (o)
        {
            case ComboBox comboBox:
                SelectMatching(comboBox, comboBox.Items, value, item => comboBox.SelectedItem = item);
                break;
            case ListBox listBox:
                SelectMatching(listBox, listBox.Items, value, item => listBox.SelectedItem = item);
                break;
        }
    }

    private static void SelectMatching(ListControl control, IEnumerable items, string? value, Action<object> select)
    {
        foreach (var item in items)
        {
            if (item is null)
            {
                continue;
            }

            if (string.Equals(control.GetItemText(item), value, StringComparison.Ordinal))
            {
                select(item);
                return;
            }
        }
    }

    private static IReadOnlyList<string> GetTabControlOptions(object o)
    {
        var tabControl = (TabControl)o;
        var values = new List<string>(tabControl.TabPages.Count);
        foreach (TabPage page in tabControl.TabPages)
        {
            values.Add(page.Text);
        }

        return values;
    }

    private static void SetTabControlValue(object o, string? value)
    {
        var tabControl = (TabControl)o;
        foreach (TabPage page in tabControl.TabPages)
        {
            if (string.Equals(page.Text, value, StringComparison.Ordinal))
            {
                tabControl.SelectedTab = page;
                return;
            }
        }
    }

    private static bool GetChecked(object o) => o switch
    {
        CheckBox cb => cb.Checked,
        RadioButton rb => rb.Checked,
        _ => false
    };

    private static void SetChecked(object o, bool value)
    {
        switch (o)
        {
            case CheckBox cb: cb.Checked = value; break;
            case RadioButton rb: rb.Checked = value; break;
        }
    }

    private static bool ParseBool(string? value) =>
        bool.TryParse(value, out var result) && result;
}
