package update

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"noone/internal/buildinfo"
)

const MaxChangelogReleases = 40

type ReleaseNoteEntry struct {
	Version     string `json:"version"`
	Tag         string `json:"tag,omitempty"`
	PublishedAt string `json:"published_at,omitempty"`
	URL         string `json:"url,omitempty"`
	Notes       string `json:"notes"`
}

var (
	reHeadingLine      = regexp.MustCompile(`^(#{1,6})\s+(.+?)\s*#*\s*$`)
	reTopReleaseTitle  = regexp.MustCompile(`(?i)^noone\s+v?\d+\.\d+\.\d+`)
	reFullChangelog    = regexp.MustCompile(`(?i)^\*{0,2}full changelog\*{0,2}\s*:`)
	reGitHubPRItem     = regexp.MustCompile(`^(\s*)[*-]\s+(.+?)\s+by\s+@[A-Za-z0-9_-]+\s+in\s+(https://github\.com/[^/\s]+/[^/\s]+/pull/(\d+))\s*$`)
	reTrailingVersion  = regexp.MustCompile(`\s+v\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$`)
	reUnorderedBullet  = regexp.MustCompile(`^\s*[-*+]\s+(.*)$`)
	rePreReleaseNotice = regexp.MustCompile(`(?i)^>\s*pre-release build\b`)
)

const zhLangMarker = "<!-- lang:zh -->"

var strippedSectionPrefixes = []string{
	"download & installation guide",
	"按系统与架构下载指南",
	"download",
	"install",
	"安装",
	"安裝",
	"インストール",
	"macos gatekeeper note",
	"macos 首次启动说明",
	"signing & verification",
	"签名与校验",
	"new contributors",
	"新贡献者",
}

func SelectNotesLang(md, lang string) string {
	en, zhRaw, ok := strings.Cut(md, zhLangMarker)
	if !ok {
		return md
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(lang)), "zh") {
		if zh := strings.TrimSpace(zhRaw); zh != "" {
			return zh
		}
	}
	return strings.TrimSpace(en)
}

func isStrippedSectionHeading(title string) bool {
	lower := strings.ToLower(strings.TrimSpace(title))
	for _, prefix := range strippedSectionPrefixes {
		if lower == prefix || strings.HasPrefix(lower, prefix+" ") || strings.HasPrefix(lower, prefix+"/") || strings.HasPrefix(lower, prefix+" /") {
			return true
		}
	}
	return false
}

func normalizeChangelogBullet(line string) string {
	if m := reGitHubPRItem.FindStringSubmatch(line); m != nil {
		indent, desc, url, num := m[1], strings.TrimSpace(m[2]), m[3], m[4]
		return fmt.Sprintf("%s- %s ([#%s](%s))", indent, desc, num, url)
	}
	if strings.HasPrefix(strings.TrimLeft(line, " \t"), "* ") {
		before, after, ok := strings.Cut(line, "* ")
		if ok {
			return before + "- " + after
		}
	}
	return line
}

func ExtractChangelog(rawBody string) string {
	normalized := strings.ReplaceAll(rawBody, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	enRaw, zhRaw, hasZh := strings.Cut(normalized, zhLangMarker)
	if !hasZh {
		return extractSingleLangChangelog(normalized)
	}
	enClean := extractSingleLangChangelog(enRaw)
	zhClean := extractSingleLangChangelog(zhRaw)
	if enClean != "" && zhClean != "" {
		return enClean + "\n\n" + zhLangMarker + "\n\n" + zhClean
	}
	if enClean != "" {
		return enClean
	}
	return zhClean
}

func extractSingleLangChangelog(normalized string) string {
	lines := strings.Split(normalized, "\n")
	var out []string
	skipLevel := 0
	inCodeFence := false

	for _, rawLine := range lines {
		trimmed := strings.TrimSpace(rawLine)
		if strings.HasPrefix(trimmed, "```") {
			inCodeFence = !inCodeFence
			if skipLevel == 0 {
				out = append(out, rawLine)
			}
			continue
		}
		if !inCodeFence {
			if m := reHeadingLine.FindStringSubmatch(rawLine); m != nil {
				level := len(m[1])
				title := strings.TrimSpace(m[2])
				if skipLevel > 0 && level <= skipLevel {
					skipLevel = 0
				}
				if skipLevel == 0 {
					if reTopReleaseTitle.MatchString(title) {
						continue
					}
					if isStrippedSectionHeading(title) {
						skipLevel = level
						continue
					}
				}
			}
			if skipLevel > 0 {
				continue
			}
			if rePreReleaseNotice.MatchString(trimmed) || reFullChangelog.MatchString(trimmed) {
				continue
			}
			rawLine = normalizeChangelogBullet(rawLine)
		}
		if skipLevel == 0 {
			out = append(out, rawLine)
		}
	}

	return collapseBlankLines(out)
}

func collapseBlankLines(lines []string) string {
	var cleaned []string
	prevBlank := true
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			if !prevBlank {
				cleaned = append(cleaned, "")
			}
			prevBlank = true
			continue
		}
		cleaned = append(cleaned, strings.TrimRight(line, " \t"))
		prevBlank = false
	}
	for len(cleaned) > 0 && cleaned[len(cleaned)-1] == "" {
		cleaned = cleaned[:len(cleaned)-1]
	}
	return strings.Join(cleaned, "\n")
}

