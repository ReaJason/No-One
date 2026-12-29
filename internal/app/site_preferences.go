package app

import (
	"context"
	"fmt"

	"noone/internal/store"
)

func (s *Service) GetSiteWorkspacePreferences(ctx context.Context, siteID string) (*store.SiteWorkspacePreferences, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.store.GetSiteWorkspacePreferences(ctx, siteID)
}

func (s *Service) UpdateSiteWorkspacePreferences(
	ctx context.Context,
	siteID string,
	patch store.SiteWorkspacePreferences,
) (*store.SiteWorkspacePreferences, error) {
	s.topologyWriteMu.Lock()
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		s.topologyWriteMu.Unlock()
		return nil, err
	}
	if err := store.ValidateSiteWorkspacePreferencesPatch(patch); err != nil {
		s.topologyWriteMu.Unlock()
		return nil, fmt.Errorf("%w: %s", ErrInvalidInput, err.Error())
	}
	if patch.Connection != nil {
		if err := store.ValidateSiteConnectionPreferencesForEndpoint(*patch.Connection, site.Endpoint); err != nil {
			s.topologyWriteMu.Unlock()
			return nil, fmt.Errorf("%w: %s", ErrInvalidInput, err.Error())
		}
	}
	updated, err := s.store.PatchSiteWorkspacePreferences(ctx, siteID, patch)
	if err != nil {
		s.topologyWriteMu.Unlock()
		return nil, err
	}
	affected := s.rebuildTopologySnapshotLocked(ctx, nil)
	s.topologyWriteMu.Unlock()

	if s.transfers != nil && updated != nil && updated.Files != nil && updated.Files.Transfer != nil {
		tr := updated.Files.Transfer
		if tr.Enabled != nil && !*tr.Enabled {
			s.transfers.SetSiteMaxConcurrency(siteID, 0)
		} else if tr.MaxConcurrentTransfers != nil {
			s.transfers.SetSiteMaxConcurrency(siteID, *tr.MaxConcurrentTransfers)
		}
	}

	s.invalidateAffectedTopologyBranches(ctx, affected)
	return updated, nil
}
