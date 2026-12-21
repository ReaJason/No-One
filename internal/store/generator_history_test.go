package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestGeneratorHistoryAppendDeduplicatePruneAndDelete(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "noone.db")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	inlinePSK := strings.Repeat("a1", 32)
	firstScriptBytes, _ := json.Marshal(map[string]string{
		"runtime":  "nodejs",
		"profile":  "esm",
		"filename": "noone-middleware.mjs",
		"content":  "const PSK='" + inlinePSK + "';",
		"sha256":   "1111",
	})
	firstScript := string(firstScriptBytes)

	saved1, err := s.AppendGeneratorHistory(ctx, GeneratorHistoryEntry{
		ID:                 "gen-1",
		CreatedAt:          "2026-12-20T08:00:00Z",
		Runtime:            "nodejs",
		Mode:               "builtin",
		ProfileID:          "esm",
		TrafficProfileID:   "nnep-http-raw-v1",
		TrafficProfileName: "NNEP HTTP raw body",
		TrafficProfileHash: "73ebfda97532",
		Filename:           "noone-middleware.mjs",
		SHA256:             "1111",
		ByteSize:           512,
		Script:             json.RawMessage(firstScript),
	}, 3)
	if err != nil {
		t.Fatalf("AppendGeneratorHistory(gen-1): %v", err)
	}
	if !strings.Contains(string(saved1.Script), inlinePSK) {
		t.Fatalf("expected plaintext inline PSK preserved in script JSON: %s", string(saved1.Script))
	}

	_, err = s.AppendGeneratorHistory(ctx, GeneratorHistoryEntry{
		ID:                 "gen-2",
		CreatedAt:          "2026-12-20T08:01:00Z",
		Runtime:            "java",
		Mode:               "javagen",
		ProfileID:          "tomcat/filter/DefaultBase64",
		TrafficProfileID:   "nnep-json-api-v1",
		TrafficProfileName: "JSON REST API Envelope",
		TrafficProfileHash: "deadbeef1234",
		Filename:           "FilterPayload.b64.txt",
		SHA256:             "2222",
		ByteSize:           4096,
		JavaOptions:        json.RawMessage(`{"container":"tomcat","component":"filter","target_jdk":8,"packer":"DefaultBase64","traffic_match":{"mode":"header","name":"User-Agent","value":"lLAqLK"}}`),
		Script:             json.RawMessage(`{"runtime":"java","filename":"FilterPayload.b64.txt","content":"CAFEBABE","sha256":"2222"}`),
	}, 3)
	if err != nil {
		t.Fatalf("AppendGeneratorHistory(gen-2): %v", err)
	}

	// Re-generating the exact same artifact deduplicates and refreshes it to the top.
	_, err = s.AppendGeneratorHistory(ctx, GeneratorHistoryEntry{
		ID:                 "gen-1b",
		CreatedAt:          "2026-12-20T08:02:00Z",
		Runtime:            "nodejs",
		Mode:               "builtin",
		ProfileID:          "esm",
		TrafficProfileID:   "nnep-http-raw-v1",
		TrafficProfileName: "NNEP HTTP raw body",
		TrafficProfileHash: "73ebfda97532",
		Filename:           "noone-middleware.mjs",
		SHA256:             "1111",
		ByteSize:           512,
		Script:             json.RawMessage(firstScript),
	}, 3)
	if err != nil {
		t.Fatalf("AppendGeneratorHistory(gen-1b): %v", err)
	}

	list, err := s.ListGeneratorHistory(ctx, 10)
	if err != nil {
		t.Fatalf("ListGeneratorHistory: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("len(list) = %d, want 2 after deduplication", len(list))
	}
	if list[0].ID != "gen-1b" || list[1].ID != "gen-2" {
		t.Fatalf("order = [%s, %s], want [gen-1b, gen-2]", list[0].ID, list[1].ID)
	}
	if !strings.Contains(string(list[1].JavaOptions), `"lLAqLK"`) {
		t.Fatalf("expected java_options gate token preserved: %s", string(list[1].JavaOptions))
	}

	// Appending 2 more distinct entries prunes oldest beyond maxEntries=3.
	for idx, sha := range []string{"3333", "4444"} {
		_, err = s.AppendGeneratorHistory(ctx, GeneratorHistoryEntry{
			ID:        fmt.Sprintf("gen-extra-%d", idx),
			CreatedAt: fmt.Sprintf("2026-12-20T08:0%d:00Z", 3+idx),
			Runtime:   "php",
			Mode:      "builtin",
			ProfileID: "standalone",
			Filename:  "noone.php",
			SHA256:    sha,
			ByteSize:  256,
			Script:    json.RawMessage(fmt.Sprintf(`{"runtime":"php","filename":"noone.php","content":"<?php","sha256":%q}`, sha)),
		}, 3)
		if err != nil {
			t.Fatalf("AppendGeneratorHistory(extra-%d): %v", idx, err)
		}
	}

	pruned, err := s.ListGeneratorHistory(ctx, 10)
	if err != nil {
		t.Fatalf("ListGeneratorHistory after prune: %v", err)
	}
	if len(pruned) != 3 {
		t.Fatalf("len(pruned) = %d, want 3", len(pruned))
	}
	if pruned[0].ID != "gen-extra-1" || pruned[1].ID != "gen-extra-0" || pruned[2].ID != "gen-1b" {
		t.Fatalf("pruned IDs = [%s, %s, %s]", pruned[0].ID, pruned[1].ID, pruned[2].ID)
	}

	if err := s.DeleteGeneratorHistory(ctx, "gen-extra-0"); err != nil {
		t.Fatalf("DeleteGeneratorHistory(gen-extra-0): %v", err)
	}
	if err := s.DeleteGeneratorHistory(ctx, "gen-extra-0"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("DeleteGeneratorHistory(missing) = %v, want ErrNotFound", err)
	}

	// DotNetOptions round-trip persistence and invalid JSON validation.
	savedDotNet, err := s.AppendGeneratorHistory(ctx, GeneratorHistoryEntry{
		ID:            "gen-dotnet-1",
		CreatedAt:     "2026-12-20T09:00:00Z",
		Runtime:       "dotnet",
		Mode:          "builtin",
		ProfileID:     "aspnet-core",
		Filename:      "NoOneMiddleware.cs",
		SHA256:        "5555",
		ByteSize:      1024,
		DotNetOptions: json.RawMessage(`{"target_version":"net8"}`),
		Script:        json.RawMessage(`{"runtime":"dotnet","filename":"NoOneMiddleware.cs","sha256":"5555"}`),
	}, 10)
	if err != nil {
		t.Fatalf("AppendGeneratorHistory(dotnet): %v", err)
	}
	if string(savedDotNet.DotNetOptions) != `{"target_version":"net8"}` {
		t.Fatalf("saved DotNetOptions = %s, want net8", string(savedDotNet.DotNetOptions))
	}
	listedDotNet, err := s.ListGeneratorHistory(ctx, 10)
	if err != nil || len(listedDotNet) == 0 || listedDotNet[0].ID != "gen-dotnet-1" || string(listedDotNet[0].DotNetOptions) != `{"target_version":"net8"}` {
		t.Fatalf("listed dotnet history = %+v err=%v", listedDotNet, err)
	}
	if _, err := s.AppendGeneratorHistory(ctx, GeneratorHistoryEntry{
		ID:            "gen-dotnet-bad",
		Runtime:       "dotnet",
		Mode:          "builtin",
		Filename:      "bad.cs",
		SHA256:        "6666",
		DotNetOptions: json.RawMessage(`{invalid`),
		Script:        json.RawMessage(`{"runtime":"dotnet"}`),
	}, 10); err == nil {
		t.Fatal("expected invalid dotnet_options JSON to be rejected")
	}
}
