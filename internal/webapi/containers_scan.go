package webapi

import (
	"net/http"

	"noone/internal/portscan"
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
