using System.Linq;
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
