using System.Collections.Generic;
using System.Threading;
using System.Windows.Automation;
using System.Windows.Controls;
using UiHooks;
using WinForms = System.Windows.Forms;

namespace UiHooks.Tests;

public sealed class NamedPerson
{
    public string Name { get; init; } = "";
    public override string ToString() => "NamedPerson";
}

[TestFixture]
[Apartment(ApartmentState.STA)]
public class SelectorOptionsTests
{
    [Test]
    public void WpfComboBox_ListsStringItems_AndSetSelectsMatchingOption()
    {
        var combo = new ComboBox();
        AutomationProperties.SetAutomationId(combo, "RoleCombo");
        combo.Items.Add("Dealer");
        combo.Items.Add("Pit Boss");
        combo.Items.Add("Supervisor");

        var panel = new StackPanel();
        panel.Children.Add(combo);

        var walker = new UiTreeWalker();
        var snapshot = walker.WalkWpf(panel);

        Assert.That(walker.GetOptions(snapshot, "RoleCombo"), Is.EqualTo(new[] { "Dealer", "Pit Boss", "Supervisor" }));
        Assert.That(walker.Set(snapshot, "RoleCombo", "Pit Boss"), Is.True);
        Assert.That(walker.Get(snapshot, "RoleCombo"), Is.EqualTo("Pit Boss"));
        Assert.That(combo.SelectedIndex, Is.EqualTo(1));
    }

    [Test]
    public void WpfComboBox_ListsComboBoxItemContent()
    {
        var combo = new ComboBox();
        AutomationProperties.SetAutomationId(combo, "RoleCombo");
        combo.Items.Add(new ComboBoxItem { Content = "Dealer" });
        combo.Items.Add(new ComboBoxItem { Content = "Pit Boss" });

        var panel = new StackPanel();
        panel.Children.Add(combo);

        var walker = new UiTreeWalker();
        var snapshot = walker.WalkWpf(panel);

        Assert.That(walker.GetOptions(snapshot, "RoleCombo"), Is.EqualTo(new[] { "Dealer", "Pit Boss" }));
        Assert.That(walker.Set(snapshot, "RoleCombo", "Dealer"), Is.True);
        Assert.That(walker.Get(snapshot, "RoleCombo"), Is.EqualTo("Dealer"));
    }

    [Test]
    public void WpfComboBox_UsesDisplayMemberPath()
    {
        var combo = new ComboBox { DisplayMemberPath = "Name" };
        AutomationProperties.SetAutomationId(combo, "PeopleCombo");
        combo.Items.Add(new NamedPerson { Name = "Alice" });
        combo.Items.Add(new NamedPerson { Name = "Bob" });

        var panel = new StackPanel();
        panel.Children.Add(combo);

        var walker = new UiTreeWalker();
        var snapshot = walker.WalkWpf(panel);

        Assert.That(walker.GetOptions(snapshot, "PeopleCombo"), Is.EqualTo(new[] { "Alice", "Bob" }));
        Assert.That(walker.Set(snapshot, "PeopleCombo", "Bob"), Is.True);
        Assert.That(walker.Get(snapshot, "PeopleCombo"), Is.EqualTo("Bob"));
        Assert.That(((NamedPerson)combo.SelectedItem).Name, Is.EqualTo("Bob"));
    }

    [Test]
    public void WinFormsComboBox_ListsItems_AndHonorsDisplayMember()
    {
        var combo = new WinForms.ComboBox { Name = "PeopleCombo", DisplayMember = "Name" };
        combo.Items.Add(new NamedPerson { Name = "Alice" });
        combo.Items.Add(new NamedPerson { Name = "Bob" });

        var panel = new WinForms.Panel();
        panel.Controls.Add(combo);

        var walker = new UiTreeWalker();
        var snapshot = walker.WalkWinForms(panel);

        Assert.That(walker.GetOptions(snapshot, "PeopleCombo"), Is.EqualTo(new[] { "Alice", "Bob" }));
        Assert.That(walker.Set(snapshot, "PeopleCombo", "Alice"), Is.True);
        Assert.That(walker.Get(snapshot, "PeopleCombo"), Is.EqualTo("Alice"));
    }

    [Test]
    public void WinFormsTabControl_ListsPageText_AndSetSwitchesTab()
    {
        var tabControl = new WinForms.TabControl { Name = "MainTabs" };
        tabControl.TabPages.Add(new WinForms.TabPage("Patrons"));
        tabControl.TabPages.Add(new WinForms.TabPage("Cases"));

        var panel = new WinForms.Panel();
        panel.Controls.Add(tabControl);

        var walker = new UiTreeWalker();
        var snapshot = walker.WalkWinForms(panel);

        Assert.That(walker.GetOptions(snapshot, "MainTabs"), Is.EqualTo(new[] { "Patrons", "Cases" }));
        Assert.That(walker.Set(snapshot, "MainTabs", "Cases"), Is.True);
        Assert.That(walker.Get(snapshot, "MainTabs"), Is.EqualTo("Cases"));
        Assert.That(tabControl.SelectedIndex, Is.EqualTo(1));
    }

    [Test]
    public void Button_HasNoOptionsAccessor()
    {
        var button = new Button { Content = "Save" };
        AutomationProperties.SetAutomationId(button, "SaveButton");
        var panel = new StackPanel();
        panel.Children.Add(button);

        var walker = new UiTreeWalker();
        var snapshot = walker.WalkWpf(panel);

        Assert.That(walker.GetOptions(snapshot, "SaveButton"), Is.Null);
    }

    [Test]
    public void CustomControl_OptionsProperty_IsEnumerated()
    {
        var custom = new CustomDropdownControl { Choices = new List<string> { "Red", "Green", "Blue" } };
        AutomationProperties.SetAutomationId(custom, "ColorPick");
        var panel = new StackPanel();
        panel.Children.Add(custom);

        var walker = new UiTreeWalker();
        var snapshot = walker.WalkWpf(panel);

        Assert.That(walker.GetOptions(snapshot, "ColorPick"), Is.EqualTo(new[] { "Red", "Green", "Blue" }));
    }
}

[UiHookControl(OptionsProperty = nameof(Choices))]
public class CustomDropdownControl : ContentControl
{
    public List<string> Choices { get; init; } = new();
}
