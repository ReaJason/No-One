using System;
using System.Collections.Generic;
using System.IO;
using System.IO.Compression;
using System.Reflection;
using System.Security.Cryptography;
using System.Text;

public static class TestWire
{
    public const byte SuiteAes128Gcm = 1;
    public const byte SuiteAes128CtrHmac = 2;

    public static void W16(byte[] b, int o, ushort v) { b[o] = (byte)(v >> 8); b[o + 1] = (byte)v; }
    public static void W24(byte[] b, int o, int v) { b[o] = (byte)(v >> 16); b[o + 1] = (byte)(v >> 8); b[o + 2] = (byte)v; }
    public static void W32(byte[] b, int o, uint v) { b[o] = (byte)(v >> 24); b[o + 1] = (byte)(v >> 16); b[o + 2] = (byte)(v >> 8); b[o + 3] = (byte)v; }
    public static void W64(byte[] b, int o, ulong v) { W32(b, o, (uint)(v >> 32)); W32(b, o + 4, (uint)v); }
    public static ushort R16(byte[] b, int o) { return (ushort)((b[o] << 8) | b[o + 1]); }
    public static uint R32(byte[] b, int o) { return ((uint)b[o] << 24) | ((uint)b[o + 1] << 16) | ((uint)b[o + 2] << 8) | b[o + 3]; }

    public static byte DefaultSuite(object connector)
    {
        FieldInfo f = connector.GetType().GetField("_c2eGcm", BindingFlags.Instance | BindingFlags.NonPublic);
        return f != null ? SuiteAes128Gcm : SuiteAes128CtrHmac;
    }

    public static byte[] AesCtrXor(byte[] key16, byte[] nonce12, byte[] src, int srcOff, int len)
    {
        if (len <= 0) return new byte[0];
        int blocks = (len + 15) >> 4;
        int padded = blocks << 4;
        byte[] ctr = new byte[padded];
        byte[] ks = new byte[padded];
        uint counter = 1;
        for (int b = 0, p = 0; b < blocks; b++, p += 16, counter++)
        {
            Buffer.BlockCopy(nonce12, 0, ctr, p, 12);
            W32(ctr, p + 12, counter);
        }
        using (Aes aes = Aes.Create())
        {
            aes.KeySize = 128; aes.BlockSize = 128; aes.Mode = CipherMode.ECB; aes.Padding = PaddingMode.None; aes.Key = key16;
            using (ICryptoTransform enc = aes.CreateEncryptor())
            {
                int done = 0;
                while (done < padded) done += enc.TransformBlock(ctr, done, padded - done, ks, done);
            }
        }
        byte[] dst = new byte[len];
        for (int i = 0; i < len; i++) dst[i] = (byte)(src[srcOff + i] ^ ks[i]);
        return dst;
    }

    public static byte[] Pack(object connector, int mode, byte[] payload, int flags = 0, byte suite = 0)
    {
        if (suite == 0) suite = DefaultSuite(connector);
        Type type = connector.GetType();
        byte[] nonce = new byte[12];
        RandomNumberGenerator.Fill(nonce);
        W32(nonce, 0, (uint)DateTimeOffset.UtcNow.ToUnixTimeSeconds());
        byte[] site = (byte[])type.GetField("_siteBaseId", BindingFlags.Instance | BindingFlags.NonPublic).GetValue(connector);
        byte[] magic = (byte[])type.GetField("_magic", BindingFlags.Instance | BindingFlags.NonPublic).GetValue(connector);
        byte[] key = (byte[])type.GetField("_c2eEnc", BindingFlags.Instance | BindingFlags.NonPublic).GetValue(connector);
        byte[] macKey = (byte[])type.GetField("_c2eMac", BindingFlags.Instance | BindingFlags.NonPublic).GetValue(connector);

        byte[] frame = new byte[64 + payload.Length];
        frame[0] = magic[0]; frame[1] = magic[1];
        frame[2] = (byte)(0x40 | (mode & 0x0F));
        frame[3] = (byte)flags;
        frame[4] = suite;
        W24(frame, 5, payload.Length);
        Buffer.BlockCopy(site, 0, frame, 8, 12);
        Buffer.BlockCopy(nonce, 0, frame, 24, 12);

        if (suite == SuiteAes128Gcm)
        {
            using var gcm = new AesGcm(key, 16);
            gcm.Encrypt(frame.AsSpan(24, 12), payload.AsSpan(), frame.AsSpan(48, payload.Length), frame.AsSpan(48 + payload.Length, 16), frame.AsSpan(0, 48));
        }
        else
        {
            byte[] ct = AesCtrXor(key, nonce, payload, 0, payload.Length);
            Buffer.BlockCopy(ct, 0, frame, 48, ct.Length);
            using var hmac = new HMACSHA256(macKey);
            byte[] tag = hmac.ComputeHash(frame, 0, 48 + payload.Length);
            Buffer.BlockCopy(tag, 0, frame, 48 + payload.Length, 16);
        }
        return frame;
    }

