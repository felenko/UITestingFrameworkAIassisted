using System;
using System.Collections.Concurrent;
using System.Reflection;
using System.Windows;
using System.Windows.Automation.Peers;
using System.Windows.Automation.Provider;

namespace UiHooks.Conventions;

/// <summary>
/// Universal "click" for any WPF <see cref="UIElement"/>. Prefers reflectively invoking the
/// protected, parameterless <c>OnClick</c> that <c>ButtonBase</c> (and therefore
/// <c>ToggleButton</c>/<c>CheckBox</c>/<c>RadioButton</c>) declares — this fires the Click
/// event and command execution exactly like a real click, and works even for elements that
/// were never attached to a live <c>PresentationSource</c> (e.g. under test). Falls back to
/// the automation-peer Invoke/Toggle/SelectionItem pattern for elements with no such method.
/// </summary>
internal static class WpfInvoke
{
    private static readonly ConcurrentDictionary<Type, MethodInfo?> OnClickCache = new();

    public static void Click(UIElement element)
    {
        var onClick = OnClickCache.GetOrAdd(element.GetType(), FindOnClick);
        if (onClick is not null)
        {
            onClick.Invoke(element, null);
            return;
        }

        ClickViaAutomationPeer(element);
    }

    private static MethodInfo? FindOnClick(Type type) =>
        type.GetMethod("OnClick", BindingFlags.NonPublic | BindingFlags.Instance, null, Type.EmptyTypes, null);

    private static void ClickViaAutomationPeer(UIElement element)
    {
        var peer = UIElementAutomationPeer.FromElement(element)
                   ?? UIElementAutomationPeer.CreatePeerForElement(element);
        if (peer is null)
        {
            return;
        }

        if (peer.GetPattern(PatternInterface.Invoke) is IInvokeProvider invoke)
        {
            invoke.Invoke();
            return;
        }

        if (peer.GetPattern(PatternInterface.Toggle) is IToggleProvider toggle)
        {
            toggle.Toggle();
            return;
        }

        if (peer.GetPattern(PatternInterface.SelectionItem) is ISelectionItemProvider selectionItem)
        {
            selectionItem.Select();
        }
    }
}
