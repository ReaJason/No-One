package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"noone/internal/portscan"
	"noone/internal/store"
)

type PortScanPresetInput struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	RiskLevel   string `json:"risk_level"`
	Ports       []int  `json:"ports,omitempty"`
	PortsExpr   string `json:"ports_expr,omitempty"`
}

func presetFromRecord(rec store.PortScanPresetRecord) portscan.RiskPortPreset {
	return portscan.RiskPortPreset{
		ID:          rec.ID,
		Name:        rec.Name,
		Description: rec.Description,
		RiskLevel:   rec.RiskLevel,
		Ports:       append([]int(nil), rec.Ports...),
		Builtin:     rec.Builtin,
		SortOrder:   rec.SortOrder,
		CreatedAt:   rec.CreatedAt,
		UpdatedAt:   rec.UpdatedAt,
	}
}

func normalizePresetInput(in PortScanPresetInput) (name, description, riskLevel string, ports []int, err error) {
	name = strings.TrimSpace(in.Name)
	if name == "" {
		return "", "", "", nil, fmt.Errorf("%w: preset name is required", ErrInvalidInput)
	}
	if utf8.RuneCountInString(name) > 64 {
		return "", "", "", nil, fmt.Errorf("%w: preset name must be at most 64 characters", ErrInvalidInput)
	}
	description = strings.TrimSpace(in.Description)
	if utf8.RuneCountInString(description) > 200 {
		return "", "", "", nil, fmt.Errorf("%w: preset description must be at most 200 characters", ErrInvalidInput)
	}
	riskRaw := strings.TrimSpace(in.RiskLevel)
	if riskRaw == "" {
		riskRaw = "high"
	}
	riskLevel, err = portscan.NormalizeRiskLevel(riskRaw)
	if err != nil {
		return "", "", "", nil, fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}

	seen := make(map[int]struct{}, len(in.Ports))
	addPort := func(p int) error {
		if p < 1 || p > 65535 {
			return fmt.Errorf("%w: port %d out of range [1, 65535]", ErrInvalidInput, p)
		}
		seen[p] = struct{}{}
		if len(seen) > portscan.MaxPorts {
			return fmt.Errorf("%w: preset port count exceeds maximum (%d)", ErrInvalidInput, portscan.MaxPorts)
		}
		return nil
	}
	for _, p := range in.Ports {
		if err := addPort(p); err != nil {
			return "", "", "", nil, err
		}
	}
	exprPorts, err := portscan.ParsePortsExpr(in.PortsExpr)
	if err != nil {
		return "", "", "", nil, fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	for _, p := range exprPorts {
		if err := addPort(p); err != nil {
			return "", "", "", nil, err
		}
	}
	if len(seen) == 0 {
		return "", "", "", nil, fmt.Errorf("%w: at least one port is required", ErrInvalidInput)
	}
	ports = make([]int, 0, len(seen))
	for p := range seen {
		ports = append(ports, p)
	}
	slices.Sort(ports)
	return name, description, riskLevel, ports, nil
}

func (s *Service) ListPortScanPresets(ctx context.Context) ([]portscan.RiskPortPreset, error) {
	records, err := s.store.ListPortScanPresets(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]portscan.RiskPortPreset, 0, len(records))
	for _, rec := range records {
		out = append(out, presetFromRecord(rec))
	}
	return out, nil
}

func (s *Service) EffectiveRiskPortCatalog(ctx context.Context) ([]portscan.RiskPortSpec, []portscan.RiskPortPreset, error) {
	presets, err := s.ListPortScanPresets(ctx)
	if err != nil {
		return nil, nil, err
	}
	if len(presets) == 0 {
		return portscan.CommonRiskPorts(), presets, nil
	}
	return portscan.EffectiveCatalogFromPresets(presets), presets, nil
}

