package update

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"noone/internal/buildinfo"
)

const (
	SurfaceMacOSApp       = "macos-app"
	SurfaceWindowsDesktop = "windows-desktop"
	SurfaceStandalone     = "standalone"
)

type InstallTarget struct {
	OS                       string `json:"os"`
	Arch                     string `json:"arch"`
	Surface                  string `json:"surface"`
	BundledJRE               bool   `json:"bundled_jre"`
	ExecutablePath           string `json:"executable_path,omitempty"`
	TargetPath               string `json:"target_path,omitempty"`
	ManagedBy                string `json:"managed_by,omitempty"`
	ManagedUpgradeCommand    string `json:"managed_upgrade_command,omitempty"`
	CanSelfUpdate            bool   `json:"can_self_update"`
	SelfUpdateDisabledReason string `json:"self_update_disabled_reason,omitempty"`
}

func NormalizeChannel(raw, currentVersion string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case ChannelStable:
		return ChannelStable
	case ChannelPreview:
		return ChannelPreview
	default:
		return DefaultChannel(currentVersion)
	}
}

func ValidateChannel(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case ChannelStable:
		return ChannelStable, nil
	case ChannelPreview:
		return ChannelPreview, nil
	default:
		return "", fmt.Errorf("channel must be %q or %q", ChannelStable, ChannelPreview)
	}
}

func DefaultChannel(currentVersion string) string {
	if buildinfo.IsPrerelease(currentVersion) {
		return ChannelPreview
	}
	return ChannelStable
}

func DetectInstallTarget(exePath string, desktopGUI bool, currentVersion string) InstallTarget {
	return detectInstallTargetFor(runtime.GOOS, runtime.GOARCH, exePath, desktopGUI, currentVersion)
}

func detectInstallTargetFor(goos, goarch, exePath string, desktopGUI bool, currentVersion string) InstallTarget {
	cleanExe := ""
	if strings.TrimSpace(exePath) != "" {
		if resolved, err := filepath.EvalSymlinks(exePath); err == nil {
			cleanExe = filepath.Clean(resolved)
		} else {
			cleanExe = filepath.Clean(exePath)
		}
	}

	target := InstallTarget{
		OS:             goos,
		Arch:           goarch,
		Surface:        SurfaceStandalone,
		ExecutablePath: cleanExe,
	}

	javaExe := "java"
	if goos == "windows" {
		javaExe = "java.exe"
	}

	if cleanExe != "" {
		if goos == "darwin" {
			if bundlePath, ok := macOSAppBundleFromExecutable(cleanExe); ok {
				target.Surface = SurfaceMacOSApp
				target.TargetPath = bundlePath
				target.BundledJRE = fileExists(filepath.Join(bundlePath, "Contents", "Resources", "javagen", "jre", "bin", javaExe))
			}
		}
		if target.TargetPath == "" {
			exeDir := filepath.Dir(cleanExe)
			target.TargetPath = exeDir
			if goos == "windows" && desktopGUI {
				target.Surface = SurfaceWindowsDesktop
			}
			target.BundledJRE = fileExists(filepath.Join(exeDir, "javagen", "jre", "bin", javaExe))
		}
	}

	target.ManagedBy, target.ManagedUpgradeCommand = detectPackageManager(cleanExe, target.Surface)

	switch {
	case !buildinfo.IsReleased(currentVersion):
		target.CanSelfUpdate = false
		target.SelfUpdateDisabledReason = "dev_build"
	case goos == "darwin" && target.Surface != SurfaceMacOSApp:
		target.CanSelfUpdate = false
		target.SelfUpdateDisabledReason = "dev_build"
	case target.ManagedBy != "":
		target.CanSelfUpdate = false
		target.SelfUpdateDisabledReason = "package_manager"
	case target.TargetPath == "" || !isWritableInstallLocation(target):
		target.CanSelfUpdate = false
		target.SelfUpdateDisabledReason = "read_only_install"
	default:
		target.CanSelfUpdate = true
	}

	return target
}

func (t InstallTarget) ExpectedAssetName(version string) string {
	ver := buildinfo.NormalizeVersion(version)
	suffix := "-no-jre"
	if t.BundledJRE {
		suffix = ""
	}
	if t.Surface == SurfaceMacOSApp || t.OS == "darwin" {
		return fmt.Sprintf("noone-%s-%s%s.dmg", ver, t.Arch, suffix)
	}
	if t.Surface == SurfaceWindowsDesktop || t.OS == "windows" {
		return fmt.Sprintf("noone-%s-windows-%s%s.zip", ver, t.Arch, suffix)
	}
	return fmt.Sprintf("noone-%s-%s-%s%s.tar.gz", ver, t.OS, t.Arch, suffix)
}

func macOSAppBundleFromExecutable(exePath string) (string, bool) {
	slashed := filepath.ToSlash(filepath.Clean(exePath))
	const marker = ".app/Contents/MacOS/"
	idx := strings.Index(slashed, marker)
	if idx <= 0 {
		return "", false
	}
	return filepath.FromSlash(slashed[:idx+4]), true
}

func detectPackageManager(exePath, surface string) (string, string) {
	if exePath == "" {
		return "", ""
	}
	slashed := strings.ToLower(strings.ReplaceAll(filepath.ToSlash(exePath), "\\", "/"))
	switch {
	case strings.Contains(slashed, "/opt/homebrew/cellar/") || strings.Contains(slashed, "/usr/local/cellar/"):
		return "homebrew", "brew upgrade noone"
	case strings.Contains(slashed, "/opt/homebrew/caskroom/") || strings.Contains(slashed, "/usr/local/caskroom/"):
		return "homebrew", "brew upgrade --cask noone"
	case strings.Contains(slashed, "/scoop/apps/"):
		if surface == SurfaceWindowsDesktop {
			return "scoop", "scoop update noone-desktop"
		}
		return "scoop", "scoop update noone"
	case strings.HasPrefix(slashed, "/nix/store/"):
		return "nix", "nix profile upgrade --all"
	default:
		return "", ""
	}
}

func isWritableInstallLocation(target InstallTarget) bool {
	checkDir := target.TargetPath
	if target.Surface == SurfaceMacOSApp {
		checkDir = filepath.Dir(target.TargetPath)
	}
	f, err := os.CreateTemp(checkDir, ".noone-write-check-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
