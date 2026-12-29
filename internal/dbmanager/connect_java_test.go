package dbmanager

import (
	"strings"
	"testing"
)

func TestBuildJavaConnectionSpecOmitsDefaultApplicationNameBrand(t *testing.T) {
	brand := "NoOne"
	engines := []struct {
		name   string
		engine string
	}{
		{"postgresql", EnginePostgreSQL},
		{"sqlserver", EngineSQLServer},
	}
	for _, tc := range engines {
		t.Run(tc.name, func(t *testing.T) {
			spec, err := BuildConnectionSpec("java", ConnectionConfig{
				Name:     "conn-" + tc.name,
				Engine:   tc.engine,
				Host:     "127.0.0.1",
				Database: "app",
			})
			if err != nil {
				t.Fatalf("BuildConnectionSpec(%s): %v", tc.engine, err)
			}
			for key, value := range spec.Props {
				if strings.EqualFold(key, "ApplicationName") {
					t.Fatalf("default props for %s must omit ApplicationName, got %q=%q", tc.engine, key, value)
				}
				if strings.Contains(value, brand) {
					t.Fatalf("default props for %s must omit brand value, got %q=%q", tc.engine, key, value)
				}
			}
			if strings.Contains(spec.URL, brand) {
				t.Fatalf("default URL for %s contains brand: %q", tc.engine, spec.URL)
			}
		})
	}
}

func TestBuildJavaConnectionSpecPreservesExplicitApplicationNameProperties(t *testing.T) {
	brand := "NoOne"
	pgSpec, err := BuildConnectionSpec("java", ConnectionConfig{
		Name:     "pg-explicit",
		Engine:   EnginePostgreSQL,
		Host:     "127.0.0.1",
		Database: "app",
		Properties: map[string]string{
			"ApplicationName": "custom-pg-app",
			"customOption":    "custom-value",
		},
	})
	if err != nil {
		t.Fatalf("BuildConnectionSpec(postgresql): %v", err)
	}
	if pgSpec.Props["ApplicationName"] != "custom-pg-app" {
		t.Fatalf("postgresql ApplicationName = %q, want custom-pg-app", pgSpec.Props["ApplicationName"])
	}
	if pgSpec.Props["customOption"] != "custom-value" {
		t.Fatalf("postgresql customOption = %q, want custom-value", pgSpec.Props["customOption"])
	}
	if strings.Contains(pgSpec.Props["ApplicationName"], brand) {
		t.Fatalf("postgresql explicit ApplicationName was overwritten with brand: %q", pgSpec.Props["ApplicationName"])
	}

	sqlSpec, err := BuildConnectionSpec("java", ConnectionConfig{
		Name:     "mssql-explicit",
		Engine:   EngineSQLServer,
		Host:     "127.0.0.1",
		Database: "app",
		Properties: map[string]string{
			"applicationName": "custom-mssql-app",
			"customOption":    "custom-value",
		},
	})
	if err != nil {
		t.Fatalf("BuildConnectionSpec(sqlserver): %v", err)
	}
	if sqlSpec.Props["applicationName"] != "custom-mssql-app" {
		t.Fatalf("sqlserver applicationName = %q, want custom-mssql-app", sqlSpec.Props["applicationName"])
	}
	if sqlSpec.Props["customOption"] != "custom-value" {
		t.Fatalf("sqlserver customOption = %q, want custom-value", sqlSpec.Props["customOption"])
	}
	for key, value := range sqlSpec.Props {
		if strings.Contains(value, brand) {
			t.Fatalf("sqlserver props must not contain brand value, got %q=%q", key, value)
		}
	}
}

