using System;
using System.Collections;
using System.Collections.Generic;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.IO.Compression;
using System.Runtime.InteropServices;
using System.Security.Cryptography;
using System.Text;

public sealed class NoOnePlugin
{
    private const int DefaultMaxInlineBytes = 262144;
    private const int MinMaxInlineBytes = 1024;
    private const int HardMaxInlineBytes = 524288;
    private const int BufferSize = 65536;
    private const uint MonitorInfoFlagPrimary = 0x00000001;
    private const uint FileAttributeDirectory = 0x00000010;
    private const uint FileAttributeReparsePoint = 0x00000400;
    private const uint InvalidFileAttributes = 0xFFFFFFFF;
    private const uint MoveFileReplaceExisting = 0x00000001;
    private const uint MoveFileWriteThrough = 0x00000008;
    private const int SmXVirtualScreen = 76;
    private const int SmYVirtualScreen = 77;
    private const int SmCxVirtualScreen = 78;
    private const int SmCyVirtualScreen = 79;
    private const uint SrccopyCaptureblt = 0x40CC0020;
    private const int DibRgbColors = 0;
    private const uint UiName = 2;
    private const uint UiFlags = 1;
    private const int WsfVisible = 0x0001;
    private const uint DesktopReadObjects = 0x0001;
    private const int LogPixelsX = 88;
    private static readonly bool IsWindows = Path.DirectorySeparatorChar == '\\';
    private static readonly uint[] Crc32Table = BuildCrc32Table();

    private sealed class MonitorRecord
    {
        public int Index;
        public string Id;
        public bool Primary;
        public int X;
        public int Y;
        public int Width;
        public int Height;
        public int Dpi;
        public string ScaleFactor;
        public string DpiSource;
        public IntPtr Handle;
    }

    private sealed class SessionInfo
    {
        public int SessionId;
        public bool InteractiveWindowStation;
        public bool InputDesktopAccessible;
        public string InputDesktopName;
        public string ReasonCode;
        public string SessionState;
        public bool Available;
    }

    private struct PngRect
    {
        public int X;
        public int Y;
        public int Width;
        public int Height;
    }

    [StructLayout(LayoutKind.Sequential)]
    private struct NativeRect
    {
        public int Left;
        public int Top;
        public int Right;
        public int Bottom;
    }

    [StructLayout(LayoutKind.Sequential, CharSet = CharSet.Unicode)]
    private struct MonitorInfoEx
    {
        public int Size;
        public NativeRect Monitor;
        public NativeRect Work;
        public uint Flags;
        [MarshalAs(UnmanagedType.ByValTStr, SizeConst = 32)]
        public string Device;
    }

    [StructLayout(LayoutKind.Sequential)]
    private struct UserObjectFlags
    {
        public int Inherit;
        public int Reserved;
        public int Flags;
    }

    [StructLayout(LayoutKind.Sequential)]
    private struct BitmapInfoHeader
    {
        public uint Size;
        public int Width;
        public int Height;
        public ushort Planes;
        public ushort BitCount;
        public uint Compression;
        public uint SizeImage;
        public int XPelsPerMeter;
        public int YPelsPerMeter;
        public uint ClrUsed;
        public uint ClrImportant;
    }

    [StructLayout(LayoutKind.Sequential)]
    private struct BitmapInfo
    {
        public BitmapInfoHeader Header;
        public uint Colors;
    }

    private delegate bool MonitorEnumProc(IntPtr hMonitor, IntPtr hdc, ref NativeRect rect, IntPtr data);
    private delegate int GetDpiForMonitorProc(IntPtr monitor, int dpiType, out uint dpiX, out uint dpiY);
    private delegate IntPtr SetThreadDpiAwarenessContextProc(IntPtr context);

    public override bool Equals(object obj)
    {
        if (object.ReferenceEquals(this, obj)) return true;
        object[] ctx = obj as object[];
        if (ctx == null || ctx.Length < 1) return false;
        string action = ctx[0] as string;
        if (action == "close") return true;
        if (action != "exec" || ctx.Length < 3) return false;
        Dictionary<string, object> nestedArgs = ctx[1] as Dictionary<string, object>;
        Dictionary<string, object> nestedOutput = ctx[2] as Dictionary<string, object>;
        if (nestedArgs != null && nestedOutput != null)
        {
            Dictionary<string, byte[]> convertedOutput = new Dictionary<string, byte[]>();
            RunExec(ToLegacy(nestedArgs), convertedOutput);
            foreach (KeyValuePair<string, byte[]> pair in convertedOutput)
            {
                nestedOutput[pair.Key] = pair.Value;
            }
            return true;
        }
        Dictionary<string, byte[]> args = ctx[1] as Dictionary<string, byte[]>;
        Dictionary<string, byte[]> output = ctx[2] as Dictionary<string, byte[]>;
        if (args == null || output == null) return false;
        RunExec(args, output);
        return true;
    }

    public override int GetHashCode()
    {
        return 0x44534352;
    }

    private static Dictionary<string, byte[]> ToLegacy(Dictionary<string, object> input)
    {
        Dictionary<string, byte[]> result = new Dictionary<string, byte[]>();
        if (input == null) return result;
        foreach (KeyValuePair<string, object> pair in input)
        {
            object value = pair.Value;
            if (value == null)
            {
                result[pair.Key] = new byte[0];
            }
            else if (value is byte[])
            {
                result[pair.Key] = (byte[])value;
            }
            else if (value is bool)
            {
                result[pair.Key] = Encoding.UTF8.GetBytes(((bool)value) ? "1" : "0");
            }
            else if (value is IList)
            {
                string separator = pair.Key == "allowed_roots" ? "\n" : ",";
                StringBuilder sb = new StringBuilder();
                IList list = (IList)value;
                for (int i = 0; i < list.Count; i++)
                {
                    if (i > 0) sb.Append(separator);
                    sb.Append(Convert.ToString(list[i], CultureInfo.InvariantCulture));
                }
                result[pair.Key] = Encoding.UTF8.GetBytes(sb.ToString());
            }
            else
            {
                result[pair.Key] = Encoding.UTF8.GetBytes(Convert.ToString(value, CultureInfo.InvariantCulture));
            }
        }
        return result;
    }

    private static void RunExec(Dictionary<string, byte[]> args, Dictionary<string, byte[]> output)
    {
        Stopwatch started = Stopwatch.StartNew();
        string action = ArgStr(args, "action", "probe").Trim().ToLowerInvariant();
        if (action.Length == 0) action = "probe";
        if (action == "probe")
        {
            RunProbe(output, started);
        }
        else if (action == "capture")
        {
            RunCapture(args, output, started);
        }
        else
        {
            SetCaptureErr(output, "invalid_input", "unsupported action: " + action, "", started);
        }
    }

