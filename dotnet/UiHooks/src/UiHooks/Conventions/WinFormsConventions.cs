using System;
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
                GetSelected = o => GetSelectedIndex(o) >= 0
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

        return null;
    }

    private static string? GetSelectedItemText(object o) => o switch
    {
        ComboBox comboBox => comboBox.SelectedItem?.ToString(),
        ListBox listBox => listBox.SelectedItem?.ToString(),
        _ => null
    };

    private static int GetSelectedIndex(object o) => o switch
    {
        ComboBox comboBox => comboBox.SelectedIndex,
        ListBox listBox => listBox.SelectedIndex,
        _ => -1
    };

    private static void SetListControlValue(object o, string? value)
    {
        switch (o)
        {
            case ComboBox comboBox:
                SetSelectedItem(comboBox.Items, value, item => comboBox.SelectedItem = item);
                break;
            case ListBox listBox:
                SetSelectedItem(listBox.Items, value, item => listBox.SelectedItem = item);
                break;
        }
    }

    private static void SetSelectedItem(ComboBox.ObjectCollection items, string? value, Action<object> select)
    {
        foreach (var item in items)
        {
            if (string.Equals(item?.ToString(), value, StringComparison.Ordinal))
            {
                select(item!);
                return;
            }
        }
    }

    private static void SetSelectedItem(ListBox.ObjectCollection items, string? value, Action<object> select)
    {
        foreach (var item in items)
        {
            if (string.Equals(item?.ToString(), value, StringComparison.Ordinal))
            {
                select(item!);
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
