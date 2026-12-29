package dbmanager

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
)

const (
	PluginID  = "db.manager"
	PluginVer = "1.0.0"

	DefaultMaxRows           = 200
	MaxRowsLimit             = 1000
	DefaultMaxBytes          = 512 * 1024
	MaxBytesLimit            = 512 * 1024
	MaxUncompressedJSONBytes = 4 * 1024 * 1024
	NonBodyCarrierMaxBytes   = 1800
	NonBodyCarrierFrameLimit = 4096

	DefaultPreviewBytes   = 16 * 1024
	MaxPreviewBytes       = 64 * 1024
	ExportPreviewBytes    = 256 * 1024
	MaxExportPreviewBytes = 512 * 1024

	DefaultConnectTimeoutMS = 10000
	DefaultQueryTimeoutMS   = 15000
	MaxTimeoutMS            = 30000

	MaxSQLBytes      = 2 * 1024 * 1024
	MaxBatchSQLBytes = 4 * 1024 * 1024
)

const (
	EngineMySQL        = "mysql"
	EngineMariaDB      = "mariadb"
	EnginePostgreSQL   = "postgresql"
	EngineOracle       = "oracle"
	EngineDM           = "dm"
	EngineOpenGauss    = "opengauss"
	EngineGaussDB      = "gaussdb"
	EngineGaussDBMySQL = "gaussdb_mysql"
	EngineSQLite       = "sqlite"
	EngineKingbase     = "kingbase"
	EngineSQLServer    = "sqlserver"
	EngineGeneric      = "generic"
)

const (
	FamilyMySQL      = "mysql"
	FamilyPostgreSQL = "postgresql"
	FamilyOracle     = "oracle"
	FamilySQLite     = "sqlite"
	FamilySQLServer  = "sqlserver"
)

type OracleConnectionOptions struct {
	AddressMode string `json:"address_mode,omitempty"` // service | sid
	LoginMode   string `json:"login_mode,omitempty"`   // normal | sysdba | sysoper
}

type PoolLocator struct {
	SourceType   string `json:"source_type,omitempty"`
	ContextLabel string `json:"context_label,omitempty"`
	BeanName     string `json:"bean_name,omitempty"`
	PoolClass    string `json:"pool_class,omitempty"`
	JDBCURL      string `json:"jdbc_url,omitempty"`
	DriverClass  string `json:"driver_class,omitempty"`
	IdentityHash string `json:"identity_hash,omitempty"`
}

func (p PoolLocator) Normalized() PoolLocator {
	return PoolLocator{
		SourceType:   strings.TrimSpace(p.SourceType),
		ContextLabel: strings.TrimSpace(p.ContextLabel),
		BeanName:     strings.TrimSpace(p.BeanName),
		PoolClass:    strings.TrimSpace(p.PoolClass),
		JDBCURL:      strings.TrimSpace(p.JDBCURL),
		DriverClass:  strings.TrimSpace(p.DriverClass),
		IdentityHash: strings.TrimSpace(p.IdentityHash),
	}
}

func (p PoolLocator) HasIdentifyingFields() bool {
	return strings.TrimSpace(p.BeanName) != "" ||
		strings.TrimSpace(p.JDBCURL) != "" ||
		strings.TrimSpace(p.PoolClass) != "" ||
		strings.TrimSpace(p.IdentityHash) != "" ||
		strings.TrimSpace(p.ContextLabel) != ""
}

type JavaConnectionOptions struct {
	DriverClass       string       `json:"driver_class,omitempty"`
	DriverLibs        []string     `json:"driver_libs,omitempty"`
	OracleLoginMode   string       `json:"oracle_login_mode,omitempty"`   // deprecated: use Oracle.LoginMode
	OracleAddressMode string       `json:"oracle_address_mode,omitempty"` // deprecated: use Oracle.AddressMode
	BorrowFromPool    bool         `json:"borrow_from_pool,omitempty"`
	PoolLocator       *PoolLocator `json:"pool_locator,omitempty"`
}

type PHPConnectionOptions struct {
	BackendOrder []string `json:"backend_order,omitempty"`
	ODBCDSN      string   `json:"odbc_dsn,omitempty"`
	ODBCDriver   string   `json:"odbc_driver,omitempty"`
}

type DotNetConnectionOptions struct {
	Provider      string   `json:"provider,omitempty"`
	ProviderPaths []string `json:"provider_paths,omitempty"`
}

type NodeJSConnectionOptions struct {
	Backend                 string   `json:"backend,omitempty"`
	CLIPath                 string   `json:"cli_path,omitempty"`
	CLIArgs                 []string `json:"cli_args,omitempty"`
	AllowPublicKeyRetrieval bool     `json:"allow_public_key_retrieval,omitempty"`
	TLSVerify               *bool    `json:"tls_verify,omitempty"`
}

