package traffic

import (
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
)

const (
	DefaultRandomAlphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	DefaultRandomNameLen  = 8
	DefaultRandomValueLen = 12
	MaxRandomPerLocation  = 8
	MaxRandomTotal        = 12
	MinRandomNameLength   = 4
	MaxRandomNameLength   = 32
	MaxRandomValueLength  = 512
	MaxRandomAlphabetLen  = 64
)

// RandomTrafficSpec injects fresh, server-ignored noise into each outbound
// request so every exchange has a different wire appearance. Names and values
// are sampled independently per request with crypto/rand.
type RandomTrafficSpec struct {
	Enabled     bool   `json:"enabled"`
	QueryParams int    `json:"query_params,omitempty"`
	Headers     int    `json:"headers,omitempty"`
	Cookies     int    `json:"cookies,omitempty"`
	NameLength  int    `json:"name_length,omitempty"`
	ValueLength int    `json:"value_length,omitempty"`
	Alphabet    string `json:"alphabet,omitempty"`
}

// Normalized fills deterministic defaults for an enabled spec and collapses
// disabled/empty specs to nil-compatible zero values.
func (s *RandomTrafficSpec) Normalized() {
	s.NormalizedForProtocol(ProtocolHTTP)
}

func (s *RandomTrafficSpec) NormalizedForProtocol(protocol string) *RandomTrafficSpec {
	if s == nil || !s.Enabled {
		return s
	}
	if s.QueryParams == 0 && s.Headers == 0 && s.Cookies == 0 {
		if protocol == ProtocolDubbo {
			s.Headers = 1
		} else {
			s.QueryParams = 1
		}
	}
	if s.NameLength == 0 {
		s.NameLength = DefaultRandomNameLen
	}
	if s.ValueLength == 0 {
		s.ValueLength = DefaultRandomValueLen
	}
	if strings.TrimSpace(s.Alphabet) == "" {
		s.Alphabet = DefaultRandomAlphabet
	}
	return s
}

func (s *RandomTrafficSpec) Validate() error {
	if s == nil || !s.Enabled {
		return nil
	}
	if s.QueryParams < 0 || s.QueryParams > MaxRandomPerLocation ||
		s.Headers < 0 || s.Headers > MaxRandomPerLocation ||
		s.Cookies < 0 || s.Cookies > MaxRandomPerLocation {
		return fmt.Errorf("random counts must be between 0 and %d", MaxRandomPerLocation)
	}
	total := s.QueryParams + s.Headers + s.Cookies
	if total < 1 || total > MaxRandomTotal {
		return fmt.Errorf("random parameter total must be between 1 and %d", MaxRandomTotal)
	}
	if s.NameLength < MinRandomNameLength || s.NameLength > MaxRandomNameLength {
		return fmt.Errorf("random name_length must be between %d and %d", MinRandomNameLength, MaxRandomNameLength)
	}
	if s.ValueLength < 1 || s.ValueLength > MaxRandomValueLength {
		return fmt.Errorf("random value_length must be between 1 and %d", MaxRandomValueLength)
	}
	alphabet := s.Alphabet
	if len(alphabet) < 2 || len(alphabet) > MaxRandomAlphabetLen {
		return fmt.Errorf("random alphabet must contain between 2 and %d characters", MaxRandomAlphabetLen)
	}
	seen := make(map[rune]struct{}, len(alphabet))
	for _, r := range alphabet {
		if !isRandomAlphabetRune(r) {
			return errors.New("random alphabet may only contain ASCII letters, digits, '-' and '_'")
		}
		if _, dup := seen[r]; dup {
			return errors.New("random alphabet must not contain duplicate characters")
		}
		seen[r] = struct{}{}
	}
	return nil
}

func isRandomAlphabetRune(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_'
}

// GeneratedNoise is the set of random query parameters, headers and cookies
// produced for one request.
type GeneratedNoise struct {
	Query   map[string]string
	Headers map[string]string
	Cookies map[string]string
}

func randomSymbols(alphabet []byte, length int) (string, error) {
	if len(alphabet) == 0 || length <= 0 {
		return "", nil
	}
	// Rejection sampling keeps the symbol distribution uniform without relying
	// on math/rand or modulo bias.
	limit := 256 - (256 % len(alphabet))
	out := make([]byte, 0, length)
	buf := make([]byte, length*2+16)
	for len(out) < length {
		if _, err := rand.Read(buf); err != nil {
			return "", fmt.Errorf("traffic random noise: %w", err)
		}
		for _, b := range buf {
			if int(b) >= limit {
				continue
			}
			out = append(out, alphabet[int(b)%len(alphabet)])
			if len(out) == length {
				break
			}
		}
	}
	return string(out), nil
}

// Generate samples fresh random parameters for one exchange.
func (s *RandomTrafficSpec) Generate() (GeneratedNoise, error) {
	if s == nil || !s.Enabled {
		return emptyGeneratedNoise(), nil
	}
	normalized := *s
	normalized.Normalized()
	if err := normalized.Validate(); err != nil {
		return emptyGeneratedNoise(), fmt.Errorf("traffic random noise: %w", err)
	}
	return normalized.generateNormalized()
}

func emptyGeneratedNoise() GeneratedNoise {
	noise := GeneratedNoise{
		Query:   map[string]string{},
		Headers: map[string]string{},
		Cookies: map[string]string{},
	}
	return noise
}

func (s *RandomTrafficSpec) generateNormalized() (GeneratedNoise, error) {
	noise := emptyGeneratedNoise()
	if s == nil || !s.Enabled {
		return noise, nil
	}
	alphabet := []byte(s.Alphabet)
	reserved := map[string]struct{}{}
	nextPair := func() (string, string, error) {
		for range 32 {
			name, err := randomSymbols(alphabet, s.NameLength)
			if err != nil {
				return "", "", err
			}
			// Header tokens are case-insensitive; reserve the lowercase form to
			// keep generated names unique across every location.
			key := strings.ToLower(name)
			if _, dup := reserved[key]; dup {
				continue
			}
			value, err := randomSymbols(alphabet, s.ValueLength)
			if err != nil {
				return "", "", err
			}
			reserved[key] = struct{}{}
			return name, value, nil
		}
		return "", "", errors.New("traffic random noise: unable to sample unique parameter name")
	}
	for location, count := range map[string]int{"query": s.QueryParams, "header": s.Headers, "cookie": s.Cookies} {
		for range count {
			name, value, err := nextPair()
			if err != nil {
				return noise, err
			}
			switch location {
			case "query":
				noise.Query[name] = value
			case "header":
				noise.Headers[name] = value
			case "cookie":
				noise.Cookies[name] = value
			}
		}
	}
	return noise, nil
}
