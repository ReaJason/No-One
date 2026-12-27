package update

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExtractChangelogStripsReleaseBoilerplate(t *testing.T) {
	raw := `## NoOne v0.1.0-alpha.2

> Pre-release build (` + "`preview`" + ` channel). Back up ` + "`~/.noone/noone.db`" + ` before testing.

### Download & Installation Guide / 按系统与架构下载指南

| OS & Architecture | Artifact |
| --- | --- |
| macOS arm64 | ` + "`noone-0.1.0-alpha.2-arm64.dmg`" + ` |

- **Standard**：内置 JRE。

### macOS Gatekeeper Note / macOS 首次启动说明

` + "```bash\nxattr -cr /Applications/NoOne.app\n```" + `

### Signing & Verification / 签名与校验

- macOS signing: ` + "`signed=false`" + `

## What's Changed
* feat: Profile 绑定连接密码架构与 uTLS/JA3 指纹 by @Ar3h in https://github.com/ReaJason/No-One/pull/14
* fix: 修复代理校验提示 by @ReaJason in https://github.com/ReaJason/No-One/pull/15

## New Contributors
* @Ar3h made their first contribution in https://github.com/ReaJason/No-One/pull/14

**Full Changelog**: https://github.com/ReaJason/No-One/commits/v0.1.0-alpha.2
`

	got := ExtractChangelog(raw)
	for _, forbidden := range []string{
		"Download & Installation Guide",
		"noone-0.1.0-alpha.2-arm64.dmg",
		"xattr -cr",
		"Signing & Verification",
		"Pre-release build",
		"New Contributors",
		"Full Changelog",
		"## NoOne v0.1.0-alpha.2",
	} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("expected boilerplate %q to be stripped, got:\n%s", forbidden, got)
		}
	}

	if !strings.Contains(got, "## What's Changed") {
		t.Fatalf("expected What's Changed section preserved, got:\n%s", got)
	}
	if !strings.Contains(got, "- feat: Profile 绑定连接密码架构与 uTLS/JA3 指纹 ([#14](https://github.com/ReaJason/No-One/pull/14))") {
		t.Fatalf("expected normalized PR bullet, got:\n%s", got)
	}
	if !strings.Contains(got, "- fix: 修复代理校验提示 ([#15](https://github.com/ReaJason/No-One/pull/15))") {
		t.Fatalf("expected second normalized PR bullet, got:\n%s", got)
	}
}

func TestBuildChangelogBetweenAggregatesMultipleReleases(t *testing.T) {
	entries := []ReleaseNoteEntry{
		{
			Version: "0.1.1-alpha.1",
			Notes:   "### Features\n- Legacy prerelease",
		},
		{
			Version: "2026.12.0",
			Notes:   "### Fixes\n- Fixed SOCKS5 proxy port validation.\n\n### Install\nDownload zip.",
		},
		{
			Version: "2027.1.0-rc.1",
			Notes:   "### Features\n- Preview-only feature.",
		},
		{
			Version: "2027.1.0",
			Notes:   "### Features\n- Added titlebar update popover.\n\n### Bug Fixes\n- Fixed macOS bundle swap.",
		},
	}

	combined, included, total := BuildChangelogBetween(entries, "0.1.1-alpha.1", "2027.1.0", ChannelStable)
	if total != 2 || len(included) != 2 {
		t.Fatalf("expected 2 stable releases between 0.1.1-alpha.1 and 2027.1.0, got total=%d included=%d", total, len(included))
	}
	if included[0].Version != "2027.1.0" || included[1].Version != "2026.12.0" {
		t.Fatalf("unexpected release order: %+v", included)
	}
	if !strings.Contains(combined, "2 releases · v2026.12.0 – v2027.1.0") {
		t.Fatalf("missing release range summary:\n%s", combined)
	}
	if strings.Contains(combined, "Preview-only") || strings.Contains(combined, "Legacy prerelease") || strings.Contains(combined, "Download zip") {
		t.Fatalf("unexpected leaked notes:\n%s", combined)
	}
	if !strings.Contains(combined, "### Features\n- Added titlebar update popover. v2027.1.0") {
		t.Fatalf("expected Features grouping with version tag:\n%s", combined)
	}
	if !strings.Contains(combined, "### Fixes\n- Fixed macOS bundle swap. v2027.1.0\n- Fixed SOCKS5 proxy port validation. v2026.12.0") {
		t.Fatalf("expected Fixes grouping across versions:\n%s", combined)
	}
}

