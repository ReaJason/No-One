package app

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/netip"
	"strings"
	"time"

	"noone/internal/store"
	"noone/internal/tunnelproxy"
)

type ReverseTunnelInput struct {
	Name            string `json:"name"`
	SiteID          string `json:"site_id"`
	RemoteBindHost  string `json:"remote_bind_host"`
	RemoteBindPort  int    `json:"remote_bind_port"`
	LocalTargetHost string `json:"local_target_host"`
	LocalTargetPort int    `json:"local_target_port"`
	Enabled         *bool  `json:"enabled,omitempty"`
}

func reverseTunnelConfigFromStore(rt store.ReverseTunnel) tunnelproxy.ReverseTunnelConfig {
	return tunnelproxy.ReverseTunnelConfig{
		ID:              rt.ID,
		SiteID:          rt.SiteID,
		Name:            rt.Name,
		RemoteBindHost:  rt.RemoteBindHost,
		RemoteBindPort:  rt.RemoteBindPort,
		LocalTargetHost: rt.LocalTargetHost,
		LocalTargetPort: rt.LocalTargetPort,
		Enabled:         rt.Enabled,
	}
}

func (s *Service) mergeReverseTunnelStatus(rt store.ReverseTunnel, lastErr string) tunnelproxy.ReverseTunnelStatus {
	status := tunnelproxy.ReverseTunnelStatus{
		ID:              rt.ID,
		SiteID:          rt.SiteID,
		Name:            rt.Name,
		RemoteBindHost:  rt.RemoteBindHost,
		RemoteBindPort:  rt.RemoteBindPort,
		LocalTargetHost: rt.LocalTargetHost,
		LocalTargetPort: rt.LocalTargetPort,
		LastError:       lastErr,
	}
	if s.reverseTunnels != nil {
		if live, ok := s.reverseTunnels.Status(rt.ID); ok {
			return live
		}
	}
	return status
}

const reverseTunnelLookupTimeout = 2 * time.Second

var reverseTunnelLookupNetIP = func(ctx context.Context, network, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, network, host)
}

func normalizeTargetHost(host string) string {
	h := strings.TrimSpace(host)
	return strings.TrimSuffix(strings.Trim(h, "[]"), ".")
}

func isLocalTargetAddr(addr netip.Addr) bool {
	if !addr.IsValid() {
		return false
	}
	unmapped := addr.WithZone("").Unmap()
	return unmapped.IsLoopback() || unmapped.IsUnspecified()
}

func isLoopbackTargetHost(host string) bool {
	h := normalizeTargetHost(host)
	if strings.EqualFold(h, "localhost") || strings.HasSuffix(strings.ToLower(h), ".localhost") {
		return true
	}
	if addr, err := netip.ParseAddr(h); err == nil {
		return isLocalTargetAddr(addr)
	}
	return false
}

func (s *Service) validateReverseTunnelLocalTarget(ctx context.Context, localHost string, localPort int) error {
	if !s.isProtectedControlPlanePort(localPort) {
		return nil
	}
	if isLoopbackTargetHost(localHost) {
		return fmt.Errorf("%w: local target %s:%d targets an active NoOne control-plane port", tunnelproxy.ErrInvalidConfig, strings.TrimSpace(localHost), localPort)
	}
	h := normalizeTargetHost(localHost)
	if h == "" {
		return nil
	}
	if _, err := netip.ParseAddr(h); err == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	lookupCtx, cancel := context.WithTimeout(ctx, reverseTunnelLookupTimeout)
	defer cancel()
	addrs, err := reverseTunnelLookupNetIP(lookupCtx, "ip", h)
	if err != nil {
		return nil
	}
	for _, addr := range addrs {
		if isLocalTargetAddr(addr) {
			return fmt.Errorf("%w: local target %s:%d resolves to local address %s targeting an active NoOne control-plane port", tunnelproxy.ErrInvalidConfig, strings.TrimSpace(localHost), localPort, addr.WithZone("").Unmap())
		}
	}
	return nil
}

func (s *Service) GetReverseTunnel(ctx context.Context, id string) (*store.ReverseTunnel, error) {
	return s.store.GetReverseTunnel(ctx, strings.TrimSpace(id))
}

func (s *Service) ListReverseTunnels(ctx context.Context) ([]tunnelproxy.ReverseTunnelStatus, error) {
	items, err := s.store.ListReverseTunnels(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]tunnelproxy.ReverseTunnelStatus, 0, len(items))
	for _, rt := range items {
		out = append(out, s.mergeReverseTunnelStatus(rt, ""))
	}
	return out, nil
}

