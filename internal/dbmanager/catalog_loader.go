package dbmanager

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"noone/internal/comm/envelope"
)

// ==================== Catalog & Drivers ====================

func (m *Manager) InspectDrivers(ctx context.Context, siteCtx *SiteContext, engine string, libs []string) (*InspectionResult, error) {
	decoded, _, err := m.invokePlugin(ctx, siteCtx, ActionParams{
		Action: "drivers",
		ConnSpec: &PluginConnectionSpec{
			Engine: engine,
			Family: FamilyForEngine(engine),
			Libs:   libs,
		},
		Libs:      libs,
		TimeoutMS: 15000,
	}, true, nil)
	if err != nil {
		return nil, err
	}
	if decoded.Inspection != nil {
		insp := decoded.Inspection
		if insp.Engine == "" {
			insp.Engine = engine
		}
		if insp.Runtime.Language == "" {
			insp.Runtime.Language = siteCtx.Runtime
		}
		normalizeBackends(insp.Backends)
		for i := range insp.Candidates {
			if insp.Candidates[i].Driver == "" {
				if insp.Candidates[i].Name != "" {
					insp.Candidates[i].Driver = insp.Candidates[i].Name
				} else if insp.Candidates[i].Backend != "" {
					insp.Candidates[i].Driver = insp.Candidates[i].Backend
				}
			}
			if insp.Candidates[i].Name == "" {
				insp.Candidates[i].Name = insp.Candidates[i].Driver
			}
			if insp.Candidates[i].Backend == "" {
				insp.Candidates[i].Backend = insp.Candidates[i].Driver
			}
			if insp.Candidates[i].Notes == "" && insp.Candidates[i].Error != "" {
				insp.Candidates[i].Notes = insp.Candidates[i].Error
			} else if insp.Candidates[i].Error == "" && insp.Candidates[i].Notes != "" {
				insp.Candidates[i].Error = insp.Candidates[i].Notes
			}
		}
		return insp, nil
	}
	backends := decoded.Result.Backends
	normalizeBackends(backends)
	return &InspectionResult{
		Runtime:  DriverRuntimeInfo{Language: siteCtx.Runtime},
		Engine:   engine,
		Backends: backends,
		Warnings: decoded.Result.Warnings,
	}, nil
}

func (m *Manager) LoadCatalog(ctx context.Context, siteCtx *SiteContext, conn *Connection, req CatalogRequest) (*CatalogResult, error) {
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if action == "" {
		action = "objects"
	}
	normalizeCatalogRequestParams(&req)

	if res, handled, err := m.loadCatalogSpecialAction(ctx, siteCtx, conn, action); handled {
		return res, err
	}

	sess := m.getSession(req.SessionID)
	family, flavor, resolvedFamily := m.resolveConnectionFamily(conn, sess)
	var epID [envelope.EndpointIDSize]byte
	var bootID string
	if sess != nil {
		epID = sess.EndpointID
		bootID = sess.BootInstanceID
	}
	flavor = inferEmbeddedJDBCFlavor(flavor, conn.URLOverride)
	isGenericOrEmbedded := (flavor == "h2" || flavor == "hsqldb" || flavor == "derby") || (conn.Engine == EngineGeneric && !resolvedFamily)

	effectiveLimit := req.Limit
	if effectiveLimit <= 0 || effectiveLimit > MaxRowsLimit {
		effectiveLimit = defaultCatalogLimit
	}

	probeKey := m.probeCacheKey(siteCtx, conn, epID, bootID)
	cacheSubKey := fmt.Sprintf("%s|%s|%s|%s|%s|%d", action, req.Database, req.Schema, req.Table, req.NamePattern, effectiveLimit)
	if !req.Refresh {
		if cached := m.lookupCatalogCache(probeKey, cacheSubKey); cached != nil {
			cp := *cached
			cp.Cached = true
			cp.Source = "cache"
			return &cp, nil
		}
	}

	canMetaFallback := siteCtx.Runtime == "java" || siteCtx.Runtime == "dotnet"
	if conn.Engine == EngineGeneric && !resolvedFamily && !canMetaFallback && action != "ddl" {
		return nil, NewError(CodeCapabilityUnsupported, "generic connection dialect_family is unknown on runtime "+siteCtx.Runtime+"; configure dialect_family (mysql, postgresql, oracle, sqlite, or sqlserver) to load catalog metadata")
	}

	if isGenericOrEmbedded {
		if shortcut := buildGenericEmbeddedCatalogShortcut(action, flavor, conn, req); shortcut != nil {
			m.storeCatalogCache(probeKey, siteCtx.SiteID, conn.ID, cacheSubKey, shortcut)
			return shortcut, nil
		}
	}

	closeCatalogCursor := func(res *QueryResult) {
		if res != nil && res.CursorID != "" && req.SessionID != "" {
			closeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			_ = m.CloseCursor(closeCtx, siteCtx, conn, req.SessionID, res.CursorID)
			cancel()
		}
	}

	qr, source, lastErr, err := m.executeCatalogQueryOrFallback(ctx, siteCtx, conn, req, action, family, flavor, effectiveLimit, isGenericOrEmbedded, canMetaFallback, closeCatalogCursor)
	if err != nil {
		return nil, err
	}

	catRes := &CatalogResult{
		Action:   action,
		Database: req.Database,
		Schema:   req.Schema,
		Table:    req.Table,
		Flavor:   flavor,
		Source:   source,
	}
	if err := m.populateCatalogResult(ctx, siteCtx, conn, req, action, family, effectiveLimit, isGenericOrEmbedded, source, qr, lastErr, closeCatalogCursor, catRes); err != nil {
		return nil, err
	}

	m.storeCatalogCache(probeKey, siteCtx.SiteID, conn.ID, cacheSubKey, catRes)
	return catRes, nil
}

