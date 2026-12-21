using System;
using System.Collections;
using System.Collections.Generic;
using System.Data;
using System.Data.Common;
using System.Globalization;
using System.IO;
using System.IO.Compression;
using System.Reflection;
using System.Runtime.InteropServices;
using System.Text;
using System.Text.Json;
using System.Xml;

/// <summary>
/// NoOne Site Database Inspector Plugin (db.inspector v1.0.0) for .NET 8+ Core.
/// Zero external NuGet dependencies; uses System.Text.Json for appsettings*.json parsing.
/// </summary>
public sealed class NoOnePlugin
{
    private const int DefMaxFiles = 64;
    private const int MaxMaxFiles = 256;
    private const int MaxScanDepth = 4;
    private const long MaxConfigBytes = 262144L;
    private const int MaxCandidates = 128;

    private sealed class Candidate
    {
        public string SourceType = "";
        public string SourceDetail = "";
        public string Confidence = "medium";
        public string Engine = "";
        public string NameHint = "";
        public string Host = "";
        public int Port;
        public string Database = "";
        public string Schema = "";
        public string Path = "";
        public string Username = "";
        public string Password = "";
        public string Url = "";
        public string ConnectionString = "";
        public string DriverClass = "";
        public List<string> DriverLibs = new List<string>();
        public string PoolType = "";
        public Dictionary<string, string> Properties = new Dictionary<string, string>(StringComparer.Ordinal);
    }

    private sealed class DriverInfo
    {
        public string DriverClass = "";
        public string JarPath = "";
        public string EngineHint = "";
        public string Provider = "";
        public string Backend = "adonet";
    }

    public override bool Equals(object obj)
    {
        if (object.ReferenceEquals(this, obj)) return true;
        object[] ctx = obj as object[];
        if (ctx == null || ctx.Length < 1) return false;
        string action = ctx[0] as string;
        if (action == "close") return true;
        if (action != "exec" || ctx.Length < 3) return false;

        Dictionary<string, object> nestedArgs = ctx[1] as Dictionary<string, object>;
        Dictionary<string, object> nestedOut = ctx[2] as Dictionary<string, object>;
        if (nestedArgs != null && nestedOut != null)
        {
            ExecuteSafe(nestedArgs, nestedOut, false);
            return true;
        }
        Dictionary<string, byte[]> legacyArgs = ctx[1] as Dictionary<string, byte[]>;
        Dictionary<string, byte[]> legacyOut = ctx[2] as Dictionary<string, byte[]>;
        if (legacyArgs != null && legacyOut != null)
        {
            ExecuteSafe(legacyArgs, legacyOut, true);
            return true;
        }
        return false;
    }

    public override int GetHashCode() { return 0x4442494E; }

    private static void ExecuteSafe(IDictionary args, IDictionary outMap, bool bin)
    {
        try
        {
            string action = ArgStr(args, "a", "inspect").Trim().ToLowerInvariant();
            if (action.Length == 0) action = "inspect";
            if (action != "inspect")
            {
                EmitError(outMap, bin, "invalid_argument", "unsupported action: " + action);
                return;
            }
            RunInspect(args, outMap, bin);
        }
        catch (Exception ex)
        {
            EmitError(outMap, bin, "inspect_failed", FormatException(ex));
        }
    }

    private static void RunInspect(IDictionary args, IDictionary outMap, bool bin)
    {
        long t0 = DateTimeOffset.UtcNow.ToUnixTimeMilliseconds();
        List<string> roots = NormalizeRoots(ArgRoots(args));
        int maxFiles = Math.Clamp(ArgInt(args, "max_files", DefMaxFiles), 1, MaxMaxFiles);

        List<Candidate> candidates = new List<Candidate>();
        List<DriverInfo> drivers = new List<DriverInfo>();
        List<string> warnings = new List<string>();

        try { DiscoverProviders(drivers); }
        catch (Exception ex) { warnings.Add("provider discovery: " + FormatException(ex)); }

        try { InspectConfigurationManager(candidates); }
        catch (Exception ex) { warnings.Add("ConfigurationManager inspection: " + FormatException(ex)); }

        try { InspectEnvironment(candidates); }
        catch (Exception ex) { warnings.Add("environment inspection: " + FormatException(ex)); }

        try { InspectFilesystem(roots, maxFiles, candidates); }
        catch (Exception ex) { warnings.Add("filesystem inspection: " + FormatException(ex)); }

        List<Candidate> finalList = FinalizeCandidates(candidates, drivers, roots);

        StringBuilder sb = new StringBuilder(2048);
        sb.Append("{\"kind\":\"site_db_inspection\",\"runtime\":{\"language\":\"dotnet\",\"version\":");
        AppendJsonStr(sb, RuntimeInformation.FrameworkDescription);
        sb.Append(",\"os\":");
        AppendJsonStr(sb, RuntimeInformation.OSDescription);
        sb.Append("},\"candidates\":[");
        for (int i = 0; i < finalList.Count; i++)
        {
            if (i > 0) sb.Append(',');
            AppendCandidateJson(sb, finalList[i]);
        }
        sb.Append("],\"available_drivers\":[");
        for (int i = 0; i < drivers.Count; i++)
        {
            if (i > 0) sb.Append(',');
            AppendDriverJson(sb, drivers[i]);
        }
        sb.Append("],\"warnings\":[");
        for (int i = 0; i < warnings.Count; i++)
        {
            if (i > 0) sb.Append(',');
            AppendJsonStr(sb, warnings[i]);
        }
        sb.Append("],\"elapsed_ms\":").Append(DateTimeOffset.UtcNow.ToUnixTimeMilliseconds() - t0).Append('}');
        EmitSuccess(outMap, bin, sb.ToString());
    }

