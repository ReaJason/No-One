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
