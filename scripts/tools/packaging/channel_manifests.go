package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"noone/internal/buildinfo"
	"noone/internal/update"
)

type rawGitHubRelease struct {
	TagName     string `json:"tag_name"`
	Draft       bool   `json:"draft"`
	Prerelease  bool   `json:"prerelease"`
	PublishedAt string `json:"published_at"`
	HTMLURL     string `json:"html_url"`
	Body        string `json:"body"`
}

type channelManifestOutput struct {
	Channel     string `json:"channel"`
	Version     string `json:"version"`
	Tag         string `json:"tag"`
	Prerelease  bool   `json:"prerelease"`
	PublishedAt string `json:"published_at"`
	URL         string `json:"url"`
	Notes       string `json:"notes"`
}

type channelNotesEntryOutput struct {
	Version     string `json:"version"`
	Tag         string `json:"tag"`
	PublishedAt string `json:"published_at"`
	URL         string `json:"url"`
	Notes       string `json:"notes"`
}

type channelNotesFeedOutput struct {
	Channel  string                    `json:"channel"`
	Releases []channelNotesEntryOutput `json:"releases"`
}

func runChannelManifests(args []string, stdout, stderr io.Writer) error {
	fs := newFlagSet("channel-manifests", stderr)
	releasesPath := fs.String("releases-json", "", "path to GitHub Releases JSON (flat array or --slurp pages)")
	outDir := fs.String("out-dir", "", "output directory for stable/preview manifests")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	if strings.TrimSpace(*releasesPath) == "" || strings.TrimSpace(*outDir) == "" {
		return fmt.Errorf("channel-manifests requires -releases-json and -out-dir")
	}

	raw, err := os.ReadFile(*releasesPath)
	if err != nil {
		return fmt.Errorf("read releases JSON: %w", err)
	}
	releases, err := decodeGitHubReleases(raw)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		return fmt.Errorf("create output directory: %w", err)
	}

	if err := writeChannelFiles(releases, update.ChannelStable, false, *outDir, stdout); err != nil {
		return err
	}
	if err := writeChannelFiles(releases, update.ChannelPreview, true, *outDir, stdout); err != nil {
		return err
	}
	return nil
}

func decodeGitHubReleases(raw []byte) ([]rawGitHubRelease, error) {
	var pages [][]rawGitHubRelease
	if err := json.Unmarshal(raw, &pages); err == nil {
		var flat []rawGitHubRelease
		for _, page := range pages {
			flat = append(flat, page...)
		}
		return flat, nil
	}

	var flat []rawGitHubRelease
	if err := json.Unmarshal(raw, &flat); err != nil {
		return nil, fmt.Errorf("decode GitHub releases JSON: %w", err)
	}
	return flat, nil
}

func writeChannelFiles(releases []rawGitHubRelease, channel string, allowPrerelease bool, outDir string, stdout io.Writer) error {
	manifestPath := filepath.Join(outDir, channel+".json")
	notesPath := filepath.Join(outDir, "notes-"+channel+".json")

	type rankedRelease struct {
		version string
		tag     string
		rel     rawGitHubRelease
	}

	var candidates []rankedRelease
	for _, rel := range releases {
		if rel.Draft {
			continue
		}
		tag := strings.TrimSpace(rel.TagName)
		if !buildinfo.IsReleased(tag) {
			continue
		}
		ver := buildinfo.NormalizeVersion(tag)
		isPre := rel.Prerelease || buildinfo.IsPrerelease(ver)
		if !allowPrerelease && isPre {
			continue
		}
		candidates = append(candidates, rankedRelease{
			version: ver,
			tag:     tag,
			rel:     rel,
		})
	}

	if len(candidates) == 0 {
		_ = os.Remove(manifestPath)
		_ = os.Remove(notesPath)
		fmt.Fprintf(stdout, "  -> %s: no matching release\n", channel)
		return nil
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		return buildinfo.CompareVersions(candidates[i].version, candidates[j].version) > 0
	})

	best := candidates[0]
	manifest := channelManifestOutput{
		Channel:     channel,
		Version:     best.version,
		Tag:         best.tag,
		Prerelease:  best.rel.Prerelease || buildinfo.IsPrerelease(best.version),
		PublishedAt: strings.TrimSpace(best.rel.PublishedAt),
		URL:         strings.TrimSpace(best.rel.HTMLURL),
		Notes:       update.ExtractChangelog(best.rel.Body),
	}

	manifestBytes, err := marshalPrettyJSON(manifest)
	if err != nil {
		return fmt.Errorf("encode %s manifest: %w", channel, err)
	}
	if err := os.WriteFile(manifestPath, manifestBytes, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", manifestPath, err)
	}

	seenVersions := make(map[string]bool)
	notesEntries := make([]channelNotesEntryOutput, 0, len(candidates))
	for _, item := range candidates {
		if seenVersions[item.version] {
			continue
		}
		cleaned := update.ExtractChangelog(item.rel.Body)
		if cleaned == "" {
			continue
		}
		seenVersions[item.version] = true
		notesEntries = append(notesEntries, channelNotesEntryOutput{
			Version:     item.version,
			Tag:         item.tag,
			PublishedAt: strings.TrimSpace(item.rel.PublishedAt),
			URL:         strings.TrimSpace(item.rel.HTMLURL),
			Notes:       cleaned,
		})
		if len(notesEntries) >= update.MaxChangelogReleases {
			break
		}
	}

	notesBytes, err := marshalPrettyJSON(channelNotesFeedOutput{
		Channel:  channel,
		Releases: notesEntries,
	})
	if err != nil {
		return fmt.Errorf("encode %s notes feed: %w", channel, err)
	}
	if err := os.WriteFile(notesPath, notesBytes, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", notesPath, err)
	}

	fmt.Fprintf(stdout, "  -> %s: %s\n", channel, best.tag)
	_, err = stdout.Write(manifestBytes)
	return err
}

func marshalPrettyJSON(v any) ([]byte, error) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}
