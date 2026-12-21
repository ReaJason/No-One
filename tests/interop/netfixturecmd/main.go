package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"noone/tests/interop/netfixture"
)

func main() {
	os.Exit(run())
}

func run() int {
	configPath := flag.String("config", "", "output config JSON path")
	host := flag.String("host", netfixture.HostLoopback, "listen host")
	flag.Parse()
	if *configPath == "" {
		fmt.Fprintln(os.Stderr, "-config is required")
		return 2
	}
	fixture, err := netfixture.Start(*host)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer fixture.Close()
	raw, err := json.MarshalIndent(fixture.Config, "", "  ")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	tmp := *configPath + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if err := os.Rename(tmp, *configPath); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	<-signals
	return 0
}