    private static void RunProbe(Dictionary<string, byte[]> output, Stopwatch started)
    {
        if (!IsWindows)
        {
            PutStr(output, "ok", "1");
            PutStr(output, "action", "probe");
            PutStr(output, "runtime", "dotnet");
            PutStr(output, "language_version", LanguageVersion());
            PutStr(output, "os_name", OSName());
            PutStr(output, "os_arch", OSArch());
            PutStr(output, "supported", "0");
            PutStr(output, "available", "0");
            PutStr(output, "reason_code", "unsupported_platform");
            PutStr(output, "headless", "0");
            PutStr(output, "desktop_module_present", "0");
            PutStr(output, "session_state", "unavailable");
            PutStr(output, "display_count", "0");
            PutStr(output, "displays_json", "[]");
            PutStr(output, "dpi_source", "unknown");
            PutStr(output, "permission_hint", "");
            PutStr(output, "session_id", "-1");
            PutStr(output, "interactive_window_station", "0");
            PutStr(output, "input_desktop_accessible", "0");
            PutStr(output, "input_desktop_name", "");
            PutStr(output, "duration_ms", ElapsedMS(started));
            return;
        }

        SessionInfo session = ProbeSession();
        List<MonitorRecord> displays = new List<MonitorRecord>();
        bool displayError = false;
        IntPtr previousDpi = SetPerMonitorDpiAwareness();
        try
        {
            displays = EnumDisplays();
        }
        catch
        {
            displayError = true;
            displays = new List<MonitorRecord>();
        }
        finally
        {
            RestoreDpiAwareness(previousDpi);
        }

        string reason = session.ReasonCode;
        if (reason.Length == 0 && displayError)
        {
            reason = "no_graphics_environment";
        }
        else if (reason.Length == 0 && displays.Count == 0)
        {
            reason = "no_display";
        }
        bool available = session.Available && !displayError && displays.Count > 0;
        if (!available && session.ReasonCode.Length == 0)
        {
            session.SessionState = "unavailable";
        }

        PutStr(output, "ok", "1");
        PutStr(output, "action", "probe");
        PutStr(output, "runtime", "dotnet");
        PutStr(output, "language_version", LanguageVersion());
        PutStr(output, "os_name", OSName());
        PutStr(output, "os_arch", OSArch());
        PutStr(output, "supported", available ? "1" : "0");
        PutStr(output, "available", available ? "1" : "0");
        PutStr(output, "reason_code", reason);
        PutStr(output, "headless", "0");
        PutStr(output, "desktop_module_present", "1");
        PutStr(output, "session_state", session.SessionState);
        PutStr(output, "display_count", displays.Count.ToString(CultureInfo.InvariantCulture));
        PutStr(output, "displays_json", DisplaysJson(displays));
        PutStr(output, "dpi_source", PrimaryDpiSource(displays));
        PutStr(output, "permission_hint", "");
        PutStr(output, "session_id", session.SessionId.ToString(CultureInfo.InvariantCulture));
        PutStr(output, "interactive_window_station", session.InteractiveWindowStation ? "1" : "0");
        PutStr(output, "input_desktop_accessible", session.InputDesktopAccessible ? "1" : "0");
        PutStr(output, "input_desktop_name", session.InputDesktopName ?? "");
        PutStr(output, "duration_ms", ElapsedMS(started));
    }

    private static SessionInfo ProbeSession()
    {
        SessionInfo info = new SessionInfo();
        info.SessionId = -1;
        info.InputDesktopName = "";
        info.ReasonCode = "";
        info.SessionState = "unavailable";
        info.Available = false;

        uint sessionId = 0;
        if (ProcessIdToSessionId((uint)System.Diagnostics.Process.GetCurrentProcess().Id, out sessionId))
        {
            info.SessionId = unchecked((int)sessionId);
        }
        if (info.SessionId == 0)
        {
            info.ReasonCode = "session_0";
            return info;
        }

        IntPtr station = GetProcessWindowStation();
        bool stationVisible = false;
        if (station != IntPtr.Zero)
        {
            stationVisible = IsWindowStationVisible(station);
        }
        info.InteractiveWindowStation = stationVisible;
        if (!stationVisible)
        {
            info.ReasonCode = "non_interactive_window_station";
            return info;
        }

        IntPtr desktop = OpenInputDesktop(0, false, DesktopReadObjects);
        if (desktop == IntPtr.Zero)
        {
            info.ReasonCode = "input_desktop_unavailable";
            return info;
        }
        try
        {
            info.InputDesktopAccessible = true;
            info.InputDesktopName = DesktopName(desktop);
            if (info.InputDesktopName.Length == 0)
            {
                info.ReasonCode = "input_desktop_unavailable";
                return info;
            }
            if (!string.Equals(info.InputDesktopName, "Default", StringComparison.OrdinalIgnoreCase))
            {
                if (info.InputDesktopName.IndexOf("Winlogon", StringComparison.OrdinalIgnoreCase) >= 0
                    || info.InputDesktopName.IndexOf("LogonUI", StringComparison.OrdinalIgnoreCase) >= 0
                    || info.InputDesktopName.IndexOf("Screen", StringComparison.OrdinalIgnoreCase) >= 0
                    || info.InputDesktopName.IndexOf("Secure", StringComparison.OrdinalIgnoreCase) >= 0)
                {
                    info.ReasonCode = "secure_desktop";
                }
                else
                {
                    info.ReasonCode = "input_desktop_unavailable";
                }
                return info;
            }
        }
        finally
        {
            if (desktop != IntPtr.Zero) CloseDesktop(desktop);
        }
        info.Available = true;
        info.SessionState = "interactive";
        return info;
    }

    private static bool IsWindowStationVisible(IntPtr station)
    {
        int size = Marshal.SizeOf(typeof(UserObjectFlags));
        IntPtr buffer = Marshal.AllocHGlobal(size);
        try
        {
            int needed = 0;
            if (!GetUserObjectInformation(station, (int)UiFlags, buffer, size, out needed)) return false;
            UserObjectFlags flags = (UserObjectFlags)Marshal.PtrToStructure(buffer, typeof(UserObjectFlags));
            return (flags.Flags & WsfVisible) != 0;
        }
        finally
        {
            Marshal.FreeHGlobal(buffer);
        }
    }

    private static string DesktopName(IntPtr desktop)
    {
        int needed = 0;
        GetUserObjectInformation(desktop, (int)UiName, IntPtr.Zero, 0, out needed);
        if (needed <= 0) return "";
        IntPtr buffer = Marshal.AllocHGlobal(needed);
        try
        {
            int actual = 0;
            if (!GetUserObjectInformation(desktop, (int)UiName, buffer, needed, out actual)) return "";
            return Marshal.PtrToStringUni(buffer) ?? "";
        }
        finally
        {
            Marshal.FreeHGlobal(buffer);
        }
    }