func normalizeCatalogRequestParams(req *CatalogRequest) {
	if req.Params == nil {
		return
	}
	if req.Database == "" {
		req.Database, _ = req.Params["database"].(string)
	}
	if req.Schema == "" {
		req.Schema, _ = req.Params["schema"].(string)
	}
	if req.Table == "" {
		req.Table, _ = req.Params["table"].(string)
	}
	if req.NamePattern == "" {
		req.NamePattern, _ = req.Params["name_pattern"].(string)
	}
}

func (m *Manager) loadCatalogSpecialAction(ctx context.Context, siteCtx *SiteContext, conn *Connection, action string) (*CatalogResult, bool, error) {
	switch action {
	case "drivers":
		var libs []string
		switch {
		case conn.Java != nil:
			libs = conn.Java.DriverLibs
		case conn.DotNet != nil:
			libs = conn.DotNet.ProviderPaths
		case conn.NodeJS != nil && conn.NodeJS.CLIPath != "":
			libs = []string{conn.NodeJS.CLIPath}
		}
		insp, err := m.InspectDrivers(ctx, siteCtx, conn.Engine, libs)
		if err != nil {
			return nil, true, err
		}
		return &CatalogResult{Action: "drivers", Drivers: insp, Source: "sql"}, true, nil
	case "capabilities":
		res, err := m.TestConnection(ctx, siteCtx, conn)
		if err != nil {
			return nil, true, err
		}
		caps := res.Capabilities
		return &CatalogResult{
			Action:       "capabilities",
			Flavor:       res.Flavor,
			Server:       res.Server,
			Capabilities: &caps,
			Source:       "sql",
		}, true, nil
	default:
		return nil, false, nil
	}
}

func inferEmbeddedJDBCFlavor(flavor, urlOverride string) string {
	if flavor != EngineGeneric {
		return flavor
	}
	urlLower := strings.ToLower(strings.TrimSpace(urlOverride))
	switch {
	case strings.HasPrefix(urlLower, "jdbc:h2:"):
		return "h2"
	case strings.HasPrefix(urlLower, "jdbc:hsqldb:"):
		return "hsqldb"
	case strings.HasPrefix(urlLower, "jdbc:derby:"):
		return "derby"
	default:
		return flavor
	}
}

func buildGenericEmbeddedCatalogShortcut(action, flavor string, conn *Connection, req CatalogRequest) *CatalogResult {
	switch action {
	case "databases":
		catRes := &CatalogResult{
			Action:    action,
			Database:  req.Database,
			Schema:    req.Schema,
			Table:     req.Table,
			Flavor:    flavor,
			Source:    "meta_fallback",
			Items:     []CatalogItem{},
			Databases: []string{},
		}
		if dbName := strings.TrimSpace(conn.Database); dbName != "" {
			catRes.Items = []CatalogItem{{Name: dbName, Type: "database"}}
			catRes.Databases = []string{dbName}
		}
		return catRes
	case "triggers":
		return &CatalogResult{
			Action:   action,
			Database: req.Database,
			Schema:   req.Schema,
			Table:    req.Table,
			Flavor:   flavor,
			Source:   "meta_fallback",
			Triggers: []TriggerMeta{},
		}
	case "routines":
		return &CatalogResult{
			Action:   action,
			Database: req.Database,
			Schema:   req.Schema,
			Table:    req.Table,
			Flavor:   flavor,
			Source:   "meta_fallback",
			Routines: []RoutineMeta{},
		}
	default:
		return nil
	}
}