    private static void DiscoverProviders(List<DriverInfo> drivers)
    {
        HashSet<string> seen = new HashSet<string>(StringComparer.OrdinalIgnoreCase);

        try
        {
            foreach (string inv in DbProviderFactories.GetProviderInvariantNames())
            {
                if (string.IsNullOrEmpty(inv) || !seen.Add(inv)) continue;
                drivers.Add(new DriverInfo
                {
                    Provider = inv,
                    EngineHint = InferEngineFromProvider(inv),
                    Backend = "adonet"
                });
            }
        }
        catch { }

        string[] knownDlls = new string[] {
            "MySqlConnector.dll", "MySql.Data.dll", "Npgsql.dll",
            "Microsoft.Data.SqlClient.dll", "System.Data.SqlClient.dll",
            "Microsoft.Data.Sqlite.dll", "System.Data.SQLite.dll",
            "Oracle.ManagedDataAccess.dll", "DmProvider.dll", "Kdbndp.dll"
        };
        List<string> probeDirs = new List<string>();
        try
        {
            string baseDir = AppDomain.CurrentDomain.BaseDirectory;
            if (!string.IsNullOrEmpty(baseDir) && Directory.Exists(baseDir))
            {
                probeDirs.Add(baseDir);
                string binSub = Path.Combine(baseDir, "bin");
                if (Directory.Exists(binSub)) probeDirs.Add(binSub);
            }
        }
        catch { }

        foreach (string dir in probeDirs)
        {
            foreach (string dll in knownDlls)
            {
                string full = Path.Combine(dir, dll);
                if (!File.Exists(full)) continue;
                string prov = Path.GetFileNameWithoutExtension(dll);
                if (!seen.Add("dll:" + prov)) continue;
                drivers.Add(new DriverInfo
                {
                    Provider = prov,
                    JarPath = full,
                    EngineHint = InferEngineFromProvider(prov),
                    Backend = "adonet"
                });
            }
        }
    }

    private static void InspectConfigurationManager(List<Candidate> candidates)
    {
        Type cmType = null;
        try
        {
            foreach (Assembly asm in AppDomain.CurrentDomain.GetAssemblies())
            {
                cmType = asm.GetType("System.Configuration.ConfigurationManager", false);
                if (cmType != null) break;
            }
        }
        catch { }
        if (cmType == null) return;

        try
        {
            PropertyInfo csProp = cmType.GetProperty("ConnectionStrings", BindingFlags.Public | BindingFlags.Static);
            IEnumerable csColl = csProp?.GetValue(null, null) as IEnumerable;
            if (csColl != null)
            {
                foreach (object item in csColl)
                {
                    if (item == null) continue;
                    string name = GetPropStr(item, "Name");
                    string cs = GetPropStr(item, "ConnectionString");
                    string prov = GetPropStr(item, "ProviderName");
                    if (string.IsNullOrEmpty(cs)) continue;
                    Candidate c = NewCandidate("framework_config", "ConfigurationManager.ConnectionStrings:" + name, "high");
                    c.NameHint = name;
                    c.ConnectionString = cs;
                    if (!string.IsNullOrEmpty(prov)) c.Properties["provider_name"] = prov;
                    c.Engine = InferEngineFromProvider(prov);
                    candidates.Add(c);
                }
            }
        }
        catch { }
    }

    private static void InspectEnvironment(List<Candidate> candidates)
    {
        IDictionary env = Environment.GetEnvironmentVariables();
        if (env == null) return;
        Dictionary<string, string> kv = new Dictionary<string, string>(StringComparer.OrdinalIgnoreCase);
        foreach (DictionaryEntry de in env)
        {
            string k = Convert.ToString(de.Key, CultureInfo.InvariantCulture);
            string v = Convert.ToString(de.Value, CultureInfo.InvariantCulture);
            if (!string.IsNullOrEmpty(k) && !string.IsNullOrEmpty(v)) kv[k] = v;
        }
        ExtractFromEnvMap(kv, "env_var", "env:", "high", candidates);
    }

    private static void ExtractFromEnvMap(Dictionary<string, string> kv, string sourceType, string detailPrefix, string conf, List<Candidate> candidates)
    {
        Dictionary<string, Dictionary<string, string>> groups = new Dictionary<string, Dictionary<string, string>>(StringComparer.OrdinalIgnoreCase);

        foreach (KeyValuePair<string, string> entry in kv)
        {
            string k = entry.Key.Trim();
            string v = entry.Value.Trim();
            if (k.Length == 0 || v.Length == 0) continue;

            if (k.StartsWith("ConnectionStrings__", StringComparison.OrdinalIgnoreCase) || k.StartsWith("ConnectionStrings:", StringComparison.OrdinalIgnoreCase))
            {
                int sep = k.StartsWith("ConnectionStrings__", StringComparison.OrdinalIgnoreCase) ? "ConnectionStrings__".Length : "ConnectionStrings:".Length;
                string name = k.Substring(sep);
                Candidate c = NewCandidate(sourceType, detailPrefix + k, conf);
                c.NameHint = name.Length > 0 ? name : k;
                if (LooksLikeDbUrl(v)) c.Url = v;
                else c.ConnectionString = v;
                candidates.Add(c);
                continue;
            }

            string up = k.ToUpperInvariant();
            if (up == "PGHOST" || up == "PGPORT" || up == "PGDATABASE" || up == "PGUSER" || up == "PGPASSWORD")
            {
                PutGroupField(groups, "PG", up.Substring(2), v, k);
                continue;
            }

            if (LooksLikeDbUrl(v))
            {
                string pfx = ExtractUrlPrefix(up);
                if (pfx.Length > 0) PutGroupField(groups, pfx, "URL", v, k);
                else
                {
                    Candidate c = NewCandidate(sourceType, detailPrefix + k, conf);
                    c.NameHint = k;
                    c.Url = v;
                    candidates.Add(c);
                }
                continue;
            }

            if (LooksLikeConnString(v))
            {
                Candidate c = NewCandidate(sourceType, detailPrefix + k, conf);
                c.NameHint = k;
                c.ConnectionString = v;
                candidates.Add(c);
                continue;
            }

            if (SplitEnvPrefixField(up, out string pfx2, out string fld2))
            {
                PutGroupField(groups, pfx2, fld2, v, k);
            }
        }

        foreach (KeyValuePair<string, Dictionary<string, string>> ge in groups)
        {
            string prefix = ge.Key;
            Dictionary<string, string> g = ge.Value;
            string url = FirstDictStr(g, new string[] { "JDBC_URL", "URL", "URI", "DSN" });
            string cs = FirstDictStr(g, new string[] { "CONNECTION_STRING", "CONNSTR" });
            string host = FirstDictStr(g, new string[] { "HOST", "HOSTNAME", "SERVER" });
            string portStr = FirstDictStr(g, new string[] { "PORT" });
            string db = FirstDictStr(g, new string[] { "DATABASE", "DB", "DBNAME", "NAME" });
            string schema = FirstDictStr(g, new string[] { "SCHEMA" });
            string path = FirstDictStr(g, new string[] { "PATH", "FILE" });
            string user = FirstDictStr(g, new string[] { "USERNAME", "USER", "UID" });
            string pass = FirstDictStr(g, new string[] { "PASSWORD", "PASS", "PWD" });

            bool strong = url.Length > 0 || cs.Length > 0 || path.Length > 0
                || (host.Length > 0 && (IsKnownDbPrefix(prefix) || db.Length > 0 || user.Length > 0 || pass.Length > 0 || portStr.Length > 0));
            if (!strong) continue;

            string keys = g.TryGetValue("__keys__", out string ks) ? ks : (prefix + "_*");
            Candidate c = NewCandidate(sourceType, detailPrefix + keys, conf);
            c.NameHint = prefix.ToLowerInvariant();
            c.Engine = InferEngineFromPrefix(prefix);
            c.Url = url;
            c.ConnectionString = cs;
            c.Host = host;
            c.Port = ParsePort(portStr);
            c.Database = db;
            c.Schema = schema;
            c.Path = path;
            c.Username = user;
            c.Password = pass;
            candidates.Add(c);
        }
    }

