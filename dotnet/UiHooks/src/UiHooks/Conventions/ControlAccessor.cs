using System;

namespace UiHooks.Conventions;

/// <summary>
/// Resolved strategy for reading/writing/invoking one control instance. Built once per
/// runtime <see cref="Type"/> and cached by <see cref="UiHooks.AccessorResolver"/> — never
/// constructed per-instance.
/// </summary>
internal sealed class ControlAccessor
{
    public static readonly ControlAccessor Ignored = new() { Ignore = true };

    public bool Ignore { get; init; }
    public Func<object, string?>? GetValue { get; init; }
    public Action<object, string?>? SetValue { get; init; }
    public Action<object>? Click { get; init; }
    public Func<object, bool?>? GetSelected { get; init; }
}
