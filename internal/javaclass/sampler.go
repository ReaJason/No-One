package javaclass

import (
	"crypto/rand"
	_ "embed"
	"fmt"
	"math/big"
	"regexp"
	"strings"
	"sync"
	"unicode"
)

//go:embed naming/package-words.txt
var packageWordsRaw string

//go:embed naming/class-prefixes.txt
var classPrefixesRaw string

//go:embed naming/class-middles.txt
var classMiddlesRaw string

const (
	maxSampleAttempts   = 128
	maxSimpleNameLength = 64
	genericDomain       = "generic"
)

var (
	reSuffix = regexp.MustCompile(`^[A-Z][A-Za-z0-9]*$`)
	reDomain = regexp.MustCompile(`^[a-z][a-z0-9]*$`)

	packagePrefixes = []string{
		"org.springframework.foundation.support",
		"org.apache.platform.runtime",
		"org.apache.commons.foundation.internal",
		"com.fasterxml.jackson.runtime.support",
		"com.google.gson.platform.internal",
		"ch.qos.logback.foundation.runtime",
		"org.slf4j.utils",
	}

	javaKeywords = map[string]struct{}{
		"abstract": {}, "assert": {}, "boolean": {}, "break": {}, "byte": {},
		"case": {}, "catch": {}, "char": {}, "class": {}, "const": {},
		"continue": {}, "default": {}, "do": {}, "double": {}, "else": {},
		"enum": {}, "extends": {}, "final": {}, "finally": {}, "float": {},
		"for": {}, "goto": {}, "if": {}, "implements": {}, "import": {},
		"instanceof": {}, "int": {}, "interface": {}, "long": {}, "native": {},
		"new": {}, "package": {}, "private": {}, "protected": {}, "public": {},
		"return": {}, "short": {}, "static": {}, "strictfp": {}, "super": {},
		"switch": {}, "synchronized": {}, "this": {}, "throw": {}, "throws": {},
		"transient": {}, "try": {}, "void": {}, "volatile": {}, "while": {},
	}
)

type SampledName struct {
	Domain         string
	PackageSegment string
	SimpleName     string
}

func (s SampledName) ClassName() string {
	return s.PackageSegment + "." + s.SimpleName
}

type samplerData struct {
	domains        []string
	packageWords   map[string][]string
	prefixPools    map[string][]string
	middlePools    map[string][]string
	minAffixLength int
	initErr        error
}

var (
	samplerOnce sync.Once
	sampler     samplerData
)

func loadSampler() (*samplerData, error) {
	samplerOnce.Do(func() {
		sampler = initSamplerData()
	})
	if sampler.initErr != nil {
		return nil, sampler.initErr
	}
	return &sampler, nil
}

func initSamplerData() samplerData {
	pkgDomains, pkgMap, err := parseDomainWords(packageWordsRaw, "package-words.txt")
	if err != nil {
		return samplerData{initErr: err}
	}
	_, prefixMap, err := parseDomainWords(classPrefixesRaw, "class-prefixes.txt")
	if err != nil {
		return samplerData{initErr: err}
	}
	_, middleMap, err := parseDomainWords(classMiddlesRaw, "class-middles.txt")
	if err != nil {
		return samplerData{initErr: err}
	}
	if !sameDomainKeys(pkgMap, prefixMap) || !sameDomainKeys(pkgMap, middleMap) {
		return samplerData{initErr: fmt.Errorf("javaclass: name resources use different semantic domains")}
	}

	prefixPools := buildPools(prefixMap)
	middlePools := buildPools(middleMap)
	minAffix := minWordLen(prefixMap) + minWordLen(middleMap)

	return samplerData{
		domains:        pkgDomains,
		packageWords:   pkgMap,
		prefixPools:    prefixPools,
		middlePools:    middlePools,
		minAffixLength: minAffix,
	}
}

func parseDomainWords(raw, source string) ([]string, map[string][]string, error) {
	var order []string
	seen := make(map[string]map[string]struct{})
	out := make(map[string][]string)

	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		colon := strings.IndexByte(trimmed, ':')
		if colon < 0 {
			return nil, nil, fmt.Errorf("javaclass: missing ':' in %s line %q", source, trimmed)
		}
		domain := strings.TrimSpace(trimmed[:colon])
		if !reDomain.MatchString(domain) {
			return nil, nil, fmt.Errorf("javaclass: invalid domain %q in %s", domain, source)
		}
		if _, ok := seen[domain]; !ok {
			order = append(order, domain)
			seen[domain] = make(map[string]struct{})
		}
		for _, part := range strings.Split(trimmed[colon+1:], ",") {
			word := strings.TrimSpace(part)
			if word == "" {
				continue
			}
			if _, dup := seen[domain][word]; dup {
				continue
			}
			seen[domain][word] = struct{}{}
			out[domain] = append(out[domain], word)
		}
	}
	if len(order) == 0 {
		return nil, nil, fmt.Errorf("javaclass: empty name resource %s", source)
	}
	return order, out, nil
}