    private static void InspectFilesystem(List<string> roots, int maxFiles, List<Candidate> candidates)
    {
        List<string> scanRoots = new List<string>();
        if (roots.Count > 0)
        {
            foreach (string r in roots)
            {
                if (Directory.Exists(r) || File.Exists(r)) scanRoots.Add(r);
            }
        }
        else
        {
            try
            {
                string baseDir = AppDomain.CurrentDomain.BaseDirectory;
                if (!string.IsNullOrEmpty(baseDir) && Directory.Exists(baseDir)) AddUniqueDir(scanRoots, baseDir);
            }
            catch { }
            try
            {
                string cwd = Environment.CurrentDirectory;
                if (!string.IsNullOrEmpty(cwd) && Directory.Exists(cwd)) AddUniqueDir(scanRoots, cwd);
            }
            catch { }
        }

        int scanned = 0;
        int visitedEntries = 0;
        int maxVisited = Math.Max(maxFiles * 16, 512);
        HashSet<string> visited = new HashSet<string>(StringComparer.OrdinalIgnoreCase);
        foreach (string r in scanRoots)
        {
            if (scanned >= maxFiles || visitedEntries >= maxVisited || candidates.Count >= MaxCandidates) break;
            WalkFs(r, 0, maxFiles, maxVisited, ref scanned, ref visitedEntries, visited, candidates);
        }
    }

    private static bool IsReparsePoint(string path)
    {
        try
        {
            return (File.GetAttributes(path) & FileAttributes.ReparsePoint) != 0;
        }
        catch
        {
            return true;
        }
    }

    private static void WalkFs(string node, int depth, int maxFiles, int maxVisited, ref int scanned, ref int visitedEntries, HashSet<string> visited, List<Candidate> candidates)
    {
        if (scanned >= maxFiles || visitedEntries >= maxVisited || candidates.Count >= MaxCandidates) return;
        if (IsReparsePoint(node)) return;
        visitedEntries++;
        if (File.Exists(node))
        {
            InspectSingleFile(node, ref scanned, candidates);
            return;
        }
        if (!Directory.Exists(node) || depth > MaxScanDepth) return;
        string full = SafeFullPath(node);
        if (!visited.Add(full)) return;

        string dirName = Path.GetFileName(full.TrimEnd(Path.DirectorySeparatorChar, Path.AltDirectorySeparatorChar)).ToLowerInvariant();
        if (depth > 0 && (dirName == ".git" || dirName == "node_modules" || dirName == "obj" || dirName == "logs")) return;

        try
        {
            foreach (string f in Directory.GetFiles(full))
            {
                if (scanned >= maxFiles || visitedEntries >= maxVisited || candidates.Count >= MaxCandidates) break;
                visitedEntries++;
                if (IsReparsePoint(f)) continue;
                InspectSingleFile(f, ref scanned, candidates);
            }
        }
        catch { }

        if (depth < MaxScanDepth)
        {
            try
            {
                foreach (string d in Directory.GetDirectories(full))
                {
                    if (scanned >= maxFiles || visitedEntries >= maxVisited || candidates.Count >= MaxCandidates) break;
                    if (IsReparsePoint(d))
                    {
                        visitedEntries++;
                        continue;
                    }
                    WalkFs(d, depth + 1, maxFiles, maxVisited, ref scanned, ref visitedEntries, visited, candidates);
                }
            }
            catch { }
        }
    }

    private static void InspectSingleFile(string filePath, ref int scanned, List<Candidate> candidates)
    {
        string name = Path.GetFileName(filePath);
        string low = name.ToLowerInvariant();

        if (low.EndsWith(".sqlite") || low.EndsWith(".sqlite3") || low.EndsWith(".db"))
        {
            if (!HasSqliteHeader(filePath)) return;
            Candidate c = NewCandidate("local_db_file", filePath, "high");
            c.Engine = "sqlite";
            c.NameHint = name;
            c.Path = filePath;
            c.ConnectionString = "Data Source=" + filePath;
            candidates.Add(c);
            return;
        }

        bool isAppSettings = low == "appsettings.json" || (low.StartsWith("appsettings.") && low.EndsWith(".json"));
        bool isXmlConfig = low == "web.config" || low == "app.config" || low == "connectionstrings.config"
            || low.EndsWith(".exe.config") || low.EndsWith(".dll.config");
        bool isEnvFile = low == ".env" || low.StartsWith(".env.");
        if (!isAppSettings && !isXmlConfig && !isEnvFile) return;

        try
        {
            FileInfo fi = new FileInfo(filePath);
            if (!fi.Exists || fi.Length <= 0 || fi.Length > MaxConfigBytes) return;
            scanned++;
            string text = ReadTextBounded(filePath, (int)MaxConfigBytes);
            if (string.IsNullOrEmpty(text)) return;
            if (isAppSettings) ParseAppSettingsJson(text, filePath, candidates);
            else if (isXmlConfig) ParseDotNetXmlConfig(text, filePath, candidates);
            else if (isEnvFile) ParseDotEnvFile(text, filePath, candidates);
        }
        catch { }
    }