type ASPConnectionOptions struct {
	Provider                 string `json:"provider,omitempty"`
	ConnectionStringOverride string `json:"connection_string_override,omitempty"`
	CommandTimeoutSec        int    `json:"command_timeout_sec,omitempty"`
}

type ConnectionConfig struct {
	Name                     string                   `json:"name"`
	Engine                   string                   `json:"engine"`
	DialectFamily            string                   `json:"dialect_family,omitempty"`
	Host                     string                   `json:"host,omitempty"`
	Port                     int                      `json:"port,omitempty"`
	Path                     string                   `json:"path,omitempty"`
	Database                 string                   `json:"database,omitempty"`
	Schema                   string                   `json:"schema,omitempty"`
	Username                 string                   `json:"username,omitempty"`
	Password                 string                   `json:"password,omitempty"`
	Charset                  string                   `json:"charset,omitempty"`
	SSLMode                  string                   `json:"ssl_mode,omitempty"`
	SSLVerify                bool                     `json:"ssl_verify,omitempty"`
	CACertPath               string                   `json:"ca_cert_path,omitempty"`
	ConnectTimeoutMS         int                      `json:"connect_timeout_ms,omitempty"`
	QueryTimeoutMS           int                      `json:"query_timeout_ms,omitempty"`
	ReadOnly                 bool                     `json:"read_only,omitempty"`
	URLOverride              string                   `json:"url_override,omitempty"`
	ConnectionStringOverride string                   `json:"connection_string_override,omitempty"`
	Properties               map[string]string        `json:"properties,omitempty"`
	Oracle                   *OracleConnectionOptions `json:"oracle,omitempty"`
	Java                     *JavaConnectionOptions   `json:"java,omitempty"`
	PHP                      *PHPConnectionOptions    `json:"php,omitempty"`
	DotNet                   *DotNetConnectionOptions `json:"dotnet,omitempty"`
	NodeJS                   *NodeJSConnectionOptions `json:"nodejs,omitempty"`
	ASP                      *ASPConnectionOptions    `json:"asp,omitempty"`
	Notes                    string                   `json:"notes,omitempty"`
}

type Connection struct {
	ID     string `json:"id"`
	SiteID string `json:"site_id"`
	ConnectionConfig
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

func (c ConnectionConfig) EffectiveOracleOptions() (addressMode, loginMode string) {
	if c.Oracle != nil {
		addressMode = strings.ToLower(strings.TrimSpace(c.Oracle.AddressMode))
		loginMode = strings.ToLower(strings.TrimSpace(c.Oracle.LoginMode))
	}
	if c.Java != nil {
		if addressMode == "" {
			addressMode = strings.ToLower(strings.TrimSpace(c.Java.OracleAddressMode))
		}
		if loginMode == "" {
			loginMode = strings.ToLower(strings.TrimSpace(c.Java.OracleLoginMode))
		}
	}
	return addressMode, loginMode
}

func (c ConnectionConfig) EffectiveDialectFamily() string {
	return ResolveDialectFamily(c, "", nil)
}

func (c ConnectionConfig) Normalized() ConnectionConfig {
	out := c
	out.Name = strings.TrimSpace(out.Name)
	out.Engine = NormalizeEngineID(out.Engine)
	out.DialectFamily = strings.ToLower(strings.TrimSpace(out.DialectFamily))
	out.Host = strings.TrimSpace(out.Host)
	out.Path = strings.TrimSpace(out.Path)
	out.Database = strings.TrimSpace(out.Database)
	out.Schema = strings.TrimSpace(out.Schema)
	out.Username = strings.TrimSpace(out.Username)
	out.Charset = strings.TrimSpace(out.Charset)
	out.SSLMode = strings.TrimSpace(out.SSLMode)
	out.CACertPath = strings.TrimSpace(out.CACertPath)
	out.URLOverride = strings.TrimSpace(out.URLOverride)
	out.ConnectionStringOverride = strings.TrimSpace(out.ConnectionStringOverride)
	if out.Port == 0 {
		if spec, ok := LookupEngine(out.Engine); ok && spec.DefaultPort > 0 {
			out.Port = spec.DefaultPort
		}
	}
	if out.ConnectTimeoutMS <= 0 {
		out.ConnectTimeoutMS = DefaultConnectTimeoutMS
	}
	if out.ConnectTimeoutMS > MaxTimeoutMS {
		out.ConnectTimeoutMS = MaxTimeoutMS
	}
	if out.QueryTimeoutMS <= 0 {
		out.QueryTimeoutMS = DefaultQueryTimeoutMS
	}
	if out.QueryTimeoutMS > MaxTimeoutMS {
		out.QueryTimeoutMS = MaxTimeoutMS
	}
	if out.Engine == EngineSQLite && out.Path == "" && out.Database != "" {
		out.Path = out.Database
	}
	if out.Engine == EngineSQLite && out.Database == "" && out.Path != "" {
		out.Database = out.Path
	}
	addrMode, loginMode := out.EffectiveOracleOptions()
	if addrMode != "" || loginMode != "" {
		out.Oracle = &OracleConnectionOptions{
			AddressMode: addrMode,
			LoginMode:   loginMode,
		}
	}
	if out.Java != nil {
		javaCopy := *out.Java
		javaCopy.DriverClass = strings.TrimSpace(javaCopy.DriverClass)
		javaCopy.OracleLoginMode = ""
		javaCopy.OracleAddressMode = ""
		if javaCopy.PoolLocator != nil {
			loc := javaCopy.PoolLocator.Normalized()
			javaCopy.PoolLocator = &loc
		}
		if javaCopy.DriverClass == "" && len(javaCopy.DriverLibs) == 0 && !javaCopy.BorrowFromPool && javaCopy.PoolLocator == nil {
			out.Java = nil
		} else {
			out.Java = &javaCopy
		}
	}
	if out.NodeJS != nil && len(out.NodeJS.CLIArgs) > 0 {
		cp := *out.NodeJS
		cleaned := make([]string, 0, len(cp.CLIArgs))
		for _, arg := range cp.CLIArgs {
			if trimmed := strings.TrimSpace(arg); trimmed != "" {
				cleaned = append(cleaned, trimmed)
			}
		}
		cp.CLIArgs = cleaned
		out.NodeJS = &cp
	}
	return out
}

func (c ConnectionConfig) ConfigHash() string {
	raw, _ := json.Marshal(c.Normalized())
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:8])
}

