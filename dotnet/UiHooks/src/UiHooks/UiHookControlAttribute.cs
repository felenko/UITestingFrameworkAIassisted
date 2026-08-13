using System;

namespace UiHooks;

/// <summary>
/// Marks a custom WPF or WinForms control class whose value/click/selection semantics
/// don't match the built-in convention tables (<see cref="Conventions.WpfConventions"/>,
/// <see cref="Conventions.WinFormsConventions"/>), so <see cref="UiTreeWalker"/> knows how
/// to read/write and invoke it. Standard controls (Button, TextBox, CheckBox, ComboBox, ...)
/// never need this attribute.
/// </summary>
[AttributeUsage(AttributeTargets.Class, Inherited = true)]
public sealed class UiHookControlAttribute : Attribute
{
    /// <summary>Name of the property used for Get/Set. Null means "use convention/reflection fallback".</summary>
    public string? ValueProperty { get; init; }

    /// <summary>Name of the parameterless method invoked for "click". Null means "no click support".</summary>
    public string? ClickMethod { get; init; }

    /// <summary>Name of the property used for IsSelected/Checked-equivalent state. Null means "not selectable".</summary>
    public string? SelectedProperty { get; init; }

    /// <summary>
    /// Name of a property that enumerates dropdown/list options (an <c>IEnumerable</c>).
    /// Each item is converted with <c>ToString()</c>. Null means "use convention fallback".
    /// </summary>
    public string? OptionsProperty { get; init; }

    /// <summary>When true, the walker emits no snapshot for this control and does not descend into its children.</summary>
    public bool Ignore { get; init; }
}
