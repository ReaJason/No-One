package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"noone/internal/buildinfo"
)

const (
	maxMetadataBytes  = 4 << 20
	metadataTimeout   = 30 * time.Second
	downloadHdrWait   = 60 * time.Second
	updateUserAgent   = "NoOne-Updater"
	checksumAssetName = "SHA256SUMS.txt"
	sigAssetName      = "SHA256SUMS.txt.sig"
)

type ChannelManifest struct {
	Channel     string `json:"channel"`
	Version     string `json:"version"`
	Tag         string `json:"tag"`
	Prerelease  bool   `json:"prerelease"`
	PublishedAt string `json:"published_at,omitempty"`
	URL         string `json:"url,omitempty"`
}

type CheckResult struct {
	CheckedAt        string `json:"checked_at"`
	Channel          string `json:"channel"`
	CurrentVersion   string `json:"current_version"`
	LatestVersion    string `json:"latest_version,omitempty"`
	LatestTag        string `json:"latest_tag,omitempty"`
	Prerelease       bool   `json:"prerelease"`
	UpdateAvailable  bool   `json:"update_available"`
	ReleaseURL       string `json:"release_url,omitempty"`
	PublishedAt      string `json:"published_at,omitempty"`
	Notes            string `json:"notes,omitempty"`
	AssetName        string `json:"asset_name,omitempty"`
	AssetURL         string `json:"asset_url,omitempty"`
	AssetSHA256      string `json:"asset_sha256,omitempty"`
	SignatureChecked bool   `json:"signature_checked"`
	Signed           bool   `json:"signed"`
	NoRelease        bool   `json:"no_release,omitempty"`
}

type githubRelease struct {
	TagName     string        `json:"tag_name"`
	Name        string        `json:"name"`
	Body        string        `json:"body"`
	HTMLURL     string        `json:"html_url"`
	Draft       bool          `json:"draft"`
	Prerelease  bool          `json:"prerelease"`
	PublishedAt string        `json:"published_at"`
	Assets      []githubAsset `json:"assets"`
}

type githubAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Size               int64  `json:"size"`
}

func ValidateProxyURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("invalid proxy URL %q", trimmed)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "socks5", "socks5h":
		return trimmed, nil
	default:
		return "", fmt.Errorf("unsupported proxy scheme %q (expected http, https, socks5, or socks5h)", u.Scheme)
	}
}

func newHTTPClient(proxyURL string, totalTimeout time.Duration) (*http.Client, error) {
	base, ok := http.DefaultTransport.(*http.Transport)
	var tr *http.Transport
	if ok {
		tr = base.Clone()
	} else {
		tr = &http.Transport{}
	}
	tr.ResponseHeaderTimeout = downloadHdrWait
	if trimmed := strings.TrimSpace(proxyURL); trimmed != "" {
		u, err := url.Parse(trimmed)
		if err != nil {
			return nil, fmt.Errorf("parse update proxy URL: %w", err)
		}
		tr.Proxy = http.ProxyURL(u)
	} else {
		tr.Proxy = http.ProxyFromEnvironment
	}
	return &http.Client{
		Timeout:   totalTimeout,
		Transport: tr,
	}, nil
}

func fetchBytes(ctx context.Context, client *http.Client, targetURL, accept string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, http.NoBody)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("User-Agent", updateUserAgent)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	data, readErr := io.ReadAll(io.LimitReader(resp.Body, maxMetadataBytes+1))
	if readErr != nil {
		return nil, resp.StatusCode, readErr
	}
	if len(data) > maxMetadataBytes {
		return nil, resp.StatusCode, fmt.Errorf("response from %s exceeds %d bytes", targetURL, maxMetadataBytes)
	}
	return data, resp.StatusCode, nil
}

type CheckOptions struct {
	CurrentVersion string
	Channel        string
	ProxyURL       string
	Target         InstallTarget
	FeedOverride   string
	PublicKey      string
	Repo           string
}

