package privilege

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"noone/internal/assets"
	"noone/internal/cmdexec"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
	"noone/internal/store"
)

const (
	defaultPlatform           = assets.OSWindows
	tokenPrivilegeImpersonate = "SeImpersonatePrivilege"
	recoveryPollInterval      = 150 * time.Millisecond
	recoveryNoneSettle        = 600 * time.Millisecond
	cleanupAfterRecovery      = 2 * time.Second
	cleanupAfterCancel        = DefaultElevateTimeout * time.Millisecond
)

type Manager struct {
	backend Backend
	store   *store.Store
	core    *coreClient
	now     func() time.Time

	mu               sync.Mutex
	activeKeys       map[string]bool
	activeElevations map[string]int
	preferencesMu    sync.Mutex
}

func NewManager(backend Backend, st *store.Store) *Manager {
	return &Manager{
		backend:          backend,
		store:            st,
		core:             &coreClient{backend: backend},
		now:              time.Now,
		activeKeys:       make(map[string]bool),
		activeElevations: make(map[string]int),
	}
}

func (m *Manager) Status(ctx context.Context, siteID string) (*PrivilegeView, error) {
	target, err := m.backend.PrivTargetContext(ctx, siteID)
	if err != nil {
		return nil, err
	}
	view := m.baseView(siteID, target, ElevateRequest{})
	if m.isElevating(siteID) {
		view.Status = StatusElevating
		return m.finalizeView(ctx, siteID, &view)
	}
	if target.ExistingRoot {
		view.Status = StatusElevated
		view.Identity = target.ExistingRootIdentity()
		view.Scope = "host"
		view.Technique = ExecutorExistingRoot
		view.ExecutorKind = ExecutorExistingRoot
		if !siteSupportsWindowsPrivilege(target) {
			view.DiagnosticBuild = 0
			view.Candidates = []ChainCandidate{}
		}
		return m.finalizeView(ctx, siteID, &view)
	}
	if !siteSupportsWindowsPrivilege(target) {
		view.Status = StatusUnsupported
		view.DiagnosticBuild = 0
		return m.finalizeView(ctx, siteID, &view)
	}
	snapshot, err := m.loadSnapshot(ctx, siteID)
	if err != nil {
		return nil, err
	}
	if snapshot == nil {
		view.Status = StatusNone
		return m.finalizeView(ctx, siteID, &view)
	}
	view.applySnapshot(snapshot)
	if snapshot.Status != StatusElevated {
		return m.finalizeView(ctx, siteID, &view)
	}
	verified, err := m.verifyElevated(ctx, siteID, target, snapshot, view)
	if err != nil {
		return nil, err
	}
	return m.finalizeView(ctx, siteID, verified)
}

