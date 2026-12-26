package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"noone/internal/app"
	"noone/internal/dbmanager"
)

type dbListConnectionsArgs struct {
	SiteID string `json:"site_id" jsonschema:"Target site ID"`
}

type dbInspectArgs struct {
	SiteID       string `json:"site_id" jsonschema:"Target site ID"`
	ConnectionID string `json:"connection_id,omitempty" jsonschema:"Saved database connection ID belonging to the site (optional when action is site_connections or discover)"`
	Action       string `json:"action" jsonschema:"Catalog inspection action: databases, schemas, objects, tables, views, columns, indexes, constraints, foreign_keys, triggers, routines, ddl, capabilities, drivers, or site_connections (discover)"`
	Database     string `json:"database,omitempty" jsonschema:"Optional database name override"`
	Schema       string `json:"schema,omitempty" jsonschema:"Optional schema/owner name"`
	Table        string `json:"table,omitempty" jsonschema:"Optional table or view name"`
	NamePattern  string `json:"name_pattern,omitempty" jsonschema:"Optional substring pattern to filter object names"`
	Limit        int    `json:"limit,omitempty" jsonschema:"Optional maximum number of catalog items to return"`
}

type dbQueryArgs struct {
	SiteID       string `json:"site_id" jsonschema:"Target site ID"`
	ConnectionID string `json:"connection_id" jsonschema:"Saved database connection ID belonging to the site"`
	SQL          string `json:"sql,omitempty" jsonschema:"Read-only SQL query to execute"`
	CursorID     string `json:"cursor_id,omitempty" jsonschema:"Optional cursor ID from a previous db_query page"`
	SessionID    string `json:"session_id,omitempty" jsonschema:"Optional stateful database session ID for cursor pagination"`
	MaxRows      int    `json:"max_rows,omitempty" jsonschema:"Optional maximum rows per page (default 200, max 1000)"`
	MaxBytes     int    `json:"max_bytes,omitempty" jsonschema:"Optional JSON byte budget (max 524288)"`
	TimeoutMS    int    `json:"timeout_ms,omitempty" jsonschema:"Optional query timeout in milliseconds (max 30000)"`
}

type dbExecuteArgs struct {
	SiteID       string   `json:"site_id" jsonschema:"Target site ID"`
	ConnectionID string   `json:"connection_id" jsonschema:"Saved database connection ID belonging to the site"`
	SQL          string   `json:"sql,omitempty" jsonschema:"SQL statement or multi-statement script to execute"`
	Statements   []string `json:"statements,omitempty" jsonschema:"Optional explicit list of SQL statements to execute"`
	Atomic       bool     `json:"atomic,omitempty" jsonschema:"When true, execute all statements atomically inside a single transaction"`
	SessionID    string   `json:"session_id,omitempty" jsonschema:"Optional active stateful database session ID"`
	MaxRows      int      `json:"max_rows,omitempty" jsonschema:"Optional maximum rows returned from result sets (default 200, max 1000)"`
	TimeoutMS    int      `json:"timeout_ms,omitempty" jsonschema:"Optional execution timeout in milliseconds (max 30000)"`
}

