package internal

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/timeforaninja/pacserver/internal/storage"
)

func TestNewDebugResponse(t *testing.T) {
	defaultPAC := &storage.LookupEntry{
		IPMap:     &storage.IPMap{IPNet: netip.MustParsePrefix("0.0.0.0/0"), Filename: "default.pac"},
		PAC:       &storage.PACTemplate{Filename: "default.pac"},
		IsDefault: true,
	}
	zone := &storage.LookupEntry{
		IPMap:   &storage.IPMap{IPNet: netip.MustParsePrefix("10.43.0.0/16"), Filename: "de.pac", Comment: "Germany"},
		PAC:     &storage.PACTemplate{Filename: "de.pac"},
		Variant: "function FindProxyForURL() {}",
	}
	route := &storage.LookupEntry{
		IPMap: &storage.IPMap{Filename: "wpad.dat"},
		Route: "/wpad.dat",
		PAC:   &storage.PACTemplate{Filename: "wpad.dat"},
	}

	t.Run("zone match with tree path", func(t *testing.T) {
		features := requestFeatures{
			SourceIP:  netip.MustParseAddr("192.0.2.1"),
			Route:     "/10.43.1.7",
			PathNet:   netip.MustParsePrefix("10.43.1.7/32"),
			PathIsNet: true,
		}
		result := lookupResult{
			Key:   lookupKey{Net: features.PathNet},
			Entry: zone,
			Stack: []*storage.LookupEntry{defaultPAC, zone},
		}

		got := newDebugResponse(features, result)
		want := debugRequest{Path: "/10.43.1.7", SourceIP: "192.0.2.1", PathNetwork: "10.43.1.7/32"}
		if got.Request != want {
			t.Fatalf("request = %+v, want %+v", got.Request, want)
		}
		if got.Key != (debugKey{Network: "10.43.1.7/32"}) {
			t.Fatalf("key = %+v", got.Key)
		}
		wantMatch := debugRule{Kind: "zone", Network: "10.43.0.0/16", PAC: "de.pac", Comment: "Germany"}
		if got.Match == nil || *got.Match != wantMatch {
			t.Fatalf("match = %+v, want %+v", got.Match, wantMatch)
		}
		if len(got.TreePath) != 2 || got.TreePath[0].Kind != "default" || got.TreePath[1] != wantMatch {
			t.Fatalf("tree path = %+v", got.TreePath)
		}
		if got.PAC != zone.Variant || got.Error != "" {
			t.Fatalf("pac = %q, error = %q", got.PAC, got.Error)
		}
	})

	t.Run("route match has no tree path", func(t *testing.T) {
		got := newDebugResponse(requestFeatures{Route: "/wpad.dat"}, lookupResult{Key: lookupKey{Route: "/wpad.dat"}, Entry: route})
		if got.Match == nil || *got.Match != (debugRule{Kind: "route", Route: "/wpad.dat", PAC: "wpad.dat"}) {
			t.Fatalf("match = %+v", got.Match)
		}
		if got.TreePath == nil || len(got.TreePath) != 0 {
			t.Fatalf("tree path = %#v, want an empty list (not null)", got.TreePath)
		}
	})

	t.Run("invalid path network and missing PAC", func(t *testing.T) {
		got := newDebugResponse(requestFeatures{Route: "/10.0.0.0/99", PathIsNet: true}, lookupResult{})
		if got.Request.PathNetwork != "invalid" || got.Match != nil || got.Error != "PAC unavailable" {
			t.Fatalf("got %+v", got)
		}
	})
}