    private static void RunCapture(Dictionary<string, byte[]> args, Dictionary<string, byte[]> output, Stopwatch started)
    {
        string target = ArgStr(args, "target", "primary").Trim().ToLowerInvariant();
        if (target != "primary" && target != "all" && target != "display")
        {
            SetCaptureErr(output, "invalid_input", "target must be primary, all, or display", "", started);
            return;
        }
        int displayIndex = ArgInt(args, "display_index", 0);
        if (!TryParseInt(ArgStr(args, "display_index", "0"), out displayIndex) || displayIndex < 0 || displayIndex > 32)
        {
            SetCaptureErr(output, "invalid_input", "display_index must be an integer from 0 to 32", "", started);
            return;
        }
        bool inline;
        if (!TryArgBool(args, "inline", true, out inline))
        {
            SetCaptureErr(output, "invalid_input", "inline must be a boolean", "", started);
            return;
        }
        bool overwrite;
        if (!TryArgBool(args, "overwrite", false, out overwrite))
        {
            SetCaptureErr(output, "invalid_input", "overwrite must be a boolean", "", started);
            return;
        }
        int maxInlineBytes = DefaultMaxInlineBytes;
        if (!TryParseInt(ArgStr(args, "max_inline_bytes", DefaultMaxInlineBytes.ToString(CultureInfo.InvariantCulture)), out maxInlineBytes)
            || maxInlineBytes < MinMaxInlineBytes || maxInlineBytes > HardMaxInlineBytes)
        {
            SetCaptureErr(output, "invalid_input", "max_inline_bytes must be an integer from 1024 to 524288", "", started);
            return;
        }

        string outputPath = ArgStr(args, "output_path", "").Trim();
        List<string> allowedRoots = ParseAllowedRoots(ArgStr(args, "allowed_roots", ""));
        for (int i = 0; i < allowedRoots.Count; i++)
        {
            string invalidRoot = ValidateAllowedRootPath(allowedRoots[i]);
            if (invalidRoot != null)
            {
                SetCaptureErr(output, "invalid_input", "invalid allowed_roots entry: " + invalidRoot, "", started);
                return;
            }
        }

        bool temporary = false;
        string fullOutput;
        List<string> normalizedRoots = new List<string>();
        try
        {
            if (outputPath.Length == 0)
            {
                if (allowedRoots.Count > 0)
                {
                    SetCaptureErr(output, "permission_denied", "output_path is required when allowed_roots is configured", "path_required_for_allowed_roots", started);
                    return;
                }
                string tmpName = "nn-desktop-" + DateTime.UtcNow.Ticks.ToString("x", CultureInfo.InvariantCulture)
                    + "-" + Guid.NewGuid().ToString("N") + ".png";
                outputPath = Path.Combine(Path.GetTempPath(), tmpName);
                temporary = true;
            }
            string invalid = ValidateFilePath(outputPath);
            if (invalid != null)
            {
                SetCaptureErr(output, "invalid_input", invalid, "", started);
                return;
            }
            fullOutput = Path.GetFullPath(outputPath);
            if (HasReparsePointComponent(fullOutput))
            {
                SetCaptureErr(output, "permission_denied", "symlink, junction, or reparse point traversal is not permitted", "", started);
                return;
            }
            for (int i = 0; i < allowedRoots.Count; i++)
            {
                string root = Path.GetFullPath(allowedRoots[i]);
                if (HasReparsePointComponent(root))
                {
                    SetCaptureErr(output, "permission_denied", "allowed_roots entry contains a symlink, junction, or reparse point", "", started);
                    return;
                }
                normalizedRoots.Add(NormalizeRoot(root));
            }
            if (normalizedRoots.Count > 0 && !WithinAny(fullOutput, normalizedRoots))
            {
                SetCaptureErr(output, "permission_denied", "output_path is outside allowed_roots", "path_outside_allowed_roots", started);
                return;
            }
        }
        catch (UnauthorizedAccessException ex)
        {
            SetCaptureErr(output, "permission_denied", ex.Message, "", started);
            return;
        }
        catch (Exception ex)
        {
            SetCaptureErr(output, "invalid_input", "invalid output_path: " + ex.Message, "", started);
            return;
        }

        if (!IsWindows)
        {
            SetCaptureErr(output, "unsupported_platform", "desktop capture is only supported on Windows", "unsupported_platform", started);
            return;
        }

        SessionInfo session = ProbeSession();
        if (!session.Available)
        {
            SetCaptureErr(output, "unsupported_session", "interactive desktop session is unavailable", session.ReasonCode, started);
            return;
        }

        IntPtr previousDpi = SetPerMonitorDpiAwareness();
        FileStream partStream = null;
        string partPath = null;
        CapturedImage image = null;
        try
        {
            List<MonitorRecord> monitors = EnumDisplays();
            PngRect rect;
            int selectedIndex = displayIndex;
            MonitorRecord selected = null;
            if (target == "display")
            {
                if (selectedIndex < 0 || selectedIndex >= monitors.Count)
                {
                    SetCaptureErr(output, "display_not_found", "display index " + selectedIndex + " was not found", "", started);
                    return;
                }
                selected = monitors[selectedIndex];
                rect = RectOf(selected);
            }
            else if (target == "primary")
            {
                selected = FindPrimary(monitors);
                if (selected == null)
                {
                    SetCaptureErr(output, "display_not_found", "primary display was not found", "", started);
                    return;
                }
                selectedIndex = selected.Index;
                rect = RectOf(selected);
            }
            else
            {
                if (monitors.Count == 0)
                {
                    SetCaptureErr(output, "display_not_found", "no displays are available", "", started);
                    return;
                }
                rect = VirtualDesktopRect();
                if (rect.Width <= 0 || rect.Height <= 0)
                {
                    rect = UnionRect(monitors);
                }
                selected = FindPrimary(monitors);
                selectedIndex = -1;
            }

            string parent = Path.GetDirectoryName(fullOutput);
            if (!string.IsNullOrEmpty(parent))
            {
                if (!Directory.Exists(parent)) Directory.CreateDirectory(parent);
                if (!Directory.Exists(parent))
                {
                    SetCaptureErr(output, "io_error", "output parent is not a directory: " + parent, "", started);
                    return;
                }
                if (HasReparsePointComponent(parent) || HasReparsePointComponent(fullOutput))
                {
                    SetCaptureErr(output, "permission_denied", "symlink, junction, or reparse point traversal is not permitted", "", started);
                    return;
                }
                if (normalizedRoots.Count > 0 && !WithinAny(fullOutput, normalizedRoots))
                {
                    SetCaptureErr(output, "permission_denied", "output_path is outside allowed_roots", "path_outside_allowed_roots", started);
                    return;
                }
            }

            uint attrs = GetFileAttributesW(fullOutput);
            if (attrs != InvalidFileAttributes)
            {
                if ((attrs & FileAttributeDirectory) != 0)
                {
                    SetCaptureErr(output, "invalid_input", "output_path names a directory", "", started);
                    return;
                }
                if (!overwrite)
                {
                    SetCaptureErr(output, "already_exists", "output file already exists: " + fullOutput, "", started);
                    return;
                }
                if ((attrs & FileAttributeReparsePoint) != 0)
                {
                    SetCaptureErr(output, "invalid_input", "overwrite only permits replacing a regular file", "", started);
                    return;
                }
            }

            string dir = string.IsNullOrEmpty(parent) ? "." : parent;
            partPath = Path.Combine(dir, "." + Path.GetFileName(fullOutput) + "."
                + DateTime.UtcNow.Ticks.ToString("x", CultureInfo.InvariantCulture) + ".part");
            partStream = new FileStream(partPath, FileMode.CreateNew, FileAccess.Write, FileShare.None, BufferSize);
            image = CaptureRect(rect);
            WritePng(partStream, image);
            FlushFileBuffers(partStream.SafeFileHandle.DangerousGetHandle());
            partStream.Close();
            partStream = null;
            MovePartIntoPlace(partPath, fullOutput, overwrite);
            partPath = null;

            FileInfo fileInfo = new FileInfo(fullOutput);
            long fileSize = fileInfo.Length;
            string sha256 = Sha256Hex(fullOutput);
            bool inlineIncluded = false;
            string skipReason = "";
            string base64 = "";
            if (!inline)
            {
                skipReason = "inline_disabled";
            }
            else if (fileSize > maxInlineBytes)
            {
                skipReason = "image_exceeds_max_inline_bytes";
            }
            else
            {
                base64 = Convert.ToBase64String(File.ReadAllBytes(fullOutput));
                inlineIncluded = true;
            }

            MonitorRecord dpiMonitor = target == "all" ? FindPrimary(monitors) : selected;
            string dpi = dpiMonitor != null ? dpiMonitor.Dpi.ToString(CultureInfo.InvariantCulture) : "96";
            string scale = dpiMonitor != null ? dpiMonitor.ScaleFactor : "1";
            string dpiSource = dpiMonitor != null ? dpiMonitor.DpiSource : "unknown";
            PutStr(output, "ok", "1");
            PutStr(output, "action", "capture");
            PutStr(output, "runtime", "dotnet");
            PutStr(output, "reason_code", "");
            PutStr(output, "target", target);
            PutStr(output, "display_index", selectedIndex.ToString(CultureInfo.InvariantCulture));
            PutStr(output, "path", fullOutput);
            PutStr(output, "temporary", temporary ? "1" : "0");
            PutStr(output, "width", image.Width.ToString(CultureInfo.InvariantCulture));
            PutStr(output, "height", image.Height.ToString(CultureInfo.InvariantCulture));
            PutStr(output, "dpi", dpi);
            PutStr(output, "scale_factor", scale);
            PutStr(output, "dpi_source", dpiSource);
            PutStr(output, "mime_type", "image/png");
            PutStr(output, "file_size", fileSize.ToString(CultureInfo.InvariantCulture));
            PutStr(output, "sha256", sha256);
            PutStr(output, "inline_included", inlineIncluded ? "1" : "0");
            PutStr(output, "inline_skipped_reason", skipReason);
            PutStr(output, "max_inline_bytes", maxInlineBytes.ToString(CultureInfo.InvariantCulture));
            if (inlineIncluded) PutStr(output, "image_base64", base64);
            PutStr(output, "captured_at", DateTime.UtcNow.ToString("yyyy-MM-dd'T'HH:mm:ss.fff'Z'", CultureInfo.InvariantCulture));
            PutStr(output, "duration_ms", ElapsedMS(started));
        }
        catch (UnauthorizedAccessException ex)
        {
            SetCaptureErr(output, "permission_denied", ex.Message, "", started);
        }
        catch (AlreadyExistsException ex)
        {
            SetCaptureErr(output, "already_exists", ex.Message, "", started);
        }
        catch (IOException ex)
        {
            SetCaptureErr(output, "io_error", ex.Message, "", started);
        }
        catch (OutOfMemoryException ex)
        {
            SetCaptureErr(output, "capture_failed", ex.Message, "", started);
        }
        catch (Exception ex)
        {
            SetCaptureErr(output, "capture_failed", ex.GetType().Name + ": " + ex.Message, "", started);
        }
        finally
        {
            if (image != null && image.Pixels != IntPtr.Zero)
            {
                Marshal.FreeHGlobal(image.Pixels);
                image.Pixels = IntPtr.Zero;
            }
            if (partStream != null)
            {
                try { partStream.Close(); } catch { }
            }
            if (partPath != null)
            {
                try { File.Delete(partPath); } catch { }
            }
            RestoreDpiAwareness(previousDpi);
        }
    }

