using System.Linq;
using System.Collections.Generic;
using System.Threading;
using System.Windows.Automation;
using System.Windows.Controls;
using System.Windows.Forms.Integration;
using UiHooks;
using WinForms = System.Windows.Forms;

namespace UiHooks.Tests;

[TestFixture]
[Apartment(ApartmentState.STA)]
public class UiTreeWalkerTests
{
    [Test]
    public void DuplicateDesignerNames_HaveUniquePaths_AndNoAmbiguousShortAlias()
    {
        var first = new WinForms.Button { Name = "SharedButton", Text = "First" };
        var second = new WinForms.Button { Name = "SharedButton", Text = "Second" };
        var left = new WinForms.Panel { Name = "Left" };
        var right = new WinForms.Panel { Name = "Right" };
        left.Controls.Add(first);
        right.Controls.Add(second);
        var root = new WinForms.Panel { Name = "Root" };
        root.Controls.Add(left);
        root.Controls.Add(right);

        var walker = new UiTreeWalker();
        var snapshot = walker.WalkWinForms(root);
        var buttons = snapshot.Root.Children.SelectMany(x => x.Children).ToArray();

        Assert.That(buttons.Select(x => x.Path).Distinct().Count(), Is.EqualTo(2));
        Assert.That(buttons.All(x => !x.IsIdUnique), Is.True);
        Assert.That(walker.Get(snapshot, buttons[0].Path), Is.AnyOf("First", "Second"));
        Assert.Throws<KeyNotFoundException>(() => walker.Get(snapshot, "SharedButton"));
    }

    [Test]
    public void WpfName_IsUsedWhenAutomationIdIsMissing()
    {
        var button = new Button { Name = "NamedInXaml", Content = "Open" };
        var root = new StackPanel();
        root.Children.Add(button);

        var snapshot = new UiTreeWalker().WalkWpf(root);

        Assert.That(snapshot.Root.Children.Single().Id, Is.EqualTo("NamedInXaml"));
        Assert.That(snapshot.Root.Children.Single().IsIdUnique, Is.True);
    }

    [Test]
    public void NamedShellHosts_PropagateSemanticRegionsAcrossDescendants()
    {
        var navButton = new Button { Name = "Nav_Search", Content = "Search" };
        var nav = new StackPanel { Name = "navButtonsPanel" };
        nav.Children.Add(navButton);

        var contentButton = new Button { Name = "Create", Content = "Create" };
        var content = new StackPanel { Name = "contentHost" };
        content.Children.Add(contentButton);

        var root = new StackPanel { Name = "mainGrid" };
        root.Children.Add(nav);
        root.Children.Add(content);

        var snapshot = new UiTreeWalker().WalkWpf(root).Root;

        Assert.That(snapshot.Children[0].Region, Is.EqualTo("Navigation"));
        Assert.That(snapshot.Children[0].Children.Single().Region, Is.EqualTo("Navigation"));
        Assert.That(snapshot.Children[1].Region, Is.EqualTo("Content"));
        Assert.That(snapshot.Children[1].Children.Single().Region, Is.EqualTo("Content"));
    }

    [Test]
    public void ClosedWpfContextMenu_IsAttachedToItsContentOwner_AndClickable()
    {
        var clicked = false;
        var create = new MenuItem { Name = "menuItemCreate", Header = "Create SIN Alert" };
        create.Click += (_, _) => clicked = true;

        var owner = new Button { Name = "alertsGrid", Content = "Alerts" };
        owner.ContextMenu = new ContextMenu { Items = { create } };
        var content = new StackPanel { Name = "contentHost" };
        content.Children.Add(owner);

        var walker = new UiTreeWalker();
        var result = walker.WalkWpf(content);
        var menu = result.Root.Children.Single().Children.Single();
        var item = menu.Children.Single(x => x.Id == "menuItemCreate");

        Assert.That(menu.Role, Is.EqualTo("Menu"));
        Assert.That(menu.Region, Is.EqualTo("Content"));
        Assert.That(item.Role, Is.EqualTo("MenuItem"));
        Assert.That(item.Region, Is.EqualTo("Content"));
        Assert.That(walker.Click(result, item.Id), Is.True);
        Assert.That(clicked, Is.True);
    }

