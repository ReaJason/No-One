package app

import "testing"

func TestPluginRunTraceAssignsOrderedTimestampsAndData(t *testing.T) {
	trace := newPluginRunTrace()
	if trace.runID == "" || trace.startedAtText() == "" {
		t.Fatalf("trace identity missing: %+v", trace)
	}
	trace.add("prepare", "info", "prepared", map[string]any{"plugin_id": "archive.pack"})
	trace.add("complete", "success", "completed", nil)
	logs := trace.logs()
	if len(logs) != 2 || logs[0].Seq != 1 || logs[1].Seq != 2 {
		t.Fatalf("unexpected log order: %+v", logs)
	}
	if logs[0].Data["plugin_id"] != "archive.pack" || logs[0].At == "" {
		t.Fatalf("missing log detail: %+v", logs[0])
	}
}
