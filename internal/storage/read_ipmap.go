package storage

import (
	"fmt"
	"io/fs"
	"net/netip"
	"strconv"

	"github.com/gofiber/fiber/v2/log"
	"github.com/timeforaninja/pacserver/pkg/utils"
)

// ReadIPMaps loads and parses the zone CSV file into structured rows.
func ReadIPMaps(fsys fs.FS, name string) ([]*IPMap, int, error) {
	maps, problems, err := readCSVFile(fsys, name, parseIPMapLine)
	return dropDuplicateZones(maps), problems, err
}

// parseIPMapLine converts one CSV row into an IPMap entry; blank and comment lines yield nil.
func parseIPMapLine(line string) (*IPMap, error) {
	fields, err := splitCSVLine(line)
	if err != nil || fields == nil {
		return nil, err
	}

	if len(fields) < 3 || len(fields) > 4 {
		return nil, fmt.Errorf("invalid number of fields, expected 3-4 but got %d", len(fields))
	}

	// Convert the textual range into a normalized IP network for later tree construction.
	ipNet, err := parseZonePrefix(fields[0], fields[1])
	if err != nil {
		return nil, fmt.Errorf("unable to parse IP: %w", err)
	}

	newMap := &IPMap{
		IPNet:    ipNet,
		Filename: utils.NormalizePath(fields[2]),
	}
	if len(fields) == 4 {
		newMap.Comment = fields[3]
	}

	return newMap, nil
}

// parseZonePrefix builds the masked IPv4 network for a zone row.
func parseZonePrefix(ipStr, bitsStr string) (netip.Prefix, error) {
	addr, err := netip.ParseAddr(ipStr)
	if err != nil {
		return netip.Prefix{}, err
	}
	if !addr.Is4() {
		return netip.Prefix{}, fmt.Errorf("%q is not an IPv4 address", ipStr)
	}
	bits, err := strconv.Atoi(bitsStr)
	if err != nil {
		return netip.Prefix{}, fmt.Errorf("prefix length %q is not an integer", bitsStr)
	}
	// Prefix rejects lengths outside 0-32 and masks the host bits.
	return addr.Prefix(bits)
}

// dropDuplicateZones keeps the last definition of every network and warns about the
// earlier ones. Duplicates are operator mistakes, not broken input, so they are not
// counted as problems.
func dropDuplicateZones(maps []*IPMap) []*IPMap {
	last := make(map[netip.Prefix]*IPMap, len(maps))
	for _, m := range maps {
		last[m.IPNet] = m
	}

	res := make([]*IPMap, 0, len(last))
	for _, m := range maps {
		if winner := last[m.IPNet]; winner != m {
			log.Warnf("Zone %s is defined more than once; using %s, ignoring %s", m.IPNet, winner.Filename, m.Filename)
			continue
		}
		res = append(res, m)
	}
	return res
}
