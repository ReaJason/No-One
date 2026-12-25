<%@ WebHandler Language="C#" Class="NoOneAspNetHandler" %>
using System;
using System.Collections.Generic;
using System.IO;
using System.Reflection;
using System.Threading;
using System.Web;

public sealed class NoOneAspNetHandler : IHttpHandler
{
    private const int MinFrameBytes = 64;
    private const int MaxWireFrame = 1048640;
    private static readonly object ConnectorLock = new object();
    private static readonly object ContainerLock = new object();
    private static readonly List<ContainerRegistration> ContainerRegistrations = new List<ContainerRegistration>();
    [ThreadStatic] private static HttpContext _containerContext;
    private static object _streamBridge;
    private static volatile string SiteBaseID = "";
    private static volatile object Connector;

    public NoOneAspNetHandler()
    {
        EnsureConnector(HttpContext.Current);
    }

    internal sealed class ContainerRegistration
    {
        internal readonly object Component;
        internal readonly bool ActiveEndpoint;
        internal bool Managed;
        internal readonly string SiteBaseID;

        internal ContainerRegistration(object component, bool activeEndpoint, bool managed, string siteBaseID)
        {
            Component = component;
            ActiveEndpoint = activeEndpoint;
            Managed = managed;
            SiteBaseID = siteBaseID ?? "";
        }
    }

    private static string ResolveSiteBaseID()
    {
        string current = SiteBaseID;
        if (!string.IsNullOrEmpty(current)) return current;
        return Environment.GetEnvironmentVariable("NOONE_SITE_BASE_ID_HEX") ?? "";
    }

    private static object EnsureConnector(HttpContext context)
    {
        object existing = Connector;
        if (existing != null) return existing;
        lock (ConnectorLock)
        {
            if (Connector == null)
            {
                Connector = LoadConnector(context);
            }
            return Connector;
        }
    }

    private static object LoadConnector(HttpContext context)
    {
        string hex = Environment.GetEnvironmentVariable("NOONE_PSK_HEX");
        string baseHex = Environment.GetEnvironmentVariable("NOONE_SITE_BASE_ID_HEX");
        if (hex == null || hex.Length != 64) return null;
        HttpContext effective = context ?? HttpContext.Current;
        if (effective == null || effective.Server == null) return null;
        string dllPath = effective.Server.MapPath("~/bin/NoOneConnector.dll");
        if (string.IsNullOrEmpty(dllPath)) return null;
        byte[] key = HexDecode(hex);
        Assembly asm = Assembly.Load(File.ReadAllBytes(dllPath));
        var hook = new HostHook();
        object connector = Activator.CreateInstance(
            asm.GetType("NoOneConnector", true),
            new object[] { key, string.IsNullOrEmpty(baseHex) ? null : HexDecode(baseHex), 4, hook });
        hook.Bind(connector, baseHex);
        SiteBaseID = baseHex ?? "";
        return connector;
    }

    private static byte[] HexDecode(string text)
    {
        byte[] result = new byte[text.Length / 2];
        for (int i = 0; i < result.Length; i++) result[i] = Convert.ToByte(text.Substring(i * 2, 2), 16);
        return result;
    }

    public bool IsReusable { get { return true; } }

    public void ProcessRequest(HttpContext context)
    {
        HttpContext previous = _containerContext;
        _containerContext = context;
        try
        {
            ProcessRequestCore(context);
        }
        finally
        {
            _containerContext = previous;
        }
    }

    private void ProcessRequestCore(HttpContext context)
    {
        object connector = EnsureConnector(context);
        if (connector == null || context.Request.HttpMethod != "POST") return;
        object bridge = _streamBridge;
        object adapter = null;
        if (bridge != null)
        {
            Type adapterType = bridge.GetType().GetNestedType("HostAdapter");
            adapter = Activator.CreateInstance(adapterType, new object[] { context });
        }
        byte[] inbound = ReadAll(context.Request.InputStream);
        if (inbound == null || inbound.Length < 24) { context.Response.StatusCode = 400; return; }
        byte[][] holder = new byte[1][];
        if ((inbound[3] & 0x40) != 0 && bridge != null)
        {
            object[] format = { "raw_body", "raw", "", "", new string[0], 200 };
            if (bridge.Equals(new object[] { "handle_duplex", inbound, adapter, format, holder }))
            {
                if (holder[0] != null) WriteResponse(context, holder[0]);
                return;
            }
        }
        if (inbound.Length < MinFrameBytes) { context.Response.StatusCode = 400; return; }
        if (connector.Equals(new object[] { "frame", inbound, holder, Now() }) && holder[0] != null)
        {
            WriteResponse(context, holder[0]);
        }
    }

    private static void WriteResponse(HttpContext context, byte[] wire)
    {
        context.Response.ContentType = "application/octet-stream";
        context.Response.OutputStream.Write(wire, 0, wire.Length);
    }

    private static byte[] ReadAll(Stream stream)
    {
        using (MemoryStream memory = new MemoryStream())
        {
            byte[] buffer = new byte[8192];
            while (memory.Length <= MaxWireFrame)
            {
                int remaining = (int)(MaxWireFrame + 1L - memory.Length);
                int count = stream.Read(buffer, 0, Math.Min(buffer.Length, remaining));
                if (count == 0) return memory.ToArray();
                memory.Write(buffer, 0, count);
            }
            return null;
        }
    }

