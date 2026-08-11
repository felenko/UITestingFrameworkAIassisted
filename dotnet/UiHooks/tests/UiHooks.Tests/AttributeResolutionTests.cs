using System.Linq;
using System.Threading;
using System.Windows.Automation;
using System.Windows.Controls;
using UiHooks;

namespace UiHooks.Tests;

/// <summary>A custom control whose value/click/selection semantics aren't standard, exercised via UiHookControlAttribute.</summary>
[UiHookControl(ValueProperty = nameof(Note), ClickMethod = nameof(Activate), SelectedProperty = nameof(IsActive))]
public class CustomNoteControl : ContentControl
{
    public string Note { get; set; } = string.Empty;
    public bool IsActive { get; private set; }
    public bool Activated { get; private set; }

    public void Activate()
    {
        Activated = true;
        IsActive = true;
    }
}

/// <summary>A container whose subtree should never be walked (e.g. a decorative/internal panel).</summary>
[UiHookControl(Ignore = true)]
public class HiddenContainer : StackPanel
{
}

[TestFixture]
[Apartment(ApartmentState.STA)]
public class AttributeResolutionTests
{
    [Test]
    public void AttributeOverridesConvention_ValueClickAndSelectedAllRouteThroughAttribute()
    {
        var custom = new CustomNoteControl { Note = "initial" };
        AutomationProperties.SetAutomationId(custom, "CustomNote");

        var panel = new StackPanel();
        panel.Children.Add(custom);

        var walker = new UiTreeWalker();
        var snapshot = walker.WalkWpf(panel);

        var customSnapshot = snapshot.Root.Children.Single();
        Assert.That(customSnapshot.Value, Is.EqualTo("initial"));
        Assert.That(customSnapshot.IsSelected, Is.False);

        Assert.That(walker.Click(snapshot, "CustomNote"), Is.True);
        Assert.That(custom.Activated, Is.True);
        Assert.That(walker.GetSelected(snapshot, "CustomNote"), Is.True);

        // Snapshot and action agree: re-walking now reports the same IsSelected the action just produced.
        var refreshed = walker.WalkWpf(panel).Root.Children.Single();
        Assert.That(refreshed.IsSelected, Is.True);
    }

    [Test]
    public void IgnoredControl_IsReportedButItsSubtreeIsExcluded()
    {
        var hidden = new HiddenContainer();
        hidden.Children.Add(new Button { Content = "should not appear" });

        var root = new StackPanel();
        root.Children.Add(hidden);

        var walker = new UiTreeWalker();
        var snapshot = walker.WalkWpf(root);

        var hiddenSnapshot = snapshot.Root.Children.Single();
        Assert.That(hiddenSnapshot.Children, Is.Empty);
    }
}
