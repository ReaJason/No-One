package hostdeps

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

// PluginRunTrace collects structured lifecycle entries for one plugin execution.
type PluginRunTrace struct {
	RunID     string
	startedAt time.Time
	entries   []PluginRunLogEntry
}

// NewPluginRunTrace starts a new plugin run trace with a unique run ID.
func NewPluginRunTrace() *PluginRunTrace {
	return &PluginRunTrace{RunID: NewID("plgrun"), startedAt: time.Now()}
}

// Add appends one structured trace entry.
func (t *PluginRunTrace) Add(phase, level, message string, data map[string]any) {
	t.entries = append(t.entries, PluginRunLogEntry{
		Seq:     len(t.entries) + 1,
		At:      time.Now().UTC().Format(time.RFC3339Nano),
		Phase:   phase,
		Level:   level,
		Message: message,
		Data:    data,
	})
}

// StartedAtText returns the trace start time formatted as RFC3339Nano UTC.
func (t *PluginRunTrace) StartedAtText() string {
	return t.startedAt.UTC().Format(time.RFC3339Nano)
}

// FinishedAtText returns the current time formatted as RFC3339Nano UTC.
func (t *PluginRunTrace) FinishedAtText() string {
	return time.Now().UTC().Format(time.RFC3339Nano)
}

// Logs returns a copy of all accumulated log entries.
func (t *PluginRunTrace) Logs() []PluginRunLogEntry {
	out := make([]PluginRunLogEntry, len(t.entries))
	copy(out, t.entries)
	return out
}