func (m *Manager) executeCatalogQueryOrFallback(
	ctx context.Context,
	siteCtx *SiteContext,
	conn *Connection,
	req CatalogRequest,
	action, family, flavor string,
	effectiveLimit int,
	isGenericOrEmbedded, canMetaFallback bool,
	closeCatalogCursor func(*QueryResult),
) (*QueryResult, string, error, error) {
	var queries []string
	if !isGenericOrEmbedded || (!canMetaFallback && action != "ddl") {
		var qErr error
		queries, qErr = CatalogQueries(family, flavor, action, req.Database, req.Schema, req.Table, req.NamePattern, effectiveLimit)
		if qErr != nil {
			return nil, "", nil, qErr
		}
	} else if (action == "columns" || action == "indexes" || action == "constraints" || action == "foreign_keys" || action == "ddl") && strings.TrimSpace(req.Table) == "" {
		return nil, "", nil, NewError(CodeInvalidArgument, fmt.Sprintf("table is required for %s catalog", action))
	}

	if isGenericOrEmbedded && canMetaFallback && action != "ddl" {
		fbRes, fbErr := m.tryMetaFallback(ctx, siteCtx, conn, req, action)
		if fbErr != nil {
			return nil, "", nil, fbErr
		}
		return fbRes, "meta_fallback", nil, nil
	}
	if isGenericOrEmbedded && action == "ddl" {
		return nil, "sql", nil, nil
	}

	var (
		qr      *QueryResult
		lastErr error
		source  = "sql"
	)
	for _, sqlText := range queries {
		isInternalDMTableDef := strings.HasPrefix(strings.ToUpper(strings.TrimSpace(sqlText)), "CALL SP_TABLEDEF(")
		qr, lastErr = m.Query(ctx, siteCtx, conn, QueryRequest{
			SessionID:   req.SessionID,
			Database:    req.Database,
			Schema:      req.Schema,
			SQL:         sqlText,
			MaxRows:     effectiveLimit,
			TimeoutMS:   conn.QueryTimeoutMS,
			ReadOnly:    !isInternalDMTableDef,
			SkipHistory: true,
		})
		if lastErr == nil && qr != nil {
			closeCatalogCursor(qr)
			break
		}
		if lastErr != nil && !isCatalogFallbackEligibleError(lastErr) {
			return nil, "", nil, lastErr
		}
	}

	// Fallback to native driver metadata on Java & .NET for eligible catalog SQL errors.
	// For action=="ddl", degrade smoothly to AssembleTableDDL instead of failing when viewdef errors on a table.
	if lastErr != nil && len(queries) > 0 {
		switch {
		case action == "ddl" && isCatalogFallbackEligibleError(lastErr):
			qr = nil
		case isCatalogFallbackEligibleError(lastErr) && canMetaFallback:
			fbRes, fbErr := m.tryMetaFallback(ctx, siteCtx, conn, req, action)
			if fbErr != nil || fbRes == nil {
				if !isGenericOrEmbedded || (action != "triggers" && action != "routines") {
					return nil, "", nil, lastErr
				}
				qr = &QueryResult{Kind: "meta"}
				source = "meta_fallback"
			} else {
				qr = fbRes
				source = "meta_fallback"
			}
		default:
			return nil, "", nil, lastErr
		}
	} else if isGenericOrEmbedded && canMetaFallback && action != "ddl" && (qr == nil || len(qr.Rows) == 0) {
		if fbRes, fbErr := m.tryMetaFallback(ctx, siteCtx, conn, req, action); fbErr == nil && fbRes != nil && len(fbRes.Rows) > 0 {
			qr = fbRes
			source = "meta_fallback"
		}
	}
	return qr, source, lastErr, nil
}