func TestBuildJavaConnectionSpecMySQLCharsetAndPublicKeyRetrieval(t *testing.T) {
	for _, engine := range []string{EngineMySQL, EngineMariaDB, EngineGaussDBMySQL} {
		for _, charset := range []string{"utf8mb4", "UTF8MB4", "utf8mb3", "utf8"} {
			spec, err := BuildConnectionSpec("java", ConnectionConfig{
				Name:     "mysql-charset",
				Engine:   engine,
				Host:     "127.0.0.1",
				Port:     3306,
				Database: "app",
				Charset:  charset,
				SSLMode:  "DISABLED",
			})
			if err != nil {
				t.Fatalf("BuildConnectionSpec(%s, %s): %v", engine, charset, err)
			}
			if got := spec.Props["characterEncoding"]; got != "UTF-8" {
				t.Fatalf("engine=%s charset=%s characterEncoding = %q, want UTF-8", engine, charset, got)
			}
			if got := spec.Props["allowPublicKeyRetrieval"]; got != "true" {
				t.Fatalf("engine=%s SSLMode=DISABLED allowPublicKeyRetrieval = %q, want true", engine, got)
			}
		}
	}

	preferredSpec, err := BuildConnectionSpec("java", ConnectionConfig{
		Name:     "mysql-preferred",
		Engine:   EngineMySQL,
		Host:     "127.0.0.1",
		Port:     3306,
		Database: "app",
		Charset:  "latin1",
		SSLMode:  "PREFERRED",
	})
	if err != nil {
		t.Fatalf("BuildConnectionSpec(preferred): %v", err)
	}
	if preferredSpec.Props["characterEncoding"] != "latin1" {
		t.Fatalf("characterEncoding = %q, want latin1", preferredSpec.Props["characterEncoding"])
	}
	if preferredSpec.Props["allowPublicKeyRetrieval"] != "true" {
		t.Fatalf("SSLMode=PREFERRED allowPublicKeyRetrieval = %q, want true", preferredSpec.Props["allowPublicKeyRetrieval"])
	}

	explicitFalseSpec, err := BuildConnectionSpec("java", ConnectionConfig{
		Name:     "mysql-explicit-false",
		Engine:   EngineMySQL,
		Host:     "127.0.0.1",
		Port:     3306,
		Database: "app",
		Charset:  "utf8mb4",
		SSLMode:  "DISABLED",
		Properties: map[string]string{
			"allowPublicKeyRetrieval": "false",
			"characterEncoding":       "UTF-16",
		},
	})
	if err != nil {
		t.Fatalf("BuildConnectionSpec(explicit false): %v", err)
	}
	if explicitFalseSpec.Props["allowPublicKeyRetrieval"] != "false" {
		t.Fatalf("explicit allowPublicKeyRetrieval overwritten: %q", explicitFalseSpec.Props["allowPublicKeyRetrieval"])
	}
	if explicitFalseSpec.Props["characterEncoding"] != "UTF-16" {
		t.Fatalf("explicit characterEncoding overwritten: %q", explicitFalseSpec.Props["characterEncoding"])
	}

	requiredSSLSpec, err := BuildConnectionSpec("java", ConnectionConfig{
		Name:     "mysql-required-ssl",
		Engine:   EngineMySQL,
		Host:     "127.0.0.1",
		Port:     3306,
		Database: "app",
		SSLMode:  "REQUIRED",
	})
	if err != nil {
		t.Fatalf("BuildConnectionSpec(required): %v", err)
	}
	if _, exists := requiredSSLSpec.Props["allowPublicKeyRetrieval"]; exists {
		t.Fatalf("SSLMode=REQUIRED must not default allowPublicKeyRetrieval, got %+v", requiredSSLSpec.Props)
	}
}

func TestClassifyErrorJDBCCharsetAndPublicKeyRetrieval(t *testing.T) {
	errCharsetState := ClassifyError(CodeConnectFailed, "Invalid connection property", "S1009", "0")
	if errCharsetState.Code != CodeInvalidArgument {
		t.Fatalf("SQLSTATE S1009 code = %q, want %q", errCharsetState.Code, CodeInvalidArgument)
	}

	errCharsetMsg := ClassifyError(CodeConnectFailed, "Unsupported character encoding 'utf8mb4'", "08001", "0")
	if errCharsetMsg.Code != CodeInvalidArgument {
		t.Fatalf("unsupported character encoding code = %q, want %q", errCharsetMsg.Code, CodeInvalidArgument)
	}

	errPubKey := ClassifyError(CodeConnectFailed, "Public Key Retrieval is not allowed", "08001", "0")
	if errPubKey.Code != CodeAuthFailed {
		t.Fatalf("public key retrieval error code = %q, want %q", errPubKey.Code, CodeAuthFailed)
	}
}

func TestNormalizeBackendsPopulatesCanonicalNames(t *testing.T) {
	backends := []BackendInfo{
		{Backend: "node_sqlite", Available: true, Version: "3.46.1"},
		{Name: "mysql_wire", Available: true},
	}
	normalizeBackends(backends)
	if backends[0].Name != "node_sqlite" || backends[0].Backend != "node_sqlite" {
		t.Fatalf("backend[0] = %+v, want name/backend node_sqlite", backends[0])
	}
	if backends[1].Name != "mysql_wire" || backends[1].Backend != "mysql_wire" {
		t.Fatalf("backend[1] = %+v, want name/backend mysql_wire", backends[1])
	}
}