func (m *Manager) Elevate(ctx context.Context, siteID string, req ElevateRequest) (*ElevateResponse, error) {
	explicitChains := req.Chains != nil
	requestedChains, err := normalizeRequestedChains(req.Chains)
	if err != nil {
		return nil, err
	}
	req.Chains = requestedChains
	target, err := m.backend.PrivTargetContext(ctx, siteID)
	if err != nil {
		return nil, err
	}
	if target.ExistingRoot {
		return nil, NewError(CodeAlreadyElevated, "target process already runs with an elevated identity", false, map[string]any{
			"identity":      target.ExistingRootIdentity(),
			"executor_kind": ExecutorExistingRoot,
		})
	}
	if !siteSupportsWindowsPrivilege(target) {
		return nil, NewError(CodeElevationUnsupported, "privilege runtime supports Windows .NET and Java targets only", false, nil)
	}

	host, bootID, err := m.backend.PrivConnectionIdentity(ctx, siteID)
	if err != nil {
		return nil, err
	}
	release, ok := m.tryAcquire(lockKey(host, bootID), siteID, true)
	if !ok {
		return nil, NewError(CodeWorkerBusy, "another privilege operation is running for this target process", true, nil)
	}
	defer release()

	snapshot, err := m.loadSnapshot(ctx, siteID)
	if err != nil {
		return nil, err
	}
	if snapshot != nil && snapshot.Status == StatusElevated {
		base := m.baseView(siteID, target, req)
		base.applySnapshot(snapshot)
		verified, verifyErr := m.verifyElevated(ctx, siteID, target, snapshot, base)
		if verifyErr != nil {
			return nil, verifyErr
		}
		if verified.Status == StatusElevated {
			return nil, NewError(CodeAlreadyElevated, "an active elevated capability already exists", false, map[string]any{
				"capability_id": verified.CapabilityID,
				"technique":     verified.Technique,
			})
		}
		if snapshot.BootInstanceID == "" || bootID == "" || snapshot.BootInstanceID == bootID {
			_, _ = m.core.unelevate(ctx, siteID)
		}
	}

	if explicitChains || req.AllowFileDrop {
		update := PrivilegePreferencesUpdate{}
		if explicitChains {
			update.SelectedChains = &requestedChains
			allowFileDrop := req.AllowFileDrop
			update.AllowFileDrop = &allowFileDrop
		} else if req.AllowFileDrop {
			allowFileDrop := true
			update.AllowFileDrop = &allowFileDrop
		}
		if _, err := m.applyPreferencesUpdate(ctx, siteID, update); err != nil {
			return nil, err
		}
	}

	candidates := m.buildCandidates(target, req)
	view := m.newView(siteID, target, candidates, StatusNone)
	eligible := make([]ChainCandidate, 0, len(candidates))
	for _, candidate := range candidates {
		if candidate.Eligible {
			eligible = append(eligible, candidate)
		}
	}
	if len(eligible) == 0 {
		view.LastErrorCode = CodeAllChainsFailed
		view.LastErrorMessage = "no eligible privilege chain matched the target context"
		persisted, err := m.persistNone(ctx, siteID, view.LastErrorCode, view.LastErrorMessage)
		if err != nil {
			return nil, err
		}
		persisted, err = m.finalizeView(ctx, siteID, persisted)
		if err != nil {
			return nil, err
		}
		persisted.Candidates = candidates
		persisted.DiagnosticBuild = target.WindowsBuild
		return &ElevateResponse{PrivilegeView: *persisted, Attempts: []ChainAttempt{}, ErrorCode: CodeAllChainsFailed}, nil
	}

	totalCtx, cancelTotal := context.WithTimeout(ctx, TotalElevateTimeout*time.Millisecond)
	defer cancelTotal()
	attempts := make([]ChainAttempt, 0, len(eligible))
	lastCode := CodeAllChainsFailed
	lastMessage := "all privilege chains failed"
	for _, candidate := range eligible {
		if totalCtx.Err() != nil {
			lastCode = CodeElevationTimeout
			lastMessage = "privilege elevation exceeded the total time budget"
			break
		}
		if ctx.Err() != nil {
			m.cleanupRemoteElevation(ctx, siteID, cleanupAfterCancel)
			_ = m.persistNoneWithContext(ctx, siteID, "canceled", "privilege elevation was canceled")
			return nil, ctx.Err()
		}
		artifact, resolveErr := assets.ResolveWindowsPrivChain(candidate.ChainID)
		if resolveErr != nil {
			attempts = append(attempts, ChainAttempt{
				ChainID:      candidate.ChainID,
				Technique:    candidate.Technique,
				RiskClass:    candidate.RiskClass,
				Status:       "failed",
				ErrorCode:    "chain_asset_unavailable",
				ErrorMessage: resolveErr.Error(),
			})
			lastCode = "chain_asset_unavailable"
			lastMessage = resolveErr.Error()
			continue
		}

		chainTimeout := m.chainTimeout(totalCtx)
		chainCtx, cancelChain := context.WithTimeout(totalCtx, chainTimeout)
		started := time.Now()
		result, callErr := m.core.elevate(chainCtx, siteID, candidate.ChainID, artifact.Payload, uint32(chainTimeout.Milliseconds()))
		cancelChain()
		durationMS := time.Since(started).Milliseconds()

		if ctx.Err() != nil {
			m.cleanupRemoteElevation(ctx, siteID, cleanupAfterCancel)
			_ = m.persistNoneWithContext(ctx, siteID, "canceled", "privilege elevation was canceled")
			return nil, ctx.Err()
		}
		if result != nil && result.BootInstanceID != "" && bootID != "" && result.BootInstanceID != bootID {
			m.markElevationBootChanged(ctx, siteID)
			expired := m.expiredView(siteID, target, candidates, CodeCapabilityExpired, "target boot instance changed during elevation")
			finalized, finalizeErr := m.finalizeView(ctx, siteID, &expired)
			if finalizeErr != nil {
				return nil, finalizeErr
			}
			return &ElevateResponse{
				PrivilegeView: *finalized,
				Attempts: append(attempts, ChainAttempt{
					ChainID:      candidate.ChainID,
					Technique:    candidate.Technique,
					RiskClass:    candidate.RiskClass,
					Status:       "failed",
					ErrorCode:    CodeCapabilityExpired,
					ErrorMessage: "target boot instance changed during elevation",
					DurationMS:   durationMS,
				}),
				ErrorCode: CodeCapabilityExpired,
			}, nil
		}

		failureCode, failureMessage, ambiguous := classifyElevateOutcome(result, callErr)
		if ambiguous {
			recovered := m.tryRecoverRemoteElevation(totalCtx, siteID, target, candidates, candidate, bootID)
			if recovered.Err != nil {
				m.cleanupRemoteElevation(totalCtx, siteID, cleanupAfterRecovery)
				return nil, recovered.Err
			}
			if recovered.BootChanged {
				m.markElevationBootChanged(ctx, siteID)
				message := "target boot instance changed during elevation"
				expired := m.expiredView(siteID, target, candidates, CodeCapabilityExpired, message)
				finalized, finalizeErr := m.finalizeView(ctx, siteID, &expired)
				if finalizeErr != nil {
					return nil, finalizeErr
				}
				return &ElevateResponse{
					PrivilegeView: *finalized,
					Attempts: append(attempts, ChainAttempt{
						ChainID:      candidate.ChainID,
						Technique:    candidate.Technique,
						RiskClass:    candidate.RiskClass,
						Status:       "failed",
						ErrorCode:    CodeCapabilityExpired,
						ErrorMessage: message,
						DurationMS:   time.Since(started).Milliseconds(),
					}),
					ErrorCode: CodeCapabilityExpired,
				}, nil
			}
			if recovered.View != nil {
				attempts = append(attempts, ChainAttempt{
					ChainID:    recovered.Candidate.ChainID,
					Technique:  recovered.Candidate.Technique,
					RiskClass:  recovered.Candidate.RiskClass,
					Status:     "success",
					DurationMS: time.Since(started).Milliseconds(),
				})
				if _, prefErr := m.markElevatedPreferences(ctx, siteID); prefErr != nil {
					return nil, prefErr
				}
				finalized, finalizeErr := m.finalizeView(ctx, siteID, recovered.View)
				if finalizeErr != nil {
					return nil, finalizeErr
				}
				finalized.Candidates = candidates
				finalized.DiagnosticBuild = target.WindowsBuild
				return &ElevateResponse{PrivilegeView: *finalized, Attempts: attempts}, nil
			}
			if recovered.Busy {
				failureCode = CodeWorkerBusy
				failureMessage = "priv.core is still elevating on the target"
			} else {
				m.cleanupRemoteElevation(totalCtx, siteID, cleanupAfterRecovery)
			}
		}
		if failureCode != "" {
			attempts = append(attempts, ChainAttempt{
				ChainID:      candidate.ChainID,
				Technique:    candidate.Technique,
				RiskClass:    candidate.RiskClass,
				Status:       "failed",
				ErrorCode:    failureCode,
				ErrorMessage: failureMessage,
				DurationMS:   durationMS,
			})
			lastCode, lastMessage = failureCode, failureMessage
			if failureCode == CodeWorkerBusy || errors.Is(totalCtx.Err(), context.DeadlineExceeded) {
				break
			}
			continue
		}

		var viewErr error
		view, viewErr = viewFromCoreResult(siteID, target, candidates, candidate, result, bootID)
		if viewErr != nil {
			m.cleanupRemoteElevation(ctx, siteID, cleanupAfterRecovery)
			return nil, viewErr
		}
		persisted, persistErr := m.persistView(ctx, view)
		if persistErr != nil {
			m.cleanupRemoteElevation(ctx, siteID, cleanupAfterRecovery)
			return nil, persistErr
		}
		persisted.Candidates = candidates
		persisted.DiagnosticBuild = target.WindowsBuild
		if _, prefErr := m.markElevatedPreferences(ctx, siteID); prefErr != nil {
			return nil, prefErr
		}
		persisted, persistErr = m.finalizeView(ctx, siteID, persisted)
		if persistErr != nil {
			return nil, persistErr
		}
		persisted.Candidates = candidates
		persisted.DiagnosticBuild = target.WindowsBuild
		attempts = append(attempts, ChainAttempt{
			ChainID:    candidate.ChainID,
			Technique:  candidate.Technique,
			RiskClass:  candidate.RiskClass,
			Status:     "success",
			DurationMS: durationMS,
		})
		return &ElevateResponse{PrivilegeView: *persisted, Attempts: attempts}, nil
	}

	view.Status = StatusNone
	view.LastErrorCode = lastCode
	view.LastErrorMessage = lastMessage
	persisted, persistErr := m.persistNone(ctx, siteID, lastCode, lastMessage)
	if persistErr != nil {
		return nil, persistErr
	}
	persisted, persistErr = m.finalizeView(ctx, siteID, persisted)
	if persistErr != nil {
		return nil, persistErr
	}
	persisted.Candidates = candidates
	persisted.DiagnosticBuild = target.WindowsBuild
	return &ElevateResponse{
		PrivilegeView: *persisted,
		Attempts:      attempts,
		ErrorCode:     lastCode,
	}, nil
}

