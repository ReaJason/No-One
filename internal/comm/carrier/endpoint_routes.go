package carrier

import (
	"context"
	"crypto/rand"
	"errors"
	"hash/fnv"
	"math/big"
	"net/url"
	"strings"
	"sync/atomic"
)

// Request classes select which configured URL pool serves an outbound call.
const (
	RequestClassOperation = "operation"
	RequestClassUpload    = "upload"
)

// RouteStrategy values mirror store.SiteConnectionPreferences.Strategy.
const (
	RouteStrategyRandom     = "random"
	RouteStrategyRoundRobin = "round_robin"
)

type requestClassContextKey struct{}
type routeAffinityContextKey struct{}

// WithRequestClass marks ctx so carriers route the request to the class pool.
func WithRequestClass(ctx context.Context, class string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, requestClassContextKey{}, class)
}

// RequestClassFromContext returns the request class, defaulting to operation.
func RequestClassFromContext(ctx context.Context) string {
	if ctx == nil {
		return RequestClassOperation
	}
	if class, ok := ctx.Value(requestClassContextKey{}).(string); ok && strings.TrimSpace(class) != "" {
		return class
	}
	return RequestClassOperation
}

// WithRouteAffinityKey binds ctx to a stable key (such as an upload_id) so
// Pick deterministically routes all chunks of a session to the same pool URL.
func WithRouteAffinityKey(ctx context.Context, key string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, routeAffinityContextKey{}, strings.TrimSpace(key))
}

// RouteAffinityKeyFromContext returns the route affinity key, or empty if unset.
func RouteAffinityKeyFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if key, ok := ctx.Value(routeAffinityContextKey{}).(string); ok {
		return strings.TrimSpace(key)
	}
	return ""
}

// EndpointRouteSelector picks a URL from the operation or upload pool for each
// request. Empty operation URLs fall back to the base endpoint and empty upload
// URLs fall back to the operation pool.
type EndpointRouteSelector struct {
	operation []string
	upload    []string
	strategy  string
	counter   atomic.Uint64
}

// NewEndpointRouteSelector validates and normalizes the configured pools.
func NewEndpointRouteSelector(baseEndpoint string, operationURLs, uploadURLs []string, strategy string) (*EndpointRouteSelector, error) {
	baseFamily := routeSchemeFamily(baseEndpoint)
	operation := cleanRouteURLs(operationURLs, baseFamily)
	if len(operation) == 0 {
		if trimmed := strings.TrimSpace(baseEndpoint); trimmed != "" {
			operation = []string{trimmed}
		}
	}
	if len(operation) == 0 {
		return nil, errors.New("endpoint routes: no operation URL is configured")
	}
	upload := cleanRouteURLs(uploadURLs, baseFamily)
	if len(upload) == 0 {
		upload = append([]string(nil), operation...)
	}
	switch strings.ToLower(strings.TrimSpace(strategy)) {
	case RouteStrategyRoundRobin:
		strategy = RouteStrategyRoundRobin
	default:
		strategy = RouteStrategyRandom
	}
	return &EndpointRouteSelector{operation: operation, upload: upload, strategy: strategy}, nil
}

func routeSchemeFamily(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	switch strings.ToLower(parsed.Scheme) {
	case "http", "https":
		return "http"
	case "ws", "wss":
		return "ws"
	case "dubbo":
		return "dubbo"
	default:
		return ""
	}
}

func cleanRouteURLs(urls []string, baseFamily string) []string {
	out := make([]string, 0, len(urls))
	for _, raw := range urls {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if baseFamily != "" && routeSchemeFamily(trimmed) != baseFamily {
			continue
		}
		out = append(out, trimmed)
	}
	return out
}

// Pool returns a copy of the URL pool used for the context's request class.
func (s *EndpointRouteSelector) Pool(ctx context.Context) []string {
	if s == nil {
		return nil
	}
	pool := s.operation
	if RequestClassFromContext(ctx) == RequestClassUpload {
		pool = s.upload
	}
	return append([]string(nil), pool...)
}

// Pick returns the URL for one request. Round-robin increments an atomic
// counter; the default uses crypto/rand so sequence and count are not stable.
func (s *EndpointRouteSelector) Pick(ctx context.Context) string {
	if s == nil {
		return ""
	}
	pool := s.operation
	if RequestClassFromContext(ctx) == RequestClassUpload {
		pool = s.upload
	}
	if len(pool) == 0 {
		return ""
	}
	if len(pool) == 1 {
		return pool[0]
	}
	if key := RouteAffinityKeyFromContext(ctx); key != "" {
		h := fnv.New64a()
		_, _ = h.Write([]byte(key))
		return pool[h.Sum64()%uint64(len(pool))]
	}
	if s.strategy == RouteStrategyRoundRobin {
		index := s.counter.Add(1) - 1
		return pool[index%uint64(len(pool))]
	}
	n, err := rand.Int(rand.Reader, big.NewInt(int64(len(pool))))
	if err != nil {
		index := s.counter.Add(1) - 1
		return pool[index%uint64(len(pool))]
	}
	return pool[n.Int64()]
}

// HasClassifiedUpload reports whether upload traffic uses a distinct pool.
func (s *EndpointRouteSelector) HasClassifiedUpload() bool {
	if s == nil || len(s.operation) == 0 || len(s.upload) == 0 {
		return false
	}
	if len(s.operation) != len(s.upload) {
		return true
	}
	for i := range s.operation {
		if s.operation[i] != s.upload[i] {
			return true
		}
	}
	return false
}