    private static string ReadTextBounded(string filePath, int maxBytes)
    {
        try
        {
            using (FileStream fs = new FileStream(filePath, FileMode.Open, FileAccess.Read, FileShare.ReadWrite))
            {
                byte[] buf = new byte[maxBytes];
                int total = 0;
                while (total < maxBytes)
                {
                    int n = fs.Read(buf, total, maxBytes - total);
                    if (n <= 0) break;
                    total += n;
                }
                if (total <= 0) return "";
                int offset = 0;
                if (total >= 3 && buf[0] == 0xEF && buf[1] == 0xBB && buf[2] == 0xBF) offset = 3;
                return Encoding.UTF8.GetString(buf, offset, total - offset);
            }
        }
        catch
        {
            return "";
        }
    }

    private static void ParseAppSettingsJson(string text, string filePath, List<Candidate> candidates)
    {
        try
        {
            JsonDocumentOptions opts = new JsonDocumentOptions { CommentHandling = JsonCommentHandling.Skip, AllowTrailingCommas = true };
            using (JsonDocument doc = JsonDocument.Parse(text, opts))
            {
                if (doc.RootElement.ValueKind != JsonValueKind.Object) return;
                foreach (JsonProperty prop in doc.RootElement.EnumerateObject())
                {
                    if (string.Equals(prop.Name, "ConnectionStrings", StringComparison.OrdinalIgnoreCase) && prop.Value.ValueKind == JsonValueKind.Object)
                    {
                        foreach (JsonProperty csProp in prop.Value.EnumerateObject())
                        {
                            if (csProp.Value.ValueKind != JsonValueKind.String) continue;
                            string v = csProp.Value.GetString() ?? "";
                            if (v.Length == 0) continue;
                            Candidate c = NewCandidate("framework_config", filePath + "#ConnectionStrings:" + csProp.Name, "high");
                            c.NameHint = csProp.Name;
                            if (LooksLikeDbUrl(v)) c.Url = v;
                            else c.ConnectionString = v;
                            candidates.Add(c);
                        }
                    }
                    else if (prop.Value.ValueKind == JsonValueKind.String)
                    {
                        string v = prop.Value.GetString() ?? "";
                        if (LooksLikeDbUrl(v) || LooksLikeConnString(v))
                        {
                            Candidate c = NewCandidate("framework_config", filePath + "#" + prop.Name, "medium");
                            c.NameHint = prop.Name;
                            if (LooksLikeDbUrl(v)) c.Url = v;
                            else c.ConnectionString = v;
                            candidates.Add(c);
                        }
                    }
                }
            }
        }
        catch { }
    }

    private static void ParseDotNetXmlConfig(string text, string filePath, List<Candidate> candidates)
    {
        try
        {
            XmlDocument doc = new XmlDocument { XmlResolver = null };
            doc.LoadXml(text);

            XmlNodeList csAdds = doc.SelectNodes("//connectionStrings/add");
            if (csAdds != null)
            {
                foreach (XmlNode node in csAdds)
                {
                    if (node.Attributes == null) continue;
                    string name = GetXmlAttr(node, "name");
                    string cs = GetXmlAttr(node, "connectionString");
                    string prov = GetXmlAttr(node, "providerName");
                    if (string.IsNullOrEmpty(cs)) continue;
                    Candidate c = NewCandidate("framework_config", filePath + "#connectionStrings:" + name, "high");
                    c.NameHint = name;
                    c.ConnectionString = cs;
                    c.Engine = InferEngineFromProvider(prov);
                    if (!string.IsNullOrEmpty(prov)) c.Properties["provider_name"] = prov;
                    candidates.Add(c);
                }
            }

            XmlNodeList asAdds = doc.SelectNodes("//appSettings/add");
            if (asAdds != null)
            {
                Dictionary<string, string> kv = new Dictionary<string, string>(StringComparer.OrdinalIgnoreCase);
                foreach (XmlNode node in asAdds)
                {
                    if (node.Attributes == null) continue;
                    string k = GetXmlAttr(node, "key");
                    string v = GetXmlAttr(node, "value");
                    if (!string.IsNullOrEmpty(k) && !string.IsNullOrEmpty(v)) kv[k] = v;
                }
                ExtractFromEnvMap(kv, "config_file", filePath + "#", "medium", candidates);
            }
        }
        catch { }
    }

    private static void ParseDotEnvFile(string text, string filePath, List<Candidate> candidates)
    {
        Dictionary<string, string> kv = new Dictionary<string, string>(StringComparer.OrdinalIgnoreCase);
        string[] lines = text.Split(new char[] { '\r', '\n' }, StringSplitOptions.RemoveEmptyEntries);
        foreach (string rawLine in lines)
        {
            string line = rawLine.Trim();
            if (line.Length == 0 || line.StartsWith("#")) continue;
            if (line.StartsWith("export ")) line = line.Substring(7).Trim();
            int eq = line.IndexOf('=');
            if (eq <= 0) continue;
            string k = line.Substring(0, eq).Trim();
            string v = Unquote(line.Substring(eq + 1).Trim());
            if (k.Length > 0 && v.Length > 0) kv[k] = v;
        }
        ExtractFromEnvMap(kv, "config_file", filePath + "#", "high", candidates);
    }

    private static List<Candidate> FinalizeCandidates(List<Candidate> raw, List<DriverInfo> drivers, List<string> roots)
    {
        List<Candidate> outList = new List<Candidate>();
        HashSet<string> seen = new HashSet<string>(StringComparer.Ordinal);
        foreach (Candidate c in raw)
        {
            if (outList.Count >= MaxCandidates) break;
            EnrichCandidate(c);

            if (roots.Count > 0)
            {
                if (!string.IsNullOrEmpty(c.Path) && !IsPathUnderRoots(c.Path, roots)) continue;
                if (c.SourceType == "local_db_file" || c.SourceType == "config_file" ||
                    (c.SourceType == "framework_config" && !c.SourceDetail.StartsWith("ConfigurationManager", StringComparison.OrdinalIgnoreCase)))
                {
                    int hash = c.SourceDetail.IndexOf('#');
                    string fpart = hash > 0 ? c.SourceDetail.Substring(0, hash) : c.SourceDetail;
                    if (!IsPathUnderRoots(fpart, roots)) continue;
                }
            }

            string key = c.Engine + "|" + c.Url + "|" + c.ConnectionString + "|" + c.Host + "|" + c.Port + "|" + c.Database + "|" + c.Path + "|" + c.Username + "|" + c.SourceType;
            if (!seen.Add(key)) continue;
            outList.Add(c);
        }
        return outList;
    }

