using System;
using System.Runtime.InteropServices;

internal static class ChainRpcNative
{
    [StructLayout(LayoutKind.Sequential)]
    internal struct CommFaultOffsets
    {
        public short CommOffset;
        public short FaultOffset;
    }

    [StructLayout(LayoutKind.Sequential)]
    internal struct RpcVersion
    {
        public ushort Major;
        public ushort Minor;
    }

    [StructLayout(LayoutKind.Sequential)]
    internal struct RpcSyntaxIdentifier
    {
        public Guid SyntaxGuid;
        public RpcVersion SyntaxVersion;
    }

    [StructLayout(LayoutKind.Sequential)]
    internal struct RpcClientInterface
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
    internal struct GenericBindingRoutinePair
    {
        public IntPtr Bind;
        public IntPtr Unbind;
    }

    [StructLayout(LayoutKind.Sequential)]
    internal struct MidlStubDesc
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

    [DllImport("rpcrt4.dll", EntryPoint = "RpcStringBindingComposeW", CharSet = CharSet.Unicode)]
    internal static extern int RpcStringBindingCompose(string objectUuid, string protocol, string networkAddress, string endpoint, string options, out IntPtr bindingString);

    [DllImport("rpcrt4.dll", EntryPoint = "RpcBindingFromStringBindingW", CharSet = CharSet.Unicode)]
    internal static extern int RpcBindingFromStringBinding(string bindingString, out IntPtr binding);

    [DllImport("rpcrt4.dll")]
    internal static extern int RpcBindingFree(ref IntPtr binding);

    [DllImport("rpcrt4.dll", EntryPoint = "RpcStringFreeW", CharSet = CharSet.Unicode)]
    internal static extern int RpcStringFree(ref IntPtr value);

    [DllImport("rpcrt4.dll", EntryPoint = "RpcBindingSetAuthInfoW", CharSet = CharSet.Unicode)]
    internal static extern int RpcBindingSetAuthInfo(IntPtr binding, string serverPrincipal, uint authLevel, uint authService, IntPtr identity, uint authzService);

    [DllImport("rpcrt4.dll")]
    internal static extern int RpcBindingSetOption(IntPtr binding, uint option, IntPtr value);

    [DllImport("rpcrt4.dll", EntryPoint = "NdrClientCall2", CallingConvention = CallingConvention.Cdecl, CharSet = CharSet.Unicode)]
    internal static extern IntPtr NdrClientCall2X86(IntPtr stub, IntPtr format, IntPtr args);
}

internal abstract class ChainRpcStub : IDisposable
{
    private readonly byte[] _procFormat;
    private readonly byte[] _typeFormat;
    private readonly string _pipeName;
    private readonly Guid _interfaceId;
    private readonly bool _bindingRoutines;
    private readonly bool _includeInterfaceUuid;
    private readonly bool _setAuthInfo;
    private readonly int _rpcTimeoutMs;
    private readonly AllocateMemory _allocate;
    private readonly FreeMemory _free;
    private readonly BindMemory _bind;
    private readonly UnbindMemory _unbind;
    private GCHandle _procPin;
    private GCHandle _typePin;
    private GCHandle _interfacePin;
    private GCHandle _faultPin;
    private GCHandle _bindingPin;
    private GCHandle _stubPin;
    private bool _disposed;

    internal delegate IntPtr AllocateMemory(int size);
    internal delegate void FreeMemory(IntPtr memory);
    internal delegate IntPtr BindMemory(IntPtr server);
    internal delegate void UnbindMemory(IntPtr server, IntPtr binding);

    protected ChainRpcStub(Guid interfaceId, byte[] procFormat, byte[] typeFormat, string pipeName, bool bindingRoutines, bool includeInterfaceUuid, bool setAuthInfo, int rpcTimeoutMs)
    {
        _interfaceId = interfaceId;
        _procFormat = procFormat;
        _typeFormat = typeFormat;
        _pipeName = pipeName;
        _bindingRoutines = bindingRoutines;
        _includeInterfaceUuid = includeInterfaceUuid;
        _setAuthInfo = setAuthInfo;
        _rpcTimeoutMs = rpcTimeoutMs;
        _allocate = Allocate;
        _free = Free;
        _bind = Bind;
        _unbind = Unbind;
        Initialize();
    }

    private static IntPtr Allocate(int size)
    {
        return Marshal.AllocHGlobal(size);
    }

    private static void Free(IntPtr memory)
    {
        Marshal.FreeHGlobal(memory);
    }

