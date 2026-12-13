package javagen

import (
	"context"
	"errors"
	"testing"
)

func TestValidateServerCatalog(t *testing.T) {
	valid := serverCatalogResponse{
		SchemaVersion: SchemaVersion,
		Servers: []ServerCatalogEntry{{
			Name:                    "Tomcat",
			MinimumTargetJREVersion: 50,
			ShellTypes:              []string{"Filter"},
		}},
	}
	if err := validateServerCatalog(valid); err != nil {
		t.Fatalf("valid server catalog rejected: %v", err)
	}
	valid.Servers[0].ShellTypes = nil
	if err := validateServerCatalog(valid); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("expected empty shell type rejection, got %v", err)
	}
	valid.Servers[0].ShellTypes = []string{"Filter"}
	valid.Servers = append(valid.Servers, valid.Servers[0])
	if err := validateServerCatalog(valid); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("expected duplicate server rejection, got %v", err)
	}
}

func TestServerCatalogReadsSdkCatalog(t *testing.T) {
	payload := `{"schema_version":"noone.javagen.v1","servers":[{"name":"Tomcat","minimum_target_jre_version":50,"shell_types":["Filter"]}]}`
	setupMockJavagenDir(t, "cat >/dev/null\nprintf '%s\\n' '"+payload+"'\n")

	servers, err := NewRunner().ServerCatalog(context.Background())
	if err != nil {
		t.Fatalf("ServerCatalog failed: %v", err)
	}
	if len(servers) != 1 || servers[0].Name != "Tomcat" || servers[0].ShellTypes[0] != "Filter" {
		t.Fatalf("unexpected server catalog: %+v", servers)
	}
}
