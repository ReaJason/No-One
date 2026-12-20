using System;
using System.IO;

internal sealed class AppxProcedure
{
    internal readonly int ProcedureNumber;
    internal readonly byte[] ProcedureFormat;
    internal readonly byte[] TypeFormat;
    internal readonly AppxStub Stub;

    internal AppxProcedure(int procedureNumber, byte[] procedureFormat, byte[] typeFormat, AppxStub stub)
    {
        ProcedureNumber = procedureNumber;
        ProcedureFormat = procedureFormat;
        TypeFormat = typeFormat;
        Stub = stub;
    }
}

internal sealed class AppxStub
{
    internal readonly int CheckBounds;
    internal readonly uint Version;
    internal readonly int MidlVersion;
    internal readonly ulong Flags;

    internal AppxStub(int checkBounds, uint version, int midlVersion, ulong flags)
    {
        CheckBounds = checkBounds;
        Version = version;
        MidlVersion = midlVersion;
        Flags = flags;
    }
}

internal sealed class AppxDiscovery
{
    internal readonly AppxProcedure Procedure;
    internal readonly string ErrorCode;
    internal readonly string ErrorMessage;

    private AppxDiscovery(AppxProcedure procedure, string errorCode, string errorMessage)
    {
        Procedure = procedure;
        ErrorCode = errorCode;
        ErrorMessage = errorMessage;
    }

    internal bool Found
    {
        get { return Procedure != null; }
    }

    internal static AppxDiscovery Success(AppxProcedure procedure)
    {
        return new AppxDiscovery(procedure, "", "");
    }

    internal static AppxDiscovery Unsupported(string message)
    {
        return new AppxDiscovery(null, AppxCatalog.UnsupportedBuildCode, message);
    }

    internal static AppxDiscovery Unavailable(string message)
    {
        return new AppxDiscovery(null, AppxCatalog.RpcUnavailableCode, message);
    }
}

internal static class AppxCatalog
{
    internal const string UnsupportedBuildCode = "appx_unsupported_build";
    internal const string RpcUnavailableCode = "appx_rpc_unavailable";

    private const string DeploymentServerDll = "AppXDeploymentServer.dll";
    private const int ProcedureFormatLimit = 1024;
    private const int TypeFormatLimit = 4 * 1024 * 1024;
    private const uint DispatchCountLimit = 4096;
    private const uint SyntaxCountLimit = 16;

    private static readonly byte[] InterfaceGuid = new Guid("ae2dc901-312d-41df-8b79-e835e63db874").ToByteArray();
    private static readonly byte[] Ndr32Guid = new Guid("8a885d04-1ceb-11c9-9fe8-08002b104860").ToByteArray();

    internal static AppxDiscovery Discover()
    {
        try
        {
            string systemDirectory = Environment.SystemDirectory;
            if (String.IsNullOrEmpty(systemDirectory))
            {
                return AppxDiscovery.Unavailable("Windows system directory is unavailable");
            }
            string path = Path.Combine(systemDirectory, DeploymentServerDll);
            return DiscoverFromImage(File.ReadAllBytes(path));
        }
        catch (Exception exception)
        {
            return AppxDiscovery.Unavailable(DeploymentServerDll + " metadata is unavailable: " + exception.Message);
        }
    }

    internal static AppxDiscovery DiscoverFromImage(byte[] image)
    {
        PeImage pe;
        if (!PeImage.TryParse(image, out pe))
        {
            return AppxDiscovery.Unavailable(DeploymentServerDll + " is not a valid PE32+ image");
        }

        bool sawInterface = false;
        int searchOffset = 0;
        while (true)
        {
            int guidOffset = FindBytes(image, InterfaceGuid, searchOffset);
            if (guidOffset < 0) break;
            searchOffset = guidOffset + InterfaceGuid.Length;
            int guidRva = pe.FileOffsetToRva(guidOffset);
            if (guidRva < 4) continue;
            int interfaceRva = guidRva - 4;
            if (pe.ReadRvaU32(interfaceRva) != 0x60) continue;
            if (pe.ReadRvaU16(interfaceRva + 20) != 1 || pe.ReadRvaU16(interfaceRva + 22) != 0) continue;
            sawInterface = true;

            ServerMetadata metadata;
            if (!TryReadServerMetadata(pe, interfaceRva, out metadata)) continue;
            byte[] typeFormat = pe.ReadRvaBytes(metadata.FormatTypesRva, TypeFormatLimit);
            if (typeFormat.Length == 0) continue;

            AppxProcedure procedure;
            if (TryFindProcedure(pe, metadata, typeFormat, out procedure))
            {
                return AppxDiscovery.Success(procedure);
            }
        }

        if (!sawInterface)
        {
            return AppxDiscovery.Unsupported(DeploymentServerDll + " does not contain the AppX RPC interface");
        }
        return AppxDiscovery.Unsupported(DeploymentServerDll + " does not expose a compatible AppX RPC procedure");
    }