    private sealed class CapturedImage
    {
        public int Width;
        public int Height;
        public int Stride;
        public IntPtr Pixels;
    }

    private sealed class NonClosingStream : Stream
    {
        private readonly Stream inner;

        public NonClosingStream(Stream inner)
        {
            this.inner = inner;
        }

        public override bool CanRead { get { return false; } }
        public override bool CanSeek { get { return false; } }
        public override bool CanWrite { get { return true; } }
        public override long Length { get { throw new NotSupportedException(); } }
        public override long Position
        {
            get { throw new NotSupportedException(); }
            set { throw new NotSupportedException(); }
        }

        public override void Flush() { inner.Flush(); }
        public override int Read(byte[] buffer, int offset, int count) { throw new NotSupportedException(); }
        public override long Seek(long offset, SeekOrigin origin) { throw new NotSupportedException(); }
        public override void SetLength(long value) { throw new NotSupportedException(); }
        public override void Write(byte[] buffer, int offset, int count) { inner.Write(buffer, offset, count); }
        public override void Close() { }
        protected override void Dispose(bool disposing) { }
    }

    private static CapturedImage CaptureRect(PngRect rect)
    {
        if (rect.Width <= 0 || rect.Height <= 0)
        {
            throw new InvalidOperationException("capture rectangle is empty");
        }
        IntPtr screenDc = IntPtr.Zero;
        IntPtr memDc = IntPtr.Zero;
        IntPtr bitmap = IntPtr.Zero;
        IntPtr oldBitmap = IntPtr.Zero;
        try
        {
            screenDc = GetDC(IntPtr.Zero);
            if (screenDc == IntPtr.Zero) throw new InvalidOperationException("GetDC failed: " + LastErrorText());
            memDc = CreateCompatibleDC(screenDc);
            if (memDc == IntPtr.Zero) throw new InvalidOperationException("CreateCompatibleDC failed: " + LastErrorText());
            bitmap = CreateCompatibleBitmap(screenDc, rect.Width, rect.Height);
            if (bitmap == IntPtr.Zero) throw new InvalidOperationException("CreateCompatibleBitmap failed: " + LastErrorText());
            oldBitmap = SelectObject(memDc, bitmap);
            if (oldBitmap == IntPtr.Zero || oldBitmap == new IntPtr(-1))
            {
                throw new InvalidOperationException("SelectObject failed: " + LastErrorText());
            }
            if (!BitBlt(memDc, 0, 0, rect.Width, rect.Height, screenDc, rect.X, rect.Y, SrccopyCaptureblt))
            {
                throw new InvalidOperationException("BitBlt failed: " + LastErrorText());
            }

            BitmapInfo info = new BitmapInfo();
            info.Header.Size = (uint)Marshal.SizeOf(typeof(BitmapInfoHeader));
            info.Header.Width = rect.Width;
            info.Header.Height = -rect.Height;
            info.Header.Planes = 1;
            info.Header.BitCount = 32;
            info.Header.Compression = 0;
            long total = (long)rect.Width * (long)rect.Height * 4L;
            if (total <= 0 || total > int.MaxValue)
            {
                throw new InvalidOperationException("capture dimensions are too large");
            }
            IntPtr pixels = Marshal.AllocHGlobal((int)total);
            bool copied = false;
            try
            {
                int rows = GetDIBits(memDc, bitmap, 0, (uint)rect.Height, pixels, ref info, DibRgbColors);
                if (rows <= 0)
                {
                    throw new InvalidOperationException("GetDIBits failed: " + LastErrorText());
                }
                copied = true;
            }
            finally
            {
                if (!copied) Marshal.FreeHGlobal(pixels);
            }
            CapturedImage result = new CapturedImage();
            result.Width = rect.Width;
            result.Height = rect.Height;
            result.Stride = rect.Width * 4;
            result.Pixels = pixels;
            return result;
        }
        finally
        {
            if (memDc != IntPtr.Zero && oldBitmap != IntPtr.Zero && oldBitmap != new IntPtr(-1))
            {
                try { SelectObject(memDc, oldBitmap); } catch { }
            }
            if (bitmap != IntPtr.Zero) DeleteObject(bitmap);
            if (memDc != IntPtr.Zero) DeleteDC(memDc);
            if (screenDc != IntPtr.Zero) ReleaseDC(IntPtr.Zero, screenDc);
        }
    }

    private sealed class PngIdatStream : Stream
    {
        private readonly Stream Target;
        private readonly byte[] Buffer;
        private int BufferLength;
        private bool Finished;

        public PngIdatStream(Stream target, int bufferSize)
        {
            Target = target;
            Buffer = new byte[bufferSize];
        }

        public override bool CanRead { get { return false; } }
        public override bool CanSeek { get { return false; } }
        public override bool CanWrite { get { return true; } }
        public override long Length { get { throw new NotSupportedException(); } }
        public override long Position
        {
            get { throw new NotSupportedException(); }
            set { throw new NotSupportedException(); }
        }
        public override void Flush() { }
        public override int Read(byte[] buffer, int offset, int count) { throw new NotSupportedException(); }
        public override long Seek(long offset, SeekOrigin origin) { throw new NotSupportedException(); }
        public override void SetLength(long value) { throw new NotSupportedException(); }

