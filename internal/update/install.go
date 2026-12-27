package update

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	maxArchiveSize        = 512 << 20 // 512 MiB safety cap
	maxExtractedBytes     = 1 << 30   // 1 GiB extracted payload safety cap
	maxExtractedEntries   = 20000     // maximum archive entries
	maxSymlinkTargetBytes = 4096      // maximum symlink target length
	maxSymlinkHops        = 40        // maximum symlink dereference depth
)

type Progress struct {
	Phase           string `json:"phase"` // "idle" | "checking" | "available" | "downloading" | "verifying" | "installing" | "ready" | "latest" | "error"
	Version         string `json:"version,omitempty"`
	Notes           string `json:"notes,omitempty"`
	Percent         int    `json:"percent,omitempty"`
	DownloadedBytes int64  `json:"downloaded_bytes,omitempty"`
	TotalBytes      int64  `json:"total_bytes,omitempty"`
	Error           string `json:"error,omitempty"`
	Manual          bool   `json:"manual,omitempty"`
}

type InstallOptions struct {
	CheckResult *CheckResult
	Target      InstallTarget
	Relaunch    bool
	OnProgress  func(Progress)
	// AppPID overrides the PID waited on by macOS post-exit bundle swap (for tests).
	AppPID int
	// SkipCodeSignVerify disables macOS codesign checks only in synthetic unit tests.
	SkipCodeSignVerify bool
}

type InstallResult struct {
	InstalledVersion string `json:"installed_version"`
	AssetName        string `json:"asset_name"`
	TargetPath       string `json:"target_path"`
	StagedAfterExit  bool   `json:"staged_after_exit"`
	RestartRequired  bool   `json:"restart_required"`

	stagedWorkDir string
	stagedHelper  *exec.Cmd
}

func CleanLeftovers(exePath string) {
	if strings.TrimSpace(exePath) == "" {
		return
	}
	dir := filepath.Dir(exePath)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") && strings.Contains(name, ".old-") {
			_ = os.RemoveAll(filepath.Join(dir, name))
		}
	}
}