func sameDomainKeys(a, b map[string][]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if _, ok := b[k]; !ok {
			return false
		}
	}
	return true
}

func buildPools(source map[string][]string) map[string][]string {
	generic := source[genericDomain]
	pools := make(map[string][]string, len(source))
	for domain, words := range source {
		if len(generic) == 0 || domain == genericDomain {
			pools[domain] = words
			continue
		}
		merged := make([]string, 0, len(words)+len(generic))
		merged = append(merged, words...)
		merged = append(merged, generic...)
		pools[domain] = merged
	}
	return pools
}

func minWordLen(m map[string][]string) int {
	min := -1
	for _, words := range m {
		for _, w := range words {
			if min < 0 || len(w) < min {
				min = len(w)
			}
		}
	}
	if min < 0 {
		return 0
	}
	return min
}

func validateSuffix(suffix string, minAffix int) error {
	if !reSuffix.MatchString(suffix) {
		return fmt.Errorf("javaclass: suffix is not a valid class name suffix: %q", suffix)
	}
	maxSuffix := maxSimpleNameLength - minAffix
	if len(suffix) > maxSuffix {
		return fmt.Errorf("javaclass: suffix is too long (max %d): %q", maxSuffix, suffix)
	}
	return nil
}

func isJavaIdentifier(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if i == 0 {
			if !unicode.IsLetter(r) && r != '_' && r != '$' {
				return false
			}
		} else {
			if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != '$' {
				return false
			}
		}
	}
	return true
}

func isJavaKeyword(s string) bool {
	_, ok := javaKeywords[s]
	return ok
}

func isAcceptable(pkgWord, prefix, middle, suffix string) bool {
	if !isJavaIdentifier(pkgWord) || !isJavaIdentifier(prefix) || !isJavaIdentifier(middle) {
		return false
	}
	if isJavaKeyword(pkgWord) || isJavaKeyword(prefix) || isJavaKeyword(middle) {
		return false
	}
	if strings.EqualFold(prefix, middle) || strings.EqualFold(prefix, suffix) || strings.EqualFold(middle, suffix) {
		return false
	}
	if strings.HasPrefix(suffix, prefix) || strings.HasSuffix(suffix, prefix) ||
		strings.HasPrefix(suffix, middle) || strings.HasSuffix(suffix, middle) {
		return false
	}
	return len(prefix)+len(middle)+len(suffix) <= maxSimpleNameLength
}

func pickRandom(items []string) (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(int64(len(items))))
	if err != nil {
		return "", err
	}
	return items[n.Int64()], nil
}

func Sample(suffix string) (SampledName, error) {
	data, err := loadSampler()
	if err != nil {
		return SampledName{}, err
	}
	if err := validateSuffix(suffix, data.minAffixLength); err != nil {
		return SampledName{}, err
	}
	for range maxSampleAttempts {
		domain, err := pickRandom(data.domains)
		if err != nil {
			return SampledName{}, err
		}
		pkgWord, err := pickRandom(data.packageWords[domain])
		if err != nil {
			return SampledName{}, err
		}
		prefix, err := pickRandom(data.prefixPools[domain])
		if err != nil {
			return SampledName{}, err
		}
		middle, err := pickRandom(data.middlePools[domain])
		if err != nil {
			return SampledName{}, err
		}
		if isAcceptable(pkgWord, prefix, middle, suffix) {
			return SampledName{
				Domain:         domain,
				PackageSegment: pkgWord,
				SimpleName:     prefix + middle + suffix,
			}, nil
		}
	}
	for _, domain := range data.domains {
		for _, pkgWord := range data.packageWords[domain] {
			for _, prefix := range data.prefixPools[domain] {
				for _, middle := range data.middlePools[domain] {
					if isAcceptable(pkgWord, prefix, middle, suffix) {
						return SampledName{
							Domain:         domain,
							PackageSegment: pkgWord,
							SimpleName:     prefix + middle + suffix,
						}, nil
					}
				}
			}
		}
	}
	return SampledName{}, fmt.Errorf("javaclass: no valid class name combination for suffix %q", suffix)
}

func SampleClassName(suffix string) (string, error) {
	sampled, err := Sample(suffix)
	if err != nil {
		return "", err
	}
	prefix, err := pickRandom(packagePrefixes)
	if err != nil {
		return "", err
	}
	return prefix + "." + sampled.PackageSegment + "." + sampled.SimpleName, nil
}