    private static void EnrichCandidate(Candidate c)
    {
        if (!string.IsNullOrEmpty(c.ConnectionString)) ParseConnStringIntoCandidate(c.ConnectionString, c);
        if (!string.IsNullOrEmpty(c.Url)) ParseUrlIntoCandidate(c.Url, c);
        if (string.IsNullOrEmpty(c.Engine)) c.Engine = "generic";
    }

    private static List<string> SplitConnStringParts(string cs)
    {
        List<string> parts = new List<string>();
        if (string.IsNullOrEmpty(cs)) return parts;
        StringBuilder cur = new StringBuilder();
        bool inSingle = false;
        bool inDouble = false;
        int braceDepth = 0;
        for (int i = 0; i < cs.Length; i++)
        {
            char ch = cs[i];
            if (inSingle)
            {
                cur.Append(ch);
                if (ch == '\'')
                {
                    if (i + 1 < cs.Length && cs[i + 1] == '\'') cur.Append(cs[++i]);
                    else inSingle = false;
                }
            }
            else if (inDouble)
            {
                cur.Append(ch);
                if (ch == '"')
                {
                    if (i + 1 < cs.Length && cs[i + 1] == '"') cur.Append(cs[++i]);
                    else inDouble = false;
                }
            }
            else if (braceDepth > 0)
            {
                cur.Append(ch);
                if (ch == '{') braceDepth++;
                else if (ch == '}') braceDepth--;
            }
            else
            {
                if (ch == ';')
                {
                    parts.Add(cur.ToString());
                    cur.Length = 0;
                }
                else
                {
                    if (ch == '\'') inSingle = true;
                    else if (ch == '"') inDouble = true;
                    else if (ch == '{') braceDepth++;
                    cur.Append(ch);
                }
            }
        }
        if (cur.Length > 0) parts.Add(cur.ToString());
        return parts;
    }

    private static string UnquoteConnVal(string s)
    {
        string t = (s ?? "").Trim();
        if (t.Length >= 2)
        {
            if (t[0] == '"' && t[t.Length - 1] == '"')
                return t.Substring(1, t.Length - 2).Replace("\"\"", "\"");
            if (t[0] == '\'' && t[t.Length - 1] == '\'')
                return t.Substring(1, t.Length - 2).Replace("''", "'");
            if (t[0] == '{' && t[t.Length - 1] == '}')
                return t.Substring(1, t.Length - 2);
        }
        return t;
    }

    private static void ParseConnStringIntoCandidate(string cs, Candidate c)
    {
        foreach (string part in SplitConnStringParts(cs))
        {
            int eq = part.IndexOf('=');
            if (eq <= 0) continue;
            string k = part.Substring(0, eq).Trim().ToLowerInvariant();
            string v = UnquoteConnVal(part.Substring(eq + 1));
            if (v.Length == 0) continue;
            if (k == "server" || k == "data source" || k == "host" || k == "addr" || k == "address")
            {
                if (v.EndsWith(".db", StringComparison.OrdinalIgnoreCase) || v.EndsWith(".sqlite", StringComparison.OrdinalIgnoreCase) || v.EndsWith(".sqlite3", StringComparison.OrdinalIgnoreCase) || v == ":memory:")
                {
                    if (string.IsNullOrEmpty(c.Path)) c.Path = v;
                    if (string.IsNullOrEmpty(c.Engine)) c.Engine = "sqlite";
                }
                else if (string.IsNullOrEmpty(c.Host))
                {
                    int comma = v.IndexOf(',');
                    int colon = v.LastIndexOf(':');
                    if (comma > 0)
                    {
                        c.Host = v.Substring(0, comma).Trim();
                        if (c.Port <= 0) c.Port = ParsePort(v.Substring(comma + 1));
                    }
                    else if (colon > 0 && v.IndexOf('\\') < 0)
                    {
                        c.Host = v.Substring(0, colon).Trim();
                        if (c.Port <= 0) c.Port = ParsePort(v.Substring(colon + 1));
                    }
                    else c.Host = v;
                }
            }
            else if (k == "port") { if (c.Port <= 0) c.Port = ParsePort(v); }
            else if (k == "database" || k == "initial catalog") { if (string.IsNullOrEmpty(c.Database)) c.Database = v; }
            else if (k == "user id" || k == "uid" || k == "username" || k == "user") { if (string.IsNullOrEmpty(c.Username)) c.Username = v; }
            else if (k == "password" || k == "pwd") { if (string.IsNullOrEmpty(c.Password)) c.Password = v; }
            else if (k == "provider" || k == "driver")
            {
                string eng = InferEngineFromProvider(v);
                if (!string.IsNullOrEmpty(eng) && string.IsNullOrEmpty(c.Engine)) c.Engine = eng;
            }
        }
        if (string.IsNullOrEmpty(c.Engine))
        {
            string low = cs.ToLowerInvariant();
            if (low.IndexOf("initial catalog") >= 0 || low.IndexOf("trusted_connection") >= 0 || low.IndexOf("integrated security") >= 0 || low.IndexOf("multipleactiveresultsets") >= 0)
                c.Engine = "sqlserver";
            else if (low.IndexOf("sslmode") >= 0 || low.IndexOf("searchpath") >= 0 || c.Port == 5432)
                c.Engine = "postgresql";
            else if (c.Port == 3306) c.Engine = "mysql";
            else if (c.Port == 1433) c.Engine = "sqlserver";
            else if (c.Port == 1521) c.Engine = "oracle";
        }
    }

