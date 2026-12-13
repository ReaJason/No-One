package scriptgen

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"noone/internal/assets"
	"noone/internal/javaclass"
	"noone/internal/nnep"
)

var (
	ErrInvalidInput = errors.New("invalid scriptgen input")
	rePSKHex        = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
)

const RedactedPSKPlaceholder = "<SITE_PSK_REDACTED>"

func redactScriptPreview(content, pskHex string) string {
	if content == "" || pskHex == "" {
		return content
	}
	lower := strings.ToLower(strings.TrimSpace(pskHex))
	redacted := strings.ReplaceAll(content, lower, RedactedPSKPlaceholder)
	return strings.ReplaceAll(redacted, strings.ToUpper(lower), RedactedPSKPlaceholder)
}

// ProfilesForRuntime lists supported deployment script profiles for a runtime (first is default).
func ProfilesForRuntime(runtime string) []ScriptProfile {
	switch runtime {
	case "java":
		return []ScriptProfile{
			{ID: "jsp", Label: "Tomcat JSP (noone.jsp)", Filename: "noone.jsp"},
		}
	case "php":
		return []ScriptProfile{
			{ID: "standalone", Label: "Single PHP Entry (noone.php)", Filename: "noone.php"},
			{ID: "prepend", Label: "Silent auto_prepend_file Hook (noone-prepend.php)", Filename: "noone-prepend.php"},
		}
	case "dotnet":
		return []ScriptProfile{
			{ID: "aspnet-core", Label: "ASP.NET Core 8+ Middleware (NoOneMiddleware.cs)", Filename: "NoOneMiddleware.cs"},
			{ID: "iis-ashx", Label: "IIS ASP.NET Handler (noone.ashx)", Filename: "noone.ashx"},
		}
	case "nodejs":
		return []ScriptProfile{
			{ID: "cjs", Label: "CommonJS Middleware (noone-middleware.js)", Filename: "noone-middleware.js"},
			{ID: "esm", Label: "ES Module Middleware (noone-middleware.mjs)", Filename: "noone-middleware.mjs"},
		}
	case "asp":
		return []ScriptProfile{
			{ID: "standalone", Label: "IIS Classic ASP JScript (noone.asp)", Filename: "noone.asp"},
		}
	default:
		return nil
	}
}

// Generate builds a standalone single-file management script using the runtime's default profile.
// No host environment variables are required at runtime; unauthenticated traffic passes through untouched.
func Generate(runtime, pskHex string) (*GeneratedScript, error) {
	return GenerateWithProfile(runtime, "", pskHex)
}

// GenerateWithProfile builds a single-file management script for a specific runtime deployment profile.
// An empty profile selects the runtime's default profile.
func GenerateWithProfile(runtime, profile, pskHex string) (*GeneratedScript, error) {
	defaultTraffic := nnep.DefaultTrafficProfile()
	return GenerateWithTrafficProfile(runtime, profile, pskHex, &defaultTraffic)
}

func GenerateWithTrafficProfile(runtime, profile, pskHex string, trafficProfile *nnep.TrafficProfile) (*GeneratedScript, error) {
	if trafficProfile == nil {
		defaultTraffic := nnep.DefaultTrafficProfile()
		trafficProfile = &defaultTraffic
	}
	withHash, err := trafficProfile.WithHash()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	pskHex = strings.ToLower(strings.TrimSpace(pskHex))
	if !rePSKHex.MatchString(pskHex) {
		return nil, fmt.Errorf("%w: invalid psk_hex: must be 64 hex characters", ErrInvalidInput)
	}
	rt := strings.ToLower(strings.TrimSpace(runtime))
	prof := strings.ToLower(strings.TrimSpace(profile))
	defaultProfile := nnep.DefaultTrafficProfile()
	if withHash.Hash != defaultProfile.Hash {
		if err := validateProfileForDeployment(rt, prof, withHash); err != nil {
			return nil, err
		}
	}

	connBytes, err := assets.ConnectorArtifact(rt)
	if err != nil {
		return nil, err
	}
	keyTagSum := sha256.Sum256([]byte("noone-key-tag:" + pskHex))
	keyTag := hex.EncodeToString(keyTagSum[:6])

	var generated *GeneratedScript
	switch rt {
	case "java":
		switch prof {
		case "", "jsp":
			generated, err = generateJavaJSPWithTrafficProfile(pskHex, keyTag, connBytes, withHash)
			if err != nil {
				return nil, err
			}
		default:
			return nil, fmt.Errorf("%w: unsupported java script profile: %s (builtin supports jsp only; use java_options for advanced Java components)", ErrInvalidInput, profile)
		}
	case "php":
		switch prof {
		case "", "standalone":
			generated = generatePHPWithTrafficProfile(pskHex, connBytes, false, withHash)
		case "prepend":
			generated = generatePHPWithTrafficProfile(pskHex, connBytes, true, withHash)
		default:
			return nil, fmt.Errorf("%w: unsupported php script profile: %s", ErrInvalidInput, profile)
		}
	case "dotnet":
		switch prof {
		case "", "aspnet-core":
			generated = generateDotNetWithTrafficProfile(pskHex, keyTag, connBytes, withHash)
		case "iis-ashx":
			generated = generateDotNetAshxWithTrafficProfile(pskHex, keyTag, connBytes, withHash)
		default:
			return nil, fmt.Errorf("%w: unsupported dotnet script profile: %s", ErrInvalidInput, profile)
		}
	case "nodejs":
		switch prof {
		case "", "cjs":
			generated = generateNodeWithTrafficProfile(pskHex, connBytes, false, withHash)
		case "esm":
			generated = generateNodeWithTrafficProfile(pskHex, connBytes, true, withHash)
		default:
			return nil, fmt.Errorf("%w: unsupported nodejs script profile: %s", ErrInvalidInput, profile)
		}
	case "asp":
		if prof != "" && prof != "standalone" {
			return nil, fmt.Errorf("%w: unsupported asp script profile: %s", ErrInvalidInput, profile)
		}
		generated = generateASPWithTrafficProfile(pskHex, connBytes, withHash)
	default:
		return nil, fmt.Errorf("%w: unsupported runtime: %s", ErrInvalidInput, runtime)
	}

	generated.AvailableProfiles = ProfilesForRuntime(rt)
	generated.TrafficProfile = &withHash
	generated.TrafficProfileID = withHash.ID
	generated.TrafficProfileHash = withHash.Hash
	generated.PreviewContent = redactScriptPreview(generated.Content, pskHex)
	return generated, nil
}