func TestCheckAggregatesChannelNotesFeedAndStripsBoilerplate(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubB64 := base64.StdEncoding.EncodeToString(pub)

	ver := "2027.1.0"
	asset := "noone-2027.1.0-arm64.dmg"
	payload := []byte("dmg-bytes")
	sumBytes := sha256.Sum256(payload)
	sums := hex.EncodeToString(sumBytes[:]) + "  " + asset + "\n"
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, SignedSumsMessage(ver, sums)))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/channels/stable.json":
			_ = json.NewEncoder(w).Encode(ChannelManifest{
				Channel: ChannelStable,
				Version: ver,
				Tag:     "v" + ver,
				URL:     "https://github.com/ReaJason/No-One/releases/tag/v" + ver,
			})
		case "/channels/notes-stable.json":
			_ = json.NewEncoder(w).Encode(ChannelNotesFeed{
				Channel: ChannelStable,
				Releases: []ReleaseNoteEntry{
					{
						Version: "2027.1.0",
						Tag:     "v2027.1.0",
						Notes:   "## NoOne v2027.1.0\n\n### Download & Installation Guide\n| OS | File |\n\n### Features\n- Added update popover.",
					},
					{
						Version: "2026.12.0",
						Tag:     "v2026.12.0",
						Notes:   "### Fixes\n- Fixed proxy parser.",
					},
				},
			})
		case "/download/v" + ver + "/SHA256SUMS.txt":
			_, _ = w.Write([]byte(sums))
		case "/download/v" + ver + "/SHA256SUMS.txt.sig":
			_, _ = w.Write([]byte(sig + "\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	res, err := Check(context.Background(), CheckOptions{
		CurrentVersion: "0.1.1-alpha.1",
		Channel:        ChannelStable,
		FeedOverride:   srv.URL,
		PublicKey:      pubB64,
		Target: InstallTarget{
			OS:         "darwin",
			Arch:       "arm64",
			Surface:    SurfaceMacOSApp,
			BundledJRE: true,
		},
	})
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if res.TotalReleases != 2 || len(res.ChangelogEntries) != 2 {
		t.Fatalf("expected 2 aggregated releases, got total=%d entries=%d", res.TotalReleases, len(res.ChangelogEntries))
	}
	if strings.Contains(res.Notes, "Download & Installation Guide") {
		t.Fatalf("boilerplate leaked into CheckResult.Notes:\n%s", res.Notes)
	}
	if !strings.Contains(res.Notes, "2 releases · v2026.12.0 – v2027.1.0") || !strings.Contains(res.Notes, "Added update popover. v2027.1.0") {
		t.Fatalf("unexpected aggregated CheckResult.Notes:\n%s", res.Notes)
	}
}

