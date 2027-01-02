package main

import (
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
)

type ReleaseNotesOptions struct {
	Version        string
	Repo           string
	GeneratedNotes string
	Commits        string
	ExcludeSHAs    map[string]bool
	IncludeJavaGen bool
	MacOSNotarized bool
}

type releaseChangeItem struct {
	section     string
	text        string
	maintenance bool
}

var (
	reRNHeading      = regexp.MustCompile(`^(#{1,6})\s+(.+?)\s*#*\s*$`)
	reRNFullLog      = regexp.MustCompile(`(?i)^\*{0,2}full changelog\*{0,2}\s*:`)
	reRNPRLine       = regexp.MustCompile(`^\s*[*-]\s+(.+?)\s+by\s+@([A-Za-z0-9_-]+(?:\[bot\])?)\s+in\s+(https://github\.com/[^/\s]+/[^/\s]+/pull/(\d+))\s*$`)
	reRNBulletLine   = regexp.MustCompile(`^\s*[*-]\s+(.+?)\s*$`)
	reRNConventional = regexp.MustCompile(`^([a-zA-Z]+)(?:\(([^)]+)\))?(!)?:\s*(.+)$`)
	reRNTrailingPR   = regexp.MustCompile(`\s*\(#(\d+)\)\s*$`)
	reRNLowerWord    = regexp.MustCompile(`^[a-z]+$`)
)

