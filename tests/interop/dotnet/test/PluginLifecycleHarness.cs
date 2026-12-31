using System;
using System.Collections.Generic;
using System.IO;
using System.Reflection;
using System.Security.Cryptography;

public static class PluginLifecycleHarness
{
    private static Type connectorType;
    private static object connector;
    private static MethodInfo invoke;
    private static MethodInfo decode;
    private static MethodInfo encode;

    private static Dictionary<string, object> RoundTripMode(Dictionary<string, object> request, int mode)
    {
        byte[] plain = (byte[])encode.Invoke(null, new object[] { request });
        byte[] wire = TestWire.Pack(connector, mode, plain);
        byte[] response = (byte[])invoke.Invoke(connector, new object[] { wire, (int)DateTimeOffset.UtcNow.ToUnixTimeSeconds() });
        if (response == null) throw new InvalidOperationException("connector returned no response");
        return (Dictionary<string, object>)decode.Invoke(null, new object[] { TestWire.Unpack(connector, response, mode) });
    }

    private static Dictionary<string, object> RoundTrip(Dictionary<string, object> request)
    {
        return RoundTripMode(request, 0);
    }

    public static int Main(string[] args)
    {
        if (args.Length < 3)
        {
            Console.Error.WriteLine("Usage: PluginLifecycleHarness <NoOneConnector.dll> <KvEchoV1.dll> <KvEchoV2.dll> [NoOneConnector_net8.dll]");
            return 2;
        }
        int rc = VerifyConnector(args[0], args[1], args[2], "net35");
        if (rc != 0) return rc;
        if (args.Length >= 4 && !string.IsNullOrEmpty(args[3]))
        {
            rc = VerifyConnector(args[3], args[1], args[2], "net8");
            if (rc != 0) return rc;
        }
        Console.WriteLine("Verified real Assembly.Load plugin staging, nested NTLV execution, LRU access/capacity eviction, version/digest update, host_ctx/blob_stage/pinned keepalive, and unload");
        return 0;
    }

