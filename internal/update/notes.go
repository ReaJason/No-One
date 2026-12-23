package update

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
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
	reTrailingVersion  = regexp.MustCompile(`\s+v\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?$`)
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

// ExtractChangelog strips download tables, Gatekeeper instructions, signing status,
// pre-release boilerplate, contributor boilerplate, and Full Changelog footer lines
// from a GitHub Release body so in-app update dialogs display only actual changes.
func ExtractChangelog(rawBody string) string {
	normalized := strings.ReplaceAll(rawBody, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	normalized = SelectNotesLang(normalized, "")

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
		if buildinfo.CompareSemver(ver, upto) > 0 {
			continue
		}
		if hasAfter {
			if buildinfo.CompareSemver(ver, after) <= 0 {
				continue
			}
		} else if buildinfo.CompareSemver(ver, upto) != 0 {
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

	sort.SliceStable(matched, func(i, j int) bool {
		return buildinfo.CompareSemver(matched[i].Version, matched[j].Version) > 0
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
	return mergeReleaseChangelogs(shown, total), shown, total
}

type changelogSection struct {
	title string
	items []string
}

func mergeReleaseChangelogs(entries []ReleaseNoteEntry, total int) string {
	newest := "v" + entries[0].Version
	oldest := "v" + entries[len(entries)-1].Version

	var header string
	if total > len(entries) {
		header = fmt.Sprintf("%d releases · the newest %d shown, %s – %s", total, len(entries), oldest, newest)
	} else {
		header = fmt.Sprintf("%d releases · %s – %s", total, oldest, newest)
	}

	var sections []*changelogSection
	sectionIndex := make(map[string]int)
	appendSectionItem := func(title, item string) {
		canonical := canonicalSectionTitle(title)
		key := strings.ToLower(canonical)
		idx, ok := sectionIndex[key]
		if !ok {
			idx = len(sections)
			sectionIndex[key] = idx
			sections = append(sections, &changelogSection{title: canonical})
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
	sort.SliceStable(sections, func(i, j int) bool {
		ri := slices.Index(sectionOrder, strings.ToLower(sections[i].title))
		rj := slices.Index(sectionOrder, strings.ToLower(sections[j].title))
		if ri < 0 {
			ri = len(sectionOrder)
		}
		if rj < 0 {
			rj = len(sectionOrder)
		}
		return ri < rj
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

func canonicalSectionTitle(raw string) string {
	trimmed := strings.TrimSpace(raw)
	switch strings.ToLower(trimmed) {
	case "feature", "features", "new features", "highlights", "新功能":
		return "Features"
	case "improvement", "improvements", "enhancements", "优化", "改进":
		return "Improvements"
	case "fix", "fixes", "bug fix", "bug fixes", "bugfixes", "错误修复", "问题修复":
		return "Fixes"
	case "", "what's changed", "changes", "变更":
		return "What's Changed"
	default:
		return trimmed
	}
}

func collectBulletsBySection(notes, verTag string, emit func(section, item string)) bool {
	currentSection := "What's Changed"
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
			currentSection = strings.TrimSpace(m[2])
			continue
		}
		if m := reUnorderedBullet.FindStringSubmatch(rawLine); m != nil {
			item := strings.TrimSpace(m[1])
			if item == "" {
				continue
			}
			if !reTrailingVersion.MatchString(item) {
				item = item + " " + verTag
			}
			emit(currentSection, item)
			collected++
			continue
		}
		// Non-bullet prose/table content falls back to per-version rendering.
		return false
	}

	return collected > 0
}