type recoveredElevation struct {
	View        *PrivilegeView
	Candidate   ChainCandidate
	BootChanged bool
	Busy        bool
	Err         error
}

func classifyElevateOutcome(result *coreResult, callErr error) (string, string, bool) {
	if callErr != nil {
		code, message := privilegeFailure(callErr)
		return code, message, true
	}
	if result == nil {
		return "plugin_exec_failed", "priv.core returned no response", true
	}
	if !result.OK {
		code := result.ErrorCode
		if code == "" {
			code = "chain_failed"
		}
		message := result.ErrorMessage
		if message == "" {
			message = "privilege chain returned no error message"
		}
		switch code {
		case CodeAlreadyElevated, CodeWorkerBusy, CodeElevationTimeout, CodeExecutorLost, "plugin_exec_failed", "timeout":
			return code, message, true
		default:
			return code, message, false
		}
	}
	if strings.TrimSpace(ntlv.ScalarString(result.Fields["capability_id"])) == "" {
		return CodeExecutorLost, "priv.core returned an empty capability identifier", true
	}
	return "", "", false
}

func (m *Manager) tryRecoverRemoteElevation(ctx context.Context, siteID string, target TargetContext, candidates []ChainCandidate, fallback ChainCandidate, bootID string) recoveredElevation {
	deadline := time.Now().Add(DefaultElevateTimeout * time.Millisecond)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	noneSettleUntil := time.Now().Add(recoveryNoneSettle)
	sawBusy := false
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 || ctx.Err() != nil {
			return recoveredElevation{Busy: sawBusy}
		}
		callTimeout := min(remaining, 1500*time.Millisecond)
		callCtx, cancelCall := context.WithTimeout(ctx, callTimeout)
		result, err := m.core.status(callCtx, siteID, "")
		cancelCall()
		if err == nil && result != nil {
			if result.BootInstanceID != "" && bootID != "" && result.BootInstanceID != bootID {
				return recoveredElevation{BootChanged: true}
			}
			if result.OK {
				status := strings.ToLower(strings.TrimSpace(ntlv.ScalarString(result.Fields["status"])))
				capabilityID := strings.TrimSpace(ntlv.ScalarString(result.Fields["capability_id"]))
				busy := status == StatusElevating || scalarBool(result.Fields["busy"])
				if status == StatusElevated && capabilityID != "" {
					matched := matchRecoveredCandidate(candidates, result, fallback)
					view, viewErr := viewFromCoreResult(siteID, target, candidates, matched, result, bootID)
					if viewErr != nil {
						return recoveredElevation{Err: viewErr}
					}
					persisted, persistErr := m.persistView(ctx, view)
					if persistErr != nil {
						return recoveredElevation{Err: persistErr}
					}
					persisted.Candidates = candidates
					persisted.DiagnosticBuild = target.WindowsBuild
					return recoveredElevation{View: persisted, Candidate: matched}
				}
				if busy {
					sawBusy = true
				} else if status == "" || status == StatusNone {
					if !sawBusy && time.Now().Before(noneSettleUntil) {
						if !sleepContext(ctx, recoveryPollInterval) {
							return recoveredElevation{Busy: sawBusy}
						}
						continue
					}
					return recoveredElevation{}
				}
			}
		}
		if !sleepContext(ctx, recoveryPollInterval) {
			return recoveredElevation{Busy: sawBusy}
		}
	}
}

func matchRecoveredCandidate(candidates []ChainCandidate, result *coreResult, fallback ChainCandidate) ChainCandidate {
	if result == nil {
		return fallback
	}
	technique := strings.TrimSpace(ntlv.ScalarString(result.Fields["technique"]))
	if technique != "" {
		for _, candidate := range candidates {
			if strings.EqualFold(candidate.Technique, technique) {
				return candidate
			}
		}
	}
	return fallback
}

func (m *Manager) cleanupRemoteElevation(ctx context.Context, siteID string, budget time.Duration) {
	if budget <= 0 {
		return
	}
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), budget)
	defer cancel()
	for cleanupCtx.Err() == nil {
		remaining := time.Until(deadlineOf(cleanupCtx, time.Now().Add(1500*time.Millisecond)))
		if remaining <= 0 {
			return
		}
		callTimeout := min(remaining, 1500*time.Millisecond)
		callCtx, cancelCall := context.WithTimeout(cleanupCtx, callTimeout)
		result, err := m.core.unelevate(callCtx, siteID)
		cancelCall()
		if err == nil && result != nil && result.OK {
			return
		}
		retryable := err != nil || result == nil || result.ErrorCode == CodeWorkerBusy || result.ErrorCode == CodeElevationTimeout || result.ErrorCode == "timeout"
		if !retryable {
			return
		}
		if !sleepContext(cleanupCtx, recoveryPollInterval) {
			return
		}
	}
}

func (m *Manager) markElevationBootChanged(ctx context.Context, siteID string) {
	_, _ = m.markExpired(context.WithoutCancel(ctx), siteID, CodeCapabilityExpired, "target boot instance changed during elevation")
}

