using System;
using System.Collections.Generic;
using System.Windows;
using System.Windows.Automation;
using System.Windows.Forms;
using System.Windows.Forms.Integration;
using System.Windows.Media;
using UiHooks.Conventions;
using UiHooks.Logging;

namespace UiHooks;

/// <summary>
/// Walks a live control tree — WPF via <see cref="VisualTreeHelper"/>, WinForms via
/// <see cref="Control.Controls"/> — switching strategy whenever it crosses a
/// <see cref="WindowsFormsHost"/> or <see cref="ElementHost"/> boundary, so a genuinely
/// hybrid tree (WPF-in-WinForms-in-WPF, nested arbitrarily deep) is still fully walkable.
/// Must be called on the app's UI thread; callers driving this from another thread (e.g.
/// <see cref="UiHookServer"/>) are responsible for marshaling onto the Dispatcher first.
/// </summary>
public sealed class UiTreeWalker
{
    private readonly IUiHookLogger _logger;

    public UiTreeWalker(IUiHookLogger? logger = null)
    {
        _logger = logger ?? TraceUiHookLogger.Instance;
    }

    public UiSnapshotResult WalkWpf(DependencyObject root)
    {
        var live = new Dictionary<string, object>();
        var snapshot = BuildWpf(root, ResolveId(root, root.GetType().Name), live);
        return new UiSnapshotResult { Root = snapshot, LiveElementsById = live };
    }

    public UiSnapshotResult WalkWinForms(Control root)
    {
        var live = new Dictionary<string, object>();
        var snapshot = BuildWinForms(root, ResolveId(root, root.GetType().Name), live);
        return new UiSnapshotResult { Root = snapshot, LiveElementsById = live };
    }

    public string? Get(UiSnapshotResult snapshot, string id)
    {
        var (node, _, accessor) = Resolve(snapshot, id);
        return accessor.GetValue?.Invoke(node);
    }

    public bool Set(UiSnapshotResult snapshot, string id, string? value)
    {
        var (node, _, accessor) = Resolve(snapshot, id);
        if (accessor.SetValue is null)
        {
            return false;
        }

        accessor.SetValue(node, value);
        return true;
    }

    public bool Click(UiSnapshotResult snapshot, string id)
    {
        var (node, _, accessor) = Resolve(snapshot, id);
        if (accessor.Click is null)
        {
            return false;
        }

        accessor.Click(node);
        return true;
    }

    public bool? GetSelected(UiSnapshotResult snapshot, string id)
    {
        var (node, _, accessor) = Resolve(snapshot, id);
        return accessor.GetSelected?.Invoke(node);
    }

    /// <summary>
    /// Returns the dropdown/list option strings for <paramref name="id"/>, or <c>null</c>
    /// when the control type has no options accessor (not a selector). The strings are the
    /// same form <see cref="Set"/> matches against.
    /// </summary>
    public IReadOnlyList<string>? GetOptions(UiSnapshotResult snapshot, string id)
    {
        var (node, _, accessor) = Resolve(snapshot, id);
        return accessor.GetOptions?.Invoke(node);
    }

    /// <summary>
    /// Returns the full columns/rows/selection for a list-like control (ListView,
    /// DataGridView, WPF ListView+GridView, DataGrid), or <c>null</c> when the control type has
    /// no row accessor. Unlike <see cref="ElementSnapshot.RowCount"/>, this materializes every
    /// cell's display text, so it is a separate on-demand call rather than part of every walk.
    /// </summary>
    public ListData? GetListData(UiSnapshotResult snapshot, string id)
    {
        var (node, _, accessor) = Resolve(snapshot, id);
        return accessor.GetListData?.Invoke(node);
    }

