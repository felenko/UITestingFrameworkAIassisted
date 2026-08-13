using System.Windows;
using System.Windows.Automation;
using System.Windows.Controls;
using System.Windows.Forms.Integration;
using UiHooks;
using WinForms = System.Windows.Forms;

namespace UiHooksDemo;

/// <summary>
/// Interaction logic for MainWindow.xaml. Builds a hybrid WPF-in-WinForms-in-WPF subtree in
/// code-behind, matching the nesting shape used by BiometricaVisualCasino6UI's
/// SpellBox/TextBoxSpellCheck (WPF Window -&gt; WindowsFormsHost -&gt; WinForms Panel -&gt;
/// ElementHost -&gt; WPF control), and starts <see cref="UiHookServer"/> so the whole tree
/// (native WPF controls plus the hybrid subtree) can be exercised over the named pipe.
/// </summary>
public partial class MainWindow : Window
{
    public MainWindow()
    {
        InitializeComponent();
        WpfListView.Items.Add(new DemoPerson { Name = "Alice", Role = "Dealer" });
        WpfListView.Items.Add(new DemoPerson { Name = "Bob", Role = "Pit Boss" });
        HybridHost.Content = BuildHybridSubtree();
        UiHookServer.StartIfEnabled(() => this);
    }

    private void WpfButton_Click(object sender, RoutedEventArgs e) => StatusText.Text = "WPF button clicked.";

    private WindowsFormsHost BuildHybridSubtree()
    {
        var innerTextBox = new TextBox { Text = "nested wpf text" };
        AutomationProperties.SetAutomationId(innerTextBox, "NestedTextBox");

        var innerElementHost = new ElementHost
        {
            Dock = WinForms.DockStyle.Top,
            Height = 30,
            Child = innerTextBox
        };

        var winFormsButton = new WinForms.Button
        {
            Name = "WinFormsButton",
            Text = "WinForms Button",
            Dock = WinForms.DockStyle.Top,
            Height = 30
        };
        winFormsButton.Click += (_, _) => StatusText.Text = "WinForms button clicked.";

        var winFormsListView = new WinForms.ListView
        {
            Name = "WinFormsListView",
            View = WinForms.View.Details,
            Dock = WinForms.DockStyle.Fill
        };
        winFormsListView.Columns.Add("Name");
        winFormsListView.Columns.Add("Role");
        winFormsListView.Items.Add(new WinForms.ListViewItem(new[] { "Carol", "Dealer" }));
        winFormsListView.Items.Add(new WinForms.ListViewItem(new[] { "Dave", "Pit Boss" }));

        var winFormsPanel = new WinForms.Panel { Name = "WinFormsPanel", Dock = WinForms.DockStyle.Fill };
        // Fill-docked control goes in first so the Top-docked ones below still carve their
        // space out of it; docked-Top controls then stack in reverse add order, so the button
        // is added last to end up on top.
        winFormsPanel.Controls.Add(winFormsListView);
        winFormsPanel.Controls.Add(innerElementHost);
        winFormsPanel.Controls.Add(winFormsButton);

        return new WindowsFormsHost { Child = winFormsPanel };
    }
}

/// <summary>Demo row type for <c>WpfListView</c>'s <c>DisplayMemberBinding</c> columns.</summary>
public sealed class DemoPerson
{
    public string Name { get; init; } = "";
    public string Role { get; init; } = "";
}
