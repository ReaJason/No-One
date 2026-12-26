package webapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"

	"noone/internal/app"
	"noone/internal/cmdexec"
	"noone/internal/opsec"
)

func parsePTYOpenQuery(r *http.Request) (cmdexec.PTYOpenRequest, error) {
	q := r.URL.Query()
	var req cmdexec.PTYOpenRequest
	if rawCols := strings.TrimSpace(q.Get("cols")); rawCols != "" {
		v, err := strconv.ParseUint(rawCols, 10, 16)
		if err != nil || v == 0 {
			return req, errInvalidPTYQuery("cols must be a positive integer")
		}
		req.Cols = uint16(v)
	}
	if rawRows := strings.TrimSpace(q.Get("rows")); rawRows != "" {
		v, err := strconv.ParseUint(rawRows, 10, 16)
		if err != nil || v == 0 {
			return req, errInvalidPTYQuery("rows must be a positive integer")
		}
		req.Rows = uint16(v)
	}
	req.Shell = strings.TrimSpace(q.Get("shell"))
	req.Cwd = strings.TrimSpace(q.Get("cwd"))
	req.Term = strings.TrimSpace(q.Get("term"))
	req.AllowPipeFallback = true
	if rawFallback := strings.TrimSpace(q.Get("allow_pipe_fallback")); rawFallback != "" {
		switch strings.ToLower(rawFallback) {
		case "1", "true", "yes":
			req.AllowPipeFallback = true
		case "0", "false", "no":
			req.AllowPipeFallback = false
		default:
			return req, errInvalidPTYQuery("allow_pipe_fallback must be boolean")
		}
	}
	return req, nil
}

type invalidPTYQueryError string

func (e invalidPTYQueryError) Error() string { return string(e) }

func errInvalidPTYQuery(msg string) error { return invalidPTYQueryError(msg) }

func (s *Server) handleTerminalPTY(w http.ResponseWriter, r *http.Request) {
	siteID := r.PathValue("id")
	openReq, err := parsePTYOpenQuery(r)
	if err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	openReq.EnforceOpsec = true

	ptySess, err := s.app.OpenTerminalPTY(r.Context(), app.AdminActor(), siteID, openReq)
	if err != nil {
		if ce, ok := errors.AsType[*cmdexec.Error](err); ok && ce.Code == cmdexec.CodeOpsecBlocked {
			w.Header().Set(opsec.HeaderOpsec, "enabled")
		}
		writeErr(w, err)
		return
	}

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		OriginPatterns: []string{
			desktopOrigin,
			windowsDesktopOrigin,
			"127.0.0.1:*",
			"localhost:*",
			"[::1]:*",
			"127.0.0.1",
			"localhost",
			"::1",
		},
	})
	if err != nil {
		_ = ptySess.Close()
		return
	}
	defer func() {
		_ = conn.CloseNow()
		_ = ptySess.Close()
	}()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	// Send initial control frame carrying the assigned PTY session ID so REST resize/close calls correlate immediately.
	initPayload, _ := json.Marshal(cmdexec.PTYMessage{
		Type:  "ready",
		PTYID: ptySess.ID,
	})
	writeCtx, writeCancel := context.WithTimeout(ctx, 5*time.Second)
	if err := conn.Write(writeCtx, websocket.MessageText, initPayload); err != nil {
		writeCancel()
		return
	}
	writeCancel()

	writeDone := make(chan struct{})
	go func() {
		defer close(writeDone)
		for {
			select {
			case <-ctx.Done():
				return
			case <-ptySess.Done():
				return
			case msg, ok := <-ptySess.Events():
				if !ok {
					return
				}
				if msg.PTYID == "" {
					msg.PTYID = ptySess.ID
				}
				data, mErr := json.Marshal(msg)
				if mErr != nil {
					continue
				}
				wCtx, wCancel := context.WithTimeout(ctx, 10*time.Second)
				wErr := conn.Write(wCtx, websocket.MessageText, data)
				wCancel()
				if wErr != nil {
					cancel()
					return
				}
				if msg.Type == "exit" || msg.Type == "error" {
					_ = conn.Close(websocket.StatusNormalClosure, msg.Type)
					cancel()
					return
				}
			}
		}
	}()

readLoop:
	for {
		_, raw, rErr := conn.Read(ctx)
		if rErr != nil {
			cancel()
			break
		}
		var msg cmdexec.PTYMessage
		if uErr := json.Unmarshal(raw, &msg); uErr != nil {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(msg.Type)) {
		case "input":
			var data []byte
			if strings.TrimSpace(msg.DataB64) != "" {
				decoded, dErr := base64.StdEncoding.DecodeString(msg.DataB64)
				if dErr != nil {
					continue
				}
				data = decoded
			} else if msg.Data != "" {
				data = []byte(msg.Data)
			}
			if len(data) > 0 {
				if err := ptySess.SendInput(data); err != nil {
					cancel()
					break readLoop
				}
			}
		case "resize":
			_ = s.app.ResizeTerminalPTY(ctx, app.AdminActor(), siteID, ptySess.ID, msg.Cols, msg.Rows)
		case "signal":
			_ = ptySess.SendSignal(msg.Signal, msg.SignalName)
		case "close":
			_ = s.app.CloseTerminalPTY(context.Background(), app.AdminActor(), siteID, ptySess.ID)
			_ = conn.Close(websocket.StatusNormalClosure, "closed")
			cancel()
		}
	}
	<-writeDone
}

type ptyResizeRequestBody struct {
	Cols uint16 `json:"cols"`
	Rows uint16 `json:"rows"`
}

func (s *Server) handleResizeTerminalPTY(w http.ResponseWriter, r *http.Request) {
	var in ptyResizeRequestBody
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	if err := s.app.ResizeTerminalPTY(r.Context(), app.AdminActor(), r.PathValue("id"), r.PathValue("ptyId"), in.Cols, in.Rows); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleCloseTerminalPTY(w http.ResponseWriter, r *http.Request) {
	if err := s.app.CloseTerminalPTY(r.Context(), app.AdminActor(), r.PathValue("id"), r.PathValue("ptyId")); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "closed": true})
}