    private static int Now() { return (int)(DateTime.UtcNow - new DateTime(1970, 1, 1, 0, 0, 0, DateTimeKind.Utc)).TotalSeconds; }

    public static void RegisterContainerComponent(object component)
    {
        RegisterContainerComponent(component, false);
    }

    public static void RegisterManagedContainerComponent(object component)
    {
        RegisterContainerComponent(component, true);
    }

    private static void RegisterContainerComponent(object component, bool managed)
    {
        if (component == null) return;
        string siteBaseID = ResolveSiteBaseID().ToLowerInvariant();
        lock (ContainerLock)
        {
            for (int i = 0; i < ContainerRegistrations.Count; i++)
            {
                if (!object.ReferenceEquals(ContainerRegistrations[i].Component, component)) continue;
                if (managed) ContainerRegistrations[i].Managed = true;
                return;
            }
            ContainerRegistrations.Add(new ContainerRegistration(component, false, managed, siteBaseID));
        }
    }

    public static object[] ContainerRegistrationSnapshot()
    {
        return ContainerRegistrationSnapshot(null);
    }

    private static object[] ContainerRegistrationSnapshot(HostHook requester)
    {
        object activeConnector = Connector;
        string activeSiteBaseID = requester == null ? "" : requester.SiteBaseID;
        bool requesterActive = requester != null
            && object.ReferenceEquals(requester.BoundConnector, activeConnector);
        lock (ContainerLock)
        {
            object[] items = new object[ContainerRegistrations.Count];
            for (int i = 0; i < items.Length; i++)
            {
                ContainerRegistration current = ContainerRegistrations[i];
                bool active = requesterActive
                    && current.Managed
                    && string.Equals(current.SiteBaseID, activeSiteBaseID, StringComparison.OrdinalIgnoreCase);
                items[i] = new ContainerRegistration(current.Component, active, current.Managed, current.SiteBaseID);
            }
            return items;
        }
    }

    public static bool ContainerSetEnabled(object component, bool enabled)
    {
        if (component == null) return false;
        PropertyInfo property = component.GetType().GetProperty("Enabled", BindingFlags.Instance | BindingFlags.Public | BindingFlags.NonPublic);
        if (property == null || !property.CanWrite || property.PropertyType != typeof(bool)) return false;
        property.SetValue(component, enabled, null);
        return true;
    }

    public static bool ContainerRemoveRegistration(object component)
    {
        if (component == null) return false;
        lock (ContainerLock)
        {
            for (int i = 0; i < ContainerRegistrations.Count; i++)
            {
                if (!object.ReferenceEquals(ContainerRegistrations[i].Component, component)) continue;
                ContainerRegistrations.RemoveAt(i);
                return true;
            }
            return false;
        }
    }

    private sealed class HostHook
    {
        private object boundConnector;
        private string siteBaseID = "";

        internal object BoundConnector { get { return boundConnector; } }
        internal string SiteBaseID { get { return siteBaseID; } }

        internal void Bind(object connector, string value)
        {
            boundConnector = connector;
            siteBaseID = value ?? "";
        }

        public override bool Equals(object value)
        {
            object[] args = value as object[];
            if (args == null || args.Length == 0) return false;
            if (args[0] as string == "install_ashx_bridge" && args.Length == 2)
            {
                if (_streamBridge != null || !(args[1] is Type)) return false;
                object bridge = Activator.CreateInstance((Type)args[1]);
                object connector = EnsureConnector(HttpContext.Current);
                if (connector == null || !bridge.Equals(new object[] { "init", connector })) return false;
                _streamBridge = bridge;
                return true;
            }
            if (args[0] as string == "uninstall_bridge")
            {
                object bridge = _streamBridge;
                _streamBridge = null;
                if (bridge != null) bridge.Equals(new object[] { "shutdown" });
                return true;
            }
            if (args[0] as string == "container_context" && args.Length == 2 && args[1] is object[])
            {
                object[] output = (object[])args[1];
                if (output.Length < 2) return false;
                output[0] = _containerContext;
                output[1] = null;
                return _containerContext != null;
            }
            if (args[0] as string == "container_registrations" && args.Length == 2 && args[1] is object[])
            {
                object[] output = (object[])args[1];
                if (output.Length < 1) return false;
                output[0] = ContainerRegistrationSnapshot(this);
                return true;
            }
            if (args[0] as string == "container_host_kind" && args.Length == 2 && args[1] is object[])
            {
                object[] output = (object[])args[1];
                if (output.Length < 2) return false;
                output[0] = "iis_aspnet";
                output[1] = siteBaseID.Length == 0 ? SiteBaseID : siteBaseID;
                return true;
            }
            if (args[0] as string == "container_enable" && args.Length == 3) return ContainerSetEnabled(args[1], args[2] is bool && (bool)args[2]);
            if (args[0] as string == "container_remove_registration" && args.Length == 2) return ContainerRemoveRegistration(args[1]);
            return false;
        }
        public override int GetHashCode() { return 0; }
    }
}
