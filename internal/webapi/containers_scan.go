package webapi

import (
	"net/http"

	"noone/internal/app"
	"noone/internal/dotnetcontainer"
	"noone/internal/javacontainer"
	"noone/internal/portscan"
	"noone/internal/procnet"
)

func (s *Server) handlePortScanCatalog(w http.ResponseWriter, r *http.Request) {
	ports, presets, err := s.app.EffectiveRiskPortCatalog(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ports":           ports,
		"presets":         presets,
		"default_ip":      portscan.DefaultIP,
		"default_timeout": portscan.DefaultTimeoutMS,
		"max_ports":       portscan.MaxPorts,
	})
}

func (s *Server) handleListPortScanPresets(w http.ResponseWriter, r *http.Request) {
	presets, err := s.app.ListPortScanPresets(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"presets": presets})
}

func (s *Server) handleCreatePortScanPreset(w http.ResponseWriter, r *http.Request) {
	var in app.PortScanPresetInput
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	preset, err := s.app.CreatePortScanPreset(r.Context(), app.AdminActor(), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"preset": preset})
}

func (s *Server) handleUpdatePortScanPreset(w http.ResponseWriter, r *http.Request) {
	var in app.PortScanPresetInput
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	preset, err := s.app.UpdatePortScanPreset(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"preset": preset})
}

func (s *Server) handleDeletePortScanPreset(w http.ResponseWriter, r *http.Request) {
	if err := s.app.DeletePortScanPreset(r.Context(), app.AdminActor(), r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) handleResetPortScanPresets(w http.ResponseWriter, r *http.Request) {
	presets, err := s.app.ResetPortScanPresets(r.Context(), app.AdminActor())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"presets": presets})
}

func (s *Server) handlePortScan(w http.ResponseWriter, r *http.Request) {
	var in portscan.ScanRequest
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.ScanPorts(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleCollectProcNet(w http.ResponseWriter, r *http.Request) {
	var in procnet.SnapshotRequest
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.CollectProcNet(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleInspectJavaContainer(w http.ResponseWriter, r *http.Request) {
	var in javacontainer.InspectRequest
	if err := decodeOptionalJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.InspectJavaContainer(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleRemoveJavaComponent(w http.ResponseWriter, r *http.Request) {
	var in javacontainer.RemoveRequest
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.RemoveJavaComponent(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleInspectDotNetContainer(w http.ResponseWriter, r *http.Request) {
	var in dotnetcontainer.InspectRequest
	if err := decodeOptionalJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.InspectDotNetContainer(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleRemoveDotNetComponent(w http.ResponseWriter, r *http.Request) {
	var in dotnetcontainer.RemoveRequest
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.RemoveDotNetComponent(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}
