using System;
using System.Runtime.InteropServices;
using System.Security.Principal;
using System.Text;
using System.Threading;

internal static class ChainNative
{
    internal const uint TokenAssignPrimary = 0x0001;
    internal const uint TokenDuplicate = 0x0002;
    internal const uint TokenImpersonate = 0x0004;
    internal const uint TokenQuery = 0x0008;
    internal const uint TokenAdjustPrivileges = 0x0020;
    internal const uint TokenAllAccess = 983040u | 511u;
    internal const uint SecurityImpersonation = 2;
    internal const uint TokenPrimary = 1;
    internal const uint SePrivilegeEnabled = 0x00000002;
    internal const uint ErrorInsufficientBuffer = 122;
    internal const uint ErrorPipeConnected = 535;
    internal const uint ErrorIoPending = 997;
    internal const uint WaitObject0 = 0;
    internal const uint WaitTimeout = 0x102;
    internal const int TokenUserClass = 1;
    internal const int TokenTypeClass = 8;
    internal const string SystemSid = "S-1-5-18";

    [StructLayout(LayoutKind.Sequential)]
    internal struct SecurityAttributes
    {
        public int Length;
        public IntPtr SecurityDescriptor;
        public int InheritHandle;
    }

    [StructLayout(LayoutKind.Sequential)]
    internal struct Overlapped
    {
        public IntPtr Internal;
        public IntPtr InternalHigh;
        public int Offset;
        public int OffsetHigh;
        public IntPtr Event;
    }

    [StructLayout(LayoutKind.Sequential)]
    internal struct Luid
    {
        public uint LowPart;
        public int HighPart;
    }

    [StructLayout(LayoutKind.Sequential)]
    internal struct LuidAndAttributes
    {
        public Luid Luid;
        public uint Attributes;
    }

    [StructLayout(LayoutKind.Sequential)]
    internal struct TokenPrivileges
    {
        public uint PrivilegeCount;
        public LuidAndAttributes Privilege;
    }

    [StructLayout(LayoutKind.Sequential)]
    internal struct SidAndAttributes
    {
        public IntPtr Sid;
        public uint Attributes;
    }

    [StructLayout(LayoutKind.Sequential)]
    internal struct TokenUser
    {
        public SidAndAttributes User;
    }

    [StructLayout(LayoutKind.Sequential)]
    internal struct ServiceStatusProcess
    {
        public uint ServiceType;
        public uint CurrentState;
        public uint ControlsAccepted;
        public uint Win32ExitCode;
        public uint ServiceSpecificExitCode;
        public uint CheckPoint;
        public uint WaitHint;
        public uint ProcessId;
        public uint ServiceFlags;
    }

    [StructLayout(LayoutKind.Sequential, CharSet = CharSet.Unicode)]
    internal struct OsVersionInfo
    {
        public int Size;
        public int MajorVersion;
        public int MinorVersion;
        public int BuildNumber;
        public int PlatformId;
        [MarshalAs(UnmanagedType.ByValTStr, SizeConst = 128)]
        public string CsdVersion;
        public ushort ServicePackMajor;
        public ushort ServicePackMinor;
        public ushort SuiteMask;
        public byte ProductType;
        public byte Reserved;
    }

    [DllImport("kernel32.dll", SetLastError = true)]
    internal static extern IntPtr GetCurrentProcess();

    [DllImport("kernel32.dll")]
    internal static extern void SetLastError(uint errorCode);

    [DllImport("kernel32.dll", SetLastError = true)]
    internal static extern IntPtr GetCurrentThread();

    [DllImport("kernel32.dll", SetLastError = true)]
    internal static extern bool CloseHandle(IntPtr handle);

    [DllImport("advapi32.dll", SetLastError = true)]
    internal static extern bool OpenProcessToken(IntPtr process, uint access, out IntPtr token);

    [DllImport("advapi32.dll", SetLastError = true)]
    internal static extern bool OpenThreadToken(IntPtr thread, uint access, bool openAsSelf, out IntPtr token);

    [DllImport("advapi32.dll", SetLastError = true)]
    internal static extern bool DuplicateTokenEx(IntPtr existingToken, uint access, IntPtr attributes, uint impersonationLevel, uint tokenType, out IntPtr newToken);

