using System.Threading;
using System.Windows.Automation;
using System.Windows.Controls;
using UiHooks;

namespace UiHooks.Tests;

[TestFixture]
[Apartment(ApartmentState.STA)]
public class DisplayTextTests
{
    // Real-world buttons/menu items commonly wrap an icon + label in a
    // DockPanel/StackPanel rather than setting Content to a plain string
    // (see NavButtonsPanel-style nav buttons found crawling a real app).
    // Content.ToString() on that DockPanel returns its CLR type name, not
    // the visible caption — GetValue must walk the visual tree for the text.
    [Test]
    public void Button_WithIconAndTextContent_ReturnsVisibleCaptionNotTypeName()
    {
        var button = new Button();
        AutomationProperties.SetAutomationId(button, "Nav_Search");
        var panel = new DockPanel();
        panel.Children.Add(new Image { Width = 24, Height = 24 });
        panel.Children.Add(new TextBlock { Text = "Search" });
        button.Content = panel;

        var root = new StackPanel();
        root.Children.Add(button);

        var walker = new UiTreeWalker();
        var snapshot = walker.WalkWpf(root);

        Assert.That(walker.Get(snapshot, "Nav_Search"), Is.EqualTo("Search"));
    }

    [Test]
    public void Button_WithPlainStringContent_StillWorks()
    {
        var button = new Button { Content = "OK" };
        AutomationProperties.SetAutomationId(button, "OkButton");
        var root = new StackPanel();
        root.Children.Add(button);

        var walker = new UiTreeWalker();
        var snapshot = walker.WalkWpf(root);

        Assert.That(walker.Get(snapshot, "OkButton"), Is.EqualTo("OK"));
    }

    [Test]
    public void MenuItem_WithIconAndTextHeader_ReturnsVisibleCaption()
    {
        // MenuItem is hosted directly in a plain Panel here rather than a Menu's
        // Items collection — a Menu only realizes its items as visual children
        // once its ItemContainerGenerator has run (needs layout/a live window),
        // which never happens in this headless test. MenuItem is itself a
        // normal Control, so it doesn't require a Menu host to test GetValue.
        var menuItem = new MenuItem();
        AutomationProperties.SetAutomationId(menuItem, "PrintMenuItem");
        var header = new DockPanel();
        header.Children.Add(new TextBlock { Text = "Print" });
        menuItem.Header = header;

        var root = new StackPanel();
        root.Children.Add(menuItem);

        var walker = new UiTreeWalker();
        var snapshot = walker.WalkWpf(root);

        Assert.That(walker.Get(snapshot, "PrintMenuItem"), Is.EqualTo("Print"));
    }

    [Test]
    public void MenuItem_WithPlainStringHeader_StillWorks()
    {
        var menuItem = new MenuItem { Header = "Save" };
        AutomationProperties.SetAutomationId(menuItem, "SaveMenuItem");
        var root = new StackPanel();
        root.Children.Add(menuItem);

        var walker = new UiTreeWalker();
        var snapshot = walker.WalkWpf(root);

        Assert.That(walker.Get(snapshot, "SaveMenuItem"), Is.EqualTo("Save"));
    }

    [Test]
    public void Button_WithEmptyVisualContent_FallsBackToTypeNameNotThrow()
    {
        // No TextBlock anywhere inside — GetDisplayText should fall back to
        // ToString() rather than throw or return an empty string silently
        // masking a real problem.
        var button = new Button();
        AutomationProperties.SetAutomationId(button, "IconOnlyButton");
        var panel = new DockPanel();
        panel.Children.Add(new Image { Width = 16, Height = 16 });
        button.Content = panel;

        var root = new StackPanel();
        root.Children.Add(button);

        var walker = new UiTreeWalker();
        var snapshot = walker.WalkWpf(root);

        Assert.That(walker.Get(snapshot, "IconOnlyButton"), Does.Contain("DockPanel"));
    }
}
