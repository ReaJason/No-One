package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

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

// StartUpdateAutoCheck periodically checks the configured update channel in the background
// for released desktop builds (10s after launch, then every 6h). It fetches lightweight
// channel metadata only and never downloads large packages without user action.
func (s *Service) StartUpdateAutoCheck(ctx context.Context) {
	if s.updater == nil || !buildinfo.IsReleased(buildinfo.EffectiveVersion()) {
		return
	}
	go func() {
		wait := func(d time.Duration) bool {
			timer := time.NewTimer(d)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return false
			case <-timer.C:
				return true
			}
		}
		if !wait(10 * time.Second) {
			return
		}
		for {
			checkCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
			_, _ = s.CheckForUpdatesWithMode(checkCtx, false)
			cancel()
			if !wait(6 * time.Hour) {
				return
			}
		}
	}()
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
	return s.CheckForUpdatesWithMode(ctx, true)
}

func (s *Service) CheckForUpdatesWithMode(ctx context.Context, manual bool) (*update.Status, error) {
	channel, err := s.store.GetUpdateChannel(ctx)
	if err != nil {
		return nil, err
	}
	proxyURL, err := s.store.GetUpdateProxyURL(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := s.updater.CheckWithManual(ctx, channel, proxyURL, manual); err != nil {
		return nil, err
	}
	st := s.updater.Snapshot(channel, proxyURL)
	return &st, nil
}

func (s *Service) StartInstallUpdate(ctx context.Context, actor Actor, targetVersion string) (*update.Status, error) {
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
			Params: map[string]any{"version": ver, "async": true, "current_version": buildinfo.EffectiveVersion()},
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
	st := s.updater.StartInstall(channel, proxyURL, ver)
	s.logActivityWithDetails(ctx, actor, "updates.install", "", ver, "allow", "ok", &store.ActivityDetails{
		Params: map[string]any{"version": ver, "async": true},
		Result: map[string]any{"phase": st.Progress.Phase},
	})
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

func (s *Service) RelaunchForUpdate(ctx context.Context, actor Actor) error {
	if err := s.updater.Relaunch(); err != nil {
		if errors.Is(err, update.ErrUpdateNotReady) {
			s.logActivityWithDetails(ctx, actor, "updates.relaunch", "", "", "deny", "invalid_input", &store.ActivityDetails{
				Result: map[string]any{"error_message": err.Error()},
			})
			return fmt.Errorf("%w: %w", ErrInvalidInput, err)
		}
		s.logActivityWithDetails(ctx, actor, "updates.relaunch", "", "", "deny", errorCodeOf(err), &store.ActivityDetails{
			Result: map[string]any{"error_message": err.Error()},
		})
		return err
	}
	s.logActivity(ctx, actor, "updates.relaunch", "", "", "allow", "ok")
	return nil
}
