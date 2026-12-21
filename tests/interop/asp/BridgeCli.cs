using System;
using System.IO;
using System.Reflection;
using System.Runtime.Loader;

public static class AspBridgeCli
{
    public static int Main(string[] args)
    {
        if (args.Length < 3)
        {
            Console.Error.WriteLine("usage: BridgeCli <assembly-path> <action> <args-file-or-dash>");
            return 2;
        }
        Assembly assembly = AssemblyLoadContext.Default.LoadFromAssemblyPath(Path.GetFullPath(args[0]));
        Type bridge = assembly.GetType("ReconBridge", true);
        MethodInfo run = bridge.GetMethod("Run", BindingFlags.Public | BindingFlags.Static);
        if (run == null)
        {
            Console.Error.WriteLine("ReconBridge.Run not found");
            return 3;
        }
        string argsJson = args[2] == "-" ? Console.In.ReadToEnd() : File.ReadAllText(args[2]);
        string result = (string)run.Invoke(null, new object[] { args[1], argsJson });
        Console.Out.Write(result ?? "");
        return 0;
    }
}
