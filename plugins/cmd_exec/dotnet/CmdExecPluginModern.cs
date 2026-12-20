#if !OS_UNIX && !OS_WINDOWS
#define OS_UNIX
#endif

using System;
using System.Collections;
using System.Collections.Generic;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.Text;
using System.Threading;
using System.Threading.Tasks;

public sealed class NoOnePlugin
{
    private sealed class DrainState
    {
        private readonly MemoryStream _buffer = new MemoryStream();
        private readonly object _gate = new object();
        private readonly int _maxBytes;
        private bool _truncated;

        public DrainState(int maxBytes)
        {
            _maxBytes = maxBytes;
        }

        public bool Truncated
        {
            get
            {
                lock (_gate)
                {
                    return _truncated;
                }
            }
        }

        public void Append(byte[] buf, int count)
        {
            lock (_gate)
            {
                int remaining = _maxBytes - (int)_buffer.Length;
                if (remaining > 0)
                {
                    int toWrite = count <= remaining ? count : remaining;
                    _buffer.Write(buf, 0, toWrite);
                    if (count > remaining) _truncated = true;
                }
                else
                {
                    _truncated = true;
                }
            }
        }

        public byte[] Snapshot()
        {
            lock (_gate)
            {
                return _buffer.ToArray();
            }
        }
    }

    public override bool Equals(object obj)
    {
        if (object.ReferenceEquals(this, obj)) return true;
        if (obj is not object[] ctx || ctx.Length < 1) return false;
        string action = ctx[0] as string;
        if (action == "close") return true;
        if (action != "exec" && action != "stream") return false;
        if (ctx.Length < 3) return false;
        if (action == "stream" && ctx.Length >= 4)
        {
            if (ctx[2] is not Dictionary<string, object> streamArgs || ctx[3] == null) return false;
            Dictionary<string, byte[]> streamOutput = new Dictionary<string, byte[]>();
            RunExec(streamArgs, streamOutput);
            if (streamOutput.TryGetValue("stdout", out byte[] stdout) && !ctx[3].Equals(new object[] { "stdout", stdout })) return false;
            if (streamOutput.TryGetValue("stderr", out byte[] stderr) && !ctx[3].Equals(new object[] { "stderr", stderr })) return false;
            long status = streamOutput.TryGetValue("exit_code", out byte[] exitCode) ? ToLong(exitCode) : -1;
            return ctx[3].Equals(new object[] { "fin", status });
        }
        if (ctx[1] is Dictionary<string, object> nestedArgs && ctx[2] is Dictionary<string, object> nestedOutput)
        {
            Dictionary<string, byte[]> convertedOutput = new Dictionary<string, byte[]>();
            RunExec(nestedArgs, convertedOutput);
            foreach (KeyValuePair<string, byte[]> pair in convertedOutput)
            {
                if (pair.Key == "exit_code" || pair.Key == "duration_ms") nestedOutput[pair.Key] = ToLong(pair.Value);
                else if (pair.Key == "truncated") nestedOutput[pair.Key] = Encoding.UTF8.GetString(pair.Value) == "1";
                else if (pair.Key == "stdout" || pair.Key == "stderr") nestedOutput[pair.Key] = pair.Value;
                else nestedOutput[pair.Key] = Encoding.UTF8.GetString(pair.Value);
            }
            return true;
        }
        if (ctx[1] is Dictionary<string, byte[]> args && ctx[2] is Dictionary<string, byte[]> output)
        {
            RunExec(args, output);
            return true;
        }
        return false;
    }

    public override int GetHashCode() => 0x434D4445;

