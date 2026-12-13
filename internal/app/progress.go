package app

import "context"

// ProgressFunc receives incremental progress updates for long-running operations.
// progress should monotonically increase; total may be 0 when unknown.
type ProgressFunc func(progress, total float64, message string)

type ctxKeyProgress struct{}

// WithProgress attaches a progress callback to ctx for long-running Service calls.
func WithProgress(ctx context.Context, fn ProgressFunc) context.Context {
	if fn == nil {
		return ctx
	}
	return context.WithValue(ctx, ctxKeyProgress{}, fn)
}

// ReportProgress emits a progress update if a ProgressFunc is present in ctx.
func ReportProgress(ctx context.Context, progress, total float64, message string) {
	if ctx == nil {
		return
	}
	fn, _ := ctx.Value(ctxKeyProgress{}).(ProgressFunc)
	if fn != nil {
		fn(progress, total, message)
	}
}
