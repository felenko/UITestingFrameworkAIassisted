using System.Linq;
using System.Threading;
using UiHooks;
using WinForms = System.Windows.Forms;

namespace UiHooks.Tests;

[TestFixture]
[Apartment(ApartmentState.STA)]
public class ToolStripTests
{
    [Test]
    public void ToolStrip_ExposesItsButtonsAsChildren()
    {
        var toolStrip = new WinForms.ToolStrip { Name = "MainToolStrip" };
        toolStrip.Items.Add(new WinForms.ToolStripButton { Name = "btnPrint", Text = "Print" });
        toolStrip.Items.Add(new WinForms.ToolStripButton { Name = "btnSave", Text = "Save" });

        var panel = new WinForms.Panel();
        panel.Controls.Add(toolStrip);

        var walker = new UiTreeWalker();
        var snapshot = walker.WalkWinForms(panel);

        Assert.That(snapshot.LiveElementsById.Keys, Contains.Item("btnPrint"));
        Assert.That(walker.Get(snapshot, "btnPrint"), Is.EqualTo("Print"));
        Assert.That(walker.Get(snapshot, "btnSave"), Is.EqualTo("Save"));
    }

    [Test]
    public void ToolStripButton_ClickInvokesPerformClick()
    {
        var toolStrip = new WinForms.ToolStrip();
        var button = new WinForms.ToolStripButton { Name = "btnGo", Text = "Go" };
        var clicked = false;
        button.Click += (_, _) => clicked = true;
        toolStrip.Items.Add(button);

        var panel = new WinForms.Panel();
        panel.Controls.Add(toolStrip);

        var walker = new UiTreeWalker();
        var snapshot = walker.WalkWinForms(panel);

        Assert.That(walker.Click(snapshot, "btnGo"), Is.True);
        Assert.That(clicked, Is.True);
    }

    [Test]
    public void MenuStrip_ExposesNestedDropDownItems()
    {
        var menuStrip = new WinForms.MenuStrip { Name = "MainMenu" };
        var fileMenu = new WinForms.ToolStripMenuItem { Name = "fileMenu", Text = "File" };
        var openItem = new WinForms.ToolStripMenuItem { Name = "openItem", Text = "Open" };
        var saveItem = new WinForms.ToolStripMenuItem { Name = "saveItem", Text = "Save" };
        fileMenu.DropDownItems.Add(openItem);
        fileMenu.DropDownItems.Add(saveItem);
        menuStrip.Items.Add(fileMenu);

        var panel = new WinForms.Panel();
        panel.Controls.Add(menuStrip);

        var walker = new UiTreeWalker();
        var snapshot = walker.WalkWinForms(panel);

        Assert.That(walker.Get(snapshot, "fileMenu"), Is.EqualTo("File"));
        Assert.That(walker.Get(snapshot, "openItem"), Is.EqualTo("Open"));
        Assert.That(walker.Get(snapshot, "saveItem"), Is.EqualTo("Save"));

        var fileNode = snapshot.Root.Children
            .SelectMany(FlattenAll)
            .First(n => n.Id == "fileMenu");
        Assert.That(fileNode.Children.Select(c => c.Id), Is.EqualTo(new[] { "openItem", "saveItem" }));
    }

    [Test]
    public void ToolStripItem_ReflectsEnabledAndVisibleState()
    {
        var toolStrip = new WinForms.ToolStrip();
        var button = new WinForms.ToolStripButton { Name = "btnDisabled", Text = "X", Enabled = false, Visible = false };
        toolStrip.Items.Add(button);

        var panel = new WinForms.Panel();
        panel.Controls.Add(toolStrip);

        var walker = new UiTreeWalker();
        var snapshot = walker.WalkWinForms(panel);

        var node = FlattenAll(snapshot.Root).First(n => n.Id == "btnDisabled");
        Assert.That(node.IsEnabled, Is.False);
        Assert.That(node.IsVisible, Is.False);
        Assert.That(node.Framework, Is.EqualTo(UiFramework.WinForms));
    }

    private static System.Collections.Generic.IEnumerable<ElementSnapshot> FlattenAll(ElementSnapshot node)
    {
        yield return node;
        foreach (var child in node.Children)
        {
            foreach (var descendant in FlattenAll(child))
            {
                yield return descendant;
            }
        }
    }
}
