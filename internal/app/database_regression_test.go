package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	appdb "noone/internal/app/db"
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
			err := appdb.CheckDBConnectionAllowedRoots(tc.runtime, &tc.conn, allowed)
			if dbErr, ok := errors.AsType[*dbmanager.Error](err); !ok || dbErr.Code != dbmanager.CodePathOutsideAllowedRoots {
				t.Fatalf("CheckDBConnectionAllowedRoots = %v, want path_outside_allowed_roots", err)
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
			if err := appdb.CheckDBConnectionAllowedRoots(tc.runtime, &tc.conn, allowed); err != nil {
				t.Fatalf("CheckDBConnectionAllowedRoots = %v, want nil", err)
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

func TestCheckDBConnectionAllowedRootsAllEnginesAndSQLGuard(t *testing.T) {
	allowed := []string{"/var/data"}

	deniedConns := []struct {
		name    string
		runtime string
		conn    dbmanager.Connection
	}{
		{
			name:    "generic_h2_file_outside",
			runtime: "java",
			conn: dbmanager.Connection{ConnectionConfig: dbmanager.ConnectionConfig{
				Name: "h2-file", Engine: dbmanager.EngineGeneric, URLOverride: "jdbc:h2:file:/etc/secret",
			}},
		},
		{
			name:    "generic_h2_direct_path_outside",
			runtime: "java",
			conn: dbmanager.Connection{ConnectionConfig: dbmanager.ConnectionConfig{
				Name: "h2-abs", Engine: dbmanager.EngineGeneric, URLOverride: "jdbc:h2:/etc/secret;IFEXISTS=TRUE",
			}},
		},
		{
			name:    "generic_h2_rel_path_outside",
			runtime: "java",
			conn: dbmanager.Connection{ConnectionConfig: dbmanager.ConnectionConfig{
				Name: "h2-rel", Engine: dbmanager.EngineGeneric, URLOverride: "jdbc:h2:./secret",
			}},
		},
		{
			name:    "generic_hsqldb_file_outside",
			runtime: "java",
			conn: dbmanager.Connection{ConnectionConfig: dbmanager.ConnectionConfig{
				Name: "hsql-file", Engine: dbmanager.EngineGeneric, URLOverride: "jdbc:hsqldb:file:/etc/secret",
			}},
		},
		{
			name:    "generic_derby_file_outside",
			runtime: "java",
			conn: dbmanager.Connection{ConnectionConfig: dbmanager.ConnectionConfig{
				Name: "derby-file", Engine: dbmanager.EngineGeneric, URLOverride: "jdbc:derby:/etc/secret;create=true",
			}},
		},
		{
			name:    "generic_unparseable_file_url",
			runtime: "java",
			conn: dbmanager.Connection{ConnectionConfig: dbmanager.ConnectionConfig{
				Name: "duckdb-file", Engine: dbmanager.EngineGeneric, URLOverride: "jdbc:duckdb:/etc/secret.duckdb",
			}},
		},
		{
			name:    "sqlserver_attachdbfilename_outside",
			runtime: "dotnet",
			conn: dbmanager.Connection{ConnectionConfig: dbmanager.ConnectionConfig{
				Name:                     "mssql-attach",
				Engine:                   dbmanager.EngineSQLServer,
				ConnectionStringOverride: `Server=(localdb)\MSSQLLocalDB;AttachDbFilename=/etc/secret.mdf;Integrated Security=True`,
			}},
		},
		{
			name:    "asp_sqlserver_attachdbfilename_outside",
			runtime: "asp",
			conn: dbmanager.Connection{ConnectionConfig: dbmanager.ConnectionConfig{
				Name:   "asp-attach",
				Engine: dbmanager.EngineSQLServer,
				ASP: &dbmanager.ASPConnectionOptions{
					ConnectionStringOverride: "Provider=MSOLEDBSQL;Server=127.0.0.1;Initial File Name=/etc/secret.mdf;",
				},
			}},
		},
		{
			name:    "mysql_ca_cert_path_outside",
			runtime: "java",
			conn: dbmanager.Connection{ConnectionConfig: dbmanager.ConnectionConfig{
				Name: "mysql-ca", Engine: dbmanager.EngineMySQL, Host: "127.0.0.1", CACertPath: "/etc/ssl/private/client.p12",
			}},
		},
		{
			name:    "pg_sslrootcert_property_outside",
			runtime: "java",
			conn: dbmanager.Connection{ConnectionConfig: dbmanager.ConnectionConfig{
				Name: "pg-tls-prop", Engine: dbmanager.EnginePostgreSQL, Host: "127.0.0.1",
				Properties: map[string]string{"sslrootcert": "/etc/ssl/ca.pem"},
			}},
		},
		{
			name:    "mysql_keystore_url_property_outside",
			runtime: "java",
			conn: dbmanager.Connection{ConnectionConfig: dbmanager.ConnectionConfig{
				Name: "mysql-ks", Engine: dbmanager.EngineMySQL, Host: "127.0.0.1",
				Properties: map[string]string{"trustCertificateKeyStoreUrl": "file:/etc/ssl/trust.jks"},
			}},
		},
	}

	for _, tc := range deniedConns {
		t.Run("deny_"+tc.name, func(t *testing.T) {
			err := appdb.CheckDBConnectionAllowedRoots(tc.runtime, &tc.conn, allowed)
			if dbErr, ok := errors.AsType[*dbmanager.Error](err); !ok || dbErr.Code != dbmanager.CodePathOutsideAllowedRoots {
				t.Fatalf("CheckDBConnectionAllowedRoots = %v, want path_outside_allowed_roots", err)
			}
		})
	}

	allowedConns := []struct {
		name    string
		runtime string
		conn    dbmanager.Connection
	}{
		{
			name:    "generic_h2_file_inside",
			runtime: "java",
			conn: dbmanager.Connection{ConnectionConfig: dbmanager.ConnectionConfig{
				Name: "h2-ok", Engine: dbmanager.EngineGeneric, URLOverride: "jdbc:h2:file:/var/data/app",
			}},
		},
		{
			name:    "generic_derby_memory",
			runtime: "java",
			conn: dbmanager.Connection{ConnectionConfig: dbmanager.ConnectionConfig{
				Name: "derby-mem", Engine: dbmanager.EngineGeneric, URLOverride: "jdbc:derby:memory:testdb;create=true",
			}},
		},
		{
			name:    "mysql_ca_inside",
			runtime: "java",
			conn: dbmanager.Connection{ConnectionConfig: dbmanager.ConnectionConfig{
				Name: "mysql-ca-ok", Engine: dbmanager.EngineMySQL, Host: "127.0.0.1", CACertPath: "/var/data/ca.pem",
			}},
		},
	}
	for _, tc := range allowedConns {
		t.Run("allow_"+tc.name, func(t *testing.T) {
			if err := appdb.CheckDBConnectionAllowedRoots(tc.runtime, &tc.conn, allowed); err != nil {
				t.Fatalf("CheckDBConnectionAllowedRoots = %v, want nil", err)
			}
		})
	}

	// MCP execute/query rejects SQLite ATTACH DATABASE / VACUUM INTO outside allowed_roots before contacting remote site.
	ctx := context.Background()
	svc, err := Open(Options{WorkspaceDir: t.TempDir()})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = svc.Close() }()

	site, err := svc.CreateSite(ctx, CreateSiteInput{Name: "MCP-DB-Root-Site", Runtime: "java"})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	conn, err := svc.CreateDatabaseConnection(ctx, AdminActor(), site.ID, dbmanager.ConnectionConfig{
		Name: "sandbox-sqlite", Engine: dbmanager.EngineSQLite, Path: "/var/data/app.db",
	})
	if err != nil {
		t.Fatalf("CreateDatabaseConnection: %v", err)
	}
	if _, err := svc.MCPExecuteDatabase(ctx, AdminActor(), site.ID, conn.ID, dbmanager.ExecuteRequest{
		SQL: "ATTACH DATABASE '/etc/secret.db' AS ext",
	}, allowed); err == nil {
		t.Fatal("expected MCPExecuteDatabase to deny ATTACH outside allowed_roots")
	} else if dbErr, ok := errors.AsType[*dbmanager.Error](err); !ok || dbErr.Code != dbmanager.CodePathOutsideAllowedRoots {
		t.Fatalf("MCPExecuteDatabase ATTACH err = %v, want path_outside_allowed_roots", err)
	}
	if _, err := svc.MCPExecuteDatabase(ctx, AdminActor(), site.ID, conn.ID, dbmanager.ExecuteRequest{
		SQL: "VACUUM INTO '/tmp/leak.db'",
	}, allowed); err == nil {
		t.Fatal("expected MCPExecuteDatabase to deny VACUUM INTO outside allowed_roots")
	} else if dbErr, ok := errors.AsType[*dbmanager.Error](err); !ok || dbErr.Code != dbmanager.CodePathOutsideAllowedRoots {
		t.Fatalf("MCPExecuteDatabase VACUUM INTO err = %v, want path_outside_allowed_roots", err)
	}
}

func TestDatabaseReadOnlyExecuteMutateAndAuditConsistency(t *testing.T) {
	ctx := context.Background()
	svc, err := Open(Options{WorkspaceDir: t.TempDir()})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = svc.Close() }()

	site, err := svc.CreateSite(ctx, CreateSiteInput{Name: "DB-RO-Audit-Site", Runtime: "nodejs"})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	// 1. Engine presets endpoint exposes runtime capabilities & updated Node default backend for GaussDB/Kingbase.
	engines, err := svc.ListSiteDatabaseEngines(ctx, site.ID)
	if err != nil {
		t.Fatalf("ListSiteDatabaseEngines: %v", err)
	}
	foundKingbase := false
	foundOracle := false
	for _, eng := range engines {
		if eng.ID == dbmanager.EngineKingbase {
			foundKingbase = true
			if eng.RuntimeSupport == nil || eng.RuntimeSupport.DefaultBackend != "pg_wire" {
				t.Fatalf("kingbase runtime support = %+v, want default_backend=pg_wire", eng.RuntimeSupport)
			}
		}
		if eng.ID == dbmanager.EngineOracle {
			foundOracle = true
			if eng.RuntimeSupport == nil || !eng.RuntimeSupport.RequiresCLIPath {
				t.Fatalf("oracle nodejs runtime support = %+v, want requires_cli_path=true", eng.RuntimeSupport)
			}
		}
	}
	if !foundKingbase || !foundOracle {
		t.Fatalf("missing expected engines: kingbase=%v oracle=%v", foundKingbase, foundOracle)
	}

	// 2. Read-only connection denies ExecuteDatabase, MCPExecuteDatabase, and MutateDatabaseRows with audit entries.
	roConn, err := svc.CreateDatabaseConnection(ctx, AdminActor(), site.ID, dbmanager.ConnectionConfig{
		Name: "ro-mssql", Engine: "mssql", Host: "127.0.0.1", Database: "corp", ReadOnly: true,
	})
	if err != nil {
		t.Fatalf("CreateDatabaseConnection(alias mssql): %v", err)
	}
	if roConn.Engine != dbmanager.EngineSQLServer {
		t.Fatalf("normalized engine = %q, want sqlserver", roConn.Engine)
	}

	if _, err := svc.ExecuteDatabase(ctx, AdminActor(), site.ID, roConn.ID, dbmanager.ExecuteRequest{
		SQL: "SELECT 1; DELETE FROM users;",
	}); err == nil {
		t.Fatal("expected ExecuteDatabase to deny write statement on read-only connection")
	} else if dbErr, ok := errors.AsType[*dbmanager.Error](err); !ok || dbErr.Code != dbmanager.CodeReadOnlyViolation {
		t.Fatalf("ExecuteDatabase err = %v, want read_only_violation", err)
	}

	if _, err := svc.MCPExecuteDatabase(ctx, AdminActor(), site.ID, roConn.ID, dbmanager.ExecuteRequest{
		SQL: "DROP TABLE users",
	}, nil); err == nil {
		t.Fatal("expected MCPExecuteDatabase to deny DDL on read-only connection")
	} else if dbErr, ok := errors.AsType[*dbmanager.Error](err); !ok || dbErr.Code != dbmanager.CodeReadOnlyViolation {
		t.Fatalf("MCPExecuteDatabase err = %v, want read_only_violation", err)
	}

	if _, err := svc.MutateDatabaseRows(ctx, AdminActor(), site.ID, roConn.ID, dbmanager.MutateRequest{
		Table:      "users",
		Operations: []dbmanager.MutateOperation{{Op: "delete", Keys: map[string]any{"id": 1}}},
	}); err == nil {
		t.Fatal("expected MutateDatabaseRows to deny mutations on read-only connection")
	} else if dbErr, ok := errors.AsType[*dbmanager.Error](err); !ok || dbErr.Code != dbmanager.CodeReadOnlyViolation {
		t.Fatalf("MutateDatabaseRows err = %v, want read_only_violation", err)
	}

	// 3. QueryDatabase on a read-only connection denies single write statement and logs HighRisk database.exec deny.
	if _, err := svc.QueryDatabase(ctx, AdminActor(), site.ID, roConn.ID, dbmanager.QueryRequest{
		SQL: "UPDATE users SET role='admin'",
	}); err == nil {
		t.Fatal("expected QueryDatabase to deny write statement on read-only connection")
	} else if dbErr, ok := errors.AsType[*dbmanager.Error](err); !ok || dbErr.Code != dbmanager.CodeReadOnlyViolation {
		t.Fatalf("QueryDatabase err = %v, want read_only_violation", err)
	}

	logs, err := svc.ListActivityFiltered(ctx, store.ActivityFilter{SiteID: site.ID, Limit: 20})
	if err != nil {
		t.Fatalf("ListActivityFiltered: %v", err)
	}
	foundExecDeny := false
	foundMutateDeny := false
	for _, entry := range logs {
		if entry.Action == "database.exec" && entry.Decision == "deny" && entry.Details != nil && entry.Details.HighRisk {
			foundExecDeny = true
		}
		if entry.Action == "database.mutate" && entry.Decision == "deny" && entry.Details != nil && entry.Details.HighRisk {
			foundMutateDeny = true
		}
	}
	if !foundExecDeny || !foundMutateDeny {
		t.Fatalf("expected HighRisk deny audit logs for database.exec and database.mutate (exec=%v mutate=%v)", foundExecDeny, foundMutateDeny)
	}
}