// BuildChangelogBetween filters release entries in (afterVersion, uptoVersion] matching
// the selected channel, strips boilerplate from each entry, caps to MaxChangelogReleases,
// and formats a clean aggregated Markdown changelog.
func BuildChangelogBetween(entries []ReleaseNoteEntry, afterVersion, uptoVersion, channel string) (string, []ReleaseNoteEntry, int) {
	upto := buildinfo.NormalizeVersion(uptoVersion)
	after := buildinfo.NormalizeVersion(afterVersion)
	hasAfter := buildinfo.IsReleased(after)
	if !buildinfo.IsReleased(upto) {
		return "", nil, 0
	}

	seen := make(map[string]bool)
	var matched []ReleaseNoteEntry
	for _, entry := range entries {
		ver := buildinfo.NormalizeVersion(entry.Version)
		if ver == "" || ver == "dev" {
			ver = buildinfo.NormalizeVersion(entry.Tag)
		}
		if !buildinfo.IsReleased(ver) || seen[ver] {
			continue
		}
		if channel == ChannelStable && buildinfo.IsPrerelease(ver) {
			continue
		}
		if buildinfo.CompareVersions(ver, upto) > 0 {
			continue
		}
		if hasAfter {
			if buildinfo.CompareVersions(ver, after) <= 0 {
				continue
			}
		} else if buildinfo.CompareVersions(ver, upto) != 0 {
			continue
		}
		cleaned := ExtractChangelog(entry.Notes)
		if strings.TrimSpace(cleaned) == "" {
			continue
		}
		seen[ver] = true
		tag := strings.TrimSpace(entry.Tag)
		if tag == "" {
			tag = "v" + ver
		}
		matched = append(matched, ReleaseNoteEntry{
			Version:     ver,
			Tag:         tag,
			PublishedAt: strings.TrimSpace(entry.PublishedAt),
			URL:         strings.TrimSpace(entry.URL),
			Notes:       cleaned,
		})
	}

	slices.SortStableFunc(matched, func(a, b ReleaseNoteEntry) int {
		return buildinfo.CompareVersions(b.Version, a.Version)
	})

	total := len(matched)
	if total == 0 {
		return "", nil, 0
	}
	shown := matched
	if len(shown) > MaxChangelogReleases {
		shown = shown[:MaxChangelogReleases]
	}

	if len(shown) == 1 && total == 1 {
		return shown[0].Notes, shown, total
	}
	hasZh := false
	for _, entry := range shown {
		if strings.Contains(entry.Notes, zhLangMarker) {
			hasZh = true
			break
		}
	}
	if !hasZh {
		return mergeReleaseChangelogsForLang(shown, total, "en"), shown, total
	}

	enEntries := make([]ReleaseNoteEntry, 0, len(shown))
	zhEntries := make([]ReleaseNoteEntry, 0, len(shown))
	for _, entry := range shown {
		if en := SelectNotesLang(entry.Notes, "en"); en != "" {
			cp := entry
			cp.Notes = en
			enEntries = append(enEntries, cp)
		}
		if zh := SelectNotesLang(entry.Notes, "zh"); zh != "" {
			cp := entry
			cp.Notes = zh
			zhEntries = append(zhEntries, cp)
		}
	}
	enMerged := ""
	if len(enEntries) > 0 {
		enMerged = mergeReleaseChangelogsForLang(enEntries, total, "en")
	}
	zhMerged := ""
	if len(zhEntries) > 0 {
		zhMerged = mergeReleaseChangelogsForLang(zhEntries, total, "zh")
	}
	if enMerged != "" && zhMerged != "" {
		return enMerged + "\n\n" + zhLangMarker + "\n\n" + zhMerged, shown, total
	}
	if enMerged != "" {
		return enMerged, shown, total
	}
	return zhMerged, shown, total
}

type changelogSection struct {
	key   string
	title string
	items []string
}