func sleepContext(ctx context.Context, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func deadlineOf(ctx context.Context, fallback time.Time) time.Time {
	deadline, ok := ctx.Deadline()
	if !ok {
		return fallback
	}
	return deadline
}

func (m *Manager) Unelevate(ctx context.Context, siteID string) (*PrivilegeView, error) {
	target, err := m.backend.PrivTargetContext(ctx, siteID)
	if err != nil {
		return nil, err
	}
	if target.ExistingRoot {
		return nil, NewError(CodeCannotUnelevateExistingRoot, "target process already runs with an elevated identity", false, nil)
	}
	if !siteSupportsWindowsPrivilege(target) {
		return nil, NewError(CodeElevationUnsupported, "privilege runtime supports Windows .NET and Java targets only", false, nil)
	}
	host, bootID, err := m.backend.PrivConnectionIdentity(ctx, siteID)
	if err != nil {
		return nil, err
	}
	release, ok := m.tryAcquire(lockKey(host, bootID), siteID, false)
	if !ok {
		return nil, NewError(CodeWorkerBusy, "another privilege operation is running for this target process", true, nil)
	}
	defer release()

	snapshot, err := m.loadSnapshot(ctx, siteID)
	if err != nil {
		return nil, err
	}
	candidates := m.buildCandidates(target, ElevateRequest{})
	if snapshot == nil || (snapshot.Status != StatusElevated && snapshot.CapabilityID == "") {
		persisted, persistErr := m.persistNone(ctx, siteID, "", "")
		if persistErr != nil {
			return nil, persistErr
		}
		persisted, persistErr = m.finalizeView(ctx, siteID, persisted)
		if persistErr != nil {
			return nil, persistErr
		}
		persisted.Candidates = candidates
		persisted.DiagnosticBuild = target.WindowsBuild
		return persisted, nil
	}
	result, callErr := m.core.unelevate(ctx, siteID)
	if callErr != nil {
		return nil, callErr
	}
	if !result.OK {
		return nil, NewError(result.ErrorCode, result.ErrorMessage, false, nil)
	}
	persisted, persistErr := m.persistNone(ctx, siteID, "", "")
	if persistErr != nil {
		return nil, persistErr
	}
	persisted, persistErr = m.finalizeView(ctx, siteID, persisted)
	if persistErr != nil {
		return nil, persistErr
	}
	persisted.Candidates = candidates
	persisted.DiagnosticBuild = target.WindowsBuild
	return persisted, nil
}

func (m *Manager) BindCommandSession(ctx context.Context, siteID, rawIdentity string, base session.EndpointSession) (session.EndpointSession, *CommandMeta, error) {
	identity, err := NormalizeIdentity(strings.TrimSpace(rawIdentity))
	if err != nil {
		return nil, nil, NewError("invalid_input", err.Error(), false, nil)
	}
	if identity == IdentityOriginal {
		identityLabel := ""
		if m.backend != nil {
			target, targetErr := m.backend.PrivTargetContext(ctx, siteID)
			if targetErr != nil {
				return nil, nil, targetErr
			}
			identityLabel = strings.TrimSpace(target.IdentityLabel)
		}
		return base, &CommandMeta{
			RequestedIdentity: IdentityOriginal,
			EffectiveIdentity: IdentityOriginal,
			IdentityLabel:     identityLabel,
			ExecutorKind:      "native",
		}, nil
	}
	target, err := m.backend.PrivTargetContext(ctx, siteID)
	if err != nil {
		return nil, nil, err
	}
	if target.ExistingRoot {
		return base, &CommandMeta{
			RequestedIdentity: identity,
			EffectiveIdentity: IdentityElevated,
			IdentityLabel:     target.ExistingRootIdentity(),
			Elevated:          true,
			Scope:             "host",
			ExecutorKind:      ExecutorExistingRoot,
		}, nil
	}
	if !siteSupportsWindowsPrivilege(target) {
		return nil, nil, NewError(CodeElevationUnsupported, "privilege runtime supports Windows .NET and Java targets only", false, nil)
	}

	snapshot, err := m.loadSnapshot(ctx, siteID)
	if err != nil {
		return nil, nil, err
	}
	if snapshot != nil && snapshot.Status == StatusExpired {
		message := snapshot.LastErrorMessage
		if message == "" {
			message = "elevated capability has expired; run elevation again"
		}
		return nil, nil, NewError(CodeCapabilityExpired, message, true, map[string]any{
			"capability_id": snapshot.CapabilityID,
		})
	}
	if snapshot != nil && snapshot.Status == StatusElevated && snapshot.CapabilityID != "" {
		_, bootID, identityErr := m.backend.PrivConnectionIdentity(ctx, siteID)
		if identityErr != nil {
			return nil, nil, identityErr
		}
		if snapshot.BootInstanceID != "" && bootID != "" && snapshot.BootInstanceID != bootID {
			_, _ = m.markExpired(ctx, siteID, CodeCapabilityExpired, "target boot instance changed")
			return nil, nil, NewError(CodeCapabilityExpired, "target boot instance changed", true, nil)
		}
		wrapped := &scopedSession{
			EndpointSession: base,
			manager:         m,
			siteID:          siteID,
			runtime:         strings.ToLower(strings.TrimSpace(target.SiteRuntime)),
			capabilityID:    snapshot.CapabilityID,
			bootInstanceID:  snapshot.BootInstanceID,
		}
		return wrapped, &CommandMeta{
			RequestedIdentity: identity,
			EffectiveIdentity: IdentityElevated,
			IdentityLabel:     strings.TrimSpace(snapshot.Identity),
			Elevated:          true,
			Scope:             snapshot.Scope,
			ExecutorKind:      snapshot.ExecutorKind,
		}, nil
	}
	return nil, nil, NewError(CodeElevationRequired, "no active elevated capability; run elevation first", false, nil)
}

func (m *Manager) CleanupSite(ctx context.Context, siteID, reason string) error {
	if strings.TrimSpace(siteID) == "" {
		return nil
	}
	snapshot, err := m.loadSnapshot(ctx, siteID)
	if err != nil {
		return err
	}
	if snapshot == nil || snapshot.CapabilityID == "" {
		return nil
	}
	target, err := m.backend.PrivTargetContext(ctx, siteID)
	if err != nil {
		return err
	}
	if target.ExistingRoot || snapshot.ExecutorKind == ExecutorExistingRoot {
		return nil
	}
	host, bootID, err := m.backend.PrivConnectionIdentity(ctx, siteID)
	if err != nil {
		_, _ = m.markExpired(context.WithoutCancel(ctx), siteID, CodeExecutorLost, err.Error())
		return err
	}
	release, ok := m.tryAcquire(lockKey(host, bootID), siteID, false)
	if !ok {
		return NewError(CodeWorkerBusy, "another privilege operation is running for this target process", true, nil)
	}
	defer release()

	snapshot, err = m.loadSnapshot(ctx, siteID)
	if err != nil {
		return err
	}
	if snapshot == nil || snapshot.CapabilityID == "" {
		return nil
	}
	result, callErr := m.core.unelevate(ctx, siteID)
	if callErr != nil {
		_, _ = m.markExpired(ctx, siteID, CodeExecutorLost, callErr.Error())
		return callErr
	}
	if !result.OK {
		code := result.ErrorCode
		if code == "" {
			code = CodeExecutorLost
		}
		_, _ = m.markExpired(ctx, siteID, code, result.ErrorMessage)
		return NewError(code, result.ErrorMessage, false, nil)
	}
	_, persistErr := m.persistNone(ctx, siteID, "", "")
	if persistErr != nil {
		return persistErr
	}
	original := IdentityOriginal
	if _, prefErr := m.applyPreferencesUpdate(ctx, siteID, PrivilegePreferencesUpdate{CommandIdentity: &original}); prefErr != nil {
		return prefErr
	}
	_ = reason
	return nil
}

func (m *Manager) CleanupAll(ctx context.Context) {
	if m.store == nil {
		return
	}
	items, err := m.store.ListSitePrivileges(ctx)
	if err != nil {
		return
	}
	for _, item := range items {
		if item.CapabilityID == "" || item.ExecutorKind == ExecutorExistingRoot {
			continue
		}
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), UnelevateTimeout*time.Millisecond)
		_ = m.CleanupSite(cleanupCtx, item.SiteID, "service_shutdown")
		cancel()
	}
}

