package assets_test

import (
	"encoding/binary"
	"strings"
	"testing"

	"noone/internal/assets"
	"noone/internal/javaclass"
)

func TestStreamExtensionForTrackUsesRealEmbeddedArtifacts(t *testing.T) {
	tests := []struct {
		track       string
		bridge      bool
		javaMajor   uint16
		dotnet      bool
		bridgeClass string
	}{
		{track: "java_servlet", bridge: true, javaMajor: 50},
		{track: "java_jsp", bridge: true, javaMajor: 50},
		{track: "java_jakarta_servlet", bridge: true, javaMajor: 50},
		{track: "java_jakarta_jsp", bridge: true, javaMajor: 50},
		{track: "java_webflux", bridge: true, javaMajor: 52},
		{track: "java_netty", bridge: true, javaMajor: 52},
		{track: "java_raw_ws", javaMajor: 0},
		{track: "dotnet_aspnetcore", bridge: true, dotnet: true, bridgeClass: "NoOneDotNetCoreStreamBridge"},
		{track: "dotnet_ashx", dotnet: true},
		{track: "nodejs_http"},
	}
	for _, tc := range tests {
		t.Run(tc.track, func(t *testing.T) {
			bundle, err := assets.StreamExtensionForTrack(tc.track)
			if err != nil {
				t.Fatal(err)
			}
			if len(bundle.MuxPayload) == 0 {
				t.Fatal("empty mux payload")
			}
			if (len(bundle.BridgePayload) > 0) != tc.bridge {
				t.Fatalf("bridge payload length = %d, want presence %v", len(bundle.BridgePayload), tc.bridge)
			}
			if strings.HasPrefix(tc.track, "java_") {
				assertJavaClass(t, bundle.MuxPayload, bundle.MuxClass, "Engine", 49)
				if tc.bridge {
					assertJavaClass(t, bundle.BridgePayload, bundle.BridgeClass, "Bridge", tc.javaMajor)
				}
				return
			}
			if tc.dotnet {
				if bundle.MuxClass != "NoOneMuxEngine" || bundle.BridgeClass != tc.bridgeClass {
					t.Fatalf("unexpected .NET entry classes: mux=%q bridge=%q", bundle.MuxClass, bundle.BridgeClass)
				}
				if len(bundle.MuxPayload) < 2 || string(bundle.MuxPayload[:2]) != "MZ" {
					t.Fatal("mux payload is not a PE assembly")
				}
			}
		})
	}
}

func assertJavaClass(t *testing.T, payload []byte, name, suffix string, major uint16) {
	t.Helper()
	if !strings.HasSuffix(name, suffix) || strings.Contains(name, "NoOne") {
		t.Fatalf("class name %q does not use randomized %s naming", name, suffix)
	}
	actualName, err := javaclass.ReadClassName(payload)
	if err != nil {
		t.Fatal(err)
	}
	if actualName != name {
		t.Fatalf("class name = %q, bundle name = %q", actualName, name)
	}
	if len(payload) < 8 || binary.BigEndian.Uint16(payload[6:8]) != major {
		t.Fatalf("class %q has incorrect bytecode version", name)
	}
}

func TestStreamExtensionRejectsStatelessTracks(t *testing.T) {
	for _, track := range []string{"", "php", "asp", "dotnet_webforms", "dotnet_asmx", "unknown"} {
		if _, err := assets.StreamExtensionForTrack(track); err == nil {
			t.Fatalf("track %q unexpectedly resolved a stream extension", track)
		}
	}
}
