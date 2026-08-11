using System;
using System.Globalization;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Controls.Primitives;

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
                GetValue = o => (o as ContentControl)?.Content?.ToString(),
                Click = o => WpfInvoke.Click((UIElement)o)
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

        if (typeof(Selector).IsAssignableFrom(type))
        {
            return new ControlAccessor
            {
                GetValue = o => ((Selector)o).SelectedItem?.ToString(),
                SetValue = SetSelectorValue,
                GetSelected = o => ((Selector)o).SelectedIndex >= 0,
                Click = o => WpfInvoke.Click((UIElement)o)
            };
        }

        return null;
    }

    private static void SetSelectorValue(object o, string? value)
    {
        var selector = (Selector)o;
        foreach (var item in selector.Items)
        {
            if (string.Equals(item?.ToString(), value, StringComparison.Ordinal))
            {
                selector.SelectedItem = item;
                return;
            }
        }
    }

    private static bool? ParseBool(string? value) =>
        bool.TryParse(value, out var result) ? result : null;
}