func Install(ctx context.Context, opts InstallOptions) (*InstallResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if opts.CheckResult == nil {
		return nil, errors.New("update check result is required")
	}
	if opts.CheckResult.AssetURL == "" || opts.CheckResult.AssetSHA256 == "" {
		return nil, fmt.Errorf("no matching release asset %q found in %s", opts.CheckResult.AssetName, checksumAssetName)
	}
	if opts.Target.TargetPath == "" {
		return nil, errors.New("install target path is empty")
	}

	report := func(p Progress) {
		if opts.OnProgress != nil {
			opts.OnProgress(p)
		}
	}

	parentDir := opts.Target.TargetPath
	if opts.Target.Surface == SurfaceMacOSApp {
		parentDir = filepath.Dir(opts.Target.TargetPath)
	}
	workDir, err := os.MkdirTemp(parentDir, ".noone.update-*")
	if err != nil {
		return nil, fmt.Errorf("create update staging directory: %w", err)
	}
	keepWorkDir := false
	defer func() {
		if !keepWorkDir {
			_ = os.RemoveAll(workDir)
		}
	}()

	archivePath := filepath.Join(workDir, opts.CheckResult.AssetName)
	report(Progress{
		Phase:   "downloading",
		Version: opts.CheckResult.LatestVersion,
		Notes:   opts.CheckResult.Notes,
	})

	lastPercent := -1
	if err := downloadAndVerifySHA256(ctx, opts.CheckResult.AssetURL, opts.CheckResult.AssetSHA256, archivePath, func(done, total int64) {
		pct := 0
		if total > 0 {
			pct = min(int(done*100/total), 100)
		}
		if pct == lastPercent && total > 0 {
			return
		}
		lastPercent = pct
		report(Progress{
			Phase:           "downloading",
			Version:         opts.CheckResult.LatestVersion,
			Notes:           opts.CheckResult.Notes,
			Percent:         pct,
			DownloadedBytes: done,
			TotalBytes:      total,
		})
	}); err != nil {
		return nil, err
	}

	report(Progress{
		Phase:   "verifying",
		Version: opts.CheckResult.LatestVersion,
		Notes:   opts.CheckResult.Notes,
		Percent: 100,
	})
	unpackDir := filepath.Join(workDir, "unpacked")
	if err := os.MkdirAll(unpackDir, 0o755); err != nil {
		return nil, err
	}
	lowerAsset := strings.ToLower(opts.CheckResult.AssetName)
	switch {
	case strings.HasSuffix(lowerAsset, ".dmg"):
		if err := extractDMG(ctx, archivePath, unpackDir); err != nil {
			return nil, fmt.Errorf("extract dmg image: %w", err)
		}
	case strings.HasSuffix(lowerAsset, ".zip"):
		if err := extractZip(archivePath, unpackDir); err != nil {
			return nil, fmt.Errorf("extract zip archive: %w", err)
		}
	case strings.HasSuffix(lowerAsset, ".tar.gz"):
		if err := extractTarGz(archivePath, unpackDir); err != nil {
			return nil, fmt.Errorf("extract tar.gz archive: %w", err)
		}
	default:
		return nil, fmt.Errorf("unsupported update archive format: %s", opts.CheckResult.AssetName)
	}

	report(Progress{
		Phase:   "installing",
		Version: opts.CheckResult.LatestVersion,
		Notes:   opts.CheckResult.Notes,
		Percent: 100,
	})

	if opts.Target.Surface == SurfaceMacOSApp {
		newBundle, err := locateAppBundle(unpackDir)
		if err != nil {
			return nil, err
		}
		if !opts.SkipCodeSignVerify {
			if err := verifyMacOSBundle(opts.Target.TargetPath, newBundle); err != nil {
				return nil, err
			}
		}
		pid := opts.AppPID
		if pid <= 0 {
			pid = os.Getpid()
		}
		helper, err := stageMacOSBundleSwap(pid, opts.Target.TargetPath, newBundle, workDir, opts.Relaunch)
		if err != nil {
			return nil, err
		}
		keepWorkDir = true
		report(Progress{
			Phase:   "ready",
			Version: opts.CheckResult.LatestVersion,
			Notes:   opts.CheckResult.Notes,
			Percent: 100,
		})
		return &InstallResult{
			InstalledVersion: opts.CheckResult.LatestVersion,
			AssetName:        opts.CheckResult.AssetName,
			TargetPath:       opts.Target.TargetPath,
			StagedAfterExit:  true,
			RestartRequired:  true,
			stagedWorkDir:    workDir,
			stagedHelper:     helper,
		}, nil
	}

	payloadDir, err := unwrapSingleTopDir(unpackDir)
	if err != nil {
		return nil, err
	}
	if err := swapDirectoryInstall(payloadDir, opts.Target.TargetPath); err != nil {
		return nil, err
	}
	if runtime.GOOS == "linux" {
		refreshLinuxDesktopEntry(opts.Target.TargetPath, filepath.Base(opts.Target.ExecutablePath))
	}
	if opts.Relaunch && opts.Target.ExecutablePath != "" {
		cmd := exec.Command(opts.Target.ExecutablePath, os.Args[1:]...)
		_ = cmd.Start()
	}
	report(Progress{
		Phase:   "ready",
		Version: opts.CheckResult.LatestVersion,
		Notes:   opts.CheckResult.Notes,
		Percent: 100,
	})
	return &InstallResult{
		InstalledVersion: opts.CheckResult.LatestVersion,
		AssetName:        opts.CheckResult.AssetName,
		TargetPath:       opts.Target.TargetPath,
		StagedAfterExit:  false,
		RestartRequired:  true,
	}, nil
}

func downloadAndVerifySHA256(ctx context.Context, assetURL, wantSHA, destPath string, onProgress func(done, total int64)) error {
	client := newHTTPClient(0)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, assetURL, http.NoBody)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", updateUserAgent)
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("download update asset: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download update asset: HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > maxArchiveSize {
		return fmt.Errorf("update asset exceeds size limit (%d bytes)", resp.ContentLength)
	}

	f, err := os.Create(destPath)
	if err != nil {
		return err
	}
	h := sha256.New()
	var written int64
	buf := make([]byte, 64*1024)
	limited := io.LimitReader(resp.Body, maxArchiveSize+1)
	for {
		n, readErr := limited.Read(buf)
		if n > 0 {
			written += int64(n)
			if written > maxArchiveSize {
				_ = f.Close()
				return fmt.Errorf("update asset exceeds size limit (%d bytes)", maxArchiveSize)
			}
			if _, wErr := f.Write(buf[:n]); wErr != nil {
				_ = f.Close()
				return wErr
			}
			_, _ = h.Write(buf[:n])
			if onProgress != nil {
				onProgress(written, resp.ContentLength)
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			_ = f.Close()
			return fmt.Errorf("read update stream: %w", readErr)
		}
	}
	if err := f.Close(); err != nil {
		return err
	}
	gotSHA := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(gotSHA, strings.TrimSpace(wantSHA)) {
		return fmt.Errorf("downloaded asset sha256 mismatch: got %s, want %s", gotSHA, wantSHA)
	}
	return nil
}