    private static bool TryReadServerMetadata(PeImage pe, int interfaceRva, out ServerMetadata metadata)
    {
        metadata = null;
        ulong interpreterPointer = pe.ReadRvaU64(interfaceRva + 80);
        if (interpreterPointer == 0) return false;
        int interpreterRva = pe.NormalizePointer(interpreterPointer);
        if (interpreterRva < 0) return false;
        ulong stubDescPointer = pe.ReadRvaU64(interpreterRva);
        if (stubDescPointer == 0) return false;
        int stubDescRva = pe.NormalizePointer(stubDescPointer);
        if (stubDescRva < 0) return false;

        int dispatchTableRva = pe.NormalizePointer(pe.ReadRvaU64(interfaceRva + 48));
        if (dispatchTableRva < 0) return false;
        uint dispatchCount = pe.ReadRvaU32(dispatchTableRva);
        if (dispatchCount == 0 || dispatchCount > DispatchCountLimit) return false;
        if (!pe.HasRvaRange(stubDescRva, 152)) return false;

        ulong procStringPointer = pe.ReadRvaU64(interpreterRva + 16);
        ulong fmtOffsetPointer = pe.ReadRvaU64(interpreterRva + 24);
        ulong formatTypesPointer = 0;
        ulong transferSyntaxPointer = pe.ReadRvaU64(interpreterRva + 40);
        bool usesNdr32 = transferSyntaxPointer == 0;
        if (!usesNdr32)
        {
            int transferSyntaxRva = pe.NormalizePointer(transferSyntaxPointer);
            if (transferSyntaxRva < 0) return false;
            usesNdr32 = IsNdr32(pe.ReadRvaBytes(transferSyntaxRva, 20));
        }
        if (!usesNdr32)
        {
            ulong syntaxCount = pe.ReadRvaU64(interpreterRva + 48);
            int syntaxInfoRva = pe.NormalizePointer(pe.ReadRvaU64(interpreterRva + 56));
            if (syntaxInfoRva < 0 || syntaxCount == 0 || syntaxCount > SyntaxCountLimit) return false;
            bool foundNdr32 = false;
            for (ulong index = 0; index < syntaxCount; index++)
            {
                int entryRva = syntaxInfoRva + (int)index * 80;
                if (!pe.HasRvaRange(entryRva, 80)) return false;
                if (!IsNdr32(pe.ReadRvaBytes(entryRva, 20))) continue;
                procStringPointer = pe.ReadRvaU64(entryRva + 32);
                fmtOffsetPointer = pe.ReadRvaU64(entryRva + 40);
                formatTypesPointer = pe.ReadRvaU64(entryRva + 48);
                foundNdr32 = true;
                break;
            }
            if (!foundNdr32) return false;
        }

        if (procStringPointer == 0 || fmtOffsetPointer == 0) return false;
        if (formatTypesPointer == 0) formatTypesPointer = pe.ReadRvaU64(stubDescRva + 64);
        if (formatTypesPointer == 0) return false;
        int procStringRva = pe.NormalizePointer(procStringPointer);
        int fmtOffsetRva = pe.NormalizePointer(fmtOffsetPointer);
        int formatTypesRva = pe.NormalizePointer(formatTypesPointer);
        if (procStringRva < 0 || fmtOffsetRva < 0 || formatTypesRva < 0) return false;

        uint checkBounds = pe.ReadRvaU32(stubDescRva + 72);
        uint version = pe.ReadRvaU32(stubDescRva + 76);
        uint midlVersion = pe.ReadRvaU32(stubDescRva + 88);
        ulong flags = pe.ReadRvaU64(stubDescRva + 120);
        if (checkBounds > 1 || version == 0 || midlVersion == 0) return false;

        metadata = new ServerMetadata();
        metadata.DispatchCount = dispatchCount;
        metadata.ProcStringRva = procStringRva;
        metadata.FmtStringOffsetRva = fmtOffsetRva;
        metadata.FormatTypesRva = formatTypesRva;
        metadata.Stub = new AppxStub((int)checkBounds, version, unchecked((int)midlVersion), flags);
        return true;
    }