func TestManagerDeferredRelaunchWritesMarkerAndInvokesQuit(t *testing.T) {
	mgr := NewManager("/Applications/NoOne.app/Contents/MacOS/NoOne", true)
	if err := mgr.Relaunch(); err == nil {
		t.Fatal("expected Relaunch before ready to fail")
	}

	workDir := t.TempDir()
	quitCalled := make(chan struct{}, 1)
	mgr.SetQuitHook(func() {
		quitCalled <- struct{}{}
	})
	mgr.mu.Lock()
	mgr.progress = Progress{Phase: "ready", Version: "2026.12.0", Percent: 100}
	mgr.stagedVersion = "2026.12.0"
	mgr.stagedWorkDir = workDir
	mgr.stagedTarget = InstallTarget{Surface: SurfaceMacOSApp, TargetPath: "/Applications/NoOne.app"}
	mgr.mu.Unlock()

	if err := mgr.Relaunch(); err != nil {
		t.Fatalf("Relaunch failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(workDir, "relaunch")); err != nil {
		t.Fatalf("expected relaunch marker in %s: %v", workDir, err)
	}
	<-quitCalled
}

func TestExtractChangelogPreservesBilingualMagpieFormatAndStripsInstall(t *testing.T) {
	raw := `## Improvements
### Library
- Redraw sidebar icons for Sessions, Library, and Artifacts.

### Install

Standard packages bundle a minimal JRE; ` + "`-no-jre`" + ` variants use a local JDK 8+. An installed NoOne updates itself.

- **macOS (Apple Silicon):** ` + "`noone-0.2.0-arm64.dmg`" + `

Thanks to Ar3h, whose reports and code went into this release.

<!-- lang:zh -->

## 改进
### 资源库
- 重画侧边栏图标。

### 安装

已安装的 NoOne 支持应用内自动更新。

---
The same release, and the feed updates from: https://example.com/releases/tag/v0.2.0
`

	got := ExtractChangelog(raw)
	for _, forbidden := range []string{
		"### Install",
		"### 安装",
		"noone-0.2.0-arm64.dmg",
		"Thanks to Ar3h",
		"The same release",
	} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("expected %q stripped from bilingual changelog, got:\n%s", forbidden, got)
		}
	}
	if !strings.Contains(got, "<!-- lang:zh -->") {
		t.Fatalf("expected <!-- lang:zh --> separator preserved, got:\n%s", got)
	}
	en := SelectNotesLang(got, "en")
	if !strings.Contains(en, "## Improvements") || !strings.Contains(en, "Redraw sidebar icons") || strings.Contains(en, "重画侧边栏图标") {
		t.Fatalf("unexpected en notes:\n%s", en)
	}
	zh := SelectNotesLang(got, "zh-CN")
	if !strings.Contains(zh, "## 改进") || !strings.Contains(zh, "重画侧边栏图标") || strings.Contains(zh, "Redraw sidebar icons") {
		t.Fatalf("unexpected zh notes:\n%s", zh)
	}
}

func TestBuildChangelogBetweenHandlesNestedSubheadingsAndBilingualAggregation(t *testing.T) {
	entries := []ReleaseNoteEntry{
		{
			Version: "2027.1.0",
			Notes:   "## Improvements\n### Library\n- Redraw sidebar icons.\n\n### Install\n- `noone-2027.1.0-arm64.dmg`\n\n<!-- lang:zh -->\n\n## 改进\n### 资源库\n- 重画侧边栏图标。\n\n### 安装\n自动更新。",
		},
		{
			Version: "2026.12.0",
			Notes:   "## Bug Fixes\n- Fixed proxy parser.\n\n<!-- lang:zh -->\n\n## 错误修复\n- 修复代理解析。",
		},
	}

	combined, included, total := BuildChangelogBetween(entries, "0.1.1-alpha.1", "2027.1.0", ChannelStable)
	if total != 2 || len(included) != 2 {
		t.Fatalf("expected 2 releases, got total=%d included=%d", total, len(included))
	}
	en := SelectNotesLang(combined, "en")
	if !strings.Contains(en, "### Improvements\n- **Library:** Redraw sidebar icons. v2027.1.0") {
		t.Fatalf("expected nested subheading grouped under Improvements in en:\n%s", en)
	}
	if !strings.Contains(en, "### Fixes\n- Fixed proxy parser. v2026.12.0") {
		t.Fatalf("expected Fixes entry in en:\n%s", en)
	}
	zh := SelectNotesLang(combined, "zh")
	if !strings.Contains(zh, "2 个版本 · v2026.12.0 – v2027.1.0") {
		t.Fatalf("expected zh header:\n%s", zh)
	}
	if !strings.Contains(zh, "### 改进\n- **资源库:** 重画侧边栏图标。 v2027.1.0") {
		t.Fatalf("expected nested subheading grouped under 改进 in zh:\n%s", zh)
	}
	if !strings.Contains(zh, "### 问题修复\n- 修复代理解析。 v2026.12.0") {
		t.Fatalf("expected 问题修复 entry in zh:\n%s", zh)
	}
}
