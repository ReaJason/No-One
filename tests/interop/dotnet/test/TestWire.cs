using System;
using System.Reflection;
using System.Security.Cryptography;

public static class TestWire
{
    private static void W32(byte[] bytes, int offset, uint value)
    {
        bytes[offset] = (byte)(value >> 24);
        bytes[offset + 1] = (byte)(value >> 16);
        bytes[offset + 2] = (byte)(value >> 8);
        bytes[offset + 3] = (byte)value;
    }

    public static byte[] Pack(object connector, int mode, byte[] payload, uint stream, ulong seq)
    {
        return Pack(connector, mode, payload, stream, seq, 0);
    }

    public static byte[] Pack(object connector, int mode, byte[] payload, uint stream, ulong seq, int flags)
    {
        Type type = connector.GetType();
        byte[] nonce = new byte[12];
        if (stream == 0)
        {
            uint now = (uint)DateTimeOffset.UtcNow.ToUnixTimeSeconds();
            using (RandomNumberGenerator rng = RandomNumberGenerator.Create()) rng.GetBytes(nonce);
            W32(nonce, 0, now);
        }
        else
        {
            W32(nonce, 0, 0xcafebabe);
            W32(nonce, 4, (uint)(seq >> 32));
            W32(nonce, 8, (uint)seq);
        }
        byte[] endpoint = new byte[16];
        Buffer.BlockCopy((byte[])type.GetField("_siteBaseId", BindingFlags.Instance | BindingFlags.NonPublic).GetValue(connector), 0, endpoint, 0, 12);
        byte[] frame = new byte[payload.Length + 72];
        byte[] magic = (byte[])type.GetField("_magic", BindingFlags.Instance | BindingFlags.NonPublic).GetValue(connector);
        frame[0] = magic[0]; frame[1] = magic[1]; frame[2] = (byte)(0x20 | mode); frame[3] = (byte)flags;
        Buffer.BlockCopy(endpoint, 0, frame, 4, 16);
        Buffer.BlockCopy(nonce, 0, frame, 20, 12);
        W32(frame, 48, stream); W32(frame, 52, (uint)payload.Length);
        byte[] key = (byte[])type.GetField("_c2eEnc", BindingFlags.Instance | BindingFlags.NonPublic).GetValue(connector);
        byte[] encrypted = (byte[])type.GetMethod("ChaCha20Xor").Invoke(null, new object[] { key, (uint)1, nonce, payload });
        Buffer.BlockCopy(encrypted, 0, frame, 56, encrypted.Length);
        byte[] mac = (byte[])type.GetField("_c2eMac", BindingFlags.Instance | BindingFlags.NonPublic).GetValue(connector);
        using (var hmac = new HMACSHA256(mac))
        {
            byte[] tag = hmac.ComputeHash(frame, 0, frame.Length - 16);
            Buffer.BlockCopy(tag, 0, frame, frame.Length - 16, 16);
        }
        return frame;
    }

    public static byte[] Unpack(object connector, byte[] frame, int expectedMode, uint expectedStream, ulong expectedSeq)
    {
        if (frame == null || frame.Length < 72 || (frame[2] & 15) != expectedMode || (frame[3] & 1) == 0) throw new InvalidOperationException("unexpected response frame header");
        uint stream = ((uint)frame[48] << 24) | ((uint)frame[49] << 16) | ((uint)frame[50] << 8) | frame[51];
        if (stream != expectedStream) throw new InvalidOperationException("unexpected response stream");
        if (stream != 0)
        {
            ulong seq = ((ulong)frame[24] << 56) | ((ulong)frame[25] << 48) | ((ulong)frame[26] << 40) | ((ulong)frame[27] << 32) | ((ulong)frame[28] << 24) | ((ulong)frame[29] << 16) | ((ulong)frame[30] << 8) | frame[31];
            if (seq != expectedSeq) throw new InvalidOperationException("unexpected response sequence " + seq + ", expected " + expectedSeq);
        }
        uint length = ((uint)frame[52] << 24) | ((uint)frame[53] << 16) | ((uint)frame[54] << 8) | frame[55];
        if (frame.Length != 72L + length) throw new InvalidOperationException("invalid response frame length");
        Type type = connector.GetType();
        byte[] mac = (byte[])type.GetField("_e2cMac", BindingFlags.Instance | BindingFlags.NonPublic).GetValue(connector);
        using (var hmac = new HMACSHA256(mac))
        {
            byte[] tag = hmac.ComputeHash(frame, 0, frame.Length - 16);
            for (int i = 0; i < 16; i++) if (frame[frame.Length - 16 + i] != tag[i]) throw new InvalidOperationException("response HMAC mismatch");
        }
        byte[] key = (byte[])type.GetField("_e2cEnc", BindingFlags.Instance | BindingFlags.NonPublic).GetValue(connector);
        byte[] nonce = new byte[12];
        byte[] encrypted = new byte[length];
        Buffer.BlockCopy(frame, 20, nonce, 0, 12);
        Buffer.BlockCopy(frame, 56, encrypted, 0, encrypted.Length);
        return (byte[])type.GetMethod("ChaCha20Xor").Invoke(null, new object[] { key, (uint)1, nonce, encrypted });
    }
}