    /// <summary>
    /// Replaces the current row selection on a list-like control with <paramref name="indices"/>.
    /// Returns <c>false</c> when the control type has no row-selection setter (not a list).
    /// </summary>
    public bool SetSelectedRows(UiSnapshotResult snapshot, string id, IReadOnlyList<int> indices)
    {
        var (node, _, accessor) = Resolve(snapshot, id);
        if (accessor.SetSelectedRowIndices is null)
        {
            return false;
        }

        accessor.SetSelectedRowIndices(node, indices);
        return true;
    }

    private static (object Node, UiFramework Framework, ControlAccessor Accessor) Resolve(UiSnapshotResult snapshot, string id)
    {
        if (!snapshot.LiveElementsById.TryGetValue(id, out var node))
        {
            throw new KeyNotFoundException($"No element with id '{id}' in this snapshot.");
        }

        var framework = node is Control or ToolStripItem ? UiFramework.WinForms : UiFramework.Wpf;
        return (node, framework, AccessorResolver.Resolve(node.GetType(), framework));
    }

    private ElementSnapshot BuildWpf(DependencyObject node, string id, Dictionary<string, object> live)
    {
        Register(live, id, node);

        if (node is WindowsFormsHost host)
        {
            var hostSnapshot = MakeSnapshot(id, node, UiFramework.Wpf, AccessorResolver.Resolve(node.GetType(), UiFramework.Wpf));
            if (host.Child is { } child)
            {
                hostSnapshot.Children.Add(BuildWinForms(child, ChildId(child, id, 0), live));
            }

            return hostSnapshot;
        }

        var accessor = AccessorResolver.Resolve(node.GetType(), UiFramework.Wpf);
        var snapshot = MakeSnapshot(id, node, UiFramework.Wpf, accessor);
        if (accessor.Ignore)
        {
            return snapshot;
        }

        try
        {
            var childCount = VisualTreeHelper.GetChildrenCount(node);
            for (var i = 0; i < childCount; i++)
            {
                var child = VisualTreeHelper.GetChild(node, i);
                snapshot.Children.Add(BuildWpf(child, ChildId(child, id, i), live));
            }
        }
        catch (Exception ex)
        {
            _logger.Log("UiTreeWalker", $"Failed to enumerate WPF children of '{id}'", ex);
        }

        return snapshot;
    }

    private ElementSnapshot BuildWinForms(Control node, string id, Dictionary<string, object> live)
    {
        Register(live, id, node);

        if (node is ElementHost host)
        {
            var hostSnapshot = MakeSnapshot(id, node, UiFramework.WinForms, AccessorResolver.Resolve(node.GetType(), UiFramework.WinForms));
            if (host.Child is { } child)
            {
                hostSnapshot.Children.Add(BuildWpf(child, ChildId(child, id, 0), live));
            }

            return hostSnapshot;
        }

        var accessor = AccessorResolver.Resolve(node.GetType(), UiFramework.WinForms);
        var snapshot = MakeSnapshot(id, node, UiFramework.WinForms, accessor);
        if (accessor.Ignore)
        {
            return snapshot;
        }

        try
        {
            var index = 0;
            foreach (Control child in node.Controls)
            {
                snapshot.Children.Add(BuildWinForms(child, ChildId(child, id, index), live));
                index++;
            }

            // ToolStrip/MenuStrip/StatusStrip items (ToolStripButton, ToolStripMenuItem, ...)
            // live in a separate Items collection (ToolStripItemCollection) — ToolStripItem
            // isn't even a Control, so node.Controls above never sees them. Without this they
            // were invisible to the walker entirely: a ToolStrip/MenuStrip subclass showed up
            // as a childless leaf no matter how many buttons/menu items it actually held.
            if (node is ToolStrip toolStrip)
            {
                foreach (ToolStripItem item in toolStrip.Items)
                {
                    snapshot.Children.Add(BuildToolStripItem(item, ChildId(item, id, index), live));
                    index++;
                }
            }
        }
        catch (Exception ex)
        {
            _logger.Log("UiTreeWalker", $"Failed to enumerate WinForms children of '{id}'", ex);
        }

        return snapshot;
    }

