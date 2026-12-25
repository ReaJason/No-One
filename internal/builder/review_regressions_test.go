package builder

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildOmitsConnectorCoreAndPreservesJavaArtifact(t *testing.T) {
	for _, runtime := range []string{"php", "asp"} {
		engine := &Engine{connectorArtifact: func(string) ([]byte, error) {
			return []byte("connector-artifact"), nil
		}}
		result, err := engine.Build(BuildRequest{Runtime: runtime, PSKHex: strings.Repeat("01", 32)})
		if err != nil {
			t.Fatalf("Build(%s): %v", runtime, err)
		}
		if result.ConnectorSHA256 == "" {
			t.Fatalf("Build(%s) omitted ConnectorSHA256", runtime)
		}
		if strings.Contains(result.Content, "class NoOneConnector") {
			t.Fatalf("Build(%s) embedded the connector core in the bootstrap stub", runtime)
		}
	}
	for _, runtime := range []string{"dotnet", "nodejs"} {
		engine := &Engine{connectorArtifact: func(string) ([]byte, error) {
			return nil, errors.New("unexpected connector artifact load for " + runtime)
		}}
		result, err := engine.Build(BuildRequest{Runtime: runtime, PSKHex: strings.Repeat("01", 32)})
		if err != nil {
			t.Fatalf("Build(%s): %v", runtime, err)
		}
		if strings.Contains(result.Content, "class NoOneConnector") {
			t.Fatalf("Build(%s) embedded the connector core in the bootstrap stub", runtime)
		}
	}

	artifact, err := os.ReadFile(filepath.Join("..", "assets", "dist", "NoOneConnector.class"))
	if err != nil {
		t.Fatal(err)
	}
	original := append([]byte(nil), artifact...)
	engine := &Engine{connectorArtifact: func(string) ([]byte, error) { return artifact, nil }}
	result, err := engine.Build(BuildRequest{Runtime: "java", PSKHex: strings.Repeat("01", 32)})
	if err != nil {
		t.Fatalf("Build(java): %v", err)
	}
	if result.ConnectorSHA256 == "" {
		t.Fatal("Build(java) omitted ConnectorSHA256")
	}
	if !bytes.Equal(artifact, original) {
		t.Fatalf("Build(java) modified binary artifact: %x", artifact)
	}
}
