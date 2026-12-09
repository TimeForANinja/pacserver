package internal

import (
	"fmt"
	"net/netip"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/log"
	"github.com/timeforaninja/pacserver/internal/storage"
)

// serveLookupRequest answers a PAC request in four steps: extract the request
// features, choose the lookup key, resolve the PAC and serve it.
// debug is set for the admin-only lookup: it allows an explicit network in the
// path and answers with the JSON debug view instead of the plain PAC.
func serveLookupRequest(c *fiber.Ctx, trackPac func(pac *storage.LookupEntry), debug bool) error {
	// 1. Extract all request facts without making a routing decision.
	features := extractRequestFeatures(c, debug)
	// 2. Choose the feature that drives the lookup.
	key := chooseLookupKey(features)
	// 3. Resolve the PAC for that key.
	result := resolvePAC(key)
	log.Debugf("PAC lookup features=%+v key=%+v pac=%q", features, key, result.pacName())
	// 4. Serve the selected PAC, or the debug view of the whole decision.
	recordAccessLog(c, features, result, debug)
	if debug {
		return serveDebug(c, features, result)
	}
	return servePAC(c, result, trackPac)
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

// recordAccessLog stores the lookup decision for the access log.
func recordAccessLog(c *fiber.Ctx, f requestFeatures, result lookupResult, debug bool) {
	lookup := accessLogLookup{
		ForwardedIP:   addrString(f.ForwardedIP),
		PathNetwork:   pathNetworkString(f),
		LookupRoute:   result.Key.Route,
		LookupNetwork: prefixString(result.Key.Net),
		Debug:         debug,
	}
	if result.Entry != nil {
		rule := describeRule(result.Entry)
		lookup.MatchKind, lookup.MatchRoute, lookup.MatchNetwork, lookup.PAC = rule.Kind, rule.Route, rule.Network, rule.PAC
	}
	setAccessLogLookup(c, lookup)
}

// servePAC writes the resolved PAC.
func servePAC(c *fiber.Ctx, result lookupResult, trackPac func(pac *storage.LookupEntry)) error {
	// Count the served PAC before formatting the response so metrics match the actual reply.
	if trackPac != nil {
		trackPac(result.Entry)
	}

	if result.Entry == nil {
		LogUnexpectedError(fmt.Sprintf("missing PAC for %+v", result.Key), fmt.Errorf("lookup returned nil"))
		c.Set(fiber.HeaderContentType, fiber.MIMETextPlainCharsetUTF8)
		return c.Status(fiber.StatusInternalServerError).SendString("PAC unavailable")
	}

	c.Set(fiber.HeaderContentType, "application/x-ns-proxy-autoconfig")
	return c.SendString(result.Entry.Variant)
}

// debugResponse is the JSON answer of the admin lookup. It mirrors the four
// lookup steps: request features, lookup key, matched rule (plus the zone-tree
// path that led to it) and the served PAC.
type debugResponse struct {
	Request  debugRequest `json:"request"`
	Key      debugKey     `json:"key"`
	Match    *debugRule   `json:"match"`
	TreePath []debugRule  `json:"tree_path"`
	PAC      string       `json:"pac"`
	Error    string       `json:"error,omitempty"`
}

type debugRequest struct {
	Path        string `json:"path"`
	SourceIP    string `json:"source_ip"`
	ForwardedIP string `json:"forwarded_ip"`
	PathNetwork string `json:"path_network"`
}

type debugKey struct {
	Route   string `json:"route"`
	Network string `json:"network"`
}

type debugRule struct {
	Kind    string `json:"kind"` // "route", "zone" or "default"
	Route   string `json:"route,omitempty"`
	Network string `json:"network,omitempty"`
	PAC     string `json:"pac"`
	Comment string `json:"comment,omitempty"`
}

// serveDebug answers the admin lookup with the JSON debug view.
func serveDebug(c *fiber.Ctx, features requestFeatures, result lookupResult) error {
	resp := newDebugResponse(features, result)
	if result.Entry == nil {
		return c.Status(fiber.StatusInternalServerError).JSON(resp)
	}
	return c.JSON(resp)
}

func newDebugResponse(f requestFeatures, result lookupResult) debugResponse {
	resp := debugResponse{
		Request: debugRequest{
			Path:        f.Route,
			SourceIP:    addrString(f.SourceIP),
			ForwardedIP: addrString(f.ForwardedIP),
			PathNetwork: pathNetworkString(f),
		},
		Key:      debugKey{Route: result.Key.Route, Network: prefixString(result.Key.Net)},
		TreePath: make([]debugRule, 0, len(result.Stack)),
	}
	for _, entry := range result.Stack {
		if entry != nil {
			resp.TreePath = append(resp.TreePath, describeRule(entry))
		}
	}

	if result.Entry == nil {
		resp.Error = "PAC unavailable"
		return resp
	}
	match := describeRule(result.Entry)
	resp.Match = &match
	resp.PAC = result.Entry.Variant
	return resp
}

// describeRule summarizes a matched entry for the debug view and the access log.
func describeRule(e *storage.LookupEntry) debugRule {
	rule := debugRule{Kind: e.Kind(), Route: e.Route}
	if e.PAC != nil {
		rule.PAC = e.PAC.Filename
	}
	if e.Route == "" && e.IPMap != nil {
		rule.Network = e.IPMap.IPNet.String()
		rule.Comment = e.IPMap.Comment
	}
	return rule
}

// pathNetworkString renders the network named in a debug path: empty when the
// path names none, "invalid" when its prefix length is out of range.
func pathNetworkString(f requestFeatures) string {
	if !f.PathIsNet {
		return ""
	}
	if !f.PathNet.IsValid() {
		return "invalid"
	}
	return f.PathNet.String()
}

func addrString(a netip.Addr) string {
	if !a.IsValid() {
		return ""
	}
	return a.String()
}

func prefixString(p netip.Prefix) string {
	if !p.IsValid() {
		return ""
	}
	return p.String()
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
