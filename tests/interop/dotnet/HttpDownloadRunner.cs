using System;
using System.Collections.Generic;
using System.IO;
using System.Reflection;
using System.Text;

public static class HttpDownloadRunner
{
    private static string B64(string value)
    {
        return Convert.ToBase64String(Encoding.UTF8.GetBytes(value ?? ""));
    }

    private static string ValueText(object value)
    {
        if (value == null) return "";
        byte[] bytes = value as byte[];
        if (bytes != null) return Encoding.UTF8.GetString(bytes);
        return Convert.ToString(value, System.Globalization.CultureInfo.InvariantCulture);
    }

    public static int Main(string[] args)
    {
        Assembly assembly = Assembly.Load(File.ReadAllBytes(args[0]));
        Type type = assembly.GetType("NoOnePlugin");
        if (type == null)
        {
            Console.Error.WriteLine("plugin type missing");
            return 2;
        }
        object plugin = Activator.CreateInstance(type);
        MethodInfo equals = type.GetMethod("Equals", new Type[] { typeof(object) });
        StreamReader input = new StreamReader(Console.OpenStandardInput(), Encoding.UTF8);
        StreamWriter output = new StreamWriter(Console.OpenStandardOutput(), new UTF8Encoding(false));
        output.AutoFlush = true;
        string line;
        while ((line = input.ReadLine()) != null)
        {
            if (line == "CLOSE")
            {
                try
                {
                    equals.Invoke(plugin, new object[] { new object[] { "close" } });
                    output.WriteLine("RESULT\tok=" + B64("1"));
                }
                catch (Exception ex)
                {
                    output.WriteLine("RUNNER_ERROR\tmessage=" + B64(ex.ToString()));
                }
                continue;
            }
            if (!line.StartsWith("RUN\t", StringComparison.Ordinal)) continue;
            try
            {
                string[] parts = line.Split('\t');
                Dictionary<string, object> callArgs = new Dictionary<string, object>();
                for (int i = 1; i < parts.Length; i++)
                {
                    int colon = parts[i].IndexOf(':');
                    if (colon < 0) continue;
                    string key = Encoding.UTF8.GetString(Convert.FromBase64String(parts[i].Substring(0, colon)));
                    string val = Encoding.UTF8.GetString(Convert.FromBase64String(parts[i].Substring(colon + 1)));
                    callArgs[key] = val;
                }
                Dictionary<string, object> result = new Dictionary<string, object>();
                equals.Invoke(plugin, new object[] { new object[] { "exec", callArgs, result } });
                List<string> row = new List<string>();
                row.Add("RESULT");
                foreach (KeyValuePair<string, object> entry in result)
                {
                    row.Add(B64(entry.Key) + ":" + B64(ValueText(entry.Value)));
                }
                output.WriteLine(string.Join("\t", row.ToArray()));
            }
            catch (Exception ex)
            {
                output.WriteLine("RUNNER_ERROR\tmessage=" + B64(ex.ToString()));
            }
        }
        return 0;
    }
}