    [Test]
    public void WpfMenuItems_AreWalkedFromItems_AndRemainInContentRegion()
    {
        var clicked = false;
        var create = new MenuItem { Name = "menuItemCreate", Header = "Create SIN Alert" };
        create.Click += (_, _) => clicked = true;
        var menu = new Menu { Name = "menuBar", Items = { create } };
        var content = new StackPanel { Name = "contentHost" };
        content.Children.Add(menu);

        var walker = new UiTreeWalker();
        var result = walker.WalkWpf(content);
        var menuSnapshot = result.Root.Children.Single();
        var item = menuSnapshot.Children.Single(x => x.Id == "menuItemCreate");

        Assert.That(menuSnapshot.Role, Is.EqualTo("Menu"));
        Assert.That(menuSnapshot.Region, Is.EqualTo("Content"));
        Assert.That(item.Region, Is.EqualTo("Content"));
        Assert.That(walker.Click(result, item.Id), Is.True);
        Assert.That(clicked, Is.True);
    }

    [Test]
    public void CollapsedWpfAncestor_MakesDescendantEffectivelyHidden()
    {
        var button = new Button { Content = "Hidden" };
        var collapsed = new StackPanel { Visibility = System.Windows.Visibility.Collapsed };
        collapsed.Children.Add(button);
        var root = new StackPanel();
        root.Children.Add(collapsed);

        var snapshot = new UiTreeWalker().WalkWpf(root);

        Assert.That(snapshot.Root.Children.Single().Children.Single().IsVisible, Is.False);
    }

    [Test]
    public void SemanticRoles_WorkAcrossFrameworksAndDerivedControls()
    {
        var wpfButton = new Button();
        var generatedListHeader = new GridViewColumnHeader();
        var winFormsList = new DerivedListView { Name = "Results" };

        var walker = new UiTreeWalker();

        Assert.That(walker.WalkWpf(wpfButton).Root.Role, Is.EqualTo("Button"));
        Assert.That(walker.WalkWpf(generatedListHeader).Root.Role, Is.EqualTo("Other"));
        Assert.That(walker.WalkWinForms(winFormsList).Root.Role, Is.EqualTo("ListView"));
    }

    [Test]
    public void WalksPureWpfTree_ButtonIsFoundAndClickable()
    {
        var clicked = false;
        var button = new Button { Content = "Save" };
        AutomationProperties.SetAutomationId(button, "SaveButton");
        button.Click += (_, _) => clicked = true;

        var panel = new StackPanel();
        panel.Children.Add(button);

        var walker = new UiTreeWalker();
        var snapshot = walker.WalkWpf(panel);

        var buttonSnapshot = snapshot.Root.Children.Single();
        Assert.That(buttonSnapshot.Id, Is.EqualTo("SaveButton"));
        Assert.That(buttonSnapshot.Framework, Is.EqualTo(UiFramework.Wpf));
        Assert.That(buttonSnapshot.Value, Is.EqualTo("Save"));

        Assert.That(walker.Click(snapshot, "SaveButton"), Is.True);
        Assert.That(clicked, Is.True);
    }

    [Test]
    public void WalksPureWinFormsTree_TextBoxGetAndSet()
    {
        var textBox = new WinForms.TextBox { Name = "Notes", Text = "hello" };
        var panel = new WinForms.Panel();
        panel.Controls.Add(textBox);

        var walker = new UiTreeWalker();
        var snapshot = walker.WalkWinForms(panel);

        var textSnapshot = snapshot.Root.Children.Single();
        Assert.That(textSnapshot.Id, Is.EqualTo("Notes"));
        Assert.That(textSnapshot.Framework, Is.EqualTo(UiFramework.WinForms));
        Assert.That(textSnapshot.Value, Is.EqualTo("hello"));

        Assert.That(walker.Set(snapshot, "Notes", "updated"), Is.True);
        Assert.That(textBox.Text, Is.EqualTo("updated"));
    }