func runReleaseNotes(args []string, stdout, stderr io.Writer) error {
	fs := newFlagSet("release-notes", stderr)
	version := fs.String("version", "", "release version (with or without leading v)")
	repo := fs.String("repo", "", "GitHub repository slug (owner/repo)")
	generatedPath := fs.String("generated-notes-file", "", "path to GitHub generate-notes markdown")
	commitsPath := fs.String("commits-file", "", "path to newline-delimited commits (<sha>\\t<subject> or <subject>)")
	excludeSHAsPath := fs.String("exclude-shas-file", "", "path to newline-delimited commit SHAs to skip")
	includeJavaGen := fs.Bool("include-javagen", true, "include -no-jre variant entries in Install section")
	macosNotarized := fs.Bool("macos-notarized", false, "omit macOS Gatekeeper xattr note when notarized")
	outPath := fs.String("out", "", "output markdown path (stdout when empty)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}

	generatedNotes, err := readOptionalFile(*generatedPath)
	if err != nil {
		return fmt.Errorf("read generated notes: %w", err)
	}
	commitsText, err := readOptionalFile(*commitsPath)
	if err != nil {
		return fmt.Errorf("read commits: %w", err)
	}
	excludeRaw, err := readOptionalFile(*excludeSHAsPath)
	if err != nil {
		return fmt.Errorf("read exclude SHAs: %w", err)
	}
	excludeSHAs := parseSHASet(excludeRaw)

	rendered, err := BuildReleaseNotes(ReleaseNotesOptions{
		Version:        *version,
		Repo:           *repo,
		GeneratedNotes: generatedNotes,
		Commits:        commitsText,
		ExcludeSHAs:    excludeSHAs,
		IncludeJavaGen: *includeJavaGen,
		MacOSNotarized: *macosNotarized,
	})
	if err != nil {
		return err
	}

	if *outPath == "" {
		_, err = io.WriteString(stdout, rendered)
		return err
	}
	if err := os.WriteFile(*outPath, []byte(rendered), 0o644); err != nil {
		return fmt.Errorf("write release notes: %w", err)
	}
	return nil
}

func readOptionalFile(path string) (string, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return "", nil
	}
	raw, err := os.ReadFile(trimmed)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func parseSHASet(raw string) map[string]bool {
	out := make(map[string]bool)
	for line := range strings.SplitSeq(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		sha := strings.ToLower(strings.TrimSpace(line))
		if sha != "" {
			out[sha] = true
		}
	}
	return out
}

func BuildReleaseNotes(opts ReleaseNotesOptions) (string, error) {
	version := strings.TrimPrefix(strings.TrimSpace(opts.Version), "v")
	if version == "" {
		return "", fmt.Errorf("release-notes requires -version")
	}

	repo := strings.Trim(strings.TrimSpace(opts.Repo), "/")
	owner := ""
	if before, _, ok := strings.Cut(repo, "/"); ok {
		owner = strings.TrimSpace(before)
	}

	var items []releaseChangeItem
	seenSummaries := make(map[string]bool)
	var contributors []string
	seenContributors := make(map[string]bool)

	recordContributor := func(author string) {
		trimmed := strings.TrimPrefix(strings.TrimSpace(author), "@")
		if trimmed == "" {
			return
		}
		lower := strings.ToLower(trimmed)
		if owner != "" && strings.EqualFold(trimmed, owner) {
			return
		}
		if strings.HasSuffix(lower, "[bot]") || lower == "dependabot" || lower == "github-actions" {
			return
		}
		if seenContributors[lower] {
			return
		}
		seenContributors[lower] = true
		contributors = append(contributors, trimmed)
	}

	appendItem := func(rawTitle, headingFallback, prNum, prURL string) {
		section, summary, maintenance := classifyChangeTitle(rawTitle, headingFallback, prNum, prURL)
		if summary == "" {
			return
		}
		dedupeKey := normalizeDedupeKey(summary)
		if dedupeKey == "" || seenSummaries[dedupeKey] {
			return
		}
		seenSummaries[dedupeKey] = true
		text := summary
		if prNum != "" && prURL != "" {
			text = fmt.Sprintf("%s ([#%s](%s))", summary, prNum, prURL)
		}
		items = append(items, releaseChangeItem{
			section:     section,
			text:        text,
			maintenance: maintenance,
		})
	}

	parseGeneratedNotes(opts.GeneratedNotes, recordContributor, appendItem)
	parseCommitLines(opts.Commits, repo, opts.ExcludeSHAs, appendItem)

	hasUserFacing := false
	for _, item := range items {
		if !item.maintenance {
			hasUserFacing = true
			break
		}
	}

	sectionBuckets := map[string][]string{
		"Features":       nil,
		"Improvements":   nil,
		"Bug Fixes":      nil,
		"What's Changed": nil,
	}
	for _, item := range items {
		if hasUserFacing && item.maintenance {
			continue
		}
		sectionBuckets[item.section] = append(sectionBuckets[item.section], item.text)
	}

	var blocks []string
	for _, sectionName := range []string{"Features", "Improvements", "Bug Fixes", "What's Changed"} {
		entries := sectionBuckets[sectionName]
		if len(entries) == 0 {
			continue
		}
		var sb strings.Builder
		sb.WriteString("## ")
		sb.WriteString(sectionName)
		sb.WriteString("\n")
		for _, entry := range entries {
			sb.WriteString("\n- ")
			sb.WriteString(entry)
		}
		blocks = append(blocks, sb.String())
	}

	blocks = append(blocks, buildInstallSection(version, opts.IncludeJavaGen, opts.MacOSNotarized, contributors))
	return strings.Join(blocks, "\n\n") + "\n", nil
}

func parseGeneratedNotes(raw string, recordContributor func(string), appendItem func(rawTitle, headingFallback, prNum, prURL string)) {
	normalized := strings.ReplaceAll(strings.ReplaceAll(raw, "\r\n", "\n"), "\r", "\n")
	currentHeading := ""
	skipLevel := 0

	for line := range strings.SplitSeq(normalized, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if m := reRNHeading.FindStringSubmatch(line); m != nil {
			level := len(m[1])
			title := strings.TrimSpace(m[2])
			if skipLevel > 0 && level <= skipLevel {
				skipLevel = 0
			}
			if strings.EqualFold(title, "new contributors") || title == "新贡献者" {
				skipLevel = level
				continue
			}
			currentHeading = title
			continue
		}
		if skipLevel > 0 || reRNFullLog.MatchString(trimmed) {
			continue
		}
		if m := reRNPRLine.FindStringSubmatch(line); m != nil {
			title, author, prURL, prNum := m[1], m[2], m[3], m[4]
			recordContributor(author)
			appendItem(title, currentHeading, prNum, prURL)
			continue
		}
		if m := reRNBulletLine.FindStringSubmatch(line); m != nil {
			appendItem(m[1], currentHeading, "", "")
		}
	}
}

func parseCommitLines(raw, repo string, excludeSHAs map[string]bool, appendItem func(rawTitle, headingFallback, prNum, prURL string)) {
	normalized := strings.ReplaceAll(strings.ReplaceAll(raw, "\r\n", "\n"), "\r", "\n")
	for line := range strings.SplitSeq(normalized, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		sha := ""
		subject := trimmed
		if before, after, ok := strings.Cut(line, "\t"); ok {
			sha = strings.ToLower(strings.TrimSpace(before))
			subject = strings.TrimSpace(after)
		}
		if sha != "" && excludeSHAs[sha] {
			continue
		}
		if subject == "" || strings.HasPrefix(subject, "Merge pull request ") || strings.HasPrefix(subject, "Merge branch ") {
			continue
		}
		prNum := ""
		prURL := ""
		if m := reRNTrailingPR.FindStringSubmatch(subject); m != nil {
			prNum = m[1]
			subject = strings.TrimSpace(subject[:len(subject)-len(m[0])])
			if repo != "" {
				prURL = fmt.Sprintf("https://github.com/%s/pull/%s", repo, prNum)
			}
		}
		appendItem(subject, "", prNum, prURL)
	}
}

func classifyChangeTitle(rawTitle, headingFallback, prNum, prURL string) (section, summary string, maintenance bool) {
	cleaned := strings.TrimSpace(rawTitle)
	if prNum != "" && prURL != "" {
		if m := reRNTrailingPR.FindStringSubmatch(cleaned); len(m) > 1 && m[1] == prNum {
			cleaned = strings.TrimSpace(cleaned[:len(cleaned)-len(m[0])])
		}
	}
	if cleaned == "" {
		return "", "", false
	}

	breaking := false
	if m := reRNConventional.FindStringSubmatch(cleaned); m != nil {
		commitType := strings.ToLower(m[1])
		breaking = m[3] == "!"
		cleaned = strings.TrimSpace(m[4])
		switch commitType {
		case "feat":
			section = "Features"
		case "fix":
			section = "Bug Fixes"
		case "perf", "refactor":
			section = "Improvements"
		case "build", "ci", "chore", "docs", "style", "test":
			section = "Improvements"
			maintenance = true
		default:
			section = mapHeadingFallback(headingFallback)
		}
	} else {
		section = mapHeadingFallback(headingFallback)
	}

	cleaned = capitalizeLeadingWord(cleaned)
	if breaking && cleaned != "" {
		cleaned = "**Breaking:** " + cleaned
	}
	return section, cleaned, maintenance
}

func mapHeadingFallback(heading string) string {
	switch strings.ToLower(strings.TrimSpace(heading)) {
	case "feature", "features", "new features", "highlights", "新功能":
		return "Features"
	case "improvement", "improvements", "enhancements", "performance", "performance improvements", "改进", "优化":
		return "Improvements"
	case "fix", "fixes", "bug fix", "bug fixes", "bugfixes", "错误修复", "问题修复":
		return "Bug Fixes"
	default:
		return "What's Changed"
	}
}

// Capitalize only plain lowercase English leading words so identifiers like
// uTLS/JA3, macOS, and update-channels.sh keep their exact casing.
func capitalizeLeadingWord(text string) string {
	if text == "" {
		return ""
	}
	idx := strings.IndexAny(text, " \t")
	firstWord := text
	if idx >= 0 {
		firstWord = text[:idx]
	}
	if !reRNLowerWord.MatchString(firstWord) {
		return text
	}
	return strings.ToUpper(text[:1]) + text[1:]
}

func normalizeDedupeKey(summary string) string {
	trimmed := strings.TrimSpace(summary)
	trimmed = strings.TrimPrefix(trimmed, "**Breaking:** ")
	return strings.ToLower(strings.TrimSpace(trimmed))
}

func buildInstallSection(version string, includeJavaGen, macosNotarized bool, contributors []string) string {
	var sb strings.Builder
	sb.WriteString("### Install\n\n")
	if includeJavaGen {
		sb.WriteString("Standard packages bundle a minimal JRE; `-no-jre` variants use a local JDK 8+. An installed NoOne updates itself.\n\n")
		fmt.Fprintf(&sb, "- **macOS (Apple Silicon):** `noone-%s-arm64.dmg` (no JRE: `noone-%s-arm64-no-jre.dmg`)\n", version, version)
		fmt.Fprintf(&sb, "- **macOS (Intel):** `noone-%s-amd64.dmg` (no JRE: `noone-%s-amd64-no-jre.dmg`)\n", version, version)
		fmt.Fprintf(&sb, "- **Windows:** `noone-%s-windows-amd64.zip` (no JRE: `noone-%s-windows-amd64-no-jre.zip`, needs Edge WebView2)\n", version, version)
		fmt.Fprintf(&sb, "- **Linux:** `noone-%s-linux-amd64.tar.gz` / `noone-%s-linux-arm64.tar.gz` (no JRE: `-no-jre.tar.gz`, needs GTK 4.14+ and WebKitGTK 6.0)", version, version)
	} else {
		sb.WriteString("An installed NoOne updates itself.\n\n")
		fmt.Fprintf(&sb, "- **macOS (Apple Silicon):** `noone-%s-arm64.dmg`\n", version)
		fmt.Fprintf(&sb, "- **macOS (Intel):** `noone-%s-amd64.dmg`\n", version)
		fmt.Fprintf(&sb, "- **Windows:** `noone-%s-windows-amd64.zip` (needs Edge WebView2)\n", version)
		fmt.Fprintf(&sb, "- **Linux:** `noone-%s-linux-amd64.tar.gz` / `noone-%s-linux-arm64.tar.gz` (needs GTK 4.14+ and WebKitGTK 6.0)", version, version)
	}

	if !macosNotarized {
		sb.WriteString("\n\nIf macOS blocks first launch, run `xattr -cr /Applications/NoOne.app` after dragging `NoOne.app` to `/Applications`.")
	}
	if len(contributors) > 0 {
		fmt.Fprintf(&sb, "\n\nThanks to %s, whose reports and code went into this release.", formatContributorList(contributors))
	}
	return sb.String()
}

func formatContributorList(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	case 2:
		return names[0] + " and " + names[1]
	default:
		return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
	}
}
