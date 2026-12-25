//go:build interop

package interop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"noone/internal/app"
	"noone/internal/assets"
	"noone/internal/comm/envelope"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/traffic"
)

const desktopScreenshotInteropPluginPath = "internal/assets/dist/plugins/DesktopScreenshotPlugin.class"

type desktopScreenshotTargetReady struct {
	URL                  string `json:"url"`
	Port                 int    `json:"port"`
	JVMVersion           string `json:"jvm_version"`
	OSName               string `json:"os_name"`
	OSArch               string `json:"os_arch"`
	HeadlessProperty     bool   `json:"headless_property"`
	HeadlessRuntime      bool   `json:"headless_runtime"`
	Headless             bool   `json:"headless"`
	DesktopModulePresent bool   `json:"desktop_module_present"`
	Display              string `json:"display"`
	WaylandDisplay       string `json:"wayland_display"`
	ConnectorPath        string `json:"connector_path"`
	PluginPath           string `json:"plugin_path"`
	ResponseCarrier      string `json:"response_carrier"`
	ResponseEncoding     string `json:"response_encoding"`
	ResponseField        string `json:"response_field"`
	ResponseContentType  string `json:"response_content_type"`
}

type desktopScreenshotJavaTarget struct {
	t      *testing.T
	ready  desktopScreenshotTargetReady
	keys   envelope.DerivedKeys
	client *http.Client
}

type desktopScreenshotRPC struct {
	header   envelope.Header
	response map[string]any
}