func (c ConnectionConfig) Validate() error {
	norm := c.Normalized()
	if norm.Name == "" {
		return NewError(CodeInvalidArgument, "connection name is required")
	}
	if len(norm.Name) > 128 {
		return NewError(CodeInvalidArgument, "connection name exceeds 128 characters")
	}
	if _, ok := LookupEngine(norm.Engine); !ok {
		return NewError(CodeInvalidArgument, "unsupported database engine: "+norm.Engine)
	}
	if norm.DialectFamily != "" && !IsValidDialectFamily(norm.DialectFamily) {
		return NewError(CodeInvalidArgument, "unsupported dialect_family: "+norm.DialectFamily)
	}
	if norm.Port < 0 || norm.Port > 65535 {
		return NewError(CodeInvalidArgument, "port must be between 0 and 65535")
	}
	if err := ValidateSSLModeForEngine(norm.Engine, norm.SSLMode); err != nil {
		return err
	}
	borrowFromPool := norm.Java != nil && norm.Java.BorrowFromPool
	if borrowFromPool {
		hasLocator := norm.Java.PoolLocator != nil && norm.Java.PoolLocator.HasIdentifyingFields()
		if !hasLocator && norm.URLOverride == "" {
			return NewError(CodeInvalidArgument, "borrow_from_pool requires pool_locator or url_override")
		}
	} else {
		switch norm.Engine {
		case EngineSQLite:
			if norm.Path == "" && norm.Database == "" && norm.URLOverride == "" && norm.ConnectionStringOverride == "" {
				return NewError(CodeInvalidArgument, "sqlite connection requires path, database, or url_override")
			}
		case EngineGeneric:
			if norm.URLOverride == "" && norm.ConnectionStringOverride == "" && norm.Host == "" && norm.Path == "" &&
				(norm.ASP == nil || strings.TrimSpace(norm.ASP.ConnectionStringOverride) == "") &&
				(norm.PHP == nil || strings.TrimSpace(norm.PHP.ODBCDSN) == "") {
				return NewError(CodeInvalidArgument, "generic connection requires url_override, connection_string_override, host, or path")
			}
		default:
			if norm.Host == "" && norm.URLOverride == "" && norm.ConnectionStringOverride == "" &&
				(norm.ASP == nil || strings.TrimSpace(norm.ASP.ConnectionStringOverride) == "") &&
				(norm.PHP == nil || strings.TrimSpace(norm.PHP.ODBCDSN) == "") {
				return NewError(CodeInvalidArgument, "host or url_override/connection_string_override is required")
			}
		}
	}
	if norm.Oracle != nil {
		switch norm.Oracle.LoginMode {
		case "", "normal", "sysdba", "sysoper":
		default:
			return NewError(CodeInvalidArgument, "oracle.login_mode must be normal, sysdba, or sysoper")
		}
		switch norm.Oracle.AddressMode {
		case "", "service", "sid":
		default:
			return NewError(CodeInvalidArgument, "oracle.address_mode must be service or sid")
		}
	}
	if norm.NodeJS != nil {
		switch strings.ToLower(strings.TrimSpace(norm.NodeJS.Backend)) {
		case "", "mysql_wire", "pg_wire", "node_sqlite", "sqlite_cli", "cli":
		default:
			return NewError(CodeInvalidArgument, "nodejs.backend must be mysql_wire, pg_wire, node_sqlite, sqlite_cli, or cli")
		}
	}
	if norm.ASP != nil && norm.ASP.CommandTimeoutSec < 0 {
		return NewError(CodeInvalidArgument, "asp.command_timeout_sec must be non-negative")
	}
	return nil
}

