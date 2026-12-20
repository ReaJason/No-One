package tlsfp

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"net/http"
	"strings"
)

var (
	uaDesktopFamilies = []string{"chrome", "edge", "firefox", "safari"}

	uaChromeOS = []string{
		"Windows NT 10.0; Win64; x64",
		"Macintosh; Intel Mac OS X 10_15_7",
		"Macintosh; Intel Mac OS X 14_7_1",
		"Macintosh; Intel Mac OS X 15_2",
		"X11; Linux x86_64",
	}
	uaEdgeOS = []string{
		"Windows NT 10.0; Win64; x64",
		"Macintosh; Intel Mac OS X 10_15_7",
	}
	uaFirefoxOS = []string{
		"Windows NT 10.0; Win64; x64",
		"Macintosh; Intel Mac OS X 10.15",
		"Macintosh; Intel Mac OS X 14.7",
		"X11; Ubuntu; Linux x86_64",
		"X11; Linux x86_64",
	}
	uaSafariOS = []string{
		"Macintosh; Intel Mac OS X 10_15_7",
		"Macintosh; Intel Mac OS X 14_7_1",
		"Macintosh; Intel Mac OS X 15_1_1",
	}
	uaSafariVersions = []string{
		"17.5", "17.6", "18.0", "18.1", "18.2", "18.3",
	}
	uaIOSVersions = []string{
		"17_5", "17_6", "17_7", "18_0", "18_1", "18_2",
	}
	uaAndroidVersions = []string{
		"13", "14", "15",
	}
	uaAndroidDevices = []string{
		"Pixel 8", "Pixel 8 Pro", "Pixel 9", "SM-S921B", "SM-S918B", "23127PN0CC",
	}
)

func randPick(items []string) string {
	if len(items) == 0 {
		return ""
	}
	n, err := rand.Int(rand.Reader, big.NewInt(int64(len(items))))
	if err != nil {
		return items[0]
	}
	return items[int(n.Int64())]
}

func randRange(minVal, maxVal int) int {
	if maxVal <= minVal {
		return minVal
	}
	span := int64(maxVal - minVal + 1)
	n, err := rand.Int(rand.Reader, big.NewInt(span))
	if err != nil {
		return minVal
	}
	return minVal + int(n.Int64())
}

// RandomUserAgent returns a cryptographically randomized mainstream browser User-Agent string
// matching the requested browser family ("chrome", "edge", "firefox", "safari", "ios", "android").
// Unknown/random/custom families pick uniformly among desktop browsers. Never returns Go-http-client.
func RandomUserAgent(family string) string {
	fam := strings.ToLower(strings.TrimSpace(family))
	switch fam {
	case "chrome", "edge", "firefox", "safari", "ios", "android":
	default:
		fam = randPick(uaDesktopFamilies)
	}

	switch fam {
	case "chrome":
		osPart := randPick(uaChromeOS)
		major := randRange(128, 134)
		return fmt.Sprintf("Mozilla/5.0 (%s) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/%d.0.0.0 Safari/537.36", osPart, major)
	case "edge":
		osPart := randPick(uaEdgeOS)
		major := randRange(129, 134)
		return fmt.Sprintf("Mozilla/5.0 (%s) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/%d.0.0.0 Safari/537.36 Edg/%d.0.0.0", osPart, major, major)
	case "firefox":
		osPart := randPick(uaFirefoxOS)
		major := randRange(130, 135)
		return fmt.Sprintf("Mozilla/5.0 (%s; rv:%d.0) Gecko/20100101 Firefox/%d.0", osPart, major, major)
	case "safari":
		osPart := randPick(uaSafariOS)
		ver := randPick(uaSafariVersions)
		return fmt.Sprintf("Mozilla/5.0 (%s) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/%s Safari/605.1.15", osPart, ver)
	case "ios":
		ver := randPick(uaIOSVersions)
		dotted := strings.ReplaceAll(ver, "_", ".")
		return fmt.Sprintf("Mozilla/5.0 (iPhone; CPU iPhone OS %s like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/%s Mobile/15E148 Safari/604.1", ver, dotted)
	case "android":
		androidVer := randPick(uaAndroidVersions)
		device := randPick(uaAndroidDevices)
		major := randRange(129, 134)
		return fmt.Sprintf("Mozilla/5.0 (Linux; Android %s; %s) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/%d.0.0.0 Mobile Safari/537.36", androidVer, device, major)
	default:
		return "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/133.0.0.0 Safari/537.36"
	}
}

// HasExplicitUserAgent reports whether hdrs already contains a non-empty User-Agent header.
func HasExplicitUserAgent(hdrs http.Header) bool {
	if hdrs == nil {
		return false
	}
	return strings.TrimSpace(hdrs.Get("User-Agent")) != ""
}

// EnsureRequestUserAgent populates a randomized browser User-Agent when hdrs has none.
// Explicit user-supplied User-Agent values are always preserved verbatim.
func EnsureRequestUserAgent(hdrs http.Header, family string) {
	if hdrs == nil || HasExplicitUserAgent(hdrs) {
		return
	}
	hdrs.Set("User-Agent", RandomUserAgent(family))
}
