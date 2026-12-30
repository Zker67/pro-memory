package historysource

import (
	"context"
	"path/filepath"
	"slices"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/native"
	"github.com/Zker67/pro-memory/internal/store"
)

// ToolsTimeout bounds both acquisition of a read-only index and source reads.
const ToolsTimeout = 2 * time.Second

// ToolsSupported reports format support, not permission to read a source.
func ToolsSupported(host string) bool {
	return native.ToolSummarySupported(config.SourceBase(host))
}

// Tools reads only the verified origins of one visible session. Callers own
// the read-only store and must recheck live grants after the read completes.
// No tool contents are added to history, search or consolidation.
func Tools(ctx context.Context, reader *store.Store, roots map[string]string, t store.HistoryThread) (native.ToolSummary, error) {
	ctx, cancel := context.WithTimeout(ctx, ToolsTimeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return native.ToolSummary{}, err
	}
	host := config.SourceBase(t.Host)
	unassigned := t.Project == store.HistoryUnassigned && (host == "grok_bot" || host == "doubao" || host == "alma")
	if reader == nil || !ToolsSupported(t.Host) || (!unassigned && !filepath.IsAbs(t.Project)) || t.Session == "" {
		return native.ToolSummary{}, store.ErrHistoryUnavailable
	}
	sources, err := reader.HistorySources(ctx, roots, t)
	if err != nil {
		return native.ToolSummary{}, err
	}
	if len(sources) == 0 || sources[0].Restricted || sources[0].Project != t.Project {
		return native.ToolSummary{}, store.ErrHistoryUnavailable
	}
	dir, err := openHistoryRoot(roots[t.Host])
	if err != nil {
		return native.ToolSummary{}, store.ErrHistoryUnavailable
	}
	defer dir.Close()
	var inputs []native.ToolInput
	files := toolSnapshots{dir: dir, remaining: 32 << 20}
	defer files.close()
	partial := len(sources) >= 8
	for _, src := range sources {
		if err := ctx.Err(); err != nil {
			return native.ToolSummary{}, err
		}
		input, err := files.input(reader, roots[t.Host], host, t.Project, src)
		if err != nil {
			return native.ToolSummary{}, err
		}
		if input == nil {
			partial = true
			continue
		}
		inputs = append(inputs, *input)
	}
	if len(inputs) == 0 {
		return native.ToolSummary{}, store.ErrHistoryUnavailable
	}
	summary, err := native.SummarizeTools(ctx, host, t.Session, t.Project, inputs)
	if ctx.Err() != nil {
		return native.ToolSummary{}, ctx.Err()
	}
	if err != nil {
		return native.ToolSummary{}, store.ErrHistoryUnavailable
	}
	for _, check := range files.checks {
		if !check() {
			return native.ToolSummary{}, store.ErrHistoryUnavailable
		}
	}
	// A source can be withdrawn, reassigned or hidden while the bounded
	// reader runs, even without another modification to the file.
	live, err := reader.HistorySources(ctx, roots, t)
	if ctx.Err() != nil {
		return native.ToolSummary{}, ctx.Err()
	}
	if err != nil || !slices.Equal(live, sources) {
		return native.ToolSummary{}, store.ErrHistoryUnavailable
	}
	summary.Partial = summary.Partial || partial
	return summary, nil
}
