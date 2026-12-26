package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func TestJavaScriptedPluginsCRUDAndIdempotentImport(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "scripted.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	ver, err := st.UserVersion()
	if err != nil || ver != SchemaVersion {
		t.Fatalf("UserVersion = %d (err=%v), want %d", ver, err, SchemaVersion)
	}

	rec1 := JavaScriptedPluginRecord{
		ID:             "sp_alpha",
		Name:           "Alpha Check",
		Description:    "Checks runtime state",
		Source:         `return "alpha";`,
		Method:         "execute",
		ParentSpecJSON: `{"kind":"loader","loader_id":"app@1:0"}`,
		TargetRelease:  17,
		ArgsSchemaJSON: `[{"name":"env","label":"Env","type":"string","default":"prod"}]`,
		CreatedAt:      "2026-12-26T00:00:01Z",
		UpdatedAt:      "2026-12-26T00:00:01Z",
	}
	if err := st.CreateJavaScriptedPlugin(ctx, rec1); err != nil {
		t.Fatalf("CreateJavaScriptedPlugin: %v", err)
	}
	if err := st.CreateJavaScriptedPlugin(ctx, rec1); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate create err = %v, want ErrConflict", err)
	}

	got, err := st.GetJavaScriptedPlugin(ctx, rec1.ID)
	if err != nil {
		t.Fatalf("GetJavaScriptedPlugin: %v", err)
	}
	if got.Name != rec1.Name || got.TargetRelease != 17 || got.ParentSpecJSON != rec1.ParentSpecJSON {
		t.Fatalf("unexpected record: %+v", got)
	}

	imported, existing, err := st.ImportJavaScriptedPlugins(ctx, []JavaScriptedPluginRecord{
		rec1,
		{
			ID:        "sp_beta",
			Name:      "Beta Check",
			Source:    `return "beta";`,
			CreatedAt: "2026-12-26T00:00:02Z",
			UpdatedAt: "2026-12-26T00:00:02Z",
		},
	})
	if err != nil {
		t.Fatalf("ImportJavaScriptedPlugins: %v", err)
	}
	if imported != 1 || existing != 1 {
		t.Fatalf("ImportJavaScriptedPlugins = (%d, %d), want (1, 1)", imported, existing)
	}

	rec1.Name = "Alpha Updated"
	rec1.UpdatedAt = "2026-12-26T00:00:05Z"
	if err := st.UpdateJavaScriptedPlugin(ctx, rec1); err != nil {
		t.Fatalf("UpdateJavaScriptedPlugin: %v", err)
	}

	list, err := st.ListJavaScriptedPlugins(ctx)
	if err != nil {
		t.Fatalf("ListJavaScriptedPlugins: %v", err)
	}
	if len(list) != 2 || list[0].ID != "sp_alpha" || list[0].Name != "Alpha Updated" {
		t.Fatalf("ListJavaScriptedPlugins unexpected order/content: %+v", list)
	}

	if err := st.DeleteJavaScriptedPlugin(ctx, "sp_beta"); err != nil {
		t.Fatalf("DeleteJavaScriptedPlugin: %v", err)
	}
	if err := st.DeleteJavaScriptedPlugin(ctx, "sp_missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete missing err = %v, want ErrNotFound", err)
	}
}