    private static void ParseUrlIntoCandidate(string url, Candidate c)
    {
        string low = url.ToLowerInvariant();
        if (low.StartsWith("mysql://") || low.StartsWith("jdbc:mysql:")) c.Engine = "mysql";
        else if (low.StartsWith("mariadb://") || low.StartsWith("jdbc:mariadb:")) c.Engine = "mariadb";
        else if (low.StartsWith("postgres://") || low.StartsWith("postgresql://") || low.StartsWith("jdbc:postgresql:")) c.Engine = "postgresql";
        else if (low.StartsWith("sqlserver://") || low.StartsWith("mssql://") || low.StartsWith("jdbc:sqlserver:")) c.Engine = "sqlserver";
        else if (low.StartsWith("oracle://") || low.StartsWith("jdbc:oracle:")) c.Engine = "oracle";
        else if (low.StartsWith("sqlite://") || low.StartsWith("jdbc:sqlite:")) c.Engine = "sqlite";

        int sl = url.IndexOf("//");
        if (sl >= 0 && c.Engine != "sqlite")
        {
            string rest = url.Substring(sl + 2);
            int q = rest.IndexOf('?');
            if (q >= 0) rest = rest.Substring(0, q);
            int at = rest.IndexOf('@');
            if (at > 0)
            {
                string ui = rest.Substring(0, at);
                rest = rest.Substring(at + 1);
                int col = ui.IndexOf(':');
                if (col >= 0)
                {
                    if (string.IsNullOrEmpty(c.Username)) c.Username = Uri.UnescapeDataString(ui.Substring(0, col));
                    if (string.IsNullOrEmpty(c.Password)) c.Password = Uri.UnescapeDataString(ui.Substring(col + 1));
                }
                else if (string.IsNullOrEmpty(c.Username)) c.Username = Uri.UnescapeDataString(ui);
            }
            int slash = rest.IndexOf('/');
            string hp = slash >= 0 ? rest.Substring(0, slash) : rest;
            string db = slash >= 0 ? rest.Substring(slash + 1) : "";
            int pcol = hp.LastIndexOf(':');
            if (pcol > 0)
            {
                if (string.IsNullOrEmpty(c.Host)) c.Host = hp.Substring(0, pcol);
                if (c.Port <= 0) c.Port = ParsePort(hp.Substring(pcol + 1));
            }
            else if (hp.Length > 0 && string.IsNullOrEmpty(c.Host)) c.Host = hp;
            if (db.Length > 0 && string.IsNullOrEmpty(c.Database)) c.Database = db;
        }
    }

    private static string InferEngineFromProvider(string prov)
    {
        if (string.IsNullOrEmpty(prov)) return "";
        string low = prov.ToLowerInvariant();
        if (low.IndexOf("mariadb") >= 0) return "mariadb";
        if (low.IndexOf("mysql") >= 0) return "mysql";
        if (low.IndexOf("npgsql") >= 0 || low.IndexOf("postgres") >= 0) return "postgresql";
        if (low.IndexOf("sqlclient") >= 0 || low.IndexOf("sqlserver") >= 0 || low.IndexOf("sqloledb") >= 0 || low.IndexOf("mssql") >= 0) return "sqlserver";
        if (low.IndexOf("sqlite") >= 0) return "sqlite";
        if (low.IndexOf("oracle") >= 0) return "oracle";
        if (low.IndexOf("dmprovider") >= 0 || low.IndexOf("dameng") >= 0) return "dm";
        if (low.IndexOf("kdbndp") >= 0 || low.IndexOf("kingbase") >= 0) return "kingbase";
        return "";
    }

    private static string InferEngineFromPrefix(string pfx)
    {
        string up = pfx.ToUpperInvariant();
        if (up.IndexOf("MARIADB") >= 0) return "mariadb";
        if (up.IndexOf("MYSQL") >= 0) return "mysql";
        if (up.IndexOf("OPENGAUSS") >= 0) return "opengauss";
        if (up.IndexOf("GAUSS") >= 0) return "gaussdb";
        if (up.IndexOf("KINGBASE") >= 0) return "kingbase";
        if (up.IndexOf("POSTGRES") >= 0 || up == "PG" || up.StartsWith("PG_")) return "postgresql";
        if (up.IndexOf("SQLSERVER") >= 0 || up.IndexOf("MSSQL") >= 0) return "sqlserver";
        if (up.IndexOf("ORACLE") >= 0) return "oracle";
        if (up.IndexOf("SQLITE") >= 0) return "sqlite";
        if (up == "DM" || up.StartsWith("DM_") || up.IndexOf("DAMENG") >= 0) return "dm";
        return "";
    }

    private static bool LooksLikeDbUrl(string v)
    {
        string low = v.ToLowerInvariant();
        return low.StartsWith("jdbc:") || low.StartsWith("mysql://") || low.StartsWith("mariadb://")
            || low.StartsWith("postgres://") || low.StartsWith("postgresql://")
            || low.StartsWith("sqlserver://") || low.StartsWith("mssql://")
            || low.StartsWith("oracle://") || low.StartsWith("sqlite://");
    }

    private static bool LooksLikeConnString(string v)
    {
        if (string.IsNullOrEmpty(v) || v.Length > 1024) return false;
        if (v[0] == '{' || v[0] == '[' || v.IndexOf('\n') >= 0 || v.IndexOf('\r') >= 0) return false;
        if (v.IndexOf('=') < 0 || v.IndexOf(';') < 0) return false;
        string low = v.ToLowerInvariant();
        return (low.IndexOf("server=") >= 0 || low.IndexOf("data source=") >= 0 || low.IndexOf("host=") >= 0)
            && (low.IndexOf("database=") >= 0 || low.IndexOf("initial catalog=") >= 0 || low.IndexOf("user id=") >= 0 || low.IndexOf("uid=") >= 0 || low.IndexOf("password=") >= 0 || low.IndexOf("pwd=") >= 0);
    }

    private static string ExtractUrlPrefix(string upKey)
    {
        string[] suffixes = new string[] { "_JDBC_URL", "_CONNECTION_STRING", "_CONNSTR", "_URL", "_URI", "_DSN" };
        foreach (string suf in suffixes)
        {
            if (upKey.EndsWith(suf) && upKey.Length > suf.Length)
                return upKey.Substring(0, upKey.Length - suf.Length);
        }
        return "";
    }

    private static bool SplitEnvPrefixField(string upKey, out string pfx, out string fld)
    {
        pfx = "";
        fld = "";
        string[] suffixes = new string[] {
            "_JDBC_URL", "_CONNECTION_STRING", "_CONNSTR", "_USERNAME", "_PASSWORD",
            "_DATABASE", "_HOSTNAME", "_DBNAME", "_SCHEMA", "_SERVER",
            "_URL", "_URI", "_DSN", "_HOST", "_PORT", "_USER", "_PASS", "_PWD", "_UID", "_DB", "_PATH", "_FILE"
        };
        foreach (string suf in suffixes)
        {
            if (upKey.EndsWith(suf) && upKey.Length > suf.Length)
            {
                string cand = upKey.Substring(0, upKey.Length - suf.Length);
                if (IsKnownDbPrefix(cand) || cand.IndexOf("DB") >= 0 || cand.IndexOf("SQL") >= 0 || cand.IndexOf("PG") >= 0 || cand.IndexOf("ORACLE") >= 0)
                {
                    pfx = cand;
                    fld = suf.Substring(1);
                    return true;
                }
            }
        }
        return false;
    }

