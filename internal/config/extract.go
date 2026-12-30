package config

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// ExtractEnabled is the client-wide extraction switch, including additional
// accounts. It grants neither filesystem access nor permission to run Hooks.
func (c CollectorConfig) ExtractEnabled(host string) bool {
	base := strings.ToLower(strings.TrimSpace(SourceBase(host)))
	return !slices.Contains(c.ExtractDisabled, base)
}

// ExtractRoots is the subset of readable directories eligible for dispatch.
func (c CollectorConfig) ExtractRoots() map[string]string {
	roots := c.ActiveRoots()
	maps.DeleteFunc(roots, func(host, _ string) bool { return !c.ExtractEnabled(host) })
	return roots
}

func normalizeExtractDisabled(hosts []string) []string {
	out := slices.Clone(hosts)
	for i, host := range out {
		out[i] = strings.ToLower(strings.TrimSpace(host))
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func (c *CollectorConfig) setExtractEnabled(host, value string) error {
	id, ok := normalizeSource(host)
	if !ok {
		return fmt.Errorf("invalid collector extraction host %q", host)
	}
	switch strings.ToLower(value) {
	case "false":
		c.ExtractDisabled = normalizeExtractDisabled(append(slices.Clone(c.ExtractDisabled), id))
	case "true":
		c.ExtractDisabled = slices.DeleteFunc(normalizeExtractDisabled(c.ExtractDisabled), func(s string) bool { return s == id })
	default:
		return fmt.Errorf("collector.extract.%s requires true or false", id)
	}
	return nil
}
