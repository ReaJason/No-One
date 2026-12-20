package dbmanager

import (
	"fmt"
	"maps"
	"strconv"
	"strings"
)

func buildNodeConnectionSpec(cfg ConnectionConfig) (*PluginConnectionSpec, error) {
	spec, _ := LookupEngine(cfg.Engine)
	props := make(map[string]string)
	maps.Copy(props, cfg.Properties)

	backend := ""
	cliPath := ""
	if cfg.NodeJS != nil {
		backend = strings.ToLower(strings.TrimSpace(cfg.NodeJS.Backend))
		cliPath = strings.TrimSpace(cfg.NodeJS.CLIPath)
		if cfg.NodeJS.AllowPublicKeyRetrieval {
			props["allowPublicKeyRetrieval"] = "true"
		}
		if cfg.NodeJS.TLSVerify != nil {
			props["tls_verify"] = strconv.FormatBool(*cfg.NodeJS.TLSVerify)
		}
	}
	if backend == "" && len(spec.NodeBackends) > 0 {
		backend = spec.NodeBackends[0]
	}
	if cfg.SSLMode != "" {
		props["ssl_mode"] = cfg.SSLMode
	}
	if cfg.SSLVerify {
		setDefaultProp(props, "tls_verify", "true")
	}
	if cfg.CACertPath != "" {
		props["ca_cert_path"] = cfg.CACertPath
	}
	if cfg.Charset != "" {
		props["charset"] = cfg.Charset
	}

	var libs []string
	if cliPath != "" {
		libs = append(libs, cliPath)
		props["cli_path"] = cliPath
	}

	var after []string
	switch cfg.Engine {
	case EnginePostgreSQL, EngineOpenGauss, EngineGaussDB, EngineKingbase:
		if cfg.Schema != "" {
			after = append(after, "SET search_path TO "+QuoteIdent(FamilyPostgreSQL, cfg.Schema))
		}
		if cfg.QueryTimeoutMS > 0 {
			after = append(after, fmt.Sprintf("SET statement_timeout = %d", cfg.QueryTimeoutMS))
		}
	case EngineSQLite:
		after = append(after, fmt.Sprintf("PRAGMA busy_timeout = %d", cfg.ConnectTimeoutMS))
	}

	database := cfg.Database
	if cfg.Engine == EngineSQLite && cfg.Path != "" {
		database = cfg.Path
	}

	return &PluginConnectionSpec{
		Engine:           cfg.Engine,
		Family:           spec.Family,
		Backend:          backend,
		Driver:           cliPath,
		Libs:             libs,
		Host:             cfg.Host,
		Port:             cfg.Port,
		Database:         database,
		Schema:           cfg.Schema,
		User:             cfg.Username,
		Pass:             cfg.Password,
		Props:            props,
		After:            after,
		ConnectTimeoutMS: cfg.ConnectTimeoutMS,
		QueryTimeoutMS:   cfg.QueryTimeoutMS,
		ReadOnly:         cfg.ReadOnly,
		PreviewBytes:     DefaultPreviewBytes,
	}, nil
}
