package app

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"noone/internal/assets"
	"noone/internal/cmdexec"
	"noone/internal/comm/handshake"
	"noone/internal/comm/mux"
	"noone/internal/comm/session"
	"noone/internal/javaexec"
	"noone/internal/store"
)

var (
	ptyHelperStageMu sync.Mutex
	ptyHelperStaged  = make(map[*Service]map[string]string)
)

type ptySessionRuntime struct {
	id        string
	siteID    string
	stream    *mux.Stream
	createdAt string
	cols      atomic.Uint32
	rows      atomic.Uint32
	mode      atomic.Value
	pid       atomic.Int64
	shell     atomic.Value
	closed    atomic.Bool
	closedCh  chan struct{}
	writeMu   sync.Mutex
}

func (r *ptySessionRuntime) writeFrame(frame []byte) error {
	if r.closed.Load() {
		return mux.ErrStreamClosed
	}
	r.writeMu.Lock()
	defer r.writeMu.Unlock()
	if r.closed.Load() {
		return mux.ErrStreamClosed
	}
	_, err := r.stream.Write(frame)
	return err
}

func (r *ptySessionRuntime) close() {
	if r.closed.CompareAndSwap(false, true) {
		if r.closedCh != nil {
			close(r.closedCh)
		}
		_ = r.stream.Close()
	}
}

type TerminalPTYSession struct {
	ID      string
	SiteID  string
	service *Service
	runtime *ptySessionRuntime
	events  chan cmdexec.PTYMessage
	closeCh chan struct{}
	done    chan struct{}
	once    sync.Once
}

func (p *TerminalPTYSession) Events() <-chan cmdexec.PTYMessage {
	return p.events
}

func (p *TerminalPTYSession) Done() <-chan struct{} {
	return p.done
}

func (p *TerminalPTYSession) SendInput(raw []byte) error {
	if len(raw) == 0 {
		return nil
	}
	return p.runtime.writeFrame(cmdexec.EncodePTYInputFrame(raw))
}

func (p *TerminalPTYSession) Resize(cols, rows uint16) error {
	frame, err := cmdexec.EncodePTYResizeFrame(cols, rows)
	if err != nil {
		return err
	}
	if err := p.runtime.writeFrame(frame); err != nil {
		return err
	}
	p.runtime.cols.Store(uint32(cols))
	p.runtime.rows.Store(uint32(rows))
	return nil
}

func (p *TerminalPTYSession) SendSignal(sig int, name string) error {
	code, err := cmdexec.NormalizePTYSignal(sig, name)
	if err != nil {
		return err
	}
	return p.runtime.writeFrame(cmdexec.EncodePTYSignalFrame(code))
}

func (p *TerminalPTYSession) Close() error {
	p.once.Do(func() {
		if p.closeCh != nil {
			close(p.closeCh)
		}
		p.service.unregisterPTYSession(p.ID)
		p.runtime.close()
	})
	return nil
}

type ptyChunkWriter struct {
	onFrame func([]byte) error
}

