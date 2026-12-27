package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"noone/internal/update"
)

func TestBuildReleaseNotesCategorizesPRsAndDirectCommits(t *testing.T) {
	generated := strings.Join([]string{
		"## What's Changed",
		"* feat(update): add titlebar update popover and deferred relaunch by @ReaJason in https://github.com/ReaJason/No-One/pull/25",
		"* feat: uTLS/JA3 指纹与插件参数 schema by @Ar3h in https://github.com/ReaJason/No-One/pull/14",
		"* feat(plugins)!: unify plugin contract on execute(ctx) by @contributor2 in https://github.com/ReaJason/No-One/pull/12",
		"* chore(deps): bump dependencies by @dependabot[bot] in https://github.com/ReaJason/No-One/pull/18",
		"",
		"## New Contributors",
		"* @Ar3h made their first contribution in https://github.com/ReaJason/No-One/pull/14",
		"",
		"**Full Changelog**: https://github.com/ReaJason/No-One/compare/v0.1.0-alpha.2...v0.1.0-alpha.3",
	}, "\n")

	commits := strings.Join([]string{
		"aaa111\tfeat(update): add titlebar update popover and deferred relaunch",
		"bbb222\tfix(release): update-channels.sh stdin redirection and CI git auth",
		"ccc333\tperf(web): speed up SPA loading",
		"ddd444\tci(macos): switch runner label",
		"eee555\tMerge pull request #25 from ReaJason/update-popover",
		"fff666\tfix(session): apply refreshed timeout (#30)",
	}, "\n")

	got, err := BuildReleaseNotes(ReleaseNotesOptions{
		Version:        "v0.1.0-alpha.3",
		Repo:           "ReaJason/No-One",
		GeneratedNotes: generated,
		Commits:        commits,
		ExcludeSHAs:    map[string]bool{"aaa111": true},
		IncludeJavaGen: true,
		MacOSNotarized: false,
	})
	if err != nil {
		t.Fatalf("BuildReleaseNotes failed: %v", err)
	}

	for _, forbidden := range []string{
		"## NoOne v",
		"Pre-release build",
		"Download & Installation Guide",
		"Signing & Verification",
		"New Contributors",
		"Full Changelog",
		"bump dependencies",
		"switch runner label",
		"dependabot",
		"@Ar3h",
	} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("expected %q omitted from release notes:\n%s", forbidden, got)
		}
	}

	for _, required := range []string{
		"## Features\n\n- Add titlebar update popover and deferred relaunch ([#25](https://github.com/ReaJason/No-One/pull/25))",
		"- uTLS/JA3 指纹与插件参数 schema ([#14](https://github.com/ReaJason/No-One/pull/14))",
		"- **Breaking:** Unify plugin contract on execute(ctx) ([#12](https://github.com/ReaJason/No-One/pull/12))",
		"## Improvements\n\n- Speed up SPA loading",
		"## Bug Fixes\n\n- update-channels.sh stdin redirection and CI git auth",
		"- Apply refreshed timeout ([#30](https://github.com/ReaJason/No-One/pull/30))",
		"### Install",
		"`noone-0.1.0-alpha.3-arm64.dmg` (no JRE: `noone-0.1.0-alpha.3-arm64-no-jre.dmg`)",
		"`xattr -cr /Applications/NoOne.app`",
		"Thanks to Ar3h and contributor2, whose reports and code went into this release.",
	} {
		if !strings.Contains(got, required) {
			t.Fatalf("expected %q in release notes:\n%s", required, got)
		}
	}

	if strings.Index(got, "## Features") > strings.Index(got, "### Install") {
		t.Fatalf("expected changelog sections before ### Install:\n%s", got)
	}

	extracted := update.ExtractChangelog(got)
	for _, stripped := range []string{"### Install", "noone-0.1.0-alpha.3-arm64.dmg", "xattr -cr", "Thanks to Ar3h"} {
		if strings.Contains(extracted, stripped) {
			t.Fatalf("expected ExtractChangelog to strip %q, got:\n%s", stripped, extracted)
		}
	}
	if !strings.Contains(extracted, "## Features") || !strings.Contains(extracted, "## Bug Fixes") {
		t.Fatalf("expected ExtractChangelog to preserve categorized changelog:\n%s", extracted)
	}
}

func TestBuildReleaseNotesMaintenanceFallbackAndNotarizedNoJavaGen(t *testing.T) {
	got, err := BuildReleaseNotes(ReleaseNotesOptions{
		Version:        "0.2.0",
		Repo:           "ReaJason/No-One",
		Commits:        "111aaa\tbuild(release): slim artifacts\n222bbb\tci(macos): update runner\n",
		IncludeJavaGen: false,
		MacOSNotarized: true,
	})
	if err != nil {
		t.Fatalf("BuildReleaseNotes failed: %v", err)
	}
	if !strings.Contains(got, "## Improvements\n\n- Slim artifacts\n- Update runner") {
		t.Fatalf("expected maintenance fallback under Improvements:\n%s", got)
	}
	for _, forbidden := range []string{"-no-jre", "xattr -cr", "Thanks to"} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("expected %q omitted:\n%s", forbidden, got)
		}
	}
	if !strings.Contains(got, "An installed NoOne updates itself.") {
		t.Fatalf("expected concise install intro:\n%s", got)
	}
}

