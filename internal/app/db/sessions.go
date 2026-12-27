package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"noone/internal/app/hostdeps"
	"noone/internal/assets"
	"noone/internal/comm/handshake"
	"noone/internal/comm/session"
	"noone/internal/dbmanager"
)

func (s *Service) CleanupSiteDatabase(ctx context.Context, siteID string) {
	s.clearMemJarSync(siteID)
	mgr := s.h.DBManager()
	if mgr == nil || strings.TrimSpace(siteID) == "" {
		return
	}
	dropped := mgr.CleanupSite(siteID)
	s.bestEffortCloseRemoteDBSessions(ctx, siteID, dropped)
}

func (s *Service) CleanupSiteDatabaseLocal(siteID string) {
	s.clearMemJarSync(siteID)
	mgr := s.h.DBManager()
	if mgr == nil || strings.TrimSpace(siteID) == "" {
		return
	}
	_ = mgr.CleanupSite(siteID)
}

func (s *Service) CloseRemoteSiteDatabaseSessions(ctx context.Context, siteID string) {
	s.clearMemJarSync(siteID)
	mgr := s.h.DBManager()
	if mgr == nil || strings.TrimSpace(siteID) == "" {
		return
	}
	dropped := mgr.CleanupSite(siteID)
	s.bestEffortCloseRemoteDBSessions(ctx, siteID, dropped)
}

func (s *Service) BestEffortCloseRemoteDBSessionsMultiSite(ctx context.Context, dropped []dbmanager.ActiveSession) {
	if len(dropped) == 0 {
		return
	}
	bySite := make(map[string][]dbmanager.ActiveSession)
	for _, d := range dropped {
		if d.Mode == "stateful" && d.RemoteSID != "" && d.SiteID != "" {
			bySite[d.SiteID] = append(bySite[d.SiteID], d)
		}
	}
	if len(bySite) == 0 {
		return
	}
	closeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	for siteID, list := range bySite {
		s.bestEffortCloseRemoteDBSessions(closeCtx, siteID, list)
	}
}

// CloseSiteDatabaseSessions closes all active database sessions for a site (e.g. when a site desktop window closes).
func (s *Service) CloseSiteDatabaseSessions(ctx context.Context, siteID string) {
	mgr := s.h.DBManager()
	if mgr == nil || strings.TrimSpace(siteID) == "" {
		return
	}
	dropped := mgr.CleanupSite(siteID)
	s.bestEffortCloseRemoteDBSessions(ctx, siteID, dropped)
}

func (s *Service) bestEffortCloseRemoteDBSessions(ctx context.Context, siteID string, dropped []dbmanager.ActiveSession) {
	if len(dropped) == 0 {
		return
	}
	hasRemote := false
	for _, d := range dropped {
		if d.Mode == "stateful" && d.RemoteSID != "" {
			hasRemote = true
			break
		}
	}
	if !hasRemote {
		return
	}
	closeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	call, err := s.h.NewRemotePluginClient(closeCtx, siteID, 3*time.Second)
	if err != nil {
		return
	}
	defer call.Cancel()
	payload, entry, pluginVer, _, err := s.h.ResolveBuiltinPluginArtifact(call.Ctx, call.Site, call.Keys, call.Sess, dbmanager.PluginID)
	if err != nil {
		return
	}
	forceUnary := !s.h.IsNativeWebSocketSite(call.Site.Endpoint, call.Site.Capabilities)
	for _, d := range dropped {
		if d.Mode != "stateful" || d.RemoteSID == "" {
			continue
		}
		_, _ = call.Sess.InvokePlugin(call.Ctx, session.PluginExecRequest{
			PluginID:   dbmanager.PluginID,
			PluginVer:  pluginVer,
			Payload:    payload,
			Entry:      entry,
			Args:       dbmanager.BuildPluginArgs(dbmanager.ActionParams{Action: "close", SID: d.RemoteSID, TimeoutMS: 3000}),
			TimeoutMS:  3000,
			ForceUnary: forceUnary,
		})
	}
}

func (s *Service) buildDBSiteContext(ctx context.Context, siteID string, timeout time.Duration) (*dbmanager.SiteContext, func(), error) {
	return s.buildDBPluginSiteContext(ctx, siteID, dbmanager.PluginID, timeout)
}