    private static bool TryFindProcedure(PeImage pe, ServerMetadata metadata, byte[] typeFormat, out AppxProcedure procedure)
    {
        procedure = null;
        for (uint index = 0; index < metadata.DispatchCount; index++)
        {
            int entryFileOffset = pe.RvaToFileOffset(metadata.FmtStringOffsetRva + (int)index * 2);
            if (entryFileOffset < 0) break;
            short procedureOffset = pe.ReadI16(entryFileOffset);
            if (procedureOffset < 0) continue;

            long procedureRvaValue = (long)metadata.ProcStringRva + procedureOffset;
            if (procedureRvaValue < 0 || procedureRvaValue > Int32.MaxValue) continue;
            byte[] procedureBytes = pe.ReadRvaBytes((int)procedureRvaValue, ProcedureFormatLimit);
            if (procedureBytes.Length == 0) continue;
            if (TryParseProcedure(procedureBytes, typeFormat, metadata.Stub, out procedure)) return true;
        }
        return false;
    }

    private static bool TryParseProcedure(byte[] bytes, byte[] typeFormat, AppxStub stub, out AppxProcedure procedure)
    {
        procedure = null;
        int offset = 0;
        byte handleType;
        byte oldFlags;
        if (!TryReadByte(bytes, ref offset, out handleType) || handleType != 0x32) return false;
        if (!TryReadByte(bytes, ref offset, out oldFlags)) return false;
        if ((oldFlags & 0x08) != 0 && !TrySkip(bytes, ref offset, 4)) return false;

        ushort procedureNumber;
        ushort stackSize;
        ushort clientBufferSize;
        ushort serverBufferSize;
        if (!TryReadU16(bytes, ref offset, out procedureNumber)) return false;
        if (!TryReadU16(bytes, ref offset, out stackSize)) return false;
        if (!TryReadU16(bytes, ref offset, out clientBufferSize)) return false;
        if (!TryReadU16(bytes, ref offset, out serverBufferSize)) return false;
        byte interpreterFlags;
        byte parameterCount;
        if (!TryReadByte(bytes, ref offset, out interpreterFlags)) return false;
        if (!TryReadByte(bytes, ref offset, out parameterCount)) return false;

        if ((interpreterFlags & 0x40) != 0)
        {
            int extensionOffset = offset;
            byte extensionSize;
            if (!TryReadByte(bytes, ref offset, out extensionSize) || extensionSize < 2) return false;
            offset = extensionOffset + extensionSize;
            if (offset > bytes.Length) return false;
        }

        if (stackSize != 24 || parameterCount != 3 || (interpreterFlags & 0x04) == 0) return false;

        ParameterDescriptor first;
        ParameterDescriptor second;
        ParameterDescriptor result;
        if (!TryReadParameter(bytes, ref offset, out first)) return false;
        if (!TryReadParameter(bytes, ref offset, out second)) return false;
        if (!TryReadParameter(bytes, ref offset, out result)) return false;

        if (first.IsBaseType || first.StackOffset != 0 || first.Attributes != 0x010b) return false;
        if (second.IsBaseType || second.StackOffset != 8 || second.Attributes != 0x0013) return false;
        if (!result.IsBaseType || result.StackOffset != 16 || result.Attributes != 0x0070) return false;
        if (result.BaseType != 0x08) return false;
        if (!IsWideString(typeFormat, first.TypeOffset)) return false;
        if (!IsWideStringStorage(typeFormat, second.TypeOffset)) return false;

        byte[] procedureFormat = new byte[offset];
        Buffer.BlockCopy(bytes, 0, procedureFormat, 0, offset);
        procedure = new AppxProcedure(procedureNumber, procedureFormat, typeFormat, stub);
        return true;
    }