func mergeReleaseChangelogsForLang(entries []ReleaseNoteEntry, total int, lang string) string {
	newest := "v" + entries[0].Version
	oldest := "v" + entries[len(entries)-1].Version
	isZh := strings.HasPrefix(strings.ToLower(strings.TrimSpace(lang)), "zh")

	var header string
	switch {
	case isZh && total > len(entries):
		header = fmt.Sprintf("%d 个版本 · 显示最新 %d 个，%s – %s", total, len(entries), oldest, newest)
	case isZh:
		header = fmt.Sprintf("%d 个版本 · %s – %s", total, oldest, newest)
	case total > len(entries):
		header = fmt.Sprintf("%d releases · the newest %d shown, %s – %s", total, len(entries), oldest, newest)
	default:
		header = fmt.Sprintf("%d releases · %s – %s", total, oldest, newest)
	}

	var sections []*changelogSection
	sectionIndex := make(map[string]int)
	appendSectionItem := func(title, item string) {
		key := canonicalSectionKey(title)
		display := localizedSectionTitle(title, isZh)
		mapKey := key
		if mapKey == "" {
			mapKey = strings.ToLower(display)
		}
		idx, ok := sectionIndex[mapKey]
		if !ok {
			idx = len(sections)
			sectionIndex[mapKey] = idx
			sections = append(sections, &changelogSection{key: mapKey, title: display})
		}
		sections[idx].items = append(sections[idx].items, item)
	}

	var ungrouped []ReleaseNoteEntry
	for _, entry := range entries {
		verTag := "v" + entry.Version
		if !collectBulletsBySection(entry.Notes, verTag, appendSectionItem) {
			ungrouped = append(ungrouped, entry)
		}
	}

	var b strings.Builder
	b.WriteString(header)

	sectionOrder := []string{"features", "improvements", "fixes", "what's changed"}
	slices.SortStableFunc(sections, func(a, b *changelogSection) int {
		ra := slices.Index(sectionOrder, a.key)
		rb := slices.Index(sectionOrder, b.key)
		if ra < 0 {
			ra = len(sectionOrder)
		}
		if rb < 0 {
			rb = len(sectionOrder)
		}
		return cmp.Compare(ra, rb)
	})

	for _, sec := range sections {
		if len(sec.items) == 0 {
			continue
		}
		b.WriteString("\n\n### ")
		b.WriteString(sec.title)
		for _, item := range sec.items {
			b.WriteString("\n- ")
			b.WriteString(item)
		}
	}

	for _, entry := range ungrouped {
		b.WriteString("\n\n### v")
		b.WriteString(entry.Version)
		b.WriteString("\n")
		b.WriteString(entry.Notes)
	}

	return strings.TrimSpace(b.String())
}

func canonicalSectionKey(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "feature", "features", "new features", "highlights", "新功能":
		return "features"
	case "improvement", "improvements", "enhancements", "performance", "performance improvements", "优化", "改进", "性能改进":
		return "improvements"
	case "fix", "fixes", "bug fix", "bug fixes", "bugfixes", "错误修复", "问题修复":
		return "fixes"
	case "", "what's changed", "changes", "变更":
		return "what's changed"
	default:
		return ""
	}
}

func isCanonicalCategoryHeading(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false
	}
	return canonicalSectionKey(trimmed) != ""
}

func localizedSectionTitle(raw string, isZh bool) string {
	switch canonicalSectionKey(raw) {
	case "features":
		if isZh {
			return "新功能"
		}
		return "Features"
	case "improvements":
		if isZh {
			return "改进"
		}
		return "Improvements"
	case "fixes":
		if isZh {
			return "问题修复"
		}
		return "Fixes"
	case "what's changed":
		if isZh {
			return "变更"
		}
		return "What's Changed"
	default:
		return strings.TrimSpace(raw)
	}
}

func collectBulletsBySection(notes, verTag string, emit func(section, item string)) bool {
	categorySection := "What's Changed"
	categoryLevel := 0
	subScope := ""
	collected := 0

	for rawLine := range strings.SplitSeq(notes, "\n") {
		trimmed := strings.TrimSpace(rawLine)
		if strings.HasPrefix(trimmed, "```") {
			return false
		}
		if trimmed == "" {
			continue
		}
		if m := reHeadingLine.FindStringSubmatch(rawLine); m != nil {
			level := len(m[1])
			title := strings.TrimSpace(m[2])
			if isCanonicalCategoryHeading(title) || categoryLevel == 0 || level <= categoryLevel {
				categorySection = title
				categoryLevel = level
				subScope = ""
			} else {
				subScope = title
			}
			continue
		}
		if m := reUnorderedBullet.FindStringSubmatch(rawLine); m != nil {
			item := strings.TrimSpace(m[1])
			if item == "" {
				continue
			}
			if subScope != "" && !strings.HasPrefix(item, "**"+subScope) {
				item = fmt.Sprintf("**%s:** %s", subScope, item)
			}
			if !reTrailingVersion.MatchString(item) {
				item = item + " " + verTag
			}
			emit(categorySection, item)
			collected++
			continue
		}
		// Non-bullet prose/table content falls back to per-version rendering.
		return false
	}

	return collected > 0
}
