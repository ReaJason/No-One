package httpdownload

import (
	"encoding/json"
	"fmt"
	"maps"
	"strings"
)

const (
	ModeBackground = "background"
	ModeChunked    = "chunked"

	ChecksumStatusUnconfigured = "unconfigured"
	ChecksumStatusVerified     = "verified"
	ChecksumStatusMismatch     = "mismatch"
	ChecksumStatusPending      = "pending"
	ChecksumStatusNotRun       = "not_run"
)

type RequestSnapshot struct {
	Action             string        `json:"action"`
	TaskID             string        `json:"task_id"`
	URL                string        `json:"url"`
	DestPath           string        `json:"dest_path,omitempty"`
	Overwrite          bool          `json:"overwrite"`
	CreateParents      bool          `json:"create_parents"`
	Headers            []HeaderEntry `json:"headers,omitempty"`
	FollowRedirects    bool          `json:"follow_redirects"`
	MaxRedirects       int           `json:"max_redirects"`
	ConnectTimeoutMS   int           `json:"connect_timeout_ms"`
	ReadTimeoutMS      int           `json:"read_timeout_ms"`
	VerifyTLS          bool          `json:"verify_tls"`
	ProxyURL           string        `json:"proxy_url,omitempty"`
	ProxyUsername      string        `json:"proxy_username,omitempty"`
	ProxyPassword      string        `json:"proxy_password,omitempty"`
	MaxBytes           int64         `json:"max_bytes"`
	ExpectedSHA256     string        `json:"expected_sha256,omitempty"`
	Resume             bool          `json:"resume"`
	Restart            bool          `json:"restart"`
	ResumeETag         string        `json:"resume_etag,omitempty"`
	ResumeLastModified string        `json:"resume_last_modified,omitempty"`
	ExpectedTotalBytes int64         `json:"expected_total_bytes,omitempty"`
	SliceBytes         int64         `json:"slice_bytes"`
	SliceMS            int           `json:"slice_ms"`
	AllowedRoots       []string      `json:"allowed_roots,omitempty"`
}

type RedirectHop struct {
	URL        string `json:"url"`
	StatusCode int    `json:"status_code"`
	Location   string `json:"location"`
}

type Event struct {
	Timestamp string            `json:"timestamp"`
	Level     string            `json:"level"`
	Kind      string            `json:"kind"`
	Message   string            `json:"message"`
	Data      map[string]string `json:"data,omitempty"`
}

type TaskState struct {
	ID                string          `json:"id"`
	SiteID            string          `json:"site_id,omitempty"`
	Status            string          `json:"status"`
	Mode              string          `json:"mode"`
	Request           RequestSnapshot `json:"request"`
	PartPath          string          `json:"part_path,omitempty"`
	BytesDownloaded   int64           `json:"bytes_downloaded"`
	TotalBytes        int64           `json:"total_bytes"`
	TotalBytesKnown   bool            `json:"total_bytes_known"`
	NextOffset        int64           `json:"next_offset"`
	SliceCompleted    bool            `json:"slice_completed"`
	CanRetry          bool            `json:"can_retry"`
	ResumeInvalidated bool            `json:"resume_invalidated"`
	HTTPStatus        int             `json:"http_status,omitempty"`
	FinalURL          string          `json:"final_url,omitempty"`
	ResponseHeaders   []HeaderEntry   `json:"response_headers,omitempty"`
	Redirects         []RedirectHop   `json:"redirects,omitempty"`
	AcceptRanges      bool            `json:"accept_ranges"`
	ETag              string          `json:"etag,omitempty"`
	LastModified      string          `json:"last_modified,omitempty"`
	SHA256            string          `json:"sha256,omitempty"`
	ChecksumVerified  bool            `json:"checksum_verified"`
	ChecksumStatus    string          `json:"checksum_status,omitempty"`
	ErrorCode         string          `json:"error_code,omitempty"`
	ErrorMessage      string          `json:"error_message,omitempty"`
	Events            []Event         `json:"events,omitempty"`
	SpeedBytesPerSec  int64           `json:"speed_bytes_per_sec"`
	CreatedAt         string          `json:"created_at"`
	StartedAt         string          `json:"started_at,omitempty"`
	FinishedAt        string          `json:"finished_at,omitempty"`
	UpdatedAt         string          `json:"updated_at"`
	RetryCount        int             `json:"retry_count"`
}

type TaskSummary struct {
	Total       int `json:"total"`
	Active      int `json:"active"`
	Queued      int `json:"queued"`
	Running     int `json:"running"`
	Completed   int `json:"completed"`
	Failed      int `json:"failed"`
	Canceled    int `json:"canceled"`
	Canceling   int `json:"canceling"`
	Interrupted int `json:"interrupted"`
}

type TaskListResponse struct {
	Tasks   []TaskState `json:"tasks"`
	Summary TaskSummary `json:"summary"`
	Total   int         `json:"total"`
	Limit   int         `json:"limit"`
	Offset  int         `json:"offset"`
}

