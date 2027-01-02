using System;
using System.Runtime.InteropServices;
using System.Text;
using System.Threading;

internal sealed class ChainPipe : IDisposable
{
    private IntPtr _pipe = new IntPtr(-1);
    private IntPtr _event = IntPtr.Zero;
    private IntPtr _overlapped = IntPtr.Zero;
    private bool _connected;
    private bool _connectPending;

    internal ChainPipe(string name, string[] additionalAllowedSids)
    {
        string sid = ChainNative.CurrentUserSid();
        if (sid.Length == 0) throw new InvalidOperationException("current user SID unavailable");
        StringBuilder sddl = new StringBuilder();
        sddl.Append("D:P(A;;GA;;;SY)(A;;GA;;;");
        sddl.Append(sid);
        sddl.Append(")");
        if (additionalAllowedSids != null)
        {
            for (int i = 0; i < additionalAllowedSids.Length; i++)
            {
                string allowedSid = additionalAllowedSids[i];
                if (string.IsNullOrEmpty(allowedSid) || allowedSid == sid || allowedSid == "S-1-5-18") continue;
                sddl.Append("(A;;GA;;;");
                sddl.Append(allowedSid);
                sddl.Append(")");
            }
        }
        IntPtr descriptor;
        uint descriptorSize;
        if (!ChainNative.ConvertStringSecurityDescriptorToSecurityDescriptorW(sddl.ToString(), 1, out descriptor, out descriptorSize))
            throw new InvalidOperationException("create pipe DACL failed");
        try
        {
            ChainNative.SecurityAttributes attributes = new ChainNative.SecurityAttributes();
            attributes.Length = Marshal.SizeOf(typeof(ChainNative.SecurityAttributes));
            attributes.SecurityDescriptor = descriptor;
            attributes.InheritHandle = 0;
            _pipe = ChainNative.CreateNamedPipe(name, 0x00000003 | 0x40000000, 0, 1, 4096, 4096, 0, ref attributes);
            if (_pipe == new IntPtr(-1) || _pipe == IntPtr.Zero)
                throw new InvalidOperationException("create named pipe failed: " + Marshal.GetLastWin32Error());
        }
        finally
        {
            ChainNative.LocalFree(descriptor);
        }

        _event = ChainNative.CreateEvent(IntPtr.Zero, true, false, null);
        if (_event == IntPtr.Zero) throw new InvalidOperationException("create pipe event failed");
        _overlapped = Marshal.AllocHGlobal(Marshal.SizeOf(typeof(ChainNative.Overlapped)));
        ChainNative.Overlapped overlapped = new ChainNative.Overlapped();
        overlapped.Event = _event;
        Marshal.StructureToPtr(overlapped, _overlapped, false);
    }

    internal void BeginConnect()
    {
        if (!ChainNative.ConnectNamedPipe(_pipe, _overlapped))
        {
            int error = Marshal.GetLastWin32Error();
            if (error == (int)ChainNative.ErrorPipeConnected)
            {
                _connected = true;
                _connectPending = false;
                ChainNative.SetEvent(_event);
                return;
            }
            if (error != (int)ChainNative.ErrorIoPending)
                throw new InvalidOperationException("connect named pipe failed: " + error);
            _connectPending = true;
            return;
        }
        _connected = true;
        _connectPending = false;
        ChainNative.SetEvent(_event);
    }

    internal bool WaitForClient(int timeoutMs)
    {
        if (_connected) return true;
        if (!_connectPending) return false;
        uint wait = ChainNative.WaitForSingleObject(_event, (uint)Math.Max(0, timeoutMs));
        if (wait != ChainNative.WaitObject0) return false;
        uint transferred;
        if (!ChainNative.GetOverlappedResult(_pipe, _overlapped, out transferred, false))
        {
            int error = Marshal.GetLastWin32Error();
            _connectPending = false;
            if (error != (int)ChainNative.ErrorPipeConnected) return false;
        }
        _connectPending = false;
        _connected = true;
        return true;
    }

    internal IntPtr ImpersonateAndDuplicatePrimary()
    {
        if (!_connected) return IntPtr.Zero;
        if (!ChainNative.ImpersonateNamedPipeClient(_pipe)) return IntPtr.Zero;
        try
        {
            return ChainNative.DuplicateThreadTokenToPrimary();
        }
        finally
        {
            ChainNative.RevertToSelf();
        }
    }

    public void Dispose()
    {
        IntPtr pipe = _pipe;
        IntPtr evt = _event;
        IntPtr overlapped = _overlapped;
        bool pending = _connectPending;
        _pipe = new IntPtr(-1);
        _event = IntPtr.Zero;
        _overlapped = IntPtr.Zero;
        _connected = false;
        _connectPending = false;
        if (pipe == IntPtr.Zero || pipe == new IntPtr(-1))
        {
            if (evt != IntPtr.Zero) ChainNative.CloseHandle(evt);
            if (overlapped != IntPtr.Zero) Marshal.FreeHGlobal(overlapped);
            return;
        }
        if (pending && overlapped != IntPtr.Zero && evt != IntPtr.Zero)
        {
            ChainNative.CancelIoEx(pipe, overlapped);
            if (ChainNative.WaitForSingleObject(evt, 2000) == ChainNative.WaitObject0)
            {
                uint transferred;
                ChainNative.GetOverlappedResult(pipe, overlapped, out transferred, false);
                ChainNative.CloseHandle(pipe);
                ChainNative.CloseHandle(evt);
                Marshal.FreeHGlobal(overlapped);
                return;
            }
        }
        ChainNative.CloseHandle(pipe);
        if (pending && overlapped != IntPtr.Zero && evt != IntPtr.Zero)
        {
            if (ChainNative.WaitForSingleObject(evt, 2000) == ChainNative.WaitObject0)
            {
                ChainNative.CloseHandle(evt);
                Marshal.FreeHGlobal(overlapped);
                return;
            }
            Thread reaper = new Thread(delegate(object state)
            {
                object[] parts = (object[])state;
                IntPtr delayedEvent = (IntPtr)parts[0];
                IntPtr delayedOverlapped = (IntPtr)parts[1];
                ChainNative.WaitForSingleObject(delayedEvent, 5000);
                ChainNative.CloseHandle(delayedEvent);
                Marshal.FreeHGlobal(delayedOverlapped);
            });
            reaper.IsBackground = true;
            reaper.Start(new object[] { evt, overlapped });
            return;
        }
        if (evt != IntPtr.Zero) ChainNative.CloseHandle(evt);
        if (overlapped != IntPtr.Zero) Marshal.FreeHGlobal(overlapped);
    }
}
