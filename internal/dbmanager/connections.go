package dbmanager

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"noone/internal/store"
)

func connectionFromRecord(rec store.DatabaseConnectionRecord) (*Connection, error) {
	var cfg ConnectionConfig
	if err := json.Unmarshal([]byte(rec.ConfigJSON), &cfg); err != nil {
		return nil, fmt.Errorf("decode database connection %s: %w", rec.ID, err)
	}
	cfg.Name = rec.Name
	cfg.Engine = rec.Engine
	return &Connection{
		ID:               rec.ID,
		SiteID:           rec.SiteID,
		ConnectionConfig: cfg,
		CreatedAt:        rec.CreatedAt,
		UpdatedAt:        rec.UpdatedAt,
	}, nil
}

func (m *Manager) ListConnections(ctx context.Context, siteID string) ([]Connection, error) {
	recs, err := m.store.ListDatabaseConnections(ctx, siteID)
	if err != nil {
		return nil, err
	}
	out := make([]Connection, 0, len(recs))
	for _, rec := range recs {
		c, err := connectionFromRecord(rec)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, nil
}

func (m *Manager) GetConnection(ctx context.Context, siteID, connID string) (*Connection, error) {
	rec, err := m.store.GetDatabaseConnection(ctx, siteID, connID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, NewError(CodeConnectionNotFound, "database connection not found: "+connID)
		}
		return nil, err
	}
	return connectionFromRecord(*rec)
}

func (m *Manager) CreateConnection(ctx context.Context, siteID string, cfg ConnectionConfig) (*Connection, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	norm := cfg.Normalized()
	raw, err := json.Marshal(norm)
	if err != nil {
		return nil, err
	}
	rec, err := m.store.CreateDatabaseConnection(ctx, store.DatabaseConnectionRecord{
		ID:         newDBID("dbconn"),
		SiteID:     siteID,
		Name:       norm.Name,
		Engine:     norm.Engine,
		ConfigJSON: string(raw),
	})
	if err != nil {
		return nil, err
	}
	return connectionFromRecord(*rec)
}

func (m *Manager) UpdateConnection(ctx context.Context, siteID, connID string, cfg ConnectionConfig) (*Connection, error) {
	conn, _, err := m.UpdateConnectionWithDropped(ctx, siteID, connID, cfg)
	return conn, err
}

func (m *Manager) UpdateConnectionWithDropped(ctx context.Context, siteID, connID string, cfg ConnectionConfig) (*Connection, []ActiveSession, error) {
	if err := cfg.Validate(); err != nil {
		return nil, nil, err
	}
	norm := cfg.Normalized()
	raw, err := json.Marshal(norm)
	if err != nil {
		return nil, nil, err
	}
	rec, err := m.store.UpdateDatabaseConnection(ctx, store.DatabaseConnectionRecord{
		ID:         connID,
		SiteID:     siteID,
		Name:       norm.Name,
		Engine:     norm.Engine,
		ConfigJSON: string(raw),
	})
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil, NewError(CodeConnectionNotFound, "database connection not found: "+connID)
		}
		return nil, nil, err
	}
	dropped := m.CloseConnectionSessions(siteID, connID)
	conn, err := connectionFromRecord(*rec)
	if err != nil {
		return nil, dropped, err
	}
	return conn, dropped, nil
}

func (m *Manager) DeleteConnection(ctx context.Context, siteID, connID string) error {
	m.CloseConnectionSessions(siteID, connID)
	if err := m.store.DeleteDatabaseConnection(ctx, siteID, connID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return NewError(CodeConnectionNotFound, "database connection not found: "+connID)
		}
		return err
	}
	return nil
}

// ==================== Remote Plugin Execution ====================

func (m *Manager) ResolveConnectionFamily(conn *Connection, sessionID string) string {
	if conn == nil {
		return FamilyPostgreSQL
	}
	fam, _, _ := m.resolveConnectionFamily(conn, m.getSession(sessionID))
	return fam
}

func (m *Manager) resolveConnectionFamily(conn *Connection, sess *ActiveSession) (family, flavor string, resolved bool) {
	if conn == nil {
		return FamilyPostgreSQL, "", false
	}
	eng := NormalizeEngineID(conn.Engine)
	if eng != EngineGeneric {
		fl := eng
		if sess != nil && sess.Flavor != "" {
			fl = sess.Flavor
		}
		return FamilyForEngine(eng), fl, true
	}
	flavor = EngineGeneric
	var srv *ServerInfo
	if sess != nil {
		if sess.Flavor != "" {
			flavor = sess.Flavor
		}
		if sess.Server != nil {
			srv = sess.Server
		}
	}
	if flavor == EngineGeneric || srv == nil {
		m.mu.Lock()
		for _, p := range m.probeCache {
			if p.ConnectionID == conn.ID && (conn.SiteID == "" || p.SiteID == conn.SiteID) {
				if flavor == EngineGeneric && p.Flavor != "" {
					flavor = p.Flavor
				}
				if srv == nil && p.Server != nil {
					srv = p.Server
				}
				break
			}
		}
		m.mu.Unlock()
	}
	if df := strings.ToLower(strings.TrimSpace(conn.DialectFamily)); IsValidDialectFamily(df) {
		return df, flavor, true
	}
	if fam, ok := FamilyForFlavor(flavor); ok {
		return fam, flavor, true
	}
	if srv != nil {
		if fl := NormalizeFlavor(eng, srv); fl != "" && fl != EngineGeneric {
			flavor = fl
			if fam, ok := FamilyForFlavor(fl); ok {
				return fam, flavor, true
			}
		}
	}
	if fam, ok := InferDialectFamilyFromConfig(conn.ConnectionConfig); ok {
		return fam, flavor, true
	}
	return FamilyPostgreSQL, flavor, false
}