    private static byte[] GunzipIfNeeded(byte[] plain, bool compressed)
    {
        if (!compressed || plain == null || plain.Length == 0) return plain;
        using var src = new MemoryStream(plain, false);
        using var gz = new GZipStream(src, CompressionMode.Decompress);
        using var dst = new MemoryStream();
        gz.CopyTo(dst);
        return dst.ToArray();
    }

    public static byte[] Unpack(object connector, byte[] frame, int expectedMode)
    {
        if (frame == null || frame.Length < 64 || (frame[2] >> 4) != 4 || (frame[2] & 15) != expectedMode || (frame[3] & 1) == 0)
            throw new InvalidOperationException("unexpected stateless response header");
        byte suite = frame[4];
        int len = (frame[5] << 16) | (frame[6] << 8) | frame[7];
        if (frame.Length != 64 + len) throw new InvalidOperationException("invalid stateless frame length");
        Type type = connector.GetType();
        byte[] key = (byte[])type.GetField("_e2cEnc", BindingFlags.Instance | BindingFlags.NonPublic).GetValue(connector);
        byte[] macKey = (byte[])type.GetField("_e2cMac", BindingFlags.Instance | BindingFlags.NonPublic).GetValue(connector);
        if (suite == SuiteAes128Gcm)
        {
            byte[] plain = new byte[len];
            using var gcm = new AesGcm(key, 16);
            gcm.Decrypt(frame.AsSpan(24, 12), frame.AsSpan(48, len), frame.AsSpan(48 + len, 16), plain.AsSpan(), frame.AsSpan(0, 48));
            return GunzipIfNeeded(plain, (frame[3] & 8) != 0);
        }
        using (var hmac = new HMACSHA256(macKey))
        {
            byte[] tag = hmac.ComputeHash(frame, 0, 48 + len);
            for (int i = 0; i < 16; i++) if (frame[48 + len + i] != tag[i]) throw new InvalidOperationException("stateless HMAC mismatch");
        }
        byte[] nonce = new byte[12];
        Buffer.BlockCopy(frame, 24, nonce, 0, 12);
        return GunzipIfNeeded(AesCtrXor(key, nonce, frame, 48, len), (frame[3] & 8) != 0);
    }

    public static byte[] BuildGenericOpen(string target, byte[] ntlvArgs)
    {
        byte[] tb = Encoding.UTF8.GetBytes(target);
        byte[] buf = new byte[2 + tb.Length + (ntlvArgs == null ? 0 : ntlvArgs.Length)];
        buf[0] = 0x00;
        buf[1] = (byte)tb.Length;
        Buffer.BlockCopy(tb, 0, buf, 2, tb.Length);
        if (ntlvArgs != null && ntlvArgs.Length > 0) Buffer.BlockCopy(ntlvArgs, 0, buf, 2 + tb.Length, ntlvArgs.Length);
        return buf;
    }

    public static byte[] BuildTunnelOpen(string host, ushort port, byte family = 0, ushort policyEpoch = 0, uint connectTimeoutMs = 5000, uint idleTimeoutMs = 30000)
    {
        byte[] hb = Encoding.ASCII.GetBytes(host);
        byte[] buf = new byte[16 + hb.Length];
        buf[0] = 0x01;
        buf[1] = 0x01;
        buf[2] = family;
        W16(buf, 3, port);
        W16(buf, 5, policyEpoch);
        W32(buf, 7, connectTimeoutMs);
        W32(buf, 11, idleTimeoutMs);
        buf[15] = (byte)hb.Length;
        Buffer.BlockCopy(hb, 0, buf, 16, hb.Length);
        return buf;
    }

    public sealed class SessionCodec
    {
        public readonly byte Suite;
        private readonly byte[] _c2eEnc, _c2eMac, _c2eIv;
        private readonly byte[] _e2cEnc, _e2cMac, _e2cIv;
        public ulong SendSeq;
        public ulong RecvSeq;