func loadDesktopScreenshotTarget(t *testing.T, envName string) *desktopScreenshotJavaTarget {
	t.Helper()
	rawReadyPath := os.Getenv(envName)
	if rawReadyPath == "" {
		t.Skipf("%s is not set", envName)
	}
	raw, err := os.ReadFile(rawReadyPath)
	if err != nil {
		t.Fatalf("read ready file %s: %v", rawReadyPath, err)
	}
	var ready desktopScreenshotTargetReady
	if err := json.Unmarshal(raw, &ready); err != nil {
		t.Fatalf("decode ready file %s: %v", rawReadyPath, err)
	}
	if ready.URL == "" {
		t.Fatalf("ready file %s has empty url", rawReadyPath)
	}
	pskHex := os.Getenv("DESKTOP_SCREENSHOT_JAVA_PSK_HEX")
	psk, err := hex.DecodeString(pskHex)
	if err != nil || len(psk) != envelope.KeySize {
		t.Fatalf("DESKTOP_SCREENSHOT_JAVA_PSK_HEX must be %d bytes of hex: %v", envelope.KeySize, err)
	}
	baseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatalf("DefaultSiteBaseID: %v", err)
	}
	keys, err := envelope.DeriveKeys(psk, baseID)
	if err != nil {
		t.Fatalf("DeriveKeys: %v", err)
	}
	return &desktopScreenshotJavaTarget{
		t:     t,
		ready: ready,
		keys:  keys,
		client: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

func (target *desktopScreenshotJavaTarget) send(mode uint8, request map[string]any) desktopScreenshotRPC {
	target.t.Helper()
	plain, err := ntlv.EncodeMap(request)
	if err != nil {
		target.t.Fatalf("EncodeMap: %v", err)
	}
	now := uint32(time.Now().Unix())
	nonce, err := envelope.MakeStatelessNonce(now)
	if err != nil {
		target.t.Fatalf("MakeStatelessNonce: %v", err)
	}
	traceID, err := envelope.NewTraceID()
	if err != nil {
		target.t.Fatalf("NewTraceID: %v", err)
	}
	wire, err := envelope.PackFrame(target.keys, envelope.Header{
		Mode:        mode,
		CipherSuite: envelope.SuiteAES128CTRHMACSHA256,
		EndpointID:  envelope.MakeEndpointID(target.keys.SiteBaseID, [envelope.WorkerSubIDSize]byte{}),
		Nonce:       nonce,
		TraceID:     traceID,
	}, plain)
	if err != nil {
		target.t.Fatalf("PackFrame: %v", err)
	}
	requestHTTP, err := http.NewRequest(http.MethodPost, target.ready.URL, bytes.NewReader(wire))
	if err != nil {
		target.t.Fatalf("NewRequest: %v", err)
	}
	requestHTTP.Header.Set("Content-Type", "application/octet-stream")
	responseHTTP, err := target.client.Do(requestHTTP)
	if err != nil {
		target.t.Fatalf("POST %s: %v", target.ready.URL, err)
	}
	defer responseHTTP.Body.Close()
	responseBody, err := io.ReadAll(responseHTTP.Body)
	if err != nil {
		target.t.Fatalf("read response body: %v", err)
	}
	if responseHTTP.StatusCode != http.StatusOK {
		target.t.Fatalf("target returned HTTP %d: %s", responseHTTP.StatusCode, string(responseBody))
	}
	if target.ready.ResponseContentType != "" {
		if got := responseHTTP.Header.Get("Content-Type"); got != target.ready.ResponseContentType {
			target.t.Fatalf("response Content-Type = %q, want %q", got, target.ready.ResponseContentType)
		}
	}
	responseWire := responseBody
	switch target.ready.ResponseCarrier {
	case "", "raw_body":
	case "header":
		value := responseHTTP.Header.Get(target.ready.ResponseField)
		if value == "" {
			target.t.Fatalf("response header %q is missing", target.ready.ResponseField)
		}
		responseWire, err = decodeDesktopWirePayload(target.ready.ResponseEncoding, value)
		if err != nil {
			target.t.Fatalf("decode response header %q (%s): %v", target.ready.ResponseField, target.ready.ResponseEncoding, err)
		}
	case "cookie":
		var cookieValue string
		for _, cookie := range responseHTTP.Cookies() {
			if cookie.Name == target.ready.ResponseField {
				cookieValue = cookie.Value
				break
			}
		}
		if cookieValue == "" {
			target.t.Fatalf("response cookie %q is missing", target.ready.ResponseField)
		}
		responseWire, err = decodeDesktopWirePayload(target.ready.ResponseEncoding, cookieValue)
		if err != nil {
			target.t.Fatalf("decode response cookie %q (%s): %v", target.ready.ResponseField, target.ready.ResponseEncoding, err)
		}
	default:
		target.t.Fatalf("unsupported response carrier %q", target.ready.ResponseCarrier)
	}
	header, responsePlain, err := envelope.UnpackFrame(target.keys, responseWire, envelope.UnpackOptions{
		ExpectResponse: true,
		NowUnix:        uint32(time.Now().Unix()),
	})
	if errors.Is(err, envelope.ErrTimestampSkew) && len(responseWire) >= envelope.HeaderSize {
		responseNow := binary.BigEndian.Uint32(responseWire[24:28])
		header, responsePlain, err = envelope.UnpackFrame(target.keys, responseWire, envelope.UnpackOptions{
			ExpectResponse: true,
			NowUnix:        responseNow,
		})
	}
	if err != nil {
		target.t.Fatalf("UnpackFrame: %v", err)
	}
	if (header.Flags&envelope.FlagGzip) != 0 && (header.Flags&envelope.FlagBootstrap) == 0 && len(responsePlain) > 0 {
		responsePlain, err = envelope.DecompressGzipLimited(responsePlain, envelope.MaxFramePayloadBytes)
		if err != nil {
			target.t.Fatalf("DecompressGzipLimited: %v", err)
		}
	}
	decoded, err := ntlv.DecodeMap(responsePlain)
	if err != nil {
		target.t.Fatalf("DecodeMap: %v", err)
	}
	return desktopScreenshotRPC{header: header, response: decoded}
}

func decodeDesktopWirePayload(encoding, value string) ([]byte, error) {
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "", "raw":
		return []byte(value), nil
	case "base64url":
		decoded, err := base64.RawURLEncoding.DecodeString(value)
		if err == nil {
			return decoded, nil
		}
		return base64.URLEncoding.DecodeString(value)
	case "hex":
		return hex.DecodeString(value)
	default:
		return nil, fmt.Errorf("unsupported response encoding %q", encoding)
	}
}

