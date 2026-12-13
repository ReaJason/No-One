<%@ WebHandler Language="C#" Class="NoOneAspNetHandler" %>
using System;
using System.IO;
using System.Reflection;
using System.Web;

/// <summary>
/// Minimal ASP.NET (.ashx) IHttpHandler adapter that loads NoOneConnector.dll
/// and routes application/octet-stream POST frames to HandleInboundFrame.
/// </summary>
public sealed class NoOneAspNetHandler : IHttpHandler
{
    private static readonly object Connector = LoadConnector();

    private static object LoadConnector()
    {
        string hex = Environment.GetEnvironmentVariable("NOONE_PSK_HEX");
        if (hex == null || !System.Text.RegularExpressions.Regex.IsMatch(hex, @"\A[0-9a-fA-F]{64}\z")) return null;
        byte[] key = new byte[32];
        for (int i = 0; i < key.Length; i++) key[i] = Convert.ToByte(hex.Substring(i * 2, 2), 16);
        string dllPath = HttpContext.Current.Server.MapPath("~/bin/NoOneConnector.dll");
        Assembly asm = Assembly.Load(File.ReadAllBytes(dllPath));
        return Activator.CreateInstance(asm.GetType("NoOneConnector", true), new object[] { key, asm.CreateInstance("NoOnePlugin") });
    }

    public bool IsReusable { get { return true; } }

    public void ProcessRequest(HttpContext context)
    {
        if (Connector == null || context.Request.HttpMethod != "POST") return;
        byte[] inbound;
        using (MemoryStream ms = new MemoryStream())
        {
            byte[] buf = new byte[4096];
            int n;
            while ((n = context.Request.InputStream.Read(buf, 0, buf.Length)) > 0)
            {
                ms.Write(buf, 0, n);
            }
            inbound = ms.ToArray();
        }
        int nowSec = (int)(DateTime.UtcNow - new DateTime(1970, 1, 1, 0, 0, 0, DateTimeKind.Utc)).TotalSeconds;
        byte[][] holder = new byte[1][];
        if (Connector.Equals(new object[] { inbound, holder, nowSec }) && holder[0] != null)
        {
            context.Response.ContentType = "application/octet-stream";
            context.Response.OutputStream.Write(holder[0], 0, holder[0].Length);
        }
    }
}