func TestRunReleaseNotesAndChannelManifestsCLI(t *testing.T) {
	dir := t.TempDir()
	commitsFile := filepath.Join(dir, "commits.txt")
	if err := os.WriteFile(commitsFile, []byte("abc123\tfix(webflux): execute stream upgrades on event loop\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	notesOut := filepath.Join(dir, "release-notes.md")

	var stdout, stderr bytes.Buffer
	err := runWithIO([]string{
		"release-notes",
		"-version", "2026.12.0-rc.1",
		"-repo", "ReaJason/No-One",
		"-commits-file", commitsFile,
		"-include-javagen=true",
		"-macos-notarized=false",
		"-out", notesOut,
	}, strings.NewReader(""), &stdout, &stderr)
	if err != nil {
		t.Fatalf("release-notes CLI failed: %v (stderr=%s)", err, stderr.String())
	}

	renderedBytes, err := os.ReadFile(notesOut)
	if err != nil {
		t.Fatal(err)
	}
	rendered := string(renderedBytes)

	slurpPages := [][]rawGitHubRelease{
		{
			{
				TagName:     "v2026.12.0-rc.1",
				Prerelease:  true,
				PublishedAt: "2026-12-27T10:00:00Z",
				HTMLURL:     "https://github.com/ReaJason/No-One/releases/tag/v2026.12.0-rc.1",
				Body:        rendered,
			},
			{
				TagName:     "v0.1.1-alpha.1",
				Prerelease:  true,
				PublishedAt: "2026-12-25T08:43:06Z",
				HTMLURL:     "https://github.com/ReaJason/No-One/releases/tag/v0.1.1-alpha.1",
				Body:        "## Improvements\n### Library\n- Redraw icons.\n\n### Install\n- `noone-0.1.1-alpha.1-arm64.dmg`\n\n<!-- lang:zh -->\n\n## 改进\n### 资源库\n- 重画图标。\n\n### 安装\n自动更新。",
			},
		},
		{
			{
				TagName:     "v0.1.0-alpha.2",
				Prerelease:  true,
				PublishedAt: "2026-12-23T08:20:49Z",
				HTMLURL:     "https://github.com/ReaJason/No-One/releases/tag/v0.1.0-alpha.2",
				Body:        "## NoOne v0.1.0-alpha.2\n\n### Download & Installation Guide\n| OS | File |\n\n## What's Changed\n* feat: old format by @ReaJason in https://github.com/ReaJason/No-One/pull/14",
			},
			{
				TagName: "v2026.12.0",
				Draft:   true,
				Body:    "## Features\n- Unreleased draft",
			},
		},
	}

	releasesJSON := filepath.Join(dir, "releases.json")
	rawJSON, err := json.Marshal(slurpPages)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(releasesJSON, rawJSON, 0o644); err != nil {
		t.Fatal(err)
	}

	outDir := filepath.Join(dir, "manifests")
	stdout.Reset()
	stderr.Reset()
	if err := runWithIO([]string{
		"channel-manifests",
		"-releases-json", releasesJSON,
		"-out-dir", outDir,
	}, strings.NewReader(""), &stdout, &stderr); err != nil {
		t.Fatalf("channel-manifests CLI failed: %v (stderr=%s)", err, stderr.String())
	}

	if _, err := os.Stat(filepath.Join(outDir, "stable.json")); !os.IsNotExist(err) {
		t.Fatalf("expected no stable.json when only draft/prerelease exist")
	}

	previewRaw, err := os.ReadFile(filepath.Join(outDir, "preview.json"))
	if err != nil {
		t.Fatalf("read preview.json: %v", err)
	}
	var preview update.ChannelManifest
	if err := json.Unmarshal(previewRaw, &preview); err != nil {
		t.Fatalf("decode preview.json: %v", err)
	}
	if preview.Version != "2026.12.0-rc.1" || strings.Contains(preview.Notes, "### Install") || !strings.Contains(preview.Notes, "Execute stream upgrades on event loop") {
		t.Fatalf("unexpected preview manifest: %+v", preview)
	}

	notesFeedRaw, err := os.ReadFile(filepath.Join(outDir, "notes-preview.json"))
	if err != nil {
		t.Fatalf("read notes-preview.json: %v", err)
	}
	var feed update.ChannelNotesFeed
	if err := json.Unmarshal(notesFeedRaw, &feed); err != nil {
		t.Fatalf("decode notes-preview.json: %v", err)
	}
	if len(feed.Releases) != 3 {
		t.Fatalf("expected 3 preview releases in feed, got %d", len(feed.Releases))
	}
	if !strings.Contains(feed.Releases[1].Notes, "<!-- lang:zh -->") || strings.Contains(feed.Releases[1].Notes, "### Install") || strings.Contains(feed.Releases[1].Notes, "### 安装") {
		t.Fatalf("expected bilingual notes preserved without Install boilerplate:\n%s", feed.Releases[1].Notes)
	}
	if strings.Contains(feed.Releases[2].Notes, "Download & Installation Guide") || !strings.Contains(feed.Releases[2].Notes, "([#14](https://github.com/ReaJason/No-One/pull/14))") {
		t.Fatalf("expected legacy release boilerplate stripped and PR normalized:\n%s", feed.Releases[2].Notes)
	}
}