func (target *desktopScreenshotJavaTarget) requireHandshake() {
	target.t.Helper()
	rpc := target.send(envelope.ModeHandshake, map[string]any{
		"ver": int32(envelope.ProtocolVer),
	})
	if rpc.header.Mode != envelope.ModeHandshake {
		target.t.Fatalf("handshake mode = %d", rpc.header.Mode)
	}
	if status := ntlv.ScalarString(rpc.response["status"]); status != "ok" {
		target.t.Fatalf("handshake status = %q response=%v", status, rpc.response)
	}
	runtimeInfo, ok := ntlv.GetMap(rpc.response, "runtime")
	if !ok {
		target.t.Fatalf("handshake runtime missing: %v", rpc.response)
	}
	if language := ntlv.ScalarString(runtimeInfo["language"]); language != "java" {
		target.t.Fatalf("handshake runtime.language = %q", language)
	}
	capabilities, ok := ntlv.GetMap(rpc.response, "capabilities")
	if !ok || len(capabilities) == 0 {
		target.t.Fatalf("handshake capabilities missing: %v", rpc.response)
	}
	if gzip := ntlv.ScalarString(capabilities["gzip_supported"]); gzip != "1" {
		target.t.Fatalf("handshake gzip_supported = %q", gzip)
	}
}

func (target *desktopScreenshotJavaTarget) loadDesktopPlugin(payload []byte) {
	target.t.Helper()
	digest := sha256.Sum256(payload)
	rpc := target.send(envelope.ModeUnaryRPC, map[string]any{
		"op":         "plugin_load",
		"plugin_id":  "desktop.screenshot",
		"plugin_ver": "1.0.0",
		"payload":    payload,
		"sha256":     digest[:],
	})
	if status := ntlv.ScalarString(rpc.response["status"]); status != "ok" {
		target.t.Fatalf("plugin_load status = %q response=%v", status, rpc.response)
	}
}

func (target *desktopScreenshotJavaTarget) execDesktopPlugin(args map[string]any) map[string]any {
	target.t.Helper()
	rpc := target.send(envelope.ModeUnaryRPC, map[string]any{
		"op":         "plugin_exec",
		"plugin_id":  "desktop.screenshot",
		"plugin_ver": "1.0.0",
		"args":       args,
	})
	if status := ntlv.ScalarString(rpc.response["status"]); status != "ok" {
		target.t.Fatalf("plugin_exec status = %q response=%v", status, rpc.response)
	}
	data, ok := ntlv.GetMap(rpc.response, "data")
	if !ok {
		target.t.Fatalf("plugin_exec data missing: %v", rpc.response)
	}
	return data
}

func requireDesktopField(t *testing.T, data map[string]any, key, want string) {
	t.Helper()
	if got := ntlv.ScalarString(data[key]); got != want {
		t.Fatalf("%s = %q, want %q; data=%v", key, got, want, data)
	}
}

type desktopScreenshotDisplay struct {
	Index       int    `json:"index"`
	ID          string `json:"id"`
	Primary     int    `json:"primary"`
	X           int    `json:"x"`
	Y           int    `json:"y"`
	Width       int    `json:"width"`
	Height      int    `json:"height"`
	DPI         int    `json:"dpi"`
	ScaleFactor string `json:"scale_factor"`
	DPISource   string `json:"dpi_source"`
}

func parseDesktopDisplays(t *testing.T, data map[string]any) []desktopScreenshotDisplay {
	t.Helper()
	raw := ntlv.ScalarString(data["displays_json"])
	var displays []desktopScreenshotDisplay
	if err := json.Unmarshal([]byte(raw), &displays); err != nil {
		t.Fatalf("decode displays_json %q: %v", raw, err)
	}
	return displays
}

func desktopDisplayUnion(displays []desktopScreenshotDisplay) (int, int) {
	minX := displays[0].X
	minY := displays[0].Y
	maxX := displays[0].X + displays[0].Width
	maxY := displays[0].Y + displays[0].Height
	for _, display := range displays[1:] {
		minX = min(minX, display.X)
		minY = min(minY, display.Y)
		maxX = max(maxX, display.X+display.Width)
		maxY = max(maxY, display.Y+display.Height)
	}
	return maxX - minX, maxY - minY
}