func (s *Service) CreatePortScanPreset(ctx context.Context, actor Actor, in PortScanPresetInput) (*portscan.RiskPortPreset, error) {
	name, desc, riskLevel, ports, err := normalizePresetInput(in)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "portscan.preset.create", "", name, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Create risk port preset rejected",
			Result:  errorResultDetails(err),
		})
		return nil, err
	}

	existing, err := s.store.ListPortScanPresets(ctx)
	if err != nil {
		return nil, err
	}
	maxOrder := 50
	for _, rec := range existing {
		if rec.SortOrder > maxOrder {
			maxOrder = rec.SortOrder
		}
	}

	var rnd [6]byte
	_, _ = rand.Read(rnd[:])
	now := time.Now().UTC().Format(time.RFC3339Nano)
	rec := store.PortScanPresetRecord{
		ID:          "preset_" + hex.EncodeToString(rnd[:]),
		Name:        name,
		Description: desc,
		RiskLevel:   riskLevel,
		Ports:       ports,
		Builtin:     false,
		SortOrder:   maxOrder + 10,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := s.store.CreatePortScanPreset(ctx, rec); err != nil {
		s.logActivityWithDetails(ctx, actor, "portscan.preset.create", "", name, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Create risk port preset failed",
			Result:  errorResultDetails(err),
		})
		return nil, err
	}

	s.logActivityWithDetails(ctx, actor, "portscan.preset.create", "", rec.ID, "allow", "ok", &store.ActivityDetails{
		Summary: fmt.Sprintf("Created risk port preset %q (%d ports)", rec.Name, len(rec.Ports)),
		Params: map[string]any{
			"name":       rec.Name,
			"risk_level": rec.RiskLevel,
			"port_count": len(rec.Ports),
		},
	})
	out := presetFromRecord(rec)
	return &out, nil
}

func (s *Service) UpdatePortScanPreset(ctx context.Context, actor Actor, id string, in PortScanPresetInput) (*portscan.RiskPortPreset, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		err := fmt.Errorf("%w: preset id is required", ErrInvalidInput)
		s.logActivityWithDetails(ctx, actor, "portscan.preset.update", "", id, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Update risk port preset rejected",
			Result:  errorResultDetails(err),
		})
		return nil, err
	}
	cur, err := s.store.GetPortScanPreset(ctx, id)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "portscan.preset.update", "", id, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Update risk port preset failed",
			Result:  errorResultDetails(err),
		})
		return nil, err
	}

	name, desc, riskLevel, ports, err := normalizePresetInput(in)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "portscan.preset.update", "", id, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Update risk port preset rejected",
			Result:  errorResultDetails(err),
		})
		return nil, err
	}

	cur.Name = name
	cur.Description = desc
	cur.RiskLevel = riskLevel
	cur.Ports = ports
	cur.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if err := s.store.UpdatePortScanPreset(ctx, *cur); err != nil {
		s.logActivityWithDetails(ctx, actor, "portscan.preset.update", "", id, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Update risk port preset failed",
			Result:  errorResultDetails(err),
		})
		return nil, err
	}

	s.logActivityWithDetails(ctx, actor, "portscan.preset.update", "", cur.ID, "allow", "ok", &store.ActivityDetails{
		Summary: fmt.Sprintf("Updated risk port preset %q (%d ports)", cur.Name, len(cur.Ports)),
		Params: map[string]any{
			"name":       cur.Name,
			"risk_level": cur.RiskLevel,
			"port_count": len(cur.Ports),
		},
	})
	out := presetFromRecord(*cur)
	return &out, nil
}

func (s *Service) DeletePortScanPreset(ctx context.Context, actor Actor, id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		err := fmt.Errorf("%w: preset id is required", ErrInvalidInput)
		s.logActivityWithDetails(ctx, actor, "portscan.preset.delete", "", id, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Delete risk port preset rejected",
			Result:  errorResultDetails(err),
		})
		return err
	}
	if err := s.store.DeletePortScanPreset(ctx, id); err != nil {
		s.logActivityWithDetails(ctx, actor, "portscan.preset.delete", "", id, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Delete risk port preset failed",
			Result:  errorResultDetails(err),
		})
		return err
	}
	s.logActivityWithDetails(ctx, actor, "portscan.preset.delete", "", id, "allow", "ok", &store.ActivityDetails{
		Summary: fmt.Sprintf("Deleted risk port preset %s", id),
	})
	return nil
}

func (s *Service) ResetPortScanPresets(ctx context.Context, actor Actor) ([]portscan.RiskPortPreset, error) {
	if err := s.store.ResetBuiltinPortScanPresets(ctx); err != nil {
		s.logActivityWithDetails(ctx, actor, "portscan.preset.reset", "", "", "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Reset built-in risk port presets failed",
			Result:  errorResultDetails(err),
		})
		return nil, err
	}
	presets, err := s.ListPortScanPresets(ctx)
	if err != nil {
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, "portscan.preset.reset", "", "", "allow", "ok", &store.ActivityDetails{
		Summary: fmt.Sprintf("Restored built-in risk port presets (%d total)", len(presets)),
	})
	return presets, nil
}
