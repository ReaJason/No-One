package hooks

import (
	"encoding/xml"
	"io"
	"strings"
	"testing"

	"noone/internal/comm/traffic"
)

func TestJavaJSPLightweightFirstPacketContract(t *testing.T) {
	generators := []struct {
		name     string
		filename string
		generate func(string, string, string, traffic.TrafficProfile) (*BuildResult, error)
	}{
		{"jsp", "noone.jsp", GenerateJavaJSPWithTrafficProfile},
		{"jspx", "noone.jspx", GenerateJavaJSPXWithTrafficProfile},
	}
	for _, tc := range generators {
		t.Run(tc.name, func(t *testing.T) {
			generated, err := tc.generate(
				strings.Repeat("01", 32),
				"0123456789ab",
				strings.Repeat("02", 12),
				traffic.DefaultTrafficProfile(),
			)
			if err != nil {
				t.Fatal(err)
			}
			if generated.Profile != tc.name || generated.Filename != tc.filename {
				t.Fatalf("metadata = %s/%s, want %s/%s", generated.Profile, generated.Filename, tc.name, tc.filename)
			}
			for _, removed := range []string{
				"NNStreamSink",
				"NNDuplexEndpoint",
				"nnDuplexEndpoints",
				"nnValidateUpgrade",
				"X-NNEP-Upgrade",
				"X-NNEP-Duplex",
				"application/grpc+nnep",
				"nnChaCha20",
				"nnep2/",
				"NNBS\\u0001",
			} {
				if strings.Contains(generated.Content, removed) {
					t.Errorf("generated %s contains forbidden legacy symbol %q", tc.name, removed)
				}
			}
			if len(generated.Content) > 24576 {
				t.Errorf("generated %s size = %d, exceeds 24576 bootstrap budget", tc.name, len(generated.Content))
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
				"nnStreamBridge = bridge;",
				"new Object[]{\"is_stream\", request}",
				"new Object[]{\"handle\", request, response}",
				"\"nnep4/\"",
				"\"AES/CTR/NoPadding\"",
				"\"NNBS\\u0004\"",
			} {
				if !strings.Contains(generated.Content, required) {
					t.Errorf("generated %s is missing staged bridge / NNEP3 contract %q", tc.name, required)
				}
			}
			for _, forbidden := range []string{
				"application.getAttribute",
				"application.setAttribute",
				"application.removeAttribute",
				"NN_ATTR_KEY",
			} {
				if strings.Contains(generated.Content, forbidden) {
					t.Errorf("generated %s contains forbidden ServletContext contract %q", tc.name, forbidden)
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
					t.Errorf("generated %s contains unresolved format directive %q near %q", tc.name, unresolved, generated.Content[start:end])
				}
			}
			if strings.Index(generated.Content, "new Object[]{\"is_stream\", request}") > strings.Index(generated.Content, ".equalsIgnoreCase(request.getMethod())") {
				t.Error("unary method matching precedes staged stream detection")
			}
		})
	}
}

func TestJavaBuiltinProfileGenerationBudget(t *testing.T) {
	for _, profile := range traffic.BuiltinTrafficProfiles() {
		for _, generate := range []func(string, string, string, traffic.TrafficProfile) (*BuildResult, error){
			GenerateJavaJSPWithTrafficProfile,
			GenerateJavaJSPXWithTrafficProfile,
		} {
			generated, err := generate(
				strings.Repeat("01", 32),
				"0123456789ab",
				strings.Repeat("02", 12),
				profile,
			)
			if err != nil {
				t.Fatalf("generate %s: %v", profile.ID, err)
			}
			if len(generated.Content) > 24576 {
				needReqChunk := !traffic.IsBodyCarrier(profile.Request.Carrier.Type)
				needRespPull := profile.Response.Carrier.Type == traffic.CarrierHeader || profile.Response.Carrier.Type == traffic.CarrierCookie
				t.Fatalf("generated %s/%s size = %d, want <= 24576 (bootstrap=%d req=%d resp=%d base=%d helpers=%d)", profile.ID, generated.Filename, len(generated.Content),
					len(compactJavaSource(javaBootstrapFor(needReqChunk, needRespPull))),
					len(compactJavaSource(javaBootstrapFor(true, false))),
					len(compactJavaSource(javaBootstrapFor(false, true))),
					len(compactJavaSource(javaBootstrapFor(false, false))),
					len(compactJavaSource(JavaTrafficHelperMethodsFor(profile))))
			}
		}
	}
}

