using System;
using System.Runtime.InteropServices;

internal sealed class AppxRpc : IDisposable
{
    private const uint RpcCallTimeoutOption = 12;
    private const int RpcCallTimeoutMs = 4000;

    [StructLayout(LayoutKind.Sequential)]
    private struct RpcVersion
    {
        public ushort Major;
        public ushort Minor;
    }

    [StructLayout(LayoutKind.Sequential)]
    private struct RpcSyntaxIdentifier
    {
        public Guid SyntaxGuid;
        public RpcVersion SyntaxVersion;
    }

    [StructLayout(LayoutKind.Sequential)]
    private struct RpcClientInterface
    {
        public uint Length;
        public RpcSyntaxIdentifier InterfaceId;
        public RpcSyntaxIdentifier TransferSyntax;
        public IntPtr DispatchTable;
        public uint RpcProtseqEndpointCount;
        public IntPtr RpcProtseqEndpoint;
        public IntPtr Reserved;
        public IntPtr InterpreterInfo;
        public uint Flags;
    }

    [StructLayout(LayoutKind.Sequential)]
    private struct CommFaultOffsets
    {
        public short CommOffset;
        public short FaultOffset;
    }

    [StructLayout(LayoutKind.Sequential)]
    private struct MidlStubDesc
    {
        public IntPtr RpcInterfaceInformation;
        public IntPtr Allocate;
        public IntPtr Free;
        public IntPtr AutoBindHandle;
        public IntPtr NdrRundownRoutines;
        public IntPtr GenericBindingRoutinePairs;
        public IntPtr ExprEval;
        public IntPtr XmitQuintuple;
        public IntPtr FormatTypes;
        public int CheckBounds;
        public uint Version;
        public IntPtr MallocFreeStruct;
        public int MidlVersion;
        public IntPtr CommFaultOffsets;
        public IntPtr UserMarshalQuadruple;
        public IntPtr NotifyRoutineTable;
        public IntPtr Flags;
        public IntPtr CsRoutineTables;
        public IntPtr ProxyServerInfo;
        public IntPtr ExprInfo;
    }

    [UnmanagedFunctionPointer(CallingConvention.StdCall)]
    private delegate IntPtr AllocateMemory(int size);

    [UnmanagedFunctionPointer(CallingConvention.StdCall)]
    private delegate void FreeMemory(IntPtr memory);

    [DllImport("rpcrt4.dll", EntryPoint = "RpcStringBindingComposeW", CharSet = CharSet.Unicode)]
    private static extern int RpcStringBindingCompose(
        string objectUuid,
        string protocol,
        string networkAddress,
        string endpoint,
        string options,
        out IntPtr bindingString);

    [DllImport("rpcrt4.dll", EntryPoint = "RpcBindingFromStringBindingW", CharSet = CharSet.Unicode)]
    private static extern int RpcBindingFromStringBinding(string bindingString, out IntPtr binding);

    [DllImport("rpcrt4.dll")]
    private static extern int RpcBindingFree(ref IntPtr binding);

    [DllImport("rpcrt4.dll", EntryPoint = "RpcStringFreeW", CharSet = CharSet.Unicode)]
    private static extern int RpcStringFree(ref IntPtr value);

    [DllImport("rpcrt4.dll")]
    private static extern int RpcBindingSetOption(IntPtr binding, uint option, IntPtr value);

    [DllImport("rpcrt4.dll")]
    private static extern int RpcEpResolveBinding(IntPtr binding, ref RpcClientInterface interfaceSpec);

    [DllImport("rpcrt4.dll", EntryPoint = "NdrClientCall2", CallingConvention = CallingConvention.Cdecl, CharSet = CharSet.Unicode)]
    private static extern IntPtr InvokeX64(IntPtr stub, IntPtr format, string path, out IntPtr output);

    private readonly Guid _interfaceId;
    private readonly byte[] _procFormat;
    private readonly byte[] _typeFormat;
    private readonly int _checkBounds;
    private readonly uint _version;
    private readonly int _midlVersion;
    private readonly IntPtr _flags;
    private readonly AllocateMemory _allocate;
    private readonly FreeMemory _free;
    private readonly IntPtr[] _bindingSlot;
    private readonly GCHandle _procPin;
    private readonly GCHandle _typePin;
    private readonly GCHandle _faultPin;
    private readonly GCHandle _interfacePin;
    private GCHandle _bindingSlotPin;
    private GCHandle _stubPin;
    private IntPtr _binding;
    private bool _disposed;

    internal AppxRpc(Guid interfaceId, AppxProcedure procedure)
    {
        _interfaceId = interfaceId;
        _procFormat = procedure.ProcedureFormat;
        _typeFormat = procedure.TypeFormat;
        _checkBounds = procedure.Stub.CheckBounds;
        _version = procedure.Stub.Version;
        _midlVersion = procedure.Stub.MidlVersion;
        _flags = new IntPtr(unchecked((long)procedure.Stub.Flags));
        _allocate = Allocate;
        _free = Free;
        _procPin = GCHandle.Alloc(_procFormat, GCHandleType.Pinned);
        _typePin = GCHandle.Alloc(_typeFormat, GCHandleType.Pinned);

        CommFaultOffsets offsets = new CommFaultOffsets();
        offsets.CommOffset = -1;
        offsets.FaultOffset = -1;
        _faultPin = GCHandle.Alloc(offsets, GCHandleType.Pinned);

        RpcClientInterface client = CreateInterfaceSpec(true);
        _interfacePin = GCHandle.Alloc(client, GCHandleType.Pinned);
        _bindingSlot = new IntPtr[1];
    }