func (m *Manager) populateCatalogResult(
	ctx context.Context,
	siteCtx *SiteContext,
	conn *Connection,
	req CatalogRequest,
	action, family string,
	effectiveLimit int,
	isGenericOrEmbedded bool,
	source string,
	qr *QueryResult,
	lastErr error,
	closeCatalogCursor func(*QueryResult),
	catRes *CatalogResult,
) error {
	switch action {
	case "databases":
		items := parseCatalogItems(action, qr, family, req.Database, req.Schema)
		catRes.Items = items
		catRes.Databases = catalogItemNames(items)
	case "schemas":
		items := parseCatalogItems(action, qr, family, req.Database, req.Schema)
		catRes.Items = items
		catRes.Schemas = catalogItemNames(items)
	case "objects":
		items := parseCatalogItems(action, qr, family, req.Database, req.Schema)
		if source == "meta_fallback" {
			items = filterMetaFallbackCatalogItems(items, req.Schema, req.NamePattern, isGenericOrEmbedded)
		}
		catRes.Items = items
		catRes.Objects = items
		if family != FamilySQLite && source != "meta_fallback" {
			catRes.Routines = m.loadCatalogRoutinesForObjects(ctx, siteCtx, conn, req, family, effectiveLimit, closeCatalogCursor)
		}
	case "tables":
		items := parseCatalogItems(action, qr, family, req.Database, req.Schema)
		if source == "meta_fallback" {
			items = filterMetaFallbackCatalogItems(items, req.Schema, req.NamePattern, isGenericOrEmbedded)
		}
		catRes.Items = items
		catRes.Objects = items
		catRes.Tables = items
	case "views":
		items := parseCatalogItems(action, qr, family, req.Database, req.Schema)
		if source == "meta_fallback" {
			items = filterMetaFallbackCatalogItems(items, req.Schema, req.NamePattern, isGenericOrEmbedded)
		}
		catRes.Items = items
		catRes.Objects = items
		catRes.Views = items
	case "columns":
		catRes.Columns = parseCatalogColumns(qr, family, req.Schema, req.Table)
	case "indexes":
		idxs := parseCatalogIndexes(qr, family)
		if family == FamilySQLite && len(idxs) > 0 {
			m.enrichSQLiteIndexColumns(ctx, siteCtx, conn, req, family, effectiveLimit, closeCatalogCursor, idxs)
		}
		catRes.Indexes = idxs
	case "constraints":
		cons := parseCatalogConstraints(qr, family)
		if family == FamilySQLite {
			cons = m.enrichSQLiteConstraints(ctx, siteCtx, conn, req, effectiveLimit, closeCatalogCursor, cons)
		}
		catRes.Constraints = cons
	case "foreign_keys":
		catRes.ForeignKeys = parseCatalogConstraints(qr, family)
	case "triggers":
		catRes.Triggers = parseCatalogTriggers(qr)
	case "routines":
		catRes.Routines = parseCatalogRoutines(qr)
	case "ddl":
		ddlText, ddlSource, err := m.resolveCatalogDDL(ctx, siteCtx, conn, req, family, effectiveLimit, qr, lastErr, closeCatalogCursor)
		if err != nil {
			return err
		}
		if ddlSource != "" {
			catRes.Source = ddlSource
		}
		catRes.DDL = ddlText
	}
	return nil
}

func catalogItemNames(items []CatalogItem) []string {
	names := make([]string, 0, len(items))
	for _, it := range items {
		names = append(names, it.Name)
	}
	return names
}

func (m *Manager) loadCatalogRoutinesForObjects(
	ctx context.Context,
	siteCtx *SiteContext,
	conn *Connection,
	req CatalogRequest,
	family string,
	effectiveLimit int,
	closeCatalogCursor func(*QueryResult),
) []RoutineMeta {
	for _, rSQL := range catalogRoutinesSQL(family, req.Schema, effectiveLimit) {
		if rQR, rErr := m.Query(ctx, siteCtx, conn, QueryRequest{
			SessionID:   req.SessionID,
			Database:    req.Database,
			Schema:      req.Schema,
			SQL:         rSQL,
			MaxRows:     effectiveLimit,
			TimeoutMS:   conn.QueryTimeoutMS,
			ReadOnly:    true,
			SkipHistory: true,
		}); rErr == nil && rQR != nil {
			closeCatalogCursor(rQR)
			return parseCatalogRoutines(rQR)
		}
	}
	return nil
}

