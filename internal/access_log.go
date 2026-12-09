package internal

import (
	"encoding/json"
	"sync"
	"time"

	"github.com/gofiber/fiber/v2"
)

// accessLogLocalLookup is the request-local key for the lookup decision.
const accessLogLocalLookup = "access_log_lookup"

var accessLogMu sync.Mutex

// accessLogEntry is one JSON line in the access log. The request fields are
// set for every request; the embedded lookup fields only for PAC lookups.
type accessLogEntry struct {
	Timestamp     string  `json:"timestamp"`
	Method        string  `json:"method"`
	Host          string  `json:"host,omitempty"`
	Path          string  `json:"path"`
	Status        int     `json:"status"`
	LatencyMS     float64 `json:"latency_ms"`
	ResponseBytes int     `json:"response_bytes"`
	SourceIP      string  `json:"src_ip"`
	XForwardedFor string  `json:"xff,omitempty"`
	UserAgent     string  `json:"user_agent,omitempty"`
	accessLogLookup
}

// accessLogLookup records the PAC decision, one field per lookup step:
// the extracted features, the chosen key, the matched rule, and the PAC.
type accessLogLookup struct {
	ForwardedIP   string `json:"forwarded_ip,omitempty"`
	PathNetwork   string `json:"path_network,omitempty"`
	LookupRoute   string `json:"lookup_route,omitempty"`
	LookupNetwork string `json:"lookup_network,omitempty"`
	MatchKind     string `json:"match_kind,omitempty"`
	MatchRoute    string `json:"match_route,omitempty"`
	MatchNetwork  string `json:"match_network,omitempty"`
	PAC           string `json:"pac,omitempty"`
	Debug         bool   `json:"debug,omitempty"`
}

// accessLogMiddleware records one JSON-line access log entry after each request completes.
func accessLogMiddleware() fiber.Handler {
	return func(c *fiber.Ctx) error {
		start := time.Now()
		finishWithError(c, c.Next())
		writeAccessLogEntry(c, start)
		return nil
	}
}

// finishWithError runs the app's error handler right away instead of after the
// middleware chain, so middlewares that inspect the response after c.Next()
// see the final status of failed requests.
func finishWithError(c *fiber.Ctx, err error) {
	if err == nil {
		return
	}
	if handlerErr := c.App().Config().ErrorHandler(c, err); handlerErr != nil {
		_ = c.SendStatus(fiber.StatusInternalServerError)
	}
}

// setAccessLogLookup stores the lookup decision of the current request.
func setAccessLogLookup(c *fiber.Ctx, lookup accessLogLookup) {
	c.Locals(accessLogLocalLookup, lookup)
}

// writeAccessLogEntry serializes the request metadata and appends it to the access log.
func writeAccessLogEntry(c *fiber.Ctx, start time.Time) {
	line, err := json.Marshal(buildAccessLogEntry(c, start))
	if err != nil {
		return
	}
	line = append(line, '\n')

	accessLogMu.Lock()
	defer accessLogMu.Unlock()

	_, _ = getAccessLogger().Write(line)
}

// buildAccessLogEntry collects the request and response details that belong in the access log.
func buildAccessLogEntry(c *fiber.Ctx, start time.Time) accessLogEntry {
	entry := accessLogEntry{
		Timestamp:     time.Now().UTC().Format(time.RFC3339Nano),
		Method:        c.Method(),
		Host:          c.Hostname(),
		Path:          c.Path(),
		Status:        c.Response().StatusCode(),
		LatencyMS:     float64(time.Since(start).Microseconds()) / 1000,
		ResponseBytes: len(c.Response().Body()),
		SourceIP:      c.IP(),
		XForwardedFor: c.Get(fiber.HeaderXForwardedFor),
		UserAgent:     c.Get(fiber.HeaderUserAgent),
	}
	if lookup, ok := c.Locals(accessLogLocalLookup).(accessLogLookup); ok {
		entry.accessLogLookup = lookup
	}
	return entry
}