    private static bool TryReadParameter(byte[] bytes, ref int offset, out ParameterDescriptor parameter)
    {
        parameter = new ParameterDescriptor();
        ushort rawAttributes;
        ushort stackOffset;
        if (!TryReadU16(bytes, ref offset, out rawAttributes)) return false;
        if (!TryReadU16(bytes, ref offset, out stackOffset)) return false;
        parameter.Attributes = (ushort)(rawAttributes & 0x1fff);
        parameter.StackOffset = stackOffset;
        parameter.IsBaseType = (parameter.Attributes & 0x0040) != 0;
        if (parameter.IsBaseType)
        {
            byte padding;
            if (!TryReadByte(bytes, ref offset, out parameter.BaseType)) return false;
            if (!TryReadByte(bytes, ref offset, out padding)) return false;
            return true;
        }
        return TryReadU16(bytes, ref offset, out parameter.TypeOffset);
    }

    private static bool IsWideString(byte[] typeFormat, int offset)
    {
        return offset >= 0 && offset < typeFormat.Length && typeFormat[offset] == 0x25;
    }

    private static bool IsWideStringStorage(byte[] typeFormat, int offset)
    {
        byte outerType;
        byte outerFlags;
        int innerOffset;
        byte inlineType;
        if (!TryReadPointer(typeFormat, offset, out outerType, out outerFlags, out innerOffset, out inlineType)) return false;
        if (outerType != 0x11 || innerOffset < 0) return false;

        byte innerType;
        byte innerFlags;
        int stringOffset;
        byte inlineStringType;
        if (!TryReadPointer(typeFormat, innerOffset, out innerType, out innerFlags, out stringOffset, out inlineStringType)) return false;
        if (innerType != 0x12 && innerType != 0x13) return false;
        if (stringOffset < 0) return inlineStringType == 0x25;
        return IsWideString(typeFormat, stringOffset);
    }

    private static bool TryReadPointer(
        byte[] typeFormat,
        int offset,
        out byte pointerType,
        out byte flags,
        out int targetOffset,
        out byte inlineType)
    {
        pointerType = 0;
        flags = 0;
        targetOffset = -1;
        inlineType = 0;
        if (offset < 0 || offset + 2 > typeFormat.Length) return false;
        pointerType = typeFormat[offset];
        if (pointerType < 0x11 || pointerType > 0x14) return false;
        flags = typeFormat[offset + 1];
        if ((flags & 0x08) != 0)
        {
            if (offset + 2 >= typeFormat.Length) return false;
            inlineType = typeFormat[offset + 2];
            return true;
        }
        if (offset + 4 > typeFormat.Length) return false;
        short relativeOffset = (short)(typeFormat[offset + 2] | (typeFormat[offset + 3] << 8));
        if (relativeOffset == 0) return false;
        targetOffset = offset + 2 + relativeOffset;
        return targetOffset >= 0 && targetOffset < typeFormat.Length;
    }

    private static bool IsNdr32(byte[] syntax)
    {
        if (syntax.Length < 20) return false;
        for (int index = 0; index < Ndr32Guid.Length; index++)
        {
            if (syntax[index] != Ndr32Guid[index]) return false;
        }
        ushort major = (ushort)(syntax[16] | (syntax[17] << 8));
        ushort minor = (ushort)(syntax[18] | (syntax[19] << 8));
        return major == 2 && minor == 0;
    }

    private static int FindBytes(byte[] data, byte[] pattern, int start)
    {
        if (pattern.Length == 0 || start < 0) return -1;
        int limit = data.Length - pattern.Length;
        for (int index = start; index <= limit; index++)
        {
            if (data[index] != pattern[0]) continue;
            bool match = true;
            for (int part = 1; part < pattern.Length; part++)
            {
                if (data[index + part] == pattern[part]) continue;
                match = false;
                break;
            }
            if (match) return index;
        }
        return -1;
    }