        public override void Write(byte[] buffer, int offset, int count)
        {
            if (Finished) throw new InvalidOperationException("PNG IDAT stream already finished");
            while (count > 0)
            {
                int room = Buffer.Length - BufferLength;
                int chunk = count < room ? count : room;
                Array.Copy(buffer, offset, Buffer, BufferLength, chunk);
                BufferLength += chunk;
                offset += chunk;
                count -= chunk;
                if (BufferLength == Buffer.Length) FlushChunk();
            }
        }

        public void Finish()
        {
            if (Finished) return;
            FlushChunk();
            Finished = true;
        }

        private void FlushChunk()
        {
            if (BufferLength == 0) return;
            WriteUInt32Be(Target, (uint)BufferLength);
            byte[] type = new byte[] { 0x49, 0x44, 0x41, 0x54 };
            Target.Write(type, 0, type.Length);
            Target.Write(Buffer, 0, BufferLength);
            uint crc = UpdateCrc32(0xFFFFFFFFu, type, 0, type.Length);
            crc = UpdateCrc32(crc, Buffer, 0, BufferLength) ^ 0xFFFFFFFFu;
            WriteUInt32Be(Target, crc);
            BufferLength = 0;
        }
    }

    private static void WritePng(Stream target, CapturedImage image)
    {
        try
        {
            byte[] rowBuffer = new byte[image.Width * 4];
            byte[] signature = new byte[] { 0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A };
            target.Write(signature, 0, signature.Length);

            byte[] ihdr = new byte[13];
            WriteUInt32Be(ihdr, 0, (uint)image.Width);
            WriteUInt32Be(ihdr, 4, (uint)image.Height);
            ihdr[8] = 8;
            ihdr[9] = 2;
            ihdr[10] = 0;
            ihdr[11] = 0;
            ihdr[12] = 0;
            WriteChunk(target, "IHDR", ihdr, 0, ihdr.Length);

            PngIdatStream idat = new PngIdatStream(target, BufferSize);
            idat.Write(new byte[] { 0x78, 0x01 }, 0, 2);
            uint adler = 1;
            byte[] filtered = new byte[1 + image.Width * 3];
            filtered[0] = 0;
            using (DeflateStream deflate = new DeflateStream(new NonClosingStream(idat), CompressionMode.Compress))
            {
                for (int y = 0; y < image.Height; y++)
                {
                    Marshal.Copy(new IntPtr(image.Pixels.ToInt64() + (long)y * image.Stride), rowBuffer, 0, rowBuffer.Length);
                    for (int x = 0; x < image.Width; x++)
                    {
                        int si = x * 4;
                        int di = 1 + x * 3;
                        filtered[di] = rowBuffer[si + 2];
                        filtered[di + 1] = rowBuffer[si + 1];
                        filtered[di + 2] = rowBuffer[si];
                    }
                    adler = UpdateAdler32(adler, filtered, 0, filtered.Length);
                    deflate.Write(filtered, 0, filtered.Length);
                }
                deflate.Flush();
            }
            byte[] trailer = new byte[4];
            WriteUInt32Be(trailer, 0, adler);
            idat.Write(trailer, 0, 4);
            idat.Finish();
            WriteChunk(target, "IEND", new byte[0], 0, 0);
            target.Flush();
        }
        finally
        {
            if (image.Pixels != IntPtr.Zero)
            {
                Marshal.FreeHGlobal(image.Pixels);
                image.Pixels = IntPtr.Zero;
            }
        }
    }

    private static void WriteChunk(Stream target, string type, byte[] data, int offset, int count)
    {
        WriteUInt32Be(target, (uint)count);
        byte[] typeBytes = Encoding.ASCII.GetBytes(type);
        target.Write(typeBytes, 0, 4);
        if (count > 0) target.Write(data, offset, count);
        uint crc = UpdateCrc32(0xFFFFFFFFu, typeBytes, 0, 4);
        if (count > 0) crc = UpdateCrc32(crc, data, offset, count);
        WriteUInt32Be(target, crc ^ 0xFFFFFFFFu);
    }

    private static void WriteUInt32Be(Stream stream, uint value)
    {
        stream.WriteByte((byte)((value >> 24) & 0xFF));
        stream.WriteByte((byte)((value >> 16) & 0xFF));
        stream.WriteByte((byte)((value >> 8) & 0xFF));
        stream.WriteByte((byte)(value & 0xFF));
    }

    private static void WriteUInt32Be(byte[] buffer, int offset, uint value)
    {
        buffer[offset] = (byte)((value >> 24) & 0xFF);
        buffer[offset + 1] = (byte)((value >> 16) & 0xFF);
        buffer[offset + 2] = (byte)((value >> 8) & 0xFF);
        buffer[offset + 3] = (byte)(value & 0xFF);
    }

    private static uint[] BuildCrc32Table()
    {
        uint[] table = new uint[256];
        for (uint i = 0; i < 256; i++)
        {
            uint c = i;
            for (int k = 0; k < 8; k++)
            {
                c = ((c & 1u) != 0u) ? (0xEDB88320u ^ (c >> 1)) : (c >> 1);
            }
            table[i] = c;
        }
        return table;
    }

    private static uint UpdateCrc32(uint crc, byte[] data, int offset, int count)
    {
        uint[] table = Crc32Table;
        for (int i = 0; i < count; i++)
        {
            crc = table[(crc ^ data[offset + i]) & 0xFF] ^ (crc >> 8);
        }
        return crc;
    }

    private static uint UpdateAdler32(uint adler, byte[] data, int offset, int count)
    {
        uint a = adler & 0xFFFFu;
        uint b = (adler >> 16) & 0xFFFFu;
        int end = offset + count;
        for (int i = offset; i < end; i++)
        {
            a = (a + data[i]) % 65521u;
            b = (b + a) % 65521u;
        }
        return (b << 16) | a;
    }

    private static List<MonitorRecord> EnumDisplays()
    {
        List<MonitorRecord> monitors = new List<MonitorRecord>();
        MonitorEnumProc callback = delegate(IntPtr hMonitor, IntPtr hdc, ref NativeRect rect, IntPtr data)
        {
            MonitorRecord record = new MonitorRecord();
            record.Index = monitors.Count;
            record.Handle = hMonitor;
            record.X = rect.Left;
            record.Y = rect.Top;
            record.Width = rect.Right - rect.Left;
            record.Height = rect.Bottom - rect.Top;
            record.Id = "display-" + record.Index.ToString(CultureInfo.InvariantCulture);
            MonitorInfoEx info = new MonitorInfoEx();
            info.Size = Marshal.SizeOf(typeof(MonitorInfoEx));
            if (GetMonitorInfo(hMonitor, ref info))
            {
                record.Primary = (info.Flags & MonitorInfoFlagPrimary) != 0;
                record.X = info.Monitor.Left;
                record.Y = info.Monitor.Top;
                record.Width = info.Monitor.Right - info.Monitor.Left;
                record.Height = info.Monitor.Bottom - info.Monitor.Top;
                if (!string.IsNullOrEmpty(info.Device)) record.Id = info.Device;
            }
            monitors.Add(record);
            return true;
        };
        EnumDisplayMonitors(IntPtr.Zero, IntPtr.Zero, callback, IntPtr.Zero);
        GC.KeepAlive(callback);
        ApplyMonitorDpi(monitors);
        return monitors;
    }

