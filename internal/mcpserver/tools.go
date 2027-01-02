package mcpserver

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"noone/internal/opsec"
)

type ToolMetadata struct {
	Name          string `json:"name"`
	Description   string `json:"description"`
	Category      string `json:"category,omitempty"`
	RequiredScope string `json:"required_scope,omitempty"`
}

type ToolSpec struct {
	Name          string
	Description   string
	Category      string
	RequiredScope string
	AuditActions  []string
	InputType     reflect.Type
	Register      func(srv *mcp.Server, opsecEnabled bool)
}

func formatOpsecToolDescription(name, description string, opsecEnabled bool) string {
	if !opsecEnabled {
		return description
	}
	if op, ok := opsec.ToolOperation(name); ok && op.NoOpsec && !strings.HasPrefix(description, "[NO OPSEC] ") {
		return "[NO OPSEC] " + description
	}
	return description
}

func newToolSpec[In any](
	name, description, category, requiredScope string,
	auditActions []string,
	handler mcp.ToolHandlerFor[In, map[string]any],
) ToolSpec {
	var zero In
	return ToolSpec{
		Name:          name,
		Description:   description,
		Category:      category,
		RequiredScope: requiredScope,
		AuditActions:  auditActions,
		InputType:     reflect.TypeOf(zero),
		Register: func(srv *mcp.Server, opsecEnabled bool) {
			wrapped := func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, map[string]any, error) {
				res, out, err := handler(ctx, req, in)
				return res, annotateToolOpsecForInput(ctx, name, any(in), res, out), err
			}
			mcp.AddTool(srv, &mcp.Tool{
				Name:        name,
				Description: formatOpsecToolDescription(name, description, opsecEnabled),
			}, wrapped)
		},
	}
}

func (s *Server) opsecEnabled(ctx context.Context) bool {
	if enabled, ok := ctx.Value(opsecEnabledContextKey{}).(bool); ok {
		return enabled
	}
	if s.app == nil {
		return true
	}
	enabled, err := s.app.OpsecEnabled(ctx)
	if err != nil {
		return true
	}
	return enabled
}

func (s *Server) toolsForOpsec(opsecEnabled bool) []ToolSpec {
	var specs []ToolSpec
	specs = append(specs, s.siteOnboardingTools()...)
	specs = append(specs, s.trafficProfileTools()...)
	specs = append(specs, s.diagTools()...)
	specs = append(specs, s.diagPluginTools()...)
	specs = append(specs, s.portScanTools()...)
	specs = append(specs, s.reconTools()...)
	specs = append(specs, s.procNetTools()...)
	specs = append(specs, s.httpRepeaterTools()...)
	specs = append(specs, s.httpDownloadTools()...)
	specs = append(specs, s.javaContainerTools()...)
	specs = append(specs, s.dotnetContainerTools()...)
	specs = append(specs, s.dotNetConfigAuditTools()...)
	specs = append(specs, s.dotNetNativeTools()...)
	specs = append(specs, s.dotNetCodeExecTools()...)
	specs = append(specs, s.javaCodeExecTools()...)
	specs = append(specs, s.javaInspectorTools()...)
	specs = append(specs, s.targetToolkitTools()...)
	specs = append(specs, s.fileReadTools()...)
	specs = append(specs, s.fileWriteTools()...)
	specs = append(specs, s.cmdExecTools()...)
	specs = append(specs, s.privilegeTools()...)
	specs = append(specs, s.linuxPrivAuditTools()...)
	specs = append(specs, s.tunnelProxyTools()...)
	specs = append(specs, s.reverseTunnelTools()...)
	specs = append(specs, s.mcpAdminTools()...)
	specs = append(specs, s.pluginManageTools()...)
	specs = append(specs, s.databaseTools()...)
	for i := range specs {
		specs[i].Description = formatOpsecToolDescription(specs[i].Name, specs[i].Description, opsecEnabled)
	}
	return specs
}

func (s *Server) Tools() []ToolSpec {
	return s.toolsForOpsec(s.opsecEnabled(context.Background()))
}

func (s *Server) ToolMetadata() []ToolMetadata {
	specs := s.Tools()
	out := make([]ToolMetadata, 0, len(specs))
	for _, spec := range specs {
		out = append(out, ToolMetadata{
			Name:          spec.Name,
			Description:   spec.Description,
			Category:      spec.Category,
			RequiredScope: spec.RequiredScope,
		})
	}
	return out
}

type emptyArgs struct{}

type siteIDArgs struct {
	SiteID string `json:"site_id" jsonschema:"Target site ID"`
}

func toAnySliceChecked[T any](items []T) ([]any, error) {
	b, err := json.Marshal(items)
	if err != nil {
		return nil, err
	}
	var out []any
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	if out == nil {
		return []any{}, nil
	}
	return out, nil
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