type ProbeResult struct {
	URL             string        `json:"url"`
	FinalURL        string        `json:"final_url"`
	StatusCode      int           `json:"status_code"`
	Headers         []HeaderEntry `json:"headers,omitempty"`
	Redirects       []RedirectHop `json:"redirects,omitempty"`
	ContentLength   int64         `json:"content_length"`
	AcceptRanges    bool          `json:"accept_ranges"`
	ETag            string        `json:"etag,omitempty"`
	LastModified    string        `json:"last_modified,omitempty"`
	FilenameHint    string        `json:"filename_hint,omitempty"`
	DurationMS      int64         `json:"duration_ms"`
	ErrorCode       string        `json:"error_code,omitempty"`
	ErrorMessage    string        `json:"error_message,omitempty"`
	Events          []Event       `json:"events,omitempty"`
	ResponseHeaders []HeaderEntry `json:"response_headers,omitempty"`
}

type PluginResponse struct {
	OK                bool
	ErrorCode         string
	ErrorMessage      string
	Status            string
	TaskID            string
	Mode              string
	BytesDownloaded   int64
	TotalBytes        int64
	NextOffset        int64
	SliceCompleted    bool
	CanRetry          bool
	ResumeInvalidated bool
	HTTPStatus        int
	FinalURL          string
	ETag              string
	LastModified      string
	AcceptRanges      bool
	ContentLength     int64
	SHA256            string
	ChecksumVerified  bool
	StateJSON         string
	TasksJSON         string
	HeadersJSON       string
	RedirectsJSON     string
	EventsJSON        string
	Raw               map[string]string
}

func (p Params) Snapshot() RequestSnapshot {
	return RequestSnapshot{
		Action:             p.Action,
		TaskID:             p.TaskID,
		URL:                p.URL,
		DestPath:           p.DestPath,
		Overwrite:          p.Overwrite,
		CreateParents:      p.CreateParents,
		Headers:            append([]HeaderEntry(nil), p.HeaderEntries...),
		FollowRedirects:    p.FollowRedirects,
		MaxRedirects:       p.MaxRedirects,
		ConnectTimeoutMS:   p.ConnectTimeoutMS,
		ReadTimeoutMS:      p.ReadTimeoutMS,
		VerifyTLS:          p.VerifyTLS,
		ProxyURL:           p.ProxyURL,
		ProxyUsername:      p.ProxyUsername,
		ProxyPassword:      p.ProxyPassword,
		MaxBytes:           p.MaxBytes,
		ExpectedSHA256:     NormalizeSHA256(p.ExpectedSHA256),
		Resume:             p.Resume,
		Restart:            p.Restart,
		ResumeETag:         p.ResumeETag,
		ResumeLastModified: p.ResumeLastModified,
		ExpectedTotalBytes: p.ExpectedTotalBytes,
		SliceBytes:         p.SliceBytes,
		SliceMS:            p.SliceMS,
		AllowedRoots:       append([]string(nil), p.AllowedRoots...),
	}
}

func DecodePluginResponse(raw map[string]string) (PluginResponse, error) {
	out := PluginResponse{Raw: cloneStringMap(raw)}
	out.OK = ParseResponseBool(raw["ok"])
	out.ErrorCode = strings.TrimSpace(raw["error_code"])
	out.ErrorMessage = raw["error_message"]
	out.Status = strings.TrimSpace(raw["status"])
	out.TaskID = strings.TrimSpace(raw["task_id"])
	out.Mode = strings.TrimSpace(raw["mode"])
	out.StateJSON = raw["state_json"]
	out.TasksJSON = raw["tasks_json"]
	out.HeadersJSON = raw["headers_json"]
	out.RedirectsJSON = raw["redirects_json"]
	out.EventsJSON = raw["events_json"]
	out.FinalURL = raw["final_url"]
	out.ETag = raw["etag"]
	out.LastModified = raw["last_modified"]
	out.SHA256 = strings.ToLower(strings.TrimSpace(raw["sha256"]))
	var err error
	if out.BytesDownloaded, err = parseResponseInt64(raw["bytes_downloaded"]); err != nil {
		return PluginResponse{}, fmt.Errorf("decode bytes_downloaded: %w", err)
	}
	if out.TotalBytes, err = parseResponseInt64(raw["total_bytes"]); err != nil {
		return PluginResponse{}, fmt.Errorf("decode total_bytes: %w", err)
	}
	if out.NextOffset, err = parseResponseInt64(raw["next_offset"]); err != nil {
		return PluginResponse{}, fmt.Errorf("decode next_offset: %w", err)
	}
	if out.ContentLength, err = parseResponseInt64(raw["content_length"]); err != nil {
		return PluginResponse{}, fmt.Errorf("decode content_length: %w", err)
	}
	out.HTTPStatus = parseIntDefault(raw["http_status"])
	out.SliceCompleted = ParseResponseBool(raw["slice_completed"])
	out.CanRetry = ParseResponseBool(raw["can_retry"])
	out.ResumeInvalidated = ParseResponseBool(raw["resume_invalidated"])
	out.AcceptRanges = ParseResponseBool(raw["accept_ranges"])
	out.ChecksumVerified = ParseResponseBool(raw["checksum_verified"])
	return out, nil
}