func (m *Manager) baseView(siteID string, target TargetContext, req ElevateRequest) PrivilegeView {
	candidates := m.buildCandidates(target, req)
	view := m.newView(siteID, target, candidates, StatusNone)
	return view
}

func (m *Manager) newView(siteID string, target TargetContext, candidates []ChainCandidate, status string) PrivilegeView {
	diagBuild := target.WindowsBuild
	if status == StatusUnsupported || !siteSupportsWindowsPrivilege(target) ||
		(strings.TrimSpace(target.Profile.OSFamily) != "" && !strings.EqualFold(strings.TrimSpace(target.Profile.OSFamily), defaultPlatform)) {
		diagBuild = 0
	}
	return PrivilegeView{
		SiteID:          siteID,
		Status:          status,
		Candidates:      candidates,
		UpdatedAt:       m.nowUTC(),
		DiagnosticBuild: diagBuild,
	}
}

func (m *Manager) buildCandidates(target TargetContext, req ElevateRequest) []ChainCandidate {
	selected := make(map[string]bool, len(req.Chains))
	for _, chainID := range req.Chains {
		trimmed := strings.TrimSpace(chainID)
		if trimmed != "" {
			selected[trimmed] = true
		}
	}
	descriptors := assets.ListWindowsPrivChains()
	slices.SortStableFunc(descriptors, func(a, b assets.PrivChainDescriptor) int {
		return cmp.Or(cmp.Compare(b.Priority, a.Priority), cmp.Compare(a.ID, b.ID))
	})
	candidates := make([]ChainCandidate, 0, len(descriptors))
	for _, descriptor := range descriptors {
		candidate := ChainCandidate{
			ChainID:               descriptor.ID,
			Technique:             descriptor.Technique,
			RiskClass:             descriptor.RiskClass,
			Priority:              descriptor.Priority,
			MinBuild:              descriptor.MinBuild,
			MaxBuild:              descriptor.MaxBuild,
			SupportedBuilds:       append([]int(nil), descriptor.SupportedBuilds...),
			RuntimeBuildDiscovery: descriptor.RuntimeBuildDiscovery,
			Eligible:              true,
		}
		switch {
		case !siteSupportsWindowsPrivilege(target):
			candidate.Eligible = false
			candidate.Reason = CodeElevationUnsupported
		case target.Profile.OSFamily != defaultPlatform:
			candidate.Eligible = false
			candidate.Reason = "windows_target_required"
		case target.WindowsBuild == 0:
			candidate.Eligible = false
			candidate.Reason = "unknown_windows_build"
		case !descriptor.RuntimeBuildDiscovery && len(descriptor.SupportedBuilds) > 0 && !slices.Contains(descriptor.SupportedBuilds, target.WindowsBuild):
			candidate.Eligible = false
			candidate.Reason = "windows_build_not_supported"
		case !descriptor.RuntimeBuildDiscovery && len(descriptor.SupportedBuilds) == 0 && (target.WindowsBuild < descriptor.MinBuild || target.WindowsBuild > descriptor.MaxBuild):
			candidate.Eligible = false
			candidate.Reason = "windows_build_out_of_range"
		case len(selected) > 0 && !selected[descriptor.ID]:
			candidate.Eligible = false
			candidate.Reason = "not_selected"
		case descriptor.RiskClass == assets.PrivChainRiskFileDrop && !req.AllowFileDrop && !selected[descriptor.ID]:
			candidate.Eligible = false
			candidate.Reason = "file_drop_disabled"
		case !hasTokenPrivilege(target.TokenPrivileges, target.TokenPrivilegesKnown, tokenPrivilegeImpersonate):
			candidate.Eligible = false
			candidate.Reason = CodeNoImpersonationPrivilege
		}
		candidates = append(candidates, candidate)
	}
	return candidates
}