    internal int BindAndResolve()
    {
        if (IntPtr.Size != 8) return -1;
        IntPtr bindingString = IntPtr.Zero;
        try
        {
            int status = RpcStringBindingCompose(null, "ncalrpc", null, null, null, out bindingString);
            if (status != 0) return status;
            status = RpcBindingFromStringBinding(Marshal.PtrToStringUni(bindingString), out _binding);
            if (status != 0) return status;

            RpcClientInterface interfaceSpec = CreateInterfaceSpec(false);
            status = RpcEpResolveBinding(_binding, ref interfaceSpec);
            if (status != 0)
            {
                FreeBinding();
                return status;
            }
            RpcBindingSetOption(_binding, RpcCallTimeoutOption, new IntPtr(RpcCallTimeoutMs));

            _bindingSlot[0] = _binding;
            _bindingSlotPin = GCHandle.Alloc(_bindingSlot, GCHandleType.Pinned);

            MidlStubDesc descriptor = new MidlStubDesc();
            descriptor.RpcInterfaceInformation = _interfacePin.AddrOfPinnedObject();
            descriptor.Allocate = Marshal.GetFunctionPointerForDelegate(_allocate);
            descriptor.Free = Marshal.GetFunctionPointerForDelegate(_free);
            descriptor.AutoBindHandle = _bindingSlotPin.AddrOfPinnedObject();
            descriptor.FormatTypes = _typePin.AddrOfPinnedObject();
            descriptor.CheckBounds = _checkBounds;
            descriptor.Version = _version;
            descriptor.MidlVersion = _midlVersion;
            descriptor.CommFaultOffsets = _faultPin.AddrOfPinnedObject();
            descriptor.Flags = _flags;
            _stubPin = GCHandle.Alloc(descriptor, GCHandleType.Pinned);
            return 0;
        }
        finally
        {
            if (bindingString != IntPtr.Zero) RpcStringFree(ref bindingString);
        }
    }

    internal int Invoke(string path)
    {
        if (IntPtr.Size != 8 || !_stubPin.IsAllocated) return -1;
        IntPtr output = IntPtr.Zero;
        int status = -1;
        try
        {
            status = (int)InvokeX64(
                _stubPin.AddrOfPinnedObject(),
                Marshal.UnsafeAddrOfPinnedArrayElement(_procFormat, 0),
                path,
                out output).ToInt64();
        }
        catch (SEHException)
        {
            int code = Marshal.GetExceptionCode();
            status = code == 0 ? -1 : code;
        }
        finally
        {
            if (output != IntPtr.Zero) _free(output);
        }
        return status;
    }

    public void Dispose()
    {
        if (_disposed) return;
        _disposed = true;
        FreeBinding();
        if (_stubPin.IsAllocated) _stubPin.Free();
        if (_bindingSlotPin.IsAllocated) _bindingSlotPin.Free();
        if (_interfacePin.IsAllocated) _interfacePin.Free();
        if (_faultPin.IsAllocated) _faultPin.Free();
        if (_typePin.IsAllocated) _typePin.Free();
        if (_procPin.IsAllocated) _procPin.Free();
        GC.KeepAlive(_allocate);
        GC.KeepAlive(_free);
        GC.KeepAlive(_procFormat);
        GC.KeepAlive(_typeFormat);
        GC.KeepAlive(_bindingSlot);
    }

    private RpcClientInterface CreateInterfaceSpec(bool includeTransferSyntax)
    {
        RpcClientInterface client = new RpcClientInterface();
        client.Length = (uint)Marshal.SizeOf(typeof(RpcClientInterface));
        client.InterfaceId.SyntaxGuid = _interfaceId;
        client.InterfaceId.SyntaxVersion.Major = 1;
        client.InterfaceId.SyntaxVersion.Minor = 0;
        if (includeTransferSyntax)
        {
            client.TransferSyntax.SyntaxGuid = new Guid(
                0x8A885D04u,
                0x1CEB,
                0x11C9,
                0x9F,
                0xE8,
                0x08,
                0x00,
                0x2B,
                0x10,
                0x48,
                0x60);
            client.TransferSyntax.SyntaxVersion.Major = 2;
            client.TransferSyntax.SyntaxVersion.Minor = 0;
        }
        return client;
    }

    private void FreeBinding()
    {
        if (_binding == IntPtr.Zero) return;
        IntPtr binding = _binding;
        _binding = IntPtr.Zero;
        RpcBindingFree(ref binding);
    }

    private static IntPtr Allocate(int size)
    {
        return Marshal.AllocHGlobal(size);
    }

    private static void Free(IntPtr memory)
    {
        Marshal.FreeHGlobal(memory);
    }
}
