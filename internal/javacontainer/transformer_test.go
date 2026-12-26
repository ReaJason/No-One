package javacontainer

import (
	"context"
	"testing"

	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
)

type stubTransformerSession struct {
	session.EndpointSession
	lastReq session.PluginExecRequest
	resp    *session.PluginExecResponse
}

func (s *stubTransformerSession) InvokePlugin(_ context.Context, req session.PluginExecRequest) (*session.PluginExecResponse, error) {
	s.lastReq = req
	return s.resp, nil
}

func TestValidateRemoveRequestTransformerAndRetransform(t *testing.T) {
	norm, err := ValidateRemoveRequest(RemoveRequest{
		Type:               "TRANSFORMER",
		ContextPath:        "/",
		Scope:              "jvm",
		ClassName:          "com.rasp.HookTransformer",
		RetransformClasses: []string{" javax.servlet.http.HttpServlet ", "", "org.apache.catalina.core.ApplicationFilterChain"},
	})
	if err != nil {
		t.Fatalf("ValidateRemoveRequest(transformer): %v", err)
	}
	if norm.Type != "transformer" || len(norm.RetransformClasses) != 2 {
		t.Fatalf("unexpected normalized transformer remove request: %+v", norm)
	}
	if variant, slot := OwningVariantForComponentType("transformer"); variant != "java5-agent" || slot != InternalAgentID {
		t.Fatalf("OwningVariantForComponentType(transformer) = (%q, %q), want (java5-agent, %q)", variant, slot, InternalAgentID)
	}
}

func TestAnalyzeAndSummarizeTransformerAnomalies(t *testing.T) {
	snap := AnalyzeAndSummarize(&SnapshotResponse{
		ContainerType: "agent",
		ServerInfo:    "JVM 17",
		Contexts:      []ContextInfo{{Path: "/", State: "ACTIVE"}},
		Components: []ComponentEntry{
			{
				Type:        "transformer",
				ContextPath: "/",
				Scope:       "jvm",
				Name:        "RaspHookTransformer",
				ClassName:   "com.rasp.RaspHookTransformer",
				ClassLoader: "java.net.URLClassLoader",
				CodeSource:  "",
				ClassOnDisk: false,
				InitParams: map[string]string{
					"retransformable":  "true",
					"transformer_hash": "deadbeef",
					"hook_target":      "javax.servlet.http.HttpServlet#service",
				},
			},
			{
				Type:        "agent",
				ContextPath: "/",
				Scope:       "jvm",
				Name:        "DiskAgent",
				ClassName:   "org.springframework.boot.loader.JarLauncher",
				ClassLoader: "jdk.internal.loader.ClassLoaders$AppClassLoader",
				CodeSource:  "file:/app/spring.jar",
				ClassOnDisk: true,
			},
		},
	})
	if snap.Summary.TransformerCount != 1 || snap.Summary.AgentCount != 1 || snap.Summary.TotalCount != 2 {
		t.Fatalf("unexpected summary: %+v", snap.Summary)
	}
	var tr ComponentEntry
	for _, c := range snap.Components {
		if c.Type == "transformer" {
			tr = c
		}
	}
	if !tr.Suspicious {
		t.Fatalf("expected memory transformer to be flagged suspicious: %+v", tr)
	}
	wantReasons := map[string]bool{
		"no_class_on_disk":          false,
		"missing_code_source":       false,
		"bytecode_hook_transformer": false,
	}
	for _, r := range tr.AnomalyReasons {
		if _, ok := wantReasons[r]; ok {
			wantReasons[r] = true
		}
	}
	for r, seen := range wantReasons {
		if !seen {
			t.Errorf("missing expected anomaly reason %q in %v", r, tr.AnomalyReasons)
		}
	}
}

func TestMergeSnapshotsDeduplicatesTransformersAcrossLayers(t *testing.T) {
	agentLayer := &SnapshotResponse{
		ContainerType: "agent",
		ServerInfo:    "OpenJDK 17",
		DurationMS:    4,
		Contexts:      []ContextInfo{{Path: "/", State: "ACTIVE"}},
		Components: []ComponentEntry{
			{
				Type:        "agent",
				ContextPath: "/",
				Scope:       "jvm",
				Name:        "DemoAgent",
				ClassName:   "com.example.DemoAgent",
				Order:       0,
				ClassOnDisk: true,
				CodeSource:  "file:/agent.jar",
			},
			{
				Type:        "transformer",
				ContextPath: "/",
				Scope:       "jvm",
				Name:        "RaspTransformer",
				ClassName:   "com.rasp.RaspTransformer",
				Order:       1,
				InitParams: map[string]string{
					"retransformable":  "true",
					"transformer_hash": "cafe1234",
				},
			},
		},
	}
	instrumentLayer := &SnapshotResponse{
		ContainerType: "agent",
		ServerInfo:    "OpenJDK 17",
		DurationMS:    6,
		Contexts:      []ContextInfo{{Path: "/", State: "ACTIVE"}},
		Components: []ComponentEntry{
			{
				Type:              "transformer",
				ContextPath:       "/",
				Scope:             "jvm",
				Name:              "RaspTransformer",
				ClassName:         "com.rasp.RaspTransformer",
				Order:             0,
				ClassSHA256:       "abcd",
				ClassSize:         512,
				ClassMajorVersion: 52,
				InitParams: map[string]string{
					"retransformable":  "true",
					"transformer_hash": "cafe1234",
					"can_remove":       "true",
				},
			},
		},
	}

	merged := MergeSnapshots(agentLayer, instrumentLayer)
	if merged.Summary.AgentCount != 1 || merged.Summary.TransformerCount != 1 || merged.Summary.TotalCount != 2 {
		t.Fatalf("expected deduplicated transformer merge (1 agent + 1 transformer), got %+v", merged.Summary)
	}
	var tr ComponentEntry
	for _, c := range merged.Components {
		if c.Type == "transformer" {
			tr = c
		}
	}
	if tr.ClassSHA256 != "abcd" || tr.ClassSize != 512 || tr.InitParams["can_remove"] != "true" {
		t.Fatalf("expected merged metadata on deduplicated transformer, got %+v", tr)
	}
}

func TestClientRemoveTransformerEncodesRetransformClasses(t *testing.T) {
	stub := &stubTransformerSession{
		resp: &session.PluginExecResponse{
			OK:         true,
			DurationMS: 5,
			Data: map[string]any{
				"ok":      "1",
				"z":       "0",
				"removed": "1",
				"d":       []byte(`{"container_type":"agent","server_info":"JVM 17","removed":true,"contexts":[],"components":[]}`),
			},
		},
	}
	cli := NewLayerClient(stub, InternalAgentID, []byte{0xca, 0xfe, 0xba, 0xbe}, "Demo", true)
	resp, err := cli.Remove(context.Background(), RemoveRequest{
		Type:               "transformer",
		ContextPath:        "/",
		Scope:              "jvm",
		ClassName:          "com.rasp.HookTransformer",
		RetransformClasses: []string{"com.example.TargetA", "com.example.TargetB"},
		Force:              true,
	})
	if err != nil {
		t.Fatalf("Client.Remove(transformer): %v", err)
	}
	if !resp.Removed {
		t.Fatal("expected Removed=true")
	}
	if got := ntlv.ScalarString(stub.lastReq.Args["t"]); got != "transformer" {
		t.Fatalf("args[t] = %q, want transformer", got)
	}
	if got := ntlv.ScalarString(stub.lastReq.Args["rc"]); got != "com.example.TargetA,com.example.TargetB" {
		t.Fatalf("args[rc] = %q, want comma-separated retransform classes", got)
	}
}