    private static void ApplyMonitorDpi(List<MonitorRecord> monitors)
    {
        bool anyPerMonitor = false;
        IntPtr shcore = LoadLibrary("shcore.dll");
        IntPtr proc = shcore != IntPtr.Zero ? GetProcAddress(shcore, "GetDpiForMonitor") : IntPtr.Zero;
        GetDpiForMonitorProc getDpi = null;
        if (proc != IntPtr.Zero)
        {
            getDpi = (GetDpiForMonitorProc)Marshal.GetDelegateForFunctionPointer(proc, typeof(GetDpiForMonitorProc));
        }
        try
        {
            for (int i = 0; i < monitors.Count; i++)
            {
                MonitorRecord monitor = monitors[i];
                uint dpiX = 0;
                uint dpiY = 0;
                if (getDpi != null)
                {
                    try
                    {
                        int hr = getDpi(monitor.Handle, 0, out dpiX, out dpiY);
                        if (hr == 0 && dpiX > 0)
                        {
                            monitor.Dpi = (int)dpiX;
                            monitor.DpiSource = "per_monitor";
                            monitor.ScaleFactor = FormatScale(monitor.Dpi);
                            anyPerMonitor = true;
                            continue;
                        }
                    }
                    catch
                    {
                    }
                }
                monitor.Dpi = 0;
                monitor.DpiSource = "";
                monitor.ScaleFactor = "";
            }
        }
        finally
        {
            if (shcore != IntPtr.Zero) FreeLibrary(shcore);
        }
        if (anyPerMonitor)
        {
            for (int i = 0; i < monitors.Count; i++)
            {
                if (monitors[i].Dpi <= 0)
                {
                    monitors[i].Dpi = GetSystemDpi(out monitors[i].DpiSource);
                    monitors[i].ScaleFactor = FormatScale(monitors[i].Dpi);
                }
            }
            return;
        }
        string source;
        int systemDpi = GetSystemDpi(out source);
        for (int i = 0; i < monitors.Count; i++)
        {
            monitors[i].Dpi = systemDpi;
            monitors[i].DpiSource = source;
            monitors[i].ScaleFactor = FormatScale(systemDpi);
        }
    }

    private static int GetSystemDpi(out string source)
    {
        IntPtr dc = IntPtr.Zero;
        try
        {
            dc = GetDC(IntPtr.Zero);
            if (dc != IntPtr.Zero)
            {
                int dpi = GetDeviceCaps(dc, LogPixelsX);
                if (dpi > 0)
                {
                    source = "system";
                    return dpi;
                }
            }
        }
        catch
        {
        }
        finally
        {
            if (dc != IntPtr.Zero) ReleaseDC(IntPtr.Zero, dc);
        }
        source = "unknown";
        return 96;
    }

    private static string FormatScale(int dpi)
    {
        double scale = dpi <= 0 ? 1.0 : ((double)dpi) / 96.0;
        return scale.ToString("0.##", CultureInfo.InvariantCulture);
    }

    private static MonitorRecord FindPrimary(List<MonitorRecord> monitors)
    {
        for (int i = 0; i < monitors.Count; i++)
        {
            if (monitors[i].Primary) return monitors[i];
        }
        return monitors.Count > 0 ? monitors[0] : null;
    }

    private static PngRect RectOf(MonitorRecord monitor)
    {
        PngRect rect = new PngRect();
        rect.X = monitor.X;
        rect.Y = monitor.Y;
        rect.Width = monitor.Width;
        rect.Height = monitor.Height;
        return rect;
    }

    private static PngRect VirtualDesktopRect()
    {
        PngRect rect = new PngRect();
        rect.X = GetSystemMetrics(SmXVirtualScreen);
        rect.Y = GetSystemMetrics(SmYVirtualScreen);
        rect.Width = GetSystemMetrics(SmCxVirtualScreen);
        rect.Height = GetSystemMetrics(SmCyVirtualScreen);
        return rect;
    }

    private static PngRect UnionRect(List<MonitorRecord> monitors)
    {
        PngRect rect = RectOf(monitors[0]);
        int minX = rect.X;
        int minY = rect.Y;
        int maxX = rect.X + rect.Width;
        int maxY = rect.Y + rect.Height;
        for (int i = 1; i < monitors.Count; i++)
        {
            MonitorRecord monitor = monitors[i];
            minX = Math.Min(minX, monitor.X);
            minY = Math.Min(minY, monitor.Y);
            maxX = Math.Max(maxX, monitor.X + monitor.Width);
            maxY = Math.Max(maxY, monitor.Y + monitor.Height);
        }
        rect.X = minX;
        rect.Y = minY;
        rect.Width = maxX - minX;
        rect.Height = maxY - minY;
        return rect;
    }

    private static string DisplaysJson(List<MonitorRecord> monitors)
    {
        StringBuilder sb = new StringBuilder();
        sb.Append('[');
        for (int i = 0; i < monitors.Count; i++)
        {
            if (i > 0) sb.Append(',');
            MonitorRecord monitor = monitors[i];
            sb.Append('{');
            AppendJsonNumber(sb, "index", monitor.Index, true);
            AppendJsonString(sb, "id", monitor.Id, false);
            AppendJsonNumber(sb, "primary", monitor.Primary ? 1 : 0, false);
            AppendJsonNumber(sb, "x", monitor.X, false);
            AppendJsonNumber(sb, "y", monitor.Y, false);
            AppendJsonNumber(sb, "width", monitor.Width, false);
            AppendJsonNumber(sb, "height", monitor.Height, false);
            AppendJsonNumber(sb, "dpi", monitor.Dpi, false);
            AppendJsonString(sb, "scale_factor", monitor.ScaleFactor, false);
            AppendJsonString(sb, "dpi_source", monitor.DpiSource, false);
            sb.Append('}');
        }
        sb.Append(']');
        return sb.ToString();
    }

    private static string PrimaryDpiSource(List<MonitorRecord> monitors)
    {
        MonitorRecord primary = FindPrimary(monitors);
        return primary != null ? primary.DpiSource : "unknown";
    }

    private static void AppendJsonNumber(StringBuilder sb, string key, int value, bool first)
    {
        if (!first) sb.Append(',');
        sb.Append('"').Append(EscapeJson(key)).Append("\":").Append(value.ToString(CultureInfo.InvariantCulture));
    }

    private static void AppendJsonString(StringBuilder sb, string key, string value, bool first)
    {
        if (!first) sb.Append(',');
        sb.Append('"').Append(EscapeJson(key)).Append("\":\"").Append(EscapeJson(value ?? "")).Append('"');
    }

    private static string EscapeJson(string value)
    {
        if (value == null) return "";
        StringBuilder sb = new StringBuilder(value.Length + 8);
        for (int i = 0; i < value.Length; i++)
        {
            char c = value[i];
            switch (c)
            {
                case '\\': sb.Append("\\\\"); break;
                case '"': sb.Append("\\\""); break;
                case '\n': sb.Append("\\n"); break;
                case '\r': sb.Append("\\r"); break;
                case '\t': sb.Append("\\t"); break;
                default:
                    if (c < 0x20)
                    {
                        sb.Append("\\u").Append(((int)c).ToString("x4", CultureInfo.InvariantCulture));
                    }
                    else
                    {
                        sb.Append(c);
                    }
                    break;
            }
        }
        return sb.ToString();
    }

    private static string ValidateControlChars(string path)
    {
        if (string.IsNullOrEmpty(path)) return "path is empty";
        for (int i = 0; i < path.Length; i++)
        {
            char c = path[i];
            if (c < 0x20 || c == 0x7F) return "path contains control characters";
        }
        if (path.Trim().Length == 0) return "path is empty";
        return null;
    }

    private static bool IsRootPath(string path)
    {
        if (path == "/" || path == "\\") return true;
        if (path.Length == 3 && path[1] == ':' && (path[2] == '/' || path[2] == '\\')) return true;
        if (path.Length == 2 && path[1] == ':') return true;
        string trimmed = path.TrimEnd('/', '\\');
        if (trimmed.StartsWith("\\\\"))
        {
            string[] parts = trimmed.Substring(2).Split(new char[] { '\\', '/' }, StringSplitOptions.RemoveEmptyEntries);
            if (parts.Length <= 2) return true;
        }
        return false;
    }