type PluginConnectionSpec struct {
	Engine           string            `json:"engine"`
	Family           string            `json:"family"`
	Backend          string            `json:"backend,omitempty"`
	URL              string            `json:"url,omitempty"`
	DSN              string            `json:"dsn,omitempty"`
	ConnStr          string            `json:"connstr,omitempty"`
	Driver           string            `json:"driver,omitempty"`
	DriverExplicit   bool              `json:"driver_explicit,omitempty"`
	Libs             []string          `json:"libs,omitempty"`
	Host             string            `json:"host,omitempty"`
	Port             int               `json:"port,omitempty"`
	Database         string            `json:"database,omitempty"`
	Schema           string            `json:"schema,omitempty"`
	User             string            `json:"user,omitempty"`
	Pass             string            `json:"pass,omitempty"`
	Props            map[string]string `json:"props,omitempty"`
	After            []string          `json:"after,omitempty"`
	ConnectTimeoutMS int               `json:"connect_timeout_ms,omitempty"`
	QueryTimeoutMS   int               `json:"query_timeout_ms,omitempty"`
	ReadOnly         bool              `json:"read_only,omitempty"`
	PreviewBytes     int               `json:"preview_bytes,omitempty"`
	BorrowFromPool   bool              `json:"borrow_from_pool,omitempty"`
	PoolSourceType   string            `json:"pool_source_type,omitempty"`
	PoolContextLabel string            `json:"pool_context_label,omitempty"`
	PoolBeanName     string            `json:"pool_bean_name,omitempty"`
	PoolClass        string            `json:"pool_class,omitempty"`
	PoolJDBCURL      string            `json:"pool_jdbc_url,omitempty"`
	PoolIdentityHash string            `json:"pool_identity_hash,omitempty"`
}

func (s *PluginConnectionSpec) ToMap() map[string]any {
	m := map[string]any{
		"engine":             s.Engine,
		"family":             s.Family,
		"connect_timeout_ms": s.ConnectTimeoutMS,
		"query_timeout_ms":   s.QueryTimeoutMS,
		"read_only":          s.ReadOnly,
	}
	if s.Backend != "" {
		m["backend"] = s.Backend
	}
	if s.URL != "" {
		m["url"] = s.URL
	}
	if s.DSN != "" {
		m["dsn"] = s.DSN
	}
	if s.ConnStr != "" {
		m["connstr"] = s.ConnStr
	}
	if s.Driver != "" {
		m["driver"] = s.Driver
		m["driver_explicit"] = s.DriverExplicit
	}
	if len(s.Libs) > 0 {
		libs := make([]any, len(s.Libs))
		for i, v := range s.Libs {
			libs[i] = v
		}
		m["libs"] = libs
	}
	if s.Host != "" {
		m["host"] = s.Host
	}
	if s.Port > 0 {
		m["port"] = s.Port
	}
	if s.Database != "" {
		m["database"] = s.Database
	}
	if s.Schema != "" {
		m["schema"] = s.Schema
	}
	if s.User != "" {
		m["user"] = s.User
	}
	if s.Pass != "" {
		m["pass"] = s.Pass
	}
	if len(s.Props) > 0 {
		props := make(map[string]any, len(s.Props))
		for k, v := range s.Props {
			props[k] = v
		}
		m["props"] = props
	}
	if len(s.After) > 0 {
		after := make([]any, len(s.After))
		for i, v := range s.After {
			after[i] = v
		}
		m["after"] = after
	}
	if s.PreviewBytes > 0 {
		m["preview_bytes"] = s.PreviewBytes
	}
	if s.BorrowFromPool {
		m["borrow_from_pool"] = true
		locator := map[string]any{}
		if s.PoolSourceType != "" {
			locator["source_type"] = s.PoolSourceType
		}
		if s.PoolContextLabel != "" {
			locator["context_label"] = s.PoolContextLabel
		}
		if s.PoolBeanName != "" {
			locator["bean_name"] = s.PoolBeanName
		}
		if s.PoolClass != "" {
			locator["pool_class"] = s.PoolClass
		}
		if s.PoolJDBCURL != "" {
			locator["jdbc_url"] = s.PoolJDBCURL
		}
		if s.Driver != "" {
			locator["driver_class"] = s.Driver
		}
		if s.PoolIdentityHash != "" {
			locator["identity_hash"] = s.PoolIdentityHash
		}
		if len(locator) > 0 {
			m["pool_locator"] = locator
		}
	}
	return m
}

