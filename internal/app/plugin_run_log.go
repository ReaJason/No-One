package app

import "noone/internal/app/hostdeps"

// PluginRunLogEntry is one step in the observable lifecycle of a plugin
// invocation. Entries are returned on success and persisted with the action
// history so the operator can inspect states and target responses later.
type PluginRunLogEntry = hostdeps.PluginRunLogEntry
type PluginRunTraceAlias = hostdeps.PluginRunTrace

type pluginRunTrace struct {
	*hostdeps.PluginRunTrace
	runID string
}

func newPluginRunTrace() *pluginRunTrace {
	t := hostdeps.NewPluginRunTrace()
	return &pluginRunTrace{PluginRunTrace: t, runID: t.RunID}
}

func (t *pluginRunTrace) add(phase, level, message string, data map[string]any) {
	t.Add(phase, level, message, data)
}

func (t *pluginRunTrace) startedAtText() string {
	return t.StartedAtText()
}

func (t *pluginRunTrace) finishedAtText() string {
	return t.FinishedAtText()
}

func (t *pluginRunTrace) logs() []PluginRunLogEntry {
	return t.Logs()
}