    private static string ValidateFilePath(string path)
    {
        string control = ValidateControlChars(path);
        if (control != null) return control;
        if (path.EndsWith("/") || path.EndsWith("\\")) return "path must name a file";
        if (path.StartsWith("\\\\.\\") || path.StartsWith("\\\\?\\")) return "device paths are not permitted";
        string normalized = path.Replace('/', '\\');
        string baseName = normalized;
        int slash = normalized.LastIndexOf('\\');
        if (slash >= 0) baseName = normalized.Substring(slash + 1);
        if (baseName.Length == 0 || baseName == "." || baseName == "..") return "path has an invalid filename";
        if (baseName.EndsWith(".") || baseName.EndsWith(" ")) return "Windows filenames cannot end with a dot or space";
        if (HasInvalidWindowsFilenameChars(baseName)) return "path contains invalid Windows filename characters";
        if (IsReservedWindowsName(baseName)) return "path uses a reserved Windows filename";
        return null;
    }

    private static string ValidateAllowedRootPath(string path)
    {
        string control = ValidateControlChars(path);
        if (control != null) return control;
        if (path.StartsWith("\\\\.\\") || path.StartsWith("\\\\?\\")) return "device paths are not permitted";
        if (IsRootPath(path)) return null;
        string trimmed = path.TrimEnd('/', '\\');
        if (trimmed.Length == 0) return null;
        string[] parts = trimmed.Replace('/', '\\').Split('\\');
        for (int i = 0; i < parts.Length; i++)
        {
            string part = parts[i];
            if (part.Length == 0) continue;
            if (i == 0 && part.Length == 2 && part[1] == ':') continue;
            if (part == "." || part == "..") continue;
            if (part.EndsWith(".") || part.EndsWith(" ")) return "Windows path segments cannot end with a dot or space";
            if (HasInvalidWindowsFilenameChars(part)) return "path contains invalid Windows filename characters";
        }
        return null;
    }

    private static bool HasInvalidWindowsFilenameChars(string value)
    {
        char[] invalid = new char[] { '<', '>', ':', '"', '/', '\\', '|', '?', '*' };
        for (int i = 0; i < value.Length; i++)
        {
            for (int j = 0; j < invalid.Length; j++)
            {
                if (value[i] == invalid[j]) return true;
            }
        }
        return false;
    }

    private static bool IsReservedWindowsName(string value)
    {
        string stem = value;
        int dot = stem.IndexOf('.');
        if (dot >= 0) stem = stem.Substring(0, dot);
        stem = stem.TrimEnd(' ');
        string[] reserved = new string[] {
            "CON", "PRN", "AUX", "NUL",
            "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
            "COM\u00B9", "COM\u00B2", "COM\u00B3",
            "LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9",
            "LPT\u00B9", "LPT\u00B2", "LPT\u00B3"
        };
        for (int i = 0; i < reserved.Length; i++)
        {
            if (string.Equals(stem, reserved[i], StringComparison.OrdinalIgnoreCase)) return true;
        }
        return false;
    }

    private static List<string> ParseAllowedRoots(string raw)
    {
        List<string> roots = new List<string>();
        if (string.IsNullOrEmpty(raw)) return roots;
        string[] lines = raw.Split(new char[] { '\r', '\n' }, StringSplitOptions.RemoveEmptyEntries);
        for (int i = 0; i < lines.Length; i++)
        {
            string line = lines[i].Trim();
            if (line.Length > 0) roots.Add(line);
        }
        return roots;
    }

    private static bool HasReparsePointComponent(string path)
    {
        if (!IsWindows || string.IsNullOrEmpty(path)) return false;
        string current = Path.GetFullPath(path);
        while (!string.IsNullOrEmpty(current))
        {
            uint attrs = GetFileAttributesW(current);
            if (attrs != InvalidFileAttributes)
            {
                if ((attrs & FileAttributeReparsePoint) != 0) return true;
                string parent = Path.GetDirectoryName(current);
                if (string.IsNullOrEmpty(parent) || parent == current) break;
                current = parent;
                continue;
            }
            string next = Path.GetDirectoryName(current);
            if (string.IsNullOrEmpty(next) || next == current) break;
            current = next;
        }
        return false;
    }

    private static string NormalizeRoot(string root)
    {
        string full = Path.GetFullPath(root);
        while (full.Length > 3 && (full.EndsWith("\\") || full.EndsWith("/")))
        {
            full = full.Substring(0, full.Length - 1);
        }
        return full;
    }

    private static bool WithinAny(string candidate, List<string> roots)
    {
        string fullCandidate = Path.GetFullPath(candidate);
        for (int i = 0; i < roots.Count; i++)
        {
            string root = roots[i];
            if (fullCandidate.Equals(root, StringComparison.OrdinalIgnoreCase)) return true;
            string prefix = root.EndsWith("\\") || root.EndsWith("/") ? root : root + Path.DirectorySeparatorChar;
            if (fullCandidate.StartsWith(prefix, StringComparison.OrdinalIgnoreCase)) return true;
        }
        return false;
    }

    private static void MovePartIntoPlace(string partPath, string targetPath, bool overwrite)
    {
        uint flags = overwrite ? (MoveFileReplaceExisting | MoveFileWriteThrough) : MoveFileWriteThrough;
        if (MoveFileEx(partPath, targetPath, flags)) return;
        int error = Marshal.GetLastWin32Error();
        if (!overwrite && (error == 80 || error == 183))
        {
            throw new AlreadyExistsException("output file already exists: " + targetPath);
        }
        throw new IOException("MoveFileEx failed (" + error.ToString(CultureInfo.InvariantCulture) + "): " + targetPath);
    }

    private sealed class AlreadyExistsException : IOException
    {
        public AlreadyExistsException(string message) : base(message) { }
    }

    private static string Sha256Hex(string path)
    {
        using (SHA256 sha = SHA256.Create())
        using (FileStream stream = new FileStream(path, FileMode.Open, FileAccess.Read, FileShare.Read))
        {
            byte[] hash = sha.ComputeHash(stream);
            StringBuilder sb = new StringBuilder(hash.Length * 2);
            for (int i = 0; i < hash.Length; i++)
            {
                sb.Append(hash[i].ToString("x2", CultureInfo.InvariantCulture));
            }
            return sb.ToString();
        }
    }

    private static string LanguageVersion()
    {
        string framework = ReadRuntimeInfo("FrameworkDescription");
        return !string.IsNullOrEmpty(framework) ? framework : Environment.Version.ToString();
    }

    private static string OSName()
    {
        string description = ReadRuntimeInfo("OSDescription");
        return !string.IsNullOrEmpty(description) ? description : Environment.OSVersion.VersionString;
    }

    private static string OSArch()
    {
        string arch = ReadRuntimeInfo("OSArchitecture");
        if (!string.IsNullOrEmpty(arch)) return arch;
        arch = ReadRuntimeInfo("ProcessArchitecture");
        if (!string.IsNullOrEmpty(arch)) return arch;
        return IntPtr.Size == 8 ? "amd64" : "386";
    }

    private static string ReadRuntimeInfo(string propertyName)
    {
        try
        {
            Type type = Type.GetType("System.Runtime.InteropServices.RuntimeInformation, System.Runtime.InteropServices.RuntimeInformation");
            if (type == null) type = Type.GetType("System.Runtime.InteropServices.RuntimeInformation");
            if (type == null) return null;
            System.Reflection.PropertyInfo property = type.GetProperty(propertyName);
            if (property == null) return null;
            object value = property.GetValue(null, null);
            return value == null ? null : value.ToString();
        }
        catch
        {
            return null;
        }
    }