    private static int VerifyConnector(string connectorPath, string v1Path, string v2Path, string label)
    {
        Assembly assembly = Assembly.Load(File.ReadAllBytes(connectorPath));
        connectorType = assembly.GetType("NoOneConnector", true);
        connector = Activator.CreateInstance(connectorType, new object[] { new byte[32] });
        invoke = connectorType.GetMethod("HandleInboundFrame");
        decode = connectorType.GetMethod("DecodeMap");
        encode = connectorType.GetMethod("EncodeMap");

        // Verify handshake capabilities include host_ctx, blob_stage, plugin_pin, and non-empty host_id.
        var hs = RoundTripMode(new Dictionary<string, object> { { "op", "handshake" }, { "ver", 5 } }, 1);
        if ((string)hs["status"] != "ok") { Console.Error.WriteLine(label + " handshake failed"); return 30; }
        var caps = (Dictionary<string, object>)hs["capabilities"];
        if (!Convert.ToBoolean(caps["host_ctx"]) || !Convert.ToBoolean(caps["blob_stage"]) || !Convert.ToBoolean(caps["plugin_pin"]))
        {
            Console.Error.WriteLine(label + " missing micro-kernel capability flags");
            return 31;
        }
        string hostId = caps["host_id"] as string ?? "";
        if (!hostId.StartsWith("host_", StringComparison.Ordinal) || hostId.Length <= 5)
        {
            Console.Error.WriteLine(label + " invalid host_id: " + hostId);
            return 32;
        }

        byte[] first = File.ReadAllBytes(v1Path);
        var load = new Dictionary<string, object>();
        load["op"] = "plugin_load";
        load["plugin_id"] = "kv.echo";
        load["plugin_ver"] = "1.0.0";
        load["payload"] = first;
        load["sha256"] = SHA256.Create().ComputeHash(first);
        var result = RoundTrip(load);
        if ((string)result["status"] != "ok") { Console.Error.WriteLine(result["error"]); return 3; }

        var nested = new Dictionary<string, object>();
        nested["n"] = 9007199254740991L;
        nested["list"] = new List<object> { true, new byte[] { 0, 255 } };
        var exec = new Dictionary<string, object>();
        exec["op"] = "plugin_exec";
        exec["plugin_id"] = "kv.echo";
        exec["plugin_ver"] = "1.0.0";
        exec["args"] = new Dictionary<string, object> { { "msg", "hello" }, { "nested", nested } };
        result = RoundTrip(exec);
        var data = (Dictionary<string, object>)result["data"];
        var echoed = (Dictionary<string, object>)data["nested"];
        if ((string)data["ver"] != "1.0" || (int)data["invocations"] != 1 || (long)echoed["n"] != 9007199254740991L) return 4;

        exec["plugin_ver"] = "2.0.0";
        exec["payload"] = File.ReadAllBytes(v2Path);
        exec["cache"] = true;
        result = RoundTrip(exec);
        if ((string)((Dictionary<string, object>)result["data"])["ver"] != "2.0") return 5;
        exec["args"] = new Dictionary<string, object> { { "binary", new byte[] { 0, 0xff, 0x80, 0x41 } } };
        result = RoundTrip(exec);
        object binaryData = ((Dictionary<string, object>)result["data"])["data"];
        if (!(binaryData is byte[]) || !((byte[])binaryData).AsSpan().SequenceEqual(new byte[] { 0, 0xff, 0x80, 0x41 }))
        {
            Console.Error.WriteLine("binary plugin data was coerced: " + (binaryData == null ? "null" : binaryData.GetType().FullName));
            return 10;
        }
        exec["args"] = new Dictionary<string, object> { { "throw", true } };
        result = RoundTrip(exec);
        if ((string)result["status"] != "error" || (string)result["error_code"] != "exec_failed" || ((string)result["error_detail"]).IndexOf("regression dispatch exception", StringComparison.Ordinal) < 0)
        {
            Console.Error.WriteLine("dispatch exception was not bounded: status=" + result["status"] + " code=" + result["error_code"] + " detail=" + result["error_detail"]);
            return 13;
        }
        exec["args"] = new Dictionary<string, object> { { "msg", "hello" } };
        var cached = PluginList();
        if (cached.Count != 2 || !cached.Contains("kv.echo@1.0.0") || !cached.Contains("kv.echo@2.0.0"))
        {
            Console.Error.WriteLine("cache keys count=" + cached.Count + " v1=" + cached.Contains("kv.echo@1.0.0") + " v2=" + cached.Contains("kv.echo@2.0.0"));
            return 11;
        }
        exec.Remove("payload");
        result = RoundTrip(exec);
        if ((int)((Dictionary<string, object>)result["data"])["invocations"] != 4)
        {
            Console.Error.WriteLine("versioned cache lookup did not preserve the v2 instance: " + ((Dictionary<string, object>)result["data"])["invocations"]);
            return 6;
        }
        exec["plugin_ver"] = "1.0.0";
        exec["cache"] = false;
        result = RoundTrip(exec);
        if ((int)((Dictionary<string, object>)result["data"])["invocations"] != 2)
        {
            Console.Error.WriteLine("LRU hit did not preserve the v1 plugin instance: " + ((Dictionary<string, object>)result["data"])["invocations"]);
            return 12;
        }
        exec.Remove("cache");
        for (int i = 0; i < 14; i++)
        {
            var fillerLoad = new Dictionary<string, object>();
            fillerLoad["op"] = "plugin_load";
            fillerLoad["plugin_id"] = "cache.fill" + i.ToString("00");
            fillerLoad["plugin_ver"] = "1.0.0";
            fillerLoad["payload"] = first;
            result = RoundTrip(fillerLoad);
            if ((string)result["status"] != "ok") { Console.Error.WriteLine("LRU filler load failed: " + result["error"]); return 14; }
        }
        result = RoundTrip(exec);
        if ((string)result["status"] != "ok") return 15;
        foreach (string id in new string[] { "cache.insert_b", "cache.insert_c" })
        {
            var capacityLoad = new Dictionary<string, object>();
            capacityLoad["op"] = "plugin_load";
            capacityLoad["plugin_id"] = id;
            capacityLoad["plugin_ver"] = "1.0.0";
            capacityLoad["payload"] = first;
            result = RoundTrip(capacityLoad);
            if ((string)result["status"] != "ok") { Console.Error.WriteLine("LRU capacity load failed: " + result["error"]); return 16; }
        }
        var lruKeys = PluginList();
        if (lruKeys.Count != 16 || !lruKeys.Contains("kv.echo@1.0.0") || !lruKeys.Contains("cache.insert_b@1.0.0") || !lruKeys.Contains("cache.insert_c@1.0.0") || lruKeys.Contains("kv.echo@2.0.0") || lruKeys.Contains("cache.fill00@1.0.0") || lruKeys[0] != "cache.fill01@1.0.0" || lruKeys[14] != "cache.insert_b@1.0.0" || lruKeys[15] != "cache.insert_c@1.0.0")
        {
            Console.Error.WriteLine("LRU access/insertion eviction order mismatch: " + string.Join(",", lruKeys.ToArray()));
            return 17;
        }
        result = RoundTrip(new Dictionary<string, object> { { "op", "plugin_unload" }, { "plugin_id", "kv.echo" } });
        if ((string)result["status"] != "ok") return 7;
        result = RoundTrip(exec);
        if ((string)result["error_code"] != "plugin_not_staged") return 8;

        // Verify SHA-256 digest checks on plugin_load and plugin_exec for same plugin_id@plugin_ver.
        byte[] second = File.ReadAllBytes(v2Path);
        byte[] firstSha = SHA256.Create().ComputeHash(first);
        byte[] secondSha = SHA256.Create().ComputeHash(second);
        var digestLoad = new Dictionary<string, object>
        {
            { "op", "plugin_load" }, { "plugin_id", "kv.digest" }, { "plugin_ver", "1.0.0" },
            { "payload", first }, { "sha256", firstSha }
        };
        result = RoundTrip(digestLoad);
        if ((string)result["status"] != "ok" || Convert.ToBoolean(result["already_loaded"])) return 18;
        result = RoundTrip(digestLoad);
        if ((string)result["status"] != "ok" || !Convert.ToBoolean(result["already_loaded"])) return 19;
        var digestExec = new Dictionary<string, object>
        {
            { "op", "plugin_exec" }, { "plugin_id", "kv.digest" }, { "plugin_ver", "1.0.0" },
            { "sha256", secondSha }, { "args", new Dictionary<string, object> { { "msg", "mismatch" } } }
        };
        result = RoundTrip(digestExec);
        if ((string)result["status"] != "error" || (string)result["error_code"] != "plugin_version_mismatch") return 20;
        digestExec["payload"] = second;
        digestExec["cache"] = true;
        result = RoundTrip(digestExec);
        if ((string)result["status"] != "ok" || (string)((Dictionary<string, object>)result["data"])["ver"] != "2.0") return 21;

        int blobRc = VerifyBlobStage(label);
        if (blobRc != 0) return blobRc;

        int pinRc = VerifyPinnedKeepalive(first, firstSha, label);
        if (pinRc != 0) return pinRc;

        return 0;
    }

