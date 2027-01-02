using System;
using System.Collections.Generic;
using System.Globalization;
using System.Threading;

internal static class ChainProtocol
{
    internal static bool Info(object argument, string chainId, int minBuild, int maxBuild, string riskClass, int priority, string technique)
    {
        object[] context = argument as object[];
        if (context == null || context.Length < 2 || !(context[0] is string) || (string)context[0] != "info") return false;
        Dictionary<string, object> output = context[1] as Dictionary<string, object>;
        if (output == null) return false;
        output["ok"] = true;
        output["chain_id"] = chainId;
        output["platform"] = "windows";
        output["min_build"] = minBuild;
        output["max_build"] = maxBuild;
        output["risk_class"] = riskClass;
        output["priority"] = priority;
        output["technique"] = technique;
        return true;
    }

    internal static bool Finish(object argument, Func<int, Dictionary<string, object>, RunResult> runner)
    {
        object[] context = argument as object[];
        if (context == null || context.Length < 2 || !(context[0] is string) || (string)context[0] != "run") return false;
        Dictionary<string, object> output = context[1] as Dictionary<string, object>;
        if (output == null) return false;
        int timeoutMs = 6500;
        if (context.Length >= 3)
        {
            try { timeoutMs = Convert.ToInt32(context[2], CultureInfo.InvariantCulture); } catch { }
        }
        if (timeoutMs < 500) timeoutMs = 500;
        if (timeoutMs > 7500) timeoutMs = 7500;
        RunResult result = runner(timeoutMs, output);
        output["ok"] = result.Token != IntPtr.Zero;
        output["error_code"] = result.ErrorCode ?? "";
        output["error_message"] = result.ErrorMessage ?? "";
        output["token_handle"] = result.Token.ToInt64();
        output["identity"] = result.Identity ?? "";
        output["technique"] = result.Technique ?? "";
        return true;
    }

    internal static bool TryJoin(Thread thread, int timeoutMs)
    {
        if (thread == null) return true;
        try { return thread.Join(timeoutMs); } catch { return true; }
    }

    internal static bool WaitForClient(ChainPipe pipe, Thread trigger, int timeoutMs, Func<bool> triggerFailed)
    {
        DateTime deadline = DateTime.UtcNow.AddMilliseconds(Math.Max(0, timeoutMs));
        while (DateTime.UtcNow < deadline)
        {
            double remaining = (deadline - DateTime.UtcNow).TotalMilliseconds;
            int slice = remaining < 150 ? (int)remaining : 150;
            if (slice < 1) slice = 1;
            if (pipe.WaitForClient(slice)) return true;
            if (trigger != null && !trigger.IsAlive && triggerFailed != null && triggerFailed()) return false;
        }
        return pipe.WaitForClient(0);
    }

    internal sealed class RunResult
    {
        internal IntPtr Token;
        internal string Identity;
        internal string Technique;
        internal string ErrorCode;
        internal string ErrorMessage;
    }
}
