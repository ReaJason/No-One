package app

import (
	"context"
	"fmt"
	"os"
	"strings"

	"noone/internal/buildinfo"
	"noone/internal/store"
	"noone/internal/update"
)

func (s *Service) initUpdateManager() {
	exePath, _ := os.Executable()
	s.updater = update.NewManager(exePath, false)
}

func (s *Service) ConfigureUpdater(desktopGUI bool, onQuit func()) {
	if s.updater == nil {
		return
	}
	s.updater.SetDesktopGUI(desktopGUI)
	s.updater.SetQuitHook(onQuit)
}

func (s *Service) GetUpdateStatus(ctx context.Context) (*update.Status, error) {
	channel, err := s.store.GetUpdateChannel(ctx)
	if err != nil {
		return nil, err
	}
	proxyURL, err := s.store.GetUpdateProxyURL(ctx)
	if err != nil {
		return nil, err
	}
	st := s.updater.Snapshot(channel, proxyURL)
	return &st, nil
}

func (s *Service) SaveUpdateSettings(ctx context.Context, actor Actor, channel, proxyURL string) (*update.Status, error) {
	validChannel, err := update.ValidateChannel(channel)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "settings.updates.update", "", "", "deny", "invalid_input", &store.ActivityDetails{
			Params: map[string]any{"channel": channel, "proxy_url": proxyURL},
			Result: map[string]any{"error_message": err.Error()},
		})
		return nil, fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	validProxy, err := update.ValidateProxyURL(proxyURL)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "settings.updates.update", "", "", "deny", "invalid_input", &store.ActivityDetails{
			Params: map[string]any{"channel": validChannel, "proxy_url": proxyURL},
			Result: map[string]any{"error_message": err.Error()},
		})
		return nil, fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	if err := s.store.SetUpdateChannel(ctx, validChannel); err != nil {
		s.logActivity(ctx, actor, "settings.updates.update", "", "", "deny", errorCodeOf(err))
		return nil, err
	}
	if err := s.store.SetUpdateProxyURL(ctx, validProxy); err != nil {
		s.logActivity(ctx, actor, "settings.updates.update", "", "", "deny", errorCodeOf(err))
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, "settings.updates.update", "", "", "allow", "ok", &store.ActivityDetails{
		Params: map[string]any{
			"channel":   validChannel,
			"proxy_url": validProxy,
		},
	})
	st := s.updater.Snapshot(validChannel, validProxy)
	return &st, nil
}

func (s *Service) CheckForUpdates(ctx context.Context) (*update.Status, error) {
	channel, err := s.store.GetUpdateChannel(ctx)
	if err != nil {
		return nil, err
	}
	proxyURL, err := s.store.GetUpdateProxyURL(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := s.updater.Check(ctx, channel, proxyURL); err != nil {
		return nil, err
	}
	st := s.updater.Snapshot(channel, proxyURL)
	return &st, nil
}

func (s *Service) InstallUpdate(ctx context.Context, actor Actor, targetVersion string, relaunch bool) (*update.InstallResult, error) {
	ver := strings.TrimSpace(targetVersion)
	if ver == "" {
		s.logActivity(ctx, actor, "updates.install", "", "", "deny", "invalid_input")
		return nil, fmt.Errorf("%w: target version is required", ErrInvalidInput)
	}
	target := s.updater.Target()
	if !target.CanSelfUpdate {
		reason := target.SelfUpdateDisabledReason
		if reason == "" {
			reason = "unavailable"
		}
		s.logActivityWithDetails(ctx, actor, "updates.install", "", ver, "deny", "invalid_input", &store.ActivityDetails{
			Params: map[string]any{"version": ver, "relaunch": relaunch, "current_version": buildinfo.EffectiveVersion()},
			Result: map[string]any{"reason": reason},
		})
		return nil, fmt.Errorf("%w: self-update is unavailable (%s)", ErrInvalidInput, reason)
	}
	channel, err := s.store.GetUpdateChannel(ctx)
	if err != nil {
		s.logActivity(ctx, actor, "updates.install", "", ver, "deny", errorCodeOf(err))
		return nil, err
	}
	proxyURL, err := s.store.GetUpdateProxyURL(ctx)
	if err != nil {
		s.logActivity(ctx, actor, "updates.install", "", ver, "deny", errorCodeOf(err))
		return nil, err
	}
	res, err := s.updater.Install(ctx, channel, proxyURL, ver, relaunch)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "updates.install", "", ver, "deny", errorCodeOf(err), &store.ActivityDetails{
			Params: map[string]any{"version": ver, "relaunch": relaunch},
			Result: map[string]any{"error_message": err.Error()},
		})
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, "updates.install", "", ver, "allow", "ok", &store.ActivityDetails{
		Params: map[string]any{"version": ver, "relaunch": relaunch},
		Result: map[string]any{"asset_name": res.AssetName, "target_path": res.TargetPath},
	})
	return res, nil
}
