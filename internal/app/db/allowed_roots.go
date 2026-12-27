package db

import (
	"fmt"
	"net/url"
	"strings"

	"noone/internal/dbmanager"
	"noone/internal/fsmanager"
)

func (s *Service) checkSiteDBConnectionAllowedRoots(siteID, runtime string, conn *dbmanager.Connection, allowedRoots []string) error {
	if len(allowedRoots) == 0 || conn == nil {
		return nil
	}
	if conn.Java != nil && len(conn.Java.DriverLibs) > 0 && hasDriverJarRefs(conn.Java.DriverLibs) {
		cloned := *conn
		javaCopy := *conn.Java
		resolvedLibs := make([]string, 0, len(conn.Java.DriverLibs))
		for _, lib := range conn.Java.DriverLibs {
			jarID, _, isRef := extractDriverJarIDRef(lib)
			if !isRef {
				resolvedLibs = append(resolvedLibs, lib)
				continue
			}
			dp, rb, _, found := s.jars.LookupCachedJarForDB(siteID, jarID)
			switch {
			case found && dp != "":
				resolvedLibs = append(resolvedLibs, dp)
			case found && len(rb) > 0:
				resolvedLibs = append(resolvedLibs, ":memory:")
			default:
				resolvedLibs = append(resolvedLibs, lib)
			}
		}
		javaCopy.DriverLibs = resolvedLibs
		cloned.Java = &javaCopy
		return CheckDBConnectionAllowedRoots(runtime, &cloned, allowedRoots)
	}
	return CheckDBConnectionAllowedRoots(runtime, conn, allowedRoots)
}

func checkAllowedRootPath(p, label string, allowedRoots []string) error {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" || strings.EqualFold(trimmed, ":memory:") {
		return nil
	}
	if err := fsmanager.CheckAllowedRoots(trimmed, allowedRoots); err != nil {
		return dbmanager.NewError(dbmanager.CodePathOutsideAllowedRoots, fmt.Sprintf("%s %q is outside site allowed_roots", label, trimmed))
	}
	return nil
}

func checkTLSFileProperty(rawVal, label string, allowedRoots []string) error {
	trimmed := strings.TrimSpace(rawVal)
	if trimmed == "" {
		return nil
	}
	if strings.HasPrefix(strings.ToLower(trimmed), "file:") {
		paths, ok := extractSQLiteTargetValue(trimmed)
		if !ok {
			return dbmanager.NewError(dbmanager.CodePathOutsideAllowedRoots, fmt.Sprintf("%s %q cannot be reliably resolved inside allowed_roots", label, trimmed))
		}
		for _, p := range paths {
			if err := checkAllowedRootPath(p, label, allowedRoots); err != nil {
				return err
			}
		}
		return nil
	}
	return checkAllowedRootPath(trimmed, label, allowedRoots)
}