    private void Initialize()
    {
        _procPin = GCHandle.Alloc(_procFormat, GCHandleType.Pinned);
        _typePin = GCHandle.Alloc(_typeFormat, GCHandleType.Pinned);
        ChainRpcNative.CommFaultOffsets offsets = new ChainRpcNative.CommFaultOffsets();
        offsets.CommOffset = -1;
        offsets.FaultOffset = -1;
        _faultPin = GCHandle.Alloc(offsets, GCHandleType.Pinned);

        ChainRpcNative.RpcClientInterface client = new ChainRpcNative.RpcClientInterface();
        client.Length = (uint)Marshal.SizeOf(typeof(ChainRpcNative.RpcClientInterface));
        client.InterfaceId.SyntaxGuid = _interfaceId;
        client.InterfaceId.SyntaxVersion.Major = 1;
        client.InterfaceId.SyntaxVersion.Minor = 0;
        client.TransferSyntax.SyntaxGuid = new Guid(0x8A885D04u, 0x1CEB, 0x11C9, 0x9F, 0xE8, 0x08, 0x00, 0x2B, 0x10, 0x48, 0x60);
        client.TransferSyntax.SyntaxVersion.Major = 2;
        client.TransferSyntax.SyntaxVersion.Minor = 0;
        _interfacePin = GCHandle.Alloc(client, GCHandleType.Pinned);

        IntPtr bindings = IntPtr.Zero;
        if (_bindingRoutines)
        {
            ChainRpcNative.GenericBindingRoutinePair pair = new ChainRpcNative.GenericBindingRoutinePair();
            pair.Bind = Marshal.GetFunctionPointerForDelegate(_bind);
            pair.Unbind = Marshal.GetFunctionPointerForDelegate(_unbind);
            _bindingPin = GCHandle.Alloc(pair, GCHandleType.Pinned);
            bindings = _bindingPin.AddrOfPinnedObject();
        }

        ChainRpcNative.MidlStubDesc descriptor = new ChainRpcNative.MidlStubDesc();
        descriptor.RpcInterfaceInformation = _interfacePin.AddrOfPinnedObject();
        descriptor.Allocate = Marshal.GetFunctionPointerForDelegate(_allocate);
        descriptor.Free = Marshal.GetFunctionPointerForDelegate(_free);
        descriptor.GenericBindingRoutinePairs = bindings;
        descriptor.FormatTypes = _typePin.AddrOfPinnedObject();
        descriptor.CheckBounds = 1;
        descriptor.Version = 0x50002u;
        descriptor.MidlVersion = _bindingRoutines ? 0x8000253 : 0x801026E;
        descriptor.CommFaultOffsets = _faultPin.AddrOfPinnedObject();
        descriptor.Flags = new IntPtr(1);
        _stubPin = GCHandle.Alloc(descriptor, GCHandleType.Pinned);
    }

    protected IntPtr Stub
    {
        get { return _stubPin.AddrOfPinnedObject(); }
    }

    protected IntPtr ProcFormat(int offset)
    {
        return Marshal.UnsafeAddrOfPinnedArrayElement(_procFormat, offset);
    }

    protected IntPtr CallX86(int offset, params IntPtr[] args)
    {
        GCHandle pin = GCHandle.Alloc(args, GCHandleType.Pinned);
        try
        {
            return ChainRpcNative.NdrClientCall2X86(Stub, ProcFormat(offset), pin.AddrOfPinnedObject());
        }
        finally
        {
            pin.Free();
        }
    }

    protected bool TryBind(out IntPtr binding, out int error)
    {
        return TryBind("localhost", out binding, out error);
    }

    protected bool TryBind(string networkAddress, out IntPtr binding, out int error)
    {
        binding = IntPtr.Zero;
        error = 0;
        IntPtr bindingString = IntPtr.Zero;
        string objectUuid = _includeInterfaceUuid ? _interfaceId.ToString("D") : null;
        string server = string.IsNullOrEmpty(networkAddress) ? "localhost" : networkAddress;
        int status = ChainRpcNative.RpcStringBindingCompose(objectUuid, "ncacn_np", server, _pipeName, null, out bindingString);
        if (status != 0)
        {
            error = status;
            return false;
        }
        try
        {
            status = ChainRpcNative.RpcBindingFromStringBinding(Marshal.PtrToStringUni(bindingString), out binding);
            if (status != 0)
            {
                error = status;
                return false;
            }
            if (_setAuthInfo)
            {
                status = ChainRpcNative.RpcBindingSetAuthInfo(binding, server, 6, 9, IntPtr.Zero, 16);
                if (status != 0)
                {
                    FreeBinding(ref binding);
                    error = status;
                    return false;
                }
            }
            ChainRpcNative.RpcBindingSetOption(binding, 12, new IntPtr(_rpcTimeoutMs));
            return true;
        }
        finally
        {
            if (bindingString != IntPtr.Zero) ChainRpcNative.RpcStringFree(ref bindingString);
        }
    }

    protected static void FreeBinding(ref IntPtr binding)
    {
        if (binding != IntPtr.Zero)
        {
            ChainRpcNative.RpcBindingFree(ref binding);
            binding = IntPtr.Zero;
        }
    }

    private IntPtr Bind(IntPtr server)
    {
        IntPtr binding;
        int error;
        string networkAddress = server == IntPtr.Zero ? "" : (Marshal.PtrToStringUni(server) ?? "");
        return TryBind(networkAddress, out binding, out error) ? binding : IntPtr.Zero;
    }

    private void Unbind(IntPtr server, IntPtr binding)
    {
        FreeBinding(ref binding);
    }

    public void Dispose()
    {
        if (_disposed) return;
        _disposed = true;
        if (_stubPin.IsAllocated) _stubPin.Free();
        if (_bindingPin.IsAllocated) _bindingPin.Free();
        if (_interfacePin.IsAllocated) _interfacePin.Free();
        if (_faultPin.IsAllocated) _faultPin.Free();
        if (_typePin.IsAllocated) _typePin.Free();
        if (_procPin.IsAllocated) _procPin.Free();
        GC.KeepAlive(_allocate);
        GC.KeepAlive(_free);
        GC.KeepAlive(_bind);
        GC.KeepAlive(_unbind);
    }
}