type BindParam struct {
	Kind  string `json:"k"`
	Value any    `json:"v"`
}

type ServerInfo struct {
	Product       string `json:"product,omitempty"`
	Version       string `json:"version,omitempty"`
	Driver        string `json:"driver,omitempty"`
	DriverVersion string `json:"driver_version,omitempty"`
	Backend       string `json:"backend,omitempty"`
	QuoteString   string `json:"quote_string,omitempty"`
}

type OpenSessionOptions struct {
	Database string `json:"database,omitempty"`
	Schema   string `json:"schema,omitempty"`
}

type SessionState struct {
	SessionID        string `json:"session_id,omitempty"`
	Mode             string `json:"mode,omitempty"`        // stateful | stateless
	Transaction      string `json:"transaction,omitempty"` // none | active | failed
	ReadOnly         bool   `json:"read_only,omitempty"`
	BorrowedFromPool bool   `json:"borrowed_from_pool,omitempty"`
	Database         string `json:"database,omitempty"`
	Schema           string `json:"schema,omitempty"`
}

type Capabilities struct {
	TransactionsInteractive bool `json:"transactions_interactive"`
	TransactionsBatch       bool `json:"transactions_batch"`
	Cursors                 bool `json:"cursors"`
	Cancel                  bool `json:"cancel"`
	DDLExtract              bool `json:"ddl_extract"`
	BinaryCells             bool `json:"binary_cells"`
	ReadOnlySession         bool `json:"read_only_session"`
	StructuredMutate        bool `json:"structured_mutate"`
	MetaFallback            bool `json:"meta_fallback"`
}

type ColumnMeta struct {
	Name          string `json:"name"`
	Label         string `json:"label"`
	Kind          string `json:"kind"`
	NativeType    string `json:"native_type,omitempty"`
	Precision     int    `json:"precision,omitempty"`
	Scale         int    `json:"scale,omitempty"`
	Nullable      bool   `json:"nullable"`
	AutoIncrement bool   `json:"auto_increment,omitempty"`
	PrimaryKey    bool   `json:"primary_key,omitempty"`
	DefaultValue  string `json:"default_value,omitempty"`
	Comment       string `json:"comment,omitempty"`
	Schema        string `json:"schema,omitempty"`
	Table         string `json:"table,omitempty"`
}

type BinaryCell struct {
	Base64    string `json:"$bin"`
	Size      int64  `json:"size"`
	Truncated bool   `json:"truncated"`
}

type BackendInfo struct {
	Name      string   `json:"name"`
	Backend   string   `json:"backend,omitempty"`
	Available bool     `json:"available"`
	Version   string   `json:"version,omitempty"`
	Engines   []string `json:"engines,omitempty"`
	Detail    string   `json:"detail,omitempty"`
	Reason    string   `json:"reason,omitempty"`
}

type StatementResult struct {
	Index           int          `json:"index"`
	SQL             string       `json:"sql,omitempty"`
	Kind            string       `json:"kind"`
	Columns         []ColumnMeta `json:"columns,omitempty"`
	Rows            [][]any      `json:"rows,omitempty"`
	RowCount        int          `json:"row_count"`
	AffectedRows    int64        `json:"affected_rows"`
	HasMore         bool         `json:"has_more,omitempty"`
	Truncated       bool         `json:"truncated,omitempty"`
	BudgetExhausted bool         `json:"budget_exhausted,omitempty"`
	ElapsedMS       int64        `json:"elapsed_ms"`
	ErrorCode       string       `json:"error_code,omitempty"`
	ErrorMessage    string       `json:"error_message,omitempty"`
	SQLState        string       `json:"sql_state,omitempty"`
	VendorCode      string       `json:"vendor_code,omitempty"`
	Warnings        []string     `json:"warnings,omitempty"`
}

