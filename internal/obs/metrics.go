package obs

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// latencyBuckets defines histogram upper bounds in seconds, including 0.3s (p95 target).
var latencyBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.3, 0.5, 1.0, 2.5, 5.0}

type histogram struct {
	mu      sync.Mutex
	buckets []uint64
	count   uint64
	sum     float64
}

func newHistogram() *histogram {
	return &histogram{buckets: make([]uint64, len(latencyBuckets))}
}

func (h *histogram) observe(seconds float64) {
	if seconds < 0 {
		seconds = 0
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for i, bound := range latencyBuckets {
		if seconds <= bound {
			h.buckets[i]++
		}
	}
	h.count++
	h.sum += seconds
}

func (h *histogram) writePrometheus(b *strings.Builder, name, help string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	fmt.Fprintf(b, "# HELP %s %s\n", name, help)
	fmt.Fprintf(b, "# TYPE %s histogram\n", name)
	for i, bound := range latencyBuckets {
		fmt.Fprintf(b, "%s_bucket{le=\"%g\"} %d\n", name, bound, h.buckets[i])
	}
	fmt.Fprintf(b, "%s_bucket{le=\"+Inf\"} %d\n", name, h.count)
	fmt.Fprintf(b, "%s_sum %.6f\n", name, h.sum)
	fmt.Fprintf(b, "%s_count %d\n", name, h.count)
}

// Metrics records lightweight HTTP, cache, and provider telemetry in Prometheus text format.
type Metrics struct {
	mu           sync.Mutex
	httpRequests map[string]uint64
	httpDuration *histogram

	cacheHits        atomic.Uint64
	cacheMisses      atomic.Uint64
	cacheUnavailable atomic.Uint64

	providerOK       atomic.Uint64
	providerErrors   atomic.Uint64
	providerDuration *histogram

	dataAgeNanos atomic.Int64
}

// NewMetrics returns an initialized Metrics registry.
func NewMetrics() *Metrics {
	return &Metrics{
		httpRequests:     make(map[string]uint64),
		httpDuration:     newHistogram(),
		providerDuration: newHistogram(),
	}
}

// RecordHTTP records a completed HTTP request.
func (m *Metrics) RecordHTTP(method, path string, status int, d time.Duration) {
	if m == nil {
		return
	}
	key := fmt.Sprintf("method=%q,path=%q,status=\"%d\"", method, path, status)
	m.mu.Lock()
	m.httpRequests[key]++
	m.mu.Unlock()
	m.httpDuration.observe(d.Seconds())
}

// RecordCacheEvent increments hit, miss, or unavailable cache counters.
func (m *Metrics) RecordCacheEvent(status string) {
	if m == nil {
		return
	}
	switch status {
	case "hit":
		m.cacheHits.Add(1)
	case "miss":
		m.cacheMisses.Add(1)
	default:
		m.cacheUnavailable.Add(1)
	}
}

// RecordProviderFetch records upstream fetch latency and outcome.
func (m *Metrics) RecordProviderFetch(d time.Duration, err error) {
	if m == nil {
		return
	}
	if err != nil {
		m.providerErrors.Add(1)
	} else {
		m.providerOK.Add(1)
	}
	m.providerDuration.observe(d.Seconds())
}

// RecordDataAge stores the latest observed age of fetched forecast data.
func (m *Metrics) RecordDataAge(age time.Duration) {
	if m == nil {
		return
	}
	if age < 0 {
		age = 0
	}
	m.dataAgeNanos.Store(int64(age))
}

// Render formats all collected metrics in Prometheus 0.0.4 text exposition format.
func (m *Metrics) Render() string {
	var b strings.Builder

	b.WriteString("# HELP weather_http_requests_total Total HTTP requests handled.\n")
	b.WriteString("# TYPE weather_http_requests_total counter\n")
	m.mu.Lock()
	keys := make([]string, 0, len(m.httpRequests))
	for k := range m.httpRequests {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(&b, "weather_http_requests_total{%s} %d\n", k, m.httpRequests[k])
	}
	m.mu.Unlock()

	m.httpDuration.writePrometheus(&b, "weather_http_request_duration_seconds", "HTTP request latency in seconds.")

	b.WriteString("# HELP weather_cache_events_total Redis risk cache lookups by outcome.\n")
	b.WriteString("# TYPE weather_cache_events_total counter\n")
	fmt.Fprintf(&b, "weather_cache_events_total{status=\"hit\"} %d\n", m.cacheHits.Load())
	fmt.Fprintf(&b, "weather_cache_events_total{status=\"miss\"} %d\n", m.cacheMisses.Load())
	fmt.Fprintf(&b, "weather_cache_events_total{status=\"unavailable\"} %d\n", m.cacheUnavailable.Load())

	b.WriteString("# HELP weather_provider_fetch_total Weather provider fetch attempts by outcome.\n")
	b.WriteString("# TYPE weather_provider_fetch_total counter\n")
	fmt.Fprintf(&b, "weather_provider_fetch_total{outcome=\"ok\"} %d\n", m.providerOK.Load())
	fmt.Fprintf(&b, "weather_provider_fetch_total{outcome=\"error\"} %d\n", m.providerErrors.Load())

	m.providerDuration.writePrometheus(&b, "weather_provider_fetch_duration_seconds", "Weather provider fetch latency in seconds.")

	b.WriteString("# HELP weather_forecast_data_age_seconds Age of the most recently fetched forecast.\n")
	b.WriteString("# TYPE weather_forecast_data_age_seconds gauge\n")
	fmt.Fprintf(&b, "weather_forecast_data_age_seconds %.3f\n", time.Duration(m.dataAgeNanos.Load()).Seconds())

	return b.String()
}

// Handler returns an http.Handler serving GET /metrics in Prometheus format.
func (m *Metrics) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(m.Render()))
	})
}
