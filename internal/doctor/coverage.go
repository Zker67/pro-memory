package doctor

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Zker67/pro-memory/internal/collector"
	"github.com/Zker67/pro-memory/internal/hook"
	"github.com/Zker67/pro-memory/internal/store"
)

const (
	coverageDays        = 7
	minCoverageSessions = 3
)

func buildHostCoverageCheck(wake collector.WakeAdapter, st *store.Store, hosts []hook.HostStatus) Check {
	check := Check{Name: "host_coverage", Status: "ok"}
	skip := func(reason string) Check {
		check.Detail = "skipped: " + reason
		return check
	}
	if !wake.Available() {
		return skip("Wake DB not found")
	}
	if st == nil {
		return skip("state.db unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Millisecond)
	defer cancel()
	since := time.Now().Add(-coverageDays * 24 * time.Hour)
	sessions, err := wake.ActiveHostSessionIDs(coverageDays)
	if err != nil {
		return skip("Wake sessions unavailable (locked, timed out or incompatible schema)")
	}
	var active []string
	var disabled []string
	for _, h := range hosts {
		if h.Disabled {
			disabled = append(disabled, h.Host)
			continue
		}
		if h.Installed && len(sessions[h.Host]) > 0 {
			active = append(active, h.Host)
		}
	}
	if len(active) == 0 {
		if len(disabled) > 0 {
			return skip(fmt.Sprintf("no active main sessions for enabled hooks in the last %dd (disabled: %s)", coverageDays, strings.Join(disabled, ", ")))
		}
		return skip(fmt.Sprintf("no active main sessions for installed hooks in the last %dd", coverageDays))
	}
	evidence, err := st.HookActivitySince(ctx, since)
	if err != nil {
		return skip("hook history unavailable (locked, timed out or incompatible schema)")
	}
	// inject_state is keyed only by native session id. Do not attribute
	// collisions between hosts, including disabled hosts, to either one.
	hostCount := make(map[string]int)
	for _, ids := range sessions {
		for _, id := range ids {
			hostCount[id]++
		}
	}
	var parts, adoption []string
	for _, host := range active {
		ids := sessions[host]
		matched := 0
		var unambiguous []string
		for _, id := range ids {
			if evidence.SessionIDs[id] {
				matched++
				if hostCount[id] == 1 {
					unambiguous = append(unambiguous, id)
				}
			}
		}
		part := fmt.Sprintf("%s=%d/%d", host, matched, len(ids))
		if matched == 0 {
			switch {
			case evidence.Captures[host] > 0:
				part += fmt.Sprintf(" (captures=%d, check session IDs)", evidence.Captures[host])
			case len(ids) < minCoverageSessions:
				part += " (small sample)"
			default:
				check.Status = "warn"
				part += " (installed but no hook records)"
			}
		}
		parts = append(parts, part)
		counts, err := st.RecallAdoption(ctx, unambiguous)
		switch {
		case err != nil:
			adoption = append(adoption, host+"=unavailable")
		case counts.Attributed == 0:
			adoption = append(adoption, host+"=n/a")
		default:
			adoption = append(adoption, fmt.Sprintf("%s=%d/%d (%.1f%%)", host, counts.Used, counts.Attributed, 100*float64(counts.Used)/float64(counts.Attributed)))
		}
	}
	check.Detail = fmt.Sprintf("last %dd: %s", coverageDays, strings.Join(parts, ", "))
	check.Detail += "; active session ledger (used/attributed): " + strings.Join(adoption, ", ")
	if check.Status == "warn" {
		check.Detail += "; check host settings and trust in /hooks (Codex), or enable PRO_MEMORY_HOOK_TRACE=1"
	}
	return check
}