func (s *Service) CreateReverseTunnel(ctx context.Context, actor Actor, in ReverseTunnelInput) (*tunnelproxy.ReverseTunnelStatus, error) {
	actName := "reverse_tunnel.create"
	if actor.Type == "mcp" {
		actName = "mcp.reverse_tunnel_manage"
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	remoteHost := strings.TrimSpace(in.RemoteBindHost)
	if remoteHost == "" {
		remoteHost = "0.0.0.0"
	}
	cfg := store.ReverseTunnel{
		ID:              newID("rtun"),
		SiteID:          strings.TrimSpace(in.SiteID),
		Name:            strings.TrimSpace(in.Name),
		RemoteBindHost:  remoteHost,
		RemoteBindPort:  in.RemoteBindPort,
		LocalTargetHost: strings.TrimSpace(in.LocalTargetHost),
		LocalTargetPort: in.LocalTargetPort,
		Enabled:         enabled,
	}
	if err := tunnelproxy.ValidateReverseTunnelConfig(reverseTunnelConfigFromStore(cfg)); err != nil {
		s.logActivity(ctx, actor, actName, cfg.SiteID, "", "deny", errorCodeOf(err))
		return nil, err
	}
	if err := s.validateReverseTunnelLocalTarget(ctx, cfg.LocalTargetHost, cfg.LocalTargetPort); err != nil {
		s.logActivity(ctx, actor, actName, cfg.SiteID, "", "deny", errorCodeOf(err))
		return nil, err
	}
	if err := store.ValidateReverseTunnel(cfg); err != nil {
		vErr := fmt.Errorf("%w: %w", tunnelproxy.ErrInvalidConfig, err)
		s.logActivity(ctx, actor, actName, cfg.SiteID, "", "deny", errorCodeOf(vErr))
		return nil, vErr
	}
	s.topologyWriteMu.Lock()
	if err := s.validateProxySiteTarget(s.topology.Load(), "", cfg.SiteID); err != nil {
		s.topologyWriteMu.Unlock()
		s.logActivity(ctx, actor, actName, cfg.SiteID, "", "deny", errorCodeOf(err))
		return nil, err
	}
	created, err := s.store.CreateReverseTunnel(ctx, cfg)
	s.topologyWriteMu.Unlock()
	if err != nil {
		s.logActivity(ctx, actor, actName, cfg.SiteID, "", "deny", errorCodeOf(err))
		return nil, err
	}

	var startErrText string
	if created.Enabled && s.reverseTunnels != nil {
		if sess, ok := s.sessions.GetSession(created.SiteID); ok && sess != nil && sess.MuxSession() != nil {
			if _, startErr := s.reverseTunnels.Start(ctx, reverseTunnelConfigFromStore(*created)); startErr != nil {
				startErrText = startErr.Error()
			}
		}
	}

	status := s.mergeReverseTunnelStatus(*created, startErrText)
	s.logActivityWithDetails(ctx, actor, actName, created.SiteID, created.ID, "allow", "ok", &store.ActivityDetails{
		Summary: "Created reverse port forward rule",
		Params: map[string]any{
			"tunnel_id":         created.ID,
			"name":              created.Name,
			"site_id":           created.SiteID,
			"remote_bind_host":  created.RemoteBindHost,
			"remote_bind_port":  created.RemoteBindPort,
			"local_target_host": created.LocalTargetHost,
			"local_target_port": created.LocalTargetPort,
			"enabled":           created.Enabled,
		},
		Result: map[string]any{
			"running":    status.Running,
			"bound_port": status.BoundPort,
			"last_error": status.LastError,
		},
		HighRisk: true,
	})
	return &status, nil
}

func (s *Service) DeleteReverseTunnel(ctx context.Context, actor Actor, id string) error {
	actName := "reverse_tunnel.delete"
	if actor.Type == "mcp" {
		actName = "mcp.reverse_tunnel_manage"
	}
	trimmedID := strings.TrimSpace(id)
	existing, err := s.store.GetReverseTunnel(ctx, trimmedID)
	if err != nil {
		s.logActivity(ctx, actor, actName, "", trimmedID, "deny", errorCodeOf(err))
		return err
	}
	if s.reverseTunnels != nil {
		_ = s.reverseTunnels.Stop(trimmedID)
	}
	if err := s.store.DeleteReverseTunnel(ctx, trimmedID); err != nil {
		s.logActivity(ctx, actor, actName, existing.SiteID, trimmedID, "deny", errorCodeOf(err))
		return err
	}
	s.logActivityWithDetails(ctx, actor, actName, existing.SiteID, trimmedID, "allow", "ok", &store.ActivityDetails{
		Summary: "Deleted reverse port forward rule",
		Params: map[string]any{
			"tunnel_id": existing.ID,
			"name":      existing.Name,
			"site_id":   existing.SiteID,
		},
		HighRisk: true,
	})
	return nil
}

func (s *Service) StartReverseTunnel(ctx context.Context, actor Actor, id string) (*tunnelproxy.ReverseTunnelStatus, error) {
	actName := "reverse_tunnel.start"
	if actor.Type == "mcp" {
		actName = "mcp.reverse_tunnel_manage"
	}
	trimmedID := strings.TrimSpace(id)
	cfg, err := s.store.GetReverseTunnel(ctx, trimmedID)
	if err != nil {
		s.logActivity(ctx, actor, actName, "", trimmedID, "deny", errorCodeOf(err))
		return nil, err
	}
	if err := s.validateReverseTunnelLocalTarget(ctx, cfg.LocalTargetHost, cfg.LocalTargetPort); err != nil {
		s.logActivity(ctx, actor, actName, cfg.SiteID, trimmedID, "deny", errorCodeOf(err))
		return nil, err
	}
	if err := s.validateProxySiteTarget(s.topology.Load(), "", cfg.SiteID); err != nil {
		s.logActivity(ctx, actor, actName, cfg.SiteID, trimmedID, "deny", errorCodeOf(err))
		return nil, err
	}
	if s.reverseTunnels == nil {
		return nil, fmt.Errorf("%w: reverse tunnel manager not initialized", ErrInvalidInput)
	}
	st, err := s.reverseTunnels.Start(ctx, reverseTunnelConfigFromStore(*cfg))
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, cfg.SiteID, trimmedID, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:  "Failed to start reverse port forward rule",
			Params:   map[string]any{"tunnel_id": cfg.ID, "site_id": cfg.SiteID},
			Result:   errorResultDetails(err),
			HighRisk: true,
		})
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, actName, cfg.SiteID, trimmedID, "allow", "ok", &store.ActivityDetails{
		Summary: "Started reverse port forward rule",
		Params: map[string]any{
			"tunnel_id":         cfg.ID,
			"site_id":           cfg.SiteID,
			"remote_bind_host":  cfg.RemoteBindHost,
			"remote_bind_port":  cfg.RemoteBindPort,
			"local_target_host": cfg.LocalTargetHost,
			"local_target_port": cfg.LocalTargetPort,
		},
		Result: map[string]any{
			"running":    st.Running,
			"bound_port": st.BoundPort,
		},
		HighRisk: true,
	})
	return &st, nil
}

