package storage

import (
	"net/netip"

	"github.com/gofiber/fiber/v2/log"
	"github.com/timeforaninja/pacserver/pkg/IPLUT"
)

type lookupTreeNode = IPLUT.Node[*LookupEntry]

// rootPrefix is 0.0.0.0/0, the network every lookup falls back to.
var rootPrefix = netip.PrefixFrom(netip.IPv4Unspecified(), 0)

// buildLookupTree converts the zone entries into the in-memory IPLUT tree with
// the default PAC as its root, so every lookup has a stable fallback.
func buildLookupTree(entries []*LookupEntry, defaultPAC *LookupEntry) *lookupTreeNode {
	if defaultPAC == nil {
		return nil
	}

	nodes := make([]*lookupTreeNode, 0, len(entries))
	for _, entry := range entries {
		if entry == nil || entry.IPMap == nil {
			continue
		}
		nodes = append(nodes, IPLUT.NewNode(entry.IPMap.IPNet, entry))
	}

	return IPLUT.Build(IPLUT.NewNode(rootPrefix, defaultPAC), nodes)
}

// buildLookupEntries resolves every zone against the loaded PAC templates.
// Zones that reference an unknown or broken PAC are skipped and counted as problems.
func buildLookupEntries(ipMaps []*IPMap, pacs map[string]*PACTemplate, contact string) ([]*LookupEntry, int) {
	problems := 0
	res := make([]*LookupEntry, 0, len(ipMaps))

	for _, ipm := range ipMaps {
		if ipm == nil {
			continue
		}

		pac := pacs[ipm.Filename]
		if pac == nil {
			log.Warnf("Unknown PAC %s, skipping zone %s", ipm.Filename, ipm.IPNet)
			problems++
			continue
		}

		entry, err := NewLookupEntry(ipm, pac, contact)
		if err != nil {
			log.Warnf("Failed to compile template %s for zone %s: %v", pac.Filename, ipm.IPNet, err)
			problems++
			continue
		}
		res = append(res, entry)
	}

	return res, problems
}

// buildRouteLUT resolves every static route against the loaded PAC templates.
// Routes that reference an unknown or broken PAC are skipped and counted as problems.
func buildRouteLUT(routes []*RouteMap, pacs map[string]*PACTemplate, contact string) (map[string]*LookupEntry, int) {
	problems := 0
	res := make(map[string]*LookupEntry, len(routes))

	for _, route := range routes {
		pac := pacs[route.Filename]
		if pac == nil {
			log.Warnf("Unknown PAC %s, skipping route %s", route.Filename, route.Route)
			problems++
			continue
		}

		entry, err := NewRouteLookupEntry(route.Route, pac, contact)
		if err != nil {
			log.Warnf("Failed to compile template %s for route %s: %v", pac.Filename, route.Route, err)
			problems++
			continue
		}
		// Like duplicate zones, a duplicate route is a warning: the later entry wins.
		if previous, ok := res[route.Route]; ok {
			log.Warnf("Route %s is defined more than once; using %s, ignoring %s", route.Route, pac.Filename, previous.PAC.Filename)
		}
		res[route.Route] = entry
	}

	return res, problems
}
