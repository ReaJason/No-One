package app

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"slices"
	"testing"

	appdb "noone/internal/app/db"
	"noone/internal/assets"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/sessiontest"
	"noone/internal/dbmanager"
	"noone/internal/store"
)

func TestBuiltinPluginVersionDBInspector(t *testing.T) {
	ver, err := BuiltinPluginVersion(assets.PluginIDDBInspector)
	if err != nil || ver != dbmanager.InspectorPluginVer {
		t.Fatalf("BuiltinPluginVersion(%q) = %q, %v; want %q", assets.PluginIDDBInspector, ver, err, dbmanager.InspectorPluginVer)
	}
}

func TestFilterSiteInspectionByAllowedRoots(t *testing.T) {
	res := &dbmanager.SiteInspectionResult{
		SiteID: "site-1",
		AvailableDrivers: []dbmanager.DiscoveredDriverInfo{
			{DriverClass: "org.postgresql.Driver", JarPath: "/sandbox/app/WEB-INF/lib/pg.jar", EngineHint: "postgresql"},
			{DriverClass: "org.h2.Driver", JarPath: "/etc/secret/h2.jar", EngineHint: "generic"},
		},
		Candidates: []dbmanager.DiscoveredDatabaseCandidate{
			{
				ID:           "cand_allowed_pg",
				SourceType:   "memory_pool",
				SourceDetail: "HikariDataSource",
				Engine:       dbmanager.EnginePostgreSQL,
				Host:         "10.0.0.5",
				Port:         5432,
				Database:     "prod",
				Username:     "admin",
				Password:     "plain-pg-secret",
				DriverLibs:   []string{"/sandbox/app/WEB-INF/lib/pg.jar", "/opt/outside/extra.jar"},
				SuggestedConfig: dbmanager.ConnectionConfig{
					Name:     "prod-pg",
					Engine:   dbmanager.EnginePostgreSQL,
					Host:     "10.0.0.5",
					Port:     5432,
					Database: "prod",
					Username: "admin",
					Password: "plain-pg-secret",
					Java: &dbmanager.JavaConnectionOptions{
						DriverClass: "org.postgresql.Driver",
						DriverLibs:  []string{"/sandbox/app/WEB-INF/lib/pg.jar", "/opt/outside/extra.jar"},
					},
				},
			},
			{
				ID:           "cand_allowed_sqlite",
				SourceType:   "local_db_file",
				SourceDetail: "/sandbox/data/app.sqlite",
				Engine:       dbmanager.EngineSQLite,
				Path:         "/sandbox/data/app.sqlite",
				Database:     "/sandbox/data/app.sqlite",
				SuggestedConfig: dbmanager.ConnectionConfig{
					Name:     "app-sqlite",
					Engine:   dbmanager.EngineSQLite,
					Path:     "/sandbox/data/app.sqlite",
					Database: "/sandbox/data/app.sqlite",
				},
			},
			{
				ID:           "cand_outside_sqlite",
				SourceType:   "local_db_file",
				SourceDetail: "/etc/private.sqlite",
				Engine:       dbmanager.EngineSQLite,
				Path:         "/etc/private.sqlite",
				Database:     "/etc/private.sqlite",
				SuggestedConfig: dbmanager.ConnectionConfig{
					Name:     "outside-sqlite",
					Engine:   dbmanager.EngineSQLite,
					Path:     "/etc/private.sqlite",
					Database: "/etc/private.sqlite",
				},
			},
			{
				ID:           "cand_outside_h2_url",
				SourceType:   "config_file",
				SourceDetail: "/sandbox/application.properties",
				Engine:       dbmanager.EngineGeneric,
				URL:          "jdbc:h2:file:/var/other/secret",
				SuggestedConfig: dbmanager.ConnectionConfig{
					Name:        "outside-h2",
					Engine:      dbmanager.EngineGeneric,
					URLOverride: "jdbc:h2:file:/var/other/secret",
					Path:        "/var/other/secret",
				},
			},
		},
	}

	appdb.FilterSiteInspectionByAllowedRoots("java", res, []string{"/sandbox"})

	if len(res.AvailableDrivers) != 2 {
		t.Fatalf("AvailableDrivers len = %d, want 2", len(res.AvailableDrivers))
	}
	if res.AvailableDrivers[0].JarPath != "/sandbox/app/WEB-INF/lib/pg.jar" {
		t.Fatalf("allowed jar path modified: %q", res.AvailableDrivers[0].JarPath)
	}
	if res.AvailableDrivers[1].JarPath != "" {
		t.Fatalf("outside jar path was not cleared: %q", res.AvailableDrivers[1].JarPath)
	}

	if len(res.Candidates) != 2 {
		t.Fatalf("filtered Candidates len = %d, want 2 (%+v)", len(res.Candidates), res.Candidates)
	}
	pg := res.Candidates[0]
	if pg.ID != "cand_allowed_pg" || pg.Password != "plain-pg-secret" {
		t.Fatalf("unexpected first candidate: %+v", pg)
	}
	if !slices.Equal(pg.DriverLibs, []string{"/sandbox/app/WEB-INF/lib/pg.jar"}) {
		t.Fatalf("candidate DriverLibs = %v, want only /sandbox jar", pg.DriverLibs)
	}
	if pg.SuggestedConfig.Java == nil || !slices.Equal(pg.SuggestedConfig.Java.DriverLibs, []string{"/sandbox/app/WEB-INF/lib/pg.jar"}) {
		t.Fatalf("SuggestedConfig DriverLibs = %+v, want only /sandbox jar", pg.SuggestedConfig.Java)
	}
	if res.Candidates[1].ID != "cand_allowed_sqlite" {
		t.Fatalf("unexpected second candidate: %+v", res.Candidates[1])
	}
}