func (w ptyChunkWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	cp := make([]byte, len(p))
	copy(cp, p)
	if err := w.onFrame(cp); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (s *Service) OpenTerminalPTY(ctx context.Context, actor Actor, siteID string, req cmdexec.PTYOpenRequest) (*TerminalPTYSession, error) {
	norm, err := cmdexec.NormalizePTYOpenRequest(req)
	params := map[string]any{
		"cols":                norm.Cols,
		"rows":                norm.Rows,
		"shell":               norm.Shell,
		"cwd":                 norm.Cwd,
		"term":                norm.Term,
		"allow_pipe_fallback": norm.AllowPipeFallback,
	}
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "cmd.pty", siteID, norm.Cwd, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "PTY session rejected due to invalid input",
			Params:     params,
			TargetPath: norm.Cwd,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	if req.EnforceOpsec {
		enabled, opsecErr := s.store.GetOpsecEnabled(ctx)
		if opsecErr != nil {
			enabled = true
		}
		if enabled {
			blockedErr := &cmdexec.Error{
				Code:    cmdexec.CodeOpsecBlocked,
				Message: "OPSEC mode blocked interactive PTY session; disable OPSEC to continue",
			}
			s.logActivityWithDetails(ctx, actor, "cmd.pty", siteID, norm.Cwd, "deny", blockedErr.Code, &store.ActivityDetails{
				Summary:    "Interactive PTY session blocked by OPSEC mode",
				Params:     params,
				TargetPath: norm.Cwd,
				Result:     errorResultDetails(blockedErr),
				HighRisk:   true,
			})
			return nil, blockedErr
		}
	}

	resolved, err := s.resolveActiveSiteAndKeys(ctx, siteID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "cmd.pty", siteID, norm.Cwd, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "PTY session denied or site unavailable",
			Params:     params,
			TargetPath: norm.Cwd,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	rtLower := strings.ToLower(strings.TrimSpace(resolved.Site.Runtime))
	if rtLower == "php" || rtLower == "asp" {
		uerr := &cmdexec.Error{
			Code:    "unsupported_runtime",
			Message: fmt.Sprintf("interactive PTY requires a resident mux-capable runtime (got %q)", resolved.Site.Runtime),
		}
		s.logActivityWithDetails(ctx, actor, "cmd.pty", resolved.Site.ID, norm.Cwd, "deny", uerr.Code, &store.ActivityDetails{
			Summary:    "PTY session unsupported on stateless runtime",
			Params:     params,
			TargetPath: norm.Cwd,
			Result:     errorResultDetails(uerr),
			HighRisk:   true,
		})
		return nil, uerr
	}

	sess, err := s.acquireSiteSession(resolved, s.fileTimeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "cmd.pty", resolved.Site.ID, norm.Cwd, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "PTY session failed to acquire site session",
			Params:     params,
			TargetPath: norm.Cwd,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}

	caps, err := sess.Capabilities(ctx)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "cmd.pty", resolved.Site.ID, norm.Cwd, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "PTY session failed to query capabilities",
			Params:     params,
			TargetPath: norm.Cwd,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	if caps == nil || !caps.Capabilities.MemoryResident {
		uerr := &cmdexec.Error{
			Code:    "unsupported_runtime",
			Message: "interactive PTY requires a memory-resident endpoint",
		}
		s.logActivityWithDetails(ctx, actor, "cmd.pty", resolved.Site.ID, norm.Cwd, "deny", uerr.Code, &store.ActivityDetails{
			Summary:    "PTY session requires memory-resident endpoint",
			Params:     params,
			TargetPath: norm.Cwd,
			Result:     errorResultDetails(uerr),
			HighRisk:   true,
		})
		return nil, uerr
	}

	if sess.MuxSession() == nil {
		var policyPayload []byte
		if hop, ok := s.ResolveHop(resolved.Site.ID); ok && hop != nil && hop.CompiledPolicy != nil {
			policyPayload = hop.CompiledPolicy.BinaryPayload
		}
		if _, _, err := sess.EnsureStreamSession(ctx, session.EnsureStreamOptions{
			PreferredMode:  handshake.TransportMode(resolved.Site.PreferredStreamMode),
			AllowAutoStage: true,
			RecordCooldown: true,
			PolicyPayload:  policyPayload,
		}); err != nil {
			s.logActivityWithDetails(ctx, actor, "cmd.pty", resolved.Site.ID, norm.Cwd, "allow", errorCodeOf(err), &store.ActivityDetails{
				Summary:    "PTY stream transport upgrade failed",
				Params:     params,
				TargetPath: norm.Cwd,
				Result:     errorResultDetails(err),
				HighRisk:   true,
			})
			return nil, err
		}
		if latest, cErr := sess.Capabilities(ctx); cErr == nil && latest != nil {
			caps = latest
		}
	}

	muxSess := sess.MuxSession()
	if muxSess == nil {
		serr := &cmdexec.Error{Code: "stream_unavailable", Message: "mux stream session unavailable for PTY"}
		s.logActivityWithDetails(ctx, actor, "cmd.pty", resolved.Site.ID, norm.Cwd, "allow", serr.Code, &store.ActivityDetails{
			Summary:    "PTY mux session unavailable",
			Params:     params,
			TargetPath: norm.Cwd,
			Result:     errorResultDetails(serr),
			HighRisk:   true,
		})
		return nil, serr
	}
	if hello, hasHello := muxSess.NegotiatedHello(); hasHello && !hello.PTYSupported() {
		uerr := &cmdexec.Error{Code: "unsupported_runtime", Message: "remote endpoint mux engine does not support PTY streams"}
		s.logActivityWithDetails(ctx, actor, "cmd.pty", resolved.Site.ID, norm.Cwd, "deny", uerr.Code, &store.ActivityDetails{
			Summary:    "Endpoint does not support PTY capability",
			Params:     params,
			TargetPath: norm.Cwd,
			Result:     errorResultDetails(uerr),
			HighRisk:   true,
		})
		return nil, uerr
	}

	s.tryAutoStagePTYHelper(ctx, resolved, sess, caps)

	st, err := muxSess.OpenPTYStream(ctx, mux.PtyOpenRequest{
		Cols:              norm.Cols,
		Rows:              norm.Rows,
		Shell:             norm.Shell,
		Cwd:               norm.Cwd,
		Env:               norm.Env,
		Term:              norm.Term,
		AllowPipeFallback: norm.AllowPipeFallback,
	})
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "cmd.pty", resolved.Site.ID, norm.Cwd, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Failed to open PTY stream",
			Params:     params,
			TargetPath: norm.Cwd,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	if err := st.WaitConnected(ctx); err != nil {
		_ = st.Close()
		s.logActivityWithDetails(ctx, actor, "cmd.pty", resolved.Site.ID, norm.Cwd, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "PTY stream connection failed",
			Params:     params,
			TargetPath: norm.Cwd,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}

	ptyID := newID("pty")
	rt := &ptySessionRuntime{
		id:        ptyID,
		siteID:    resolved.Site.ID,
		stream:    st,
		createdAt: nowRFC3339(),
		closedCh:  make(chan struct{}),
	}
	rt.cols.Store(uint32(norm.Cols))
	rt.rows.Store(uint32(norm.Rows))
	rt.mode.Store("pty")
	rt.shell.Store(norm.Shell)
	s.registerPTYSession(rt)

	ptySess := &TerminalPTYSession{
		ID:      ptyID,
		SiteID:  resolved.Site.ID,
		service: s,
		runtime: rt,
		events:  make(chan cmdexec.PTYMessage, 128),
		closeCh: make(chan struct{}),
		done:    make(chan struct{}),
	}

	go func() {
		defer close(ptySess.done)
		defer close(ptySess.events)
		defer ptySess.Close()

		_, readErr := st.WriteTo(ptyChunkWriter{
			onFrame: func(raw []byte) error {
				frame, ferr := cmdexec.DecodePTYDownstreamFrame(raw)
				if ferr != nil {
					return nil //nolint:nilerr // drop malformed PTY downstream frame without aborting stream
				}
				var msg cmdexec.PTYMessage
				switch frame.SubType {
				case cmdexec.PtySubReady:
					msg = cmdexec.PTYMessage{
						Type:  "ready",
						PTYID: ptyID,
					}
					if frame.Ready != nil {
						rt.mode.Store(frame.Ready.PTYMode)
						rt.pid.Store(int64(frame.Ready.PID))
						rt.shell.Store(frame.Ready.Shell)
						if frame.Ready.Cols > 0 {
							rt.cols.Store(uint32(frame.Ready.Cols))
						}
						if frame.Ready.Rows > 0 {
							rt.rows.Store(uint32(frame.Ready.Rows))
						}
						msg.PTYMode = frame.Ready.PTYMode
						msg.PID = frame.Ready.PID
						msg.Shell = frame.Ready.Shell
						msg.Cols = frame.Ready.Cols
						msg.Rows = frame.Ready.Rows
					}
				case cmdexec.PtySubOutput:
					msg = cmdexec.PTYMessage{
						Type:    "output",
						PTYID:   ptyID,
						DataB64: base64.StdEncoding.EncodeToString(frame.Output),
					}
				case cmdexec.PtySubExit:
					code := 0
					errMsg := ""
					if frame.Exit != nil {
						code = int(frame.Exit.ExitCode)
						errMsg = frame.Exit.Message
					}
					msg = cmdexec.PTYMessage{
						Type:     "exit",
						PTYID:    ptyID,
						ExitCode: &code,
						Error:    errMsg,
					}
				default:
					return nil
				}
				select {
				case ptySess.events <- msg:
				case <-ptySess.closeCh:
					return io.EOF
				case <-rt.closedCh:
					return io.EOF
				case <-ptySess.done:
					return io.EOF
				}
				return nil
			},
		})
		if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, mux.ErrStreamClosed) && !rt.closed.Load() {
			errMsg := cmdexec.PTYMessage{
				Type:      "error",
				PTYID:     ptyID,
				ErrorCode: errorCodeOf(readErr),
				Error:     readErr.Error(),
			}
			select {
			case ptySess.events <- errMsg:
			default:
			}
		}
	}()

	s.logActivityWithDetails(ctx, actor, "cmd.pty", resolved.Site.ID, norm.Cwd, "allow", "ok", &store.ActivityDetails{
		Summary:    "Opened interactive PTY session",
		Params:     params,
		TargetPath: norm.Cwd,
		Result: map[string]any{
			"pty_id": ptyID,
			"cols":   norm.Cols,
			"rows":   norm.Rows,
		},
		HighRisk: true,
	})
	return ptySess, nil
}

func (s *Service) ResizeTerminalPTY(ctx context.Context, actor Actor, siteID, ptyID string, cols, rows uint16) error {
	normCols, normRows, err := cmdexec.NormalizePTYSize(cols, rows)
	if err != nil {
		s.logActivity(ctx, actor, "cmd.pty", siteID, ptyID, "deny", errorCodeOf(err))
		return err
	}
	if _, err := s.store.GetSite(ctx, strings.TrimSpace(siteID)); err != nil {
		s.logActivity(ctx, actor, "cmd.pty", siteID, ptyID, "deny", errorCodeOf(err))
		return err
	}
	rt := s.lookupPTYSession(siteID, ptyID)
	if rt == nil {
		s.logActivity(ctx, actor, "cmd.pty", siteID, ptyID, "deny", errorCodeOf(store.ErrNotFound))
		return store.ErrNotFound
	}
	frame, err := cmdexec.EncodePTYResizeFrame(normCols, normRows)
	if err != nil {
		return err
	}
	if err := rt.writeFrame(frame); err != nil {
		s.logActivity(ctx, actor, "cmd.pty", siteID, ptyID, "allow", errorCodeOf(err))
		return err
	}
	rt.cols.Store(uint32(normCols))
	rt.rows.Store(uint32(normRows))
	s.logActivityWithDetails(ctx, actor, "cmd.pty", siteID, ptyID, "allow", "ok", &store.ActivityDetails{
		Summary: "Resized PTY terminal",
		Params:  map[string]any{"pty_id": ptyID, "cols": normCols, "rows": normRows},
	})
	return nil
}

func (s *Service) CloseTerminalPTY(ctx context.Context, actor Actor, siteID, ptyID string) error {
	if _, err := s.store.GetSite(ctx, strings.TrimSpace(siteID)); err != nil {
		s.logActivity(ctx, actor, "cmd.pty", siteID, ptyID, "deny", errorCodeOf(err))
		return err
	}
	rt := s.lookupPTYSession(siteID, ptyID)
	if rt == nil {
		s.logActivity(ctx, actor, "cmd.pty", siteID, ptyID, "deny", errorCodeOf(store.ErrNotFound))
		return store.ErrNotFound
	}
	s.unregisterPTYSession(rt.id)
	rt.close()
	s.logActivityWithDetails(ctx, actor, "cmd.pty", siteID, ptyID, "allow", "ok", &store.ActivityDetails{
		Summary: "Closed PTY terminal session",
		Params:  map[string]any{"pty_id": ptyID},
	})
	return nil
}

func (s *Service) registerPTYSession(rt *ptySessionRuntime) {
	if s == nil || rt == nil {
		return
	}
	s.ptyMu.Lock()
	if s.ptySessions == nil {
		s.ptySessions = make(map[string]*ptySessionRuntime)
	}
	s.ptySessions[rt.id] = rt
	s.ptyMu.Unlock()
}

func (s *Service) unregisterPTYSession(ptyID string) {
	if s == nil || strings.TrimSpace(ptyID) == "" {
		return
	}
	s.ptyMu.Lock()
	delete(s.ptySessions, strings.TrimSpace(ptyID))
	s.ptyMu.Unlock()
}

func (s *Service) lookupPTYSession(siteID, ptyID string) *ptySessionRuntime {
	if s == nil {
		return nil
	}
	s.ptyMu.Lock()
	rt := s.ptySessions[strings.TrimSpace(ptyID)]
	s.ptyMu.Unlock()
	if rt == nil || rt.siteID != strings.TrimSpace(siteID) {
		return nil
	}
	return rt
}

func (s *Service) isPTYHelperStaged(siteID, bootInstanceID string) bool {
	if s == nil || siteID == "" {
		return false
	}
	ptyHelperStageMu.Lock()
	defer ptyHelperStageMu.Unlock()
	siteMap := ptyHelperStaged[s]
	if siteMap == nil {
		return false
	}
	stagedBoot, ok := siteMap[siteID]
	if !ok {
		return false
	}
	if stagedBoot != bootInstanceID {
		delete(siteMap, siteID)
		return false
	}
	return true
}

func (s *Service) markPTYHelperStaged(siteID, bootInstanceID string) {
	if s == nil || siteID == "" {
		return
	}
	ptyHelperStageMu.Lock()
	defer ptyHelperStageMu.Unlock()
	siteMap := ptyHelperStaged[s]
	if siteMap == nil {
		siteMap = make(map[string]string)
		ptyHelperStaged[s] = siteMap
	}
	siteMap[siteID] = bootInstanceID
}

func (s *Service) clearSitePTYHelperStaged(siteID string) {
	if s == nil || siteID == "" {
		return
	}
	ptyHelperStageMu.Lock()
	defer ptyHelperStageMu.Unlock()
	if siteMap := ptyHelperStaged[s]; siteMap != nil {
		delete(siteMap, siteID)
		if len(siteMap) == 0 {
			delete(ptyHelperStaged, s)
		}
	}
}

func (s *Service) clearAllPTYHelperStaged() {
	if s == nil {
		return
	}
	ptyHelperStageMu.Lock()
	defer ptyHelperStageMu.Unlock()
	delete(ptyHelperStaged, s)
}

func (s *Service) tryAutoStagePTYHelper(
	ctx context.Context,
	resolved *resolvedSiteContext,
	sess session.EndpointSession,
	caps *handshake.EndpointCapabilities,
) {
	if s == nil || resolved == nil || sess == nil || caps == nil {
		return
	}
	rtLower := strings.ToLower(strings.TrimSpace(resolved.Site.Runtime))
	if rtLower != "java" && rtLower != "dotnet" {
		return
	}
	osName := strings.TrimSpace(caps.Runtime.OS)
	osArch := strings.TrimSpace(caps.Runtime.Arch)
	if osName == "" || osArch == "" {
		return
	}
	helperBin, _, helperSHA, herr := assets.ResolveNativeHelperBinary(osName, osArch, "")
	if herr != nil || len(helperBin) == 0 {
		return
	}

	siteID := strings.TrimSpace(resolved.Site.ID)
	bootID := strings.TrimSpace(caps.BootInstanceID)
	if s.isPTYHelperStaged(siteID, bootID) {
		return
	}

	stageCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	args := map[string]any{
		"action":        []byte("native_probe"),
		"verify_helper": []byte("1"),
		"helper_bytes":  helperBin,
		"helper_sha256": []byte(helperSHA),
	}

	var (
		resp *session.PluginExecResponse
		err  error
	)
	switch rtLower {
	case "java":
		resp, err = s.invokeJavaExecHostLayer(
			stageCtx,
			resolved.Site,
			resolved.Keys,
			sess,
			javaexec.NativeHelperID,
			javaexec.NativeLoaderVer,
			args,
			8000,
		)
	case "dotnet":
		resp, err = s.invokeDotNetNativeHelper(
			stageCtx,
			resolved.Site,
			resolved.Keys,
			sess,
			args,
			8000,
		)
	}
	if err != nil || resp == nil || !resp.OK || ntlvString(resp.Data, "helper_staged") != "1" {
		return
	}
	finalBootID := bootID
	if strings.TrimSpace(resp.BootInstanceID) != "" {
		finalBootID = strings.TrimSpace(resp.BootInstanceID)
	}
	s.markPTYHelperStaged(siteID, finalBootID)
}

func (s *Service) closeSitePTYSessions(siteID string) {
	if s == nil || strings.TrimSpace(siteID) == "" {
		return
	}
	s.clearSitePTYHelperStaged(strings.TrimSpace(siteID))
	s.ptyMu.Lock()
	var toClose []*ptySessionRuntime
	for id, rt := range s.ptySessions {
		if rt.siteID == siteID {
			toClose = append(toClose, rt)
			delete(s.ptySessions, id)
		}
	}
	s.ptyMu.Unlock()
	for _, rt := range toClose {
		rt.close()
	}
}

func (s *Service) closeAllPTYSessions() {
	if s == nil {
		return
	}
	s.clearAllPTYHelperStaged()
	s.ptyMu.Lock()
	toClose := make([]*ptySessionRuntime, 0, len(s.ptySessions))
	for id, rt := range s.ptySessions {
		toClose = append(toClose, rt)
		delete(s.ptySessions, id)
	}
	s.ptyMu.Unlock()
	for _, rt := range toClose {
		rt.close()
	}
}