func Check(ctx context.Context, opts CheckOptions) (*CheckResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	channel := NormalizeChannel(opts.Channel, opts.CurrentVersion)
	client, err := newHTTPClient(opts.ProxyURL, metadataTimeout)
	if err != nil {
		return nil, err
	}
	repo := strings.TrimSpace(opts.Repo)
	if repo == "" {
		repo = EffectiveRepo()
	}
	feedOverride := strings.TrimRight(strings.TrimSpace(opts.FeedOverride), "/")
	if feedOverride == "" {
		feedOverride = EffectiveFeedOverride()
	}
	pubKey := strings.TrimSpace(opts.PublicKey)
	if pubKey == "" {
		pubKey = EffectivePublicKey()
	}

	var manifest *ChannelManifest
	var relMeta *githubRelease

	if feedOverride != "" {
		manifest, relMeta, err = resolveFromCustomFeed(ctx, client, feedOverride, channel)
	} else {
		manifest, relMeta, err = resolveFromGitHub(ctx, client, repo, channel)
	}
	if err != nil {
		if errors.Is(err, errNoMatchingRelease) {
			return &CheckResult{
				CheckedAt:      time.Now().UTC().Format(time.RFC3339),
				Channel:        channel,
				CurrentVersion: buildinfo.NormalizeVersion(opts.CurrentVersion),
				NoRelease:      true,
			}, nil
		}
		return nil, err
	}

	version := buildinfo.NormalizeVersion(manifest.Version)
	tag := strings.TrimSpace(manifest.Tag)
	if tag == "" {
		tag = "v" + version
	}

	downloadBase := fmt.Sprintf("https://github.com/%s/releases/download/%s", repo, tag)
	if feedOverride != "" {
		downloadBase = fmt.Sprintf("%s/download/%s", feedOverride, tag)
	}

	sumsURL := downloadBase + "/" + checksumAssetName
	sumsBytes, status, err := fetchBytes(ctx, client, sumsURL, "")
	if err != nil {
		return nil, fmt.Errorf("fetch %s: %w", checksumAssetName, err)
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("fetch %s: HTTP %d", checksumAssetName, status)
	}

	sigURL := downloadBase + "/" + sigAssetName
	sigBytes, sigStatus, sigErr := fetchBytes(ctx, client, sigURL, "")
	var (
		sums             map[string]string
		signed           bool
		signatureChecked bool
	)
	if pubKey != "" {
		signatureChecked = true
		if sigErr != nil {
			return nil, fmt.Errorf("%w: fetch %s: %w", ErrSignatureVerification, sigAssetName, sigErr)
		}
		if sigStatus != http.StatusOK {
			return nil, fmt.Errorf("%w: missing %s (HTTP %d)", ErrSignatureVerification, sigAssetName, sigStatus)
		}
		sums, err = VerifySignedChecksums(version, string(sumsBytes), string(sigBytes), pubKey)
		if err != nil {
			return nil, err
		}
		signed = true
	} else {
		sums, err = ParseChecksums(string(sumsBytes))
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", checksumAssetName, err)
		}
		signed = sigErr == nil && sigStatus == http.StatusOK && strings.TrimSpace(string(sigBytes)) != ""
	}

	assetName := opts.Target.ExpectedAssetName(version)
	assetSHA := sums[assetName]
	assetURL := ""
	if assetSHA != "" {
		assetURL = downloadBase + "/" + assetName
	}

	releaseURL := strings.TrimSpace(manifest.URL)
	notes := ""
	publishedAt := strings.TrimSpace(manifest.PublishedAt)
	if relMeta != nil {
		if relMeta.HTMLURL != "" {
			releaseURL = relMeta.HTMLURL
		}
		notes = strings.TrimSpace(relMeta.Body)
		if relMeta.PublishedAt != "" {
			publishedAt = relMeta.PublishedAt
		}
	}
	if releaseURL == "" && feedOverride == "" {
		releaseURL = fmt.Sprintf("https://github.com/%s/releases/tag/%s", repo, tag)
	}

	curNorm := buildinfo.NormalizeVersion(opts.CurrentVersion)
	updateAvailable := true
	if buildinfo.IsReleased(curNorm) {
		updateAvailable = buildinfo.CompareSemver(version, curNorm) > 0
	}

	return &CheckResult{
		CheckedAt:        time.Now().UTC().Format(time.RFC3339),
		Channel:          channel,
		CurrentVersion:   curNorm,
		LatestVersion:    version,
		LatestTag:        tag,
		Prerelease:       manifest.Prerelease || buildinfo.IsPrerelease(version),
		UpdateAvailable:  updateAvailable,
		ReleaseURL:       releaseURL,
		PublishedAt:      publishedAt,
		Notes:            notes,
		AssetName:        assetName,
		AssetURL:         assetURL,
		AssetSHA256:      assetSHA,
		SignatureChecked: signatureChecked,
		Signed:           signed,
	}, nil
}