    private static int VerifyBlobStage(string label)
    {
        // Invalid total_size -> invalid_argument
        var badBegin = RoundTrip(new Dictionary<string, object> { { "op", "blob_begin" }, { "total_size", 0 } });
        if ((string)badBegin["status"] != "error" || (string)badBegin["error_code"] != "invalid_argument")
        {
            Console.Error.WriteLine(label + " blob_begin total_size=0 expected invalid_argument");
            return 40;
        }

        // Chunked blob_begin + blob_append
        byte[] payload = new byte[1024];
        for (int i = 0; i < payload.Length; i++) payload[i] = (byte)(i & 0xff);
        byte[] sha = SHA256.Create().ComputeHash(payload);
        var beginResp = RoundTrip(new Dictionary<string, object>
        {
            { "op", "blob_begin" }, { "total_size", payload.Length }, { "sha256", sha }
        });
        if ((string)beginResp["status"] != "ok" || Convert.ToInt32(beginResp["max_chunk_bytes"]) != 262144)
        {
            Console.Error.WriteLine(label + " blob_begin failed");
            return 41;
        }
        string blobId = (string)beginResp["blob_id"];
        if (string.IsNullOrEmpty(blobId) || !blobId.StartsWith("blob_", StringComparison.Ordinal))
        {
            Console.Error.WriteLine(label + " unexpected blob_id: " + blobId);
            return 42;
        }

        byte[] chunk1 = new byte[400];
        byte[] chunk2 = new byte[624];
        Buffer.BlockCopy(payload, 0, chunk1, 0, 400);
        Buffer.BlockCopy(payload, 400, chunk2, 0, 624);

        var app1 = RoundTrip(new Dictionary<string, object>
        {
            { "op", "blob_append" }, { "blob_id", blobId }, { "offset", 0 }, { "chunk", chunk1 }
        });
        if ((string)app1["status"] != "ok" || Convert.ToInt32(app1["received_bytes"]) != 400 || Convert.ToBoolean(app1["ready"]))
        {
            Console.Error.WriteLine(label + " blob_append chunk 1 mismatch");
            return 43;
        }
        var app2 = RoundTrip(new Dictionary<string, object>
        {
            { "op", "blob_append" }, { "blob_id", blobId }, { "offset", 400 }, { "chunk", chunk2 }
        });
        if ((string)app2["status"] != "ok" || Convert.ToInt32(app2["received_bytes"]) != 1024 || !Convert.ToBoolean(app2["ready"]))
        {
            Console.Error.WriteLine(label + " blob_append chunk 2 mismatch");
            return 44;
        }
        var abortDone = RoundTrip(new Dictionary<string, object> { { "op", "blob_abort" }, { "blob_id", blobId } });
        if ((string)abortDone["status"] != "ok" || !Convert.ToBoolean(abortDone["aborted"]))
        {
            Console.Error.WriteLine(label + " blob_abort cleanup failed");
            return 45;
        }

        // SHA-256 mismatch -> digest_mismatch + blob discarded
        byte[] wrongSha = (byte[])sha.Clone();
        wrongSha[0] ^= 0xff;
        var badShaBegin = RoundTrip(new Dictionary<string, object>
        {
            { "op", "blob_begin" }, { "total_size", 400 }, { "sha256", wrongSha }
        });
        if ((string)badShaBegin["status"] != "ok") return 46;
        string badBlobId = (string)badShaBegin["blob_id"];
        var badShaApp = RoundTrip(new Dictionary<string, object>
        {
            { "op", "blob_append" }, { "blob_id", badBlobId }, { "offset", 0 }, { "chunk", chunk1 }
        });
        if ((string)badShaApp["status"] != "error" || (string)badShaApp["error_code"] != "digest_mismatch")
        {
            Console.Error.WriteLine(label + " expected digest_mismatch on bad sha256");
            return 47;
        }
        var afterMismatchAbort = RoundTrip(new Dictionary<string, object> { { "op", "blob_abort" }, { "blob_id", badBlobId } });
        if ((string)afterMismatchAbort["status"] != "ok" || Convert.ToBoolean(afterMismatchAbort["aborted"]))
        {
            Console.Error.WriteLine(label + " mismatched blob was not discarded");
            return 48;
        }

        // Opportunistic sweep on plugin_list and handshake
        var ttlBegin1 = RoundTrip(new Dictionary<string, object> { { "op", "blob_begin" }, { "total_size", 64 }, { "ttl_ms", 20 } });
        if ((string)ttlBegin1["status"] != "ok") return 49;
        string ttlId1 = (string)ttlBegin1["blob_id"];
        System.Threading.Thread.Sleep(60);
        PluginList();
        var afterListSweep = RoundTrip(new Dictionary<string, object> { { "op", "blob_abort" }, { "blob_id", ttlId1 } });
        if (Convert.ToBoolean(afterListSweep["aborted"]))
        {
            Console.Error.WriteLine(label + " plugin_list did not sweep expired blob");
            return 50;
        }

        var ttlBegin2 = RoundTrip(new Dictionary<string, object> { { "op", "blob_begin" }, { "total_size", 64 }, { "ttl_ms", 20 } });
        if ((string)ttlBegin2["status"] != "ok") return 51;
        string ttlId2 = (string)ttlBegin2["blob_id"];
        System.Threading.Thread.Sleep(60);
        RoundTripMode(new Dictionary<string, object> { { "op", "handshake" }, { "ver", 5 } }, 1);
        var afterHsSweep = RoundTrip(new Dictionary<string, object> { { "op", "blob_abort" }, { "blob_id", ttlId2 } });
        if (Convert.ToBoolean(afterHsSweep["aborted"]))
        {
            Console.Error.WriteLine(label + " handshake did not sweep expired blob");
            return 52;
        }
        return 0;
    }