    private static bool TryReadByte(byte[] data, ref int offset, out byte value)
    {
        value = 0;
        if (offset < 0 || offset >= data.Length) return false;
        value = data[offset];
        offset++;
        return true;
    }

    private static bool TryReadU16(byte[] data, ref int offset, out ushort value)
    {
        value = 0;
        if (offset < 0 || offset + 2 > data.Length) return false;
        value = (ushort)(data[offset] | (data[offset + 1] << 8));
        offset += 2;
        return true;
    }

    private static bool TrySkip(byte[] data, ref int offset, int count)
    {
        if (count < 0 || offset < 0 || offset + count > data.Length) return false;
        offset += count;
        return true;
    }

    private sealed class ParameterDescriptor
    {
        internal ushort Attributes;
        internal ushort StackOffset;
        internal bool IsBaseType;
        internal byte BaseType;
        internal ushort TypeOffset;
    }

    private sealed class ServerMetadata
    {
        internal uint DispatchCount;
        internal int ProcStringRva;
        internal int FmtStringOffsetRva;
        internal int FormatTypesRva;
        internal AppxStub Stub;
    }

    private sealed class PeSection
    {
        internal uint VirtualAddress;
        internal uint VirtualSize;
        internal uint RawSize;
        internal uint RawOffset;
    }

    private sealed class PeImage
    {
        private readonly byte[] _image;
        private readonly PeSection[] _sections;
        private readonly ulong _imageBase;
        private readonly uint _sizeOfImage;

        private PeImage(byte[] image, PeSection[] sections, ulong imageBase, uint sizeOfImage)
        {
            _image = image;
            _sections = sections;
            _imageBase = imageBase;
            _sizeOfImage = sizeOfImage;
        }

        internal static bool TryParse(byte[] image, out PeImage pe)
        {
            pe = null;
            if (image == null || image.Length < 0x40) return false;
            uint peOffsetValue = ReadU32(image, 0x3c);
            if (peOffsetValue > Int32.MaxValue) return false;
            int peOffset = (int)peOffsetValue;
            if (!HasRange(image, peOffset, 24)) return false;
            if (ReadU32(image, peOffset) != 0x00004550) return false;

            int coffOffset = peOffset + 4;
            ushort sectionCount = ReadU16(image, coffOffset + 2);
            ushort optionalSize = ReadU16(image, coffOffset + 16);
            int optionalOffset = coffOffset + 20;
            if (sectionCount == 0 || sectionCount > 96) return false;
            if (optionalSize < 0x70 || !HasRange(image, optionalOffset, optionalSize)) return false;
            if (ReadU16(image, optionalOffset) != 0x20b) return false;

            ulong imageBase = ReadU64(image, optionalOffset + 24);
            uint sizeOfImage = ReadU32(image, optionalOffset + 56);
            if (sizeOfImage == 0) return false;
            int sectionTableOffset = optionalOffset + optionalSize;
            long sectionTableSize = (long)sectionCount * 40;
            if (sectionTableSize > Int32.MaxValue || !HasRange(image, sectionTableOffset, (int)sectionTableSize)) return false;

            PeSection[] sections = new PeSection[sectionCount];
            for (int index = 0; index < sectionCount; index++)
            {
                int sectionOffset = sectionTableOffset + index * 40;
                PeSection section = new PeSection();
                section.VirtualSize = ReadU32(image, sectionOffset + 8);
                section.VirtualAddress = ReadU32(image, sectionOffset + 12);
                section.RawSize = ReadU32(image, sectionOffset + 16);
                section.RawOffset = ReadU32(image, sectionOffset + 20);
                if (section.RawSize > 0 && !HasRange(image, section.RawOffset, section.RawSize)) return false;
                sections[index] = section;
            }
            pe = new PeImage(image, sections, imageBase, sizeOfImage);
            return true;
        }

        internal int NormalizePointer(ulong pointer)
        {
            if (pointer >= _imageBase && pointer - _imageBase < _sizeOfImage)
            {
                return (int)(pointer - _imageBase);
            }
            if (pointer < _sizeOfImage) return (int)pointer;
            return -1;
        }