func (r PluginResponse) Task() (TaskState, error) {
	if strings.TrimSpace(r.StateJSON) == "" {
		return TaskState{}, NewError(r.ErrorCode, r.ErrorMessage)
	}
	var task TaskState
	if err := json.Unmarshal([]byte(r.StateJSON), &task); err != nil {
		return TaskState{}, fmt.Errorf("decode task state: %w", err)
	}
	return task, nil
}

func (r PluginResponse) Tasks() ([]TaskState, error) {
	if strings.TrimSpace(r.TasksJSON) == "" {
		return []TaskState{}, nil
	}
	var tasks []TaskState
	if err := json.Unmarshal([]byte(r.TasksJSON), &tasks); err != nil {
		return nil, fmt.Errorf("decode task list: %w", err)
	}
	return tasks, nil
}

func (r PluginResponse) Headers() ([]HeaderEntry, error) {
	if strings.TrimSpace(r.HeadersJSON) == "" {
		return []HeaderEntry{}, nil
	}
	var headers []HeaderEntry
	if err := json.Unmarshal([]byte(r.HeadersJSON), &headers); err != nil {
		return nil, fmt.Errorf("decode headers: %w", err)
	}
	return headers, nil
}

func (r PluginResponse) Redirects() ([]RedirectHop, error) {
	if strings.TrimSpace(r.RedirectsJSON) == "" {
		return []RedirectHop{}, nil
	}
	var redirects []RedirectHop
	if err := json.Unmarshal([]byte(r.RedirectsJSON), &redirects); err != nil {
		return nil, fmt.Errorf("decode redirects: %w", err)
	}
	return redirects, nil
}

func (r PluginResponse) Events() ([]Event, error) {
	if strings.TrimSpace(r.EventsJSON) == "" {
		return []Event{}, nil
	}
	var events []Event
	if err := json.Unmarshal([]byte(r.EventsJSON), &events); err != nil {
		return nil, fmt.Errorf("decode events: %w", err)
	}
	return events, nil
}

func (r PluginResponse) Probe(url string, durationMS int64) (ProbeResult, error) {
	headers, err := r.Headers()
	if err != nil {
		return ProbeResult{}, err
	}
	redirects, err := r.Redirects()
	if err != nil {
		return ProbeResult{}, err
	}
	events, err := r.Events()
	if err != nil {
		return ProbeResult{}, err
	}
	return ProbeResult{
		URL:             url,
		FinalURL:        r.FinalURL,
		StatusCode:      r.HTTPStatus,
		Headers:         headers,
		ResponseHeaders: headers,
		Redirects:       redirects,
		ContentLength:   r.ContentLength,
		AcceptRanges:    r.AcceptRanges,
		ETag:            r.ETag,
		LastModified:    r.LastModified,
		FilenameHint:    r.Raw["filename_hint"],
		DurationMS:      durationMS,
		ErrorCode:       r.ErrorCode,
		ErrorMessage:    r.ErrorMessage,
		Events:          events,
	}, nil
}

func ParseResponseBool(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "ok":
		return true
	default:
		return false
	}
}

func parseResponseInt64(raw string) (int64, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return 0, nil
	}
	var out int64
	if err := json.Unmarshal([]byte(value), &out); err == nil {
		return out, nil
	}
	_, err := fmt.Sscan(value, &out)
	return out, err
}

func parseIntDefault(raw string) int {
	value, _ := parseResponseInt64(raw)
	return int(value)
}

func SummarizeTasks(tasks []TaskState) TaskSummary {
	var summary TaskSummary
	for _, task := range tasks {
		summary.Total++
		switch task.Status {
		case StatusQueued:
			summary.Queued++
		case StatusRunning:
			summary.Running++
		case StatusCompleted:
			summary.Completed++
		case StatusFailed:
			summary.Failed++
			if task.ErrorCode == CodeInterrupted {
				summary.Interrupted++
			}
		case StatusCanceled:
			summary.Canceled++
		case StatusCanceling:
			summary.Canceling++
		}
	}
	summary.Active = summary.Queued + summary.Running + summary.Canceling
	return summary
}

func DeriveChecksumStatus(expectedSHA256 string, verified bool, status, errorCode string) string {
	if strings.TrimSpace(expectedSHA256) == "" {
		return ChecksumStatusUnconfigured
	}
	if verified {
		return ChecksumStatusVerified
	}
	if strings.EqualFold(strings.TrimSpace(errorCode), CodeChecksumMismatch) {
		return ChecksumStatusMismatch
	}
	if IsActiveStatus(status) {
		return ChecksumStatusPending
	}
	return ChecksumStatusNotRun
}

func (t *TaskState) PopulateDerivedFields() {
	if t == nil {
		return
	}
	t.ChecksumStatus = DeriveChecksumStatus(t.Request.ExpectedSHA256, t.ChecksumVerified, t.Status, t.ErrorCode)
}

func cloneStringMap(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	maps.Copy(out, in)
	return out
}
