package native

import (
	"io/fs"
	"path/filepath"
)

// SourceMetadataCurrent covers adapters whose workspace is in
// a sidecar. Reuse the scanner's marker set and hashing, without reading
// conversation bodies or probing unrelated directories.
func SourceMetadataCurrent(host, root, rel, stored string, info fs.FileInfo) bool {
	path := filepath.Join(root, rel)
	base, clock, metadata := splitStamp(stored)
	if !filepath.IsLocal(rel) || !within(root, path) {
		return false
	}
	switch host {
	case "kiro", "kimi", "grok", "kilocode", "doubao", "gemini":
		if !realPath(path) {
			return false
		}
		if src, ok := kiroV3Location(path); host == "kiro" && ok && src.owner != "" {
			return false
		}
		current, changed, live := splitStamp(stamp(host, root, path, info))
		return base == current && metadata == live && (clock == "" || clock == changed)
	}
	if clock == "" {
		return true
	}
	if !realPath(path) {
		return false
	}
	current, changed, _ := splitStamp(stampedVersion(path, info))
	return base == current && clock == changed
}
