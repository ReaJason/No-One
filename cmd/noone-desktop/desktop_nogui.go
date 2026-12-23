//go:build nogui || (!darwin && !windows && !linux)

package main

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"syscall"
)

const desktopGUIAvailable = false

func syncDesktopBuildInfo() {}

func quitDesktopApp(shutdown func()) {
	if shutdown != nil {
		shutdown()
	}
	os.Exit(0)
}

func openSystemBrowser(targetURL string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", targetURL)
	case "darwin":
		cmd = exec.Command("open", targetURL)
	default:
		cmd = exec.Command("xdg-open", targetURL)
	}
	return cmd.Start()
}

// runDesktopApp launches the loopback web UI in the system browser when built with -tags nogui.
func runDesktopApp(cfg desktopRunConfig) error {
	fmt.Printf("NoOne Control UI ready at %s\n", cfg.uiURL)
	if err := openSystemBrowser(cfg.uiURL); err != nil {
		log.Printf("could not auto-open browser (%v); open %s manually", err, cfg.uiURL)
	}
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh
	cfg.shutdown()
	return nil
}
