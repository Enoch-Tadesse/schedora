// Package metrics is a small Prometheus text-format registry built on the
// standard library: counters, histograms and gauges with labels.
package metrics

import (
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Registry holds metric families and renders them in the Prometheus text
// exposition format (version 0.0.4).
type Registry struct {
	mu       sync.Mutex
	families []family
	names    map[string]bool
}

type family interface {
	name() string
	write(w io.Writer)
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry { return &Registry{names: map[string]bool{}} }

func (r *Registry) register(f family) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.names[f.name()] {
		panic("metrics: duplicate metric " + f.name())
	}
	r.names[f.name()] = true
	r.families = append(r.families, f)
}

// Handler serves the registry at a metrics endpoint.
func (r *Registry) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		r.Render(w)
	})
}

// Render writes every family in the text format.
func (r *Registry) Render(w io.Writer) {
	r.mu.Lock()
	fams := append([]family(nil), r.families...)
	r.mu.Unlock()
	for _, f := range fams {
		f.write(w)
	}
}

type labeled struct {
	metricName string
	help       string
	labels     []string
}

func (l labeled) name() string { return l.metricName }

func (l labeled) key(values []string) string {
	if len(values) != len(l.labels) {
		panic(fmt.Sprintf("metrics: %s wants %d label values, got %d", l.metricName, len(l.labels), len(values)))
	}
	return strings.Join(values, "\xff")
}

func (l labeled) labelString(key string, extra ...string) string {
	var parts []string
	if len(l.labels) > 0 {
		vals := strings.Split(key, "\xff")
		for i, n := range l.labels {
			parts = append(parts, n+`="`+escape(vals[i])+`"`)
		}
	}
	for i := 0; i+1 < len(extra); i += 2 {
		parts = append(parts, extra[i]+`="`+escape(extra[i+1])+`"`)
	}
	if len(parts) == 0 {
		return ""
	}
	return "{" + strings.Join(parts, ",") + "}"
}

func (l labeled) header(w io.Writer, typ string) {
	_, _ = fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s %s\n", l.metricName, l.help, l.metricName, typ)
}

func escape(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, "\n", `\n`)
	return strings.ReplaceAll(s, `"`, `\"`)
}

func formatFloat(f float64) string {
	switch {
	case math.IsInf(f, 1):
		return "+Inf"
	case math.IsInf(f, -1):
		return "-Inf"
	default:
		return strconv.FormatFloat(f, 'g', -1, 64)
	}
}

// CounterVec is a counter with labels. Methods on a nil CounterVec do nothing.
type CounterVec struct {
	labeled
	mu     sync.Mutex
	values map[string]float64
}

// NewCounterVec registers a counter.
func (r *Registry) NewCounterVec(name, help string, labels ...string) *CounterVec {
	c := &CounterVec{labeled: labeled{name, help, labels}, values: map[string]float64{}}
	r.register(c)
	return c
}

// Inc adds 1 to the series with these label values.
func (c *CounterVec) Inc(labelValues ...string) { c.Add(1, labelValues...) }

// Add adds v (v >= 0) to the series with these label values.
func (c *CounterVec) Add(v float64, labelValues ...string) {
	if c == nil || v < 0 {
		return
	}
	k := c.key(labelValues)
	c.mu.Lock()
	c.values[k] += v
	c.mu.Unlock()
}

// Value returns the current value of one series.
func (c *CounterVec) Value(labelValues ...string) float64 {
	if c == nil {
		return 0
	}
	k := c.key(labelValues)
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.values[k]
}

func (c *CounterVec) write(w io.Writer) {
	c.header(w, "counter")
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, k := range sortedKeys(c.values) {
		_, _ = fmt.Fprintf(w, "%s%s %s\n", c.metricName, c.labelString(k), formatFloat(c.values[k]))
	}
}

// HistogramVec is a histogram with labels. Methods on a nil HistogramVec do nothing.
type HistogramVec struct {
	labeled
	buckets []float64
	mu      sync.Mutex
	series  map[string]*histogram
}

type histogram struct {
	counts []uint64 // per bucket, not cumulative
	count  uint64
	sum    float64
}

// DefaultBuckets suit request latencies in seconds.
var DefaultBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}

// NewHistogramVec registers a histogram with ascending upper bounds.
func (r *Registry) NewHistogramVec(name, help string, buckets []float64, labels ...string) *HistogramVec {
	b := append([]float64(nil), buckets...)
	sort.Float64s(b)
	h := &HistogramVec{labeled: labeled{name, help, labels}, buckets: b, series: map[string]*histogram{}}
	r.register(h)
	return h
}

// Observe records v in the series with these label values.
func (h *HistogramVec) Observe(v float64, labelValues ...string) {
	if h == nil {
		return
	}
	k := h.key(labelValues)
	h.mu.Lock()
	defer h.mu.Unlock()
	s, ok := h.series[k]
	if !ok {
		s = &histogram{counts: make([]uint64, len(h.buckets))}
		h.series[k] = s
	}
	for i, ub := range h.buckets {
		if v <= ub {
			s.counts[i]++
			break
		}
	}
	s.count++
	s.sum += v
}

// Count returns how many values one series has observed.
func (h *HistogramVec) Count(labelValues ...string) uint64 {
	if h == nil {
		return 0
	}
	k := h.key(labelValues)
	h.mu.Lock()
	defer h.mu.Unlock()
	if s, ok := h.series[k]; ok {
		return s.count
	}
	return 0
}

func (h *HistogramVec) write(w io.Writer) {
	h.header(w, "histogram")
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, k := range sortedKeys(h.series) {
		s := h.series[k]
		var cum uint64
		for i, ub := range h.buckets {
			cum += s.counts[i]
			_, _ = fmt.Fprintf(w, "%s_bucket%s %d\n", h.metricName, h.labelString(k, "le", formatFloat(ub)), cum)
		}
		_, _ = fmt.Fprintf(w, "%s_bucket%s %d\n", h.metricName, h.labelString(k, "le", "+Inf"), s.count)
		_, _ = fmt.Fprintf(w, "%s_sum%s %s\n", h.metricName, h.labelString(k), formatFloat(s.sum))
		_, _ = fmt.Fprintf(w, "%s_count%s %d\n", h.metricName, h.labelString(k), s.count)
	}
}

// Gauge is a single value that can go up and down. Methods on a nil Gauge do nothing.
type Gauge struct {
	labeled
	mu    sync.Mutex
	value float64
}

// NewGauge registers a gauge without labels.
func (r *Registry) NewGauge(name, help string) *Gauge {
	g := &Gauge{labeled: labeled{metricName: name, help: help}}
	r.register(g)
	return g
}

// Set replaces the gauge value.
func (g *Gauge) Set(v float64) {
	if g == nil {
		return
	}
	g.mu.Lock()
	g.value = v
	g.mu.Unlock()
}

// Value returns the gauge value.
func (g *Gauge) Value() float64 {
	if g == nil {
		return 0
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.value
}

func (g *Gauge) write(w io.Writer) {
	g.header(w, "gauge")
	_, _ = fmt.Fprintf(w, "%s %s\n", g.metricName, formatFloat(g.Value()))
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
