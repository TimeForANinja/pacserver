package utils

import (
	"path"
	"strings"
)

// NormalizePath turns a file reference into a clean, slash-separated path so the
// same name matches on every platform and inside an fs.FS.
func NormalizePath(p string) string {
	// replace all windows separators with unix, so all seps should be slashes
	return path.Clean(strings.ReplaceAll(p, "\\", "/"))
}
