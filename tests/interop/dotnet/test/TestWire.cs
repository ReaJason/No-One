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

    public static byte[] BuildImplicitAAD(byte domain, byte dir, byte suite, int len, byte[] outer)
    {
        byte[] aad = new byte[19];
        aad[0] = domain; aad[1] = dir; aad[2] = suite;
        W32(aad, 3, (uint)len);
        Buffer.BlockCopy(outer, 0, aad, 7, 12);
        return aad;
    }

    public static int UnmaskInitLen(object connector, byte[] clientSalt, byte[] prefix4)
    {
        byte[] prk = (byte[])connector.GetType().GetField("_prk", BindingFlags.Instance | BindingFlags.NonPublic).GetValue(connector);
        byte[] lbl = Encoding.ASCII.GetBytes("nnep5/duplex/initlen");
        byte[] msg = new byte[lbl.Length + 16];
        Buffer.BlockCopy(lbl, 0, msg, 0, lbl.Length);
        Buffer.BlockCopy(clientSalt, 0, msg, lbl.Length, 16);
        byte[] mask = HMACSHA256.HashData(prk, msg);
        byte[] plain = new byte[4];
        for (int i = 0; i < 4; i++) plain[i] = (byte)(prefix4[i] ^ mask[i]);
        return (int)R32(plain, 0);
    }

    public static byte[] PackDuplexUplink(object connector, byte[] channel16, ulong batchSeq, params byte[][] frames)
    {
        byte suite = DefaultSuite(connector);
        Type type = connector.GetType();
        byte[] key = (byte[])type.GetField("_c2eEnc", BindingFlags.Instance | BindingFlags.NonPublic).GetValue(connector);
        byte[] macKey = (byte[])type.GetField("_c2eMac", BindingFlags.Instance | BindingFlags.NonPublic).GetValue(connector);
        int framesLen = 0;
        foreach (byte[] f in frames) framesLen += f.Length;
        byte[] outer = new byte[12];
        RandomNumberGenerator.Fill(outer);
        byte[] plain = new byte[24];
        Buffer.BlockCopy(channel16, 0, plain, 0, 16);
        W64(plain, 16, batchSeq);
        byte[] aad = BuildImplicitAAD(0x51, 0, suite, framesLen, outer);
        byte[] buf = new byte[52 + framesLen];
        Buffer.BlockCopy(outer, 0, buf, 0, 12);
        if (suite == SuiteAes128Gcm)
        {
            using var gcm = new AesGcm(key, 16);
            gcm.Encrypt(outer, plain, buf.AsSpan(12, 24), buf.AsSpan(36, 16), aad);
        }
        else
        {
            byte[] ct = AesCtrXor(key, outer, plain, 0, 24);
            Buffer.BlockCopy(ct, 0, buf, 12, 24);
            using var hmac = new HMACSHA256(macKey);
            hmac.TransformBlock(aad, 0, aad.Length, null, 0);
            hmac.TransformFinalBlock(buf, 12, 24);
            Buffer.BlockCopy(hmac.Hash, 0, buf, 36, 16);
        }
        int off = 52;
        foreach (byte[] f in frames) { Buffer.BlockCopy(f, 0, buf, off, f.Length); off += f.Length; }
        return buf;
    }

    public static byte[] Pack(object connector, int mode, byte[] payload, int flags = 0, byte suite = 0)
    {
        if (suite == 0) suite = DefaultSuite(connector);
        Type type = connector.GetType();
        byte[] nonce = new byte[12];
        byte[] outer = new byte[12];
        RandomNumberGenerator.Fill(nonce);
        RandomNumberGenerator.Fill(outer);
        W32(nonce, 0, (uint)DateTimeOffset.UtcNow.ToUnixTimeSeconds());
        byte[] site = (byte[])type.GetField("_siteBaseId", BindingFlags.Instance | BindingFlags.NonPublic).GetValue(connector);
        byte[] magic = (byte[])type.GetField("_magic", BindingFlags.Instance | BindingFlags.NonPublic).GetValue(connector);
        byte[] key = (byte[])type.GetField("_c2eEnc", BindingFlags.Instance | BindingFlags.NonPublic).GetValue(connector);
        byte[] macKey = (byte[])type.GetField("_c2eMac", BindingFlags.Instance | BindingFlags.NonPublic).GetValue(connector);

        byte[] inner = new byte[48 + payload.Length];
        inner[0] = magic[0]; inner[1] = magic[1];
        inner[2] = (byte)(0x50 | (mode & 0x0F));
        inner[3] = (byte)flags;
        inner[4] = suite;
        W24(inner, 5, payload.Length);
        Buffer.BlockCopy(site, 0, inner, 8, 12);
        Buffer.BlockCopy(nonce, 0, inner, 24, 12);
        if (payload.Length > 0) Buffer.BlockCopy(payload, 0, inner, 48, payload.Length);

        byte[] aad = BuildImplicitAAD(0x50, 0, suite, inner.Length, outer);
        byte[] frame = new byte[76 + payload.Length];
        Buffer.BlockCopy(outer, 0, frame, 0, 12);

        if (suite == SuiteAes128Gcm)
        {
            using var gcm = new AesGcm(key, 16);
            gcm.Encrypt(outer, inner, frame.AsSpan(12, inner.Length), frame.AsSpan(12 + inner.Length, 16), aad);
        }
        else
        {
            byte[] ct = AesCtrXor(key, outer, inner, 0, inner.Length);
            Buffer.BlockCopy(ct, 0, frame, 12, ct.Length);
            using var hmac = new HMACSHA256(macKey);
            hmac.TransformBlock(aad, 0, aad.Length, null, 0);
            hmac.TransformFinalBlock(frame, 12, inner.Length);
            Buffer.BlockCopy(hmac.Hash, 0, frame, 12 + inner.Length, 16);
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
        if (frame == null || frame.Length < 76)
            throw new InvalidOperationException("unexpected stateless response length");
        int innerLen = frame.Length - 28;
        byte[] outer = new byte[12];
        Buffer.BlockCopy(frame, 0, outer, 0, 12);
        Type type = connector.GetType();
        byte[] magic = (byte[])type.GetField("_magic", BindingFlags.Instance | BindingFlags.NonPublic).GetValue(connector);
        byte[] key = (byte[])type.GetField("_e2cEnc", BindingFlags.Instance | BindingFlags.NonPublic).GetValue(connector);
        byte[] macKey = (byte[])type.GetField("_e2cMac", BindingFlags.Instance | BindingFlags.NonPublic).GetValue(connector);

        byte[] inner = null;
        byte matched = 0;
        try
        {
            byte[] aad1 = BuildImplicitAAD(0x50, 1, SuiteAes128Gcm, innerLen, outer);
            byte[] dec1 = new byte[innerLen];
            using var gcm = new AesGcm(key, 16);
            gcm.Decrypt(outer, frame.AsSpan(12, innerLen), frame.AsSpan(12 + innerLen, 16), dec1.AsSpan(), aad1);
            if (dec1[4] == SuiteAes128Gcm) { inner = dec1; matched = SuiteAes128Gcm; }
        }
        catch { }
        if (inner == null)
        {
            byte[] aad2 = BuildImplicitAAD(0x50, 1, SuiteAes128CtrHmac, innerLen, outer);
            using var hmac = new HMACSHA256(macKey);
            hmac.TransformBlock(aad2, 0, aad2.Length, null, 0);
            hmac.TransformFinalBlock(frame, 12, innerLen);
            for (int i = 0; i < 16; i++) if (frame[12 + innerLen + i] != hmac.Hash[i]) throw new InvalidOperationException("stateless HMAC mismatch");
            byte[] dec2 = AesCtrXor(key, outer, frame, 12, innerLen);
            if (dec2[4] != SuiteAes128CtrHmac) throw new InvalidOperationException("stateless suite mismatch");
            inner = dec2; matched = SuiteAes128CtrHmac;
        }
        if (inner[0] != magic[0] || inner[1] != magic[1] || (inner[2] >> 4) != 5 || (inner[2] & 15) != expectedMode || (inner[3] & 1) == 0 || inner[4] != matched)
            throw new InvalidOperationException("unexpected stateless response header");
        int len = (inner[5] << 16) | (inner[6] << 8) | inner[7];
        if (innerLen != 48 + len) throw new InvalidOperationException("invalid stateless frame length");
        byte[] plain = new byte[len];
        if (len > 0) Buffer.BlockCopy(inner, 48, plain, 0, len);
        return GunzipIfNeeded(plain, (inner[3] & 8) != 0);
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
        private readonly byte[] _c2eEnc, _c2eMac, _c2eIv, _c2eHdr, _c2eHdrIv;
        private readonly byte[] _e2cEnc, _e2cMac, _e2cIv, _e2cHdr, _e2cHdrIv;
        public ulong SendSeq;
        public ulong RecvSeq;

        public SessionCodec(object connector, byte suite, byte[] clientSalt, byte[] serverSalt)
        {
            Suite = suite;
            byte[] prk = (byte[])connector.GetType().GetField("_prk", BindingFlags.Instance | BindingFlags.NonPublic).GetValue(connector);
            byte[] seed = new byte[32];
            Buffer.BlockCopy(clientSalt, 0, seed, 0, 16);
            Buffer.BlockCopy(serverSalt, 0, seed, 16, 16);
            _c2eEnc = Derive(prk, "nnep5/sess/c2e/enc", seed)[..16];
            _c2eMac = Derive(prk, "nnep5/sess/c2e/mac", seed);
            _c2eIv = Derive(prk, "nnep5/sess/c2e/iv", seed)[..12];
            _c2eHdr = Derive(prk, "nnep5/sess/c2e/hdr", seed)[..16];
            _c2eHdrIv = Derive(prk, "nnep5/sess/c2e/hiv", seed)[..12];
            _e2cEnc = Derive(prk, "nnep5/sess/e2c/enc", seed)[..16];
            _e2cMac = Derive(prk, "nnep5/sess/e2c/mac", seed);
            _e2cIv = Derive(prk, "nnep5/sess/e2c/iv", seed)[..12];
            _e2cHdr = Derive(prk, "nnep5/sess/e2c/hdr", seed)[..16];
            _e2cHdrIv = Derive(prk, "nnep5/sess/e2c/hiv", seed)[..12];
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

        private static byte[] HeaderMask(byte[] hdrKey16, byte[] hdrIv12, ulong seq)
        {
            byte[] ctr = new byte[16];
            Buffer.BlockCopy(Nonce(hdrIv12, seq), 0, ctr, 0, 12);
            ctr[15] = 1;
            byte[] ks = new byte[16];
            using var aes = Aes.Create();
            aes.KeySize = 128; aes.BlockSize = 128; aes.Mode = CipherMode.ECB; aes.Padding = PaddingMode.None; aes.Key = hdrKey16;
            using var enc = aes.CreateEncryptor();
            enc.TransformBlock(ctr, 0, 16, ks, 0);
            return ks;
        }

        public int PeekServerPayloadLen(byte[] maskedHdr9, ulong? seqOverride = null)
        {
            byte[] mask = HeaderMask(_e2cHdr, _e2cHdrIv, seqOverride ?? RecvSeq);
            byte[] plainHdr = new byte[9];
            for (int i = 0; i < 9; i++) plainHdr[i] = (byte)(maskedHdr9[i] ^ mask[i]);
            return (int)R32(plainHdr, 5);
        }

        public byte[] Seal(int mode, uint streamId, byte[] plain, int flags = 0)
        {
            byte[] frame = new byte[25 + plain.Length];
            frame[0] = (byte)(((mode & 0x0F) << 4) | (flags & 0x0F));
            W32(frame, 1, streamId);
            W32(frame, 5, (uint)plain.Length);
            ulong seq = SendSeq++;
            byte[] mask = HeaderMask(_c2eHdr, _c2eHdrIv, seq);
            for (int i = 0; i < 9; i++) frame[i] ^= mask[i];
            byte[] nonce = Nonce(_c2eIv, seq);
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
            ulong seq = RecvSeq++;
            byte[] mask = HeaderMask(_e2cHdr, _e2cHdrIv, seq);
            byte[] plainHdr = new byte[9];
            for (int i = 0; i < 9; i++) plainHdr[i] = (byte)(frame[i] ^ mask[i]);
            mode = (plainHdr[0] >> 4) & 0x0F;
            flags = plainHdr[0] & 0x0F;
            streamId = R32(plainHdr, 1);
            int len = (int)R32(plainHdr, 5);
            if (frame.Length != 25 + len) throw new InvalidOperationException("session frame length mismatch");
            byte[] nonce = Nonce(_e2cIv, seq);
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
