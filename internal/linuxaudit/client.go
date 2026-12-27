package linuxaudit

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"noone/internal/comm/session"
)

func NormalizeAuditRequest(req AuditRequest) (AuditRequest, error) {
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if action == "" {
		action = ActionAll
	}
	switch action {
	case ActionAll, ActionCapabilities, ActionMounts, ActionSuidSudo, ActionK8sRBAC, ActionCloudIMDS:
	default:
		return AuditRequest{}, &Error{
			Code:    "invalid_action",
			Message: fmt.Sprintf("unsupported linux.priv_audit action %q", req.Action),
		}
	}
	req.Action = action

	if len(req.Checks) > 0 {
		seen := make(map[string]bool, len(req.Checks))
		cleaned := make([]string, 0, len(req.Checks))
		for _, chk := range req.Checks {
			c := strings.ToLower(strings.TrimSpace(chk))
			if c == "" {
				continue
			}
			if !validCheckName(c) {
				return AuditRequest{}, &Error{
					Code:    "invalid_check",
					Message: fmt.Sprintf("unsupported check %q (expected capabilities, mounts, suid_sudo, k8s_rbac, or cloud_imds)", chk),
				}
			}
			if !seen[c] {
				seen[c] = true
				cleaned = append(cleaned, c)
			}
		}
		req.Checks = cleaned
	}

	if req.TimeoutMS <= 0 {
		req.TimeoutMS = DefaultTimeoutMS
	}
	if req.TimeoutMS < 1000 {
		req.TimeoutMS = 1000
	}
	if req.TimeoutMS > MaxTimeoutMS {
		req.TimeoutMS = MaxTimeoutMS
	}
	req.IMDSURL = strings.TrimSpace(req.IMDSURL)
	req.K8sAPIURL = strings.TrimSpace(req.K8sAPIURL)
	return req, nil
}

func EncodeAuditArgs(req AuditRequest) (map[string]any, int, error) {
	norm, err := NormalizeAuditRequest(req)
	if err != nil {
		return nil, 0, err
	}
	args := map[string]any{
		"action":     []byte(norm.Action),
		"timeout_ms": []byte(strconv.Itoa(norm.TimeoutMS)),
	}
	if len(norm.Checks) > 0 {
		args["checks"] = []byte(strings.Join(norm.Checks, ","))
	}
	if norm.ProbeK8sAPI != nil {
		if *norm.ProbeK8sAPI {
			args["probe_k8s_api"] = []byte("1")
		} else {
			args["probe_k8s_api"] = []byte("0")
		}
	}
	if norm.ProbeIMDS != nil {
		if *norm.ProbeIMDS {
			args["probe_imds"] = []byte("1")
		} else {
			args["probe_imds"] = []byte("0")
		}
	}
	if norm.IMDSURL != "" {
		args["imds_url"] = []byte(norm.IMDSURL)
	}
	if norm.K8sAPIURL != "" {
		args["k8s_api_url"] = []byte(norm.K8sAPIURL)
	}
	return args, norm.TimeoutMS, nil
}

type Client struct {
	pc      session.EndpointSession
	payload []byte
	sha256  []byte
	entry   string
}

func NewClient(pc session.EndpointSession, payload []byte, entry string) *Client {
	return &Client{
		pc:      pc,
		payload: payload,
		sha256:  session.ComputePluginSHA256(payload),
		entry:   entry,
	}
}

func (c *Client) Audit(ctx context.Context, req AuditRequest) (*AuditReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	args, timeoutMS, err := EncodeAuditArgs(req)
	if err != nil {
		return nil, err
	}
	pluginTimeout := min(uint32(timeoutMS+4000), session.MaxTimeoutMS)
	resp, err := c.pc.InvokePlugin(ctx, session.PluginExecRequest{
		PluginID:  PluginID,
		PluginVer: PluginVer,
		Payload:   c.payload,
		SHA256:    c.sha256,
		Entry:     c.entry,
		Args:      args,
		TimeoutMS: pluginTimeout,
	})
	if err != nil {
		return nil, err
	}
	if !resp.OK {
		return nil, &Error{Code: resp.ErrorCode, Message: resp.ErrorMessage}
	}
	return DecodeResponseData(resp.Data, resp.DurationMS)
}