func TestChooseLookupKey(t *testing.T) {
	source := netip.MustParseAddr("198.51.100.7")
	forwarded := netip.MustParseAddr("192.0.2.9")
	pathNet := netip.MustParsePrefix("10.1.2.0/24")

	for _, tc := range []struct {
		name     string
		features requestFeatures
		want     lookupKey
	}{
		{
			name:     "explicit debug network wins over route and client IPs",
			features: requestFeatures{PathNet: pathNet, PathIsNet: true, Route: "/10.1.2.3/24", ForwardedIP: forwarded, SourceIP: source},
			want:     lookupKey{Net: pathNet},
		},
		{
			name:     "invalid debug network still wins so it resolves to the default",
			features: requestFeatures{PathIsNet: true, Route: "/10.1.2.3/99", SourceIP: source},
			want:     lookupKey{},
		},
		{
			name:     "route path carries the X-Forwarded-For IP",
			features: requestFeatures{Route: "/wpad.dat", ForwardedIP: forwarded, SourceIP: source},
			want:     lookupKey{Route: "/wpad.dat", Net: netip.MustParsePrefix("192.0.2.9/32")},
		},
		{
			name:     "route path falls back to the source IP",
			features: requestFeatures{Route: "/wpad.dat", SourceIP: source},
			want:     lookupKey{Route: "/wpad.dat", Net: netip.MustParsePrefix("198.51.100.7/32")},
		},
		{
			name:     "root path resolves by IP only",
			features: requestFeatures{Route: "/", SourceIP: source},
			want:     lookupKey{Net: netip.MustParsePrefix("198.51.100.7/32")},
		},
		{
			name:     "no usable IP still returns the route path",
			features: requestFeatures{Route: "/some/unknown/path"},
			want:     lookupKey{Route: "/some/unknown/path"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := chooseLookupKey(tc.features); got != tc.want {
				t.Fatalf("chooseLookupKey = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestParsePathNetwork(t *testing.T) {
	for _, tc := range []struct {
		route  string
		want   string
		wantOK bool
	}{
		{route: "/10.43.1.7", want: "10.43.1.7/32", wantOK: true},
		{route: "/10.43", want: "10.43.0.0/16", wantOK: true},
		{route: "/10", want: "10.0.0.0/8", wantOK: true},
		{route: "/10.43.0.0/16", want: "10.43.0.0/16", wantOK: true},
		{route: "/10.43.1.7/16", want: "10.43.0.0/16", wantOK: true},
		{route: "/10.43.0.0/abc", want: "10.43.0.0/32", wantOK: true},
		{route: "/10.43.0.0/99", want: "invalid Prefix", wantOK: true},
		{route: "/", want: "invalid Prefix"},
		{route: "/wpad.dat", want: "invalid Prefix"},
		{route: "/1.2.3.4.5", want: "invalid Prefix"},
		{route: "/2001:db8::1", want: "invalid Prefix"},
	} {
		t.Run(tc.route, func(t *testing.T) {
			got, ok := parsePathNetwork(tc.route)
			if got.String() != tc.want || ok != tc.wantOK {
				t.Fatalf("parsePathNetwork(%q) = (%s, %v), want (%s, %v)", tc.route, got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestExtractXForwardedFor(t *testing.T) {
	for _, tc := range []struct {
		header string
		want   string
	}{
		{header: "", want: "invalid IP"},
		{header: "203.0.113.10", want: "203.0.113.10"},
		{header: "203.0.113.10, 198.51.100.7", want: "203.0.113.10"},
		{header: "203.0.113.10-jdoe", want: "203.0.113.10"},
		{header: "203.0.113.10;jdoe", want: "203.0.113.10"},
		{header: "2001:db8::1, 203.0.113.10", want: "invalid IP"},
		{header: "garbage", want: "invalid IP"},
	} {
		t.Run(tc.header, func(t *testing.T) {
			app := fiber.New()
			var got netip.Addr
			app.Get("/", func(c *fiber.Ctx) error {
				got = extractXForwardedFor(c)
				return nil
			})
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			if tc.header != "" {
				req.Header.Set(fiber.HeaderXForwardedFor, tc.header)
			}
			if _, err := app.Test(req); err != nil {
				t.Fatal(err)
			}
			if got.String() != tc.want {
				t.Fatalf("extractXForwardedFor(%q) = %s, want %s", tc.header, got, tc.want)
			}
		})
	}
}
