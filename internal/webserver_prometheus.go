package internal

/**
 * This class handles all setup required
 * to expose Prometheus metrics
 */

import (
	"strconv"
	"time"

	"github.com/cakturk/go-netstat/netstat"
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/adaptor"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/timeforaninja/pacserver/internal/storage"
	myPrometheus "github.com/timeforaninja/pacserver/pkg/prometheus"
)

// Custom metrics for Prometheus
var (
	// Response time metrics
	// Histogram of request durations by fixed buckets.
	// Use this for fleet-wide aggregation and PromQL percentile calculations.
	responseTimeHistogram = prometheus.NewHistogram(prometheus.HistogramOpts{
		Name:    "app_response_time_hist_seconds",
		Help:    "Response time distribution in seconds",
		Buckets: []float64{1e-7, 5e-7, 1e-6, 5e-6, 1e-5, 5e-5, 0.0001, 0.0005, 0.001, 0.005, 0.01},
	})

	// Response time metrics
	openSocketCounter = myPrometheus.NewGaugeVecFunc(
		prometheus.GaugeOpts{
			Name: "app_socket_states",
			Help: "number of active sockets by state",
		},
		[]string{"state"},
		func() map[string]float64 {
			// Pull the current TCP socket table each scrape so the metric reflects live state.
			tabs, err := netstat.TCPSocks(netstat.NoopFilter)
			if err != nil {
				return make(map[string]float64)
			}
			// Fold the raw socket list into label counts for Prometheus.
			stateCounts := make(map[string]float64)
			for _, tab := range tabs {
				state := tab.State.String()
				stateCounts[state]++
			}
			return stateCounts
		},
	)

	// HTTP status code metrics
	httpErrorCounter = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "app_http_errors_total",
			Help: "Total number of HTTP status codes",
		},
		[]string{"status_code"},
	)

	// Response pac file metric
	pacFileCounter = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "app_pac_file",
			Help: "Number of PAC files server.",
		},
		[]string{"file"},
	)

	// Data freshness: 1 while staging was rejected and older data is served
	stagingRejectedGauge = prometheus.NewGaugeFunc(
		prometheus.GaugeOpts{
			Name: "app_staging_rejected",
			Help: "1 when the last startup or reload rejected staging and older prod data is served",
		},
		func() float64 {
			if storage.StagingRejected() {
				return 1
			}
			return 0
		},
	)

	// Data I/O metrics
	dataInCounter = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "app_bytes_in",
		Help: "Total bytes received",
	})
	dataOutCounter = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "app_bytes_out",
		Help: "Total bytes sent",
	})

	// Go runtime and process metrics are registered by Prometheus by default.
)

// registerPrometheusMiddleware attaches the request counters to the shared listener.
func registerPrometheusMiddleware(app *fiber.App) func(pac *storage.LookupEntry) {
	// Return a no-op tracker when metrics are disabled so callers do not need branching.
	if app == nil || GetConfig() == nil || !GetConfig().PrometheusEnabled {
		return func(pac *storage.LookupEntry) {}
	}

	// Register the custom collectors once during startup.
	prometheus.MustRegister(responseTimeHistogram)
	prometheus.MustRegister(openSocketCounter)
	prometheus.MustRegister(httpErrorCounter)
	prometheus.MustRegister(pacFileCounter)
	prometheus.MustRegister(stagingRejectedGauge)
	prometheus.MustRegister(dataInCounter)
	prometheus.MustRegister(dataOutCounter)

	// Measure request size, duration, response size, and final status for every request.
	app.Use(func(c *fiber.Ctx) error {
		// Record request size before the handler mutates the response.
		dataInCounter.Add(float64(len(c.Request().Body())))

		// Start timing as close to the handler invocation as possible.
		startTime := time.Now()

		// Run the handler chain and observe the result afterwards. Errors are turned
		// into their response here so the status below is the one the client gets.
		finishWithError(c, c.Next())

		// Record response time after the handler completes.
		duration := time.Since(startTime).Seconds()
		responseTimeHistogram.Observe(duration)

		// Record response size from the final response body.
		dataOutCounter.Add(float64(len(c.Response().Body())))

		// Count the final HTTP status for error tracking and dashboards.
		httpErrorCounter.WithLabelValues(strconv.Itoa(c.Response().StatusCode())).Inc()

		return nil
	})

	// Return a PAC tracker so the route handlers can attribute responses to file names.
	// A nil entry means no PAC could be served at all (the request answered 500).
	return func(pac *storage.LookupEntry) {
		file := "unavailable"
		if pac != nil && pac.PAC != nil {
			file = pac.PAC.Filename
		}
		pacFileCounter.WithLabelValues(file).Inc()
	}
}

// registerPrometheusEndpoint exposes the scrape endpoint on the shared listener.
// The caller passes in the shared source-network ACL middleware that gates the route.
func registerPrometheusEndpoint(app *fiber.App, aclHandler fiber.Handler) {
	if app == nil || GetConfig() == nil || !GetConfig().PrometheusEnabled {
		return
	}

	// Chain the ACL in front of the prometheus handler so only the admin networks can scrape.
	app.Get(GetConfig().PrometheusPath, aclHandler, adaptor.HTTPHandler(promhttp.Handler()))
}
