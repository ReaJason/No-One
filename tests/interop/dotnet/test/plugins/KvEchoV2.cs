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
        Dictionary<string, object> args = ctx[1] as Dictionary<string, object>;
        Dictionary<string, object> output = ctx[2] as Dictionary<string, object>;
        if (args == null || output == null) return false;
        _invocations++;
        if (args.ContainsKey("throw")) throw new InvalidOperationException("regression dispatch exception");
        output["ver"] = "2.0";
        output["invocations"] = _invocations;
        object msg;
        if (args.TryGetValue("msg", out msg)) output["echo_msg"] = msg;
        object nested;
        if (args.TryGetValue("nested", out nested)) output["nested"] = nested;
        object binary;
        if (args.TryGetValue("binary", out binary)) output["data"] = binary;
        return true;
    }

    public override int GetHashCode() { return 2; }
}