func (m *Manager) verifyElevated(ctx context.Context, siteID string, target TargetContext, snapshot *store.SitePrivilege, view PrivilegeView) (*PrivilegeView, error) {
	if snapshot.CapabilityID == "" {
		expired, err := m.markExpired(ctx, siteID, CodeCapabilityExpired, "capability identifier is missing")
		if err != nil {
			return nil, err
		}
		expired.Candidates = view.Candidates
		expired.DiagnosticBuild = target.WindowsBuild
		return expired, nil
	}
	_, bootID, err := m.backend.PrivConnectionIdentity(ctx, siteID)
	if err != nil {
		return nil, err
	}
	if snapshot.BootInstanceID != "" && bootID != "" && snapshot.BootInstanceID != bootID {
		expired, markErr := m.markExpired(ctx, siteID, CodeCapabilityExpired, "target boot instance changed")
		if markErr != nil {
			return nil, markErr
		}
		expired.Candidates = view.Candidates
		expired.DiagnosticBuild = target.WindowsBuild
		return expired, nil
	}
	result, err := m.core.status(ctx, siteID, snapshot.CapabilityID)
	if err != nil {
		return nil, err
	}
	if !result.OK {
		code := result.ErrorCode
		if code == "" {
			code = CodeCapabilityExpired
		}
		message := result.ErrorMessage
		if message == "" {
			message = "elevated capability is no longer valid"
		}
		expired, markErr := m.markExpired(ctx, siteID, code, message)
		if markErr != nil {
			return nil, markErr
		}
		expired.Candidates = view.Candidates
		expired.DiagnosticBuild = target.WindowsBuild
		return expired, nil
	}
	view.Status = StatusElevated
	view.CapabilityID = firstNonEmpty(strings.TrimSpace(ntlv.ScalarString(result.Fields["capability_id"])), snapshot.CapabilityID)
	view.Identity = firstNonEmpty(strings.TrimSpace(ntlv.ScalarString(result.Fields["identity"])), snapshot.Identity)
	view.Scope = firstNonEmpty(strings.TrimSpace(ntlv.ScalarString(result.Fields["scope"])), snapshot.Scope)
	view.Technique = firstNonEmpty(strings.TrimSpace(ntlv.ScalarString(result.Fields["technique"])), snapshot.Technique)
	view.ExecutorKind = firstNonEmpty(strings.TrimSpace(ntlv.ScalarString(result.Fields["executor_kind"])), snapshot.ExecutorKind)
	view.BootInstanceID = firstNonEmpty(result.BootInstanceID, snapshot.BootInstanceID)
	view.IdleExpiresAt = firstNonZero(scalarInt64(result.Fields["idle_expires_at"]), snapshot.IdleExpiresAt)
	view.LastErrorCode = ""
	view.LastErrorMessage = ""
	view.UpdatedAt = m.nowUTC()
	persisted, persistErr := m.persistView(ctx, view)
	if persistErr != nil {
		return nil, persistErr
	}
	persisted.Candidates = view.Candidates
	persisted.DiagnosticBuild = target.WindowsBuild
	return persisted, nil
}

func (m *Manager) loadSnapshot(ctx context.Context, siteID string) (*store.SitePrivilege, error) {
	if m.store == nil {
		return nil, nil
	}
	snapshot, err := m.store.GetSitePrivilege(ctx, siteID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	snapshot.ChainID = firstNonEmpty(snapshot.ChainID, chainIDForTechnique(snapshot.Technique))
	return snapshot, nil
}

func (m *Manager) UpdatePreferences(ctx context.Context, siteID string, update PrivilegePreferencesUpdate) (*PrivilegePreferences, error) {
	normalized := update
	if update.CommandIdentity != nil {
		identity, err := NormalizeIdentity(strings.TrimSpace(*update.CommandIdentity))
		if err != nil {
			return nil, NewError("invalid_input", err.Error(), false, nil)
		}
		normalized.CommandIdentity = &identity
	}
	if update.SelectedChains != nil {
		chains, err := normalizeRequestedChains(*update.SelectedChains)
		if err != nil {
			return nil, err
		}
		normalized.SelectedChains = &chains
	}
	preferences, err := m.applyPreferencesUpdate(ctx, siteID, normalized)
	if err != nil {
		return nil, err
	}
	return &preferences, nil
}

func (m *Manager) applyPreferencesUpdate(ctx context.Context, siteID string, update PrivilegePreferencesUpdate) (PrivilegePreferences, error) {
	m.preferencesMu.Lock()
	defer m.preferencesMu.Unlock()
	current, err := m.loadPreferences(ctx, siteID)
	if err != nil {
		return PrivilegePreferences{}, err
	}
	if update.CommandIdentity != nil {
		current.CommandIdentity = *update.CommandIdentity
	}
	if update.SelectedChains != nil {
		current.SelectedChains = append([]string{}, (*update.SelectedChains)...)
	}
	if update.AllowFileDrop != nil {
		current.AllowFileDrop = *update.AllowFileDrop
	}
	current.UpdatedAt = m.nowUTC()
	if m.store == nil {
		return current, nil
	}
	persistCtx, cancel := m.persistContext(ctx)
	defer cancel()
	item, err := m.store.UpsertSitePrivilegePreferences(persistCtx, store.SitePrivilegePreferences{
		SiteID:          siteID,
		CommandIdentity: current.CommandIdentity,
		SelectedChains:  current.SelectedChains,
		AllowFileDrop:   current.AllowFileDrop,
		UpdatedAt:       current.UpdatedAt,
	})
	if err != nil {
		return PrivilegePreferences{}, err
	}
	current.UpdatedAt = item.UpdatedAt
	return current, nil
}

func (m *Manager) loadPreferences(ctx context.Context, siteID string) (PrivilegePreferences, error) {
	preferences, _, err := m.loadPreferencesState(ctx, siteID)
	return preferences, err
}

func (m *Manager) loadPreferencesState(ctx context.Context, siteID string) (PrivilegePreferences, bool, error) {
	if m.store == nil {
		return DefaultPrivilegePreferences(), false, nil
	}
	item, err := m.store.GetSitePrivilegePreferences(ctx, siteID)
	if errors.Is(err, store.ErrNotFound) {
		return DefaultPrivilegePreferences(), false, nil
	}
	if err != nil {
		return PrivilegePreferences{}, false, err
	}
	identity, err := NormalizeIdentity(item.CommandIdentity)
	if err != nil {
		return PrivilegePreferences{}, false, err
	}
	chains := normalizeStoredChains(item.SelectedChains)
	return PrivilegePreferences{
		CommandIdentity: identity,
		SelectedChains:  chains,
		AllowFileDrop:   item.AllowFileDrop,
		UpdatedAt:       item.UpdatedAt,
	}, true, nil
}

func (m *Manager) markElevatedPreferences(ctx context.Context, siteID string) (PrivilegePreferences, error) {
	identity := IdentityElevated
	return m.applyPreferencesUpdate(ctx, siteID, PrivilegePreferencesUpdate{CommandIdentity: &identity})
}

func (m *Manager) finalizeView(ctx context.Context, siteID string, view *PrivilegeView) (*PrivilegeView, error) {
	preferences, stored, err := m.loadPreferencesState(ctx, siteID)
	if err != nil {
		return nil, err
	}
	if view.Status == StatusElevated && !stored {
		identity := IdentityElevated
		preferences, err = m.applyPreferencesUpdate(ctx, siteID, PrivilegePreferencesUpdate{CommandIdentity: &identity})
		if err != nil {
			return nil, err
		}
	} else if view.Status != StatusElevated && preferences.CommandIdentity != IdentityOriginal {
		identity := IdentityOriginal
		preferences, err = m.applyPreferencesUpdate(ctx, siteID, PrivilegePreferencesUpdate{CommandIdentity: &identity})
		if err != nil {
			return nil, err
		}
	}
	view.Preferences = preferences
	return view, nil
}

func (m *Manager) persistView(ctx context.Context, view PrivilegeView) (*PrivilegeView, error) {
	if m.store == nil {
		copied := view
		return &copied, nil
	}
	persistCtx, cancel := m.persistContext(ctx)
	defer cancel()
	item, err := m.store.UpsertSitePrivilege(persistCtx, store.SitePrivilege{
		SiteID:           view.SiteID,
		Status:           view.Status,
		Identity:         view.Identity,
		Scope:            view.Scope,
		Technique:        view.Technique,
		ChainID:          view.ChainID,
		ExecutorKind:     view.ExecutorKind,
		BootInstanceID:   view.BootInstanceID,
		CapabilityID:     view.CapabilityID,
		IdleExpiresAt:    view.IdleExpiresAt,
		LastErrorCode:    view.LastErrorCode,
		LastErrorMessage: view.LastErrorMessage,
		UpdatedAt:        view.UpdatedAt,
	})
	if err != nil {
		return nil, err
	}
	out := view
	out.UpdatedAt = item.UpdatedAt
	return &out, nil
}

func (m *Manager) persistNone(ctx context.Context, siteID, code, message string) (*PrivilegeView, error) {
	view := PrivilegeView{
		SiteID:           siteID,
		Status:           StatusNone,
		LastErrorCode:    code,
		LastErrorMessage: message,
		UpdatedAt:        m.nowUTC(),
	}
	return m.persistView(ctx, view)
}

func (m *Manager) persistNoneWithContext(ctx context.Context, siteID, code, message string) error {
	_, err := m.persistNone(context.WithoutCancel(ctx), siteID, code, message)
	return err
}

func (m *Manager) markExpired(ctx context.Context, siteID, code, message string) (*PrivilegeView, error) {
	snapshot, err := m.loadSnapshot(ctx, siteID)
	if err != nil {
		return nil, err
	}
	view := PrivilegeView{
		SiteID:           siteID,
		Status:           StatusExpired,
		LastErrorCode:    code,
		LastErrorMessage: message,
		UpdatedAt:        m.nowUTC(),
	}
	if snapshot != nil {
		view.Identity = snapshot.Identity
		view.Scope = snapshot.Scope
		view.Technique = snapshot.Technique
		view.ChainID = snapshot.ChainID
		view.ExecutorKind = snapshot.ExecutorKind
		view.BootInstanceID = snapshot.BootInstanceID
		view.CapabilityID = snapshot.CapabilityID
		view.IdleExpiresAt = snapshot.IdleExpiresAt
	}
	return m.persistView(ctx, view)
}

func (m *Manager) persistContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		return context.WithTimeout(context.Background(), 2*time.Second)
	}
	return context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
}

