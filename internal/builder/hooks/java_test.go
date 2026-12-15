package hooks

import (
	"strings"
	"testing"

	"noone/internal/comm/traffic"
)

func TestJavaJSPLightweightFirstPacketContract(t *testing.T) {
	generated, err := GenerateJavaJSPWithTrafficProfile(
		strings.Repeat("01", 32),
		"0123456789ab",
		strings.Repeat("02", 12),
		traffic.DefaultTrafficProfile(),
	)
	if err != nil {
		t.Fatal(err)
	}
	for _, removed := range []string{
		"NNStreamSink",
		"NNDuplexEndpoint",
		"nnDuplexEndpoints",
		"nnValidateUpgrade",
		"X-NNEP-Upgrade",
		"X-NNEP-Duplex",
		"application/grpc+nnep",
	} {
		if strings.Contains(generated.Content, removed) {
			t.Errorf("generated JSP contains first-packet stream implementation %q", removed)
		}
	}
	for _, required := range []string{
		"private static final int NN_TRACK_JSP = 64;",
		"private static final int NN_TRACK_JAKARTA_JSP = 128;",
		"nnJakartaRequest(request.getClass())",
		"getConstructor(byte[].class, byte[].class, Integer.TYPE, Object.class)",
		"\"install_bridge\".equals(args[0])",
		"\"uninstall_bridge\".equals(args[0])",
		"bridge.equals(new Object[]{\"init\", args[3]})",
		"ClassLoader parent = getClass().getClassLoader();",
		"new NNBridgeLoader(parent).define",
		"application.setAttribute(NN_STREAM_ATTR, bridge);",
		"new Object[]{\"is_stream\", request}",
		"new Object[]{\"handle\", request, response}",
	} {
		if !strings.Contains(generated.Content, required) {
			t.Errorf("generated JSP is missing staged bridge contract %q", required)
		}
	}
	for _, unresolved := range []string{"%s", "%d", "%t", "%!("} {
		if index := strings.Index(generated.Content, unresolved); index >= 0 {
			start := index - 20
			if start < 0 {
				start = 0
			}
			end := index + 20
			if end > len(generated.Content) {
				end = len(generated.Content)
			}
			t.Errorf("generated JSP contains unresolved format directive %q near %q", unresolved, generated.Content[start:end])
		}
	}
	if strings.Index(generated.Content, "new Object[]{\"is_stream\", request}") > strings.Index(generated.Content, ".equalsIgnoreCase(request.getMethod())") {
		t.Error("unary method matching precedes staged stream detection")
	}
}