func hasWindowsDrivePrefix(s string) bool {
	if len(s) < 2 || s[1] != ':' {
		return false
	}
	c := s[0]
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func sanitizeArchivePath(name string) (string, error) {
	if strings.ContainsRune(name, '\x00') {
		return "", fmt.Errorf("archive entry contains NUL byte: %q", name)
	}
	normalized := strings.ReplaceAll(name, "\\", "/")
	if strings.HasPrefix(normalized, "/") || filepath.IsAbs(name) || filepath.VolumeName(name) != "" || hasWindowsDrivePrefix(normalized) {
		return "", fmt.Errorf("archive entry escapes destination: %q", name)
	}
	cleaned := path.Clean(normalized)
	if cleaned == "." {
		return ".", nil
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", fmt.Errorf("archive entry escapes destination: %q", name)
	}
	nativeRel := filepath.FromSlash(cleaned)
	if !filepath.IsLocal(nativeRel) {
		return "", fmt.Errorf("archive entry escapes destination: %q", name)
	}
	return nativeRel, nil
}

func validateSymlinkTarget(realDest, destDir, entryRelPath, linkTarget string) (string, error) {
	if len(linkTarget) > maxSymlinkTargetBytes {
		return "", fmt.Errorf("symlink target too long for %q", entryRelPath)
	}
	if linkTarget == "" || strings.ContainsRune(linkTarget, '\x00') {
		return "", fmt.Errorf("invalid symlink target for %q", entryRelPath)
	}
	normalized := strings.ReplaceAll(linkTarget, "\\", "/")
	if strings.HasPrefix(normalized, "/") || filepath.IsAbs(linkTarget) || filepath.VolumeName(linkTarget) != "" || hasWindowsDrivePrefix(normalized) {
		return "", fmt.Errorf("symlink %q has absolute target %q", entryRelPath, linkTarget)
	}

	parentDir := filepath.Dir(entryRelPath)
	realParent, err := filepath.EvalSymlinks(filepath.Join(destDir, parentDir))
	if err != nil {
		return "", fmt.Errorf("resolve symlink parent for %q: %w", entryRelPath, err)
	}
	realParentRel, err := filepath.Rel(realDest, realParent)
	if err != nil || realParentRel == ".." || strings.HasPrefix(realParentRel, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("symlink parent escapes destination: %q", entryRelPath)
	}

	parentSlash := filepath.ToSlash(realParentRel)
	resolved := path.Clean(path.Join(parentSlash, normalized))
	if resolved == ".." || strings.HasPrefix(resolved, "../") || strings.HasPrefix(resolved, "/") {
		return "", fmt.Errorf("symlink %q target %q escapes destination", entryRelPath, linkTarget)
	}
	return filepath.FromSlash(normalized), nil
}

func verifyExtractedSymlinks(root *os.Root, symlinks []string) error {
	for _, entryRelPath := range symlinks {
		if err := verifySymlinkWithinRoot(root, entryRelPath); err != nil {
			return err
		}
	}
	return nil
}

func verifySymlinkWithinRoot(root *os.Root, entryRelPath string) error {
	remaining := splitSlashComponents(filepath.ToSlash(entryRelPath))
	resolved := make([]string, 0, len(remaining))
	linksFollowed := 0

	for len(remaining) > 0 {
		part := remaining[0]
		remaining = remaining[1:]

		if part == "" || part == "." {
			continue
		}
		if part == ".." {
			if len(resolved) == 0 {
				return fmt.Errorf("symlink %q resolves outside destination", entryRelPath)
			}
			resolved = resolved[:len(resolved)-1]
			continue
		}

		resolved = append(resolved, part)
		candidate := filepath.Join(resolved...)
		info, err := root.Lstat(candidate)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
				continue
			}
			return fmt.Errorf("inspect symlink path %q via %q: %w", entryRelPath, candidate, err)
		}
		if info.Mode()&os.ModeSymlink == 0 {
			continue
		}
		// Pop the symlink component itself so its target resolves relative to its parent directory.
		resolved = resolved[:len(resolved)-1]

		linksFollowed++
		if linksFollowed > maxSymlinkHops {
			return fmt.Errorf("symlink %q exceeds maximum dereference depth (%d)", entryRelPath, maxSymlinkHops)
		}
		target, err := root.Readlink(candidate)
		if err != nil {
			return fmt.Errorf("read symlink %q: %w", candidate, err)
		}
		if len(target) > maxSymlinkTargetBytes {
			return fmt.Errorf("symlink target too long for %q", entryRelPath)
		}
		if target == "" || strings.ContainsRune(target, '\x00') {
			return fmt.Errorf("invalid symlink target for %q", entryRelPath)
		}
		normalized := strings.ReplaceAll(target, "\\", "/")
		if strings.HasPrefix(normalized, "/") || filepath.IsAbs(target) || filepath.VolumeName(target) != "" || hasWindowsDrivePrefix(normalized) {
			return fmt.Errorf("symlink %q resolves to absolute target %q", entryRelPath, target)
		}

		remaining = slices.Concat(splitSlashComponents(normalized), remaining)
	}

	return nil
}

