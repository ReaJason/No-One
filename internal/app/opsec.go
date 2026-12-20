package app

import (
	"context"

	"noone/internal/opsec"
	"noone/internal/store"
)

type OpsecStatus struct {
	Enabled       bool              `json:"enabled"`
	PolicyVersion int               `json:"policy_version"`
	Operations    []opsec.Operation `json:"operations"`
}

func (s *Service) opsecStatus(enabled bool) *OpsecStatus {
	return &OpsecStatus{
		Enabled:       enabled,
		PolicyVersion: opsec.PolicyVersion,
		Operations:    opsec.Catalog(),
	}
}

func (s *Service) GetOpsecStatus(ctx context.Context) (*OpsecStatus, error) {
	enabled, err := s.store.GetOpsecEnabled(ctx)
	if err != nil {
		return nil, err
	}
	return s.opsecStatus(enabled), nil
}

func (s *Service) SetOpsecEnabled(ctx context.Context, actor Actor, enabled bool) (*OpsecStatus, error) {
	if err := s.store.SetOpsecEnabled(ctx, enabled); err != nil {
		s.logActivity(ctx, actor, "settings.opsec.update", "", "", "deny", errorCodeOf(err))
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, "settings.opsec.update", "", "", "allow", "ok", &store.ActivityDetails{
		Params: map[string]any{"enabled": enabled},
	})
	return s.opsecStatus(enabled), nil
}

func (s *Service) OpsecEnabled(ctx context.Context) (bool, error) {
	return s.store.GetOpsecEnabled(ctx)
}
