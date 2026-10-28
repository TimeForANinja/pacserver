package internal

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/log"
	"github.com/timeforaninja/pacserver/internal/storage"
	"github.com/timeforaninja/pacserver/pkg/IPLUT"
)

// serveLookupRequest answers a PAC request in four steps: extract the request
// features, choose the lookup key, resolve the PAC and serve it.
// debug is set for the admin-only lookup: it allows an explicit network in the
// path and answers with the debug view instead of the plain PAC.
func serveLookupRequest(c *fiber.Ctx, trackPac func(pac *storage.LookupEntry), debug bool) error {
	// 1. Extract all request facts without making a routing decision.
	features := extractRequestFeatures(c, debug)
	// 2. Choose the feature that drives the lookup.
	key := chooseLookupKey(features)
	// 3. Resolve the PAC for that key.
	result := resolvePAC(key)
	log.Debugf("PAC lookup features=%+v key=%+v pac=%q", features, key, result.pacName())
	// 4. Serve the selected PAC.
	return servePAC(c, result, trackPac, debug)
}

// requestFeatures holds every request fact the lookup may use.
type requestFeatures struct {
	SourceIP    netip.Addr // socket peer; invalid unless IPv4
	ForwardedIP netip.Addr // first hop of X-Forwarded-For; invalid unless IPv4
	Route       string     // normalized request path, "/" for the root
	// PathNet is an explicit network named in the path. It is only extracted
	// for debug lookups; PathIsNet reports that the path named one at all,
	// so an out-of-range prefix length still resolves as a (default) network.
	PathNet   netip.Prefix
	PathIsNet bool
}

// lookupKey is the decision of step 2.
type lookupKey struct {
	Route string       // static route to try first; empty when there is none
	Net   netip.Prefix // network for the zone lookup; also answers route misses
}

// lookupResult is the outcome of step 3.
type lookupResult struct {
	Key   lookupKey
	Entry *storage.LookupEntry   // nil when no PAC could be resolved at all
	Stack []*storage.LookupEntry // zone-tree path for debug output; empty for route hits
}

func (r lookupResult) pacName() string {
	if r.Entry == nil || r.Entry.PAC == nil {
		return ""
	}
	return r.Entry.PAC.Filename
}

func extractRequestFeatures(c *fiber.Ctx, allowPathNet bool) requestFeatures {
	f := requestFeatures{
		SourceIP:    parseIPv4(c.IP()),
		ForwardedIP: extractXForwardedFor(c),
		Route:       storage.NormalizeRoute(c.Path()),
	}
	if allowPathNet {
		f.PathNet, f.PathIsNet = parsePathNetwork(f.Route)
	}
	return f
}

// chooseLookupKey picks the route path and the client network to look up.
// The network always resolves (explicit debug network, then X-Forwarded-For,
// then the socket source IP) so a route miss can fall back to the zone lookup.
func chooseLookupKey(f requestFeatures) lookupKey {
	// An explicit network in a debug path wins over everything else.
	if f.PathIsNet {
		return lookupKey{Net: f.PathNet}
	}

	key := lookupKey{}
	if f.Route != "/" {
		key.Route = f.Route
	}
	// Behind a reverse proxy the socket peer is the proxy, so the forwarded client wins.
	client := f.SourceIP
	if f.ForwardedIP.IsValid() {
		client = f.ForwardedIP
	}
	if client.IsValid() {
		key.Net = netip.PrefixFrom(client, client.BitLen())
	}
	return key
}

// resolvePAC fetches the PAC from the matching lookup table. A route miss falls
// back to the zone lookup so unknown paths resolve like the root path.
func resolvePAC(key lookupKey) lookupResult {
	result := lookupResult{Key: key}
	if key.Route != "" {
		if result.Entry = storage.FindRoute(key.Route); result.Entry != nil {
			return result
		}
	}
	result.Entry, result.Stack = storage.FindInLUT(key.Net)
	return result
}

