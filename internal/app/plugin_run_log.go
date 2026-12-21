package app

import "time"

// PluginRunLogEntry is one step in the observable lifecycle of a plugin
// invocation. Entries are returned on success and persisted with the action
// history so the operator can inspect states and target responses later.
type PluginRunLogEntry struct {
	Seq     int            `json:"seq"`
	At      string         `json:"at"`
	Phase   string         `json:"phase"` // prepare | artifact | dispatch | response | complete | error
	Level   string         `json:"level"` // info | success | error
	Message string         `json:"message"`
	Data    map[string]any `json:"data,omitempty"`
}

type pluginRunTrace struct {
	runID     string
	startedAt time.Time
	entries   []PluginRunLogEntry
}

func newPluginRunTrace() *pluginRunTrace {
	return &pluginRunTrace{runID: newID("plgrun"), startedAt: time.Now()}
}

func (t *pluginRunTrace) add(phase, level, message string, data map[string]any) {
	t.entries = append(t.entries, PluginRunLogEntry{
		Seq:     len(t.entries) + 1,
		At:      time.Now().UTC().Format(time.RFC3339Nano),
		Phase:   phase,
		Level:   level,
		Message: message,
		Data:    data,
	})
}

func (t *pluginRunTrace) startedAtText() string {
	return t.startedAt.UTC().Format(time.RFC3339Nano)
}

func (t *pluginRunTrace) finishedAtText() string {
	return time.Now().UTC().Format(time.RFC3339Nano)
}

func (t *pluginRunTrace) logs() []PluginRunLogEntry {
	out := make([]PluginRunLogEntry, len(t.entries))
	copy(out, t.entries)
	return out
}
