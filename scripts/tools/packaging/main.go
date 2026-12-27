package main

import (
	"flag"
	"fmt"
	"io"
	"os"
)

const usageText = `usage: packaging <command> [flags]

commands:
  windows-syso       generate COFF .syso with RT_ICON, RT_GROUP_ICON, RT_VERSION, RT_MANIFEST
  windows-verify     verify PE icon, manifest, version, and icon dimension resources
  icons              render Windows icon set (16..256) from the configured master icon
  linux-assets       render Linux desktop entry and 512px icon from the configured metadata
  update-keygen      generate Ed25519 keypair for SHA256SUMS.txt.sig offline signing
  update-validate-key validate NOONE_UPDATE_SIGNING_KEY against embedded update.DefaultPublicKey
  update-sign        sign SHA256SUMS.txt using NOONE_UPDATE_SIGNING_KEY
  update-verify      verify SHA256SUMS.txt.sig against a base64 Ed25519 public key
  version-pick       pick the highest release tag (CalVer YYYY.MM.MICRO) for stable or preview channel
  calver-validate    validate bare CalVer release version(s) against YYYY.MM.MICRO rules
  release-notes      render concise GitHub Release markdown from PR notes and git commits
  channel-manifests  generate stable/preview channel manifests and notes feeds from GitHub Releases JSON
`

func main() {
	if err := run(os.Args[1:], os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "packaging:", err)
		os.Exit(1)
	}
}

func run(args []string, stderr io.Writer) error {
	return runWithIO(args, os.Stdin, os.Stdout, stderr)
}

func runWithIO(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		fmt.Fprint(stderr, usageText)
		return fmt.Errorf("missing command")
	}
	switch args[0] {
	case "windows-syso":
		return runWindowsSyso(args[1:], stderr)
	case "windows-verify":
		return runWindowsVerify(args[1:], stderr)
	case "icons":
		return runIcons(args[1:], stderr)
	case "linux-assets":
		return runLinuxAssets(args[1:], stderr)
	case "update-keygen":
		return runUpdateKeygen(args[1:], stdout, stderr)
	case "update-validate-key":
		return runUpdateValidateKey(args[1:], stderr)
	case "update-sign":
		return runUpdateSign(args[1:], stderr)
	case "update-verify":
		return runUpdateVerify(args[1:], stderr)
	case "version-pick", "semver-pick":
		return runVersionPick(args[1:], stdin, stdout, stderr)
	case "calver-validate":
		return runCalVerValidate(args[1:], stderr)
	case "release-notes":
		return runReleaseNotes(args[1:], stdout, stderr)
	case "channel-manifests":
		return runChannelManifests(args[1:], stdout, stderr)
	case "-h", "--help", "help":
		fmt.Fprint(stderr, usageText)
		return nil
	default:
		fmt.Fprint(stderr, usageText)
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func newFlagSet(name string, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	return fs
}

func runWindowsSyso(args []string, stderr io.Writer) error {
	fs := newFlagSet("windows-syso", stderr)
	configPath := fs.String("config", "mygo.json", "path to mygo.json")
	winresPath := fs.String("winres", "packaging/windows/winres.json", "path to winres.json")
	iconsDir := fs.String("icons-dir", "", "directory containing rendered icon-<size>.png files")
	arch := fs.String("arch", "", "Windows architecture: amd64, arm64, or 386")
	version := fs.String("version", "", "version override")
	exeName := fs.String("exe-name", "", "original executable filename")
	outPath := fs.String("out", "", "output .syso path")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	if *iconsDir == "" || *outPath == "" || *arch == "" {
		return fmt.Errorf("windows-syso requires -icons-dir, -arch, and -out")
	}
	cfg, err := loadConfig(*configPath)
	if err != nil {
		return err
	}
	effectiveVersion := cfg.Version
	if *version != "" {
		effectiveVersion = *version
	}
	effectiveExe := *exeName
	if effectiveExe == "" {
		effectiveExe = cfg.Name + ".exe"
	}
	wr, err := loadWinres(*winresPath)
	if err != nil {
		return err
	}
	data, err := buildSyso(cfg, wr, *iconsDir, *arch, effectiveVersion, effectiveExe)
	if err != nil {
		return err
	}
	if err := os.WriteFile(*outPath, data, 0o644); err != nil {
		return fmt.Errorf("write syso: %w", err)
	}
	return nil
}

func runWindowsVerify(args []string, stderr io.Writer) error {
	fs := newFlagSet("windows-verify", stderr)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("windows-verify requires exactly one PE executable path")
	}
	return verifyPE(fs.Arg(0))
}

func runIcons(args []string, stderr io.Writer) error {
	fs := newFlagSet("icons", stderr)
	configPath := fs.String("config", "mygo.json", "path to mygo.json")
	outDir := fs.String("out-dir", "", "directory for rendered icon-<size>.png files")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	if *outDir == "" {
		return fmt.Errorf("icons requires -out-dir")
	}
	cfg, err := loadConfig(*configPath)
	if err != nil {
		return err
	}
	return writeWindowsIcons(cfg, *outDir)
}

func runLinuxAssets(args []string, stderr io.Writer) error {
	fs := newFlagSet("linux-assets", stderr)
	configPath := fs.String("config", "mygo.json", "path to mygo.json")
	outDir := fs.String("out-dir", "", "directory for <bin>.desktop and <bin>.png")
	binName := fs.String("bin-name", "", "binary and desktop asset basename")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	if *outDir == "" || *binName == "" {
		return fmt.Errorf("linux-assets requires -out-dir and -bin-name")
	}
	cfg, err := loadConfig(*configPath)
	if err != nil {
		return err
	}
	return writeLinuxAssets(cfg, *binName, *outDir)
}
