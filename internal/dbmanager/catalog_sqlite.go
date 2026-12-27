package dbmanager

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"noone/internal/comm/envelope"
)

func (m *Manager) enrichSQLiteConstraints(
	ctx context.Context,
	siteCtx *SiteContext,
	conn *Connection,
	req CatalogRequest,
	effectiveLimit int,
	closeCursor func(*QueryResult),
	foreignKeys []ConstraintMeta,
) []ConstraintMeta {
	prefix := ""
	if isSQLiteAttachedDB(req.Database) {
		prefix = QuoteIdent(FamilySQLite, req.Database) + "."
	}
	var out []ConstraintMeta

	// 1. PRIMARY KEY from PRAGMA table_info (columns where pk > 0, sorted by pk position).
	tiSQL := fmt.Sprintf(`PRAGMA %stable_info(%s)`, prefix, QuoteStringLiteral(FamilySQLite, req.Table))
	if tiQR, tiErr := m.Query(ctx, siteCtx, conn, QueryRequest{
		SessionID:   req.SessionID,
		Database:    req.Database,
		Schema:      req.Schema,
		SQL:         tiSQL,
		MaxRows:     effectiveLimit,
		TimeoutMS:   conn.QueryTimeoutMS,
		ReadOnly:    true,
		SkipHistory: true,
	}); tiErr == nil && tiQR != nil {
		closeCursor(tiQR)
		idx := colIndexMap(tiQR.Columns)
		type pkCol struct {
			pos  int
			name string
		}
		var pkCols []pkCol
		for _, row := range tiQR.Rows {
			pkStr := rowCellByKey(row, idx, "pk")
			if pkStr == "" && len(row) > 5 {
				pkStr = cellStr(row[5])
			}
			pos, err := strconv.Atoi(strings.TrimSpace(pkStr))
			if err != nil || pos <= 0 {
				continue
			}
			colName := rowCellByKey(row, idx, "name")
			if colName == "" && len(row) > 1 {
				colName = cellStr(row[1])
			}
			if colName != "" {
				pkCols = append(pkCols, pkCol{pos: pos, name: colName})
			}
		}
		if len(pkCols) > 0 {
			slices.SortFunc(pkCols, func(a, b pkCol) int { return cmp.Compare(a.pos, b.pos) })
			names := make([]string, len(pkCols))
			for i, p := range pkCols {
				names[i] = p.name
			}
			out = append(out, ConstraintMeta{
				Name:    "pk_" + req.Table,
				Type:    "PRIMARY KEY",
				Columns: names,
			})
		}
	}

	// 2. UNIQUE constraints from PRAGMA index_list where unique = 1 and origin != 'pk'.
	ilSQL := fmt.Sprintf(`PRAGMA %sindex_list(%s)`, prefix, QuoteStringLiteral(FamilySQLite, req.Table))
	if ilQR, ilErr := m.Query(ctx, siteCtx, conn, QueryRequest{
		SessionID:   req.SessionID,
		Database:    req.Database,
		Schema:      req.Schema,
		SQL:         ilSQL,
		MaxRows:     effectiveLimit,
		TimeoutMS:   conn.QueryTimeoutMS,
		ReadOnly:    true,
		SkipHistory: true,
	}); ilErr == nil && ilQR != nil {
		closeCursor(ilQR)
		idx := colIndexMap(ilQR.Columns)
		for _, row := range ilQR.Rows {
			uStr := rowCellByKey(row, idx, "unique")
			if uStr == "" && len(row) > 2 {
				uStr = cellStr(row[2])
			}
			if uStr != "1" && !strings.EqualFold(uStr, "true") {
				continue
			}
			origin := rowCellByKey(row, idx, "origin")
			if origin == "" && len(row) > 3 {
				origin = cellStr(row[3])
			}
			if strings.EqualFold(origin, "pk") {
				continue
			}
			idxName := rowCellByKey(row, idx, "name")
			if idxName == "" && len(row) > 1 {
				idxName = cellStr(row[1])
			}
			if idxName == "" {
				continue
			}
			var uCols []string
			infoSQL := fmt.Sprintf(`PRAGMA %sindex_info(%s)`, prefix, QuoteStringLiteral(FamilySQLite, idxName))
			if infoQR, infoErr := m.Query(ctx, siteCtx, conn, QueryRequest{
				SessionID:   req.SessionID,
				Database:    req.Database,
				Schema:      req.Schema,
				SQL:         infoSQL,
				MaxRows:     effectiveLimit,
				TimeoutMS:   conn.QueryTimeoutMS,
				ReadOnly:    true,
				SkipHistory: true,
			}); infoErr == nil && infoQR != nil {
				closeCursor(infoQR)
				infoIdx := colIndexMap(infoQR.Columns)
				for _, iRow := range infoQR.Rows {
					colName := rowCellByKey(iRow, infoIdx, "name")
					if colName == "" && len(iRow) > 2 {
						colName = cellStr(iRow[2])
					}
					if colName != "" {
						uCols = append(uCols, colName)
					}
				}
			}
			out = append(out, ConstraintMeta{
				Name:    idxName,
				Type:    "UNIQUE",
				Columns: uCols,
			})
		}
	}

	// 3. FOREIGN KEY constraints from PRAGMA foreign_key_list.
	out = append(out, foreignKeys...)
	return out
}

