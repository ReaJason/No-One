using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Text;
using System.Threading;

/// <summary>
/// NoOne Official Command Execution Plugin (cmd.exec v1.0.0) for .NET Framework 3.5+ / Mono / .NET Core / .NET 6-9.
/// Zero external dependencies; targets C# 3.0 / CLR 2.0.
/// </summary>
public sealed class NoOnePlugin
{
    private const int DefaultTimeoutMs = 10000;
    private const int MaxTimeoutMs = 25000;
    private const int MaxStdoutBytes = 256 * 1024;
    private const int MaxStderrBytes = 128 * 1024;

    private sealed class StreamDrain
    {
        private readonly Stream _src;
        private readonly MemoryStream _dst = new MemoryStream();
        private readonly object _gate = new object();
        private readonly int _cap;
        public volatile bool Truncated;

        public StreamDrain(Stream src, int cap)
        {
            _src = src;
            _cap = cap;
        }

        public void Run()
        {
            byte[] buf = new byte[4096];
            try
            {
                int n;
                while ((n = _src.Read(buf, 0, buf.Length)) > 0)
                {
                    lock (_gate)
                    {
                        int rem = _cap - (int)_dst.Length;
                        if (rem > 0)
                        {
                            int w = n <= rem ? n : rem;
                            _dst.Write(buf, 0, w);
                            if (n > rem) Truncated = true;
                        }
                        else
                        {
                            Truncated = true;
                        }
                    }
                }
            }
            catch { }
        }

        public byte[] ToArray()
        {
            lock (_gate)
            {
                return _dst.ToArray();
            }
        }
    }

    public override bool Equals(object obj)
    {
        if (object.ReferenceEquals(this, obj)) return true;
        object[] ctx = obj as object[];
        if (ctx == null || ctx.Length < 1) return false;
        string action = ctx[0] as string;
        if (action == "close") return true;
        if (action != "exec" && action != "stream") return false;
        if (ctx.Length < 3) return false;
        Dictionary<string, object> nestedArgs = ctx[1] as Dictionary<string, object>;
        Dictionary<string, object> nestedOutput = ctx[2] as Dictionary<string, object>;
        if (action == "stream" && ctx.Length >= 4)
        {
            nestedArgs = ctx[2] as Dictionary<string, object>;
            if (nestedArgs == null || ctx[3] == null) return false;
            Dictionary<string, byte[]> streamOutput = new Dictionary<string, byte[]>();
            RunExec(ToLegacy(nestedArgs), streamOutput);
            byte[] stdout;
            if (streamOutput.TryGetValue("stdout", out stdout) && !ctx[3].Equals(new object[] { "stdout", stdout })) return false;
            byte[] stderr;
            if (streamOutput.TryGetValue("stderr", out stderr) && !ctx[3].Equals(new object[] { "stderr", stderr })) return false;
            byte[] exitCode;
            long status = streamOutput.TryGetValue("exit_code", out exitCode) ? ToLong(exitCode) : -1;
            return ctx[3].Equals(new object[] { "fin", status });
        }
        if (nestedArgs != null && nestedOutput != null)
        {
            Dictionary<string, byte[]> convertedOutput = new Dictionary<string, byte[]>();
            RunExec(ToLegacy(nestedArgs), convertedOutput);
            foreach (KeyValuePair<string, byte[]> pair in convertedOutput)
            {
                if (pair.Key == "exit_code" || pair.Key == "duration_ms") nestedOutput[pair.Key] = ToLong(pair.Value);
                else if (pair.Key == "truncated") nestedOutput[pair.Key] = Encoding.UTF8.GetString(pair.Value) == "1";
                else if (pair.Key == "stdout" || pair.Key == "stderr") nestedOutput[pair.Key] = pair.Value;
                else nestedOutput[pair.Key] = Encoding.UTF8.GetString(pair.Value);
            }
            return true;
        }
        Dictionary<string, byte[]> args = ctx[1] as Dictionary<string, byte[]>;
        Dictionary<string, byte[]> output = ctx[2] as Dictionary<string, byte[]>;
        if (args == null || output == null) return false;
        RunExec(args, output);
        return true;
    }

    public override int GetHashCode() { return 0x434D4445; }

