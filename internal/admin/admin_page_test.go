package admin

import (
	"strings"
	"testing"
)

func TestRenderAdminPage(t *testing.T) {
	page, err := renderAdminPage(PageInfo{
		PrometheusPath: "/metrics",
		StagingDir:     "/srv/pac/<staging>",
		ProdDir:        "/srv/pac/prod",
	})
	if err != nil {
		t.Fatalf("renderAdminPage returned error: %v", err)
	}

	for _, want := range []string{
		"Lookup debug",
		"Roll staging to prod",
		"Validate staging and roll to prod",
		"reloadStatus",
		"stagingBanner",
		"Metrics",
		"metricsSummary",
		"copyPACButton",
		// The data directories are shown, HTML-escaped.
		"/srv/pac/&lt;staging&gt;",
		"/srv/pac/prod",
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("admin page is missing %q", want)
		}
	}
	// The metrics URL is embedded as a JavaScript string.
	if !strings.Contains(page, `const metricsUrl = "/metrics";`) {
		t.Fatal("admin page does not embed the prometheus path for the script")
	}
}

func TestRenderAdminLoginPage(t *testing.T) {
	page, err := renderAdminLoginPage()
	if err != nil {
		t.Fatalf("renderAdminLoginPage returned error: %v", err)
	}

	if !strings.Contains(page, "Enter the admin token") {
		t.Fatal("admin login page is missing the prompt")
	}
}