func (s *Service) StopReverseTunnel(ctx context.Context, actor Actor, id string) (*tunnelproxy.ReverseTunnelStatus, error) {
	actName := "reverse_tunnel.stop"
	if actor.Type == "mcp" {
		actName = "mcp.reverse_tunnel_manage"
	}
	trimmedID := strings.TrimSpace(id)
	cfg, err := s.store.GetReverseTunnel(ctx, trimmedID)
	if err != nil {
		s.logActivity(ctx, actor, actName, "", trimmedID, "deny", errorCodeOf(err))
		return nil, err
	}
	if s.reverseTunnels != nil {
		_ = s.reverseTunnels.Stop(trimmedID)
	}
	status := s.mergeReverseTunnelStatus(*cfg, "")
	s.logActivityWithDetails(ctx, actor, actName, cfg.SiteID, trimmedID, "allow", "ok", &store.ActivityDetails{
		Summary: "Stopped reverse port forward rule",
		Params: map[string]any{
			"tunnel_id": cfg.ID,
			"site_id":   cfg.SiteID,
		},
		HighRisk: true,
	})
	return &status, nil
}

func (s *Service) autoStartReverseTunnels(ctx context.Context) {
	if s == nil || s.store == nil || s.reverseTunnels == nil {
		return
	}
	items, err := s.store.ListReverseTunnels(ctx)
	if err != nil {
		return
	}
	for _, cfg := range items {
		if !cfg.Enabled {
			continue
		}
		if err := s.validateReverseTunnelLocalTarget(ctx, cfg.LocalTargetHost, cfg.LocalTargetPort); err != nil {
			log.Printf("reverse tunnel auto-start skipped for %s (%s): %v", cfg.ID, cfg.Name, err)
			continue
		}
		if err := s.validateProxySiteTarget(s.topology.Load(), "", cfg.SiteID); err != nil {
			log.Printf("reverse tunnel auto-start skipped for %s (%s): %v", cfg.ID, cfg.Name, err)
			continue
		}
		if _, err := s.reverseTunnels.Start(ctx, reverseTunnelConfigFromStore(cfg)); err != nil {
			log.Printf("reverse tunnel auto-start failed for %s (%s): %v", cfg.ID, cfg.Name, err)
		}
	}
}
