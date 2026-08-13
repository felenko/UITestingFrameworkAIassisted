using System.Text.Json;
using System.Threading;
using System.Windows;
using System.Windows.Automation;
using System.Windows.Controls;
using UiHooks;

namespace UiHooks.Tests;

[TestFixture]
[Apartment(ApartmentState.STA)]
public class DeepTreeSerializationTests
{
    // A real app's WPF visual tree routinely nests past System.Text.Json's default MaxDepth of
    // 64 in control-template chrome alone, long before reaching an actual control — this isn't
    // an object cycle (the walker builds a strict tree via top-down recursion, never reusing a
    // node), just legitimate depth. Regression test for that: UiHookServer.JsonOptions must be
    // able to serialize a tree this deep without throwing.
    [Test]
    public void Serialize_HandlesTreeDeeperThanDefaultJsonMaxDepth()
    {
        const int depth = 200;
        FrameworkElement leaf = new TextBlock { Text = "leaf" };
        FrameworkElement root = leaf;
        for (var i = 0; i < depth; i++)
        {
            var border = new Border();
            border.Child = root;
            root = border;
        }

        AutomationProperties.SetAutomationId(root, "DeepRoot");

        var walker = new UiTreeWalker();
        var snapshot = walker.WalkWpf(root);

        Assert.DoesNotThrow(() =>
            JsonSerializer.Serialize(new { ok = true, data = snapshot.Root }, UiHookServer.JsonOptions));
    }
}