func TestInspectSiteDatabasesRoundTripAndAudit(t *testing.T) {
	if _, err := assets.ResolveBaselinePluginArtifact(assets.PluginIDDBInspector, "nodejs"); errors.Is(err, fs.ErrNotExist) {
		t.Skip("db.inspector dist payload not yet built on this branch")
	}
	ctx := context.Background()
	svc, err := Open(Options{WorkspaceDir: t.TempDir()})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = svc.Close() }()

	site, err := svc.CreateSite(ctx, CreateSiteInput{Name: "Insp-Node", Runtime: "nodejs"})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	psk, err := hex.DecodeString(site.PSKHex)
	if err != nil {
		t.Fatalf("DecodeString PSK: %v", err)
	}
	var gotRoots any
	srv, _ := sessiontest.NewServer(t, psk, func(_ context.Context, req map[string]any) map[string]any {
		if ntlv.ScalarString(req["plugin_id"]) == dbmanager.InspectorPluginID {
			if args, ok := req["args"].(map[string]any); ok {
				gotRoots = args["roots"]
			}
			raw, _ := json.Marshal(map[string]any{
				"kind":    "site_db_inspection",
				"runtime": map[string]any{"language": "nodejs", "version": "v22.0.0", "os": "linux"},
				"candidates": []map[string]any{
					{
						"source_type":   "env_var",
						"source_detail": "DATABASE_URL",
						"confidence":    "medium",
						"url":           "postgres://appuser:plainPW123@pg.internal:5432/appdb",
					},
					{
						"source_type":   "local_db_file",
						"source_detail": "/etc/outside.sqlite",
						"confidence":    "low",
						"path":          "/etc/outside.sqlite",
					},
				},
			})
			return map[string]any{
				"status":      "ok",
				"runtime":     "nodejs",
				"cache_mode":  "vm_context",
				"duration_ms": int64(5),
				"data":        map[string]any{"ok": "1", "rj": string(raw)},
			}
		}
		return map[string]any{"status": "error", "error_code": "unexpected_plugin"}
	})
	if _, err := svc.UpdateSite(ctx, site.ID, UpdateSiteInput{Endpoint: &srv.URL}); err != nil {
		t.Fatalf("UpdateSite: %v", err)
	}

	res, err := svc.MCPInspectSiteDatabases(ctx, Actor{Type: "mcp", ClientID: "test-client"}, site.ID, []string{"/sandbox"})
	if err != nil {
		t.Fatalf("MCPInspectSiteDatabases: %v", err)
	}
	if gotRoots == nil {
		t.Fatalf("expected roots arg forwarded to db.inspector plugin")
	}
	if len(res.Candidates) != 1 || res.Candidates[0].Password != "plainPW123" {
		t.Fatalf("unexpected filtered candidates: %+v", res.Candidates)
	}

	count, err := svc.CountActivityFiltered(ctx, store.ActivityFilter{Action: "database.site_inspect", Decision: "allow"})
	if err != nil || count < 1 {
		t.Fatalf("database.site_inspect audit count = %d err=%v, want >= 1", count, err)
	}
}