func wrapBase64String(raw []byte, indent, concatOp string) string {
	b64 := base64.StdEncoding.EncodeToString(raw)
	const width = 96
	var sb strings.Builder
	for i := 0; i < len(b64); i += width {
		end := i + width
		if end > len(b64) {
			end = len(b64)
		}
		sb.WriteString(indent)
		sb.WriteByte('"')
		sb.WriteString(b64[i:end])
		sb.WriteByte('"')
		if end < len(b64) {
			sb.WriteString(" " + concatOp + "\n")
		}
	}
	return sb.String()
}

func sha256HexString(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func javaJSPGuides() (deployGuide, rollbackGuide string) {
	deployGuide = `### Java (Tomcat 9 / Tomcat 10) Deployment Guide
1. Copy the generated ` + "`noone.jsp`" + ` into the target web application root (e.g., ` + "`$CATALINA_BASE/webapps/ROOT/noone.jsp`" + `).
2. No host environment variables are required (the site PSK is safely inlined), and no Tomcat restart is needed.
3. Enter the endpoint URL in NoOne Control (e.g., ` + "`http://<host>:8080/noone.jsp`" + ` or ` + "`https://<host>/noone.jsp`" + `) and click "Test Connection" or "Save & Enter Site".
4. When rotating keys, overwrite the old file with the newly generated ` + "`noone.jsp`" + ` to take effect immediately.`

	rollbackGuide = `### Java Rollback Guide
1. Delete the deployed ` + "`noone.jsp`" + ` file (e.g., ` + "`rm -f $CATALINA_BASE/webapps/ROOT/noone.jsp`" + `).
2. Tomcat will immediately stop serving the endpoint while existing application pages (such as ` + "`index.jsp`" + `) remain completely unaffected.`
	return deployGuide, rollbackGuide
}

func generateJava(pskHex, keyTag string, classBytes []byte) (*GeneratedScript, error) {
	renamedBytes, connectorClass, err := javaclass.RandomizeClassName(classBytes, "Connector")
	if err != nil {
		return nil, fmt.Errorf("randomize java connector class: %w", err)
	}
	b64Expr := wrapBase64String(renamedBytes, "        ", "+")
	content := fmt.Sprintf(`<%%@ page trimDirectiveWhitespaces="true" import="java.io.*,java.util.*" %%><%%!
// NoOne Official Management Script for Java (Tomcat 9 javax.servlet & Tomcat 10 jakarta.servlet).
// Inline PSK mode: zero host environment variables required. Unauthenticated requests pass through untouched.
private static final String NN_PSK_HEX = "%s";
private static final String NN_ATTR_KEY = "noone.connector.%s";
private static final String NN_CONNECTOR_CLASS = %s;
private static final int NN_MIN_FRAME_SIZE = 31;
private static final int NN_MAX_FRAME_SIZE = 5 * 1024 * 1024;
private static final Object NN_LOCK = new Object();
private static final Object NN_LOAD_FAILED = new Object();

private static final String NN_CONNECTOR_B64 =
%s;

private static byte[] nnHexToBytes(String hex) {
    if (hex == null || hex.length() != 64) return null;
    byte[] out = new byte[32];
    for (int i = 0; i < 32; i++) {
        int hi = Character.digit(hex.charAt(i * 2), 16);
        int lo = Character.digit(hex.charAt(i * 2 + 1), 16);
        if (hi < 0 || lo < 0) return null;
        out[i] = (byte) ((hi << 4) | lo);
    }
    return out;
}

private static Object nnLoadConnector(final byte[] classBytes, byte[] psk) throws Exception {
    ClassLoader loader = new ClassLoader(Thread.currentThread().getContextClassLoader()) {
        @Override
        protected Class<?> findClass(String name) throws ClassNotFoundException {
            if (NN_CONNECTOR_CLASS.equals(name)) {
                return defineClass(name, classBytes, 0, classBytes.length);
            }
            throw new ClassNotFoundException(name);
        }
    };
    Class<?> cls = loader.loadClass(NN_CONNECTOR_CLASS);
    return cls.getConstructor(byte[].class).newInstance(psk);
}

private static byte[] nnInvoke(Object connector, byte[] wire, int nowSec) {
    byte[][] holder = new byte[1][];
    boolean handled = connector.equals(new Object[]{wire, holder, Integer.valueOf(nowSec)});
    return handled ? holder[0] : null;
}
%%><%%
byte[] nnBinaryOut = null;
if ("POST".equalsIgnoreCase(request.getMethod())) {
    long declaredLen = request.getContentLengthLong();
    if (declaredLen < 0L || (declaredLen >= NN_MIN_FRAME_SIZE && declaredLen <= NN_MAX_FRAME_SIZE)) {
        ByteArrayOutputStream bos = new ByteArrayOutputStream();
        InputStream in = request.getInputStream();
        byte[] buf = new byte[8192];
        long total = 0L;
        int n;
        while ((n = in.read(buf)) != -1) {
            total += n;
            if (total > NN_MAX_FRAME_SIZE) {
                bos = null;
                break;
            }
            bos.write(buf, 0, n);
        }
        if (bos != null && total >= NN_MIN_FRAME_SIZE && total <= NN_MAX_FRAME_SIZE) {
            Object active = application.getAttribute(NN_ATTR_KEY);
            if (active == null) {
                synchronized (NN_LOCK) {
                    active = application.getAttribute(NN_ATTR_KEY);
                    if (active == null) {
                        try {
                            byte[] psk = nnHexToBytes(NN_PSK_HEX);
                            if (psk != null) {
                                active = nnLoadConnector(Base64.getDecoder().decode(NN_CONNECTOR_B64), psk);
                            } else {
                                active = NN_LOAD_FAILED;
                            }
                        } catch (Throwable t) {
                            application.log("noone: connector load failed", t);
                            active = NN_LOAD_FAILED;
                        }
                        application.setAttribute(NN_ATTR_KEY, active);
                    }
                }
            }
            if (active != null && active != NN_LOAD_FAILED) {
                try {
                    int nowSec = (int) (System.currentTimeMillis() / 1000L);
                    nnBinaryOut = nnInvoke(active, bos.toByteArray(), nowSec);
                } catch (Throwable ignored) {
                    nnBinaryOut = null;
                }
            }
        }
    }
}
if (nnBinaryOut != null) {
    out.clearBuffer();
    response.resetBuffer();
    response.setContentType("application/octet-stream");
    response.setContentLength(nnBinaryOut.length);
    OutputStream os = response.getOutputStream();
    os.write(nnBinaryOut);
    os.flush();
    return;
}
response.setContentType("application/json; charset=UTF-8");
out.print("{\"status\":\"ok\"}");
%%>
`, pskHex, keyTag, quoteScriptBlockDoubleString(connectorClass), b64Expr)

	deployGuide, rollbackGuide := javaJSPGuides()

	return &GeneratedScript{
		Runtime:       "java",
		Profile:       "jsp",
		Filename:      "noone.jsp",
		ContentType:   "text/plain; charset=utf-8",
		Content:       content,
		DeployGuide:   deployGuide,
		RollbackGuide: rollbackGuide,
		SHA256:        sha256HexString(content),
	}, nil
}

func generatePHP(pskHex string, phpBytes []byte, prependMode bool) *GeneratedScript {
	connSrc := strings.TrimSpace(string(phpBytes))
	connSrc = strings.TrimPrefix(connSrc, "<?php")
	connSrc = strings.TrimSpace(connSrc)

	tailSnippet := `    if (basename(__FILE__) === basename(isset($_SERVER['SCRIPT_FILENAME']) ? $_SERVER['SCRIPT_FILENAME'] : '')) {
        header('Content-Type: application/json; charset=UTF-8');
        echo '{"status":"ok"}';
    }`
	headerComment := "// NoOne Official Management Script for PHP 5.3 - 8.x (PHP-FPM / mod_php / CGI)."
	filename := "noone.php"
	profile := "standalone"
	if prependMode {
		tailSnippet = "    // Silent prepend mode: pass through untouched to the target PHP application."
		headerComment = "// NoOne Silent auto_prepend_file / Framework Hook for PHP 5.3 - 8.x (Laravel, WordPress, ThinkPHP, PHP-FPM)."
		filename = "noone-prepend.php"
		profile = "prepend"
	}

	content := fmt.Sprintf(`<?php
%s
// Inline PSK mode: zero host environment variables required; only core hash extension needed.
// Unauthenticated or normal business traffic passes through untouched.

if (!defined('NN_MIN_FRAME_SIZE')) define('NN_MIN_FRAME_SIZE', 31);
if (!defined('NN_MAX_FRAME_SIZE')) define('NN_MAX_FRAME_SIZE', 5242880);

if (!class_exists('NoOneConnector', false)) {
%s
}

(function () {
    $pskHex = '%s';
    $method = isset($_SERVER['REQUEST_METHOD']) ? $_SERVER['REQUEST_METHOD'] : 'GET';
    if ($method === 'POST') {
        $ct = isset($_SERVER['CONTENT_TYPE']) ? strtolower((string) $_SERVER['CONTENT_TYPE']) : '';
        if (%s) {
            $declaredLen = isset($_SERVER['CONTENT_LENGTH']) && is_numeric($_SERVER['CONTENT_LENGTH'])
                ? (int) $_SERVER['CONTENT_LENGTH']
                : -1;
            if ($declaredLen < 0 || ($declaredLen >= NN_MIN_FRAME_SIZE && $declaredLen <= NN_MAX_FRAME_SIZE)) {
                $rawBody = '';
                $bodyLen = 0;
                $overflow = false;
                $fp = @fopen('php://input', 'rb');
                if ($fp !== false) {
                    while (!feof($fp)) {
                        $chunk = fread($fp, 8192);
                        if ($chunk === false || $chunk === '') break;
                        $bodyLen += strlen($chunk);
                        if ($bodyLen > NN_MAX_FRAME_SIZE) {
                            $overflow = true;
                            break;
                        }
                        $rawBody .= $chunk;
                    }
                    fclose($fp);
                }
                if (!$overflow && $bodyLen >= NN_MIN_FRAME_SIZE && $bodyLen <= NN_MAX_FRAME_SIZE) {
                    $psk = pack('H*', $pskHex);
                    $out = null;
                    $obLevel = ob_get_level();
                    ob_start();
                    try {
                        $connector = new NoOneConnector($psk);
                        $out = $connector->handleInboundFrame($rawBody, time());
                    } catch (Throwable $e) {
                        $out = null;
                    } catch (Exception $e) {
                        $out = null;
                    }
                    while (ob_get_level() > $obLevel) {
                        ob_end_clean();
                    }
                    if (is_string($out)) {
                        header('Content-Type: application/octet-stream');
                        header('Content-Length: ' . strlen($out));
                        echo $out;
                        exit;
                    }
                }
            }
        }
    }
%s
})();
`, headerComment, connSrc, pskHex, func() string {
		if prependMode {
			return "strpos($ct, 'application/octet-stream') !== false"
		}
		return "true"
	}(), tailSnippet)

	deployGuide := `### PHP (PHP-FPM 8.4 / 5.3-8.x) Deployment Guide
1. Upload the generated ` + "`noone.php`" + ` to your site's web root (e.g., ` + "`/var/www/html/noone.php`" + `).
2. No host environment variables are required (PSK is inlined); only the core PHP ` + "`hash`" + ` extension is needed, with no PHP-FPM or Nginx restart required.
3. Enter the endpoint URL in NoOne Control (e.g., ` + "`http://<host>/noone.php`" + `) and click "Test Connection" or "Save & Enter Site".
4. Alternatively, add ` + "`require_once __DIR__ . '/noone.php';`" + ` at the top of an existing entry PHP file; normal business traffic passes through untouched.`

	rollbackGuide := `### PHP Rollback Guide
1. Delete ` + "`noone.php`" + ` (and remove any ` + "`require_once`" + ` line if added).
2. Existing application pages and state immediately return to baseline without restarting PHP-FPM.`

	if prependMode {
		deployGuide = `### PHP Silent Hook (auto_prepend_file / Entry Include) Deployment Guide
1. Save ` + "`noone-prepend.php`" + ` outside or inside your PHP app (e.g., ` + "`/var/www/noone-prepend.php`" + `).
2. Set ` + "`auto_prepend_file = /var/www/noone-prepend.php`" + ` in ` + "`php.ini`" + ` / ` + "`.user.ini`" + ` / PHP-FPM pool config, OR add ` + "`require_once '/var/www/noone-prepend.php';`" + ` at line 1 of ` + "`public/index.php`" + `.
3. Only ` + "`POST application/octet-stream`" + ` frames are inspected; all normal GET/JSON/form requests pass through silently with zero extra output.
4. Point NoOne Control to any existing site route (e.g., ` + "`https://<host>/`" + `) and click "Test Connection" or "Save & Enter Site".`
		rollbackGuide = `### PHP Prepend Hook Rollback Guide
1. Remove the ` + "`auto_prepend_file`" + ` directive (or ` + "`require_once`" + ` line) and delete ` + "`noone-prepend.php`" + `.
2. Existing PHP routes immediately return to baseline.`
	}

	return &GeneratedScript{
		Runtime:       "php",
		Profile:       profile,
		Filename:      filename,
		ContentType:   "text/plain; charset=utf-8",
		Content:       content,
		DeployGuide:   deployGuide,
		RollbackGuide: rollbackGuide,
		SHA256:        sha256HexString(content),
	}
}

func generateDotNet(pskHex, keyTag string, dllBytes []byte) *GeneratedScript {
	b64Expr := wrapBase64String(dllBytes, "        ", "+")
	content := fmt.Sprintf(`using System;
using System.IO;
using System.Runtime.Loader;
using System.Threading.Tasks;
using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.Http;

namespace NoOne.Management
{
    /// <summary>
    /// NoOne Official Management Middleware for ASP.NET Core 8+.
    /// Inline PSK mode: zero host environment variables required.
    /// Non-NNEP and unauthenticated requests rewind the body stream and pass through untouched.
    /// </summary>
    public static class NoOneManagementExtensions
    {
        private const string PskHex = "%s";
        private const string KeyTag = "%s";
        private const int MinFrameSize = 31;
        private const int MaxFrameSize = 5 * 1024 * 1024;

        private const string ConnectorB64 =
%s;

        private static readonly Lazy<object> ConnectorInstance = new Lazy<object>(LoadConnector);

        private static object LoadConnector()
        {
            byte[] psk = Convert.FromHexString(PskHex);
            byte[] dll = Convert.FromBase64String(ConnectorB64);
            var alc = new AssemblyLoadContext("noone-connector-" + KeyTag, isCollectible: true);
            using var ms = new MemoryStream(dll, writable: false);
            var asm = alc.LoadFromStream(ms);
            var type = asm.GetType("NoOneConnector")
                ?? throw new InvalidOperationException("NoOneConnector type not found");
            return Activator.CreateInstance(type, new object[] { psk })
                ?? throw new InvalidOperationException("Failed to instantiate NoOneConnector");
        }

        private static byte[]? InvokeConnector(object connector, byte[] wire, int nowSec)
        {
            var holder = new byte[1][];
            return connector.Equals(new object[] { wire, holder, nowSec }) ? holder[0] : null;
        }

        public static IApplicationBuilder UseNoOneManagement(this IApplicationBuilder app)
        {
            return app.Use(HandleAsync);
        }

        public static async Task HandleAsync(HttpContext context, Func<Task> next)
        {
            if (HttpMethods.IsPost(context.Request.Method))
            {
                var declaredLen = context.Request.ContentLength;
                if (!declaredLen.HasValue || (declaredLen.Value >= MinFrameSize && declaredLen.Value <= MaxFrameSize))
                {
                    context.Request.EnableBuffering(bufferThreshold: MaxFrameSize);
                    using var ms = new MemoryStream();
                    var chunk = new byte[8192];
                    int total = 0;
                    bool withinLimit = true;
                    int read;
                    while ((read = await context.Request.Body.ReadAsync(chunk.AsMemory(0, chunk.Length), context.RequestAborted)) > 0)
                    {
                        total += read;
                        if (total > MaxFrameSize)
                        {
                            withinLimit = false;
                            break;
                        }
                        ms.Write(chunk, 0, read);
                    }

                    if (withinLimit && total >= MinFrameSize)
                    {
                        byte[]? outWire = null;
                        try
                        {
                            var connector = ConnectorInstance.Value;
                            int nowSec = (int)DateTimeOffset.UtcNow.ToUnixTimeSeconds();
                            outWire = InvokeConnector(connector, ms.ToArray(), nowSec);
                        }
                        catch
                        {
                            outWire = null;
                        }

                        if (outWire != null)
                        {
                            context.Response.ContentType = "application/octet-stream";
                            context.Response.ContentLength = outWire.Length;
                            await context.Response.Body.WriteAsync(outWire, context.RequestAborted);
                            return;
                        }
                    }

                    context.Request.Body.Position = 0;
                }
            }
            await next();
        }
    }
}
`, pskHex, keyTag, b64Expr)

	deployGuide := `### .NET (ASP.NET Core 8) Deployment Guide
1. Place the generated ` + "`NoOneMiddleware.cs`" + ` into your ASP.NET Core project source directory.
2. Add one line at the top of the middleware pipeline in ` + "`Program.cs`" + `: ` + "`app.UseNoOneManagement();`" + ` (with ` + "`using NoOne.Management;`" + `).
3. No host environment variables are required (both the site PSK and ` + "`NoOneConnector.dll`" + ` are inlined). Publish or restart the app, enter the endpoint URL in NoOne Control (e.g., ` + "`https://<host>/`" + `), and click "Test Connection", "Add Site", or "Save & Enter Site".
4. Normal HTTP/HTTPS requests that fail Magic/HMAC verification automatically rewind the body stream and pass through untouched.`

	rollbackGuide := `### .NET Rollback Guide
1. Remove ` + "`app.UseNoOneManagement();`" + ` from ` + "`Program.cs`" + ` and delete ` + "`NoOneMiddleware.cs`" + `.
2. Republish or restart the service to restore all original routes to baseline.`

	return &GeneratedScript{
		Runtime:       "dotnet",
		Profile:       "aspnet-core",
		Filename:      "NoOneMiddleware.cs",
		ContentType:   "text/plain; charset=utf-8",
		Content:       content,
		DeployGuide:   deployGuide,
		RollbackGuide: rollbackGuide,
		SHA256:        sha256HexString(content),
	}
}

func generateDotNetAshx(pskHex, keyTag string, dllBytes []byte) *GeneratedScript {
	b64Expr := wrapBase64String(dllBytes, "        ", "+")
	content := fmt.Sprintf(`<%%@ WebHandler Language="C#" Class="NoOneAspNetHandler" %%>
using System;
using System.IO;
using System.Reflection;
using System.Web;

/// <summary>
/// NoOne Single-File Management Handler for IIS / ASP.NET (.NET Framework 3.5+ / 4.x / Mono).
/// Inline PSK + inlined NoOneConnector.dll: zero env vars, zero ~/bin DLL files, zero IIS restart.
/// </summary>
public sealed class NoOneAspNetHandler : IHttpHandler
{
    private const string PskHex = "%s";
    private const string KeyTag = "%s";
    private const int MinFrameSize = 31;
    private const int MaxFrameSize = 5 * 1024 * 1024;
    private static readonly object LoadLock = new object();
    private static volatile object _connector;

    private const string ConnectorB64 =
%s;

    private static byte[] HexToBytes(string hex)
    {
        if (hex == null || hex.Length != 64) return null;
        byte[] outBytes = new byte[32];
        for (int i = 0; i < 32; i++)
        {
            outBytes[i] = Convert.ToByte(hex.Substring(i * 2, 2), 16);
        }
        return outBytes;
    }

    private static object GetConnector()
    {
        if (_connector != null) return _connector;
        lock (LoadLock)
        {
            if (_connector != null) return _connector;
            byte[] key = HexToBytes(PskHex);
            byte[] dll = Convert.FromBase64String(ConnectorB64);
            Assembly asm = Assembly.Load(dll);
            Type t = asm.GetType("NoOneConnector", true);
            _connector = Activator.CreateInstance(t, new object[] { key });
            return _connector;
        }
    }

    public bool IsReusable { get { return true; } }

    public void ProcessRequest(HttpContext context)
    {
        byte[] outWire = null;
        if (string.Equals(context.Request.HttpMethod, "POST", StringComparison.OrdinalIgnoreCase))
        {
            int declaredLen = context.Request.ContentLength;
            if (declaredLen < 0 || (declaredLen >= MinFrameSize && declaredLen <= MaxFrameSize))
            {
                using (MemoryStream ms = new MemoryStream())
                {
                    byte[] buf = new byte[8192];
                    int total = 0;
                    int n;
                    bool overflow = false;
                    while ((n = context.Request.InputStream.Read(buf, 0, buf.Length)) > 0)
                    {
                        total += n;
                        if (total > MaxFrameSize)
                        {
                            overflow = true;
                            break;
                        }
                        ms.Write(buf, 0, n);
                    }
                    if (!overflow && total >= MinFrameSize)
                    {
                        try
                        {
                            object connector = GetConnector();
                            int nowSec = (int)(DateTime.UtcNow - new DateTime(1970, 1, 1, 0, 0, 0, DateTimeKind.Utc)).TotalSeconds;
                            byte[][] holder = new byte[1][];
                            if (connector.Equals(new object[] { ms.ToArray(), holder, nowSec }))
                            {
                                outWire = holder[0];
                            }
                        }
                        catch
                        {
                            outWire = null;
                        }
                    }
                }
            }
        }
        if (outWire != null)
        {
            context.Response.Clear();
            context.Response.ContentType = "application/octet-stream";
            context.Response.AddHeader("Content-Length", outWire.Length.ToString());
            context.Response.OutputStream.Write(outWire, 0, outWire.Length);
            return;
        }
        context.Response.ContentType = "application/json; charset=UTF-8";
        context.Response.Write("{\"status\":\"ok\"}");
    }
}
`, pskHex, keyTag, b64Expr)

	deployGuide := `### .NET (IIS ASP.NET Handler .ashx) Deployment Guide
1. Copy the generated ` + "`noone.ashx`" + ` directly into your IIS ASP.NET site root (e.g., ` + "`C:\\inetpub\\wwwroot\\noone.ashx`" + `).
2. Zero host environment variables, zero ` + "`~/bin`" + ` DLL uploads, and no IIS App Pool restart required (both PSK and ` + "`NoOneConnector.dll`" + ` are inlined; supports .NET Framework 3.5–4.8 and Mono).
3. Enter the endpoint URL in NoOne Control (e.g., ` + "`https://<host>/noone.ashx`" + `) and click "Test Connection" or "Save & Enter Site".
4. When rotating keys, overwrite ` + "`noone.ashx`" + ` with the newly generated file; ASP.NET recompiles the handler automatically.`

	rollbackGuide := `### .NET (IIS .ashx) Rollback Guide
1. Delete ` + "`noone.ashx`" + ` from the IIS web root (e.g., ` + "`del C:\\inetpub\\wwwroot\\noone.ashx`" + `).
2. IIS immediately stops serving the endpoint with zero impact on existing ASP.NET pages.`

	return &GeneratedScript{
		Runtime:       "dotnet",
		Profile:       "iis-ashx",
		Filename:      "noone.ashx",
		ContentType:   "text/plain; charset=utf-8",
		Content:       content,
		DeployGuide:   deployGuide,
		RollbackGuide: rollbackGuide,
		SHA256:        sha256HexString(content),
	}
}

func generateNode(pskHex string, jsBytes []byte) *GeneratedScript {
	connSrc := strings.TrimSpace(string(jsBytes))

	content := fmt.Sprintf(`'use strict';
// NoOne Official Management Script for Node.js 16 / 22+ (CommonJS).
// Inline PSK mode: zero host environment variables and zero external npm dependencies.
// Usage:
//   Express:  app.use(require('./noone-middleware'));
//   Raw HTTP: const noone = require('./noone-middleware');
//             http.createServer((req, res) => noone(req, res, () => normalHandler(req, res)));

const NOONE_PSK_HEX = '%s';
const NN_MIN_FRAME_SIZE = 31;
const NN_MAX_FRAME_SIZE = 5 * 1024 * 1024;

const EmbeddedConnector = (() => {
  const mod = { exports: {} };
  (function (module, exports) {
%s
  })(mod, mod.exports);
  return mod.exports;
})();

const connector = new EmbeddedConnector.NoOneConnector(Buffer.from(NOONE_PSK_HEX, 'hex'));

function peekFirstMagicMatch(req, magic) {
  return new Promise((resolve) => {
    let settled = false;
    const finish = (matched) => {
      if (settled) return;
      settled = true;
      resolve(matched);
    };
    const onReadable = () => {
      const chunk = req.read();
      if (chunk === null) {
        return;
      }
      req.removeListener('readable', onReadable);
      req.removeListener('end', onEnd);
      req.removeListener('error', onEnd);
      req.unshift(chunk);
      finish(chunk.length >= 2 && chunk[0] === magic[0] && chunk[1] === magic[1]);
    };
    const onEnd = () => {
      req.removeListener('readable', onReadable);
      req.removeListener('end', onEnd);
      req.removeListener('error', onEnd);
      finish(false);
    };
    req.on('readable', onReadable);
    req.once('end', onEnd);
    req.once('error', onEnd);
  });
}

function readBodyCapped(req, maxBytes) {
  return new Promise((resolve, reject) => {
    const chunks = [];
    let total = 0;
    let overflow = false;
    let settled = false;
    const done = (err, val) => {
      if (settled) return;
      settled = true;
      if (err) reject(err);
      else resolve(val);
    };
    req.on('data', (c) => {
      total += c.length;
      if (total <= maxBytes) {
        chunks.push(c);
      } else {
        overflow = true;
        chunks.length = 0;
      }
    });
    req.on('end', () => done(null, { buffer: overflow ? null : Buffer.concat(chunks), total, overflow }));
    req.on('aborted', () => done(new Error('request aborted')));
    req.on('error', (err) => done(err));
  });
}

async function nooneMiddleware(req, res, next) {
  const passThrough = () => {
    if (typeof next === 'function') {
      next();
      return;
    }
    res.writeHead(200, { 'Content-Type': 'application/json; charset=utf-8' });
    res.end('{"status":"ok"}');
  };

  if (req.method !== 'POST') {
    passThrough();
    return;
  }
  const ct = String((req.headers && req.headers['content-type']) || '').toLowerCase();
  if (!ct.includes('application/octet-stream')) {
    passThrough();
    return;
  }
  const cl = req.headers && req.headers['content-length'] ? parseInt(req.headers['content-length'], 10) : -1;
  if (Number.isFinite(cl) && cl >= 0 && (cl < NN_MIN_FRAME_SIZE || cl > NN_MAX_FRAME_SIZE)) {
    passThrough();
    return;
  }

  // Peek first chunk without draining; if the 2-byte NNEP magic does not match, unshift and pass through intact!
  const magicMatch = await peekFirstMagicMatch(req, connector.magic);
  if (!magicMatch) {
    passThrough();
    return;
  }

  let bodyInfo;
  try {
    bodyInfo = await readBodyCapped(req, NN_MAX_FRAME_SIZE);
  } catch (_) {
    passThrough();
    return;
  }

  if (bodyInfo.buffer && bodyInfo.total >= NN_MIN_FRAME_SIZE && bodyInfo.total <= NN_MAX_FRAME_SIZE) {
    let out = null;
    try {
      out = await connector.handleInboundFrameAsync(bodyInfo.buffer, Math.floor(Date.now() / 1000));
    } catch (_) {
      out = null;
    }
    if (out !== null) {
      res.writeHead(200, {
        'Content-Type': 'application/octet-stream',
        'Content-Length': out.length,
      });
      res.end(out);
      return;
    }
  }

  req.rawBody = bodyInfo.buffer;
  passThrough();
}

nooneMiddleware.handle = nooneMiddleware;
module.exports = nooneMiddleware;
`, pskHex, connSrc)

	deployGuide := `### Node.js (16 / 22+) Deployment Guide
1. Save the generated ` + "`noone-middleware.js`" + ` into your target Node.js service directory.
2. Register ` + "`app.use(require('./noone-middleware'));`" + ` in Express, or wrap your native ` + "`http.createServer`" + ` handler with ` + "`noone(req, res, () => normalHandler(req, res))`" + `.
3. Zero npm dependencies and zero environment variables required (PSK is inlined). Normal GET and standard business POST requests are never buffered and pass through untouched.
4. Enter any route on your Node.js service in NoOne Control (e.g., ` + "`http://<host>:3000/`" + `) and click "Test Connection", "Add Site", or "Save & Enter Site".`

	rollbackGuide := `### Node.js Rollback Guide
1. Remove the ` + "`noone-middleware`" + ` reference from your entry code and delete ` + "`noone-middleware.js`" + `.
2. Restart the Node.js process to return completely to baseline.`

	return &GeneratedScript{
		Runtime:       "nodejs",
		Profile:       "cjs",
		Filename:      "noone-middleware.js",
		ContentType:   "text/javascript; charset=utf-8",
		Content:       content,
		DeployGuide:   deployGuide,
		RollbackGuide: rollbackGuide,
		SHA256:        sha256HexString(content),
	}
}

func generateNodeESM(pskHex string, jsBytes []byte) *GeneratedScript {
	connSrc := strings.TrimSpace(string(jsBytes))

	content := fmt.Sprintf(`// NoOne Official Management Script for Node.js 16 / 22+ (ES Module / .mjs).
// Inline PSK mode: zero host environment variables and zero external npm dependencies.
// Usage:
//   Express (ESM):  import noone from './noone-middleware.mjs'; app.use(noone);
//   Raw HTTP (ESM): import noone from './noone-middleware.mjs';
//                   http.createServer((req, res) => noone(req, res, () => normalHandler(req, res)));

import { createRequire } from 'node:module';

const require = createRequire(import.meta.url);
const NOONE_PSK_HEX = '%s';
const NN_MIN_FRAME_SIZE = 31;
const NN_MAX_FRAME_SIZE = 5 * 1024 * 1024;

const EmbeddedConnector = (() => {
  const mod = { exports: {} };
  (function (module, exports, require) {
%s
  })(mod, mod.exports, require);
  return mod.exports;
})();

const connector = new EmbeddedConnector.NoOneConnector(Buffer.from(NOONE_PSK_HEX, 'hex'));

function peekFirstMagicMatch(req, magic) {
  return new Promise((resolve) => {
    let settled = false;
    const finish = (matched) => {
      if (settled) return;
      settled = true;
      resolve(matched);
    };
    const onReadable = () => {
      const chunk = req.read();
      if (chunk === null) return;
      req.removeListener('readable', onReadable);
      req.removeListener('end', onEnd);
      req.removeListener('error', onEnd);
      req.unshift(chunk);
      finish(chunk.length >= 2 && chunk[0] === magic[0] && chunk[1] === magic[1]);
    };
    const onEnd = () => {
      req.removeListener('readable', onReadable);
      req.removeListener('end', onEnd);
      req.removeListener('error', onEnd);
      finish(false);
    };
    req.on('readable', onReadable);
    req.once('end', onEnd);
    req.once('error', onEnd);
  });
}

function readBodyCapped(req, maxBytes) {
  return new Promise((resolve, reject) => {
    const chunks = [];
    let total = 0;
    let overflow = false;
    let settled = false;
    const done = (err, val) => {
      if (settled) return;
      settled = true;
      if (err) reject(err);
      else resolve(val);
    };
    req.on('data', (c) => {
      total += c.length;
      if (total <= maxBytes) {
        chunks.push(c);
      } else {
        overflow = true;
        chunks.length = 0;
      }
    });
    req.on('end', () => done(null, { buffer: overflow ? null : Buffer.concat(chunks), total, overflow }));
    req.on('aborted', () => done(new Error('request aborted')));
    req.on('error', (err) => done(err));
  });
}

export async function nooneMiddleware(req, res, next) {
  const passThrough = () => {
    if (typeof next === 'function') {
      next();
      return;
    }
    res.writeHead(200, { 'Content-Type': 'application/json; charset=utf-8' });
    res.end('{"status":"ok"}');
  };

  if (req.method !== 'POST') {
    passThrough();
    return;
  }
  const ct = String((req.headers && req.headers['content-type']) || '').toLowerCase();
  if (!ct.includes('application/octet-stream')) {
    passThrough();
    return;
  }
  const cl = req.headers && req.headers['content-length'] ? parseInt(req.headers['content-length'], 10) : -1;
  if (Number.isFinite(cl) && cl >= 0 && (cl < NN_MIN_FRAME_SIZE || cl > NN_MAX_FRAME_SIZE)) {
    passThrough();
    return;
  }

  const magicMatch = await peekFirstMagicMatch(req, connector.magic);
  if (!magicMatch) {
    passThrough();
    return;
  }

  let bodyInfo;
  try {
    bodyInfo = await readBodyCapped(req, NN_MAX_FRAME_SIZE);
  } catch (_) {
    passThrough();
    return;
  }

  if (bodyInfo.buffer && bodyInfo.total >= NN_MIN_FRAME_SIZE && bodyInfo.total <= NN_MAX_FRAME_SIZE) {
    let out = null;
    try {
      out = await connector.handleInboundFrameAsync(bodyInfo.buffer, Math.floor(Date.now() / 1000));
    } catch (_) {
      out = null;
    }
    if (out !== null) {
      res.writeHead(200, {
        'Content-Type': 'application/octet-stream',
        'Content-Length': out.length,
      });
      res.end(out);
      return;
    }
  }

  req.rawBody = bodyInfo.buffer;
  passThrough();
}

nooneMiddleware.handle = nooneMiddleware;
export default nooneMiddleware;
`, pskHex, connSrc)

	deployGuide := `### Node.js (16 / 22+ ES Module) Deployment Guide
1. Save the generated ` + "`noone-middleware.mjs`" + ` into your ESM Node.js service directory (` + "`\"type\": \"module\"`" + `, Express ESM, Fastify, or native HTTP).
2. Import and register ` + "`import noone from './noone-middleware.mjs'; app.use(noone);`" + ` (or wrap ` + "`http.createServer`" + `).
3. Zero npm dependencies and zero environment variables required (PSK is inlined). Normal GET and standard business POST traffic passes through untouched.
4. Enter any route on your Node.js service in NoOne Control (e.g., ` + "`http://<host>:3000/`" + `) and click "Test Connection", "Add Site", or "Save & Enter Site".`

	rollbackGuide := `### Node.js (ESM) Rollback Guide
1. Remove the ` + "`noone-middleware.mjs`" + ` import from your entry file and delete ` + "`noone-middleware.mjs`" + `.
2. Restart the Node.js process to return completely to baseline.`

	return &GeneratedScript{
		Runtime:       "nodejs",
		Profile:       "esm",
		Filename:      "noone-middleware.mjs",
		ContentType:   "text/javascript; charset=utf-8",
		Content:       content,
		DeployGuide:   deployGuide,
		RollbackGuide: rollbackGuide,
		SHA256:        sha256HexString(content),
	}
}

func generateASP(pskHex string, aspBytes []byte) *GeneratedScript {
	src := string(aspBytes)
	const envLookup = `try { hex = String(Application("NOONE_PSK_HEX")); } catch (e) { return; }`
	inlineAssign := fmt.Sprintf(`hex = "%s";`, pskHex)
	content := strings.Replace(src, envLookup, inlineAssign, 1)

	deployGuide := `### Classic ASP (IIS JScript ES3) Deployment Guide
1. Copy the generated ` + "`noone.asp`" + ` directly into your IIS Classic ASP web root (e.g., ` + "`C:\\inetpub\\wwwroot\\noone.asp`" + `).
2. Zero external COM crypto dependencies and zero IIS Application variables required (the 32-byte PSK and ` + "`diag.sys_info`" + ` collector are inlined in strict ES3 JScript).
3. Enter the endpoint URL in NoOne Control (e.g., ` + "`https://<host>/noone.asp`" + `) and click "Test Connection" or "Save & Enter Site".
4. Supports System Diagnostics and dynamic NNEP plugins; unauthenticated requests return empty pass-through.`

	rollbackGuide := `### Classic ASP Rollback Guide
1. Delete ` + "`noone.asp`" + ` from the IIS web root (e.g., ` + "`del C:\\inetpub\\wwwroot\\noone.asp`" + `).
2. IIS immediately stops serving the endpoint without restarting the App Pool.`

	return &GeneratedScript{
		Runtime:       "asp",
		Profile:       "standalone",
		Filename:      "noone.asp",
		ContentType:   "text/plain; charset=utf-8",
		Content:       content,
		DeployGuide:   deployGuide,
		RollbackGuide: rollbackGuide,
		SHA256:        sha256HexString(content),
	}
}
