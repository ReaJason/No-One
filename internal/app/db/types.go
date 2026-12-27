package db

import (
	"context"
	"errors"
	"strings"
	"sync"

	"noone/internal/app/hostdeps"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/session"
	"noone/internal/dbmanager"
	"noone/internal/store"
)

// Host defines the narrow host contract required by the database domain subpackage.
type Host interface {
	hostdeps.CoreHost
	hostdeps.ActivityHost
	hostdeps.SessionHost

	DBManager() *dbmanager.Manager
	IsNativeWebSocketSite(endpoint string, caps *handshake.EndpointCapabilities) bool
}

// JarBridge decouples the database domain from Java JAR lookup and fetch internals.
type JarBridge interface {
	LookupCachedJarForDB(siteID, jarID string) (diskPath string, rawBytes []byte, sha string, found bool)
	LookupParentJarSHAFromHost(ctx context.Context, site *store.Site, keys envelope.DerivedKeys, sess session.EndpointSession, jarID string, allowedRoots []string) (string, error)
	FetchOrLookupLoadedJarForCompile(ctx context.Context, site *store.Site, keys envelope.DerivedKeys, sess session.EndpointSession, jarID string, allowedRoots []string) ([]byte, string, error)
}

type dbMemJarSyncKey struct {
	siteID  string
	keyHash string
}

type dbMemJarSyncState struct {
	bootID string
	shas   map[string]struct{}
}

// Service owns database connection, query, session, export, and memory-JAR sync state.
type Service struct {
	h    Host
	jars JarBridge

	memJarMu   sync.Mutex
	memJarSync map[dbMemJarSyncKey]*dbMemJarSyncState
}

// New creates a new database domain service wired to the given host and JAR bridge.
func New(h Host, jars JarBridge) *Service {
	return &Service{
		h:          h,
		jars:       jars,
		memJarSync: make(map[dbMemJarSyncKey]*dbMemJarSyncState),
	}
}

// Close clears in-memory database JAR sync caches.
func (s *Service) Close() {
	if s == nil {
		return
	}
	s.memJarMu.Lock()
	clear(s.memJarSync)
	s.memJarMu.Unlock()
}

func (s *Service) clearMemJarSync(siteID string) {
	if s == nil || strings.TrimSpace(siteID) == "" {
		return
	}
	s.memJarMu.Lock()
	for k := range s.memJarSync {
		if k.siteID == siteID {
			delete(s.memJarSync, k)
		}
	}
	s.memJarMu.Unlock()
}

type SavedQueryInput struct {
	ConnectionID string `json:"connection_id,omitempty"`
	Name         string `json:"name"`
	SQLText      string `json:"sql_text"`
}

type DatabaseExportArtifact struct {
	Path        string
	FileName    string
	SizeBytes   int64
	ContentType string
}

func (s *Service) dbErrorResultDetails(err error) map[string]any {
	if err == nil {
		return nil
	}
	out := map[string]any{
		"error_code":    s.h.ErrorCodeOf(err),
		"error_message": err.Error(),
	}
	if dbErr, ok := errors.AsType[*dbmanager.Error](err); ok {
		out["error_message"] = dbErr.Message
		if dbErr.SQLState != "" {
			out["sql_state"] = dbErr.SQLState
		}
		if dbErr.VendorCode != "" {
			out["vendor_code"] = dbErr.VendorCode
		}
		if dbErr.FailedIndex != nil {
			out["failed_index"] = *dbErr.FailedIndex
		}
	}
	return out
}
