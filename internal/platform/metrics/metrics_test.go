package metrics_test

import (
	"strings"
	"testing"

	"github.com/schedora/schedora/internal/platform/metrics"
)

func TestRegistry_WritesPrometheusTextFormat(t *testing.T) {
	t.Parallel()
	r := metrics.NewRegistry()
	c := r.NewCounterVec("test_total", "A counter.", "code")
	h := r.NewHistogramVec("test_seconds", "A histogram.", []float64{0.1, 1}, "route")
	g := r.NewGauge("test_lag", "A gauge.")
	c.Inc("40P01")
	c.Add(2, "40P01")
	c.Inc(`we"ird`)
	h.Observe(0.05, "/a")
	h.Observe(0.5, "/a")
	h.Observe(3, "/a")
	g.Set(1.5)

	var b strings.Builder
	r.Render(&b)
	want := `# HELP test_total A counter.
# TYPE test_total counter
test_total{code="40P01"} 3
test_total{code="we\"ird"} 1
# HELP test_seconds A histogram.
# TYPE test_seconds histogram
test_seconds_bucket{route="/a",le="0.1"} 1
test_seconds_bucket{route="/a",le="1"} 2
test_seconds_bucket{route="/a",le="+Inf"} 3
test_seconds_sum{route="/a"} 3.55
test_seconds_count{route="/a"} 3
# HELP test_lag A gauge.
# TYPE test_lag gauge
test_lag 1.5
`
	if b.String() != want {
		t.Fatalf("got:\n%s\nwant:\n%s", b.String(), want)
	}
}

func TestNilMetricsAreNoOps(t *testing.T) {
	t.Parallel()
	app := metrics.OrNoop(nil)
	app.DBRetries.Inc("40P01")
	app.HTTPRequestDuration.Observe(1, "GET", "/", "200")
	app.OutboxLagSeconds.Set(1)
	var c *metrics.CounterVec
	var h *metrics.HistogramVec
	var g *metrics.Gauge
	c.Inc("x")
	h.Observe(1, "x")
	g.Set(1)
}