type QueryResult struct {
	Kind            string            `json:"kind"` // rows | update | batch | drivers | hello | ok | meta | raw_text
	Server          *ServerInfo       `json:"server,omitempty"`
	Session         *SessionState     `json:"session,omitempty"`
	Columns         []ColumnMeta      `json:"columns,omitempty"`
	Rows            [][]any           `json:"rows,omitempty"`
	RowCount        int               `json:"row_count"`
	AffectedRows    int64             `json:"affected_rows"`
	HasMore         bool              `json:"has_more,omitempty"`
	CursorID        string            `json:"cursor_id,omitempty"`
	Truncated       bool              `json:"truncated,omitempty"`
	BudgetExhausted bool              `json:"budget_exhausted,omitempty"`
	ElapsedMS       int64             `json:"elapsed_ms"`
	Warnings        []string          `json:"warnings,omitempty"`
	Capabilities    *Capabilities     `json:"capabilities,omitempty"`
	Results         []StatementResult `json:"results,omitempty"`
	Backends        []BackendInfo     `json:"backends,omitempty"`
	RawText         string            `json:"raw_text,omitempty"`
	HistoryID       string            `json:"history_id,omitempty"`
	SessionID       string            `json:"session_id,omitempty"`
	Mode            string            `json:"mode,omitempty"`
}

type SessionResult struct {
	OK              bool          `json:"ok"`
	Mode            string        `json:"mode"`
	SessionID       string        `json:"session_id,omitempty"`
	LatencyMS       int64         `json:"latency_ms"`
	ElapsedMS       int64         `json:"elapsed_ms"`
	Flavor          string        `json:"flavor,omitempty"`
	Server          *ServerInfo   `json:"server,omitempty"`
	Session         *SessionState `json:"session,omitempty"`
	Capabilities    Capabilities  `json:"capabilities"`
	Backends        []BackendInfo `json:"backends,omitempty"`
	MissingBackends []string      `json:"missing_backends,omitempty"`
	Warnings        []string      `json:"warnings,omitempty"`
}

type DriverJarInfo struct {
	Path            string         `json:"path"`
	Size            int64          `json:"size"`
	ManifestVersion string         `json:"manifest_version,omitempty"`
	Services        []string       `json:"services,omitempty"`
	ClassMajors     map[string]int `json:"class_majors,omitempty"`
	Compatible      bool           `json:"compatible"`
	Errors          []string       `json:"errors,omitempty"`
}

type DriverCandidateInfo struct {
	Driver     string `json:"driver"`
	Name       string `json:"name,omitempty"`
	Backend    string `json:"backend,omitempty"`
	Version    string `json:"version,omitempty"`
	Loaded     bool   `json:"loaded"`
	Source     string `json:"source,omitempty"`
	Compatible bool   `json:"compatible"`
	Error      string `json:"error,omitempty"`
	Notes      string `json:"notes,omitempty"`
}

type DriverRuntimeInfo struct {
	Language   string `json:"language"`
	Version    string `json:"version,omitempty"`
	ClassMajor int    `json:"class_major,omitempty"`
	Bits       int    `json:"bits,omitempty"`
}

type InspectionResult struct {
	Runtime     DriverRuntimeInfo     `json:"runtime"`
	Engine      string                `json:"engine,omitempty"`
	Jars        []DriverJarInfo       `json:"jars,omitempty"`
	Candidates  []DriverCandidateInfo `json:"candidates,omitempty"`
	Backends    []BackendInfo         `json:"backends,omitempty"`
	ProcessBits int                   `json:"process_bits,omitempty"`
	Warnings    []string              `json:"warnings,omitempty"`
}

type CatalogItem struct {
	Name        string `json:"name"`
	Type        string `json:"type"` // database | schema | table | view | routine | trigger
	Schema      string `json:"schema,omitempty"`
	Database    string `json:"database,omitempty"`
	Engine      string `json:"engine,omitempty"`
	RowCount    *int64 `json:"row_count,omitempty"`
	RowEstimate *int64 `json:"row_estimate,omitempty"`
	Comment     string `json:"comment,omitempty"`
	Definition  string `json:"definition,omitempty"`
}

type IndexMeta struct {
	Name       string   `json:"name"`
	Columns    []string `json:"columns"`
	Unique     bool     `json:"unique"`
	Primary    bool     `json:"primary,omitempty"`
	Type       string   `json:"type,omitempty"`
	DDL        string   `json:"ddl,omitempty"`
	Definition string   `json:"definition,omitempty"`
}

type ConstraintMeta struct {
	Name       string   `json:"name"`
	Type       string   `json:"type"` // PRIMARY KEY | UNIQUE | FOREIGN KEY | CHECK
	Columns    []string `json:"columns,omitempty"`
	Definition string   `json:"definition,omitempty"`
	RefSchema  string   `json:"ref_schema,omitempty"`
	RefTable   string   `json:"ref_table,omitempty"`
	RefColumns []string `json:"ref_columns,omitempty"`
	OnUpdate   string   `json:"on_update,omitempty"`
	OnDelete   string   `json:"on_delete,omitempty"`
}