func (m *Manager) appendSQLiteAssociatedDDL(
	ctx context.Context,
	siteCtx *SiteContext,
	conn *Connection,
	req CatalogRequest,
	effectiveLimit int,
	closeCursor func(*QueryResult),
	baseDDL string,
) string {
	master := "sqlite_master"
	if isSQLiteAttachedDB(req.Database) {
		master = QuoteIdent(FamilySQLite, req.Database) + ".sqlite_master"
	}
	extraSQL := fmt.Sprintf(
		`SELECT sql FROM %s WHERE tbl_name = %s AND type IN ('index','trigger') AND sql IS NOT NULL ORDER BY CASE type WHEN 'index' THEN 0 ELSE 1 END, name`,
		master, QuoteStringLiteral(FamilySQLite, req.Table),
	)
	extraQR, extraErr := m.Query(ctx, siteCtx, conn, QueryRequest{
		SessionID:   req.SessionID,
		Database:    req.Database,
		Schema:      req.Schema,
		SQL:         extraSQL,
		MaxRows:     effectiveLimit,
		TimeoutMS:   conn.QueryTimeoutMS,
		ReadOnly:    true,
		SkipHistory: true,
	})
	if extraErr != nil || extraQR == nil || len(extraQR.Rows) == 0 {
		return baseDDL
	}
	closeCursor(extraQR)
	var b strings.Builder
	trimmedBase := strings.TrimSpace(baseDDL)
	b.WriteString(trimmedBase)
	if !strings.HasSuffix(trimmedBase, ";") {
		b.WriteByte(';')
	}
	idx := colIndexMap(extraQR.Columns)
	for _, row := range extraQR.Rows {
		stmt := strings.TrimSpace(rowCellByKey(row, idx, "sql"))
		if stmt == "" && len(row) > 0 {
			stmt = strings.TrimSpace(cellStr(row[0]))
		}
		if stmt == "" {
			continue
		}
		b.WriteString("\n")
		b.WriteString(stmt)
		if !strings.HasSuffix(stmt, ";") {
			b.WriteByte(';')
		}
	}
	return b.String()
}

func (m *Manager) probeCacheKey(siteCtx *SiteContext, conn *Connection, epID [envelope.EndpointIDSize]byte, bootID string) string {
	return fmt.Sprintf("%s|%s|%s|%s|%s|%s|%x|%s",
		siteCtx.SiteID, conn.ID, conn.ConfigHash(), siteCtx.Runtime, siteCtx.VariantID, siteCtx.PluginVer, epID, bootID)
}

func (m *Manager) lookupCatalogCache(probeKey, subKey string) *CatalogResult {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p, ok := m.probeCache[probeKey]; ok {
		if res, exists := p.Catalogs[subKey]; exists {
			return res
		}
	}
	return nil
}

func (m *Manager) storeCatalogCache(probeKey, siteID, connID, subKey string, res *CatalogResult) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.probeCache[probeKey]
	if !ok {
		p = &CachedProbe{
			Key:          probeKey,
			SiteID:       siteID,
			ConnectionID: connID,
			Catalogs:     make(map[string]*CatalogResult),
		}
		m.probeCache[probeKey] = p
	}
	if p.Catalogs == nil {
		p.Catalogs = make(map[string]*CatalogResult)
	}
	cp := *res
	p.Catalogs[subKey] = &cp
	p.UpdatedAt = time.Now()
}