    [Test]
    public void SwitchesAtWindowsFormsHostBoundary()
    {
        var winFormsButton = new WinForms.Button { Name = "InnerButton", Text = "Click me" };
        var host = new WindowsFormsHost { Child = winFormsButton };

        var wpfPanel = new StackPanel();
        wpfPanel.Children.Add(host);

        var walker = new UiTreeWalker();
        var snapshot = walker.WalkWpf(wpfPanel);

        var hostSnapshot = snapshot.Root.Children.Single();
        Assert.That(hostSnapshot.Framework, Is.EqualTo(UiFramework.Wpf));

        var buttonSnapshot = hostSnapshot.Children.Single();
        Assert.That(buttonSnapshot.Framework, Is.EqualTo(UiFramework.WinForms));
        Assert.That(buttonSnapshot.Id, Is.EqualTo("InnerButton"));
        Assert.That(buttonSnapshot.Value, Is.EqualTo("Click me"));
    }

    [Test]
    public void SwitchesAtElementHostBoundary()
    {
        var wpfTextBox = new TextBox { Text = "wpf value" };
        AutomationProperties.SetAutomationId(wpfTextBox, "InnerTextBox");
        var elementHost = new WinForms.Integration.ElementHost { Child = wpfTextBox };

        var winFormsPanel = new WinForms.Panel();
        winFormsPanel.Controls.Add(elementHost);

        var walker = new UiTreeWalker();
        var snapshot = walker.WalkWinForms(winFormsPanel);

        var hostSnapshot = snapshot.Root.Children.Single();
        Assert.That(hostSnapshot.Framework, Is.EqualTo(UiFramework.WinForms));

        var textBoxSnapshot = hostSnapshot.Children.Single();
        Assert.That(textBoxSnapshot.Framework, Is.EqualTo(UiFramework.Wpf));
        Assert.That(textBoxSnapshot.Id, Is.EqualTo("InnerTextBox"));
        Assert.That(textBoxSnapshot.Value, Is.EqualTo("wpf value"));
    }

    [Test]
    public void ThreeLevelNestedBoundaryCrossing_MatchesRealHybridPattern()
    {
        // WPF -> WindowsFormsHost -> WinForms Panel -> ElementHost -> WPF TextBox
        // (the same nesting shape as BiometricaVisualCasino6UI's SpellBox/TextBoxSpellCheck)
        var innerTextBox = new TextBox { Text = "nested" };
        AutomationProperties.SetAutomationId(innerTextBox, "Nested");
        var innerElementHost = new WinForms.Integration.ElementHost { Child = innerTextBox };

        var winFormsPanel = new WinForms.Panel { Name = "MiddlePanel" };
        winFormsPanel.Controls.Add(innerElementHost);

        var outerHost = new WindowsFormsHost { Child = winFormsPanel };

        var root = new StackPanel();
        root.Children.Add(outerHost);

        var walker = new UiTreeWalker();
        var snapshot = walker.WalkWpf(root);

        var level1 = snapshot.Root.Children.Single();
        Assert.That(level1.Framework, Is.EqualTo(UiFramework.Wpf));

        var level2 = level1.Children.Single();
        Assert.That(level2.Framework, Is.EqualTo(UiFramework.WinForms));
        Assert.That(level2.Id, Is.EqualTo("MiddlePanel"));

        var level3 = level2.Children.Single();
        Assert.That(level3.Framework, Is.EqualTo(UiFramework.WinForms));

        var level4 = level3.Children.Single();
        Assert.That(level4.Framework, Is.EqualTo(UiFramework.Wpf));
        Assert.That(level4.Id, Is.EqualTo("Nested"));
        Assert.That(level4.Value, Is.EqualTo("nested"));

        Assert.That(walker.Get(snapshot, "Nested"), Is.EqualTo("nested"));
        Assert.That(walker.Set(snapshot, "Nested", "changed"), Is.True);
        Assert.That(innerTextBox.Text, Is.EqualTo("changed"));
    }
}

internal sealed class DerivedListView : WinForms.ListView
{
}