func splitSlashComponents(p string) []string {
	var parts []string
	for part := range strings.SplitSeq(p, "/") {
		if part == "" || part == "." {
			continue
		}
		parts = append(parts, part)
	}
	return parts
}

func copyLimitedFile(root *os.Root, relPath string, perm os.FileMode, src io.Reader, totalBytes *int64, maxBytes int64) error {
	if perm == 0 {
		perm = 0o644
	}
	remaining := maxBytes - *totalBytes
	if remaining < 0 {
		return fmt.Errorf("archive exceeds maximum extracted size (%d bytes)", maxBytes)
	}
	_ = root.Remove(relPath)
	out, err := root.OpenFile(relPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	written, copyErr := io.Copy(out, io.LimitReader(src, remaining+1))
	closeErr := out.Close()
	*totalBytes += written
	if *totalBytes > maxBytes {
		_ = root.Remove(relPath)
		return fmt.Errorf("archive exceeds maximum extracted size (%d bytes)", maxBytes)
	}
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

func isTransientHdiutilError(msg string) bool {
	return strings.Contains(msg, "Resource busy") ||
		strings.Contains(msg, "Resource temporarily unavailable") ||
		strings.Contains(msg, "no mountable file systems")
}

func extractAttachedDisk(out string) string {
	for line := range strings.SplitSeq(out, "\n") {
		if fields := strings.Fields(line); len(fields) > 0 && strings.HasPrefix(fields[0], "/dev/disk") {
			return fields[0]
		}
	}
	return ""
}

func extractDMG(ctx context.Context, dmgPath, destDir string) error {
	if runtime.GOOS != "darwin" {
		return errors.New("dmg update archives are only supported on macOS")
	}
	// Mount under /tmp instead of $TMPDIR (/Users or /var/folders) to avoid Spotlight/fseventsd locks.
	mountDir, err := os.MkdirTemp("/tmp", "noone-dmg-mount-*")
	if err != nil {
		mountDir, err = os.MkdirTemp("", "noone-dmg-mount-*")
		if err != nil {
			return fmt.Errorf("create dmg mountpoint: %w", err)
		}
	}
	defer os.RemoveAll(mountDir)

	var attachErr error
	for attempt := range 5 {
		attachCmd := exec.CommandContext(
			ctx,
			"hdiutil",
			"attach",
			"-nobrowse",
			"-readonly",
			"-noverify",
			"-noautoopen",
			"-mountpoint", mountDir,
			dmgPath,
		)
		attachCmd.Stdin = strings.NewReader("Y\n")
		out, cmdErr := attachCmd.CombinedOutput()
		if cmdErr == nil {
			attachErr = nil
			break
		}
		outStr := strings.TrimSpace(string(out))
		if disk := extractAttachedDisk(outStr); disk != "" {
			_ = exec.Command("hdiutil", "detach", disk, "-force").Run()
		}
		attachErr = fmt.Errorf("hdiutil attach: %s (%w)", outStr, cmdErr)
		if attempt == 4 || !isTransientHdiutilError(outStr) {
			break
		}
		timer := time.NewTimer(time.Duration(1<<attempt) * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	if attachErr != nil {
		return attachErr
	}
	detached := false
	defer func() {
		if !detached {
			_ = exec.Command("hdiutil", "detach", mountDir, "-force").Run()
		}
	}()

	srcBundle, err := locateAppBundle(mountDir)
	if err != nil {
		return err
	}
	dstBundle := filepath.Join(destDir, filepath.Base(srcBundle))
	if out, err := exec.CommandContext(ctx, "ditto", srcBundle, dstBundle).CombinedOutput(); err != nil {
		return fmt.Errorf("ditto copy app bundle: %s (%w)", strings.TrimSpace(string(out)), err)
	}

	if err := exec.Command("hdiutil", "detach", mountDir).Run(); err != nil {
		_ = exec.Command("hdiutil", "detach", mountDir, "-force").Run()
	}
	detached = true
	return nil
}

func extractZip(zipPath, destDir string) error {
	return extractZipWithLimits(zipPath, destDir, maxExtractedBytes, maxExtractedEntries)
}

func extractZipWithLimits(zipPath, destDir string, maxBytes int64, maxEntries int) error {
	root, err := os.OpenRoot(destDir)
	if err != nil {
		return err
	}
	defer root.Close()

	realDest, err := filepath.EvalSymlinks(destDir)
	if err != nil {
		return err
	}

	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer zr.Close()

	var (
		entries         int
		totalBytes      int64
		createdSymlinks []string
		seenSymlinks    = make(map[string]struct{})
	)
	for _, f := range zr.File {
		entries++
		if entries > maxEntries {
			return fmt.Errorf("archive exceeds maximum entry count (%d)", maxEntries)
		}
		relPath, err := sanitizeArchivePath(f.Name)
		if err != nil {
			return err
		}
		mode := f.Mode()
		if f.FileInfo().IsDir() {
			if relPath == "." {
				continue
			}
			if err := root.MkdirAll(relPath, 0o755); err != nil {
				return err
			}
			continue
		}
		if relPath == "." {
			return fmt.Errorf("archive entry cannot overwrite destination root: %q", f.Name)
		}
		if parent := filepath.Dir(relPath); parent != "." {
			if err := root.MkdirAll(parent, 0o755); err != nil {
				return err
			}
		}
		if mode&os.ModeSymlink != 0 {
			rc, err := f.Open()
			if err != nil {
				return err
			}
			linkBytes, err := io.ReadAll(io.LimitReader(rc, maxSymlinkTargetBytes+1))
			_ = rc.Close()
			if err != nil {
				return err
			}
			validatedTarget, err := validateSymlinkTarget(realDest, destDir, relPath, string(linkBytes))
			if err != nil {
				return err
			}
			_ = root.Remove(relPath)
			if err := root.Symlink(validatedTarget, relPath); err != nil {
				return err
			}
			if _, ok := seenSymlinks[relPath]; !ok {
				seenSymlinks[relPath] = struct{}{}
				createdSymlinks = append(createdSymlinks, relPath)
			}
			continue
		}
		if mode&os.ModeType != 0 {
			return fmt.Errorf("unsupported zip entry type for %q: %s", f.Name, mode.Type())
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		copyErr := copyLimitedFile(root, relPath, mode.Perm(), rc, &totalBytes, maxBytes)
		_ = rc.Close()
		if copyErr != nil {
			return copyErr
		}
	}
	return verifyExtractedSymlinks(root, createdSymlinks)
}

func extractTarGz(tarGzPath, destDir string) error {
	return extractTarGzWithLimits(tarGzPath, destDir, maxExtractedBytes, maxExtractedEntries)
}

func extractTarGzWithLimits(tarGzPath, destDir string, maxBytes int64, maxEntries int) error {
	root, err := os.OpenRoot(destDir)
	if err != nil {
		return err
	}
	defer root.Close()

	realDest, err := filepath.EvalSymlinks(destDir)
	if err != nil {
		return err
	}

	f, err := os.Open(tarGzPath)
	if err != nil {
		return err
	}
	defer f.Close()
	gzr, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gzr.Close()
	tr := tar.NewReader(gzr)

	var (
		entries         int
		totalBytes      int64
		createdSymlinks []string
		seenSymlinks    = make(map[string]struct{})
	)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if hdr.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		entries++
		if entries > maxEntries {
			return fmt.Errorf("archive exceeds maximum entry count (%d)", maxEntries)
		}
		relPath, err := sanitizeArchivePath(hdr.Name)
		if err != nil {
			return err
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if relPath == "." {
				continue
			}
			if err := root.MkdirAll(relPath, 0o755); err != nil {
				return err
			}
		case tar.TypeSymlink:
			if relPath == "." {
				return fmt.Errorf("archive entry cannot overwrite destination root: %q", hdr.Name)
			}
			if parent := filepath.Dir(relPath); parent != "." {
				if err := root.MkdirAll(parent, 0o755); err != nil {
					return err
				}
			}
			validatedTarget, err := validateSymlinkTarget(realDest, destDir, relPath, hdr.Linkname)
			if err != nil {
				return err
			}
			_ = root.Remove(relPath)
			if err := root.Symlink(validatedTarget, relPath); err != nil {
				return err
			}
			if _, ok := seenSymlinks[relPath]; !ok {
				seenSymlinks[relPath] = struct{}{}
				createdSymlinks = append(createdSymlinks, relPath)
			}
		case tar.TypeReg:
			if relPath == "." {
				return fmt.Errorf("archive entry cannot overwrite destination root: %q", hdr.Name)
			}
			if hdr.Size < 0 || hdr.Size > maxBytes-totalBytes {
				return fmt.Errorf("archive exceeds maximum extracted size (%d bytes)", maxBytes)
			}
			if parent := filepath.Dir(relPath); parent != "." {
				if err := root.MkdirAll(parent, 0o755); err != nil {
					return err
				}
			}
			if err := copyLimitedFile(root, relPath, os.FileMode(hdr.Mode).Perm(), tr, &totalBytes, maxBytes); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unsupported tar entry type %q for %q", hdr.Typeflag, hdr.Name)
		}
	}
	return verifyExtractedSymlinks(root, createdSymlinks)
}

func unwrapSingleTopDir(unpackDir string) (string, error) {
	entries, err := os.ReadDir(unpackDir)
	if err != nil {
		return "", err
	}
	var visible []os.DirEntry
	for _, e := range entries {
		if e.Name() == "__MACOSX" || strings.HasPrefix(e.Name(), "._") {
			continue
		}
		visible = append(visible, e)
	}
	if len(visible) == 1 && visible[0].IsDir() {
		return filepath.Join(unpackDir, visible[0].Name()), nil
	}
	return unpackDir, nil
}

func locateAppBundle(unpackDir string) (string, error) {
	entries, err := os.ReadDir(unpackDir)
	if err != nil {
		return "", err
	}
	for _, e := range entries {
		if e.IsDir() && strings.HasSuffix(e.Name(), ".app") {
			return filepath.Join(unpackDir, e.Name()), nil
		}
	}
	return "", errors.New("update archive does not contain a macOS .app bundle")
}

func verifyMacOSBundle(currentBundle, newBundle string) error {
	if out, err := exec.Command("codesign", "--verify", "--deep", "--strict", newBundle).CombinedOutput(); err != nil {
		return fmt.Errorf("verify updated app signature: %s (%w)", strings.TrimSpace(string(out)), err)
	}
	currentTeam, err := readMacOSTeamIdentifier(currentBundle)
	if err != nil {
		return err
	}
	newTeam, err := readMacOSTeamIdentifier(newBundle)
	if err != nil {
		return err
	}
	return VerifyMacOSTeamUpgrade(currentTeam, newTeam)
}

func readMacOSTeamIdentifier(bundlePath string) (string, error) {
	out, err := exec.Command("codesign", "-dv", "--verbose=2", bundlePath).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("inspect codesign team for %s: %s (%w)", bundlePath, strings.TrimSpace(string(out)), err)
	}
	for line := range strings.SplitSeq(string(out), "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "TeamIdentifier="); ok {
			team := strings.TrimSpace(rest)
			if strings.EqualFold(team, "not set") {
				return "", nil
			}
			return team, nil
		}
	}
	return "", nil
}

// VerifyMacOSTeamUpgrade permits ad-hoc ("") installs to upgrade to either ad-hoc or a
// Developer ID team, while preventing named-team installs from downgrading or changing teams.
func VerifyMacOSTeamUpgrade(currentTeam, newTeam string) error {
	cur := strings.TrimSpace(currentTeam)
	if strings.EqualFold(cur, "not set") {
		cur = ""
	}
	next := strings.TrimSpace(newTeam)
	if strings.EqualFold(next, "not set") {
		next = ""
	}
	if cur == "" {
		return nil
	}
	if next != cur {
		return fmt.Errorf("macOS signing team mismatch: current=%q, update=%q", cur, next)
	}
	return nil
}

const macOSPostExitSwapScript = `pid=$1 target=$2 new=$3 work=$4
trap '' HUP
while kill -0 "$pid" 2>/dev/null; do sleep 0.05; done
if mv "$target" "$work/old"; then
  if ! mv "$new" "$target"; then
    mv "$work/old" "$target" || true
    rm -rf "$work"
    exit 1
  fi
fi
relaunch=0
if [ -f "$work/relaunch" ]; then
  relaunch=1
fi
rm -rf "$work"
if [ "$relaunch" = "1" ]; then
  exec /usr/bin/open "$target"
fi
`

func stageMacOSBundleSwap(pid int, targetBundle, newBundle, workDir string, relaunch bool) (*exec.Cmd, error) {
	if relaunch {
		if err := markMacOSStagedRelaunch(workDir); err != nil {
			return nil, err
		}
	}
	cmd := exec.Command("/bin/sh", "-c", macOSPostExitSwapScript, "noone-update",
		strconv.Itoa(pid), targetBundle, newBundle, workDir)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return cmd, nil
}

func markMacOSStagedRelaunch(workDir string) error {
	if strings.TrimSpace(workDir) == "" {
		return errors.New("staged macOS update directory is unavailable")
	}
	return os.WriteFile(filepath.Join(workDir, "relaunch"), []byte("1\n"), 0o600)
}

func swapDirectoryInstall(srcDir, targetDir string) error {
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return errors.New("unpacked update directory is empty")
	}

	suffix := ".old-" + strconv.Itoa(os.Getpid())
	var moved, placed [][2]string
	rollback := func(cause error) error {
		for _, item := range slices.Backward(placed) {
			_ = os.RemoveAll(item[1])
		}
		for _, item := range slices.Backward(moved) {
			if rErr := os.Rename(item[1], item[0]); rErr != nil {
				cause = errors.Join(cause, fmt.Errorf("restore %s: %w", item[0], rErr))
			}
		}
		return cause
	}

	for _, e := range entries {
		name := e.Name()
		src := filepath.Join(srcDir, name)
		dst := filepath.Join(targetDir, name)
		if _, statErr := os.Lstat(dst); statErr == nil {
			aside := filepath.Join(targetDir, "."+name+suffix)
			_ = os.RemoveAll(aside)
			if err := os.Rename(dst, aside); err != nil {
				return rollback(fmt.Errorf("move aside %s: %w", dst, err))
			}
			moved = append(moved, [2]string{dst, aside})
		}
		if err := os.Rename(src, dst); err != nil {
			return rollback(fmt.Errorf("place %s: %w", dst, err))
		}
		placed = append(placed, [2]string{src, dst})
	}

	for _, m := range moved {
		_ = os.RemoveAll(m[1])
	}
	return nil
}

func refreshLinuxDesktopEntry(installDir, binName string) {
	if binName == "" {
		return
	}
	dataHome := strings.TrimSpace(os.Getenv("XDG_DATA_HOME"))
	if !filepath.IsAbs(dataHome) {
		home, err := os.UserHomeDir()
		if err != nil {
			return
		}
		dataHome = filepath.Join(home, ".local", "share")
	}
	desktopPath := filepath.Join(dataHome, "applications", binName+".desktop")
	existing, err := os.ReadFile(desktopPath)
	if err != nil || !strings.Contains(string(existing), installDir) {
		return
	}
	packaged, err := os.ReadFile(filepath.Join(installDir, binName+".desktop"))
	if err != nil {
		return
	}
	var b strings.Builder
	for line := range strings.SplitSeq(string(packaged), "\n") {
		if rest, ok := strings.CutPrefix(line, "Exec="+binName); ok && (rest == "" || rest[0] == ' ') {
			line = `Exec="` + filepath.Join(installDir, binName) + `"` + rest
		} else if line == "Icon="+binName {
			line = "Icon=" + filepath.Join(installDir, binName+".png")
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	_ = os.WriteFile(desktopPath, []byte(strings.TrimRight(b.String(), "\n")+"\n"), 0o644)
}