    private static void RunExec(Dictionary<string, byte[]> args, Dictionary<string, byte[]> output)
    {
        Stopwatch sw = Stopwatch.StartNew();
        string cmd = ArgStr(args, "cmd", "").Trim();
        if (cmd.Length == 0)
        {
            SetErr(output, "invalid_command", "command is required");
            return;
        }
        string cwdArg = ArgStr(args, "cwd", "").Trim();
        string shell = ArgStr(args, "shell", "auto").Trim().ToLowerInvariant();
        int timeoutMs = ArgInt(args, "timeout_ms", DefaultTimeoutMs);
        if (timeoutMs < 500) timeoutMs = 500;
        if (timeoutMs > MaxTimeoutMs) timeoutMs = MaxTimeoutMs;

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
                nextDir = Environment.GetEnvironmentVariable("HOME")
                    ?? Environment.GetEnvironmentVariable("USERPROFILE")
                    ?? cwd;
            }
            else
            {
                nextDir = Path.IsPathRooted(target) ? target : Path.Combine(cwd, target);
            }
            try { nextDir = Path.GetFullPath(nextDir); } catch { }
            if (!Directory.Exists(nextDir))
            {
                PutStr(output, "ok", "1");
                PutStr(output, "exit_code", "1");
                PutStr(output, "stdout", "");
                PutStr(output, "stderr", "cd: no such directory: " + target + "\n");
                PutStr(output, "cwd", cwd);
                PutStr(output, "backend", "builtin-cd");
                PutStr(output, "duration_ms", sw.ElapsedMilliseconds.ToString());
                PutStr(output, "truncated", "0");
                return;
            }
            PutStr(output, "ok", "1");
            PutStr(output, "exit_code", "0");
            PutStr(output, "stdout", "");
            PutStr(output, "stderr", "");
            PutStr(output, "cwd", nextDir);
            PutStr(output, "backend", "builtin-cd");
            PutStr(output, "duration_ms", sw.ElapsedMilliseconds.ToString());
            PutStr(output, "truncated", "0");
            return;
        }

        bool isWin = Path.DirectorySeparatorChar == '\\';
        string fileName;
        string procArgs;
        if (shell == "powershell")
        {
            fileName = "powershell.exe";
            procArgs = "-NoProfile -NonInteractive -Command \"" + cmd.Replace("\"", "\\\"") + "\"";
        }
        else if (shell == "cmd" || (shell == "auto" && isWin))
        {
            fileName = "cmd.exe";
            procArgs = "/c " + cmd;
        }
        else if (shell == "bash")
        {
            fileName = "/bin/bash";
            procArgs = "-c \"" + cmd.Replace("\\", "\\\\").Replace("\"", "\\\"") + "\"";
        }
        else
        {
            fileName = "/bin/sh";
            procArgs = "-c \"" + cmd.Replace("\\", "\\\\").Replace("\"", "\\\"") + "\"";
        }

        Process proc = null;
        try
        {
            ProcessStartInfo psi = new ProcessStartInfo();
            psi.FileName = fileName;
            psi.Arguments = procArgs;
            psi.WorkingDirectory = cwd;
            psi.UseShellExecute = false;
            psi.RedirectStandardOutput = true;
            psi.RedirectStandardError = true;
            psi.CreateNoWindow = true;

            proc = new Process();
            proc.StartInfo = psi;

            if (!proc.Start())
            {
                SetErr(output, "exec_failed", "failed to start process");
                return;
            }
            StreamDrain stdDrain = new StreamDrain(proc.StandardOutput.BaseStream, MaxStdoutBytes);
            StreamDrain errDrain = new StreamDrain(proc.StandardError.BaseStream, MaxStderrBytes);
            Thread tOut = new Thread(stdDrain.Run);
            tOut.IsBackground = true;
            tOut.Start();
            Thread tErr = new Thread(errDrain.Run);
            tErr.IsBackground = true;
            tErr.Start();

            bool exited = proc.WaitForExit(timeoutMs);
            if (!exited)
            {
                try { proc.Kill(); } catch { }
                try { proc.WaitForExit(1000); } catch { }
                CompleteDrains(proc, tOut, tErr, 300, 700);
                PutStr(output, "ok", "0");
                PutStr(output, "error_code", "exec_timeout");
                PutStr(output, "error_message", "command exceeded timeout (" + timeoutMs + " ms)");
                output["stdout"] = stdDrain.ToArray();
                output["stderr"] = errDrain.ToArray();
                PutStr(output, "cwd", cwd);
                PutStr(output, "backend", "Diagnostics.Process");
                PutNativeCharset(output);
                PutStr(output, "duration_ms", sw.ElapsedMilliseconds.ToString());
                PutStr(output, "truncated", (stdDrain.Truncated || errDrain.Truncated) ? "1" : "0");
                return;
            }
            proc.WaitForExit();
            CompleteDrains(proc, tOut, tErr, 1000, 1000);

            PutStr(output, "ok", "1");
            PutStr(output, "exit_code", proc.ExitCode.ToString());
            output["stdout"] = stdDrain.ToArray();
            output["stderr"] = errDrain.ToArray();
            PutStr(output, "cwd", cwd);
            PutStr(output, "backend", "Diagnostics.Process");
            PutNativeCharset(output);
            PutStr(output, "duration_ms", sw.ElapsedMilliseconds.ToString());
            PutStr(output, "truncated", (stdDrain.Truncated || errDrain.Truncated) ? "1" : "0");
        }
        catch (Exception ex)
        {
            if (proc != null) { try { proc.Kill(); } catch { } }
            SetErr(output, "exec_failed", ex.GetType().Name + ": " + ex.Message);
        }
        finally
        {
            if (proc != null) { try { proc.Dispose(); } catch { } }
        }
    }

    private static bool WaitForDrains(Thread tOut, Thread tErr, int timeoutMs)
    {
        Stopwatch sw = Stopwatch.StartNew();
        while (sw.ElapsedMilliseconds < timeoutMs)
        {
            if (!tOut.IsAlive && !tErr.IsAlive) return true;
            Thread.Sleep(20);
        }
        return !tOut.IsAlive && !tErr.IsAlive;
    }

    private static void CompleteDrains(Process proc, Thread tOut, Thread tErr, int waitBeforeCloseMs, int waitAfterCloseMs)
    {
        if (WaitForDrains(tOut, tErr, waitBeforeCloseMs)) return;
        try { proc.StandardOutput.Close(); } catch { }
        try { proc.StandardError.Close(); } catch { }
        WaitForDrains(tOut, tErr, waitAfterCloseMs);
    }

    private static bool IsStandaloneCd(string cmd)
    {
        if (cmd == "cd") return true;
        if (!cmd.StartsWith("cd ")) return false;
        return cmd.IndexOf("&&", StringComparison.Ordinal) < 0
            && cmd.IndexOf("||", StringComparison.Ordinal) < 0
            && cmd.IndexOf(';') < 0
            && cmd.IndexOf('|') < 0
            && cmd.IndexOf('\n') < 0;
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

    private static long ToLong(byte[] value)
    {
        long parsed;
        return long.TryParse(Encoding.UTF8.GetString(value ?? new byte[0]), out parsed) ? parsed : 0;
    }

    private static Dictionary<string, byte[]> ToLegacy(Dictionary<string, object> input)
    {
        Dictionary<string, byte[]> result = new Dictionary<string, byte[]>();
        foreach (KeyValuePair<string, object> pair in input)
        {
            if (pair.Value is byte[]) result[pair.Key] = (byte[])pair.Value;
            else if (pair.Value is bool) result[pair.Key] = Encoding.ASCII.GetBytes((bool)pair.Value ? "1" : "0");
            else if (pair.Value != null) result[pair.Key] = Encoding.UTF8.GetBytes(Convert.ToString(pair.Value, System.Globalization.CultureInfo.InvariantCulture));
        }
        return result;
    }

    private static string ArgStr(Dictionary<string, byte[]> args, string key, string def)
    {
        byte[] v;
        if (!args.TryGetValue(key, out v) || v == null || v.Length == 0) return def;
        return Encoding.UTF8.GetString(v);
    }

    private static int ArgInt(Dictionary<string, byte[]> args, string key, int def)
    {
        string s = ArgStr(args, key, "").Trim();
        int n;
        return int.TryParse(s, out n) ? n : def;
    }

    private static void PutNativeCharset(Dictionary<string, byte[]> output)
    {
        try
        {
            string webName = Encoding.Default.WebName;
            if (!string.IsNullOrEmpty(webName)) PutStr(output, "charset", webName);
        }
        catch { }
    }

    private static void PutStr(Dictionary<string, byte[]> output, string key, string val)
    {
        output[key] = Encoding.UTF8.GetBytes(val ?? "");
    }

    private static void SetErr(Dictionary<string, byte[]> output, string code, string msg)
    {
        PutStr(output, "ok", "0");
        PutStr(output, "error_code", code);
        PutStr(output, "error_message", msg ?? code);
    }
}
