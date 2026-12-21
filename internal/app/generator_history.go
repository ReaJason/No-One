package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"noone/internal/store"
)

func (s *Service) ListGeneratorHistory(ctx context.Context, limit int) ([]store.GeneratorHistoryEntry, error) {
	return s.store.ListGeneratorHistory(ctx, limit)
}

func (s *Service) AppendGeneratorHistory(ctx context.Context, entry store.GeneratorHistoryEntry) (*store.GeneratorHistoryEntry, error) {
	if strings.TrimSpace(entry.ID) == "" {
		entry.ID = newID("gen")
	}
	entry.Runtime = strings.ToLower(strings.TrimSpace(entry.Runtime))
	switch entry.Runtime {
	case "java", "php", "dotnet", "nodejs", "asp":
	default:
		return nil, fmt.Errorf("%w: runtime must be one of java, php, dotnet, nodejs, asp", ErrInvalidInput)
	}
	entry.Mode = strings.ToLower(strings.TrimSpace(entry.Mode))
	if entry.Mode != "builtin" && entry.Mode != "javagen" {
		return nil, fmt.Errorf("%w: mode must be builtin or javagen", ErrInvalidInput)
	}
	entry.Filename = strings.TrimSpace(entry.Filename)
	entry.SHA256 = strings.ToLower(strings.TrimSpace(entry.SHA256))
	if entry.Filename == "" || entry.SHA256 == "" {
		return nil, fmt.Errorf("%w: filename and sha256 are required", ErrInvalidInput)
	}
	if len(entry.Script) == 0 || !json.Valid(entry.Script) {
		return nil, fmt.Errorf("%w: script must be valid JSON", ErrInvalidInput)
	}
	if err := validateOptionalJSONField(entry.JavaOptions, "java_options"); err != nil {
		return nil, err
	}
	if err := validateOptionalJSONField(entry.DotNetOptions, "dotnet_options"); err != nil {
		return nil, err
	}
	return s.store.AppendGeneratorHistory(ctx, entry, store.DefaultGeneratorHistoryLimit)
}

func (s *Service) DeleteGeneratorHistory(ctx context.Context, entryID string) error {
	return s.store.DeleteGeneratorHistory(ctx, entryID)
}