type TriggerMeta struct {
	Name       string `json:"name"`
	Timing     string `json:"timing,omitempty"`
	Event      string `json:"event,omitempty"`
	Definition string `json:"definition,omitempty"`
}

type RoutineMeta struct {
	Name       string `json:"name"`
	Type       string `json:"type,omitempty"`
	Schema     string `json:"schema,omitempty"`
	ReturnType string `json:"return_type,omitempty"`
	Definition string `json:"definition,omitempty"`
}

type CatalogRequest struct {
	SessionID   string         `json:"session_id,omitempty"`
	Action      string         `json:"action"`
	Database    string         `json:"database,omitempty"`
	Schema      string         `json:"schema,omitempty"`
	Table       string         `json:"table,omitempty"`
	NamePattern string         `json:"name_pattern,omitempty"`
	Limit       int            `json:"limit,omitempty"`
	Refresh     bool           `json:"refresh,omitempty"`
	Params      map[string]any `json:"params,omitempty"`
}

type CatalogResult struct {
	Action       string            `json:"action"`
	Database     string            `json:"database,omitempty"`
	Schema       string            `json:"schema,omitempty"`
	Table        string            `json:"table,omitempty"`
	Flavor       string            `json:"flavor,omitempty"`
	Items        []CatalogItem     `json:"items,omitempty"`
	Databases    []string          `json:"databases,omitempty"`
	Schemas      []string          `json:"schemas,omitempty"`
	Objects      []CatalogItem     `json:"objects,omitempty"`
	Tables       []CatalogItem     `json:"tables,omitempty"`
	Views        []CatalogItem     `json:"views,omitempty"`
	Columns      []ColumnMeta      `json:"columns,omitempty"`
	Indexes      []IndexMeta       `json:"indexes,omitempty"`
	Constraints  []ConstraintMeta  `json:"constraints,omitempty"`
	ForeignKeys  []ConstraintMeta  `json:"foreign_keys,omitempty"`
	Triggers     []TriggerMeta     `json:"triggers,omitempty"`
	Routines     []RoutineMeta     `json:"routines,omitempty"`
	DDL          string            `json:"ddl,omitempty"`
	Capabilities *Capabilities     `json:"capabilities,omitempty"`
	Server       *ServerInfo       `json:"server,omitempty"`
	Drivers      *InspectionResult `json:"drivers,omitempty"`
	Source       string            `json:"source,omitempty"` // sql | meta_fallback | cache
	Cached       bool              `json:"cached,omitempty"`
	Warnings     []string          `json:"warnings,omitempty"`
}

type MutateOperation struct {
	Op          string            `json:"op"` // insert | update | delete
	Schema      string            `json:"schema,omitempty"`
	Table       string            `json:"table,omitempty"`
	Keys        map[string]any    `json:"keys,omitempty"`
	Values      map[string]any    `json:"values,omitempty"`
	ColumnTypes map[string]string `json:"column_types,omitempty"`
}

type MutateRequest struct {
	SessionID  string            `json:"session_id,omitempty"`
	Database   string            `json:"database,omitempty"`
	Schema     string            `json:"schema,omitempty"`
	Table      string            `json:"table"`
	Operations []MutateOperation `json:"operations"`
	TimeoutMS  int               `json:"timeout_ms,omitempty"`
	PreviewSQL bool              `json:"preview_sql,omitempty"`
}

type MutateResult struct {
	OK           bool              `json:"ok"`
	AffectedRows int64             `json:"affected_rows"`
	Applied      int               `json:"applied"`
	FailedIndex  *int              `json:"failed_index,omitempty"`
	ErrorCode    string            `json:"error_code,omitempty"`
	ErrorMessage string            `json:"error_message,omitempty"`
	SQLState     string            `json:"sql_state,omitempty"`
	VendorCode   string            `json:"vendor_code,omitempty"`
	ElapsedMS    int64             `json:"elapsed_ms"`
	PreviewSQL   []string          `json:"preview_sql,omitempty"`
	Results      []StatementResult `json:"results,omitempty"`
}

