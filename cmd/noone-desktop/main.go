package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"noone/internal/app"
	"noone/internal/applog"
	"noone/internal/buildinfo"
	"noone/internal/mcpserver"
	"noone/internal/uiassets"
	"noone/internal/update"
	"noone/internal/webapi"
)

type desktopRunConfig struct {
	uiBaseURL    string
	uiURL        string
	apiURL       string
	sessionToken string
	apiSrv       *webapi.Server
	shutdown     func()
}

func isLoopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func frontendDevURL(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || !isLoopbackHost(u.Hostname()) {
		return "", fmt.Errorf("development frontend must be a loopback HTTP URL")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func devBrowserDebugURL(uiBaseURL, sessionToken string) string {
	base := strings.TrimRight(strings.TrimSpace(uiBaseURL), "/")
	token := strings.TrimSpace(sessionToken)
	if base == "" || token == "" {
		return ""
	}
	return fmt.Sprintf("%s/#noone-dev-token=%s", base, url.QueryEscape(token))
}

func frontendPreload(devOrigin, apiBaseURL, token string) (string, error) {
	resolvedAPIBaseURL := ""
	if devOrigin == "" {
		resolvedAPIBaseURL = strings.TrimRight(strings.TrimSpace(apiBaseURL), "/")
	}
	config, err := json.Marshal(map[string]string{
		"apiBaseURL": resolvedAPIBaseURL,
		"token":      token,
	})
	if err != nil {
		return "", err
	}
	// WebView2 on Windows maps custom schemes (mygo://localhost) to http://mygo.localhost.
	allowedOrigins := []string{"mygo://localhost", "http://mygo.localhost"}
	if devOrigin != "" {
		allowedOrigins = append(allowedOrigins, devOrigin)
	}
	origins, err := json.Marshal(allowedOrigins)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(`(() => {
  if (!%s.includes(location.origin) || window.top !== window) return;
  Object.defineProperty(window, '__NOONE__', {
    value: Object.freeze(%s),
    writable: false,
  });
})();`, origins, config), nil
}

func generateSessionToken() string {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		log.Fatalf("generate session token: %v", err)
	}
	return hex.EncodeToString(b)
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	// The CLI generates bindings by running the app with MYGO_GENERATE set.
	// NoOne uses its typed REST client, not mygo.Bind, so skip app startup.
	if os.Getenv("MYGO_GENERATE") != "" {
		return nil
	}
	syncDesktopBuildInfo()

	home, _ := os.UserHomeDir()
	defaultWorkspace := filepath.Join(home, ".noone")
	defaultHTTPAddr := ""
	if os.Getenv("MYGO_DEV_URL") != "" {
		defaultWorkspace = filepath.Join(home, ".noone", "development")
		defaultHTTPAddr = "127.0.0.1:18760"
	}

	embeddedUI := uiassets.FS()
	defaultHeadless := !desktopGUIAvailable && embeddedUI == nil

	showVersion := flag.Bool("version", false, "Print NoOne version and exit")
	workspaceDir := flag.String("workspace", defaultWorkspace, "Path to local NoOne workspace directory")
	frontendURL := flag.String("dev-url", os.Getenv("MYGO_DEV_URL"), "Loopback Vite URL for development")
	httpAddr := flag.String("http-addr", defaultHTTPAddr, "Loopback HTTP address for Desktop API")
	mcpAddr := flag.String("mcp-addr", "127.0.0.1:18765", "Loopback address for Streamable HTTP MCP server")
	mcpAutoStart := flag.Bool("mcp-auto-start", true, "Automatically start Streamable HTTP MCP server on launch")
	staticDir := flag.String("static-dir", "", "Serve frontend assets from this directory in headless mode")
	headless := flag.Bool("headless", defaultHeadless, "Run loopback HTTP server without opening a native desktop window or system browser")
	flag.Parse()

	var mcpAddrFlagSet, mcpAutoStartFlagSet bool
	flag.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "mcp-addr":
			mcpAddrFlagSet = true
		case "mcp-auto-start":
			mcpAutoStartFlagSet = true
		}
	})

	if *showVersion {
		if commit := buildinfo.EffectiveCommit(); commit != "" {
			fmt.Printf("noone %s (%s)\n", buildinfo.EffectiveVersion(), commit)
		} else {
			fmt.Printf("noone %s\n", buildinfo.EffectiveVersion())
		}
		return nil
	}

	if exePath, exeErr := os.Executable(); exeErr == nil {
		update.CleanLeftovers(exePath)
	}

	appLogger, err := applog.Install(*workspaceDir, applog.Options{
		AlsoStderr:   true,
		CaptureCrash: true,
	})
	if err != nil {
		log.Printf("warning: persistent log unavailable: %v", err)
	}
	var closeLoggerOnce sync.Once
	closeLogger := func() {
		closeLoggerOnce.Do(func() {
			if appLogger != nil {
				_ = appLogger.Close()
			}
		})
	}
	defer closeLogger()

	uiBaseURL, err := frontendDevURL(*frontendURL)
	if err != nil {
		return err
	}

	listenAddr := *httpAddr
	if listenAddr == "" {
		if *headless {
			listenAddr = "127.0.0.1:18760"
		} else {
			listenAddr = "127.0.0.1:0"
		}
	}

	host, _, err := net.SplitHostPort(listenAddr)
	if err != nil || !isLoopbackHost(host) {
		return fmt.Errorf("refusing to bind Desktop API to non-loopback address %q (must be 127.0.0.1, localhost, or ::1)", listenAddr)
	}

	appSvc, err := app.Open(app.Options{
		WorkspaceDir: *workspaceDir,
	})
	if err != nil {
		return fmt.Errorf("open workspace: %w", err)
	}
	defer appSvc.Close()

	netCfg, _ := appSvc.GetMCPNetworkSettings(context.Background())
	mcpSrv := mcpserver.New(appSvc)
	mcpSrv.SetNetworkSettings(netCfg)

	effectiveMCPAddr := netCfg.ListenAddr
	if mcpAddrFlagSet {
		effectiveMCPAddr = *mcpAddr
	}
	if strings.TrimSpace(effectiveMCPAddr) == "" {
		effectiveMCPAddr = "127.0.0.1:18765"
	}
	effectiveMCPAutoStart := netCfg.AutoStart
	if mcpAutoStartFlagSet {
		effectiveMCPAutoStart = *mcpAutoStart
	}

	mcpSrv.SetConfiguredAddr(effectiveMCPAddr)
	if effectiveMCPAutoStart {
		if st, err := mcpSrv.Start(effectiveMCPAddr); err != nil {
			log.Printf("warning: auto-start mcp server on %s failed: %v", effectiveMCPAddr, err)
		} else {
			log.Printf("MCP Streamable HTTP listening on %s", st.URL)
		}
	}

	if desktopGUIAvailable && !*headless && *staticDir != "" {
		return errors.New("-static-dir requires -headless; the desktop frontend is embedded by mygo build")
	}

	sessionToken := generateSessionToken()
	apiSrv := webapi.NewWithToken(appSvc, mcpSrv, embeddedUI, *staticDir, sessionToken)
	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", listenAddr, err)
	}
	httpSrv := &http.Server{
		Handler:           apiSrv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	apiURL := fmt.Sprintf("http://%s", ln.Addr().String())
	apiSrv.SetAPIURL(apiURL)
	if uiBaseURL != "" {
		apiSrv.SetDevOrigin(uiBaseURL)
	}
	uiURL := apiURL + "/"
	if desktopGUIAvailable && !*headless {
		uiURL = "mygo://localhost/"
	}
	if uiBaseURL != "" {
		uiURL = uiBaseURL + "/"
	}
	go func() {
		fmt.Printf("NoOne Desktop API listening on %s\n", apiURL)
		if debugURL := devBrowserDebugURL(uiBaseURL, sessionToken); debugURL != "" {
			fmt.Printf("NoOne Dev Browser URL: %s\n", debugURL)
			fmt.Printf("NoOne Dev Workspace: %s\n", *workspaceDir)
		}
		log.Printf("NoOne Desktop API listening on %s (headless=%v dev=%v)", apiURL, *headless, uiBaseURL != "")
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("http server error: %v", err)
		}
	}()

	warmCtx, cancelWarm := context.WithCancel(context.Background())
	go func() {
		ctx, cancel := context.WithTimeout(warmCtx, 20*time.Second)
		defer cancel()
		st := appSvc.JavaGenStatus(ctx)
		if !st.Available {
			log.Printf("javagen runtime unavailable: %s", st.Reason)
			return
		}
		log.Printf("javagen runtime ready: dir=%s servers=%d packer_groups=%d", st.Dir, len(st.Servers), len(st.Packers))
	}()

	var shutdownOnce sync.Once
	shutdownServers := func() {
		shutdownOnce.Do(func() {
			cancelWarm()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = mcpSrv.Stop(ctx)
			_ = httpSrv.Shutdown(ctx)
			closeLogger()
		})
	}

	appSvc.ConfigureUpdater(desktopGUIAvailable && !*headless, func() {
		if *headless {
			shutdownServers()
			os.Exit(0)
			return
		}
		quitDesktopApp(shutdownServers)
	})
	if desktopGUIAvailable && !*headless && uiBaseURL == "" {
		appSvc.StartUpdateAutoCheck(warmCtx)
	}

	if *headless {
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
		<-sigCh
		shutdownServers()
		return nil
	}

	return runDesktopApp(desktopRunConfig{
		uiBaseURL:    uiBaseURL,
		uiURL:        uiURL,
		apiURL:       apiURL,
		sessionToken: sessionToken,
		apiSrv:       apiSrv,
		shutdown:     shutdownServers,
	})
}
