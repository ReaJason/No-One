package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"noone/internal/dbmanager"
	"noone/internal/store"
)

func TestCheckDBConnectionAllowedRootsOverrides(t *testing.T) {
	allowed := []string{"/var/data"}

	deniedCases := []struct {
		name    string
		runtime string
		conn    dbmanager.Connection
	}{
		{
			name:    "java_url_override_outside_root",
			runtime: "java",
			conn: dbmanager.Connection{
				ConnectionConfig: dbmanager.ConnectionConfig{
					Name:        "sq-url",
					Engine:      dbmanager.EngineSQLite,
					URLOverride: "jdbc:sqlite:/etc/secret.sqlite",
				},
			},
		},
		{
			name:    "java_url_override_file_uri_outside_root",
			runtime: "java",
			conn: dbmanager.Connection{
				ConnectionConfig: dbmanager.ConnectionConfig{
					Name:        "sq-file-uri",
					Engine:      dbmanager.EngineSQLite,
					URLOverride: "jdbc:sqlite:file:/etc/secret.sqlite?mode=ro",
				},
			},
		},
		{
			name:    "java_url_override_resource_unparseable",
			runtime: "java",
			conn: dbmanager.Connection{
				ConnectionConfig: dbmanager.ConnectionConfig{
					Name:        "sq-resource",
					Engine:      dbmanager.EngineSQLite,
					URLOverride: "jdbc:sqlite::resource:embedded.db",
				},
			},
		},
		{
			name:    "dotnet_connstr_override_outside_root",
			runtime: "dotnet",
			conn: dbmanager.Connection{
				ConnectionConfig: dbmanager.ConnectionConfig{
					Name:                     "sq-dotnet",
					Engine:                   dbmanager.EngineSQLite,
					ConnectionStringOverride: "Data Source=/etc/secret.sqlite;Mode=ReadOnly",
				},
			},
		},
		{
			name:    "dotnet_connstr_override_unparseable",
			runtime: "dotnet",
			conn: dbmanager.Connection{
				ConnectionConfig: dbmanager.ConnectionConfig{
					Name:                     "sq-dotnet-unparseable",
					Engine:                   dbmanager.EngineSQLite,
					ConnectionStringOverride: "Mode=ReadOnly;Cache=Shared",
				},
			},
		},
		{
			name:    "asp_connstr_override_outside_root",
			runtime: "asp",
			conn: dbmanager.Connection{
				ConnectionConfig: dbmanager.ConnectionConfig{
					Name:   "sq-asp",
					Engine: dbmanager.EngineSQLite,
					ASP: &dbmanager.ASPConnectionOptions{
						ConnectionStringOverride: "Driver={SQLite3 ODBC Driver};Database=/etc/secret.sqlite;",
					},
				},
			},
		},
		{
			name:    "php_named_odbc_dsn_unresolvable",
			runtime: "php",
			conn: dbmanager.Connection{
				ConnectionConfig: dbmanager.ConnectionConfig{
					Name:   "sq-php-odbc",
					Engine: dbmanager.EngineSQLite,
					PHP: &dbmanager.PHPConnectionOptions{
						ODBCDSN: "MyNamedSQLiteDSN",
					},
				},
			},
		},
		{
			name:    "php_odbc_dsn_outside_root",
			runtime: "php",
			conn: dbmanager.Connection{
				ConnectionConfig: dbmanager.ConnectionConfig{
					Name:   "sq-php-odbc-path",
					Engine: dbmanager.EngineSQLite,
					PHP: &dbmanager.PHPConnectionOptions{
						ODBCDSN: "Driver={SQLite3};Database=/etc/secret.sqlite;",
					},
				},
			},
		},
		{
			name:    "generic_engine_sqlite_url_outside_root",
			runtime: "java",
			conn: dbmanager.Connection{
				ConnectionConfig: dbmanager.ConnectionConfig{
					Name:        "gen-sq",
					Engine:      dbmanager.EngineGeneric,
					URLOverride: "jdbc:sqlite:/etc/secret.sqlite",
				},
			},
		},
	}

	for _, tc := range deniedCases {
		t.Run(tc.name, func(t *testing.T) {
			err := checkDBConnectionAllowedRoots(tc.runtime, &tc.conn, allowed)
			if dbErr, ok := errors.AsType[*dbmanager.Error](err); !ok || dbErr.Code != dbmanager.CodePathOutsideAllowedRoots {
				t.Fatalf("checkDBConnectionAllowedRoots = %v, want path_outside_allowed_roots", err)
			}
		})
	}

	allowedCases := []struct {
		name    string
		runtime string
		conn    dbmanager.Connection
	}{
		{
			name:    "java_url_override_inside_root",
			runtime: "java",
			conn: dbmanager.Connection{
				ConnectionConfig: dbmanager.ConnectionConfig{
					Name:        "sq-url-ok",
					Engine:      dbmanager.EngineSQLite,
					URLOverride: "jdbc:sqlite:/var/data/app.sqlite",
				},
			},
		},
		{
			name:    "java_memory_allowed",
			runtime: "java",
			conn: dbmanager.Connection{
				ConnectionConfig: dbmanager.ConnectionConfig{
					Name:        "sq-mem",
					Engine:      dbmanager.EngineSQLite,
					URLOverride: "jdbc:sqlite::memory:",
				},
			},
		},
		{
			name:    "dotnet_connstr_inside_root",
			runtime: "dotnet",
			conn: dbmanager.Connection{
				ConnectionConfig: dbmanager.ConnectionConfig{
					Name:                     "sq-dotnet-ok",
					Engine:                   dbmanager.EngineSQLite,
					ConnectionStringOverride: `Data Source="/var/data/sub/app.sqlite";Mode=ReadOnly`,
				},
			},
		},
		{
			name:    "php_sqlite_dsn_inside_root",
			runtime: "php",
			conn: dbmanager.Connection{
				ConnectionConfig: dbmanager.ConnectionConfig{
					Name:        "sq-php-ok",
					Engine:      dbmanager.EngineSQLite,
					URLOverride: "sqlite:/var/data/app.sqlite",
				},
			},
		},
	}

	for _, tc := range allowedCases {
		t.Run(tc.name, func(t *testing.T) {
			if err := checkDBConnectionAllowedRoots(tc.runtime, &tc.conn, allowed); err != nil {
				t.Fatalf("checkDBConnectionAllowedRoots = %v, want nil", err)
			}
		})
	}
}

