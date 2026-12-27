package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	AppSettingOpsecEnabled    = "opsec_enabled"
	AppSettingJavaGenJavaPath = "javagen_java_path"
	AppSettingUpdateChannel   = "update_channel"
	AppSettingUpdateAutoCheck = "update_auto_check"
)

func (s *Store) GetAppSetting(ctx context.Context, key string) (string, error) {
	var value string
	err := s.reader().QueryRowContext(ctx, `SELECT value FROM app_settings WHERE key = ?`, strings.TrimSpace(key)).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("get app setting %q: %w", key, err)
	}
	return value, nil
}

func (s *Store) SetAppSetting(ctx context.Context, key, value string) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return errors.New("app setting key is required")
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO app_settings (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, value, time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return fmt.Errorf("set app setting %q: %w", key, err)
	}
	return nil
}

// GetOpsecEnabled returns the workspace OPSEC mode. Missing settings default
// to enabled so a fresh workspace protects operators by default.
func (s *Store) GetOpsecEnabled(ctx context.Context) (bool, error) {
	value, err := s.GetAppSetting(ctx, AppSettingOpsecEnabled)
	if err != nil {
		return true, err
	}
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "1", "true", "on", "yes":
		return true, nil
	case "0", "false", "off", "no":
		return false, nil
	default:
		return true, nil
	}
}

func (s *Store) SetOpsecEnabled(ctx context.Context, enabled bool) error {
	value := "1"
	if !enabled {
		value = "0"
	}
	return s.SetAppSetting(ctx, AppSettingOpsecEnabled, value)
}

func (s *Store) GetJavaGenJavaPath(ctx context.Context) (string, error) {
	value, err := s.GetAppSetting(ctx, AppSettingJavaGenJavaPath)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(value), nil
}

func (s *Store) SetJavaGenJavaPath(ctx context.Context, javaPath string) error {
	return s.SetAppSetting(ctx, AppSettingJavaGenJavaPath, strings.TrimSpace(javaPath))
}

func (s *Store) GetUpdateChannel(ctx context.Context) (string, error) {
	value, err := s.GetAppSetting(ctx, AppSettingUpdateChannel)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(value), nil
}

func (s *Store) SetUpdateChannel(ctx context.Context, channel string) error {
	return s.SetAppSetting(ctx, AppSettingUpdateChannel, strings.TrimSpace(channel))
}

func (s *Store) GetUpdateAutoCheck(ctx context.Context) (bool, error) {
	value, err := s.GetAppSetting(ctx, AppSettingUpdateAutoCheck)
	if err != nil {
		return true, err
	}
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "1", "true", "on", "yes":
		return true, nil
	case "0", "false", "off", "no":
		return false, nil
	default:
		return true, nil
	}
}

func (s *Store) SetUpdateAutoCheck(ctx context.Context, enabled bool) error {
	value := "1"
	if !enabled {
		value = "0"
	}
	return s.SetAppSetting(ctx, AppSettingUpdateAutoCheck, value)
}