    /// <summary>
    /// Walks a <see cref="ToolStripItem"/> (a ToolStrip/MenuStrip/StatusStrip's button, menu
    /// item, label, embedded combo/text box, ...) and, for <see cref="ToolStripDropDownItem"/>
    /// subclasses (ToolStripMenuItem, ToolStripDropDownButton, ToolStripSplitButton), recurses
    /// into its own nested <c>DropDownItems</c> — the same "items collection, not Controls"
    /// shape one level deeper, for cascading submenus.
    /// </summary>
    private ElementSnapshot BuildToolStripItem(ToolStripItem item, string id, Dictionary<string, object> live)
    {
        Register(live, id, item);

        var accessor = AccessorResolver.Resolve(item.GetType(), UiFramework.WinForms);
        var snapshot = MakeSnapshot(id, item, UiFramework.WinForms, accessor);
        if (accessor.Ignore)
        {
            return snapshot;
        }

        try
        {
            if (item is ToolStripDropDownItem dropDownItem)
            {
                var index = 0;
                foreach (ToolStripItem child in dropDownItem.DropDownItems)
                {
                    snapshot.Children.Add(BuildToolStripItem(child, ChildId(child, id, index), live));
                    index++;
                }
            }
        }
        catch (Exception ex)
        {
            _logger.Log("UiTreeWalker", $"Failed to enumerate ToolStripItem children of '{id}'", ex);
        }

        return snapshot;
    }

    private ElementSnapshot MakeSnapshot(string id, object node, UiFramework framework, ControlAccessor accessor)
    {
        string? value = null;
        bool? selected = null;
        int? rowCount = null;
        int? columnCount = null;

        if (!accessor.Ignore)
        {
            try
            {
                value = accessor.GetValue?.Invoke(node);
                selected = accessor.GetSelected?.Invoke(node);
                rowCount = accessor.RowCount?.Invoke(node);
                columnCount = accessor.ColumnCount?.Invoke(node);
            }
            catch (Exception ex)
            {
                _logger.Log("UiTreeWalker", $"Failed to read state for '{id}' ({node.GetType().FullName})", ex);
            }
        }

        return new ElementSnapshot
        {
            Id = id,
            TypeName = node.GetType().FullName ?? node.GetType().Name,
            Framework = framework,
            Value = value,
            IsEnabled = GetEnabled(node),
            IsVisible = GetVisible(node),
            IsSelected = selected,
            RowCount = rowCount,
            ColumnCount = columnCount
        };
    }

    private void Register(Dictionary<string, object> live, string id, object node)
    {
        if (!live.TryAdd(id, node))
        {
            _logger.Log("UiTreeWalker", $"Duplicate element id '{id}' — later element wins in the live lookup (snapshot tree still contains both).");
            live[id] = node;
        }
    }

    private static string ChildId(object child, string parentId, int index) =>
        ResolveId(child, $"{parentId}/{child.GetType().Name}[{index}]");

    private static string ResolveId(object node, string fallback)
    {
        if (node is DependencyObject dependencyObject)
        {
            var automationId = AutomationProperties.GetAutomationId(dependencyObject);
            if (!string.IsNullOrEmpty(automationId))
            {
                return automationId;
            }
        }
        else if (node is Control { Name.Length: > 0 } control)
        {
            return control.Name;
        }
        else if (node is ToolStripItem { Name.Length: > 0 } toolStripItem)
        {
            return toolStripItem.Name;
        }

        return fallback;
    }

    private static bool GetEnabled(object node) => node switch
    {
        UIElement element => element.IsEnabled,
        Control control => control.Enabled,
        ToolStripItem item => item.Enabled,
        _ => true
    };

    private static bool GetVisible(object node) => node switch
    {
        UIElement element => element.Visibility == Visibility.Visible,
        Control control => control.Visible,
        ToolStripItem item => item.Visible,
        _ => true
    };
}
