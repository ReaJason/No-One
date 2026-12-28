package javagen

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

const (
	maxServerCatalogBytes = 1024 * 1024
	serverCatalogFlag     = "--list-servers"
)

type serverCatalogResponse struct {
	SchemaVersion string               `json:"schema_version"`
	Servers       []ServerCatalogEntry `json:"servers"`
}

func (r *Runner) ServerCatalog(ctx context.Context) ([]ServerCatalogEntry, error) {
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

	r.serverMu.Lock()
	if r.serverKey == cacheKey && r.servers != nil {
		cached := cloneServerCatalog(r.servers)
		r.serverMu.Unlock()
		return cached, nil
	}
	gen := r.serverGen
	r.serverMu.Unlock()

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	flightKey := fmt.Sprintf("servers|%d|%s", gen, cacheKey)
	ch := r.catalogFlight.DoChan(flightKey, func() (any, error) {
		r.serverMu.Lock()
		if r.serverGen == gen && r.serverKey == cacheKey && r.servers != nil {
			cached := r.servers
			r.serverMu.Unlock()
			return cached, nil
		}
		r.serverMu.Unlock()

		timeout := r.timeout
		if timeout <= 0 {
			timeout = defaultTimeout
		}
		loadCtx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()

		select {
		case r.sem <- struct{}{}:
			defer func() { <-r.sem }()
		case <-loadCtx.Done():
			return nil, fmt.Errorf("%w: javagen-cli server catalog timed out after %s (%w)", ErrTimeout, timeout, loadCtx.Err())
		}

		catalog, loadErr := r.readServerCatalog(loadCtx, rt.javaBin, rt.jarPath)
		if loadErr != nil {
			return nil, loadErr
		}

		r.serverMu.Lock()
		if r.serverGen == gen {
			r.serverKey = cacheKey
			r.servers = catalog
		}
		r.serverMu.Unlock()
		return catalog, nil
	})

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res := <-ch:
		if res.Err != nil {
			return nil, res.Err
		}
		catalog, ok := res.Val.([]ServerCatalogEntry)
		if !ok {
			return nil, fmt.Errorf("unexpected server catalog result type %T", res.Val)
		}
		return cloneServerCatalog(catalog), nil
	}
}

func (r *Runner) readServerCatalog(ctx context.Context, javaBin, jarPath string) ([]ServerCatalogEntry, error) {
	outBytes, err := r.runCLI(ctx, javaBin, jarPath, "javagen-cli server catalog", maxServerCatalogBytes, nil, serverCatalogFlag)
	if err != nil {
		return nil, err
	}

	var response serverCatalogResponse
	if err := json.Unmarshal(outBytes, &response); err != nil {
		return nil, fmt.Errorf("decode javagen-cli server catalog: %w", err)
	}
	if err := validateServerCatalog(response); err != nil {
		return nil, err
	}
	return response.Servers, nil
}

func validateServerCatalog(response serverCatalogResponse) error {
	if response.SchemaVersion != SchemaVersion {
		return fmt.Errorf("%w: unexpected server catalog schema_version: %q", ErrIntegrity, response.SchemaVersion)
	}
	if len(response.Servers) == 0 {
		return fmt.Errorf("%w: server catalog is empty", ErrIntegrity)
	}
	seen := make(map[string]struct{}, len(response.Servers))
	for index, server := range response.Servers {
		name := strings.TrimSpace(server.Name)
		if name == "" {
			return fmt.Errorf("%w: server[%d] has no name", ErrIntegrity, index)
		}
		if _, duplicate := seen[name]; duplicate {
			return fmt.Errorf("%w: duplicate server %q", ErrIntegrity, name)
		}
		seen[name] = struct{}{}
		if server.MinimumTargetJREVersion <= 0 {
			return fmt.Errorf("%w: server %q has invalid minimum_target_jre_version", ErrIntegrity, name)
		}
		if len(server.ShellTypes) == 0 {
			return fmt.Errorf("%w: server %q has no component types", ErrIntegrity, name)
		}
		for typeIndex, shellType := range server.ShellTypes {
			if strings.TrimSpace(shellType) == "" {
				return fmt.Errorf("%w: server %q shell_types[%d] is empty", ErrIntegrity, name, typeIndex)
			}
		}
		for typeIndex, shellType := range server.Suo5ShellTypes {
			if strings.TrimSpace(shellType) == "" {
				return fmt.Errorf("%w: server %q suo5_shell_types[%d] is empty", ErrIntegrity, name, typeIndex)
			}
		}
	}
	return nil
}

func cloneServerCatalog(servers []ServerCatalogEntry) []ServerCatalogEntry {
	cloned := make([]ServerCatalogEntry, len(servers))
	for index, server := range servers {
		types := make([]string, len(server.ShellTypes))
		copy(types, server.ShellTypes)
		suo5Types := make([]string, len(server.Suo5ShellTypes))
		copy(suo5Types, server.Suo5ShellTypes)
		cloned[index] = ServerCatalogEntry{
			Name:                    server.Name,
			MinimumTargetJREVersion: server.MinimumTargetJREVersion,
			ShellTypes:              types,
			Suo5ShellTypes:          suo5Types,
		}
	}
	return cloned
}