    private static IntPtr SetPerMonitorDpiAwareness()
    {
        if (!IsWindows) return IntPtr.Zero;
        IntPtr user32 = IntPtr.Zero;
        try
        {
            user32 = LoadLibrary("user32.dll");
            if (user32 == IntPtr.Zero) return IntPtr.Zero;
            IntPtr proc = GetProcAddress(user32, "SetThreadDpiAwarenessContext");
            if (proc == IntPtr.Zero) return IntPtr.Zero;
            SetThreadDpiAwarenessContextProc setDpi = (SetThreadDpiAwarenessContextProc)Marshal.GetDelegateForFunctionPointer(
                proc, typeof(SetThreadDpiAwarenessContextProc));
            // Win10 1703+ supports Per-Monitor V2 (-4); Win10 1607 / Server 2016 supports Per-Monitor (-3) and System (-2).
            IntPtr[] candidates = new IntPtr[] { new IntPtr(-4), new IntPtr(-3), new IntPtr(-2) };
            for (int i = 0; i < candidates.Length; i++)
            {
                IntPtr previous = setDpi(candidates[i]);
                if (previous != IntPtr.Zero) return previous;
            }
            return IntPtr.Zero;
        }
        catch
        {
            return IntPtr.Zero;
        }
        finally
        {
            if (user32 != IntPtr.Zero) FreeLibrary(user32);
        }
    }

    private static void RestoreDpiAwareness(IntPtr previous)
    {
        if (!IsWindows || previous == IntPtr.Zero) return;
        IntPtr user32 = IntPtr.Zero;
        try
        {
            user32 = LoadLibrary("user32.dll");
            if (user32 == IntPtr.Zero) return;
            IntPtr proc = GetProcAddress(user32, "SetThreadDpiAwarenessContext");
            if (proc == IntPtr.Zero) return;
            SetThreadDpiAwarenessContextProc setDpi = (SetThreadDpiAwarenessContextProc)Marshal.GetDelegateForFunctionPointer(
                proc, typeof(SetThreadDpiAwarenessContextProc));
            setDpi(previous);
        }
        catch
        {
        }
        finally
        {
            if (user32 != IntPtr.Zero) FreeLibrary(user32);
        }
    }

    private static string ArgStr(Dictionary<string, byte[]> args, string key, string def)
    {
        if (args == null) return def;
        byte[] value;
        if (!args.TryGetValue(key, out value) || value == null || value.Length == 0) return def;
        try
        {
            string text = Encoding.UTF8.GetString(value);
            return text.Length == 0 ? def : text;
        }
        catch
        {
            return def;
        }
    }

    private static int ArgInt(Dictionary<string, byte[]> args, string key, int def)
    {
        int value;
        return TryParseInt(ArgStr(args, key, ""), out value) ? value : def;
    }

    private static bool TryParseInt(string raw, out int value)
    {
        value = 0;
        if (raw == null) return false;
        return int.TryParse(raw.Trim(), NumberStyles.Integer, CultureInfo.InvariantCulture, out value);
    }

    private static bool TryArgBool(Dictionary<string, byte[]> args, string key, bool def, out bool value)
    {
        string raw = ArgStr(args, key, "").Trim();
        if (raw.Length == 0)
        {
            value = def;
            return true;
        }
        if (raw == "1" || string.Equals(raw, "true", StringComparison.OrdinalIgnoreCase))
        {
            value = true;
            return true;
        }
        if (raw == "0" || string.Equals(raw, "false", StringComparison.OrdinalIgnoreCase))
        {
            value = false;
            return true;
        }
        value = def;
        return false;
    }

    private static void PutStr(Dictionary<string, byte[]> output, string key, string value)
    {
        output[key] = Encoding.UTF8.GetBytes(value ?? "");
    }

    private static void SetCaptureErr(Dictionary<string, byte[]> output, string code, string message, string reasonCode, Stopwatch started)
    {
        PutStr(output, "ok", "0");
        PutStr(output, "action", "capture");
        PutStr(output, "runtime", "dotnet");
        PutStr(output, "error_code", code);
        PutStr(output, "error_message", message ?? code);
        PutStr(output, "reason_code", reasonCode ?? "");
        PutStr(output, "duration_ms", ElapsedMS(started));
    }

    private static string ElapsedMS(Stopwatch started)
    {
        long elapsed = started != null ? started.ElapsedMilliseconds : 0;
        if (elapsed < 0) elapsed = 0;
        return elapsed.ToString(CultureInfo.InvariantCulture);
    }

    private static string LastErrorText()
    {
        return Marshal.GetLastWin32Error().ToString(CultureInfo.InvariantCulture);
    }

    [DllImport("user32.dll")]
    private static extern bool EnumDisplayMonitors(IntPtr hdc, IntPtr clip, MonitorEnumProc callback, IntPtr data);

    [DllImport("user32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern bool GetMonitorInfo(IntPtr monitor, ref MonitorInfoEx info);

    [DllImport("user32.dll")]
    private static extern int GetSystemMetrics(int index);

    [DllImport("user32.dll")]
    private static extern IntPtr GetDC(IntPtr window);

    [DllImport("user32.dll")]
    private static extern int ReleaseDC(IntPtr window, IntPtr dc);

    [DllImport("gdi32.dll")]
    private static extern int GetDeviceCaps(IntPtr dc, int index);

    [DllImport("gdi32.dll", SetLastError = true)]
    private static extern IntPtr CreateCompatibleDC(IntPtr dc);

    [DllImport("gdi32.dll", SetLastError = true)]
    private static extern IntPtr CreateCompatibleBitmap(IntPtr dc, int width, int height);

    [DllImport("gdi32.dll", SetLastError = true)]
    private static extern IntPtr SelectObject(IntPtr dc, IntPtr obj);

    [DllImport("gdi32.dll", SetLastError = true)]
    private static extern bool BitBlt(IntPtr dest, int x, int y, int width, int height, IntPtr source, int sourceX, int sourceY, uint rop);

    [DllImport("gdi32.dll", SetLastError = true)]
    private static extern int GetDIBits(IntPtr dc, IntPtr bitmap, uint start, uint lines, IntPtr bits, ref BitmapInfo info, uint usage);

    [DllImport("gdi32.dll")]
    private static extern bool DeleteObject(IntPtr obj);

    [DllImport("gdi32.dll")]
    private static extern bool DeleteDC(IntPtr dc);

    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern bool ProcessIdToSessionId(uint processId, out uint sessionId);

    [DllImport("user32.dll")]
    private static extern IntPtr GetProcessWindowStation();

    [DllImport("user32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern bool GetUserObjectInformation(IntPtr obj, int index, IntPtr info, int length, out int needed);

    [DllImport("user32.dll", SetLastError = true)]
    private static extern IntPtr OpenInputDesktop(uint flags, bool inherit, uint access);

    [DllImport("user32.dll")]
    private static extern bool CloseDesktop(IntPtr desktop);

    [DllImport("kernel32.dll", EntryPoint = "GetFileAttributesW", CharSet = CharSet.Unicode, SetLastError = true, ExactSpelling = true)]
    private static extern uint GetFileAttributesW(string path);

    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern bool MoveFileEx(string existing, string target, uint flags);

    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern bool FlushFileBuffers(IntPtr handle);

    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern IntPtr LoadLibrary(string name);

    [DllImport("kernel32.dll", CharSet = CharSet.Ansi, SetLastError = true)]
    private static extern IntPtr GetProcAddress(IntPtr module, string name);

    [DllImport("kernel32.dll")]
    private static extern bool FreeLibrary(IntPtr module);
}
