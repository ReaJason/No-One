package hooks

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"noone/internal/comm/ntlv"
	"noone/internal/comm/traffic"
)

func TestASPGeneratedStagelessAndInstalledPluginAdapter(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	vectors, _, err := ntlv.BuildGoldenVectors()
	if err != nil {
		t.Fatal(err)
	}
	generated := GenerateASPWithTrafficProfile(vectors.Keys.PSKHex, vectors.Keys.SiteBaseIDHex, traffic.DefaultTrafficProfile())
	dir := t.TempDir()
	generatedPath := filepath.Join(dir, generated.Filename)
	if err := os.WriteFile(generatedPath, []byte(generated.Content), 0o600); err != nil {
		t.Fatal(err)
	}
	vectorBytes, err := json.Marshal(vectors)
	if err != nil {
		t.Fatal(err)
	}
	vectorPath := filepath.Join(dir, "vectors.json")
	if err := os.WriteFile(vectorPath, vectorBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join("..", "..", "..", "tests", "interop", "asp", "verify_review_regressions.js")
	command := exec.Command(node, script, vectorPath)
	command.Env = append(os.Environ(), "NOONE_ASP_GENERATED_SOURCE="+generatedPath)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("ASP static/generated adapter verification: %v\n%s", err, output)
	}
}