func (m *Manager) enrichSQLiteIndexColumns(
	ctx context.Context,
	siteCtx *SiteContext,
	conn *Connection,
	req CatalogRequest,
	family string,
	effectiveLimit int,
	closeCatalogCursor func(*QueryResult),
	idxs []IndexMeta,
) {
	prefix := ""
	if isSQLiteAttachedDB(req.Database) {
		prefix = QuoteIdent(family, req.Database) + "."
	}
	for i := range idxs {
		if len(idxs[i].Columns) > 0 || idxs[i].Name == "" {
			continue
		}
		infoSQL := fmt.Sprintf(`PRAGMA %sindex_info(%s)`, prefix, QuoteStringLiteral(family, idxs[i].Name))
		infoQR, infoErr := m.Query(ctx, siteCtx, conn, QueryRequest{
			SessionID:   req.SessionID,
			Database:    req.Database,
			Schema:      req.Schema,
			SQL:         infoSQL,
			MaxRows:     effectiveLimit,
			TimeoutMS:   conn.QueryTimeoutMS,
			ReadOnly:    true,
			SkipHistory: true,
		})
		if infoErr != nil || infoQR == nil {
			continue
		}
		closeCatalogCursor(infoQR)
		infoIdx := colIndexMap(infoQR.Columns)
		for _, row := range infoQR.Rows {
			colName := rowCellByKey(row, infoIdx, "name")
			if colName == "" && len(row) > 2 {
				colName = cellStr(row[2])
			}
			if colName != "" {
				idxs[i].Columns = append(idxs[i].Columns, colName)
			}
		}
	}
}

func (m *Manager) resolveCatalogDDL(
	ctx context.Context,
	siteCtx *SiteContext,
	conn *Connection,
	req CatalogRequest,
	family string,
	effectiveLimit int,
	qr *QueryResult,
	lastErr error,
	closeCatalogCursor func(*QueryResult),
) (string, string, error) {
	ddlText := ""
	if qr != nil && len(qr.Rows) > 0 {
		idx := colIndexMap(qr.Columns)
		ddlText = rowCellByKey(qr.Rows[0], idx, "create table", "create view", "ddl", "sql")
		if ddlText == "" {
			if lastCol := len(qr.Rows[0]) - 1; lastCol >= 0 {
				ddlText = cellStr(qr.Rows[0][lastCol])
			}
		}
	}
	if family == FamilySQLite && strings.TrimSpace(ddlText) != "" {
		ddlText = m.appendSQLiteAssociatedDDL(ctx, siteCtx, conn, req, effectiveLimit, closeCatalogCursor, ddlText)
	}
	if strings.TrimSpace(ddlText) != "" {
		return ddlText, "", nil
	}

	colsRes, colsErr := m.LoadCatalog(ctx, siteCtx, conn, CatalogRequest{
		SessionID: req.SessionID, Action: "columns", Database: req.Database, Schema: req.Schema, Table: req.Table, Refresh: req.Refresh,
	})
	if colsErr != nil {
		return "", "", colsErr
	}
	if colsRes == nil || len(colsRes.Columns) == 0 {
		if lastErr != nil {
			return "", "", lastErr
		}
		return "", "", NewError(CodeObjectNotFound, fmt.Sprintf("table %q not found or has no columns", req.Table))
	}
	idxRes, idxErr := m.LoadCatalog(ctx, siteCtx, conn, CatalogRequest{
		SessionID: req.SessionID, Action: "indexes", Database: req.Database, Schema: req.Schema, Table: req.Table, Refresh: req.Refresh,
	})
	if idxErr != nil && !isCatalogFallbackEligibleError(idxErr) {
		return "", "", idxErr
	}
	conRes, conErr := m.LoadCatalog(ctx, siteCtx, conn, CatalogRequest{
		SessionID: req.SessionID, Action: "constraints", Database: req.Database, Schema: req.Schema, Table: req.Table, Refresh: req.Refresh,
	})
	if conErr != nil && !isCatalogFallbackEligibleError(conErr) {
		return "", "", conErr
	}
	var idxs []IndexMeta
	var cons []ConstraintMeta
	if idxRes != nil {
		idxs = idxRes.Indexes
	}
	if conRes != nil {
		cons = conRes.Constraints
	}
	cols := append([]ColumnMeta(nil), colsRes.Columns...)
	hasPK := false
	for _, col := range cols {
		if col.PrimaryKey {
			hasPK = true
			break
		}
	}
	if !hasPK && len(idxs) > 0 {
		pkSet := make(map[string]bool)
		for _, idx := range idxs {
			if idx.Primary {
				for _, c := range idx.Columns {
					pkSet[strings.ToLower(strings.TrimSpace(c))] = true
				}
			}
		}
		for i := range cols {
			if pkSet[strings.ToLower(strings.TrimSpace(cols[i].Name))] {
				cols[i].PrimaryKey = true
			}
		}
	}
	ddlText = AssembleTableDDL(family, req.Schema, req.Table, cols, idxs, cons)
	if colsRes.Source == "meta_fallback" {
		return ddlText, "meta_fallback", nil
	}
	return ddlText, "", nil
}