var errNoMatchingRelease = errors.New("no matching release found")

func resolveFromCustomFeed(ctx context.Context, client *http.Client, feedBase, channel string) (*ChannelManifest, *githubRelease, error) {
	chURL := fmt.Sprintf("%s/channels/%s.json", feedBase, channel)
	data, status, err := fetchBytes(ctx, client, chURL, "application/json")
	if err != nil {
		return nil, nil, fmt.Errorf("fetch channel manifest: %w", err)
	}
	if status == http.StatusNotFound {
		return nil, nil, errNoMatchingRelease
	}
	if status != http.StatusOK {
		return nil, nil, fmt.Errorf("fetch channel manifest: HTTP %d", status)
	}
	var mf ChannelManifest
	if err := json.Unmarshal(data, &mf); err != nil {
		return nil, nil, fmt.Errorf("decode channel manifest: %w", err)
	}
	if !buildinfo.IsReleased(mf.Version) {
		return nil, nil, errNoMatchingRelease
	}
	if mf.Tag == "" {
		mf.Tag = "v" + buildinfo.NormalizeVersion(mf.Version)
	}
	var relMeta *githubRelease
	relURL := fmt.Sprintf("%s/releases/%s.json", feedBase, mf.Tag)
	if rData, rStatus, rErr := fetchBytes(ctx, client, relURL, "application/json"); rErr == nil && rStatus == http.StatusOK {
		var parsed githubRelease
		if json.Unmarshal(rData, &parsed) == nil {
			relMeta = &parsed
		}
	}
	return &mf, relMeta, nil
}

func resolveFromGitHub(ctx context.Context, client *http.Client, repo, channel string) (*ChannelManifest, *githubRelease, error) {
	chURL := fmt.Sprintf("https://raw.githubusercontent.com/%s/channels/%s.json", repo, channel)
	if data, status, err := fetchBytes(ctx, client, chURL, "application/json"); err == nil && status == http.StatusOK {
		var mf ChannelManifest
		if json.Unmarshal(data, &mf) == nil && buildinfo.IsReleased(mf.Version) {
			if mf.Tag == "" {
				mf.Tag = "v" + buildinfo.NormalizeVersion(mf.Version)
			}
			var relMeta *githubRelease
			apiURL := fmt.Sprintf("https://api.github.com/repos/%s/releases/tags/%s", repo, mf.Tag)
			if rData, rStatus, rErr := fetchBytes(ctx, client, apiURL, "application/vnd.github+json"); rErr == nil && rStatus == http.StatusOK {
				var parsed githubRelease
				if json.Unmarshal(rData, &parsed) == nil {
					relMeta = &parsed
				}
			}
			return &mf, relMeta, nil
		}
	}

	// Fallback to GitHub Releases API listing when the channels branch is not yet created or unreachable.
	listURL := fmt.Sprintf("https://api.github.com/repos/%s/releases?per_page=30", repo)
	data, status, err := fetchBytes(ctx, client, listURL, "application/vnd.github+json")
	if err != nil {
		return nil, nil, fmt.Errorf("fetch GitHub releases: %w", err)
	}
	if status == http.StatusNotFound {
		return nil, nil, errNoMatchingRelease
	}
	if status != http.StatusOK {
		return nil, nil, fmt.Errorf("fetch GitHub releases: HTTP %d", status)
	}
	var releases []githubRelease
	if err := json.Unmarshal(data, &releases); err != nil {
		return nil, nil, fmt.Errorf("decode GitHub releases: %w", err)
	}

	var best *githubRelease
	for i := range releases {
		r := &releases[i]
		if r.Draft || !buildinfo.IsReleased(r.TagName) {
			continue
		}
		isPre := r.Prerelease || buildinfo.IsPrerelease(r.TagName)
		if channel == ChannelStable && isPre {
			continue
		}
		if best == nil || buildinfo.CompareSemver(r.TagName, best.TagName) > 0 {
			best = r
		}
	}
	if best == nil {
		return nil, nil, errNoMatchingRelease
	}
	ver := buildinfo.NormalizeVersion(best.TagName)
	return &ChannelManifest{
		Channel:     channel,
		Version:     ver,
		Tag:         best.TagName,
		Prerelease:  best.Prerelease || buildinfo.IsPrerelease(ver),
		PublishedAt: best.PublishedAt,
		URL:         best.HTMLURL,
	}, best, nil
}
