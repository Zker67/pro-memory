package store

import "github.com/Zker67/pro-memory/internal/config"

// Filter by the client name across its authorized accounts. Never replace
// the grant key on a stored row, selection, or session reference.
func matchesHistoryHost(key, filter string) bool {
	return filter == "" || key == filter || config.SourceBase(key) == filter
}

func hasHistoryGrant(roots map[string]string, filter string) bool {
	if filter == "" || roots[filter] != "" {
		return true
	}
	for k, root := range roots {
		if root != "" && matchesHistoryHost(k, filter) {
			return true
		}
	}
	return false
}

func historyGrants(roots map[string]string, filter string) map[string]string {
	if filter == "" {
		return roots
	}
	selected := make(map[string]string)
	for k, root := range roots {
		if root != "" && matchesHistoryHost(k, filter) {
			selected[k] = root
		}
	}
	return selected
}