    private static bool IsKnownDbPrefix(string pfx)
    {
        return pfx == "DATABASE" || pfx == "DB" || pfx == "MYSQL" || pfx == "MARIADB"
            || pfx == "PG" || pfx == "POSTGRES" || pfx == "POSTGRESQL"
            || pfx == "SQLSERVER" || pfx == "MSSQL" || pfx == "ORACLE" || pfx == "SQLITE"
            || pfx == "DM" || pfx == "DAMENG" || pfx == "KINGBASE" || pfx == "GAUSSDB" || pfx == "OPENGAUSS";
    }

    private static void PutGroupField(Dictionary<string, Dictionary<string, string>> groups, string prefix, string field, string val, string origKey)
    {
        if (!groups.TryGetValue(prefix, out Dictionary<string, string> g))
        {
            g = new Dictionary<string, string>(StringComparer.OrdinalIgnoreCase);
            groups[prefix] = g;
        }
        if (!g.ContainsKey(field)) g[field] = val;
        string prev = g.TryGetValue("__keys__", out string p) ? p : "";
        if (prev.Length == 0) g["__keys__"] = origKey;
        else if (prev.Length < 120 && prev.IndexOf(origKey, StringComparison.OrdinalIgnoreCase) < 0) g["__keys__"] = prev + "," + origKey;
    }

    private static string FirstDictStr(Dictionary<string, string> d, string[] keys)
    {
        foreach (string k in keys)
        {
            if (d.TryGetValue(k, out string v) && !string.IsNullOrEmpty(v)) return v;
        }
        return "";
    }

    private static bool HasSqliteHeader(string path)
    {
        try
        {
            using (FileStream fs = new FileStream(path, FileMode.Open, FileAccess.Read, FileShare.ReadWrite))
            {
                if (fs.Length < 18) return false;
                byte[] buf = new byte[18];
                int off = 0;
                while (off < 18)
                {
                    int n = fs.Read(buf, off, 18 - off);
                    if (n <= 0) return false;
                    off += n;
                }
                if (Encoding.ASCII.GetString(buf, 0, 15) != "SQLite format 3" || buf[15] != 0) return false;
                int pageSize = (buf[16] << 8) | buf[17];
                return pageSize == 1 || (pageSize >= 512 && (pageSize & (pageSize - 1)) == 0);
            }
        }
        catch { return false; }
    }

    private static Candidate NewCandidate(string st, string sd, string conf) =>
        new Candidate { SourceType = st, SourceDetail = sd ?? "", Confidence = conf };

    private static string GetPropStr(object obj, string propName)
    {
        try
        {
            PropertyInfo pi = obj.GetType().GetProperty(propName);
            object v = pi?.GetValue(obj, null);
            return v != null ? Convert.ToString(v, CultureInfo.InvariantCulture) : "";
        }
        catch { return ""; }
    }

    private static string GetXmlAttr(XmlNode node, string name)
    {
        if (node.Attributes == null) return "";
        foreach (XmlAttribute a in node.Attributes)
        {
            if (string.Equals(a.Name, name, StringComparison.OrdinalIgnoreCase)) return a.Value ?? "";
        }
        return "";
    }

    private static string Unquote(string s)
    {
        if (s.Length >= 2 && ((s[0] == '"' && s[s.Length - 1] == '"') || (s[0] == '\'' && s[s.Length - 1] == '\'')))
            return s.Substring(1, s.Length - 2);
        return s;
    }

    private static int ParsePort(string s) =>
        int.TryParse((s ?? "").Trim(), NumberStyles.Integer, CultureInfo.InvariantCulture, out int p) && p > 0 && p <= 65535 ? p : 0;

    private static List<string> NormalizeRoots(List<string> raw)
    {
        List<string> outList = new List<string>();
        foreach (string r in raw)
        {
            string t = (r ?? "").Trim();
            if (t.Length == 0) continue;
            string full = SafeFullPath(t);
            if (!outList.Contains(full)) outList.Add(full);
        }
        return outList;
    }

    private static bool IsPathUnderRoots(string cand, List<string> roots)
    {
        if (roots == null || roots.Count == 0) return true;
        if (string.IsNullOrEmpty(cand)) return false;
        string full = SafeFullPath(cand);
        StringComparison cmp = OperatingSystem.IsWindows() ? StringComparison.OrdinalIgnoreCase : StringComparison.Ordinal;
        foreach (string r in roots)
        {
            if (string.Equals(full, r, cmp)) return true;
            string pfx = r.EndsWith(Path.DirectorySeparatorChar) ? r : (r + Path.DirectorySeparatorChar);
            if (full.StartsWith(pfx, cmp)) return true;
        }
        return false;
    }

    private static void AddUniqueDir(List<string> dirs, string dir)
    {
        string full = SafeFullPath(dir);
        foreach (string existing in dirs)
        {
            if (string.Equals(existing, full, StringComparison.OrdinalIgnoreCase)) return;
        }
        dirs.Add(full);
    }

    private static string SafeFullPath(string p) { try { return Path.GetFullPath(p); } catch { return p; } }

    private static void AppendCandidateJson(StringBuilder sb, Candidate c)
    {
        sb.Append("{\"source_type\":"); AppendJsonStr(sb, c.SourceType);
        sb.Append(",\"source_detail\":"); AppendJsonStr(sb, c.SourceDetail);
        sb.Append(",\"confidence\":"); AppendJsonStr(sb, c.Confidence);
        sb.Append(",\"engine\":"); AppendJsonStr(sb, c.Engine);
        sb.Append(",\"name_hint\":"); AppendJsonStr(sb, c.NameHint);
        sb.Append(",\"host\":"); AppendJsonStr(sb, c.Host);
        sb.Append(",\"port\":").Append(c.Port);
        sb.Append(",\"database\":"); AppendJsonStr(sb, c.Database);
        sb.Append(",\"schema\":"); AppendJsonStr(sb, c.Schema);
        sb.Append(",\"path\":"); AppendJsonStr(sb, c.Path);
        sb.Append(",\"username\":"); AppendJsonStr(sb, c.Username);
        sb.Append(",\"password\":"); AppendJsonStr(sb, c.Password);
        sb.Append(",\"url\":"); AppendJsonStr(sb, c.Url);
        sb.Append(",\"connection_string\":"); AppendJsonStr(sb, c.ConnectionString);
        sb.Append(",\"driver_class\":"); AppendJsonStr(sb, c.DriverClass);
        sb.Append(",\"driver_libs\":"); AppendStringListJson(sb, c.DriverLibs);
        sb.Append(",\"pool_type\":"); AppendJsonStr(sb, c.PoolType);
        sb.Append(",\"properties\":"); AppendStringMapJson(sb, c.Properties);
        sb.Append('}');
    }

