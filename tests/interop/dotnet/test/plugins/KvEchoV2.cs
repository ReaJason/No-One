using System;
using System.Collections.Generic;
using System.Text;

public sealed class NoOnePlugin
{
    private int _invocations;

    public override bool Equals(object obj)
    {
        object[] ctx = obj as object[];
        if (ctx == null || ctx.Length < 1) return false;
        string action = ctx[0] as string;
        if (action == "close") { _invocations = 0; return true; }
        if (action != "exec" || ctx.Length < 3) return false;
        Dictionary<string, byte[]> args = ctx[1] as Dictionary<string, byte[]>;
        Dictionary<string, byte[]> output = ctx[2] as Dictionary<string, byte[]>;
        if (args == null || output == null) return false;
        _invocations++;
        output["ver"] = Encoding.ASCII.GetBytes("2.0");
        output["invocations"] = Encoding.ASCII.GetBytes(_invocations.ToString());
        byte[] msg;
        if (args.TryGetValue("msg", out msg) && msg != null) output["echo_msg"] = msg;
        return true;
    }

    public override int GetHashCode() { return 2; }
}