func requireDesktopCaptureFile(t *testing.T, data map[string]any, wantWidth, wantHeight int) []byte {
	t.Helper()
	outputPath := ntlv.ScalarString(data["path"])
	if outputPath == "" {
		t.Fatalf("capture path is empty: %v", data)
	}
	pngBytes, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("read captured PNG %s: %v", outputPath, err)
	}
	width, height := findPngIHDRDimensions(t, pngBytes)
	if width != wantWidth || height != wantHeight {
		t.Fatalf("PNG IHDR dimensions = %dx%d, want %dx%d", width, height, wantWidth, wantHeight)
	}
	if got := ntlv.ScalarString(data["width"]); got != strconv.Itoa(width) {
		t.Fatalf("capture width = %q, PNG IHDR = %d", got, width)
	}
	if got := ntlv.ScalarString(data["height"]); got != strconv.Itoa(height) {
		t.Fatalf("capture height = %q, PNG IHDR = %d", got, height)
	}
	if got := ntlv.ScalarString(data["file_size"]); got != strconv.Itoa(len(pngBytes)) {
		t.Fatalf("capture file_size = %q, file = %d", got, len(pngBytes))
	}
	digest := sha256.Sum256(pngBytes)
	if got := ntlv.ScalarString(data["sha256"]); got != hex.EncodeToString(digest[:]) {
		t.Fatalf("capture sha256 = %q, file = %s", got, hex.EncodeToString(digest[:]))
	}
	return pngBytes
}

func desktopResultAny(values map[string]string) map[string]any {
	out := make(map[string]any, len(values))
	for key, value := range values {
		out[key] = value
	}
	return out
}

func findPngIHDRDimensions(t *testing.T, pngBytes []byte) (int, int) {
	t.Helper()
	signature := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	if !bytes.Equal(pngBytes[:min(len(pngBytes), len(signature))], signature) {
		t.Fatalf("invalid PNG signature: %x", pngBytes[:min(len(pngBytes), 16)])
	}
	if len(pngBytes) < 24 || string(pngBytes[12:16]) != "IHDR" {
		t.Fatalf("PNG IHDR missing")
	}
	width := int(binary.BigEndian.Uint32(pngBytes[16:20]))
	height := int(binary.BigEndian.Uint32(pngBytes[20:24]))
	return width, height
}

func desktopScreenshotTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatalf("EvalSymlinks(%s): %v", dir, err)
	}
	return resolved
}