func (s *Server) databaseTools() []ToolSpec {
	return []ToolSpec{
		newToolSpec(
			"db_list_connections",
			"List saved database connection configurations for a site in plaintext (db.manager plugin; requires per-site db:read authorization).",
			"database",
			app.ScopeDBRead,
			[]string{"database.connections.list", "mcp.db_list_connections"},
			func(ctx context.Context, req *mcp.CallToolRequest, args dbListConnectionsArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "db_list_connections", args.SiteID, "", app.ScopeDBRead); denied != nil {
					return denied, nil, nil
				}
				conns, err := s.app.MCPListDatabaseConnections(ctx, actor, args.SiteID)
				if err != nil {
					return errToolResult(err), nil, nil
				}
				list, err := toAnySliceChecked(conns)
				if err != nil {
					return errToolResult(fmt.Errorf("marshal tool output: %w", err)), nil, nil
				}
				return nil, map[string]any{"connections": list}, nil
			},
		),
		newToolSpec(
			"db_inspect",
			"Inspect database catalog metadata, table schemas, DDL, capabilities, target drivers for a saved site connection (db.manager plugin, transparently supporting borrow_from_pool/pool_locator), or discover target site database pools, decrypted configs, env credentials, and local files via action=site_connections/discover (db.inspector plugin; requires per-site db:read authorization).",
			"database",
			app.ScopeDBRead,
			[]string{"database.inspect", "database.site_inspect", "mcp.db_inspect"},
			func(ctx context.Context, req *mcp.CallToolRequest, args dbInspectArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				roots, denied := s.authorizePluginTool(ctx, actor, "db_inspect", args.SiteID, args.ConnectionID, app.ScopeDBRead)
				if denied != nil {
					return denied, nil, nil
				}
				act := strings.ToLower(strings.TrimSpace(args.Action))
				if act == "site_connections" || act == "discover" {
					res, err := s.app.MCPInspectSiteDatabases(ctx, actor, args.SiteID, roots)
					if err != nil {
						return errToolResult(err), nil, nil
					}
					return okToolResult(res)
				}
				res, err := s.app.MCPInspectDatabase(ctx, actor, args.SiteID, args.ConnectionID, dbmanager.CatalogRequest{
					Action:      args.Action,
					Database:    args.Database,
					Schema:      args.Schema,
					Table:       args.Table,
					NamePattern: args.NamePattern,
					Limit:       args.Limit,
				}, roots)
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return okToolResult(res)
			},
		),
		newToolSpec(
			"db_query",
			"Execute a read-only SQL query or fetch the next cursor page against a saved site database connection (db.manager plugin, transparently supporting borrow_from_pool/pool_locator; rejects write/DDL/side-effect statements; requires per-site db:read authorization).",
			"database",
			app.ScopeDBRead,
			[]string{"database.query", "mcp.db_query"},
			func(ctx context.Context, req *mcp.CallToolRequest, args dbQueryArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				roots, denied := s.authorizePluginTool(ctx, actor, "db_query", args.SiteID, args.ConnectionID, app.ScopeDBRead)
				if denied != nil {
					return denied, nil, nil
				}
				res, err := s.app.MCPQueryDatabase(ctx, actor, args.SiteID, args.ConnectionID, dbmanager.QueryRequest{
					SessionID: args.SessionID,
					SQL:       args.SQL,
					CursorID:  args.CursorID,
					MaxRows:   args.MaxRows,
					MaxBytes:  args.MaxBytes,
					TimeoutMS: args.TimeoutMS,
					ReadOnly:  true,
				}, roots)
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return okToolResult(res)
			},
		),
		newToolSpec(
			"db_execute",
			"Execute write SQL, DDL, stored procedures, or atomic batch scripts against a saved site database connection (db.manager plugin, transparently supporting borrow_from_pool/pool_locator; high-risk; requires per-site db:write authorization).",
			"database",
			app.ScopeDBWrite,
			[]string{"database.exec", "mcp.db_execute"},
			func(ctx context.Context, req *mcp.CallToolRequest, args dbExecuteArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				roots, denied := s.authorizePluginTool(ctx, actor, "db_execute", args.SiteID, args.ConnectionID, app.ScopeDBWrite)
				if denied != nil {
					return denied, nil, nil
				}
				res, err := s.app.MCPExecuteDatabase(ctx, actor, args.SiteID, args.ConnectionID, dbmanager.ExecuteRequest{
					SessionID:  args.SessionID,
					SQL:        args.SQL,
					Statements: args.Statements,
					Atomic:     args.Atomic,
					MaxRows:    args.MaxRows,
					TimeoutMS:  args.TimeoutMS,
				}, roots)
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return okToolResult(res)
			},
		),
	}
}
