package javagen

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

const (
	SnippetCompileSchemaVersion = "noone.snippet.compile.v1"
	DefaultSnippetCompileTO     = 10 * time.Second
	maxCompileStdoutBytes       = 4 * 1024 * 1024
)

var supportedECJReleases = []int{5, 6, 7, 8, 11, 17, 21}

type SnippetCompileCLIRequest struct {
	Source           string   `json:"source"`
	SourceName       string   `json:"source_name,omitempty"`
	ClassName        string   `json:"class_name,omitempty"`
	TargetRelease    int      `json:"target_release,omitempty"`
	ClasspathJarsB64 []string `json:"classpath_jars_b64,omitempty"`
	Jakarta          bool     `json:"jakarta,omitempty"`
}

type SnippetDiagnostic struct {
	Kind    string `json:"kind"`
	Line    int    `json:"line"`
	Column  int    `json:"column"`
	Code    string `json:"code,omitempty"`
	Message string `json:"message"`
}

type SnippetCompiledClass struct {
	ClassName             string `json:"class_name"`
	SimpleName            string `json:"simple_name"`
	MajorVersion          int    `json:"major_version"`
	SizeBytes             int    `json:"size_bytes"`
	SHA256                string `json:"sha256"`
	ClassBytesB64         string `json:"class_bytes_b64"`
	IsPublic              bool   `json:"is_public"`
	IsInterfaceOrAbstract bool   `json:"is_interface_or_abstract"`
	HasNoArgConstructor   bool   `json:"has_no_arg_constructor"`
	OverridesToString     bool   `json:"overrides_to_string"`
}

type SnippetCompileCLIResponse struct {
	SchemaVersion  string                 `json:"schema_version"`
	OK             bool                   `json:"ok"`
	CompilerEngine string                 `json:"compiler_engine,omitempty"`
	TargetRelease  int                    `json:"target_release,omitempty"`
	ClassCount     int                    `json:"class_count,omitempty"`
	TotalBytes     int                    `json:"total_bytes,omitempty"`
	DurationMS     int64                  `json:"duration_ms"`
	ErrorCode      string                 `json:"error_code,omitempty"`
	ErrorMessage   string                 `json:"error_message,omitempty"`
	Diagnostics    []SnippetDiagnostic    `json:"diagnostics"`
	Classes        []SnippetCompiledClass `json:"classes"`
}

type CompilerMatrixInfo struct {
	Available         bool   `json:"available"`
	Engine            string `json:"engine"`
	SupportedReleases []int  `json:"supported_releases"`
	MaxSourceBytes    int    `json:"max_source_bytes"`
	MaxClasses        int    `json:"max_classes"`
	MaxArtifactBytes  int    `json:"max_artifact_bytes"`
	Reason            string `json:"reason,omitempty"`
}

func SupportedCompilerReleases() []int {
	out := make([]int, len(supportedECJReleases))
	copy(out, supportedECJReleases)
	return out
}

func (r *Runner) CompilerMatrix() CompilerMatrixInfo {
	st := r.Status()
	info := CompilerMatrixInfo{
		Available:         st.Available,
		Engine:            "ecj",
		SupportedReleases: SupportedCompilerReleases(),
		MaxSourceBytes:    64 * 1024,
		MaxClasses:        16,
		MaxArtifactBytes:  256 * 1024,
		Reason:            st.Reason,
	}
	if !st.Available {
		info.Engine = "none"
	}
	return info
}

func (r *Runner) CompileSnippet(ctx context.Context, req SnippetCompileCLIRequest, timeout time.Duration) (*SnippetCompileCLIResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if timeout <= 0 {
		timeout = DefaultSnippetCompileTO
	}

	expectedConnSHA, err := expectedConnectorSHA256()
	if err != nil {
		return nil, err
	}
	rt, err := r.discoverRuntime()
	if err != nil {
		return nil, err
	}
	if err := r.verifyIntegrityCached(rt.dir, expectedConnSHA); err != nil {
		return nil, err
	}

	select {
	case r.sem <- struct{}{}:
		defer func() { <-r.sem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	reqBytes, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("marshal snippet compile request: %w", err)
	}
	reqBytes = append(reqBytes, '\n')

	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	outBytes, err := r.runCLI(runCtx, rt.javaBin, rt.jarPath, "javagen-cli compile", maxCompileStdoutBytes, reqBytes, "compile")
	if err != nil {
		return nil, err
	}

	var resp SnippetCompileCLIResponse
	if err := json.Unmarshal(outBytes, &resp); err != nil {
		return nil, fmt.Errorf("decode javagen-cli compile response: %w", err)
	}
	if resp.Diagnostics == nil {
		resp.Diagnostics = []SnippetDiagnostic{}
	}
	if resp.Classes == nil {
		resp.Classes = []SnippetCompiledClass{}
	}
	return &resp, nil
}