        public SessionCodec(object connector, byte suite, byte[] clientSalt, byte[] serverSalt)
        {
            Suite = suite;
            byte[] prk = (byte[])connector.GetType().GetField("_prk", BindingFlags.Instance | BindingFlags.NonPublic).GetValue(connector);
            byte[] seed = new byte[32];
            Buffer.BlockCopy(clientSalt, 0, seed, 0, 16);
            Buffer.BlockCopy(serverSalt, 0, seed, 16, 16);
            _c2eEnc = Derive(prk, "nnep4/sess/c2e/enc", seed)[..16];
            _c2eMac = Derive(prk, "nnep4/sess/c2e/mac", seed);
            _c2eIv = Derive(prk, "nnep4/sess/c2e/iv", seed)[..12];
            _e2cEnc = Derive(prk, "nnep4/sess/e2c/enc", seed)[..16];
            _e2cMac = Derive(prk, "nnep4/sess/e2c/mac", seed);
            _e2cIv = Derive(prk, "nnep4/sess/e2c/iv", seed)[..12];
        }

        private static byte[] Derive(byte[] prk, string label, byte[] seed)
        {
            byte[] p = Encoding.ASCII.GetBytes(label);
            byte[] m = new byte[p.Length + seed.Length];
            Buffer.BlockCopy(p, 0, m, 0, p.Length);
            Buffer.BlockCopy(seed, 0, m, p.Length, seed.Length);
            using var h = new HMACSHA256(prk);
            return h.ComputeHash(m);
        }

        private static byte[] Nonce(byte[] iv, ulong seq)
        {
            byte[] n = (byte[])iv.Clone();
            for (int i = 0; i < 8; i++) n[4 + i] ^= (byte)(seq >> (56 - i * 8));
            return n;
        }

        public byte[] Seal(int mode, uint streamId, byte[] plain, int flags = 0)
        {
            byte[] frame = new byte[25 + plain.Length];
            frame[0] = (byte)(((mode & 0x0F) << 4) | (flags & 0x0F));
            W32(frame, 1, streamId);
            W32(frame, 5, (uint)plain.Length);
            byte[] nonce = Nonce(_c2eIv, SendSeq++);
            if (Suite == SuiteAes128Gcm)
            {
                using var gcm = new AesGcm(_c2eEnc, 16);
                gcm.Encrypt(nonce, plain, frame.AsSpan(9, plain.Length), frame.AsSpan(9 + plain.Length, 16), frame.AsSpan(0, 9));
            }
            else
            {
                byte[] ct = AesCtrXor(_c2eEnc, nonce, plain, 0, plain.Length);
                Buffer.BlockCopy(ct, 0, frame, 9, ct.Length);
                using var h = new HMACSHA256(_c2eMac);
                h.TransformBlock(nonce, 0, 12, null, 0);
                h.TransformFinalBlock(frame, 0, 9 + plain.Length);
                Buffer.BlockCopy(h.Hash, 0, frame, 9 + plain.Length, 16);
            }
            return frame;
        }

        public byte[] Open(byte[] frame, out int mode, out int flags, out uint streamId)
        {
            if (frame == null || frame.Length < 25) throw new InvalidOperationException("short session frame");
            mode = (frame[0] >> 4) & 0x0F;
            flags = frame[0] & 0x0F;
            streamId = R32(frame, 1);
            int len = (int)R32(frame, 5);
            if (frame.Length != 25 + len) throw new InvalidOperationException("session frame length mismatch");
            byte[] nonce = Nonce(_e2cIv, RecvSeq++);
            if (Suite == SuiteAes128Gcm)
            {
                byte[] plain = new byte[len];
                using var gcm = new AesGcm(_e2cEnc, 16);
                gcm.Decrypt(nonce, frame.AsSpan(9, len), frame.AsSpan(9 + len, 16), plain.AsSpan(), frame.AsSpan(0, 9));
                return GunzipIfNeeded(plain, (flags & 8) != 0);
            }
            using (var h = new HMACSHA256(_e2cMac))
            {
                h.TransformBlock(nonce, 0, 12, null, 0);
                h.TransformFinalBlock(frame, 0, 9 + len);
                for (int i = 0; i < 16; i++) if (frame[9 + len + i] != h.Hash[i]) throw new InvalidOperationException("session HMAC mismatch");
            }
            return GunzipIfNeeded(AesCtrXor(_e2cEnc, nonce, frame, 9, len), (flags & 8) != 0);
        }
    }
}
