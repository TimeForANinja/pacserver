package internal

import (
	"bufio"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/timeforaninja/pacserver/internal/storage"
)

// readAccessLog returns every JSON line written to the configured access log.
func readAccessLog(t *testing.T) []map[string]any {
	t.Helper()
	f, err := os.Open(GetConfig().AccessLogFile)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	var entries []map[string]any
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		var entry map[string]any
		if err := json.Unmarshal(scanner.Bytes(), &entry); err != nil {
			t.Fatalf("access log line is not JSON: %v: %s", err, scanner.Text())
		}
		entries = append(entries, entry)
	}
	return entries
}

func TestAccessLogRecordsDecision(t *testing.T) {
	app := newTestServer(t, "0.0.0.0/32", false)
	if err := storage.Startup(GetConfig().ToStorageConfig()); err != nil {
		t.Fatal(err)
	}

	doRequest(t, app, "/", map[string]string{
		fiber.HeaderXForwardedFor: "172.16.1.9, 10.0.0.1",
		fiber.HeaderUserAgent:     "test-agent/1.0",
	})
	doRequest(t, app, "/WPAD.dat", nil)
	doRequest(t, app, "/pac/10.43.123.5", nil)
	// Rejected by the missing admin secret: the logged status must be the one sent.
	resp, err := app.Test(httptest.NewRequest(http.MethodPost, "/admin/reload", nil))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != fiber.StatusForbidden {
		t.Fatalf("POST /admin/reload status = %d, want %d", resp.StatusCode, fiber.StatusForbidden)
	}

	entries := readAccessLog(t)
	if len(entries) != 4 {
		t.Fatalf("access log has %d entries, want 4: %v", len(entries), entries)
	}

	for _, tc := range []struct {
		name  string
		entry map[string]any
		want  map[string]any
	}{
		{
			name:  "zone lookup by forwarded client",
			entry: entries[0],
			want: map[string]any{
				"method": "GET", "path": "/", "status": 200.0, "src_ip": "0.0.0.0",
				"xff": "172.16.1.9, 10.0.0.1", "user_agent": "test-agent/1.0",
				"forwarded_ip": "172.16.1.9", "lookup_network": "172.16.1.9/32",
				"match_kind": "zone", "match_network": "172.16.1.0/24", "pac": "pacs/countries/usa.pac",
				"lookup_route": nil, "debug": nil,
			},
		},
		{
			name:  "static route",
			entry: entries[1],
			want: map[string]any{
				"path": "/WPAD.dat", "status": 200.0, "lookup_route": "/wpad.dat", "lookup_network": "0.0.0.0/32",
				"match_kind": "route", "match_route": "/wpad.dat", "pac": "pacs/wpad.dat",
				"forwarded_ip": nil, "match_network": nil,
			},
		},
		{
			name:  "admin debug lookup",
			entry: entries[2],
			want: map[string]any{
				"path": "/pac/10.43.123.5", "status": 200.0, "debug": true,
				"path_network": "10.43.123.5/32", "lookup_network": "10.43.123.5/32",
				"match_kind": "zone", "match_network": "10.43.123.0/24", "pac": "pacs/project-1337.pac",
			},
		},
		{
			name:  "non-lookup request with error status",
			entry: entries[3],
			want: map[string]any{
				"method": "POST", "path": "/admin/reload", "status": 403.0,
				"pac": nil, "match_kind": nil, "lookup_network": nil,
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for key, want := range tc.want {
				if got := tc.entry[key]; got != want {
					t.Errorf("%s = %#v, want %#v (entry %v)", key, got, want, tc.entry)
				}
			}
			for _, key := range []string{"timestamp", "latency_ms", "response_bytes"} {
				if _, ok := tc.entry[key]; !ok {
					t.Errorf("%s is missing (entry %v)", key, tc.entry)
				}
			}
		})
	}
}