        internal int RvaToFileOffset(int rva)
        {
            if (rva < 0) return -1;
            uint value = (uint)rva;
            for (int index = 0; index < _sections.Length; index++)
            {
                PeSection section = _sections[index];
                uint virtualSize = Math.Max(section.VirtualSize, section.RawSize);
                if (value < section.VirtualAddress) continue;
                uint delta = value - section.VirtualAddress;
                if (delta >= virtualSize) continue;
                if (delta >= section.RawSize) return -1;
                long fileOffset = (long)section.RawOffset + delta;
                if (fileOffset < 0 || fileOffset >= _image.Length) return -1;
                return (int)fileOffset;
            }
            return -1;
        }

        internal int FileOffsetToRva(int fileOffset)
        {
            if (fileOffset < 0) return -1;
            uint value = (uint)fileOffset;
            for (int index = 0; index < _sections.Length; index++)
            {
                PeSection section = _sections[index];
                if (section.RawSize == 0 || value < section.RawOffset) continue;
                uint delta = value - section.RawOffset;
                if (delta >= section.RawSize) continue;
                long rva = (long)section.VirtualAddress + delta;
                if (rva > Int32.MaxValue) return -1;
                return (int)rva;
            }
            return -1;
        }

        internal bool HasRvaRange(int rva, int count)
        {
            if (rva < 0 || count < 0) return false;
            uint value = (uint)rva;
            for (int index = 0; index < _sections.Length; index++)
            {
                PeSection section = _sections[index];
                uint virtualSize = Math.Max(section.VirtualSize, section.RawSize);
                if (value < section.VirtualAddress) continue;
                uint delta = value - section.VirtualAddress;
                if (delta >= virtualSize) continue;
                if (delta >= section.RawSize) return false;
                return (long)delta + count <= section.RawSize;
            }
            return false;
        }

        internal byte[] ReadRvaBytes(int rva, int limit)
        {
            if (rva < 0 || limit <= 0) return new byte[0];
            uint value = (uint)rva;
            for (int index = 0; index < _sections.Length; index++)
            {
                PeSection section = _sections[index];
                uint virtualSize = Math.Max(section.VirtualSize, section.RawSize);
                if (value < section.VirtualAddress) continue;
                uint delta = value - section.VirtualAddress;
                if (delta >= virtualSize) continue;
                if (delta >= section.RawSize) return new byte[0];
                long fileOffset = (long)section.RawOffset + delta;
                long available = Math.Min((long)section.RawSize - delta, (long)_image.Length - fileOffset);
                if (available <= 0) return new byte[0];
                int length = (int)Math.Min(limit, available);
                byte[] result = new byte[length];
                Buffer.BlockCopy(_image, (int)fileOffset, result, 0, length);
                return result;
            }
            return new byte[0];
        }

        internal ushort ReadRvaU16(int rva)
        {
            int offset = RvaToFileOffset(rva);
            return offset < 0 ? (ushort)0 : ReadU16(_image, offset);
        }

        internal uint ReadRvaU32(int rva)
        {
            int offset = RvaToFileOffset(rva);
            return offset < 0 ? 0u : ReadU32(_image, offset);
        }

        internal ulong ReadRvaU64(int rva)
        {
            int offset = RvaToFileOffset(rva);
            return offset < 0 ? 0ul : ReadU64(_image, offset);
        }

        internal short ReadI16(int fileOffset)
        {
            if (!HasRange(_image, fileOffset, 2)) return -1;
            return (short)(_image[fileOffset] | (_image[fileOffset + 1] << 8));
        }

        private static bool HasRange(byte[] data, long offset, long count)
        {
            return offset >= 0 && count >= 0 && offset <= data.Length && count <= data.Length - offset;
        }

        private static ushort ReadU16(byte[] data, int offset)
        {
            return (ushort)(data[offset] | (data[offset + 1] << 8));
        }

        private static uint ReadU32(byte[] data, int offset)
        {
            return (uint)(data[offset]
                | (data[offset + 1] << 8)
                | (data[offset + 2] << 16)
                | (data[offset + 3] << 24));
        }

        private static ulong ReadU64(byte[] data, int offset)
        {
            uint low = ReadU32(data, offset);
            uint high = ReadU32(data, offset + 4);
            return low | ((ulong)high << 32);
        }
    }
}