    private static int VerifyPinnedKeepalive(byte[] v1Bytes, byte[] v1Sha, string label)
    {
        RoundTrip(new Dictionary<string, object> { { "op", "plugin_unload" }, { "plugin_id", "*" }, { "internal", true } });

        var loadPinned = RoundTrip(new Dictionary<string, object>
        {
            { "op", "plugin_load" }, { "plugin_id", "kv.pinned" }, { "plugin_ver", "1.0.0" },
            { "payload", v1Bytes }, { "sha256", v1Sha }, { "pinned", true }
        });
        if ((string)loadPinned["status"] != "ok" || !Convert.ToBoolean(loadPinned["pinned"]))
        {
            Console.Error.WriteLine(label + " plugin_load pinned=true failed");
            return 60;
        }

        var execPinned = RoundTrip(new Dictionary<string, object>
        {
            { "op", "plugin_exec" }, { "plugin_id", "kv.execpin" }, { "plugin_ver", "1.0.0" },
            { "payload", v1Bytes }, { "cache", true }, { "pinned", true },
            { "args", new Dictionary<string, object> { { "msg", "pin" } } }
        });
        if ((string)execPinned["status"] != "ok")
        {
            Console.Error.WriteLine(label + " plugin_exec cache=true pinned=true failed");
            return 61;
        }

        if (!IsPluginPinned("kv.pinned") || !IsPluginPinned("kv.execpin"))
        {
            Console.Error.WriteLine(label + " plugin_list did not report pinned=true");
            return 62;
        }

        // plugin_exec on cached entry with payload omitted honors pinned=true/false
        var execUnpinCached = RoundTrip(new Dictionary<string, object>
        {
            { "op", "plugin_exec" }, { "plugin_id", "kv.pinned" }, { "plugin_ver", "1.0.0" },
            { "pinned", false },
            { "args", new Dictionary<string, object> { { "msg", "unpin-via-exec" } } }
        });
        if ((string)execUnpinCached["status"] != "ok" || IsPluginPinned("kv.pinned"))
        {
            Console.Error.WriteLine(label + " plugin_exec without payload did not unpin cached entry");
            return 64;
        }
        var execRepinCached = RoundTrip(new Dictionary<string, object>
        {
            { "op", "plugin_exec" }, { "plugin_id", "kv.pinned" }, { "plugin_ver", "1.0.0" },
            { "pinned", true },
            { "args", new Dictionary<string, object> { { "msg", "repin-via-exec" } } }
        });
        if ((string)execRepinCached["status"] != "ok" || !IsPluginPinned("kv.pinned"))
        {
            Console.Error.WriteLine(label + " plugin_exec without payload did not repin cached entry");
            return 64;
        }

        // Internal dotnet.container.* plugin survives plugin_unload "*" when internal=false
        var loadInternalContainer = RoundTrip(new Dictionary<string, object>
        {
            { "op", "plugin_load" }, { "plugin_id", "dotnet.container.probe" }, { "plugin_ver", "1.0.0" },
            { "payload", v1Bytes }, { "sha256", v1Sha }, { "internal", true }
        });
        if ((string)loadInternalContainer["status"] != "ok")
        {
            Console.Error.WriteLine(label + " failed loading internal dotnet.container.probe");
            return 65;
        }

        // Toggle plugin_pin false -> true and reject unknown plugin_id
        var unpinResp = RoundTrip(new Dictionary<string, object> { { "op", "plugin_pin" }, { "plugin_id", "kv.pinned" }, { "pinned", false } });
        if ((string)unpinResp["status"] != "ok" || Convert.ToBoolean(unpinResp["pinned"]) || IsPluginPinned("kv.pinned"))
        {
            Console.Error.WriteLine(label + " plugin_pin false failed");
            return 63;
        }
        var repinResp = RoundTrip(new Dictionary<string, object> { { "op", "plugin_pin" }, { "plugin_id", "kv.pinned" }, { "pinned", true } });
        if ((string)repinResp["status"] != "ok" || !Convert.ToBoolean(repinResp["pinned"]) || !IsPluginPinned("kv.pinned"))
        {
            Console.Error.WriteLine(label + " plugin_pin true failed");
            return 64;
        }
        var missingPin = RoundTrip(new Dictionary<string, object> { { "op", "plugin_pin" }, { "plugin_id", "kv.missing" }, { "pinned", true } });
        if ((string)missingPin["status"] != "error" || (string)missingPin["error_code"] != "plugin_not_staged")
        {
            Console.Error.WriteLine(label + " plugin_pin missing expected plugin_not_staged");
            return 65;
        }

        // Fill cache beyond cap=16 -> pinned entries must survive LRU eviction
        for (int i = 0; i < 18; i++)
        {
            var fill = RoundTrip(new Dictionary<string, object>
            {
                { "op", "plugin_load" }, { "plugin_id", "pin.fill" + i.ToString("00") }, { "plugin_ver", "1.0.0" },
                { "payload", v1Bytes }, { "sha256", v1Sha }
            });
            if ((string)fill["status"] != "ok")
            {
                Console.Error.WriteLine(label + " pin filler load failed at " + i);
                return 66;
            }
        }
        var afterFill = PluginList();
        if (afterFill.Count != 17 || !afterFill.Contains("kv.pinned@1.0.0") || !afterFill.Contains("kv.execpin@1.0.0") || !afterFill.Contains("dotnet.container.probe@1.0.0"))
        {
            Console.Error.WriteLine(label + " LRU eviction did not skip pinned/internal entries: " + string.Join(",", afterFill.ToArray()));
            return 67;
        }

        // plugin_unload "*" skips pinned and dotnet.container.* internal entries when internal is omitted/false
        var unloadAll = RoundTrip(new Dictionary<string, object> { { "op", "plugin_unload" }, { "plugin_id", "*" } });
        if ((string)unloadAll["status"] != "ok" || Convert.ToInt32(unloadAll["unloaded"]) != 14)
        {
            Console.Error.WriteLine(label + " plugin_unload * unloaded=" + unloadAll["unloaded"]);
            return 68;
        }
        var afterWildcard = PluginList();
        if (afterWildcard.Count != 3 || !afterWildcard.Contains("kv.pinned@1.0.0") || !afterWildcard.Contains("kv.execpin@1.0.0") || !afterWildcard.Contains("dotnet.container.probe@1.0.0"))
        {
            Console.Error.WriteLine(label + " plugin_unload * evicted pinned or internal dotnet.container entries");
            return 69;
        }

        // Explicit plugin_unload by plugin_id unloads pinned entry
        var unloadExplicit = RoundTrip(new Dictionary<string, object> { { "op", "plugin_unload" }, { "plugin_id", "kv.execpin" } });
        if ((string)unloadExplicit["status"] != "ok" || Convert.ToInt32(unloadExplicit["unloaded"]) != 1)
        {
            Console.Error.WriteLine(label + " explicit unload of pinned entry failed");
            return 70;
        }
        var afterExplicit = PluginList();
        if (afterExplicit.Count != 2 || !afterExplicit.Contains("kv.pinned@1.0.0") || !afterExplicit.Contains("dotnet.container.probe@1.0.0"))
        {
            Console.Error.WriteLine(label + " explicit unload mismatch");
            return 71;
        }

        // plugin_unload "*" with internal=true unloads remaining pinned and internal entries
        var unloadInternal = RoundTrip(new Dictionary<string, object> { { "op", "plugin_unload" }, { "plugin_id", "*" }, { "internal", true } });
        if ((string)unloadInternal["status"] != "ok" || Convert.ToInt32(unloadInternal["unloaded"]) != 2 || PluginList().Count != 0)
        {
            Console.Error.WriteLine(label + " plugin_unload * internal=true did not unload pinned/internal entries");
            return 72;
        }
        return 0;
    }