func (m *Manager) expiredView(siteID string, target TargetContext, candidates []ChainCandidate, code, message string) PrivilegeView {
	view := m.newView(siteID, target, candidates, StatusExpired)
	view.LastErrorCode = code
	view.LastErrorMessage = message
	return view
}

func (m *Manager) tryAcquire(key, siteID string, elevating bool) (func(), bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.activeKeys[key] {
		return nil, false
	}
	m.activeKeys[key] = true
	if elevating {
		m.activeElevations[siteID]++
	}
	return func() {
		m.mu.Lock()
		delete(m.activeKeys, key)
		if elevating {
			if m.activeElevations[siteID] <= 1 {
				delete(m.activeElevations, siteID)
			} else {
				m.activeElevations[siteID]--
			}
		}
		m.mu.Unlock()
	}, true
}

func (m *Manager) isElevating(siteID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.activeElevations[siteID] > 0
}

func (m *Manager) chainTimeout(totalCtx context.Context) time.Duration {
	fallback := DefaultElevateTimeout * time.Millisecond
	deadline, ok := totalCtx.Deadline()
	if !ok {
		return fallback
	}
	remaining := time.Until(deadline)
	if remaining <= 0 {
		return time.Millisecond
	}
	if remaining < fallback {
		return remaining
	}
	return fallback
}

func (m *Manager) nowUTC() string {
	return m.now().UTC().Format(time.RFC3339Nano)
}

func (v *PrivilegeView) applySnapshot(snapshot *store.SitePrivilege) {
	v.Status = snapshot.Status
	v.Identity = snapshot.Identity
	v.Scope = snapshot.Scope
	v.Technique = snapshot.Technique
	v.ChainID = firstNonEmpty(snapshot.ChainID, chainIDForTechnique(snapshot.Technique))
	if v.ChainID != "" {
		snapshot.ChainID = v.ChainID
	}
	v.ExecutorKind = snapshot.ExecutorKind
	v.CapabilityID = snapshot.CapabilityID
	v.IdleExpiresAt = snapshot.IdleExpiresAt
	v.BootInstanceID = snapshot.BootInstanceID
	v.LastErrorCode = snapshot.LastErrorCode
	v.LastErrorMessage = snapshot.LastErrorMessage
	v.UpdatedAt = snapshot.UpdatedAt
}

func chainIDForTechnique(technique string) string {
	normalized := strings.TrimSpace(technique)
	if normalized == "" {
		return ""
	}
	for _, descriptor := range assets.ListWindowsPrivChains() {
		if strings.EqualFold(descriptor.Technique, normalized) || strings.EqualFold(descriptor.ID, normalized) {
			return descriptor.ID
		}
	}
	return ""
}

func viewFromCoreResult(siteID string, target TargetContext, candidates []ChainCandidate, candidate ChainCandidate, result *coreResult, bootID string) (PrivilegeView, error) {
	if result == nil {
		return PrivilegeView{}, NewError(CodeExecutorLost, "priv.core returned no capability metadata", true, nil)
	}
	capabilityID := strings.TrimSpace(ntlv.ScalarString(result.Fields["capability_id"]))
	identity := strings.TrimSpace(ntlv.ScalarString(result.Fields["identity"]))
	scope := strings.TrimSpace(ntlv.ScalarString(result.Fields["scope"]))
	executor := strings.TrimSpace(ntlv.ScalarString(result.Fields["executor_kind"]))
	if capabilityID == "" || identity == "" || scope == "" || executor == "" {
		return PrivilegeView{}, NewError(CodeExecutorLost, "priv.core returned incomplete capability metadata", true, nil)
	}
	technique := strings.TrimSpace(ntlv.ScalarString(result.Fields["technique"]))
	if technique == "" {
		technique = candidate.Technique
	}
	viewBoot := firstNonEmpty(result.BootInstanceID, bootID)
	return PrivilegeView{
		SiteID:          siteID,
		Status:          StatusElevated,
		Identity:        identity,
		Scope:           scope,
		Technique:       technique,
		ChainID:         candidate.ChainID,
		ExecutorKind:    executor,
		CapabilityID:    capabilityID,
		IdleExpiresAt:   scalarInt64(result.Fields["idle_expires_at"]),
		BootInstanceID:  viewBoot,
		UpdatedAt:       time.Now().UTC().Format(time.RFC3339Nano),
		DiagnosticBuild: target.WindowsBuild,
		Candidates:      candidates,
	}, nil
}