    private static void RunExec(IDictionary args, Dictionary<string, byte[]> output)
    {
        long t0 = Environment.TickCount64;
        string cmd = ArgStr(args, "cmd", "").Trim();
        if (cmd.Length == 0)
        {
            SetErr(output, "invalid_command", "command is required");
            return;
        }
        string cwdArg = ArgStr(args, "cwd", "").Trim();
        string shell = ArgStr(args, "shell", "auto").Trim().ToLowerInvariant();
        int timeoutMs = Math.Clamp(ArgInt(args, "timeout_ms", 10000), 500, 25000);

        string cwd = cwdArg.Length > 0 ? cwdArg : Environment.CurrentDirectory;
        try { cwd = Path.GetFullPath(cwd); } catch { }
        if (!Directory.Exists(cwd))
        {
            SetErr(output, "invalid_cwd", "working directory does not exist: " + cwdArg);
            return;
        }

        if (IsStandaloneCd(cmd))
        {
            string target = ExtractCdTarget(cmd);
            string nextDir;
            if (target.Length == 0 || target == "~")
            {
#if OS_UNIX
                nextDir = Environment.GetEnvironmentVariable("HOME") ?? cwd;
#elif OS_WINDOWS
                nextDir = Environment.GetEnvironmentVariable("USERPROFILE") ?? cwd;
#endif
            }
            else
            {
                nextDir = Path.IsPathRooted(target) ? target : Path.Combine(cwd, target);
            }
            try { nextDir = Path.GetFullPath(nextDir); } catch { }
            bool okDir = Directory.Exists(nextDir);
            PutStr(output, "ok", "1");
            PutStr(output, "exit_code", okDir ? "0" : "1");
            output["stdout"] = Array.Empty<byte>();
            PutStr(output, "stderr", okDir ? "" : ("cd: no such directory: " + target + "\n"));
            PutStr(output, "cwd", okDir ? nextDir : cwd);
            PutStr(output, "backend", "builtin-cd");
            PutStr(output, "duration_ms", Math.Max(0, Environment.TickCount64 - t0).ToString(CultureInfo.InvariantCulture));
            PutStr(output, "truncated", "0");
            return;
        }

        ProcessStartInfo psi = new ProcessStartInfo
        {
            WorkingDirectory = cwd,
            UseShellExecute = false,
            RedirectStandardOutput = true,
            RedirectStandardError = true,
            CreateNoWindow = true
        };

#if OS_UNIX
        psi.FileName = shell == "bash" ? "/bin/bash" : "/bin/sh";
        psi.ArgumentList.Add("-c");
        psi.ArgumentList.Add(cmd);
#elif OS_WINDOWS
        if (shell == "powershell")
        {
            psi.FileName = "powershell.exe";
            psi.ArgumentList.Add("-NoProfile");
            psi.ArgumentList.Add("-NonInteractive");
            psi.ArgumentList.Add("-Command");
            psi.ArgumentList.Add(cmd);
        }
        else
        {
            psi.FileName = "cmd.exe";
            psi.ArgumentList.Add("/c");
            psi.ArgumentList.Add(cmd);
        }
#endif

        using Process proc = new Process { StartInfo = psi };
        try
        {
            if (!proc.Start())
            {
                SetErr(output, "exec_failed", "failed to start process");
                return;
            }

            DrainState outDrain = new DrainState(256 * 1024);
            DrainState errDrain = new DrainState(128 * 1024);
            Task outTask = Task.Factory.StartNew(
                DrainStreamState,
                new object[] { proc.StandardOutput.BaseStream, outDrain },
                CancellationToken.None,
                TaskCreationOptions.LongRunning,
                TaskScheduler.Default);
            Task errTask = Task.Factory.StartNew(
                DrainStreamState,
                new object[] { proc.StandardError.BaseStream, errDrain },
                CancellationToken.None,
                TaskCreationOptions.LongRunning,
                TaskScheduler.Default);

            bool exited = proc.WaitForExit(timeoutMs);
            if (!exited)
            {
                try { proc.Kill(entireProcessTree: true); } catch { }
                try { proc.WaitForExit(1000); } catch { }
            }

            Task[] tasks = new Task[] { outTask, errTask };
            CompleteDrains(proc, tasks, exited ? 1000 : 300, exited ? 1000 : 700);
            bool trunc = outDrain.Truncated || errDrain.Truncated;

            if (!exited)
            {
                SetErr(output, "exec_timeout", "command exceeded timeout (" + timeoutMs + " ms)");
            }
            else
            {
                PutStr(output, "ok", "1");
                PutStr(output, "exit_code", proc.ExitCode.ToString(CultureInfo.InvariantCulture));
            }
            output["stdout"] = outDrain.Snapshot();
            output["stderr"] = errDrain.Snapshot();
            PutStr(output, "cwd", cwd);
            PutStr(output, "backend", "Diagnostics.Process");
            PutStr(output, "duration_ms", Math.Max(0, Environment.TickCount64 - t0).ToString(CultureInfo.InvariantCulture));
            PutStr(output, "truncated", trunc ? "1" : "0");
        }
        catch (Exception ex)
        {
            try { proc.Kill(entireProcessTree: true); } catch { }
            SetErr(output, "exec_failed", ex.GetType().Name + ": " + ex.Message);
        }
    }

