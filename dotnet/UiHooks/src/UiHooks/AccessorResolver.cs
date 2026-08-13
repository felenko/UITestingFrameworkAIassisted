using System;
using System.Collections;
using System.Collections.Concurrent;
using System.Collections.Generic;
using System.Globalization;
using System.Reflection;
using System.Windows;
using System.Windows.Forms;
using UiHooks.Conventions;

namespace UiHooks;

/// <summary>
/// Resolves the effective <see cref="ControlAccessor"/> for a runtime type: a
/// <see cref="UiHookControlAttribute"/> on the class (or a base class, since it's
/// inheritable) takes priority slot-by-slot over the built-in convention tables, which
/// in turn take priority over a generic reflection-based fallback. Results are cached
/// per (Type, Framework) — never rebuilt per instance.
/// </summary>
internal static class AccessorResolver
{
    private static readonly ConcurrentDictionary<(Type Type, UiFramework Framework), ControlAccessor> Cache = new();

    public static ControlAccessor Resolve(Type type, UiFramework framework) =>
        Cache.GetOrAdd((type, framework), key => Build(key.Type, key.Framework));

    private static ControlAccessor Build(Type type, UiFramework framework)
    {
        var conventionAccessor = framework == UiFramework.Wpf
            ? WpfConventions.Resolve(type)
            : WinFormsConventions.Resolve(type);
        var baseAccessor = conventionAccessor ?? GenericFallback(framework);

        var hookAttribute = type.GetCustomAttribute<UiHookControlAttribute>(inherit: true);
        if (hookAttribute is null)
        {
            return baseAccessor;
        }

        if (hookAttribute.Ignore)
        {
            return ControlAccessor.Ignored;
        }

        return new ControlAccessor
        {
            GetValue = hookAttribute.ValueProperty is { } getProp
                ? BuildPropertyGetter(type, getProp)
                : baseAccessor.GetValue,
            SetValue = hookAttribute.ValueProperty is { } setProp
                ? BuildPropertySetter(type, setProp)
                : baseAccessor.SetValue,
            Click = hookAttribute.ClickMethod is { } clickMethod
                ? BuildMethodInvoker(type, clickMethod)
                : baseAccessor.Click,
            GetSelected = hookAttribute.SelectedProperty is { } selectedProp
                ? BuildBoolPropertyGetter(type, selectedProp)
                : baseAccessor.GetSelected,
            GetOptions = hookAttribute.OptionsProperty is { } optionsProp
                ? BuildOptionsGetter(type, optionsProp)
                : baseAccessor.GetOptions
        };
    }

    private static ControlAccessor GenericFallback(UiFramework framework) => framework == UiFramework.Wpf
        ? new ControlAccessor
        {
            GetValue = o => GetFirstProperty(o, "Text", "Content")?.ToString(),
            GetSelected = o => GetFirstProperty(o, "IsChecked", "IsSelected") as bool?,
            Click = o => { if (o is UIElement element) WpfInvoke.Click(element); }
        }
        : new ControlAccessor
        {
            GetValue = o => GetFirstProperty(o, "Text")?.ToString(),
            GetSelected = o => GetFirstProperty(o, "Checked", "Selected") as bool?,
            Click = o => { if (o is Control control) WinFormsInvoke.Click(control); }
        };

    private static object? GetFirstProperty(object instance, params string[] names)
    {
        foreach (var name in names)
        {
            var property = instance.GetType().GetProperty(name, BindingFlags.Public | BindingFlags.Instance);
            if (property is not null && property.CanRead)
            {
                return property.GetValue(instance);
            }
        }

        return null;
    }

    private static Func<object, string?> BuildPropertyGetter(Type type, string propertyName)
    {
        var property = RequireProperty(type, propertyName);
        return instance => property.GetValue(instance)?.ToString();
    }

    private static Action<object, string?> BuildPropertySetter(Type type, string propertyName)
    {
        var property = RequireProperty(type, propertyName);
        return (instance, raw) => property.SetValue(instance, ConvertTo(raw, property.PropertyType));
    }

    private static Func<object, bool?> BuildBoolPropertyGetter(Type type, string propertyName)
    {
        var property = RequireProperty(type, propertyName);
        return instance => property.GetValue(instance) as bool?;
    }

    private static Func<object, IReadOnlyList<string>> BuildOptionsGetter(Type type, string propertyName)
    {
        var property = RequireProperty(type, propertyName);
        return instance =>
        {
            var raw = property.GetValue(instance);
            if (raw is null)
            {
                return Array.Empty<string>();
            }

            if (raw is string text)
            {
                return new[] { text };
            }

            if (raw is IEnumerable enumerable)
            {
                var values = new List<string>();
                foreach (var item in enumerable)
                {
                    if (item is not null)
                    {
                        values.Add(item.ToString() ?? string.Empty);
                    }
                }

                return values;
            }

            return new[] { raw.ToString() ?? string.Empty };
        };
    }

    private static Action<object> BuildMethodInvoker(Type type, string methodName)
    {
        var method = type.GetMethod(
            methodName,
            BindingFlags.Public | BindingFlags.NonPublic | BindingFlags.Instance,
            null,
            Type.EmptyTypes,
            null);
        if (method is null)
        {
            throw new InvalidOperationException(
                $"UiHookControlAttribute on '{type.FullName}' references parameterless method '{methodName}', which was not found.");
        }

        return instance => method.Invoke(instance, null);
    }

    private static PropertyInfo RequireProperty(Type type, string propertyName)
    {
        var property = type.GetProperty(propertyName, BindingFlags.Public | BindingFlags.NonPublic | BindingFlags.Instance);
        if (property is null)
        {
            throw new InvalidOperationException(
                $"UiHookControlAttribute on '{type.FullName}' references property '{propertyName}', which was not found.");
        }

        return property;
    }

    private static object? ConvertTo(string? raw, Type targetType)
    {
        var underlyingType = Nullable.GetUnderlyingType(targetType) ?? targetType;

        if (raw is null)
        {
            return targetType.IsValueType && Nullable.GetUnderlyingType(targetType) is null
                ? Activator.CreateInstance(targetType)
                : null;
        }

        if (underlyingType == typeof(string))
        {
            return raw;
        }

        if (underlyingType.IsEnum)
        {
            return Enum.Parse(underlyingType, raw, ignoreCase: true);
        }

        if (underlyingType == typeof(bool))
        {
            return bool.Parse(raw);
        }

        if (underlyingType == typeof(DateTime))
        {
            return DateTime.Parse(raw, CultureInfo.InvariantCulture, DateTimeStyles.RoundtripKind);
        }

        return Convert.ChangeType(raw, underlyingType, CultureInfo.InvariantCulture);
    }
}
