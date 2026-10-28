package storage

import (
	"fmt"
	"io/fs"
	"strings"

	"github.com/timeforaninja/pacserver/pkg/utils"
)

// ReadRoutes loads exact URL-path to PAC mappings from a CSV file.
func ReadRoutes(fsys fs.FS, name string) ([]*RouteMap, int, error) {
	return readCSVFile(fsys, name, parseRouteLine)
}

// parseRouteLine converts one CSV row into a RouteMap; blank and comment lines yield nil.
func parseRouteLine(line string) (*RouteMap, error) {
	fields, err := splitCSVLine(line)
	if err != nil || fields == nil {
		return nil, err
	}

	if len(fields) < 2 || len(fields) > 3 {
		return nil, fmt.Errorf("invalid number of fields, expected 2-3 but got %d", len(fields))
	}

	route := NormalizeRoute(fields[0])
	if route == "/" {
		return nil, fmt.Errorf("route must not be empty or /")
	}
	if fields[1] == "" {
		return nil, fmt.Errorf("PAC file must not be empty")
	}

	m := &RouteMap{Route: route, Filename: utils.NormalizePath(fields[1])}
	if len(fields) == 3 {
		m.Comment = fields[2]
	}
	return m, nil
}

// NormalizeRoute turns a request or configured path into the lookup key used by
// the route table: one leading slash, no trailing slash, lower case.
func NormalizeRoute(path string) string {
	return strings.ToLower("/" + strings.Trim(strings.TrimSpace(path), "/"))
}
