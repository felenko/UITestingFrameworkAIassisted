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
        var ambiguousIds = new HashSet<string>();
        var rootId = ResolveId(root, root.GetType().Name);
        var snapshot = BuildWpf(root, rootId, rootId, "Application", live, ambiguousIds);
        MarkUniqueIds(snapshot);
        return new UiSnapshotResult { Root = snapshot, LiveElementsById = live };
    }

    public UiSnapshotResult WalkWinForms(Control root)
    {
        var live = new Dictionary<string, object>();
        var ambiguousIds = new HashSet<string>();
        var rootId = ResolveId(root, root.GetType().Name);
        var snapshot = BuildWinForms(root, rootId, rootId, "Application", live, ambiguousIds);
        MarkUniqueIds(snapshot);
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

    private ElementSnapshot BuildWpf(DependencyObject node, string id, string path, string inheritedRegion,
        Dictionary<string, object> live, HashSet<string> ambiguousIds)
    {
        Register(live, id, path, node, ambiguousIds);
        var region = ResolveRegion(node, id, inheritedRegion);

        if (node is WindowsFormsHost host)
        {
            var hostSnapshot = MakeSnapshot(id, path, region, node, UiFramework.Wpf, AccessorResolver.Resolve(node.GetType(), UiFramework.Wpf));
            if (host.Child is { } child)
            {
                var childId = ChildId(child, 0);
                hostSnapshot.Children.Add(BuildWinForms(child, childId, ChildPath(path, childId, 0), region, live, ambiguousIds));
            }

            return hostSnapshot;
        }

        var accessor = AccessorResolver.Resolve(node.GetType(), UiFramework.Wpf);
        var snapshot = MakeSnapshot(id, path, region, node, UiFramework.Wpf, accessor);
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
                var childId = ChildId(child, i);
                snapshot.Children.Add(BuildWpf(child, childId, ChildPath(path, childId, i), region, live, ambiguousIds));
            }

            var semanticIndex = childCount;

            // A WPF ContextMenu is rendered in a separate Popup window, so it is
            // not a visual child of the control that owns it (and is normally not
            // in any visual tree at all until the user opens it).  It still forms
            // part of the user-facing command structure.  Attach the definition
            // beneath its owner so crawlers can discover such commands as
            // "Create SIN Alert" and "New Daily Log" without first guessing a
            // right-click gesture.
            if (node is FrameworkElement { ContextMenu: { } contextMenu } &&
                !ReferenceEquals(node, contextMenu))
            {
                var childId = ChildId(contextMenu, semanticIndex);
                snapshot.Children.Add(BuildWpf(contextMenu, childId,
                    ChildPath(path, childId, semanticIndex), region, live, ambiguousIds));
                semanticIndex++;
            }

            // MenuItem children also live in Items rather than the visual tree
            // while their submenu is closed. ContextMenu uses the same shape at
            // its first level. Limit this explicit Items walk to menu controls;
            // walking every ItemsControl would duplicate virtualized lists and
            // combo-box item containers.
            if (node is System.Windows.Controls.Menu or
                System.Windows.Controls.ContextMenu or
                System.Windows.Controls.MenuItem)
            {
                var items = ((System.Windows.Controls.ItemsControl)node).Items;
                foreach (var item in items)
                {
                    if (item is not DependencyObject child)
                    {
                        continue;
                    }

                    // A loaded top-level Menu often realizes its items into
                    // an ItemsPresenter, so the visual walk above has already
                    // emitted the exact same MenuItem object. Closed submenus
                    // and unrendered menus are not visual descendants and still
                    // need the explicit Items walk.
                    if (IsVisualDescendant(node, child))
                    {
                        continue;
                    }

                    var childId = ChildId(child, semanticIndex);
                    snapshot.Children.Add(BuildWpf(child, childId,
                        ChildPath(path, childId, semanticIndex), region, live, ambiguousIds));
                    semanticIndex++;
                }
            }
        }
        catch (Exception ex)
        {
            _logger.Log("UiTreeWalker", $"Failed to enumerate WPF children of '{id}'", ex);
        }

        return snapshot;
    }

    private static bool IsVisualDescendant(DependencyObject ancestor, DependencyObject candidate)
    {
        DependencyObject? current = candidate;
        while (current is not null)
        {
            if (ReferenceEquals(current, ancestor))
            {
                return true;
            }

            try
            {
                current = VisualTreeHelper.GetParent(current);
            }
            catch (InvalidOperationException)
            {
                return false;
            }
        }

        return false;
    }

    private ElementSnapshot BuildWinForms(Control node, string id, string path, string inheritedRegion,
        Dictionary<string, object> live, HashSet<string> ambiguousIds)
    {
        Register(live, id, path, node, ambiguousIds);
        var region = ResolveRegion(node, id, inheritedRegion);

        if (node is ElementHost host)
        {
            var hostSnapshot = MakeSnapshot(id, path, region, node, UiFramework.WinForms, AccessorResolver.Resolve(node.GetType(), UiFramework.WinForms));
            if (host.Child is { } child)
            {
                var childId = ChildId(child, 0);
                hostSnapshot.Children.Add(BuildWpf(child, childId, ChildPath(path, childId, 0), region, live, ambiguousIds));
            }

            return hostSnapshot;
        }

        var accessor = AccessorResolver.Resolve(node.GetType(), UiFramework.WinForms);
        var snapshot = MakeSnapshot(id, path, region, node, UiFramework.WinForms, accessor);
        if (accessor.Ignore)
        {
            return snapshot;
        }

        try
        {
            var index = 0;
            foreach (Control child in node.Controls)
            {
                var childId = ChildId(child, index);
                snapshot.Children.Add(BuildWinForms(child, childId, ChildPath(path, childId, index), region, live, ambiguousIds));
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
                    var childId = ChildId(item, index);
                    snapshot.Children.Add(BuildToolStripItem(item, childId, ChildPath(path, childId, index), region, live, ambiguousIds));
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
    private ElementSnapshot BuildToolStripItem(ToolStripItem item, string id, string path, string inheritedRegion,
        Dictionary<string, object> live, HashSet<string> ambiguousIds)
    {
        Register(live, id, path, item, ambiguousIds);
        var region = ResolveRegion(item, id, inheritedRegion);

        var accessor = AccessorResolver.Resolve(item.GetType(), UiFramework.WinForms);
        var snapshot = MakeSnapshot(id, path, region, item, UiFramework.WinForms, accessor);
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
                    var childId = ChildId(child, index);
                    snapshot.Children.Add(BuildToolStripItem(child, childId, ChildPath(path, childId, index), region, live, ambiguousIds));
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

    private ElementSnapshot MakeSnapshot(string id, string path, string region, object node, UiFramework framework, ControlAccessor accessor)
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
            Path = path,
            TypeName = node.GetType().FullName ?? node.GetType().Name,
            Framework = framework,
            Role = GetRole(node),
            Region = region,
            IsTemplatePart = node is FrameworkElement { TemplatedParent: not null },
            Value = value,
            IsEnabled = GetEnabled(node),
            IsVisible = GetVisible(node),
            IsSelected = selected,
            RowCount = rowCount,
            ColumnCount = columnCount
        };
    }

    private static string ResolveRegion(object node, string id, string inherited)
    {
        var key = id.Replace("_", "", StringComparison.Ordinal).Replace("-", "", StringComparison.Ordinal).ToLowerInvariant();
        var role = GetRole(node);

        if (key.Contains("contenthost") || key.Contains("maincontent")) return "Content";
        if (key.Contains("navbuttonspanel") || key.StartsWith("nav", StringComparison.Ordinal) || key.Contains("navigationpanel")) return "Navigation";
        // A top-level or explicitly shell-owned menu/toolbar belongs to the
        // application shell. A Menu named "menuBar" inside a Content host is
        // a screen-local command bar (VisualCasino uses this exact shape), so
        // it must retain Content ownership rather than being hoisted into
        // persistent chrome.
        if (inherited == "Application" &&
            (key.Contains("menubar") || key.Contains("toolbar") || role is "Menu" or "Toolbar")) return "Global";
        if (key.Contains("statusbar")) return "Status";
        return inherited;
    }

    private static void MarkUniqueIds(ElementSnapshot root)
    {
        var counts = new Dictionary<string, int>(StringComparer.Ordinal);
        Count(root);
        Apply(root);

        void Count(ElementSnapshot node)
        {
            counts[node.Id] = counts.TryGetValue(node.Id, out var count) ? count + 1 : 1;
            foreach (var child in node.Children) Count(child);
        }

        void Apply(ElementSnapshot node)
        {
            node.IsIdUnique = counts[node.Id] == 1;
            foreach (var child in node.Children) Apply(child);
        }
    }

    private void Register(Dictionary<string, object> live, string id, string path, object node,
        HashSet<string> ambiguousIds)
    {
        live[path] = node;
        if (path == id || ambiguousIds.Contains(id))
        {
            return;
        }
        if (!live.TryAdd(id, node))
        {
            live.Remove(id);
            ambiguousIds.Add(id);
            _logger.Log("UiTreeWalker", $"Duplicate element id '{id}' - short-id lookup disabled; use the node's unique Path.");
        }
    }

    private static string ChildId(object child, int index) =>
        ResolveId(child, $"{child.GetType().Name}[{index}]");

    private static string ChildPath(string parentPath, string childId, int index) =>
        $"{parentPath}/{childId}[{index}]";

    private static string ResolveId(object node, string fallback)
    {
        if (node is DependencyObject dependencyObject)
        {
            var automationId = AutomationProperties.GetAutomationId(dependencyObject);
            if (!string.IsNullOrEmpty(automationId))
            {
                return automationId;
            }
            if (dependencyObject is FrameworkElement { Name.Length: > 0 } frameworkElement)
            {
                return frameworkElement.Name;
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
        UIElement element => IsWpfEffectivelyVisible(element),
        Control control => control.Visible,
        ToolStripItem item => item.Visible,
        _ => true
    };

    private static bool IsWpfEffectivelyVisible(UIElement element)
    {
        DependencyObject? current = element;
        while (current is not null)
        {
            if (current is UIElement ancestor && ancestor.Visibility != Visibility.Visible)
            {
                return false;
            }
            current = VisualTreeHelper.GetParent(current);
        }
        return true;
    }

    private static string GetRole(object node) => node switch
    {
        Window or Form => "Window",

        ToolStripMenuItem => "MenuItem",
        ToolStripComboBox => "ComboBox",
        ToolStripTextBox => "TextBox",
        ToolStripButton or ToolStripDropDownButton or ToolStripSplitButton => "Button",
        ToolStripSeparator or ToolStripLabel => "Other",
        MenuStrip => "Menu",
        ToolStrip => "Toolbar",

        System.Windows.Controls.MenuItem => "MenuItem",
        System.Windows.Controls.Menu or System.Windows.Controls.ContextMenu => "Menu",
        System.Windows.Controls.ToolBar => "Toolbar",
        System.Windows.Controls.GridViewColumnHeader or System.Windows.Controls.Primitives.DataGridColumnHeader => "Other",
        System.Windows.Controls.TabControl or TabControl => "Tab",
        System.Windows.Controls.TabItem or TabPage => "TabItem",

        System.Windows.Controls.CheckBox or CheckBox => "CheckBox",
        System.Windows.Controls.RadioButton or RadioButton => "RadioButton",
        System.Windows.Controls.Primitives.ButtonBase or Button => "Button",

        System.Windows.Controls.ComboBox or ComboBox => "ComboBox",
        System.Windows.Controls.ListView or ListView => "ListView",
        System.Windows.Controls.ListBox or ListBox => "ListBox",
        System.Windows.Controls.DataGrid or DataGridView => "DataGrid",
        System.Windows.Controls.TreeView or TreeView => "TreeView",

        System.Windows.Controls.PasswordBox => "PasswordBox",
        System.Windows.Controls.TextBox or TextBoxBase => "TextBox",
        System.Windows.Controls.DatePicker or DateTimePicker => "DatePicker",
        NumericUpDown => "NumericUpDown",
        System.Windows.Controls.Slider or TrackBar => "Slider",
        System.Windows.Controls.ProgressBar or ProgressBar => "ProgressBar",
        System.Windows.Controls.Label or System.Windows.Controls.TextBlock or Label => "Label",

        System.Windows.Controls.UserControl or UserControl => "Group",
        _ => "Other"
    };
}
