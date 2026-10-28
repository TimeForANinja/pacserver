package internal

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/timeforaninja/pacserver/internal/storage"
	"github.com/timeforaninja/pacserver/pkg/acl"
)

func TestHTTPErrorHandlerWritesFiberError(t *testing.T) {
	app := newHTTPApp()
	app.Get("/forbidden", func(c *fiber.Ctx) error { return fiber.ErrForbidden })

	resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/forbidden", nil))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != fiber.StatusForbidden {
		t.Fatalf("status = %d, want %d", resp.StatusCode, fiber.StatusForbidden)
	}
}

// newTestServer loads a config pointing at the demo files and builds the app
// exactly like LaunchServer (minus Listen). Prometheus collectors register
// globally, so only one test may enable them.
func newTestServer(t *testing.T, adminACL string, prometheusEnabled bool) *fiber.App {
	t.Helper()

	logDir := t.TempDir()
	// The access log stays open between requests; close it so TempDir cleanup works on Windows.
	t.Cleanup(closeAccessLog)
	configPath := filepath.Join(logDir, "config.yaml")
	config := fmt.Sprintf(`stagingDir: "../demo_files"
prodDir: %q
ignoreMinors: true
port: 18080
adminACLs:
  - %q
adminSecret: "test-secret"
prometheusEnabled: %t
accessLogFile: %q
eventLogFile: %q
`, filepath.Join(logDir, "prod"), adminACL, prometheusEnabled, filepath.Join(logDir, "access.log"), filepath.Join(logDir, "event.log"))
	if err := os.WriteFile(configPath, []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := LoadConfig(configPath); err != nil {
		t.Fatal(err)
	}

	app := newHTTPApp()
	installMiddlewares(app)
	trackPac := registerPrometheusMiddleware(app)
	aclHandler, err := acl.Middleware(GetConfig().AdminACLs)
	if err != nil {
		t.Fatal(err)
	}
	registerAdminRoutes(app, aclHandler)
	registerPrometheusEndpoint(app, aclHandler)
	registerCatchAllRoute(app, trackPac)
	return app
}

func doRequest(t *testing.T, app *fiber.App, path string, headers map[string]string) (*http.Response, string) {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, path, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(body)
}

// TestSingleListenerACLWiring verifies that the admin routes are gated by the
// source-network ACL while the PAC catch-all stays open to everyone.
func TestSingleListenerACLWiring(t *testing.T) {
	// Fiber's app.Test serves from remote address 0.0.0.0, which this ACL intentionally excludes.
	app := newTestServer(t, "192.0.2.0/24", true)

	for _, path := range []string{"/admin", "/pac/192.0.2.1", "/metrics"} {
		t.Run(path, func(t *testing.T) {
			resp, body := doRequest(t, app, path, nil)
			if resp.StatusCode != fiber.StatusForbidden {
				t.Fatalf("GET %s status = %d, want %d", path, resp.StatusCode, fiber.StatusForbidden)
			}
			if !strings.Contains(body, "admin access denied") {
				t.Fatalf("GET %s body = %q, want the ACL denial message", path, body)
			}
		})
	}

	t.Run("PAC catch-all stays public", func(t *testing.T) {
		resp, body := doRequest(t, app, "/", nil)
		if resp.StatusCode == fiber.StatusForbidden || strings.Contains(body, "admin access denied") {
			t.Fatal("GET / must not be blocked by the admin ACL")
		}
	})
}

// TestLookupRoutes verifies that explicit networks and debug output are only
// available on the admin lookup, while the public route resolves by client IP and route.
func TestLookupRoutes(t *testing.T) {
	app := newTestServer(t, "0.0.0.0/32", false)
	if err := storage.Startup(GetConfig().ToStorageConfig()); err != nil {
		t.Fatal(err)
	}

	t.Run("public route ignores path IP and debug flag", func(t *testing.T) {
		resp, body := doRequest(t, app, "/10.43.123.5?debug=1", map[string]string{fiber.HeaderXForwardedFor: "172.16.1.9"})
		if resp.StatusCode != fiber.StatusOK {
			t.Fatalf("status = %d, want %d", resp.StatusCode, fiber.StatusOK)
		}
		if ct := resp.Header.Get(fiber.HeaderContentType); ct != "application/x-ns-proxy-autoconfig" {
			t.Fatalf("content type = %q, want the PAC type", ct)
		}
		if strings.Contains(body, "matched_rule") || !strings.Contains(body, "usa.pac") {
			t.Fatalf("body = %q, want the plain PAC for the forwarded client", body)
		}
	})

	t.Run("public static route", func(t *testing.T) {
		_, body := doRequest(t, app, "/wpad.dat", nil)
		if !strings.Contains(body, "wpad.dat PAC-File") || strings.Contains(body, "matched_rule") {
			t.Fatalf("body = %q, want the plain wpad.dat PAC", body)
		}
	})

	t.Run("admin lookup by network", func(t *testing.T) {
		resp, body := doRequest(t, app, "/pac/10.43.123.5", nil)
		if resp.StatusCode != fiber.StatusOK {
			t.Fatalf("status = %d, want %d", resp.StatusCode, fiber.StatusOK)
		}
		if !strings.Contains(body, "matched_rule") || !strings.Contains(body, "project-1337.pac") {
			t.Fatalf("body = %q, want the debug view for project-1337.pac", body)
		}
	})

	t.Run("admin lookup by route", func(t *testing.T) {
		_, body := doRequest(t, app, "/pac/wpad.dat", nil)
		if !strings.Contains(body, "/wpad.dat | pac(wpad.dat)") {
			t.Fatalf("body = %q, want the debug view for the wpad.dat route", body)
		}
	})
}
