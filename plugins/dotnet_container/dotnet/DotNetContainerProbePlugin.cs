using System;
using System.Collections;
using System.Collections.Generic;

public sealed class DotNetContainerProbePlugin
{
    public override bool Equals(object value)
    {
        IDictionary args;
        IDictionary output;
        object hostHook;
        if (!DotNetContainerRuntime.ExtractExec(value, out args, out output, out hostHook)) return false;
        Dispatch(args, output, hostHook);
        return true;
    }

    public override int GetHashCode()
    {
        return 0x444E4350;
    }

    private static void Dispatch(IDictionary args, IDictionary output, object hostHook)
    {
        string operation = DotNetContainerSupport.Arg(args, "a", "action").Trim().ToLowerInvariant();
        if (operation.Length == 0) operation = "probe";
        if (operation != "probe" && operation != "list" && operation != "remove")
        {
            DotNetContainerRuntime.ErrorUnsupported(output, operation);
            return;
        }
        string containerType = DotNetContainerRuntime.ResolveContainer(hostHook);
        List<string> layers = Layers(containerType);
        if (operation == "probe" || DotNetContainerSupport.BoolArg(args, "probe_only"))
        {
            DotNetContainerSupport.ProbeResponse(output, containerType, layers);
            return;
        }
        if (operation == "remove")
        {
            DotNetContainerSupport.ErrorResponse(
                output,
                "unsupported_operation",
                "dotnet.container probe layer does not remove components",
                DotNetContainerSupport.RollbackGuide(""));
            return;
        }
        DotNetContainerRuntime.CompleteSnapshot(
            output,
            containerType,
            hostHook,
            new List<object>(),
            false);
    }

    private static List<string> Layers(string containerType)
    {
        List<string> layers = new List<string>();
        if (string.Equals(containerType, "iis_aspnet", StringComparison.OrdinalIgnoreCase))
            layers.Add("aspnet_framework");
        if (string.Equals(containerType, "aspnet_core", StringComparison.OrdinalIgnoreCase))
            layers.Add("aspnet_core");
        if (MvcLoaded())
            layers.Add("mvc");
        return layers;
    }

    private static bool MvcLoaded()
    {
        return DotNetContainerSupport.ResolveType("System.Web.Mvc.Controller") != null
            || DotNetContainerSupport.ResolveType("Microsoft.AspNetCore.Mvc.ControllerBase") != null;
    }
}