func checkPropsAllowedRoots(props map[string]string, prefix string, allowedRoots []string) error {
	for k, v := range props {
		if isFilePathTLSProperty(k) {
			if err := checkTLSFileProperty(v, prefix+"."+k, allowedRoots); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkOverrideAllowedRoots(raw, label string, strictSQLite, isGeneric bool, allowedRoots []string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	checkPath := func(p, lbl string) error { return checkAllowedRootPath(p, lbl, allowedRoots) }
	checkTLS := func(v, lbl string) error { return checkTLSFileProperty(v, lbl, allowedRoots) }

	if strictSQLite || looksLikeSQLiteOverride(trimmed) {
		paths, ok := extractSQLitePathsFromOverride(trimmed)
		if !ok {
			return dbmanager.NewError(
				dbmanager.CodePathOutsideAllowedRoots,
				fmt.Sprintf("%s cannot be reliably resolved to a SQLite file path while allowed_roots is configured", label),
			)
		}
		for _, p := range paths {
			if err := checkPath(p, label); err != nil {
				return err
			}
		}
	}
	if paths, handled, ok := extractEmbeddedOrFileURLPaths(trimmed, isGeneric); handled {
		if !ok {
			return dbmanager.NewError(
				dbmanager.CodePathOutsideAllowedRoots,
				fmt.Sprintf("%s cannot be reliably resolved to a local file path while allowed_roots is configured", label),
			)
		}
		for _, p := range paths {
			if err := checkPath(p, label); err != nil {
				return err
			}
		}
	}
	if _, rawQuery, hasQuery := strings.Cut(trimmed, "?"); hasQuery {
		if q, err := url.ParseQuery(rawQuery); err == nil {
			for k, vals := range q {
				if isFilePathTLSProperty(k) {
					for _, v := range vals {
						if err := checkTLS(v, label+"?"+k); err != nil {
							return err
						}
					}
				}
			}
		}
	}
	if strings.Contains(trimmed, "=") {
		if err := checkConnStringFileAttributes(trimmed, label, checkPath, checkTLS); err != nil {
			return err
		}
	}
	return nil
}

// CheckDBConnectionAllowedRoots enforces MCP allowed_roots against all local file paths
// across all database engines (SQLite, Generic/Embedded JDBC H2/HSQLDB/Derby, connection-string
// file attributes like AttachDbFilename/DBQ, TLS certificate/keystore paths, and driver/CLI paths).
func CheckDBConnectionAllowedRoots(runtime string, conn *dbmanager.Connection, allowedRoots []string) error {
	if len(allowedRoots) == 0 || conn == nil {
		return nil
	}
	isSQLite := conn.Engine == dbmanager.EngineSQLite
	isGeneric := conn.Engine == dbmanager.EngineGeneric

	if conn.Path != "" {
		if err := checkAllowedRootPath(conn.Path, "connection path", allowedRoots); err != nil {
			return err
		}
	}
	if isSQLite {
		if err := checkAllowedRootPath(conn.Database, "sqlite database", allowedRoots); err != nil {
			return err
		}
	} else if looksLikeLocalFilePath(conn.Database) {
		if err := checkAllowedRootPath(conn.Database, "connection database", allowedRoots); err != nil {
			return err
		}
	}
	if err := checkTLSFileProperty(conn.CACertPath, "ca_cert_path", allowedRoots); err != nil {
		return err
	}
	if err := checkPropsAllowedRoots(conn.Properties, "properties", allowedRoots); err != nil {
		return err
	}
	if err := checkOverrideAllowedRoots(conn.URLOverride, "url_override", isSQLite, isGeneric, allowedRoots); err != nil {
		return err
	}
	if err := checkOverrideAllowedRoots(conn.ConnectionStringOverride, "connection_string_override", isSQLite, isGeneric, allowedRoots); err != nil {
		return err
	}
	if conn.ASP != nil {
		if err := checkOverrideAllowedRoots(conn.ASP.ConnectionStringOverride, "asp.connection_string_override", isSQLite, isGeneric, allowedRoots); err != nil {
			return err
		}
	}
	if conn.PHP != nil {
		if err := checkOverrideAllowedRoots(conn.PHP.ODBCDSN, "php.odbc_dsn", isSQLite, isGeneric, allowedRoots); err != nil {
			return err
		}
	}
	return checkDBConnectionSpecAndRuntimeExtras(runtime, conn, isSQLite, isGeneric, allowedRoots)
}

func checkDBConnectionSpecAndRuntimeExtras(runtime string, conn *dbmanager.Connection, isSQLite, isGeneric bool, allowedRoots []string) error {
	if strings.TrimSpace(runtime) != "" {
		if spec, err := dbmanager.BuildConnectionSpec(runtime, conn.ConnectionConfig); err == nil && spec != nil {
			if isSQLite {
				if err := checkAllowedRootPath(spec.Database, "sqlite spec.database", allowedRoots); err != nil {
					return err
				}
			}
			if err := checkPropsAllowedRoots(spec.Props, "spec.props", allowedRoots); err != nil {
				return err
			}
			if err := checkOverrideAllowedRoots(spec.URL, "spec.url", isSQLite, isGeneric, allowedRoots); err != nil {
				return err
			}
			if err := checkOverrideAllowedRoots(spec.DSN, "spec.dsn", isSQLite, isGeneric, allowedRoots); err != nil {
				return err
			}
			if err := checkOverrideAllowedRoots(spec.ConnStr, "spec.connstr", isSQLite, isGeneric, allowedRoots); err != nil {
				return err
			}
		}
	}
	if conn.Java != nil {
		if conn.Java.PoolLocator != nil && strings.TrimSpace(conn.Java.PoolLocator.JDBCURL) != "" {
			poolJDBCURL := strings.TrimSpace(conn.Java.PoolLocator.JDBCURL)
			if err := checkOverrideAllowedRoots(poolJDBCURL, "java.pool_locator.jdbc_url", isSQLite || looksLikeSQLiteOverride(poolJDBCURL), true, allowedRoots); err != nil {
				return err
			}
		}
		for _, lib := range conn.Java.DriverLibs {
			if err := checkAllowedRootPath(lib, "java driver_lib", allowedRoots); err != nil {
				return err
			}
		}
	}
	if conn.DotNet != nil {
		for _, lib := range conn.DotNet.ProviderPaths {
			if err := checkAllowedRootPath(lib, "dotnet provider_path", allowedRoots); err != nil {
				return err
			}
		}
	}
	if conn.NodeJS != nil && strings.TrimSpace(conn.NodeJS.CLIPath) != "" {
		if err := checkAllowedRootPath(conn.NodeJS.CLIPath, "nodejs cli_path", allowedRoots); err != nil {
			return err
		}
	}
	return nil
}

func FilterSiteInspectionByAllowedRoots(runtime string, res *dbmanager.SiteInspectionResult, allowedRoots []string) {
	if res == nil || len(allowedRoots) == 0 {
		return
	}
	isPathAllowed := func(p string) bool {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" || strings.EqualFold(trimmed, ":memory:") {
			return true
		}
		return fsmanager.CheckAllowedRoots(trimmed, allowedRoots) == nil
	}
	filterPaths := func(paths []string) []string {
		if len(paths) == 0 {
			return nil
		}
		out := make([]string, 0, len(paths))
		for _, p := range paths {
			if isPathAllowed(p) {
				out = append(out, p)
			}
		}
		return out
	}

	filteredDrivers := make([]dbmanager.DiscoveredDriverInfo, 0, len(res.AvailableDrivers))
	for _, drv := range res.AvailableDrivers {
		if drv.JarPath != "" && !isPathAllowed(drv.JarPath) {
			drv.JarPath = ""
		}
		filteredDrivers = append(filteredDrivers, drv)
	}
	res.AvailableDrivers = filteredDrivers

	filteredCandidates := make([]dbmanager.DiscoveredDatabaseCandidate, 0, len(res.Candidates))
	for _, cand := range res.Candidates {
		cand.DriverLibs = filterPaths(cand.DriverLibs)
		if cand.SuggestedConfig.Java != nil {
			cand.SuggestedConfig.Java.DriverLibs = filterPaths(cand.SuggestedConfig.Java.DriverLibs)
		}
		if cand.SuggestedConfig.DotNet != nil {
			cand.SuggestedConfig.DotNet.ProviderPaths = filterPaths(cand.SuggestedConfig.DotNet.ProviderPaths)
		}
		if cand.SuggestedConfig.NodeJS != nil && cand.SuggestedConfig.NodeJS.CLIPath != "" && !isPathAllowed(cand.SuggestedConfig.NodeJS.CLIPath) {
			cand.SuggestedConfig.NodeJS.CLIPath = ""
		}
		if cand.Path != "" && !isPathAllowed(cand.Path) {
			continue
		}
		if cand.SuggestedConfig.Path != "" && !isPathAllowed(cand.SuggestedConfig.Path) {
			continue
		}
		if cand.SourceType == "local_db_file" && cand.SourceDetail != "" && !isPathAllowed(cand.SourceDetail) {
			continue
		}
		if cand.URL != "" {
			if parsed := dbmanager.ParseConnectionURL(cand.URL); parsed.Path != "" && !isPathAllowed(parsed.Path) {
				continue
			}
		}
		if cand.PoolLocator != nil && cand.PoolLocator.JDBCURL != "" {
			if parsed := dbmanager.ParseConnectionURL(cand.PoolLocator.JDBCURL); parsed.Path != "" && !isPathAllowed(parsed.Path) {
				continue
			}
		}
		if err := CheckDBConnectionAllowedRoots(runtime, &dbmanager.Connection{ConnectionConfig: cand.SuggestedConfig}, allowedRoots); err != nil {
			continue
		}
		filteredCandidates = append(filteredCandidates, cand)
	}
	res.Candidates = filteredCandidates
}