type QueryRequest struct {
	SessionID    string      `json:"session_id,omitempty"`
	Database     string      `json:"database,omitempty"`
	Schema       string      `json:"schema,omitempty"`
	SQL          string      `json:"sql,omitempty"`
	Params       []BindParam `json:"params,omitempty"`
	CursorID     string      `json:"cursor_id,omitempty"`
	MaxRows      int         `json:"max_rows,omitempty"`
	MaxBytes     int         `json:"max_bytes,omitempty"`
	PreviewBytes int         `json:"preview_bytes,omitempty"`
	TimeoutMS    int         `json:"timeout_ms,omitempty"`
	ReadOnly     bool        `json:"read_only,omitempty"`
	SkipHistory  bool        `json:"skip_history,omitempty"`
}

type ExecuteRequest struct {
	SessionID    string   `json:"session_id,omitempty"`
	Database     string   `json:"database,omitempty"`
	Schema       string   `json:"schema,omitempty"`
	SQL          string   `json:"sql,omitempty"`
	Statements   []string `json:"statements,omitempty"`
	Atomic       bool     `json:"atomic,omitempty"`
	MaxRows      int      `json:"max_rows,omitempty"`
	MaxBytes     int      `json:"max_bytes,omitempty"`
	PreviewBytes int      `json:"preview_bytes,omitempty"`
	TimeoutMS    int      `json:"timeout_ms,omitempty"`
}

type FetchRequest struct {
	SessionID    string `json:"session_id,omitempty"`
	CursorID     string `json:"cursor_id"`
	MaxRows      int    `json:"max_rows,omitempty"`
	MaxBytes     int    `json:"max_bytes,omitempty"`
	PreviewBytes int    `json:"preview_bytes,omitempty"`
	TimeoutMS    int    `json:"timeout_ms,omitempty"`
}

type TransactionRequest struct {
	SessionID string `json:"session_id"`
	Op        string `json:"op"` // begin | commit | rollback
	ReadOnly  bool   `json:"read_only,omitempty"`
}

type ExportTableRef struct {
	Database  string   `json:"database,omitempty"`
	Schema    string   `json:"schema,omitempty"`
	Table     string   `json:"table,omitempty"`
	OrderCols []string `json:"order_cols,omitempty"`
	Where     string   `json:"where,omitempty"`
}

type ExportOptions struct {
	IncludeHeader  *bool    `json:"include_header,omitempty"`
	IncludeBOM     bool     `json:"include_bom,omitempty"`
	BOM            bool     `json:"bom,omitempty"`
	Delimiter      string   `json:"delimiter,omitempty"`
	LineEnding     string   `json:"line_ending,omitempty"`
	NullMarker     string   `json:"null_marker,omitempty"`
	MultiRowInsert bool     `json:"multi_row_insert,omitempty"`
	BatchSize      int      `json:"batch_size,omitempty"`
	MaxRows        int64    `json:"max_rows,omitempty"`
	PageSize       int      `json:"page_size,omitempty"`
	PreviewBytes   int      `json:"preview_bytes,omitempty"`
	OrderBy        []string `json:"order_by,omitempty"`
	SessionID      string   `json:"session_id,omitempty"`
	CursorID       string   `json:"cursor_id,omitempty"`
}

type StartExportRequest struct {
	ConnectionID string          `json:"connection_id"`
	Format       string          `json:"format"` // csv | json | jsonl | sql | ddl
	SessionID    string          `json:"session_id,omitempty"`
	SourceSQL    string          `json:"source_sql,omitempty"`
	Database     string          `json:"database,omitempty"`
	Schema       string          `json:"schema,omitempty"`
	Table        string          `json:"table,omitempty"`
	TableRef     *ExportTableRef `json:"table_ref,omitempty"`
	Options      *ExportOptions  `json:"options,omitempty"`
}

type ExportJob struct {
	ID             string          `json:"id"`
	SiteID         string          `json:"site_id"`
	ConnectionID   string          `json:"connection_id,omitempty"`
	ConnectionName string          `json:"connection_name,omitempty"`
	Engine         string          `json:"engine,omitempty"`
	Format         string          `json:"format"`
	SourceSQL      string          `json:"source_sql,omitempty"`
	TableRef       *ExportTableRef `json:"table_ref,omitempty"`
	Options        *ExportOptions  `json:"options,omitempty"`
	Status         string          `json:"status"` // queued | running | succeeded | failed | cancelled
	RowsWritten    int64           `json:"rows_written"`
	BytesWritten   int64           `json:"bytes_written"`
	TruncatedCells int64           `json:"truncated_cells"`
	ArtifactPath   string          `json:"artifact_path,omitempty"`
	FileName       string          `json:"file_name,omitempty"`
	ErrorCode      string          `json:"error_code,omitempty"`
	ErrorMessage   string          `json:"error_message,omitempty"`
	CreatedAt      string          `json:"created_at"`
	UpdatedAt      string          `json:"updated_at"`
	FinishedAt     *string         `json:"finished_at,omitempty"`
}