func normalizeRequestedChains(chains []string) ([]string, error) {
	if len(chains) == 0 {
		return []string{}, nil
	}
	known := make(map[string]bool, len(assets.WindowsPrivChainIDs()))
	for _, id := range assets.WindowsPrivChainIDs() {
		known[id] = true
	}
	normalized := make([]string, 0, len(chains))
	seen := make(map[string]bool, len(chains))
	for _, raw := range chains {
		chainID := strings.TrimSpace(raw)
		if chainID == "" || !known[chainID] {
			return nil, NewError("invalid_input", fmt.Sprintf("unknown privilege chain %q", raw), false, nil)
		}
		if !seen[chainID] {
			seen[chainID] = true
			normalized = append(normalized, chainID)
		}
	}
	return normalized, nil
}

func normalizeStoredChains(chains []string) []string {
	known := make(map[string]bool, len(assets.WindowsPrivChainIDs()))
	for _, id := range assets.WindowsPrivChainIDs() {
		known[id] = true
	}
	normalized := make([]string, 0, len(chains))
	seen := make(map[string]bool, len(chains))
	for _, chainID := range chains {
		if !known[chainID] || seen[chainID] {
			continue
		}
		seen[chainID] = true
		normalized = append(normalized, chainID)
	}
	return normalized
}

func siteSupportsWindowsPrivilege(target TargetContext) bool {
	rt := strings.ToLower(strings.TrimSpace(target.SiteRuntime))
	if rt != "dotnet" && rt != "java" {
		return false
	}
	osFamily := strings.TrimSpace(target.Profile.OSFamily)
	return osFamily == "" || osFamily == assets.OSWindows
}

func hasTokenPrivilege(privileges []string, known bool, required string) bool {
	if !known {
		return true
	}
	for _, privilege := range privileges {
		if strings.EqualFold(strings.TrimSpace(privilege), required) {
			return true
		}
	}
	return false
}

func (t TargetContext) ExistingRootIdentity() string {
	label := strings.TrimSpace(t.IdentityLabel)
	if label != "" {
		return label
	}
	return "root"
}

func privilegeFailure(err error) (string, string) {
	if err == nil {
		return "", ""
	}
	if pe, ok := errors.AsType[*Error](err); ok {
		message := pe.Message
		if message == "" {
			message = pe.Error()
		}
		return pe.Code, message
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return CodeElevationTimeout, "privilege action exceeded its timeout"
	}
	if errors.Is(err, context.Canceled) {
		return "canceled", "privilege action was canceled"
	}
	if se, ok := errors.AsType[*session.SessionError](err); ok {
		message := se.Message
		if message == "" {
			message = se.Error()
		}
		return se.Code, message
	}
	return "elevation_failed", err.Error()
}

func lockKey(host, bootID string) string {
	return strings.ToLower(strings.TrimSpace(host)) + "|" + strings.TrimSpace(bootID)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func firstNonZero(values ...int64) int64 {
	for _, value := range values {
		if value != 0 {
			return value
		}
	}
	return 0
}

type scopedSession struct {
	session.EndpointSession
	manager        *Manager
	siteID         string
	runtime        string
	capabilityID   string
	bootInstanceID string
}

func (s *scopedSession) InvokePlugin(ctx context.Context, req session.PluginExecRequest) (*session.PluginExecResponse, error) {
	if IsInternalPluginID(req.PluginID) {
		return nil, NewError(CodeInternalPlugin, "priv.core is an internal plugin and cannot be invoked through generic plugin APIs", false, nil)
	}
	if !strings.EqualFold(strings.TrimSpace(req.PluginID), cmdexec.PluginID) {
		return s.EndpointSession.InvokePlugin(ctx, req)
	}
	result, err := s.manager.core.exec(ctx, s.siteID, s.capabilityID, req.Args, req.TimeoutMS)
	if err != nil {
		return nil, err
	}
	if result.BootInstanceID != "" && s.bootInstanceID != "" && result.BootInstanceID != s.bootInstanceID {
		_, _ = s.manager.markExpired(context.WithoutCancel(ctx), s.siteID, CodeCapabilityExpired, "target boot instance changed during command execution")
		return nil, NewError(CodeCapabilityExpired, "target boot instance changed during command execution", true, nil)
	}
	if !result.OK && IsExpiredCode(result.ErrorCode) {
		_, _ = s.manager.markExpired(context.WithoutCancel(ctx), s.siteID, result.ErrorCode, result.ErrorMessage)
		return nil, NewError(result.ErrorCode, result.ErrorMessage, true, nil)
	}
	data := make(map[string]any, len(result.Fields)+1)
	maps.Copy(data, result.Fields)
	if _, exists := data["ok"]; !exists {
		data["ok"] = result.OK
	}
	return &session.PluginExecResponse{
		OK:             true,
		Data:           data,
		Runtime:        firstNonEmpty(strings.ToLower(strings.TrimSpace(s.runtime)), "dotnet"),
		PluginID:       cmdexec.PluginID,
		PluginVer:      cmdexec.PluginVer,
		DurationMS:     result.DurationMS,
		BootInstanceID: firstNonEmpty(result.BootInstanceID, s.bootInstanceID),
	}, nil
}

func (s *scopedSession) PluginLoad(ctx context.Context, req session.PluginLoadRequest) (*session.PluginLoadResponse, error) {
	if IsInternalPluginID(req.PluginID) {
		return nil, NewError(CodeInternalPlugin, "priv.core is an internal plugin and cannot be loaded through generic plugin APIs", false, nil)
	}
	return s.EndpointSession.PluginLoad(ctx, req)
}

func (s *scopedSession) PluginUnload(ctx context.Context, pluginID string) (*session.PluginUnloadResponse, error) {
	if IsInternalPluginID(pluginID) {
		return nil, NewError(CodeInternalPlugin, "priv.core is an internal plugin and cannot be unloaded through generic plugin APIs", false, nil)
	}
	return s.EndpointSession.PluginUnload(ctx, pluginID)
}