func TestDesktopScreenshotJavaInterop(t *testing.T) {
	if os.Getenv("DESKTOP_SCREENSHOT_JAVA_PSK_HEX") == "" {
		t.Skip("DESKTOP_SCREENSHOT_JAVA_PSK_HEX is not set")
	}
	payload, err := os.ReadFile(filepath.Join(repoRoot(), desktopScreenshotInteropPluginPath))
	if err != nil {
		t.Fatalf("read desktop screenshot plugin payload: %v", err)
	}
	if len(payload) == 0 {
		t.Fatal("desktop screenshot plugin payload is empty")
	}

	t.Run("headless", func(t *testing.T) {
		headless := loadDesktopScreenshotTarget(t, "DESKTOP_SCREENSHOT_JAVA_HEADLESS_READY")
		headless.requireHandshake()
		if !headless.ready.Headless || !headless.ready.DesktopModulePresent {
			t.Fatalf("headless target readiness = %+v", headless.ready)
		}
		headless.loadDesktopPlugin(payload)
		probe := headless.execDesktopPlugin(map[string]any{"action": "probe"})
		requireDesktopField(t, probe, "ok", "1")
		requireDesktopField(t, probe, "action", "probe")
		requireDesktopField(t, probe, "runtime", "java")
		requireDesktopField(t, probe, "supported", "0")
		requireDesktopField(t, probe, "available", "0")
		requireDesktopField(t, probe, "headless", "1")
		requireDesktopField(t, probe, "desktop_module_present", "1")
		requireDesktopField(t, probe, "reason_code", "headless_jvm")
		requireDesktopField(t, probe, "display_count", "0")

		allowedRoot := desktopScreenshotTempDir(t)
		outsideRoot := desktopScreenshotTempDir(t)
		missingPath := headless.execDesktopPlugin(map[string]any{
			"action":        "capture",
			"allowed_roots": []string{allowedRoot},
		})
		requireDesktopField(t, missingPath, "ok", "0")
		requireDesktopField(t, missingPath, "error_code", "permission_denied")
		requireDesktopField(t, missingPath, "reason_code", "path_required_for_allowed_roots")
		outsideCapture := headless.execDesktopPlugin(map[string]any{
			"action":        "capture",
			"output_path":   filepath.Join(outsideRoot, "shot.png"),
			"allowed_roots": []string{allowedRoot},
		})
		requireDesktopField(t, outsideCapture, "ok", "0")
		requireDesktopField(t, outsideCapture, "error_code", "permission_denied")
		requireDesktopField(t, outsideCapture, "reason_code", "path_outside_allowed_roots")
	})

	t.Run("cropped", func(t *testing.T) {
		cropped := loadDesktopScreenshotTarget(t, "DESKTOP_SCREENSHOT_JAVA_CROPPED_READY")
		cropped.requireHandshake()
		if cropped.ready.DesktopModulePresent {
			t.Fatalf("cropped target unexpectedly contains java.desktop: %+v", cropped.ready)
		}
		cropped.loadDesktopPlugin(payload)
		croppedProbe := cropped.execDesktopPlugin(map[string]any{"action": "probe"})
		requireDesktopField(t, croppedProbe, "ok", "1")
		requireDesktopField(t, croppedProbe, "desktop_module_present", "0")
		requireDesktopField(t, croppedProbe, "reason_code", "desktop_module_missing")
		croppedCapture := cropped.execDesktopPlugin(map[string]any{
			"action":      "capture",
			"output_path": filepath.Join(desktopScreenshotTempDir(t), "cropped.png"),
		})
		requireDesktopField(t, croppedCapture, "ok", "0")
		requireDesktopField(t, croppedCapture, "error_code", "capability_unavailable")
		requireDesktopField(t, croppedCapture, "reason_code", "desktop_module_missing")
	})

	t.Run("graphical", func(t *testing.T) {
		if os.Getenv("DESKTOP_SCREENSHOT_JAVA_GRAPHICAL_READY") == "" {
			t.Skip("DESKTOP_SCREENSHOT_JAVA_GRAPHICAL_READY is not set")
		}
		graphical := loadDesktopScreenshotTarget(t, "DESKTOP_SCREENSHOT_JAVA_GRAPHICAL_READY")
		graphical.requireHandshake()
		if graphical.ready.Headless || !graphical.ready.DesktopModulePresent {
			t.Fatalf("graphical target readiness = %+v", graphical.ready)
		}
		graphical.loadDesktopPlugin(payload)
		graphicalProbe := graphical.execDesktopPlugin(map[string]any{"action": "probe"})
		requireDesktopField(t, graphicalProbe, "ok", "1")
		requireDesktopField(t, graphicalProbe, "supported", "1")
		requireDesktopField(t, graphicalProbe, "available", "1")
		requireDesktopField(t, graphicalProbe, "headless", "0")
		requireDesktopField(t, graphicalProbe, "desktop_module_present", "1")
		displays := parseDesktopDisplays(t, graphicalProbe)
		requireDesktopField(t, graphicalProbe, "display_count", strconv.Itoa(len(displays)))
		if len(displays) == 0 {
			t.Fatalf("graphical probe returned no displays: %v", graphicalProbe)
		}
		primaryIndex := -1
		for index, display := range displays {
			if display.Index != index {
				t.Fatalf("display[%d].index = %d", index, display.Index)
			}
			if display.Width <= 0 || display.Height <= 0 {
				t.Fatalf("display[%d] has invalid size: %+v", index, display)
			}
			if display.Primary == 1 && primaryIndex == -1 {
				primaryIndex = index
			}
		}
		if primaryIndex == -1 {
			primaryIndex = 0
		}
		if os.Getenv("DESKTOP_SCREENSHOT_EXPECT_DUAL_DISPLAY") == "1" {
			if len(displays) != 2 {
				t.Fatalf("dual-display probe returned %d displays: %+v", len(displays), displays)
			}
			mainDisplay, negativeDisplay := displays[0], displays[1]
			if mainDisplay.Primary != 1 || mainDisplay.X != 0 || mainDisplay.Y != 0 ||
				mainDisplay.Width != 1280 || mainDisplay.Height != 1080 {
				t.Fatalf("unexpected main display: %+v", mainDisplay)
			}
			if negativeDisplay.Primary != 0 || negativeDisplay.X != -1280 || negativeDisplay.Y != 0 ||
				negativeDisplay.Width != 1280 || negativeDisplay.Height != 1080 {
				t.Fatalf("unexpected negative-coordinate display: %+v", negativeDisplay)
			}
		}
		primaryDisplay := displays[primaryIndex]
		allWidth, allHeight := desktopDisplayUnion(displays)

		root := desktopScreenshotTempDir(t)
		outputPath := filepath.Join(root, "desktop-primary.png")
		capture := graphical.execDesktopPlugin(map[string]any{
			"action":           "capture",
			"target":           "primary",
			"output_path":      outputPath,
			"overwrite":        "0",
			"inline":           "1",
			"max_inline_bytes": "524288",
			"allowed_roots":    []string{root},
		})
		requireDesktopField(t, capture, "ok", "1")
		requireDesktopField(t, capture, "action", "capture")
		requireDesktopField(t, capture, "runtime", "java")
		requireDesktopField(t, capture, "path", outputPath)
		requireDesktopField(t, capture, "temporary", "0")
		requireDesktopField(t, capture, "mime_type", "image/png")
		requireDesktopField(t, capture, "display_index", strconv.Itoa(primaryDisplay.Index))
		pngBytes := requireDesktopCaptureFile(t, capture, primaryDisplay.Width, primaryDisplay.Height)
		if len(pngBytes) <= 524288 {
			requireDesktopField(t, capture, "inline_included", "1")
			encoded := ntlv.ScalarString(capture["image_base64"])
			decoded, err := base64.StdEncoding.DecodeString(encoded)
			if err != nil {
				t.Fatalf("decode inline image_base64: %v", err)
			}
			if !bytes.Equal(decoded, pngBytes) {
				t.Fatal("inline image bytes differ from target file")
			}
		} else {
			requireDesktopField(t, capture, "inline_included", "0")
			requireDesktopField(t, capture, "inline_skipped_reason", "image_exceeds_max_inline_bytes")
		}

		overwriteDenied := graphical.execDesktopPlugin(map[string]any{
			"action":      "capture",
			"output_path": outputPath,
			"overwrite":   "0",
			"inline":      "0",
		})
		requireDesktopField(t, overwriteDenied, "ok", "0")
		requireDesktopField(t, overwriteDenied, "error_code", "already_exists")

		lowInlinePath := filepath.Join(root, "desktop-low-inline.png")
		lowInline := graphical.execDesktopPlugin(map[string]any{
			"action":           "capture",
			"output_path":      lowInlinePath,
			"overwrite":        "1",
			"inline":           "1",
			"max_inline_bytes": "1024",
		})
		requireDesktopField(t, lowInline, "ok", "1")
		lowBytes, err := os.ReadFile(lowInlinePath)
		if err != nil {
			t.Fatalf("read low-inline PNG: %v", err)
		}
		if len(lowBytes) > 1024 {
			requireDesktopField(t, lowInline, "inline_included", "0")
			requireDesktopField(t, lowInline, "inline_skipped_reason", "image_exceeds_max_inline_bytes")
			if _, exists := lowInline["image_base64"]; exists {
				t.Fatal("inline image_base64 returned above max_inline_bytes")
			}
		}

		allPath := filepath.Join(root, "desktop-all.png")
		allCapture := graphical.execDesktopPlugin(map[string]any{
			"action":      "capture",
			"target":      "all",
			"output_path": allPath,
			"inline":      "0",
		})
		requireDesktopField(t, allCapture, "ok", "1")
		requireDesktopField(t, allCapture, "target", "all")
		requireDesktopField(t, allCapture, "display_index", "-1")
		requireDesktopField(t, allCapture, "inline_included", "0")
		requireDesktopField(t, allCapture, "inline_skipped_reason", "inline_disabled")
		if _, exists := allCapture["image_base64"]; exists {
			t.Fatal("inline image_base64 returned with inline=0")
		}
		requireDesktopCaptureFile(t, allCapture, allWidth, allHeight)

		for _, display := range displays {
			displayPath := filepath.Join(root, "desktop-display-"+strconv.Itoa(display.Index)+".png")
			displayCapture := graphical.execDesktopPlugin(map[string]any{
				"action":        "capture",
				"target":        "display",
				"display_index": strconv.Itoa(display.Index),
				"output_path":   displayPath,
				"inline":        "0",
			})
			requireDesktopField(t, displayCapture, "ok", "1")
			requireDesktopField(t, displayCapture, "target", "display")
			requireDesktopField(t, displayCapture, "display_index", strconv.Itoa(display.Index))
			requireDesktopCaptureFile(t, displayCapture, display.Width, display.Height)
		}

		if len(displays) <= 32 {
			missingPath := filepath.Join(root, "desktop-missing-display.png")
			missingDisplay := graphical.execDesktopPlugin(map[string]any{
				"action":        "capture",
				"target":        "display",
				"display_index": strconv.Itoa(len(displays)),
				"output_path":   missingPath,
				"inline":        "0",
			})
			requireDesktopField(t, missingDisplay, "ok", "0")
			requireDesktopField(t, missingDisplay, "error_code", "display_not_found")
			if _, err := os.Stat(missingPath); !os.IsNotExist(err) {
				t.Fatalf("out-of-range capture created %s: %v", missingPath, err)
			}
		}

		temporaryCapture := graphical.execDesktopPlugin(map[string]any{
			"action": "capture",
			"target": "primary",
			"inline": "0",
		})
		requireDesktopField(t, temporaryCapture, "ok", "1")
		requireDesktopField(t, temporaryCapture, "temporary", "1")
		temporaryPath := ntlv.ScalarString(temporaryCapture["path"])
		t.Cleanup(func() {
			_ = os.Remove(temporaryPath)
		})
		requireDesktopCaptureFile(t, temporaryCapture, primaryDisplay.Width, primaryDisplay.Height)
	})

	for _, tc := range []struct {
		name        string
		envName     string
		carrier     string
		field       string
		contentType string
	}{
		{
			name:        "graphical-header-control-plane",
			envName:     "DESKTOP_SCREENSHOT_JAVA_HEADER_READY",
			carrier:     traffic.CarrierHeader,
			field:       "X-Desktop-Frame",
			contentType: "text/plain; charset=utf-8",
		},
		{
			name:        "graphical-cookie-control-plane",
			envName:     "DESKTOP_SCREENSHOT_JAVA_COOKIE_READY",
			carrier:     traffic.CarrierCookie,
			field:       "nnep_desktop_frame",
			contentType: "application/json",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if os.Getenv(tc.envName) == "" {
				t.Skipf("%s is not set", tc.envName)
			}
			target := loadDesktopScreenshotTarget(t, tc.envName)
			runDesktopNonBodyControlPlane(t, target, tc.carrier, tc.field, tc.contentType)
		})
	}
}

