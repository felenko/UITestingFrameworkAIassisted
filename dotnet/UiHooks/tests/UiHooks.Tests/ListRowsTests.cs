using System.Threading;
using System.Windows.Automation;
using System.Windows.Controls;
using UiHooks;
using WinForms = System.Windows.Forms;

namespace UiHooks.Tests;

[TestFixture]
[Apartment(ApartmentState.STA)]
public class ListRowsTests
{
    [Test]
    public void WinFormsListView_ExposesColumnsRowsAndSelection()
    {
        var listView = new WinForms.ListView { Name = "PeopleList", View = WinForms.View.Details, MultiSelect = true };
        listView.Columns.Add("Name");
        listView.Columns.Add("Status");
        var alice = new WinForms.ListViewItem(new[] { "Alice", "Active" });
        var bob = new WinForms.ListViewItem(new[] { "Bob", "Inactive" });
        listView.Items.AddRange(new[] { alice, bob });

        var panel = new WinForms.Panel();
        panel.Controls.Add(listView);
        _ = listView.Handle; // ListView selection state is native-backed; needs a real handle to read/write.
        bob.Selected = true;

        var walker = new UiTreeWalker();
        var snapshot = walker.WalkWinForms(panel);
        var node = FindWinForms(snapshot.Root, "PeopleList");

        Assert.That(node!.RowCount, Is.EqualTo(2));
        Assert.That(node.ColumnCount, Is.EqualTo(2));

        var data = walker.GetListData(snapshot, "PeopleList");
        Assert.That(data, Is.Not.Null);
        Assert.That(data!.Columns, Is.EqualTo(new[] { "Name", "Status" }));
        Assert.That(data.Rows, Is.EqualTo(new[] { new[] { "Alice", "Active" }, new[] { "Bob", "Inactive" } }));
        Assert.That(data.SelectedIndices, Is.EqualTo(new[] { 1 }));

        Assert.That(walker.SetSelectedRows(snapshot, "PeopleList", new[] { 0 }), Is.True);
        Assert.That(walker.GetListData(snapshot, "PeopleList")!.SelectedIndices, Is.EqualTo(new[] { 0 }));
    }

    [Test]
    public void WinFormsListView_NonDetailsView_FallsBackToOneCellPerItem()
    {
        var listView = new WinForms.ListView { Name = "IconList", View = WinForms.View.LargeIcon };
        listView.Items.Add(new WinForms.ListViewItem("Alice"));
        listView.Items.Add(new WinForms.ListViewItem("Bob"));

        var panel = new WinForms.Panel();
        panel.Controls.Add(listView);

        var walker = new UiTreeWalker();
        var snapshot = walker.WalkWinForms(panel);

        var data = walker.GetListData(snapshot, "IconList");
        Assert.That(data!.Columns, Is.Empty);
        Assert.That(data.Rows, Is.EqualTo(new[] { new[] { "Alice" }, new[] { "Bob" } }));
    }

    [Test]
    public void WinFormsDataGridView_ExposesColumnsRowsAndSelection()
    {
        var grid = new WinForms.DataGridView { Name = "Grid" };
        grid.Columns.Add("name", "Name");
        grid.Columns.Add("status", "Status");
        grid.Rows.Add("Alice", "Active");
        grid.Rows.Add("Bob", "Inactive");
        grid.Rows[1].Selected = true;

        var panel = new WinForms.Panel();
        panel.Controls.Add(grid);

        var walker = new UiTreeWalker();
        var snapshot = walker.WalkWinForms(panel);
        var node = FindWinForms(snapshot.Root, "Grid");

        Assert.That(node!.RowCount, Is.EqualTo(2));
        Assert.That(node.ColumnCount, Is.EqualTo(2));

        var data = walker.GetListData(snapshot, "Grid");
        Assert.That(data!.Columns, Is.EqualTo(new[] { "Name", "Status" }));
        Assert.That(data.Rows, Is.EqualTo(new[] { new[] { "Alice", "Active" }, new[] { "Bob", "Inactive" } }));
        Assert.That(data.SelectedIndices, Is.EqualTo(new[] { 1 }));
    }

    [Test]
    public void WpfListView_WithGridView_ExposesColumnsAndRows()
    {
        var listView = new ListView { SelectionMode = System.Windows.Controls.SelectionMode.Extended };
        AutomationProperties.SetAutomationId(listView, "PeopleList");
        var gridView = new GridView();
        gridView.Columns.Add(new GridViewColumn { Header = "Name", DisplayMemberBinding = new System.Windows.Data.Binding("Name") });
        listView.View = gridView;
        listView.Items.Add(new NamedPerson { Name = "Alice" });
        listView.Items.Add(new NamedPerson { Name = "Bob" });
        listView.SelectedItems.Add(listView.Items[1]);

        var panel = new StackPanel();
        panel.Children.Add(listView);

        var walker = new UiTreeWalker();
        var snapshot = walker.WalkWpf(panel);

        var data = walker.GetListData(snapshot, "PeopleList");
        Assert.That(data!.Columns, Is.EqualTo(new[] { "Name" }));
        Assert.That(data.Rows, Is.EqualTo(new[] { new[] { "Alice" }, new[] { "Bob" } }));
        Assert.That(data.SelectedIndices, Is.EqualTo(new[] { 1 }));

        Assert.That(walker.SetSelectedRows(snapshot, "PeopleList", new[] { 0 }), Is.True);
        Assert.That(walker.GetListData(snapshot, "PeopleList")!.SelectedIndices, Is.EqualTo(new[] { 0 }));
    }

    [Test]
    public void PlainListBox_HasNoRowData()
    {
        var listBox = new ListBox();
        AutomationProperties.SetAutomationId(listBox, "PlainList");
        listBox.Items.Add("Alice");
        listBox.Items.Add("Bob");

        var panel = new StackPanel();
        panel.Children.Add(listBox);

        var walker = new UiTreeWalker();
        var snapshot = walker.WalkWpf(panel);
        var node = FindWpf(snapshot.Root, "PlainList");

        Assert.That(node!.RowCount, Is.Null);
        Assert.That(node.ColumnCount, Is.Null);
        Assert.That(walker.GetListData(snapshot, "PlainList"), Is.Null);
    }

    private static ElementSnapshot? FindWinForms(ElementSnapshot node, string id) => Find(node, id);
    private static ElementSnapshot? FindWpf(ElementSnapshot node, string id) => Find(node, id);

    private static ElementSnapshot? Find(ElementSnapshot node, string id)
    {
        if (node.Id == id)
        {
            return node;
        }

        foreach (var child in node.Children)
        {
            if (Find(child, id) is { } found)
            {
                return found;
            }
        }

        return null;
    }
}
