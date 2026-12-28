package hooks

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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
	generated := GenerateASPWithConnTag(vectors.Keys.PSKHex, vectors.Keys.SiteBaseIDHex, "default", traffic.DefaultTrafficProfile())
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

func TestASPGeneratedSingleIIFEAndNoGlobalLeak(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	vectors, _, err := ntlv.BuildGoldenVectors()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	jsPath := filepath.Join(dir, "check_asp_scope.js")
	js := `const fs = require('fs');
const vm = require('vm');
const raw = fs.readFileSync(process.argv[2], 'utf8');
const match = raw.match(/^<%@\s*Language="JScript"\s*%><%([\s\S]*)%>\s*$/);
if (!match) throw new Error('invalid Classic ASP wrapper');
const response = { Status: '', ContentType: '', Clear() {}, Write() {}, AddHeader() {}, BinaryWrite() {} };
const sandbox = {
  Request: { TotalBytes: 0, BinaryRead: () => [], ServerVariables: key => key === 'REQUEST_METHOD' ? process.argv[3] : '' },
  Response: response
};
vm.createContext(sandbox);
vm.runInContext(match[1], sandbox, { filename: 'generated.asp' });
const leaked = Object.getOwnPropertyNames(sandbox).filter(key => /^(NN_|nn)/.test(key));
if (leaked.length) throw new Error('Classic ASP globals leaked: ' + leaked.join(','));
`
	if err := os.WriteFile(jsPath, []byte(js), 0o600); err != nil {
		t.Fatal(err)
	}
	for index, profile := range traffic.BuiltinTrafficProfiles() {
		generated := GenerateASPWithConnTag(vectors.Keys.PSKHex, vectors.Keys.SiteBaseIDHex, "default", profile)
		if len(generated.Content) > 24576 {
			t.Fatalf("%s generated size %d exceeds 24576", profile.ID, len(generated.Content))
		}
		if !strings.HasPrefix(generated.Content, `<%@ Language="JScript" %><%`) {
			t.Fatalf("%s Classic ASP directive is not on line 1", profile.ID)
		}
		if strings.Count(generated.Content, "(function () {") != 1 || strings.Count(generated.Content, "})();") != 1 {
			t.Fatalf("%s Classic ASP runtime does not use a single IIFE", profile.ID)
		}
		scriptPath := filepath.Join(dir, fmt.Sprintf("profile_%d.asp", index))
		if err := os.WriteFile(scriptPath, []byte(generated.Content), 0o600); err != nil {
			t.Fatal(err)
		}
		unmatchedMethod := "OPTIONS"
		if strings.EqualFold(profile.Request.Method, unmatchedMethod) {
			unmatchedMethod = "TRACE"
		}
		command := exec.Command(node, jsPath, scriptPath, unmatchedMethod)
		if output, commandErr := command.CombinedOutput(); commandErr != nil {
			t.Fatalf("%s global scope verification failed: %v\n%s", profile.ID, commandErr, output)
		}
	}
}
