package storage

import (
	"fmt"
	"io/fs"
	"net/netip"
	"path"
	"strings"
	"sync/atomic"

	"github.com/gofiber/fiber/v2/log"
	"github.com/timeforaninja/pacserver/pkg/IPLUT"
	"github.com/timeforaninja/pacserver/pkg/utils"
)

// snapshot is one complete, validated set of lookup tables. Snapshots are never
// modified after loading; a reload swaps in a new one.
type snapshot struct {
	tree       *lookupTreeNode
	routes     map[string]*LookupEntry
	defaultPAC *LookupEntry
}

// active is the snapshot requests are served from.
var active atomic.Pointer[snapshot]

// loadSnapshot reads and compiles every input in fsys. It returns an error when an
// input cannot be read at all and counts minor problems such as bad lines or
// references to unknown PACs.
func loadSnapshot(cfg StorageConfig, fsys fs.FS) (*snapshot, int, error) {
	problems := 0

	zones, p, err := ReadIPMaps(fsys, cfg.IPMapFile)
	problems += p
	if err != nil {
		return nil, problems, fmt.Errorf("zones file: %w", err)
	}
	routes, p, err := ReadRoutes(fsys, cfg.RouteMapFile)
	problems += p
	if err != nil {
		return nil, problems, fmt.Errorf("routes file: %w", err)
	}
	pacs, p, err := ReadPACTemplates(fsys, cfg.PACRoot)
	problems += p
	if err != nil {
		return nil, problems, fmt.Errorf("PAC directory: %w", err)
	}
	defaultPAC, err := loadDefaultPAC(cfg, fsys)
	if err != nil {
		return nil, problems, fmt.Errorf("default PAC: %w", err)
	}

	pacIndex := utils.MapFromArray(pacs, func(p *PACTemplate) string { return p.Filename })
	entries, p := buildLookupEntries(zones, pacIndex, cfg.ContactInfo)
	problems += p
	routeLUT, p := buildRouteLUT(routes, pacIndex, cfg.ContactInfo)
	problems += p

	return &snapshot{tree: buildLookupTree(entries, defaultPAC), routes: routeLUT, defaultPAC: defaultPAC}, problems, nil
}

// loadDefaultPAC compiles the PAC served when no zone matches.
func loadDefaultPAC(cfg StorageConfig, fsys fs.FS) (*LookupEntry, error) {
	pac, err := readPACTemplate(fsys, cfg.DefaultPACFile)
	if err != nil {
		return nil, err
	}
	// Name it like zones do (relative to pacRoot) when it lives there.
	if name, ok := strings.CutPrefix(cfg.DefaultPACFile, path.Clean(cfg.PACRoot)+"/"); ok {
		pac.Filename = name
	}
	entry, err := NewLookupEntry(&IPMap{IPNet: rootPrefix, Filename: pac.Filename}, pac, cfg.ContactInfo)
	if err != nil {
		return nil, err
	}
	entry.IsDefault = true
	return entry, nil
}

// loadAccepted loads the inputs in fsys and applies the acceptance rule: unreadable
// inputs are always rejected, minor problems only when IgnoreMinors is off.
func loadAccepted(cfg StorageConfig, fsys fs.FS, label string) (*snapshot, error) {
	snap, problems, err := loadSnapshot(cfg, fsys)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", label, err)
	}
	if problems > 0 && !cfg.IgnoreMinors {
		return nil, fmt.Errorf("%s has %d problem(s), see the log for details", label, problems)
	}
	if problems > 0 {
		log.Warnf("%s loaded with %d ignored problem(s) (ignoreMinors is set)", label, problems)
	}
	return snap, nil
}

// activate makes snap the snapshot requests are served from.
func activate(snap *snapshot) {
	active.Store(snap)
	log.Infof("The following IPLUT is now active:\n%s", IPLUT.Stringify(snap.tree))
}

// FindRoute returns the PAC configured for a static route path, or nil.
func FindRoute(route string) *LookupEntry {
	snap := active.Load()
	if snap == nil {
		return nil
	}
	return snap.routes[NormalizeRoute(route)]
}

// FindInLUT resolves the best matching lookup entry for the given IPv4 network
// and returns it together with the tree path that led to it. Anything that is
// not a valid IPv4 network gets the default PAC.
func FindInLUT(ipNet netip.Prefix) (*LookupEntry, []*LookupEntry) {
	snap := active.Load()
	if snap == nil {
		return nil, nil
	}

	if ipNet.IsValid() && ipNet.Addr().Is4() {
		if node, stack := IPLUT.Find(snap.tree, ipNet); node != nil {
			return node.Content, IPLUT.StackContent(stack)
		}
	}
	return snap.defaultPAC, []*LookupEntry{snap.defaultPAC}
}