func TestJavaJSPXWellFormedXMLAndCDATAEscaping(t *testing.T) {
	adversarial := traffic.TrafficProfile{
		ID:   "custom-jspx-cdata",
		Name: "JSPX CDATA Boundary",
		Request: traffic.RequestSpec{
			Method:      "POST",
			ContentType: "application/xml",
			Carrier: traffic.CarrierSpec{
				Type:     traffic.CarrierTemplate,
				Template: "<env><![CDATA[pre]]>]]>{{payload}}]]><![CDATA[post]]></env>",
			},
			Encoding: traffic.EncodingBase64,
			Match: []traffic.MatchRule{
				{Location: "header", Name: "X-Tag", Op: "exact", Value: "a]]>b]]]><%c%>"},
			},
		},
		Response: traffic.ResponseSpec{
			StatusCode:  200,
			ContentType: "application/xml",
			Carrier: traffic.CarrierSpec{
				Type:     traffic.CarrierTemplate,
				Template: "<resp>]]>{{payload}}]]]></resp>",
			},
			Encoding:            traffic.EncodingBase64,
			Headers:             map[string]string{"X-Frame-Meta": "v1]]>v2"},
			FallbackStatus:      404,
			FallbackContentType: "text/xml; charset=utf-8",
			FallbackBody:        "<err><![CDATA[not found]]>]]>]</err>",
		},
	}
	withHash, err := adversarial.WithHash()
	if err != nil {
		t.Fatalf("adversarial.WithHash: %v", err)
	}

	profiles := append(traffic.BuiltinTrafficProfiles(), withHash)
	for _, tp := range profiles {
		t.Run(tp.ID, func(t *testing.T) {
			generated, err := GenerateJavaJSPXWithTrafficProfile(
				strings.Repeat("ab", 32),
				"fedcba987654",
				strings.Repeat("cd", 12),
				tp,
			)
			if err != nil {
				t.Fatalf("GenerateJavaJSPXWithTrafficProfile(%s): %v", tp.ID, err)
			}
			if !strings.HasPrefix(generated.Content, `<jsp:root xmlns:jsp="http://java.sun.com/JSP/Page" version="2.0">`) {
				t.Fatalf("unexpected jspx root prefix: %.80s", generated.Content)
			}
			if !strings.Contains(generated.Content, `<jsp:output omit-xml-declaration="yes"/>`) {
				t.Fatalf("jspx missing omit-xml-declaration directive")
			}
			if !strings.Contains(generated.Content, `import="java.io.*,java.util.*"`) {
				t.Fatalf("jspx missing java.io/java.util imports")
			}
			if count := strings.Count(generated.Content, "]]>"); count != 2 {
				t.Fatalf("expected exactly 2 CDATA closing markers in jspx output, got %d", count)
			}

			dec := xml.NewDecoder(strings.NewReader(generated.Content))
			dec.Strict = true
			var sawRoot, sawPage, sawOutput, sawDecl, sawScriptlet bool
			for {
				tok, decErr := dec.Token()
				if decErr == io.EOF {
					break
				}
				if decErr != nil {
					t.Fatalf("strict XML decode failed for %s: %v", tp.ID, decErr)
				}
				start, ok := tok.(xml.StartElement)
				if !ok {
					continue
				}
				if start.Name.Space != "http://java.sun.com/JSP/Page" {
					t.Fatalf("unexpected XML namespace %q on <%s>", start.Name.Space, start.Name.Local)
				}
				switch start.Name.Local {
				case "root":
					sawRoot = true
				case "directive.page":
					sawPage = true
				case "output":
					sawOutput = true
				case "declaration":
					sawDecl = true
				case "scriptlet":
					sawScriptlet = true
				}
			}
			if !sawRoot || !sawPage || !sawOutput || !sawDecl || !sawScriptlet {
				t.Fatalf("missing JSPX XML elements: root=%v page=%v output=%v decl=%v scriptlet=%v",
					sawRoot, sawPage, sawOutput, sawDecl, sawScriptlet)
			}
		})
	}
}