    [DllImport("advapi32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
    internal static extern bool LookupPrivilegeValue(string system, string name, out Luid luid);

    [DllImport("advapi32.dll", SetLastError = true)]
    internal static extern bool AdjustTokenPrivileges(IntPtr token, bool disableAll, ref TokenPrivileges newState, int bufferLength, IntPtr previousState, IntPtr returnLength);

    [DllImport("advapi32.dll", SetLastError = true)]
    internal static extern bool GetTokenInformation(IntPtr token, int informationClass, IntPtr information, int length, out int returnLength);

    [DllImport("advapi32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
    internal static extern bool ConvertSidToStringSid(IntPtr sid, out IntPtr stringSid);

    [DllImport("advapi32.dll", SetLastError = true)]
    internal static extern bool ImpersonateNamedPipeClient(IntPtr pipe);

    [DllImport("advapi32.dll", SetLastError = true)]
    internal static extern bool RevertToSelf();

    [DllImport("kernel32.dll", SetLastError = true)]
    internal static extern IntPtr LocalFree(IntPtr memory);

    [DllImport("kernel32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
    internal static extern IntPtr CreateNamedPipe(string name, int openMode, int pipeMode, int maxInstances, int outBufferSize, int inBufferSize, int defaultTimeout, ref SecurityAttributes attributes);

    [DllImport("kernel32.dll", SetLastError = true)]
    internal static extern bool ConnectNamedPipe(IntPtr pipe, IntPtr overlapped);

    [DllImport("kernel32.dll", SetLastError = true)]
    internal static extern bool GetOverlappedResult(IntPtr handle, IntPtr overlapped, out uint transferred, bool wait);

    [DllImport("kernel32.dll", SetLastError = true)]
    internal static extern bool CancelIoEx(IntPtr handle, IntPtr overlapped);

    [DllImport("kernel32.dll", SetLastError = true)]
    internal static extern IntPtr CreateEvent(IntPtr attributes, bool manualReset, bool initialState, string name);

    [DllImport("kernel32.dll", SetLastError = true)]
    internal static extern uint WaitForSingleObject(IntPtr handle, uint milliseconds);

    [DllImport("kernel32.dll", SetLastError = true)]
    internal static extern bool SetEvent(IntPtr handle);

    [DllImport("kernel32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
    internal static extern IntPtr CreateFile(string name, uint access, uint shareMode, IntPtr attributes, uint creation, uint flags, IntPtr template);

    [DllImport("advapi32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
    internal static extern IntPtr OpenSCManager(string machine, string database, uint access);

    [DllImport("advapi32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
    internal static extern IntPtr OpenService(IntPtr manager, string name, uint access);

    [DllImport("advapi32.dll", SetLastError = true)]
    internal static extern bool QueryServiceStatusEx(IntPtr service, int infoLevel, out ServiceStatusProcess status, int size, out int needed);

    [DllImport("advapi32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
    internal static extern bool StartService(IntPtr service, int argumentCount, IntPtr arguments);

    [DllImport("advapi32.dll", SetLastError = true)]
    internal static extern bool CloseServiceHandle(IntPtr handle);

    [DllImport("advapi32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
    internal static extern bool ConvertStringSecurityDescriptorToSecurityDescriptorW(string sddl, uint revision, out IntPtr descriptor, out uint size);

    [DllImport("ntdll.dll")]
    internal static extern int RtlGetVersion(ref OsVersionInfo versionInfo);

    internal static bool EnablePrivilege(string name)
    {
        IntPtr token = IntPtr.Zero;
        try
        {
            if (!OpenProcessToken(GetCurrentProcess(), TokenAdjustPrivileges | TokenQuery, out token)) return false;
            Luid luid;
            if (!LookupPrivilegeValue(null, name, out luid)) return false;
            TokenPrivileges privileges = new TokenPrivileges();
            privileges.PrivilegeCount = 1;
            privileges.Privilege.Luid = luid;
            privileges.Privilege.Attributes = SePrivilegeEnabled;
            SetLastError(0);
            bool ok = AdjustTokenPrivileges(token, false, ref privileges, Marshal.SizeOf(typeof(TokenPrivileges)), IntPtr.Zero, IntPtr.Zero);
            return ok && Marshal.GetLastWin32Error() == 0;
        }
        finally
        {
            if (token != IntPtr.Zero) CloseHandle(token);
        }
    }

    internal static IntPtr DuplicateThreadTokenToPrimary()
    {
        IntPtr threadToken = IntPtr.Zero;
        IntPtr primary = IntPtr.Zero;
        if (!OpenThreadToken(GetCurrentThread(), TokenAllAccess, true, out threadToken)) return IntPtr.Zero;
        try
        {
            if (!DuplicateTokenEx(threadToken, TokenAllAccess, IntPtr.Zero, SecurityImpersonation, TokenPrimary, out primary)) return IntPtr.Zero;
            return primary;
        }
        finally
        {
            if (threadToken != IntPtr.Zero) CloseHandle(threadToken);
        }
    }

    internal static int GetTokenType(IntPtr token)
    {
        int needed;
        IntPtr buffer = Marshal.AllocHGlobal(4);
        try
        {
            if (!GetTokenInformation(token, TokenTypeClass, buffer, 4, out needed)) return -1;
            return Marshal.ReadInt32(buffer);
        }
        finally
        {
            Marshal.FreeHGlobal(buffer);
        }
    }

    internal static string GetTokenUserSid(IntPtr token)
    {
        int needed;
        GetTokenInformation(token, TokenUserClass, IntPtr.Zero, 0, out needed);
        if (needed <= 0) return "";
        IntPtr buffer = Marshal.AllocHGlobal(needed);
        try
        {
            if (!GetTokenInformation(token, TokenUserClass, buffer, needed, out needed)) return "";
            TokenUser user = (TokenUser)Marshal.PtrToStructure(buffer, typeof(TokenUser));
            IntPtr sidText;
            if (!ConvertSidToStringSid(user.User.Sid, out sidText)) return "";
            try
            {
                return Marshal.PtrToStringUni(sidText) ?? "";
            }
            finally
            {
                LocalFree(sidText);
            }
        }
        finally
        {
            Marshal.FreeHGlobal(buffer);
        }
    }

    internal static bool IsSystemPrimaryToken(IntPtr token, out string sid)
    {
        sid = "";
        if (token == IntPtr.Zero || token == new IntPtr(-1)) return false;
        if (GetTokenType(token) != (int)TokenPrimary) return false;
        sid = GetTokenUserSid(token);
        return IsSystemUserSid(sid);
    }

    internal static bool IsSystemUserSid(string sid)
    {
        return string.Equals(sid, SystemSid, StringComparison.Ordinal);
    }

    internal static string CurrentUserSid()
    {
        using (WindowsIdentity identity = WindowsIdentity.GetCurrent())
        {
            if (identity.User == null) return "";
            return identity.User.Value;
        }
    }

    internal static int WindowsBuildNumber()
    {
        OsVersionInfo info = new OsVersionInfo();
        info.Size = Marshal.SizeOf(typeof(OsVersionInfo));
        int status = RtlGetVersion(ref info);
        return status == 0 ? info.BuildNumber : 0;
    }

    internal static bool IsSpoolerRunning()
    {
        return IsServiceRunning("Spooler");
    }

    internal static bool IsServiceRunning(string serviceName)
    {
        if (string.IsNullOrEmpty(serviceName)) return false;
        IntPtr manager = OpenSCManager(null, null, 0x0001);
        if (manager == IntPtr.Zero) return false;
        IntPtr service = IntPtr.Zero;
        try
        {
            service = OpenService(manager, serviceName, 0x0004);
            if (service == IntPtr.Zero) return false;
            ServiceStatusProcess status;
            int needed;
            if (!QueryServiceStatusEx(service, 0, out status, Marshal.SizeOf(typeof(ServiceStatusProcess)), out needed)) return false;
            return status.CurrentState == 4;
        }
        finally
        {
            if (service != IntPtr.Zero) CloseServiceHandle(service);
            CloseServiceHandle(manager);
        }
    }

    internal static bool EnsureServiceRunning(string serviceName, int timeoutMs, out string error)
    {
        error = "";
        if (string.IsNullOrEmpty(serviceName))
        {
            error = "service name is empty";
            return false;
        }
        IntPtr manager = OpenSCManager(null, null, 0x0001);
        if (manager == IntPtr.Zero)
        {
            error = "OpenSCManager failed with Win32 error " + Marshal.GetLastWin32Error();
            return false;
        }
        IntPtr service = IntPtr.Zero;
        try
        {
            service = OpenService(manager, serviceName, 0x0004 | 0x0010);
            if (service == IntPtr.Zero)
            {
                error = "OpenService(" + serviceName + ") failed with Win32 error " + Marshal.GetLastWin32Error();
                return false;
            }
            ServiceStatusProcess status;
            int needed;
            if (!QueryServiceStatusEx(service, 0, out status, Marshal.SizeOf(typeof(ServiceStatusProcess)), out needed))
            {
                error = "QueryServiceStatusEx(" + serviceName + ") failed with Win32 error " + Marshal.GetLastWin32Error();
                return false;
            }
            if (status.CurrentState == 4) return true;
            if (!StartService(service, 0, IntPtr.Zero))
            {
                int startError = Marshal.GetLastWin32Error();
                if (startError != 1056)
                {
                    error = "StartService(" + serviceName + ") failed with Win32 error " + startError;
                    return false;
                }
            }
            int waitMs = Math.Max(0, timeoutMs);
            DateTime deadline = DateTime.UtcNow.AddMilliseconds(waitMs);
            while (true)
            {
                if (!QueryServiceStatusEx(service, 0, out status, Marshal.SizeOf(typeof(ServiceStatusProcess)), out needed))
                {
                    error = "QueryServiceStatusEx(" + serviceName + ") failed with Win32 error " + Marshal.GetLastWin32Error();
                    return false;
                }
                if (status.CurrentState == 4) return true;
                if (DateTime.UtcNow >= deadline)
                {
                    error = serviceName + " did not reach Running within " + waitMs + " ms (state " + status.CurrentState + ")";
                    return false;
                }
                Thread.Sleep(100);
            }
        }
        finally
        {
            if (service != IntPtr.Zero) CloseServiceHandle(service);
            CloseServiceHandle(manager);
        }
    }
}
