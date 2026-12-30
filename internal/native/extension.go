package native

import (
	"context"
	"path/filepath"
	"strings"
)

// A source may have more than one storage format (OpenCode in particular).
// Both notification routing and full sweeps use this same adapter selection.
type extensionParser func(context.Context, string, string, string, Cursor, int64, func(Record) error) (Cursor, error)
type adapter struct {
	match func(string, string) bool
	parse extensionParser
}

var adapters = []adapter{
	{matchAlma, parseAlma},
	{matchFinch, parseFinch},
	{matchKiroV3, parseKiroV3},
	{matchDBSource, parseDBSource},
	{matchLineSource, parseLineSource},
	{matchExportSource, parseExportSource},
	{matchCLISource, parseCLISource},
	{matchAgentSource, parseAgentSource},
	{matchVendorSource, parseVendorSource},
	{matchDesktopSource, parseDesktopSource},
}

func extension(host, path string) extensionParser {
	for _, a := range adapters {
		if a.match(host, path) {
			return a.parse
		}
	}
	return nil
}
func matchExtension(host, path string) bool { return extension(host, path) != nil }
func parseExtension(ctx context.Context, host, path, root string, start Cursor, size int64, emit func(Record) error) (Cursor, error) {
	p := extension(host, path)
	if p == nil {
		return start, errExtraFormat
	}
	return p(ctx, host, path, root, start, size, emit)
}
func extensionLines(host, path string) bool {
	if matchKiroV3(host, path) {
		return false
	}
	if matchExportSource(host, path) {
		return exportLinesFile(host, path)
	}
	return (host == "kiro" || host == "codebuddy" || host == "grok" || matchLineSource(host, path)) && strings.EqualFold(filepath.Ext(path), ".jsonl")
}