func isCatalogFallbackEligibleError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	dbErr, ok := errors.AsType[*Error](err)
	if !ok {
		return false
	}
	switch dbErr.Code {
	case CodeSQLSyntaxError, CodeObjectNotFound, CodePermissionDenied, CodeCapabilityUnsupported, CodeExecFailed:
		return true
	default:
		return false
	}
}

func filterMetaFallbackCatalogItems(items []CatalogItem, reqSchema, pattern string, filterSystemSchemas bool) []CatalogItem {
	pat := strings.ToLower(strings.TrimSpace(pattern))
	out := make([]CatalogItem, 0, len(items))
	for _, it := range items {
		if pat != "" && !strings.Contains(strings.ToLower(it.Name), pat) {
			continue
		}
		if filterSystemSchemas && strings.TrimSpace(reqSchema) == "" {
			switch strings.ToUpper(strings.TrimSpace(it.Schema)) {
			case "INFORMATION_SCHEMA", "SYS", "SYSIBM", "SYSCAT", "SYSCS_DIAG", "SYSCS_UTIL", "SYSFUN", "SYSPROC", "SYSSTAT", "SQLJ", "SYSTEM_LOBS":
				continue
			}
		}
		out = append(out, it)
	}
	return out
}

func (m *Manager) tryMetaFallback(ctx context.Context, siteCtx *SiteContext, conn *Connection, req CatalogRequest, action string) (*QueryResult, error) {
	if siteCtx.Runtime != "java" && siteCtx.Runtime != "dotnet" {
		return nil, NewError(CodeCapabilityUnsupported, "meta_fallback only supported on java and dotnet")
	}
	fbOp := action
	switch fbOp {
	case "objects", "views":
		fbOp = "tables"
	}
	switch fbOp {
	case "databases", "schemas", "tables", "columns", "indexes", "constraints", "foreign_keys":
	default:
		return nil, NewError(CodeCapabilityUnsupported, "meta_fallback unsupported for "+action)
	}
	res, err := m.invokeMetaFallbackOp(ctx, siteCtx, conn, req, action, fbOp)
	if err != nil && fbOp == "constraints" {
		if dbErr, ok := errors.AsType[*Error](err); ok &&
			(dbErr.Code == CodeCapabilityUnsupported || dbErr.Code == CodeInvalidArgument) {
			return m.invokeMetaFallbackOp(ctx, siteCtx, conn, req, action, "foreign_keys")
		}
	}
	return res, err
}

func (m *Manager) invokeMetaFallbackOp(ctx context.Context, siteCtx *SiteContext, conn *Connection, req CatalogRequest, action, fbOp string) (*QueryResult, error) {
	sess, err := m.acquireSessionExec(ctx, siteCtx.SiteID, conn, req.SessionID)
	if err != nil {
		return nil, err
	}
	defer m.releaseSessionExec(sess)

	catFilter := map[string]any{
		"action": fbOp,
	}
	if db := strings.TrimSpace(req.Database); db != "" {
		catFilter["catalog"] = db
	}
	if sch := strings.TrimSpace(req.Schema); sch != "" {
		catFilter["schema"] = sch
	}
	if tbl := strings.TrimSpace(req.Table); tbl != "" {
		catFilter["table"] = tbl
	}
	switch action {
	case "objects":
		catFilter["types"] = []any{"TABLE", "VIEW"}
	case "views":
		catFilter["types"] = []any{"VIEW"}
	case "tables":
		catFilter["types"] = []any{"TABLE"}
	}
	params := ActionParams{
		Action:    "meta_fallback",
		Op:        fbOp,
		Cat:       catFilter,
		TimeoutMS: conn.QueryTimeoutMS,
	}
	if sess != nil && sess.Mode == "stateful" {
		params.SID = sess.RemoteSID
	} else {
		cfg := conn.ConnectionConfig
		if req.Database != "" && cfg.Engine != EngineSQLite {
			cfg.Database = req.Database
		}
		if req.Schema != "" {
			cfg.Schema = req.Schema
		}
		spec, err := BuildConnectionSpec(siteCtx.Runtime, cfg)
		if err != nil {
			return nil, err
		}
		params.ConnSpec = spec
	}
	decoded, _, err := m.invokePlugin(ctx, siteCtx, params, true, sess)
	if err != nil {
		return nil, err
	}
	return decoded.Result, nil
}