    private static void AppendDriverJson(StringBuilder sb, DriverInfo d)
    {
        sb.Append("{\"driver_class\":"); AppendJsonStr(sb, d.DriverClass);
        sb.Append(",\"jar_path\":"); AppendJsonStr(sb, d.JarPath);
        sb.Append(",\"engine_hint\":"); AppendJsonStr(sb, d.EngineHint);
        sb.Append(",\"provider\":"); AppendJsonStr(sb, d.Provider);
        sb.Append(",\"backend\":"); AppendJsonStr(sb, d.Backend);
        sb.Append('}');
    }

    private static void AppendStringListJson(StringBuilder sb, List<string> list)
    {
        sb.Append('[');
        for (int i = 0; i < list.Count; i++)
        {
            if (i > 0) sb.Append(',');
            AppendJsonStr(sb, list[i]);
        }
        sb.Append(']');
    }

    private static void AppendStringMapJson(StringBuilder sb, Dictionary<string, string> map)
    {
        sb.Append('{');
        int idx = 0;
        foreach (KeyValuePair<string, string> kv in map)
        {
            if (idx++ > 0) sb.Append(',');
            AppendJsonStr(sb, kv.Key);
            sb.Append(':');
            AppendJsonStr(sb, kv.Value ?? "");
        }
        sb.Append('}');
    }

    private static void AppendJsonStr(StringBuilder sb, string s)
    {
        sb.Append('"');
        if (s != null)
        {
            for (int i = 0; i < s.Length; i++)
            {
                char c = s[i];
                if (c == '"') sb.Append("\\\"");
                else if (c == '\\') sb.Append("\\\\");
                else if (c == '\b') sb.Append("\\b");
                else if (c == '\f') sb.Append("\\f");
                else if (c == '\n') sb.Append("\\n");
                else if (c == '\r') sb.Append("\\r");
                else if (c == '\t') sb.Append("\\t");
                else if (c < 0x20) sb.Append("\\u").Append(((int)c).ToString("x4", CultureInfo.InvariantCulture));
                else sb.Append(c);
            }
        }
        sb.Append('"');
    }

    private static void EmitSuccess(IDictionary outMap, bool bin, string json)
    {
        byte[] utf8 = Encoding.UTF8.GetBytes(json);
        int origSize = utf8.Length;
        byte[] wire = utf8;
        string z = "";
        if (utf8.Length > 512)
        {
            byte[] gz = GzipBytes(utf8);
            if (gz != null && gz.Length < utf8.Length)
            {
                wire = gz;
                z = "g";
            }
        }
        if (bin) PutStr(outMap, true, "ok", "1");
        else outMap["ok"] = true;
        outMap["rj"] = wire;
        if (z.Length > 0) PutStr(outMap, bin, "z", z);
        PutStr(outMap, bin, "sz", origSize.ToString(CultureInfo.InvariantCulture));
    }

    private static void EmitError(IDictionary outMap, bool bin, string code, string msg)
    {
        if (bin) PutStr(outMap, true, "ok", "0");
        else outMap["ok"] = false;
        PutStr(outMap, bin, "error_code", string.IsNullOrEmpty(code) ? "inspect_failed" : code);
        PutStr(outMap, bin, "error_message", string.IsNullOrEmpty(msg) ? code : msg);
    }

    private static byte[] GzipBytes(byte[] src)
    {
        try
        {
            using (MemoryStream ms = new MemoryStream())
            {
                using (GZipStream gz = new GZipStream(ms, CompressionMode.Compress, true))
                {
                    gz.Write(src, 0, src.Length);
                }
                return ms.ToArray();
            }
        }
        catch { return null; }
    }

    private static void PutStr(IDictionary map, bool bin, string key, string val)
    {
        if (bin) map[key] = Encoding.UTF8.GetBytes(val ?? "");
        else map[key] = val ?? "";
    }

    private static string ValToStr(object v)
    {
        if (v == null) return "";
        if (v is byte[] b) return Encoding.UTF8.GetString(b);
        return Convert.ToString(v, CultureInfo.InvariantCulture) ?? "";
    }

    private static string ArgStr(IDictionary args, string key, string def)
    {
        if (args == null || !args.Contains(key) || args[key] == null) return def;
        string s = ValToStr(args[key]);
        return s.Length > 0 ? s : def;
    }

    private static int ArgInt(IDictionary args, string key, int def)
    {
        if (args == null || !args.Contains(key) || args[key] == null) return def;
        object v = args[key];
        if (v is int iv) return iv;
        if (v is long lv) return (int)lv;
        return int.TryParse(ValToStr(v).Trim(), NumberStyles.Integer, CultureInfo.InvariantCulture, out int parsed) ? parsed : def;
    }

    private static List<string> ArgRoots(IDictionary args)
    {
        List<string> list = new List<string>();
        if (args == null || !args.Contains("roots") || args["roots"] == null) return list;
        object v = args["roots"];
        if (v is IList raw && !(v is byte[]))
        {
            for (int i = 0; i < raw.Count; i++)
            {
                string s = ValToStr(raw[i]).Trim();
                if (s.Length > 0) list.Add(s);
            }
        }
        else
        {
            string s = ValToStr(v);
            foreach (string line in s.Split(new char[] { '\r', '\n' }, StringSplitOptions.RemoveEmptyEntries))
            {
                string t = line.Trim();
                if (t.Length > 0) list.Add(t);
            }
        }
        return list;
    }

    private static string FormatException(Exception ex) => ex == null ? "unknown error" : (ex.GetType().Name + ": " + ex.Message);
}