func (s *Service) buildDBInspectorSiteContext(ctx context.Context, siteID string, timeout time.Duration) (*dbmanager.SiteContext, func(), error) {
	return s.buildDBPluginSiteContext(ctx, siteID, dbmanager.InspectorPluginID, timeout)
}

func (s *Service) buildDBPluginSiteContext(ctx context.Context, siteID, pluginID string, timeout time.Duration) (*dbmanager.SiteContext, func(), error) {
	if timeout <= 0 {
		timeout = s.h.FileTimeout()
	}
	call, err := s.h.NewRemotePluginClient(ctx, siteID, timeout)
	if err != nil {
		return nil, func() {}, err
	}
	payload, entry, pluginVer, variantID, err := s.h.ResolveBuiltinPluginArtifact(call.Ctx, call.Site, call.Keys, call.Sess, pluginID)
	if err != nil {
		call.Cancel()
		if errors.Is(err, assets.ErrUnsupportedRuntime) {
			return nil, func() {}, dbmanager.NewError(dbmanager.CodeEngineUnsupported, fmt.Sprintf("%s plugin is not available for runtime %q", pluginID, call.Site.Runtime))
		}
		return nil, func() {}, err
	}

	activeTr := s.h.ActiveTransportForSite(call.Site.ID)
	streamUpgraded := activeTr != "" && activeTr != string(handshake.TransportUnaryHTTP)
	nativeWS := s.h.IsNativeWebSocketSite(call.Site.Endpoint, call.Site.Capabilities)
	tp := call.Site.TrafficProfile

	siteCtx := &dbmanager.SiteContext{
		SiteID:          call.Site.ID,
		Runtime:         call.Site.Runtime,
		VariantID:       variantID,
		PluginVer:       pluginVer,
		NativeWebSocket: nativeWS,
		StreamUpgraded:  streamUpgraded,
		TrafficProfile:  tp,
		Invoke: func(invCtx context.Context, args map[string]any, opts dbmanager.InvokeOptions) (*dbmanager.InvokeResponse, error) {
			if pluginID == dbmanager.PluginID && strings.EqualFold(call.Site.Runtime, "java") {
				return s.invokeJavaDBManagerWithMemJars(invCtx, call.Site, call.Keys, call.Sess, pluginID, pluginVer, payload, entry, args, opts)
			}
			resp, invErr := call.Sess.InvokePlugin(invCtx, session.PluginExecRequest{
				PluginID:   pluginID,
				PluginVer:  pluginVer,
				Payload:    payload,
				Entry:      entry,
				Args:       args,
				TimeoutMS:  opts.TimeoutMS,
				ForceUnary: opts.ForceUnary,
			})
			if invErr != nil {
				return nil, invErr
			}
			return toDBInvokeResponse(resp)
		},
	}
	return siteCtx, call.Cancel, nil
}

// buildPersistentDBSiteContext builds a SiteContext that acquires a fresh per-call session on each invocation,
// suitable for long-running background export goroutines whose lifetime exceeds the HTTP request.
func (s *Service) buildPersistentDBSiteContext(ctx context.Context, siteID string) (*dbmanager.SiteContext, error) {
	site, err := s.h.Store().GetSite(ctx, siteID)
	if err != nil {
		return nil, err
	}
	if site.ArchivedAt != nil {
		return nil, hostdeps.ErrSiteArchived
	}
	activeTr := s.h.ActiveTransportForSite(site.ID)
	streamUpgraded := activeTr != "" && activeTr != string(handshake.TransportUnaryHTTP)
	nativeWS := s.h.IsNativeWebSocketSite(site.Endpoint, site.Capabilities)
	return &dbmanager.SiteContext{
		SiteID:          site.ID,
		Runtime:         site.Runtime,
		PluginVer:       dbmanager.PluginVer,
		NativeWebSocket: nativeWS,
		StreamUpgraded:  streamUpgraded,
		TrafficProfile:  site.TrafficProfile,
		Invoke: func(invCtx context.Context, args map[string]any, opts dbmanager.InvokeOptions) (*dbmanager.InvokeResponse, error) {
			t := max(s.h.FileTimeout(), time.Duration(opts.TimeoutMS)*time.Millisecond+5*time.Second)
			sc, cleanup, err := s.buildDBSiteContext(invCtx, siteID, t)
			if err != nil {
				return nil, err
			}
			defer cleanup()
			return sc.Invoke(invCtx, args, opts)
		},
	}, nil
}
