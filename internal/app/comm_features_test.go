package app

import (
	"context"
	"strings"
	"testing"
)

func TestSanitizeEndpointValueRedactsNestedSecrets(t *testing.T) {
	ctx := context.Background()
	input := map[string]any{
		"dsn": "postgres://admin:TopSecret123!@10.0.0.5:5432/prod",
	}

	svc := &Service{}
	sanitized, err := svc.SanitizeEndpointValue(ctx, input)
	if err != nil {
		t.Fatalf("SanitizeEndpointValue: %v", err)
	}
	outMap, ok := sanitized.(map[string]any)
	if !ok {
		t.Fatalf("sanitized type = %T, want map[string]any", sanitized)
	}
	if got, _ := outMap["dsn"].(string); strings.Contains(got, "TopSecret123!") {
		t.Fatalf("secret leaked: %q", got)
	}
}
