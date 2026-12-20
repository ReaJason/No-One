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
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return nil, err
	}
	if err := store.ValidateSiteWorkspacePreferencesPatch(patch); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrInvalidInput, err.Error())
	}
	if patch.Connection != nil {
		if err := store.ValidateSiteConnectionPreferencesForEndpoint(*patch.Connection, site.Endpoint); err != nil {
			return nil, fmt.Errorf("%w: %s", ErrInvalidInput, err.Error())
		}
	}
	return s.store.PatchSiteWorkspacePreferences(ctx, siteID, patch)
}
