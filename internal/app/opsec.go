package app

import (
	"context"

	"noone/internal/opsec"
)

type OpsecStatus struct {
	Enabled       bool              `json:"enabled"`
	PolicyVersion int               `json:"policy_version"`
	Operations    []opsec.Operation `json:"operations"`
}

func (s *Service) opsecStatus(ctx context.Context, enabled bool) *OpsecStatus {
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
	return s.opsecStatus(ctx, enabled), nil
}

func (s *Service) SetOpsecEnabled(ctx context.Context, enabled bool) (*OpsecStatus, error) {
	if err := s.store.SetOpsecEnabled(ctx, enabled); err != nil {
		return nil, err
	}
	return s.opsecStatus(ctx, enabled), nil
}

func (s *Service) OpsecEnabled(ctx context.Context) (bool, error) {
	return s.store.GetOpsecEnabled(ctx)
}
