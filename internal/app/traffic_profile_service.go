package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"noone/internal/comm/traffic"
	"noone/internal/store"
)

func (s *Service) ListTrafficProfiles(ctx context.Context) ([]traffic.TrafficProfile, error) {
	records, err := s.store.ListTrafficProfiles(ctx)
	if err != nil {
		return nil, err
	}
	profiles := make([]traffic.TrafficProfile, 0, len(records))
	for _, record := range records {
		var profile traffic.TrafficProfile
		if err := json.Unmarshal([]byte(record.SpecJSON), &profile); err != nil {
			return nil, fmt.Errorf("decode traffic profile %s: %w", record.ID, err)
		}
		profile.ID = record.ID
		profile.Name = record.Name
		profile.Description = record.Description
		profile.Builtin = record.Builtin
		profile.Hash = record.ContractHash
		if strings.TrimSpace(record.Password) != "" {
			profile.Password = record.Password
		}
		if strings.TrimSpace(record.PSKHex) != "" {
			profile.PSKHex = record.PSKHex
		}
		profile = profile.Normalized()
		profiles = append(profiles, profile)
	}
	return profiles, nil
}

func (s *Service) GetTrafficProfile(ctx context.Context, id string) (*traffic.TrafficProfile, error) {
	return s.resolveTrafficProfile(ctx, id)
}

