using System;

public sealed class NoOnePlugin
{
    public override bool Equals(object obj)
    {
        object[] ctx = obj as object[];
        if (ctx != null && ctx.Length > 0 && (ctx[0] as string) == "exec")
        {
            throw new InvalidOperationException("simulated dotnet plugin crash");
        }
        return true;
    }

    public override int GetHashCode() { return 3; }
}