    private static bool WaitForDrains(Task[] tasks, int timeoutMs)
    {
        try
        {
            return Task.WaitAll(tasks, timeoutMs);
        }
        catch (AggregateException)
        {
            return true;
        }
    }

    private static void CompleteDrains(Process proc, Task[] tasks, int waitBeforeCloseMs, int waitAfterCloseMs)
    {
        if (WaitForDrains(tasks, waitBeforeCloseMs)) return;
        try { proc.StandardOutput.Close(); } catch { }
        try { proc.StandardError.Close(); } catch { }
        WaitForDrains(tasks, waitAfterCloseMs);
    }

    private static void DrainStreamState(object state)
    {
        object[] s = (object[])state;
        Stream stream = (Stream)s[0];
        DrainState dst = (DrainState)s[1];
        byte[] buf = new byte[8192];
        try
        {
            int n;
            while ((n = stream.Read(buf, 0, buf.Length)) > 0)
            {
                dst.Append(buf, n);
            }
        }
        catch { }
    }

    private static bool IsStandaloneCd(string cmd)
    {
        if (cmd == "cd") return true;
        if (!cmd.StartsWith("cd ", StringComparison.Ordinal)) return false;
        return !cmd.Contains("&&", StringComparison.Ordinal)
            && !cmd.Contains("||", StringComparison.Ordinal)
            && !cmd.Contains(';')
            && !cmd.Contains('|')
            && !cmd.Contains('\n');
    }

    private static string ExtractCdTarget(string cmd)
    {
        if (cmd.Length <= 2) return "";
        string t = cmd.Substring(2).Trim();
        if (t.Length >= 2 && ((t[0] == '"' && t[t.Length - 1] == '"') || (t[0] == '\'' && t[t.Length - 1] == '\'')))
        {
            t = t.Substring(1, t.Length - 2);
        }
        return t;
    }

    private static long ToLong(byte[] value) =>
        long.TryParse(Encoding.UTF8.GetString(value ?? Array.Empty<byte>()), out long parsed) ? parsed : 0;

    private static string ArgStr(IDictionary args, string key, string def)
    {
        object v = args[key];
        if (v == null) return def;
        if (v is byte[] b) return b.Length > 0 ? Encoding.UTF8.GetString(b) : def;
        if (v is bool flag) return flag ? "1" : "0";
        string s = Convert.ToString(v, CultureInfo.InvariantCulture);
        return !string.IsNullOrEmpty(s) ? s : def;
    }

    private static int ArgInt(IDictionary args, string key, int def) =>
        int.TryParse(ArgStr(args, key, "").Trim(), out int n) ? n : def;

    private static void PutStr(Dictionary<string, byte[]> output, string key, string val) =>
        output[key] = Encoding.UTF8.GetBytes(val ?? "");

    private static void SetErr(Dictionary<string, byte[]> output, string code, string msg)
    {
        PutStr(output, "ok", "0");
        PutStr(output, "error_code", code);
        PutStr(output, "error_message", msg ?? code);
    }
}