func (s *Service) CreateTrafficProfile(ctx context.Context, profile traffic.TrafficProfile) (*traffic.TrafficProfile, error) {
	if strings.TrimSpace(profile.Name) == "" {
		return nil, fmt.Errorf("%w: traffic profile name is required", ErrInvalidInput)
	}
	withCreds, err := profile.WithCredentials("")
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	profile = withCreds
	if err := profile.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	if strings.TrimSpace(profile.ID) == "" {
		profile.ID = newID("traffic")
	}
	profile.Builtin = false
	withHash, err := profile.WithHash()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	raw, err := json.Marshal(withHash)
	if err != nil {
		return nil, err
	}
	now := nowRFC3339()
	if err := s.store.CreateTrafficProfile(ctx, store.TrafficProfileRecord{
		ID: withHash.ID, Name: withHash.Name, Description: withHash.Description,
		Password: withHash.Password, PSKHex: withHash.PSKHex,
		SpecJSON: string(raw), ContractHash: withHash.Hash, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		return nil, err
	}
	s.logActivity(ctx, AdminActor(), "traffic_profile.create", withHash.ID, "", "allow", "ok")
	return &withHash, nil
}

func (s *Service) UpdateTrafficProfile(ctx context.Context, id string, profile traffic.TrafficProfile) (*traffic.TrafficProfile, error) {
	record, err := s.store.GetTrafficProfile(ctx, id)
	if err != nil {
		return nil, err
	}
	if record.Builtin {
		return nil, fmt.Errorf("%w: cannot modify builtin traffic profile", ErrAccessDenied)
	}
	profile.ID = id
	profile.Builtin = false
	if strings.TrimSpace(profile.Name) == "" {
		return nil, fmt.Errorf("%w: traffic profile name is required", ErrInvalidInput)
	}
	if strings.TrimSpace(profile.Password) == "" && strings.TrimSpace(profile.PSKHex) == "" {
		profile.Password = record.Password
		profile.PSKHex = record.PSKHex
	}
	withCreds, err := profile.WithCredentials("")
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	profile = withCreds
	if err := profile.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	withHash, err := profile.WithHash()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	raw, err := json.Marshal(withHash)
	if err != nil {
		return nil, err
	}
	s.topologyWriteMu.Lock()
	refCount, err := s.store.CountSitesByTrafficProfile(ctx, id)
	if err != nil {
		s.topologyWriteMu.Unlock()
		return nil, err
	}
	if refCount > 0 {
		s.topologyWriteMu.Unlock()
		s.logActivity(ctx, AdminActor(), "traffic_profile.update", id, "", "deny", "traffic_profile_in_use")
		return nil, fmt.Errorf("%w: %s is referenced by %d site(s)", store.ErrTrafficProfileInUse, id, refCount)
	}
	if err := s.store.UpdateTrafficProfile(ctx, store.TrafficProfileRecord{
		ID: id, Name: withHash.Name, Description: withHash.Description,
		Password: withHash.Password, PSKHex: withHash.PSKHex,
		SpecJSON: string(raw), ContractHash: withHash.Hash, UpdatedAt: nowRFC3339(),
	}); err != nil {
		s.topologyWriteMu.Unlock()
		if errors.Is(err, store.ErrTrafficProfileInUse) {
			s.logActivity(ctx, AdminActor(), "traffic_profile.update", id, "", "deny", "traffic_profile_in_use")
		}
		return nil, err
	}
	affected := s.rebuildTopologySnapshotLocked(ctx, nil)
	s.topologyWriteMu.Unlock()
	s.invalidateAffectedTopologyBranches(ctx, affected)
	s.logActivity(ctx, AdminActor(), "traffic_profile.update", id, "", "allow", "ok")
	return &withHash, nil
}

func (s *Service) UpdateTrafficProfilePassword(ctx context.Context, id, password string, rotate bool) (*traffic.TrafficProfile, error) {
	profile, err := s.resolveTrafficProfile(ctx, id)
	if err != nil {
		return nil, err
	}
	nextPassword := strings.TrimSpace(password)
	if rotate {
		nextPassword, err = traffic.GenerateProfilePassword()
		if err != nil {
			return nil, err
		}
	} else if nextPassword == "" {
		return nil, fmt.Errorf("%w: connection password is required", ErrInvalidInput)
	}
	_, pskHex, err := traffic.DerivePSKFromPassword(nextPassword)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	profile.Password = nextPassword
	profile.PSKHex = pskHex
	withHash, err := profile.WithHash()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	raw, err := json.Marshal(withHash)
	if err != nil {
		return nil, err
	}
	s.topologyWriteMu.Lock()
	if err := s.store.UpdateTrafficProfileCredentials(ctx, id, withHash.Password, withHash.PSKHex, string(raw), nowRFC3339()); err != nil {
		s.topologyWriteMu.Unlock()
		if errors.Is(err, store.ErrTrafficProfileInUse) {
			s.logActivity(ctx, AdminActor(), "traffic_profile.update_password", id, "", "deny", "traffic_profile_in_use")
		}
		return nil, err
	}
	affected := s.rebuildTopologySnapshotLocked(ctx, nil)
	s.topologyWriteMu.Unlock()
	s.invalidateAffectedTopologyBranches(ctx, affected)
	s.logActivityWithDetails(ctx, AdminActor(), "traffic_profile.update_password", id, "", "allow", "ok", &store.ActivityDetails{
		Summary: "Updated traffic profile connection password",
		Params: map[string]any{
			"traffic_profile_id": id,
			"rotate":             rotate,
		},
		Result: map[string]any{
			"traffic_profile_id": id,
		},
		HighRisk: true,
	})
	return &withHash, nil
}

func (s *Service) DeleteTrafficProfile(ctx context.Context, id string) error {
	record, err := s.store.GetTrafficProfile(ctx, id)
	if err != nil {
		return err
	}
	if record.Builtin {
		return fmt.Errorf("%w: cannot delete builtin traffic profile", ErrAccessDenied)
	}
	if err := s.store.DeleteTrafficProfile(ctx, id); err != nil {
		if errors.Is(err, store.ErrTrafficProfileInUse) {
			s.logActivity(ctx, AdminActor(), "traffic_profile.delete", id, "", "deny", "traffic_profile_in_use")
		}
		return err
	}
	s.logActivity(ctx, AdminActor(), "traffic_profile.delete", id, "", "allow", "ok")
	return nil
}

func (s *Service) PreviewTrafficProfile(profile traffic.TrafficProfile, sample []byte, now time.Time) (traffic.HTTPExchangePreview, error) {
	preview, err := traffic.PreviewHTTPExchange(profile, sample, now)
	if err != nil {
		return traffic.HTTPExchangePreview{}, fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	return preview, nil
}
