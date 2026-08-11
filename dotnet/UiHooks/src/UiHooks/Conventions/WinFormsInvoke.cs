using System;
using System.Collections.Concurrent;
using System.Reflection;
using System.Windows.Forms;

namespace UiHooks.Conventions;

/// <summary>
/// Universal "click" for any WinForms <see cref="Control"/>: reflectively invokes the
/// protected <c>OnClick</c> that every Control declares, which raises the Click event
/// (and, for controls like CheckBox, runs their own click-time state toggling first) —
/// the same effect a real user click has, without needing per-type PerformClick support.
/// </summary>
internal static class WinFormsInvoke
{
    private static readonly ConcurrentDictionary<Type, MethodInfo?> OnClickCache = new();

    public static void Click(Control control)
    {
        var method = OnClickCache.GetOrAdd(control.GetType(), FindOnClick);
        method?.Invoke(control, new object[] { EventArgs.Empty });
    }

    private static MethodInfo? FindOnClick(Type type) =>
        type.GetMethod("OnClick", BindingFlags.NonPublic | BindingFlags.Instance, null, new[] { typeof(EventArgs) }, null);
}