    private static bool IsPluginPinned(string pluginId)
    {
        var response = RoundTrip(new Dictionary<string, object> { { "op", "plugin_list" } });
        var details = (List<object>)response["plugin_details"];
        foreach (object raw in details)
        {
            var entry = (Dictionary<string, object>)raw;
            if ((string)entry["plugin_id"] == pluginId)
            {
                return Convert.ToBoolean(entry["pinned"]);
            }
        }
        return false;
    }

    private static List<string> PluginList()
    {
        var response = RoundTrip(new Dictionary<string, object> { { "op", "plugin_list" } });
        var keys = new List<string>();
        foreach (object key in (List<object>)response["plugins"]) keys.Add((string)key);
        if (Convert.ToInt32(response["cache_count"]) != keys.Count)
            throw new InvalidOperationException("plugin_list cache_count mismatch: " + response["cache_count"] + " vs " + keys.Count);
        if (Convert.ToInt32(response["cache_cap"]) != 16 || Convert.ToInt32(response["cache_max_bytes"]) != 4194304 || Convert.ToInt32(response["max_payload_bytes"]) != 262144)
            throw new InvalidOperationException("plugin_list limits mismatch");
        var details = (List<object>)response["plugin_details"];
        if (details.Count != keys.Count)
            throw new InvalidOperationException("plugin_list plugin_details count mismatch");
        long sumSize = 0;
        foreach (object raw in details)
        {
            var entry = (Dictionary<string, object>)raw;
            int size = Convert.ToInt32(entry["size"]);
            string sha = (string)entry["sha256"];
            if (string.IsNullOrEmpty((string)entry["plugin_id"]) || string.IsNullOrEmpty((string)entry["plugin_ver"]) || size <= 0 || sha == null || sha.Length != 64 || Convert.ToInt64(entry["hits"]) < 0)
                throw new InvalidOperationException("plugin_list detail entry malformed");
            sumSize += size;
        }
        if (Convert.ToInt64(response["cache_bytes"]) != sumSize)
            throw new InvalidOperationException("plugin_list cache_bytes mismatch: " + response["cache_bytes"] + " vs " + sumSize);
        return keys;
    }

    private static byte[] Decrypt(byte[] wire)
    {
        return TestWire.Unpack(connector, wire, 0);
    }
}
