package javagen

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"noone/internal/assets"
	"noone/internal/comm/envelope"
	"noone/internal/comm/traffic"
)

const (
	defaultTimeout     = 15 * time.Second
	defaultWaitDelay   = 2 * time.Second
	maxStdoutBytes     = 16 * 1024 * 1024
	maxStderrBytes     = 64 * 1024
	maxConcurrency     = 2
	cliJarName         = "javagen-cli.jar"
	manifestName       = "manifest.json"
	disabledPluginsDir = "/nonexistent-noone-disabled"
	pluginsDirEnvVar   = "MEMSHELL_PLUGINS_DIR"
)

var rePSKHex = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
var reSHA256Hex = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)

const (
	probeMethodResponseBody   = "ResponseBody"
	probeMethodResponseHeader = "ResponseHeader"
)

var reClassName = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*(\.[A-Za-z_$][A-Za-z0-9_$]*)*$`)
var rePackerName = regexp.MustCompile(`^[A-Za-z0-9]+$`)

var jvmModuleFlags = []string{
	"--add-exports", "java.xml/com.sun.org.apache.xalan.internal.xsltc.trax=ALL-UNNAMED",
	"--add-exports", "java.xml/com.sun.org.apache.xalan.internal.xsltc.runtime=ALL-UNNAMED",
	"--add-opens", "java.xml/com.sun.org.apache.xalan.internal.xsltc=ALL-UNNAMED",
	"--add-opens", "java.base/java.util=ALL-UNNAMED",
	"--add-opens", "java.base/java.lang=ALL-UNNAMED",
}

var defaultRunner = NewRunner()

// DefaultRunner returns the process-wide runner shared by all generation requests.
func DefaultRunner() *Runner { return defaultRunner }

// Runner executes javagen-cli.jar in an isolated short-lived subprocess.
type Runner struct {
	sem       chan struct{}
	timeout   time.Duration
	waitDelay time.Duration

	configMu           sync.RWMutex
	configuredJavaPath string

	javaVerMu    sync.Mutex
	javaVerCache map[string]javaVersionInfo

	integrityMu    sync.Mutex
	integrityCache map[string]string

	packerMu  sync.Mutex
	packerGen uint64
	packerKey string
	packers   []PackerCategory
	serverMu  sync.Mutex
	serverGen uint64
	serverKey string
	servers   []ServerCatalogEntry

	catalogFlight singleflight.Group
}

// NewRunner creates a Runner with bounded concurrency and default 15s timeout.
func NewRunner() *Runner {
	return &Runner{
		sem:            make(chan struct{}, maxConcurrency),
		timeout:        defaultTimeout,
		waitDelay:      defaultWaitDelay,
		javaVerCache:   make(map[string]javaVersionInfo),
		integrityCache: make(map[string]string),
	}
}

func (r *Runner) SetConfiguredJavaPath(path string) {
	r.configMu.Lock()
	r.configuredJavaPath = strings.TrimSpace(path)
	r.configMu.Unlock()
	r.InvalidateCatalogCache()
}

func (r *Runner) ConfiguredJavaPath() string {
	r.configMu.RLock()
	defer r.configMu.RUnlock()
	return r.configuredJavaPath
}

func (r *Runner) InvalidateCatalogCache() {
	r.packerMu.Lock()
	r.packerGen++
	r.packerKey = ""
	r.packers = nil
	r.packerMu.Unlock()

	r.serverMu.Lock()
	r.serverGen++
	r.serverKey = ""
	r.servers = nil
	r.serverMu.Unlock()

	r.javaVerMu.Lock()
	r.javaVerCache = make(map[string]javaVersionInfo)
	r.javaVerMu.Unlock()
}

func runtimeIntegrityFingerprint(dir string) (string, error) {
	var b strings.Builder
	statFile := func(label, p string) error {
		info, err := os.Stat(p)
		if err != nil {
			return err
		}
		fmt.Fprintf(&b, "%s:%d:%d;", label, info.Size(), info.ModTime().UnixNano())
		return nil
	}
	if err := statFile(manifestName, filepath.Join(dir, manifestName)); err != nil {
		return "", err
	}
	if err := statFile(cliJarName, filepath.Join(dir, cliJarName)); err != nil {
		return "", err
	}
	libDir := filepath.Join(dir, "lib")
	entries, err := os.ReadDir(libDir)
	if err == nil {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			if strings.HasSuffix(strings.ToLower(e.Name()), ".jar") {
				names = append(names, e.Name())
			}
		}
		slices.Sort(names)
		for _, name := range names {
			if err := statFile("lib/"+name, filepath.Join(libDir, name)); err != nil {
				return "", err
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return b.String(), nil
}

func (r *Runner) verifyIntegrityCached(dir, expectedConnSHA string) error {
	fp, fpErr := runtimeIntegrityFingerprint(dir)
	cacheKey := dir + "|" + expectedConnSHA
	if fpErr == nil {
		r.integrityMu.Lock()
		cachedFP := r.integrityCache[cacheKey]
		r.integrityMu.Unlock()
		if cachedFP != "" && cachedFP == fp {
			return nil
		}
	}
	if err := verifyRuntimeIntegrity(dir, expectedConnSHA); err != nil {
		r.integrityMu.Lock()
		delete(r.integrityCache, cacheKey)
		r.integrityMu.Unlock()
		return err
	}
	if fpErr == nil {
		r.integrityMu.Lock()
		if r.integrityCache == nil {
			r.integrityCache = make(map[string]string)
		}
		r.integrityCache[cacheKey] = fp
		r.integrityMu.Unlock()
	}
	return nil
}

// Status returns whether a javagen runtime directory and CLI jar are available and pass integrity checks.
func (r *Runner) Status() Status {
	configured := r.ConfiguredJavaPath()
	connHex, err := expectedConnectorSHA256()
	if err != nil {
		return Status{
			Available:          false,
			ConfiguredJavaPath: configured,
			Reason:             err.Error(),
		}
	}
	rt, err := r.discoverRuntime()
	if err != nil {
		return Status{
			Available:          false,
			Dir:                rt.dir,
			ConnectorSHA256:    connHex,
			ConfiguredJavaPath: configured,
			BundledJRE:         rt.bundledJRE,
			Reason:             err.Error(),
		}
	}
	if err := r.verifyIntegrityCached(rt.dir, connHex); err != nil {
		return Status{
			Available:          false,
			Dir:                rt.dir,
			ConnectorSHA256:    connHex,
			JavaBin:            rt.javaBin,
			JavaSource:         rt.javaSource,
			ConfiguredJavaPath: configured,
			BundledJRE:         rt.bundledJRE,
			Reason:             err.Error(),
		}
	}
	verInfo, verErr := r.detectJavaVersionCached(context.Background(), rt.javaBin)
	if verErr != nil {
		return Status{
			Available:          false,
			Dir:                rt.dir,
			ConnectorSHA256:    connHex,
			JavaBin:            rt.javaBin,
			JavaSource:         rt.javaSource,
			ConfiguredJavaPath: configured,
			BundledJRE:         rt.bundledJRE,
			Reason:             verErr.Error(),
		}
	}
	if verInfo.Major > 0 && verInfo.Major < minSupportedJavaMajor {
		return Status{
			Available:          false,
			Dir:                rt.dir,
			ConnectorSHA256:    connHex,
			JavaBin:            rt.javaBin,
			JavaVersion:        verInfo.Version,
			JavaMajor:          verInfo.Major,
			JavaSource:         rt.javaSource,
			ConfiguredJavaPath: configured,
			BundledJRE:         rt.bundledJRE,
			Reason:             fmt.Sprintf("Java %s is unsupported (JDK %d+ is required)", verInfo.Version, minSupportedJavaMajor),
		}
	}
	return Status{
		Available:          true,
		Dir:                rt.dir,
		ConnectorSHA256:    connHex,
		JavaBin:            rt.javaBin,
		JavaVersion:        verInfo.Version,
		JavaMajor:          verInfo.Major,
		JavaSource:         rt.javaSource,
		ConfiguredJavaPath: configured,
		BundledJRE:         rt.bundledJRE,
	}
}

// StatusWithCatalogs checks runtime availability once and populates packer/server catalogs.
func (r *Runner) StatusWithCatalogs(ctx context.Context) Status {
	st := r.Status()
	if !st.Available {
		return st
	}
	var (
		wg         sync.WaitGroup
		packers    []PackerCategory
		servers    []ServerCatalogEntry
		packersErr error
		serversErr error
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		packers, packersErr = r.PackerCatalog(ctx)
	}()
	go func() {
		defer wg.Done()
		servers, serversErr = r.ServerCatalog(ctx)
	}()
	wg.Wait()
	if packersErr != nil {
		st.PackersError = packersErr.Error()
	} else {
		st.Packers = packers
	}
	if serversErr != nil {
		st.ServersError = serversErr.Error()
	} else {
		st.Servers = servers
	}
	return st
}

func (r *Runner) runCLI(ctx context.Context, javaBin, jarPath, label string, maxOut int, stdin []byte, extraArgs ...string) ([]byte, error) {
	runCtx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	waitDelay := r.waitDelay
	if waitDelay <= 0 {
		waitDelay = defaultWaitDelay
	}

	verInfo, verErr := r.detectJavaVersionCached(runCtx, javaBin)
	if verErr != nil {
		return nil, fmt.Errorf("probe java runtime %s: %w", javaBin, verErr)
	}
	if verInfo.Major > 0 && verInfo.Major < minSupportedJavaMajor {
		return nil, fmt.Errorf("java %s at %s is unsupported (JDK %d+ is required)", verInfo.Version, javaBin, minSupportedJavaMajor)
	}

	cmdArgs := []string{
		"-XX:TieredStopAtLevel=1",
		"-XX:+UseSerialGC",
		"-Djava.awt.headless=true",
		"-Dfile.encoding=UTF-8",
		"-Dsun.stdout.encoding=UTF-8",
		"-Dsun.stderr.encoding=UTF-8",
		"-Dmemshell.plugins.dir=" + disabledPluginsDir,
	}
	if verInfo.Major == 0 || verInfo.Major >= 9 {
		cmdArgs = append(cmdArgs, jvmModuleFlags...)
	}
	cmdArgs = append(cmdArgs, "-jar", jarPath)
	cmdArgs = append(cmdArgs, extraArgs...)

	cmd := exec.CommandContext(runCtx, javaBin, cmdArgs...)
	cmd.WaitDelay = waitDelay
	pg := configureProcGroup(cmd)
	defer pg.Close()
	cmd.Env = sanitizedSubprocessEnv(os.Environ())
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}

	var stdoutBuf, stderrBuf limitedBuffer
	stdoutBuf.limit = maxOut
	stderrBuf.limit = maxStderrBytes
	cmd.Stdout = &stdoutBuf
	cmd.Stderr = &stderrBuf

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start %s: %w", label, err)
	}
	pg.Attach(cmd)

	waitErr := cmd.Wait()
	if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		return nil, fmt.Errorf("%w: %s timed out after %s (%w)", ErrTimeout, label, r.timeout, context.DeadlineExceeded)
	}
	if runCtx.Err() != nil {
		return nil, runCtx.Err()
	}
	if stdoutBuf.overflow {
		return nil, fmt.Errorf("%s stdout exceeded %d bytes", label, maxOut)
	}
	if waitErr != nil {
		if errors.Is(waitErr, exec.ErrWaitDelay) {
			return nil, fmt.Errorf("%w: %s descendant process held stdio pipes open past %s", ErrTimeout, label, waitDelay)
		}
		errMsg := strings.TrimSpace(stderrBuf.String())
		if errMsg == "" {
			errMsg = waitErr.Error()
		}
		return nil, fmt.Errorf("%s failed: %s", label, errMsg)
	}
	return bytes.TrimSpace(stdoutBuf.Bytes()), nil
}

// NormalizeShellTool validates the requested connector tool, mapping the
// empty value to the default NoOne connector generator.
func NormalizeShellTool(raw string) (string, error) {
	tool := strings.ToLower(strings.TrimSpace(raw))
	switch tool {
	case "", "noone":
		return "noone", nil
	case "suo5":
		return "suo5", nil
	default:
		return "", fmt.Errorf("unsupported shell_tool %q (expected noone or suo5)", raw)
	}
}

// Generate runs javagen-cli.jar via stdin/stdout JSON and validates the response.
func (r *Runner) Generate(ctx context.Context, pskHex string, opts JavaOptions) (*Response, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	pskHex = strings.ToLower(strings.TrimSpace(pskHex))
	if !rePSKHex.MatchString(pskHex) {
		return nil, fmt.Errorf("%w: invalid psk_hex: must be 64 hex characters", ErrInvalidInput)
	}
	psk, err := hex.DecodeString(pskHex)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid psk_hex", ErrInvalidInput)
	}
	siteBaseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid site identity: %w", ErrInvalidInput, err)
	}
	siteBaseIDHex := hex.EncodeToString(siteBaseID[:])
	if explicit := strings.ToLower(strings.TrimSpace(opts.SiteBaseIDHex)); explicit != "" {
		decoded, decodeErr := hex.DecodeString(explicit)
		if decodeErr != nil || len(decoded) != envelope.SiteBaseIDSize {
			return nil, fmt.Errorf("%w: site_base_id_hex must be %d hex characters", ErrInvalidInput, envelope.SiteBaseIDSize*2)
		}
		siteBaseIDHex = explicit
	}
	shellTool, toolErr := NormalizeShellTool(opts.ShellTool)
	if toolErr != nil {
		return nil, fmt.Errorf("%w: %s", ErrInvalidInput, toolErr.Error())
	}
	opts.ShellTool = shellTool
	if shellTool == "suo5" {
		// Suo5 has its own HTTP tunnel protocol and traffic gate; the NNEP
		// traffic contract and traffic_match do not apply.
		opts.TrafficProfile = nil
		opts.TrafficMatch = nil
	}
	if opts.TrafficProfile != nil {
		withHash, hashErr := opts.TrafficProfile.WithHash()
		if hashErr != nil {
			return nil, fmt.Errorf("%w: traffic_profile: %w", ErrInvalidInput, hashErr)
		}
		opts.TrafficProfile = &withHash
	}
	if err := ValidateOptions(opts); err != nil {
		return nil, err
	}
	probe := normalizeProbeOptions(opts.Probe)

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

	req := Request{
		SchemaVersion:           SchemaVersion,
		Container:               canonicalContainer(opts.Container),
		Component:               canonicalComponent(opts.Component),
		ServerVersion:           strings.TrimSpace(opts.ServerVersion),
		TargetJDK:               opts.TargetJDK,
		Debug:                   opts.Debug,
		BypassJavaModule:        opts.BypassJavaModule,
		Shrink:                  opts.Shrink,
		LambdaSuffix:            opts.LambdaSuffix,
		StaticInitialize:        opts.StaticInitialize,
		InjectorHelperClassName: strings.TrimSpace(opts.InjectorHelperClassName),
		Obfuscation:             opts.Obfuscation,
		ObfuscationScope:        strings.TrimSpace(opts.ObfuscationScope),
		Packer:                  normalizePacker(opts.Packer),
		ShellTool:               shellTool,
		Suo5HeaderName:          strings.TrimSpace(opts.Suo5HeaderName),
		Suo5HeaderValue:         opts.Suo5HeaderValue,
		URLPattern:              strings.TrimSpace(opts.URLPattern),
		ClassName:               strings.TrimSpace(opts.ClassName),
		TrafficMatch:            opts.TrafficMatch,
		TrafficProfile:          opts.TrafficProfile,
		Probe:                   probe,
		PSKHex:                  pskHex,
		SiteBaseIDHex:           siteBaseIDHex,
	}
	reqBytes, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("marshal javagen request: %w", err)
	}
	reqBytes = append(reqBytes, '\n')

	outBytes, err := r.runCLI(ctx, rt.javaBin, rt.jarPath, "javagen-cli", maxStdoutBytes, reqBytes)
	if err != nil {
		return nil, err
	}

	var resp Response
	if err := json.Unmarshal(outBytes, &resp); err != nil {
		return nil, fmt.Errorf("decode javagen-cli response: %w", err)
	}
	var expectedProfileID, expectedProfileHash string
	if opts.TrafficProfile != nil {
		withHash, hashErr := opts.TrafficProfile.WithHash()
		if hashErr != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidInput, hashErr)
		}
		expectedProfileID = withHash.ID
		expectedProfileHash = withHash.Hash
	}
	if err := validateResponse(&resp, expectedConnSHA, expectedProfileID, expectedProfileHash, probe); err != nil {
		return nil, err
	}
	return &resp, nil
}

// ValidateOptions validates JavaOptions before invoking the CLI.
func ValidateOptions(opts JavaOptions) error {
	c := canonicalContainer(opts.Container)
	comp := canonicalComponent(opts.Component)
	packer := normalizePacker(opts.Packer)
	if err := validateCapabilityCombination(c, comp, opts.TargetJDK, packer); err != nil {
		return err
	}
	shellTool, toolErr := NormalizeShellTool(opts.ShellTool)
	if toolErr != nil {
		return fmt.Errorf("%w: %s", ErrInvalidInput, toolErr.Error())
	}
	if explicit := strings.ToLower(strings.TrimSpace(opts.SiteBaseIDHex)); explicit != "" {
		decoded, decodeErr := hex.DecodeString(explicit)
		if decodeErr != nil || len(decoded) != envelope.SiteBaseIDSize {
			return fmt.Errorf("%w: site_base_id_hex must be %d hex characters", ErrInvalidInput, envelope.SiteBaseIDSize*2)
		}
	}
	if shellTool == "suo5" {
		headerName := strings.TrimSpace(opts.Suo5HeaderName)
		if headerName != "" {
			if len(headerName) > 128 {
				return fmt.Errorf("%w: suo5_header_name is too long", ErrInvalidInput)
			}
			for i := 0; i < len(headerName); i++ {
				if !traffic.IsHeaderTokenChar(headerName[i]) {
					return fmt.Errorf("%w: invalid character in suo5_header_name", ErrInvalidInput)
				}
			}
		}
		if strings.ContainsAny(opts.Suo5HeaderValue, "\r\n") {
			return fmt.Errorf("%w: suo5_header_value must not contain CR/LF", ErrInvalidInput)
		}
		if len(opts.Suo5HeaderValue) > 512 {
			return fmt.Errorf("%w: suo5_header_value exceeds 512 bytes", ErrInvalidInput)
		}
	}
	validateTraffic := shellTool != "suo5"

	if className := strings.TrimSpace(opts.ClassName); className != "" {
		if !reClassName.MatchString(className) {
			return fmt.Errorf("%w: invalid class_name: must be a valid Java FQCN", ErrInvalidInput)
		}
	}
	if helper := strings.TrimSpace(opts.InjectorHelperClassName); helper != "" && !reClassName.MatchString(helper) {
		return fmt.Errorf("%w: invalid injector_helper_class_name: must be a valid Java FQCN", ErrInvalidInput)
	}
	if scope := strings.ToUpper(strings.TrimSpace(opts.ObfuscationScope)); scope != "" {
		switch scope {
		case "ALL", "MEMSHELL_INJECTOR", "INJECTOR", "MEMSHELL":
		default:
			return fmt.Errorf("%w: unsupported obfuscation_scope=%s", ErrInvalidInput, opts.ObfuscationScope)
		}
	}
	if err := validateProbeOptions(c, comp, opts.Probe); err != nil {
		return err
	}
	if validateTraffic && opts.TrafficProfile != nil {
		if err := opts.TrafficProfile.Validate(); err != nil {
			return fmt.Errorf("%w: traffic_profile: %w", ErrInvalidInput, err)
		}
		if err := validateJavaTrafficProfile(*opts.TrafficProfile, comp); err != nil {
			return fmt.Errorf("%w: %w", ErrInvalidInput, err)
		}
	}

	isStandalone := comp == "servlet" || comp == "jakarta_servlet" || comp == "spring_controller" || comp == "spring_jakarta_controller"
	if isStandalone && strings.TrimSpace(opts.URLPattern) == "" {
		return fmt.Errorf("%w: url_pattern is required for %s", ErrInvalidInput, comp)
	}

	if !validateTraffic {
		return nil
	}
	if opts.TrafficMatch != nil {
		mode := strings.ToLower(strings.TrimSpace(opts.TrafficMatch.Mode))
		switch mode {
		case "none":
			if !isStandalone {
				return fmt.Errorf("%w: traffic_match.mode=none is only allowed for standalone components (servlet, jakarta_servlet, spring_controller, spring_jakarta_controller)", ErrInvalidInput)
			}
		case "header", "req_param":
			if mode == "req_param" && isNativeDubboComponent(comp) {
				return fmt.Errorf("%w: unsupported_combination traffic_match.mode=req_param component=%s", ErrInvalidInput, comp)
			}
			if strings.TrimSpace(opts.TrafficMatch.Name) == "" {
				return fmt.Errorf("%w: traffic_match.name is required for mode %s", ErrInvalidInput, mode)
			}
		case "":
			return fmt.Errorf("%w: traffic_match.mode is required", ErrInvalidInput)
		default:
			return fmt.Errorf("%w: unsupported traffic_match.mode: %s", ErrInvalidInput, opts.TrafficMatch.Mode)
		}
	} else if !isStandalone && !trafficProfileHasNonBodyMatch(opts.TrafficProfile) {
		return fmt.Errorf("%w: traffic_match is required for %s", ErrInvalidInput, comp)
	}

	return nil
}

func canonicalContainer(value string) string {
	normalized := strings.ToLower(strings.TrimSpace(value))
	switch strings.NewReplacer("-", "", "_", "", " ", "").Replace(normalized) {
	case "springmvc":
		return "spring_mvc"
	case "springwebflux":
		return "spring_webflux"
	case "springcloudgateway", "scg":
		return "spring_cloud_gateway"
	case "xxljob":
		return "xxljob"
	case "dubbo", "apachedubbo":
		return "dubbo"
	case "grpc", "grpcjava":
		return "grpc"
	case "quartz":
		return "quartz"
	default:
		return normalized
	}
}

func isNativeDubboComponent(component string) bool {
	return component == "dubbo_filter" || component == "dubbo_exporter" || component == "dubbo_service"
}

func validateJavaTrafficProfile(profile traffic.TrafficProfile, component string) error {
	isRawWS := component == "raw_websocket" || component == "jakarta_raw_websocket"
	if isRawWS {
		p := profile.Normalized()
		p.Protocol = traffic.ProtocolWS
		p.Hash = ""
		if err := p.Validate(); err != nil {
			return fmt.Errorf("unsupported_combination raw_websocket: %w", err)
		}
	}
	if isNativeDubboComponent(component) {
		p := profile.Normalized()
		p.Protocol = traffic.ProtocolDubbo
		p.Hash = ""
		if err := p.Validate(); err != nil {
			return fmt.Errorf("unsupported_combination dubbo: %w", err)
		}
	}
	for _, rule := range profile.Request.Match {
		location := strings.ToLower(strings.TrimSpace(rule.Location))
		if location != "header" && location != "query" && location != "cookie" && location != "content_type" && location != "path" {
			return fmt.Errorf("unsupported_combination match.location=%s", location)
		}
	}
	requestCarrier := strings.ToLower(strings.TrimSpace(profile.Request.Carrier.Type))
	responseCarrier := strings.ToLower(strings.TrimSpace(profile.Response.Carrier.Type))
	if responseCarrier != traffic.CarrierRawBody && responseCarrier != traffic.CarrierTemplate && responseCarrier != traffic.CarrierHeader && responseCarrier != traffic.CarrierCookie {
		return fmt.Errorf("unsupported_combination response.carrier.type=%s", responseCarrier)
	}
	if requestCarrier != traffic.CarrierRawBody && requestCarrier != traffic.CarrierTemplate && requestCarrier != traffic.CarrierFormField && requestCarrier != traffic.CarrierMultipartField && requestCarrier != traffic.CarrierHeader && requestCarrier != traffic.CarrierCookie && requestCarrier != traffic.CarrierQuery {
		return fmt.Errorf("unsupported_combination request.carrier.type=%s", requestCarrier)
	}
	if profile.Response.Carrier.Type == traffic.CarrierTemplate {
		template := profile.Response.Carrier.Template
		for _, token := range []string{"{{timestamp}}", "{{timestamp_ms}}", "{{uuid}}", "{{rand_hex:"} {
			if strings.Contains(template, token) {
				return fmt.Errorf("unsupported_combination response.template dynamic placeholder")
			}
		}
	}
	return nil
}

func normalizePacker(packer string) string {
	value := strings.TrimSpace(packer)
	switch strings.ToLower(value) {
	case "", "base64":
		return "DefaultBase64"
	case "jsp":
		return "ClassLoaderJSP"
	case "class":
		return "class"
	default:
		return value
	}
}

var componentAliases = map[string]string{
	"jakartafilter":               "jakarta_filter",
	"jakartavalve":                "jakarta_valve",
	"jakartalistener":             "jakarta_listener",
	"jakartaservlet":              "jakarta_servlet",
	"interceptor":                 "spring_interceptor",
	"jakartainterceptor":          "spring_jakarta_interceptor",
	"jakarta_interceptor":         "spring_jakarta_interceptor",
	"jakarta_spring_interceptor":  "spring_jakarta_interceptor",
	"controller":                  "spring_controller",
	"controllerhandler":           "spring_controller",
	"controller_handler":          "spring_controller",
	"jakartacontroller":           "spring_jakarta_controller",
	"jakartacontrollerhandler":    "spring_jakarta_controller",
	"jakarta_controller":          "spring_jakarta_controller",
	"jakarta_controller_handler":  "spring_jakarta_controller",
	"jakarta_spring_controller":   "spring_jakarta_controller",
	"webfilter":                   "spring_webflux_filter",
	"webflux_filter":              "spring_webflux_filter",
	"web_filter":                  "spring_webflux_filter",
	"spring_webflux_web_filter":   "spring_webflux_filter",
	"nettyhandler":                "spring_webflux_netty_handler",
	"webflux_netty_handler":       "spring_webflux_netty_handler",
	"netty_handler":               "spring_webflux_netty_handler",
	"handlermethod":               "spring_webflux_handler_method",
	"webflux_handler_method":      "spring_webflux_handler_method",
	"handler_method":              "spring_webflux_handler_method",
	"handlerfunction":             "spring_webflux_handler_function",
	"webflux_handler_function":    "spring_webflux_handler_function",
	"handler_function":            "spring_webflux_handler_function",
	"xxljob_netty_handler":        "xxljob_netty_handler",
	"agentfilterchain":            "agent_filter_chain",
	"filter_chain":                "agent_filter_chain",
	"agentcontextvalve":           "catalina_agent_context_valve",
	"context_valve":               "catalina_agent_context_valve",
	"agenthandler":                "jetty_agent_handler",
	"agent_handler":               "jetty_agent_handler",
	"agentservlethandler":         "undertow_agent_servlet_handler",
	"agent_servlet_handler":       "undertow_agent_servlet_handler",
	"servlet_handler_agent":       "undertow_agent_servlet_handler",
	"agentframeworkservlet":       "spring_agent_framework_servlet",
	"framework_servlet":           "spring_agent_framework_servlet",
	"rawwebsocket":                "raw_websocket",
	"jakartarawwebsocket":         "jakarta_raw_websocket",
	"websocket":                   "websocket",
	"jakartawebsocket":            "jakarta_websocket",
	"agentservletcontext":         "weblogic_agent_servlet_context",
	"weblogicagentservletcontext": "weblogic_agent_servlet_context",
	"agent_servlet_context":       "weblogic_agent_servlet_context",
	"agentfiltermanager":          "was_agent_filter_manager",
	"wasagentfiltermanager":       "was_agent_filter_manager",
	"agent_filter_manager":        "was_agent_filter_manager",
	"upgrade":                     "upgrade",
	"handler":                     "handler",
	"jakartahandler":              "jakarta_handler",
	"proxyvalve":                  "proxy_valve",
	"jakartaproxyvalve":           "jakarta_proxy_valve",
	"dubbofilter":                 "dubbo_filter",
	"dubboexporter":               "dubbo_exporter",
	"dubboservice":                "dubbo_service",
	"tripleservice":               "triple_service",
	"dubbotriple":                 "triple_service",
	"grpcinterceptor":             "grpc_interceptor",
	"grpcserverinterceptor":       "grpc_interceptor",
	"grpcservice":                 "grpc_service",
	"scgglobalfilter":             "scg_global_filter",
	"globalfilter":                "scg_global_filter",
	"xxljobhandler":               "xxljob_job_handler",
	"xxljobjobhandler":            "xxljob_job_handler",
	"jobhandler":                  "xxljob_job_handler",
	"ijobhandler":                 "xxljob_job_handler",
	"quartzjob":                   "quartz_job",
}

var supportedContainerComponents = map[string]map[string]bool{
	"tomcat": {
		"filter":                       true,
		"jakarta_filter":               true,
		"valve":                        true,
		"jakarta_valve":                true,
		"proxy_valve":                  true,
		"jakarta_proxy_valve":          true,
		"listener":                     true,
		"jakarta_listener":             true,
		"servlet":                      true,
		"jakarta_servlet":              true,
		"upgrade":                      true,
		"agent_filter_chain":           true,
		"catalina_agent_context_valve": true,
		"websocket":                    true,
		"jakarta_websocket":            true,
		"raw_websocket":                true,
		"jakarta_raw_websocket":        true,
	},
	"jetty": {
		"filter":                true,
		"jakarta_filter":        true,
		"listener":              true,
		"jakarta_listener":      true,
		"servlet":               true,
		"jakarta_servlet":       true,
		"customizer":            true,
		"handler":               true,
		"jakarta_handler":       true,
		"jetty_agent_handler":   true,
		"websocket":             true,
		"jakarta_websocket":     true,
		"raw_websocket":         true,
		"jakarta_raw_websocket": true,
	},
	"undertow": {
		"filter":                         true,
		"jakarta_filter":                 true,
		"listener":                       true,
		"jakarta_listener":               true,
		"servlet":                        true,
		"jakarta_servlet":                true,
		"undertow_agent_servlet_handler": true,
		"websocket":                      true,
		"jakarta_websocket":              true,
		"raw_websocket":                  true,
		"jakarta_raw_websocket":          true,
	},
	"spring_mvc": {
		"spring_interceptor":             true,
		"spring_jakarta_interceptor":     true,
		"spring_controller":              true,
		"spring_jakarta_controller":      true,
		"spring_agent_framework_servlet": true,
	},
	"spring_webflux": {
		"spring_webflux_filter":           true,
		"spring_webflux_netty_handler":    true,
		"spring_webflux_handler_method":   true,
		"spring_webflux_handler_function": true,
		"scg_global_filter":               true,
	},
	"spring_cloud_gateway": {
		"scg_global_filter": true,
	},
	"jetty5": {"filter": true, "listener": true, "servlet": true},
	"jboss": {
		"listener": true, "filter": true, "valve": true, "proxy_valve": true,
		"agent_filter_chain": true, "catalina_agent_context_valve": true,
		"websocket": true, "raw_websocket": true,
	},
	"resin": {
		"listener": true, "filter": true, "websocket": true, "raw_websocket": true, "servlet": true, "agent_filter_chain": true,
	},
	"resin2": {"filter": true, "servlet": true},
	"weblogic": {
		"listener": true, "jakarta_listener": true, "filter": true, "jakarta_filter": true,
		"servlet": true, "jakarta_servlet": true,
		"websocket": true, "jakarta_websocket": true, "raw_websocket": true, "jakarta_raw_websocket": true,
		"weblogic_agent_servlet_context": true,
	},
	"websphere": {
		"listener": true, "filter": true, "servlet": true,
		"websocket": true, "jakarta_websocket": true, "raw_websocket": true,
		"was_agent_filter_manager": true,
	},
	"glassfish": {
		"listener": true, "jakarta_listener": true, "filter": true, "jakarta_filter": true,
		"valve": true, "jakarta_valve": true, "agent_filter_chain": true,
		"catalina_agent_context_valve": true,
		"websocket":                    true, "jakarta_websocket": true, "raw_websocket": true, "jakarta_raw_websocket": true,
	},
	"tongweb": {
		"listener": true, "jakarta_listener": true, "filter": true, "jakarta_filter": true,
		"valve": true, "jakarta_valve": true, "agent_filter_chain": true,
		"catalina_agent_context_valve": true,
		"websocket":                    true, "jakarta_websocket": true, "raw_websocket": true, "jakarta_raw_websocket": true,
	},
	"bes": {
		"listener": true, "jakarta_listener": true, "filter": true, "jakarta_filter": true,
		"valve": true, "jakarta_valve": true, "agent_filter_chain": true,
		"catalina_agent_context_valve": true,
		"websocket":                    true, "jakarta_websocket": true, "raw_websocket": true, "jakarta_raw_websocket": true,
	},
	"inforsuite": {
		"listener": true, "jakarta_listener": true, "filter": true, "jakarta_filter": true,
		"valve": true, "jakarta_valve": true, "agent_filter_chain": true,
		"catalina_agent_context_valve": true,
		"websocket":                    true, "jakarta_websocket": true, "raw_websocket": true, "jakarta_raw_websocket": true,
	},
	"apusic": {
		"listener": true, "filter": true, "servlet": true, "agent_filter_chain": true,
		"websocket": true, "raw_websocket": true,
	},
	"xxljob": {
		"xxljob_netty_handler": true,
		"xxljob_job_handler":   true,
	},
	"dubbo": {
		"dubbo_filter":   true,
		"dubbo_exporter": true,
		"dubbo_service":  true,
		"triple_service": true,
	},
	"grpc": {
		"grpc_interceptor": true,
		"grpc_service":     true,
	},
	"quartz": {
		"quartz_job": true,
	},
}

func canonicalComponent(component string) string {
	comp := strings.ToLower(strings.TrimSpace(component))
	if mapped, ok := componentAliases[comp]; ok {
		return mapped
	}
	return comp
}

// The first release matrix is deliberately finite. A generated artifact is
// accepted only when every axis is represented by a tested adapter path.
func validateCapabilityCombination(container, component string, targetJDK int, packer string) error {
	components, ok := supportedContainerComponents[container]
	if !ok {
		return fmt.Errorf("%w: unsupported_combination container=%s", ErrInvalidInput, container)
	}
	if !rePackerName.MatchString(packer) {
		return fmt.Errorf("%w: unsupported_combination packer=%s", ErrInvalidInput, packer)
	}
	if targetJDK != 0 && targetJDK != 6 && targetJDK != 8 && targetJDK != 11 && targetJDK != 17 && targetJDK != 21 && targetJDK != 25 {
		return fmt.Errorf("%w: unsupported_combination target_jdk=%d", ErrInvalidInput, targetJDK)
	}
	if !components[component] {
		return fmt.Errorf("%w: unsupported_combination container=%s component=%s", ErrInvalidInput, container, component)
	}
	if targetJDK == 6 && requiresJava8Runtime(container, component) {
		return fmt.Errorf("%w: unsupported_combination target_jdk=6 container=%s component=%s", ErrInvalidInput, container, component)
	}
	return nil
}

func requiresJava8Runtime(container, component string) bool {
	switch container {
	case "dubbo", "grpc", "spring_cloud_gateway", "xxljob", "quartz":
		return true
	case "spring_webflux":
		return component == "scg_global_filter"
	default:
		return false
	}
}

func trafficProfileHasNonBodyMatch(profile *traffic.TrafficProfile) bool {
	if profile == nil {
		return false
	}
	for _, rule := range profile.Request.Match {
		loc := strings.ToLower(strings.TrimSpace(rule.Location))
		if loc == "header" || loc == "query" || loc == "cookie" || loc == "path" {
			return true
		}
	}
	return false
}

func validProbeHeaderToken(value string) bool {
	for i := 0; i < len(value); i++ {
		if !traffic.IsHeaderTokenChar(value[i]) {
			return false
		}
	}
	return true
}

func normalizeProbeOptions(probe *ProbeOptions) *ProbeOptions {
	if probe == nil || !probe.Enabled {
		return nil
	}
	method := strings.TrimSpace(probe.Method)
	if method == "" {
		method = probeMethodResponseBody
	}
	normalized := &ProbeOptions{Enabled: true, Method: method}
	if method == probeMethodResponseHeader {
		normalized.RespHeaderName = strings.TrimSpace(probe.RespHeaderName)
	}
	return normalized
}

func validateProbeOptions(container, component string, probe *ProbeOptions) error {
	if probe == nil || !probe.Enabled {
		return nil
	}
	switch container {
	case "spring_webflux", "spring_cloud_gateway", "xxljob", "dubbo", "grpc", "quartz":
		return fmt.Errorf("%w: unsupported_combination probe unsupported for container=%s component=%s", ErrInvalidInput, container, component)
	}
	if strings.Contains(component, "agent") {
		return fmt.Errorf("%w: unsupported_combination probe unsupported for container=%s component=%s", ErrInvalidInput, container, component)
	}
	method := strings.TrimSpace(probe.Method)
	if method == "" {
		method = probeMethodResponseBody
	}
	if method != probeMethodResponseBody && method != probeMethodResponseHeader {
		return fmt.Errorf("%w: invalid probe.method: must be ResponseBody or ResponseHeader", ErrInvalidInput)
	}
	if method == probeMethodResponseHeader {
		headerName := strings.TrimSpace(probe.RespHeaderName)
		if headerName != "" && !validProbeHeaderToken(headerName) {
			return fmt.Errorf("%w: invalid probe.resp_header_name: must be an HTTP header token", ErrInvalidInput)
		}
	}
	return nil
}

func validateProbeResponse(actual *ProbeResult, expected *ProbeOptions) error {
	if expected == nil {
		if actual != nil {
			return fmt.Errorf("%w: unexpected probe result in response with probe disabled", ErrIntegrity)
		}
		return nil
	}
	if actual == nil || !actual.Enabled {
		return fmt.Errorf("%w: missing probe result in response", ErrIntegrity)
	}
	method := strings.TrimSpace(actual.Method)
	if method != expected.Method {
		return fmt.Errorf("%w: probe.method mismatch: got %q, want %q", ErrIntegrity, actual.Method, expected.Method)
	}
	headerName := strings.TrimSpace(actual.RespHeaderName)
	if method == probeMethodResponseBody {
		if headerName != "" {
			return fmt.Errorf("%w: ResponseBody probe returned unexpected resp_header_name %q", ErrIntegrity, actual.RespHeaderName)
		}
		return nil
	}
	if headerName == "" {
		return fmt.Errorf("%w: ResponseHeader probe missing resolved resp_header_name", ErrIntegrity)
	}
	if !validProbeHeaderToken(headerName) {
		return fmt.Errorf("%w: ResponseHeader probe returned invalid resp_header_name %q", ErrIntegrity, actual.RespHeaderName)
	}
	if expected.RespHeaderName != "" && headerName != expected.RespHeaderName {
		return fmt.Errorf("%w: probe.resp_header_name mismatch: got %q, want %q", ErrIntegrity, actual.RespHeaderName, expected.RespHeaderName)
	}
	return nil
}

func validateResponse(resp *Response, expectedConnSHA, expectedProfileID, expectedProfileHash string, expectedProbe *ProbeOptions) error {
	if resp.SchemaVersion != SchemaVersion {
		return fmt.Errorf("%w: unexpected javagen schema_version: %q", ErrIntegrity, resp.SchemaVersion)
	}
	if resp.Protocol != ProtocolName {
		return fmt.Errorf("%w: unexpected javagen protocol: %q", ErrIntegrity, resp.Protocol)
	}
	if !strings.EqualFold(strings.TrimSpace(resp.ConnectorSHA256), expectedConnSHA) {
		return fmt.Errorf("%w: connector_sha256 mismatch: got %s, want %s", ErrIntegrity, resp.ConnectorSHA256, expectedConnSHA)
	}
	if expectedProfileID != "" && resp.TrafficProfileID != expectedProfileID {
		return fmt.Errorf("%w: traffic_profile_id mismatch: got %s, want %s", ErrIntegrity, resp.TrafficProfileID, expectedProfileID)
	}
	if expectedProfileHash != "" && !strings.EqualFold(strings.TrimSpace(resp.TrafficProfileHash), expectedProfileHash) {
		return fmt.Errorf("%w: traffic_profile_hash mismatch: got %s, want %s", ErrIntegrity, resp.TrafficProfileHash, expectedProfileHash)
	}
	if err := validateProbeResponse(resp.Probe, expectedProbe); err != nil {
		return err
	}
	if len(resp.Artifacts) == 0 {
		return fmt.Errorf("%w: javagen-cli returned no artifacts", ErrIntegrity)
	}
	for i, art := range resp.Artifacts {
		if strings.TrimSpace(art.Filename) == "" {
			return fmt.Errorf("%w: artifact[%d] missing filename", ErrIntegrity, i)
		}
		var raw []byte
		switch strings.ToLower(strings.TrimSpace(art.Encoding)) {
		case "utf8":
			raw = []byte(art.Content)
		case "base64":
			var err error
			raw, err = base64.StdEncoding.DecodeString(art.Content)
			if err != nil {
				return fmt.Errorf("%w: artifact[%d] (%s) invalid base64: %w", ErrIntegrity, i, art.Filename, err)
			}
		default:
			return fmt.Errorf("%w: artifact[%d] (%s) unsupported encoding: %q", ErrIntegrity, i, art.Filename, art.Encoding)
		}
		sum := sha256.Sum256(raw)
		gotSHA := hex.EncodeToString(sum[:])
		if !strings.EqualFold(strings.TrimSpace(art.SHA256), gotSHA) {
			return fmt.Errorf("%w: artifact[%d] (%s) sha256 mismatch: got %s, computed %s", ErrIntegrity, i, art.Filename, art.SHA256, gotSHA)
		}
	}
	return nil
}

func verifyRuntimeIntegrity(dir, expectedConnSHA string) error {
	manifestPath := filepath.Join(dir, manifestName)
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		return fmt.Errorf("%w: read %s: %w", ErrIntegrity, manifestName, err)
	}
	var mf Manifest
	if err := json.Unmarshal(raw, &mf); err != nil {
		return fmt.Errorf("%w: parse %s: %w", ErrIntegrity, manifestName, err)
	}
	if strings.TrimSpace(mf.SchemaVersion) != SchemaVersion {
		return fmt.Errorf("%w: manifest schema_version mismatch: got %q, want %q", ErrIntegrity, mf.SchemaVersion, SchemaVersion)
	}
	if expectedConnSHA != "" && !strings.EqualFold(strings.TrimSpace(mf.ConnectorSHA256), expectedConnSHA) {
		return fmt.Errorf("%w: manifest connector_sha256 mismatch: got %s, want %s", ErrIntegrity, mf.ConnectorSHA256, expectedConnSHA)
	}
	wantJarSHA := strings.TrimSpace(mf.JarSHA256)
	if !reSHA256Hex.MatchString(wantJarSHA) {
		return fmt.Errorf("%w: manifest cli_jar_sha256 is missing or invalid", ErrIntegrity)
	}
	gotJarSHA, err := fileSHA256Hex(filepath.Join(dir, cliJarName))
	if err != nil {
		return fmt.Errorf("%w: hash %s: %w", ErrIntegrity, cliJarName, err)
	}
	if !strings.EqualFold(gotJarSHA, wantJarSHA) {
		return fmt.Errorf("%w: %s sha256 mismatch: got %s, want %s", ErrIntegrity, cliJarName, gotJarSHA, wantJarSHA)
	}
	return verifyManifestLibs(filepath.Join(dir, "lib"), mf.LibsSHA256)
}

func verifyManifestLibs(libDir string, declared map[string]string) error {
	entries, readLibErr := os.ReadDir(libDir)
	if readLibErr != nil {
		if !errors.Is(readLibErr, os.ErrNotExist) || len(declared) > 0 {
			return fmt.Errorf("%w: read lib directory: %w", ErrIntegrity, readLibErr)
		}
		return nil
	}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(strings.ToLower(name), ".jar") {
			continue
		}
		if _, ok := declared[name]; !ok {
			return fmt.Errorf("%w: undeclared jar in lib/: %s", ErrIntegrity, name)
		}
	}

	declaredNames := make([]string, 0, len(declared))
	for name := range declared {
		declaredNames = append(declaredNames, name)
	}
	slices.Sort(declaredNames)
	for _, name := range declaredNames {
		if !isSafeJarFilename(name) {
			return fmt.Errorf("%w: invalid lib jar entry in manifest: %q", ErrIntegrity, name)
		}
		wantSHA := strings.TrimSpace(declared[name])
		if !reSHA256Hex.MatchString(wantSHA) {
			return fmt.Errorf("%w: invalid sha256 for lib/%s in manifest", ErrIntegrity, name)
		}
		gotSHA, err := fileSHA256Hex(filepath.Join(libDir, name))
		if err != nil {
			return fmt.Errorf("%w: hash lib/%s: %w", ErrIntegrity, name, err)
		}
		if !strings.EqualFold(gotSHA, wantSHA) {
			return fmt.Errorf("%w: lib/%s sha256 mismatch: got %s, want %s", ErrIntegrity, name, gotSHA, wantSHA)
		}
	}
	return nil
}

func isSafeJarFilename(name string) bool {
	return name != "" &&
		filepath.Base(name) == name &&
		!strings.ContainsAny(name, `/\`) &&
		strings.HasSuffix(strings.ToLower(name), ".jar")
}

func fileSHA256Hex(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return "", fmt.Errorf("%s is a directory", path)
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func sanitizedSubprocessEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, entry := range env {
		key, _, ok := strings.Cut(entry, "=")
		if ok && strings.EqualFold(key, pluginsDirEnvVar) {
			continue
		}
		out = append(out, entry)
	}
	return out
}

func expectedConnectorSHA256() (string, error) {
	b, err := assets.ConnectorArtifact("java")
	if err != nil {
		return "", fmt.Errorf("load builtin java connector: %w", err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

type runtimeCandidate struct {
	dir             string
	fallbackJavaBin string
	allowSystemJava bool
}

type resolvedRuntime struct {
	dir        string
	javaBin    string
	jarPath    string
	javaSource string
	bundledJRE bool
}

func (r *Runner) discoverRuntime() (resolvedRuntime, error) {
	exePath, _ := os.Executable()
	wd, _ := os.Getwd()
	return discoverRuntimeDetailedWith(exePath, wd, r.ConfiguredJavaPath())
}

func discoverRuntimeWith(exePath, wd string) (dir, javaBin, jarPath string, err error) {
	rt, err := discoverRuntimeDetailedWith(exePath, wd, "")
	if err != nil {
		return "", "", "", err
	}
	return rt.dir, rt.javaBin, rt.jarPath, nil
}

func discoverRuntimeDetailedWith(exePath, wd, configuredJavaPath string) (resolvedRuntime, error) {
	javaExe := javaExecutableName()

	if envDir := strings.TrimSpace(os.Getenv("NOONE_JAVAGEN_DIR")); envDir != "" {
		return resolveCandidateDetailed(runtimeCandidate{dir: envDir, allowSystemJava: true}, javaExe, configuredJavaPath)
	}

	var candidates []runtimeCandidate
	seen := make(map[string]struct{})
	addCandidate := func(c, fallbackJavaBin string) {
		c = strings.TrimSpace(c)
		if c == "" {
			return
		}
		clean := filepath.Clean(c)
		if _, ok := seen[clean]; ok {
			return
		}
		seen[clean] = struct{}{}
		candidates = append(candidates, runtimeCandidate{
			dir:             clean,
			fallbackJavaBin: strings.TrimSpace(fallbackJavaBin),
			allowSystemJava: true,
		})
	}

	if exePath != "" {
		if resolvedExe, err := filepath.EvalSymlinks(exePath); err == nil && resolvedExe != "" {
			resolvedDir := filepath.Dir(resolvedExe)
			addCandidate(filepath.Join(resolvedDir, "javagen"), "")
			addCandidate(filepath.Join(resolvedDir, "..", "Resources", "javagen"), "")
		}
		exeDir := filepath.Dir(exePath)
		addCandidate(filepath.Join(exeDir, "javagen"), "")
		addCandidate(filepath.Join(exeDir, "..", "Resources", "javagen"), "")
	}

	if isDevMode(exePath) {
		hostPlatform := runtime.GOOS + "-" + runtime.GOARCH
		for _, root := range devProjectRoots(exePath, wd) {
			hostJREJava := filepath.Join(root, "build", "jre", hostPlatform, "jre", "bin", javaExe)
			addCandidate(filepath.Join(root, "build", "javagen"), hostJREJava)
			addCandidate(filepath.Join(root, "runtimes", "javagen-cli", "build", "javagen-dist"), hostJREJava)
		}
	}

	var lastErr error
	var lastPartial resolvedRuntime
	for _, c := range candidates {
		rt, resolveErr := resolveCandidateDetailed(c, javaExe, configuredJavaPath)
		if resolveErr == nil {
			return rt, nil
		}
		if rt.dir != "" {
			lastPartial = rt
			lastErr = resolveErr
		}
	}
	if lastErr != nil {
		return lastPartial, lastErr
	}
	return resolvedRuntime{}, ErrUnavailable
}

func resolveCandidateDetailed(c runtimeCandidate, javaExe, configuredJavaPath string) (resolvedRuntime, error) {
	jar := filepath.Join(c.dir, cliJarName)
	if info, statErr := os.Stat(jar); statErr != nil || info.IsDir() {
		return resolvedRuntime{}, ErrUnavailable
	}
	bundledJava := filepath.Join(c.dir, "jre", "bin", javaExe)
	hasBundled := isRegularFile(bundledJava)
	partial := resolvedRuntime{
		dir:        c.dir,
		jarPath:    jar,
		bundledJRE: hasBundled,
	}

	if trimmed := strings.TrimSpace(configuredJavaPath); trimmed != "" {
		resolvedBin, err := ResolveJavaExecutable(trimmed)
		if err != nil {
			return partial, fmt.Errorf("%w: configured java path: %w", ErrUnavailable, err)
		}
		partial.javaBin = resolvedBin
		partial.javaSource = JavaSourceCustom
		return partial, nil
	}

	if hasBundled {
		partial.javaBin = bundledJava
		partial.javaSource = JavaSourceBundled
		return partial, nil
	}
	if c.fallbackJavaBin != "" && isRegularFile(c.fallbackJavaBin) {
		partial.javaBin = c.fallbackJavaBin
		partial.javaSource = JavaSourceBundled
		return partial, nil
	}
	if c.allowSystemJava {
		if sysJava, src, ok := findSystemJavaWithSource(javaExe); ok {
			partial.javaBin = sysJava
			partial.javaSource = src
			return partial, nil
		}
	}
	return partial, fmt.Errorf("%w: javagen-cli.jar found in %s but no Java 8+ runtime was detected; install JDK 8+ or configure Java path in Settings -> Workspace", ErrUnavailable, c.dir)
}

func isDevMode(exePath string) bool {
	return strings.TrimSpace(os.Getenv("MYGO_DEV")) != "" ||
		strings.TrimSpace(os.Getenv("MYGO_DEV_URL")) != "" ||
		strings.EqualFold(strings.TrimSpace(os.Getenv("MYGO_ENV")), "development") ||
		mygoDevRootFromExecutable(exePath) != ""
}

func mygoDevRootFromExecutable(exePath string) string {
	if exePath == "" {
		return ""
	}
	slashed := filepath.ToSlash(filepath.Clean(exePath))
	const marker = "/.mygo/dev/"
	idx := strings.Index(slashed, marker)
	if idx <= 0 {
		return ""
	}
	return filepath.FromSlash(slashed[:idx])
}

func devProjectRoots(exePath, wd string) []string {
	var roots []string
	seen := make(map[string]struct{})
	addRoot := func(r string) {
		r = strings.TrimSpace(r)
		if r == "" {
			return
		}
		clean := filepath.Clean(r)
		if _, ok := seen[clean]; ok {
			return
		}
		seen[clean] = struct{}{}
		roots = append(roots, clean)
	}
	addRoot(mygoDevRootFromExecutable(exePath))
	addRoot(wd)
	return roots
}

type limitedBuffer struct {
	buf      bytes.Buffer
	limit    int
	overflow bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > b.limit {
		b.overflow = true
		remaining := b.limit - b.buf.Len()
		if remaining > 0 {
			b.buf.Write(p[:remaining])
		}
		return len(p), nil
	}
	return b.buf.Write(p)
}

func (b *limitedBuffer) Bytes() []byte  { return b.buf.Bytes() }
func (b *limitedBuffer) String() string { return b.buf.String() }