func runDesktopNonBodyControlPlane(
	t *testing.T,
	target *desktopScreenshotJavaTarget,
	carrierType string,
	fieldName string,
	contentType string,
) {
	t.Helper()
	ready := target.ready
	if ready.ResponseCarrier != carrierType ||
		ready.ResponseEncoding != traffic.EncodingBase64URL ||
		ready.ResponseField != fieldName ||
		ready.ResponseContentType != contentType {
		t.Fatalf("target response carrier readiness = %+v", ready)
	}
	profile := traffic.DefaultTrafficProfile()
	profile.ID = "desktop-screenshot-" + carrierType + "-interop"
	profile.Name = "Desktop screenshot " + carrierType + " interop"
	profile.Response.ContentType = contentType
	profile.Response.Encoding = traffic.EncodingBase64URL
	profile.Response.Carrier = traffic.CarrierSpec{Type: carrierType, FieldName: fieldName}
	hashedProfile, err := profile.WithHash()
	if err != nil {
		t.Fatalf("WithHash(%s): %v", carrierType, err)
	}

	workspace := desktopScreenshotTempDir(t)
	svc, err := app.Open(app.Options{WorkspaceDir: workspace, SkipLock: true})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := svc.Close(); closeErr != nil {
			t.Logf("app.Close: %v", closeErr)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:           "desktop-screenshot-" + carrierType + "-interop",
		Runtime:        "java",
		Endpoint:       ready.URL,
		PSKHex:         os.Getenv("DESKTOP_SCREENSHOT_JAVA_PSK_HEX"),
		TrafficProfile: &hashedProfile,
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	if _, err := svc.CheckConnection(ctx, app.AdminActor(), site.ID); err != nil {
		t.Fatalf("CheckConnection: %v", err)
	}

	probe, err := svc.ExecSitePlugin(ctx, app.AdminActor(), site.ID, app.ExecSitePluginInput{
		BuiltinID: assets.PluginIDDesktopScreenshot,
		Args:      map[string]string{"action": "probe"},
	})
	if err != nil {
		t.Fatalf("probe through control plane: %v", err)
	}
	if probe.Result["ok"] != "1" {
		t.Fatalf("probe result = %+v", probe.Result)
	}
	displays := parseDesktopDisplays(t, desktopResultAny(probe.Result))
	if len(displays) == 0 {
		t.Fatalf("probe returned no displays: %+v", probe.Result)
	}
	primaryDisplay := displays[0]
	for _, display := range displays {
		if display.Primary == 1 {
			primaryDisplay = display
			break
		}
	}

	outputPath := filepath.Join(workspace, "desktop-"+carrierType+".png")
	captured, err := svc.ExecSitePlugin(ctx, app.AdminActor(), site.ID, app.ExecSitePluginInput{
		BuiltinID: assets.PluginIDDesktopScreenshot,
		Args: map[string]string{
			"action":      "capture",
			"target":      "primary",
			"output_path": outputPath,
			"overwrite":   "1",
			"inline":      "1",
		},
	})
	if err != nil {
		t.Fatalf("capture through control plane: %v", err)
	}
	if captured.Result["ok"] != "1" {
		t.Fatalf("capture result = %+v", captured.Result)
	}
	if captured.Result["path"] != outputPath {
		t.Fatalf("capture path = %q, want %q", captured.Result["path"], outputPath)
	}
	if captured.Result["inline_included"] != "0" ||
		captured.Result["inline_skipped_reason"] != "non_body_response_carrier" {
		t.Fatalf("capture inline fields = %+v", captured.Result)
	}
	if _, exists := captured.Result["image_base64"]; exists {
		t.Fatalf("non-body capture retained image_base64: %+v", captured.Result)
	}
	requireDesktopCaptureFile(
		t,
		desktopResultAny(captured.Result),
		primaryDisplay.Width,
		primaryDisplay.Height,
	)

	carrierSeq := 0
	dispatchSeq := 0
	for _, entry := range captured.Logs {
		switch entry.Phase {
		case "carrier":
			if entry.Data["response_carrier"] == carrierType && entry.Data["inline"] == "0" {
				carrierSeq = entry.Seq
			}
		case "dispatch":
			if arguments, ok := entry.Data["arguments"].(map[string]string); ok && arguments["inline"] == "0" {
				dispatchSeq = entry.Seq
			}
		}
	}
	if carrierSeq == 0 || dispatchSeq == 0 || carrierSeq >= dispatchSeq {
		t.Fatalf("pre-dispatch carrier logs missing: carrier=%d dispatch=%d logs=%+v",
			carrierSeq, dispatchSeq, captured.Logs)
	}

	cache, err := svc.GetSitePluginsCache(ctx, site.ID, 10)
	if err != nil {
		t.Fatalf("GetSitePluginsCache: %v", err)
	}
	foundCapture := false
	for _, entry := range cache.History {
		if entry.Action != "exec" || !entry.HasResponse {
			continue
		}
		var stored struct {
			Result map[string]string `json:"result"`
			Logs   json.RawMessage   `json:"logs"`
		}
		if unmarshalErr := json.Unmarshal(entry.Response, &stored); unmarshalErr != nil {
			t.Fatalf("decode stored plugin history response: %v", unmarshalErr)
		}
		if stored.Result["path"] != outputPath {
			continue
		}
		foundCapture = true
		if stored.Result["inline_included"] != "0" ||
			stored.Result["inline_skipped_reason"] != "non_body_response_carrier" ||
			stored.Result["sha256"] != captured.Result["sha256"] ||
			stored.Result["file_size"] != captured.Result["file_size"] {
			t.Fatalf("stored capture result = %+v", stored.Result)
		}
		if _, exists := stored.Result["image_base64"]; exists {
			t.Fatalf("stored capture retained image_base64: %+v", stored.Result)
		}
		if strings.Contains(string(entry.Response), "image_base64") ||
			!strings.Contains(string(entry.Response), "non_body_response_carrier") {
			t.Fatalf("stored capture response = %s", entry.Response)
		}
	}
	if !foundCapture {
		t.Fatalf("capture history entry with path %q not found: %+v", outputPath, cache.History)
	}
}
