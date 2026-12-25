package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"noone/internal/opsec"
)

type opsecEnabledContextKey struct{}

// annotateToolOpsec adds an explicit NO OPSEC warning to successful MCP tool
// results while OPSEC mode is enabled. The warning is additive; existing result
// fields stay unchanged.
func annotateToolOpsec(ctx context.Context, toolName string, res *mcp.CallToolResult, out map[string]any) map[string]any {
	op, found := opsec.ToolOperation(toolName)
	if !found {
		return out
	}
	return annotateToolOpsecOperation(ctx, op.ID, res, out)
}

func annotateToolOpsecForInput(ctx context.Context, toolName string, input any, res *mcp.CallToolResult, out map[string]any) map[string]any {
	if provider, ok := input.(interface{ opsecOperationID() string }); ok {
		return annotateToolOpsecOperation(ctx, provider.opsecOperationID(), res, out)
	}
	return annotateToolOpsec(ctx, toolName, res, out)
}

func annotateToolOpsecOperation(ctx context.Context, operationID string, res *mcp.CallToolResult, out map[string]any) map[string]any {
	enabled, ok := ctx.Value(opsecEnabledContextKey{}).(bool)
	if !ok || !enabled {
		return out
	}
	if res != nil && res.IsError {
		return out
	}
	op, found := opsec.Lookup(operationID)
	if !found || !op.NoOpsec {
		return out
	}
	if out == nil {
		out = map[string]any{}
	}
	if _, exists := out["opsec_warning"]; !exists {
		out["opsec_warning"] = "NO OPSEC: " + op.Warning
	}
	if _, exists := out["opsec_operation"]; !exists {
		out["opsec_operation"] = op.ID
	}
	return out
}
