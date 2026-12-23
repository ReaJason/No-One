package javagen

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

const (
	maxPackerCatalogBytes = 1024 * 1024
	packerCatalogFlag     = "--list-packers"
)

type packerCatalogResponse struct {
	SchemaVersion string           `json:"schema_version"`
	Packers       []PackerCategory `json:"packers"`
}

// PackerCatalog returns the packer groups exposed by the active javagen runtime.
func (r *Runner) PackerCatalog(ctx context.Context) ([]PackerCategory, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	rt, err := r.discoverRuntime()
	if err != nil {
		return nil, err
	}
	expectedConnSHA, err := expectedConnectorSHA256()
	if err != nil {
		return nil, err
	}
	if err := r.verifyIntegrityCached(rt.dir, expectedConnSHA); err != nil {
		return nil, err
	}

	cacheKey := rt.dir + "|" + rt.javaBin
	if fp, fpErr := runtimeIntegrityFingerprint(rt.dir); fpErr == nil {
		cacheKey = rt.dir + "|" + rt.javaBin + "|" + fp
	}

	r.packerMu.Lock()
	defer r.packerMu.Unlock()
	if r.packerKey == cacheKey && r.packers != nil {
		return clonePackerCategories(r.packers), nil
	}

	select {
	case r.sem <- struct{}{}:
		defer func() { <-r.sem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	catalog, err := r.readPackerCatalog(ctx, rt.javaBin, rt.jarPath)
	if err != nil {
		return nil, err
	}
	r.packerKey = cacheKey
	r.packers = catalog
	return clonePackerCategories(catalog), nil
}

func (r *Runner) readPackerCatalog(ctx context.Context, javaBin, jarPath string) ([]PackerCategory, error) {
	outBytes, err := r.runCLI(ctx, javaBin, jarPath, "javagen-cli packer catalog", maxPackerCatalogBytes, nil, packerCatalogFlag)
	if err != nil {
		return nil, err
	}

	var response packerCatalogResponse
	if err := json.Unmarshal(outBytes, &response); err != nil {
		return nil, fmt.Errorf("decode javagen-cli packer catalog: %w", err)
	}
	if err := validatePackerCatalog(response); err != nil {
		return nil, err
	}
	return response.Packers, nil
}

func validatePackerCatalog(response packerCatalogResponse) error {
	if response.SchemaVersion != SchemaVersion {
		return fmt.Errorf("%w: unexpected packer catalog schema_version: %q", ErrIntegrity, response.SchemaVersion)
	}
	if len(response.Packers) == 0 {
		return fmt.Errorf("%w: packer catalog is empty", ErrIntegrity)
	}
	seenCategories := make(map[string]struct{}, len(response.Packers))
	for index, category := range response.Packers {
		name := strings.TrimSpace(category.Name)
		if name == "" {
			return fmt.Errorf("%w: packer category[%d] has no name", ErrIntegrity, index)
		}
		if _, duplicate := seenCategories[name]; duplicate {
			return fmt.Errorf("%w: duplicate packer category %q", ErrIntegrity, name)
		}
		seenCategories[name] = struct{}{}
		for childIndex, child := range category.Children {
			if !rePackerName.MatchString(strings.TrimSpace(child)) {
				return fmt.Errorf("%w: packer category %q child[%d] invalid: %q", ErrIntegrity, name, childIndex, child)
			}
		}
	}
	return nil
}

func clonePackerCategories(categories []PackerCategory) []PackerCategory {
	cloned := make([]PackerCategory, len(categories))
	for index, category := range categories {
		children := make([]string, len(category.Children))
		copy(children, category.Children)
		cloned[index] = PackerCategory{Name: category.Name, Children: children}
	}
	return cloned
}