func TestGetDatabaseExportArtifactRequiresSucceeded(t *testing.T) {
	ctx := context.Background()
	wsDir := t.TempDir()
	svc, err := Open(Options{WorkspaceDir: wsDir})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = svc.Close() }()

	site, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:    "Export-Download-Guard",
		Runtime: "php",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	artPath := filepath.Join(wsDir, "exports", "database", site.ID, "sample.csv")
	if err := os.MkdirAll(filepath.Dir(artPath), 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(artPath, []byte("id\n1\n"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	for _, status := range []string{"queued", "running", "failed", "cancelled"} {
		jobID := "dbexp-" + status
		if _, err := svc.store.CreateDatabaseExportJob(ctx, store.DatabaseExportJobRecord{
			ID:           jobID,
			SiteID:       site.ID,
			Format:       "csv",
			Status:       status,
			ArtifactPath: artPath,
		}); err != nil {
			t.Fatalf("CreateDatabaseExportJob(%s): %v", status, err)
		}
		if _, err := svc.GetDatabaseExportArtifact(ctx, AdminActor(), site.ID, jobID, false); err == nil {
			t.Fatalf("GetDatabaseExportArtifact(%s) succeeded, want error", status)
		}
	}

	if _, err := svc.store.CreateDatabaseExportJob(ctx, store.DatabaseExportJobRecord{
		ID:           "dbexp-succeeded",
		SiteID:       site.ID,
		Format:       "csv",
		Status:       "succeeded",
		ArtifactPath: artPath,
	}); err != nil {
		t.Fatalf("CreateDatabaseExportJob(succeeded): %v", err)
	}
	art, err := svc.GetDatabaseExportArtifact(ctx, AdminActor(), site.ID, "dbexp-succeeded", false)
	if err != nil || art.SizeBytes != 5 || !strings.HasSuffix(art.FileName, ".csv") {
		t.Fatalf("GetDatabaseExportArtifact(succeeded) = %+v err=%v", art, err)
	}
}