// servePAC writes the resolved PAC, or the debug view of the lookup when debug is set.
func servePAC(c *fiber.Ctx, result lookupResult, trackPac func(pac *storage.LookupEntry), debug bool) error {
	settledIP := ""
	if result.Key.Net.IsValid() {
		settledIP = result.Key.Net.Addr().String()
	}
	setAccessLogFields(c, settledIP)
	setAccessLogPAC(c, result.pacName())

	// Count the served PAC before formatting the response so metrics match the actual reply.
	if trackPac != nil {
		trackPac(result.Entry)
	}

	if result.Entry == nil {
		LogUnexpectedError(fmt.Sprintf("missing PAC for %+v", result.Key), fmt.Errorf("lookup returned nil"))
		c.Set(fiber.HeaderContentType, fiber.MIMETextPlainCharsetUTF8)
		return c.Status(fiber.StatusInternalServerError).SendString("PAC unavailable")
	}

	if debug {
		return serveDebug(c, result)
	}

	c.Set(fiber.HeaderContentType, "application/x-ns-proxy-autoconfig")
	return c.SendString(result.Entry.Variant)
}

// serveDebug returns the lookup key, the matched rule, the zone-tree path and the PAC body.
func serveDebug(c *fiber.Ctx, result lookupResult) error {
	meta, err := json.MarshalIndent(fiber.Map{
		"route":        result.Key.Route,
		"network":      result.Key.Net.String(),
		"matched_rule": result.Entry.Stringify(),
	}, "", "\t")
	if err != nil {
		return err
	}

	c.Set(fiber.HeaderContentType, fiber.MIMETextPlainCharsetUTF8)
	return c.SendString(strings.Join([]string{
		string(meta),
		IPLUT.StringifyStack(result.Stack),
		result.Entry.Variant,
	}, "\n\n---------------------------------------\n\n"))
}

// parsePathNetwork reads an explicit network from a debug path such as /10.43,
// /10.43.0.0/16 or /10.43.1.7. A partial address is padded with zero octets
// and, without an explicit prefix length, covers only the octets given.
// ok reports whether the first path segment is an IPv4 address at all; the
// prefix is invalid when the given prefix length is out of range.
func parsePathNetwork(route string) (prefix netip.Prefix, ok bool) {
	segments := strings.Split(strings.Trim(route, "/"), "/")
	octets := strings.Split(segments[0], ".")
	if len(octets) > 4 {
		return netip.Prefix{}, false
	}
	bits := len(octets) * 8
	for len(octets) < 4 {
		octets = append(octets, "0")
	}
	// Padding can turn an IPv6 address into a valid IPv6 form with an embedded IPv4 tail.
	addr, err := netip.ParseAddr(strings.Join(octets, "."))
	if err != nil || !addr.Is4() {
		return netip.Prefix{}, false
	}

	if len(segments) > 1 {
		if n, err := strconv.Atoi(segments[1]); err == nil {
			bits = n
		}
	}
	prefix, err = addr.Prefix(bits)
	if err != nil {
		return netip.Prefix{}, true
	}
	return prefix, true
}

// extractXForwardedFor returns the first hop of the X-Forwarded-For chain.
// Besides the standard "," separator, "-" and ";" are accepted because some
// non-standard reverse proxies send values such as "<ip>-<user>".
func extractXForwardedFor(c *fiber.Ctx) netip.Addr {
	xff := strings.TrimSpace(c.Get(fiber.HeaderXForwardedFor))
	if xff == "" {
		return netip.Addr{}
	}

	for _, sep := range []string{",", "-", ";"} {
		if ip := parseIPv4(strings.Split(xff, sep)[0]); ip.IsValid() {
			return ip
		}
	}
	return netip.Addr{}
}

// parseIPv4 parses an IPv4 address and returns the invalid Addr for anything
// else, including IPv6, which the server does not support.
func parseIPv4(value string) netip.Addr {
	addr, err := netip.ParseAddr(strings.TrimSpace(value))
	if err != nil {
		return netip.Addr{}
	}
	if addr = addr.Unmap(); !addr.Is4() {
		return netip.Addr{}
	}
	return addr
}
