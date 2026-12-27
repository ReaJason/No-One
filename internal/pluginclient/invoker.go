package pluginclient

import (
	"context"

	"noone/internal/comm/session"
)

// Invoker holds shared endpoint session and plugin payload metadata used to
// build and dispatch session.PluginExecRequest calls.
type Invoker struct {
	Session   session.EndpointSession
	PluginID  string
	PluginVer string
	Payload   []byte
	SHA256    []byte
	Entry     string
}

// InvokeOptions configures per-call plugin execution flags.
type InvokeOptions struct {
	Internal bool
	Cache    *bool
}

// NewInvoker constructs an Invoker and precomputes the plugin payload SHA-256.
func NewInvoker(pc session.EndpointSession, pluginID, pluginVer string, payload []byte, entry string) Invoker {
	return Invoker{
		Session:   pc,
		PluginID:  pluginID,
		PluginVer: pluginVer,
		Payload:   payload,
		SHA256:    session.ComputePluginSHA256(payload),
		Entry:     entry,
	}
}

// Invoke dispatches a plugin invocation on the underlying EndpointSession,
// defaulting a nil context to context.Background().
func (i Invoker) Invoke(ctx context.Context, args map[string]any, timeoutMS uint32, opts ...InvokeOptions) (*session.PluginExecResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	req := session.PluginExecRequest{
		PluginID:  i.PluginID,
		PluginVer: i.PluginVer,
		Payload:   i.Payload,
		SHA256:    i.SHA256,
		Entry:     i.Entry,
		Args:      args,
		TimeoutMS: timeoutMS,
	}
	for _, opt := range opts {
		if opt.Internal {
			req.Internal = true
		}
		if opt.Cache != nil {
			req.Cache = opt.Cache
		}
	}
	return i.Session.InvokePlugin(ctx, req)
}

// InvokeCoded invokes the plugin and converts a non-OK response into a
// package-tagged *CodedError[Tag].
func InvokeCoded[Tag any](ctx context.Context, inv Invoker, args map[string]any, timeoutMS uint32, opts ...InvokeOptions) (*session.PluginExecResponse, error) {
	resp, err := inv.Invoke(ctx, args, timeoutMS, opts...)
	if err != nil {
		return nil, err
	}
	if !resp.OK {
		return nil, &CodedError[Tag]{Code: resp.ErrorCode, Message: resp.ErrorMessage}
	}
	return resp, nil
}
