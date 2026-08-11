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

        var winFormsPanel = new WinForms.Panel { Name = "WinFormsPanel", Dock = WinForms.DockStyle.Fill };
        // Docked-Top controls stack in reverse add order, so add the button last to end up on top.
        winFormsPanel.Controls.Add(innerElementHost);
        winFormsPanel.Controls.Add(winFormsButton);

        return new WindowsFormsHost { Child = winFormsPanel };
    }
}
