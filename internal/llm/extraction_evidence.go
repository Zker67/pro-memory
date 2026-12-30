package llm

import (
	"context"
	"strings"

	"github.com/Zker67/pro-memory/internal/collector"
	"github.com/Zker67/pro-memory/internal/nativeclaim"
	"github.com/Zker67/pro-memory/internal/store"
)

// Resolve lineage only for an applied incremental batch. Preserve individual
// rows behind a merged user message. An intermediate assistant turn retained
// only for file routing is not transcript evidence.
func (c *Consolidator) extractionBatch(ctx context.Context, project string, turns []collector.Message, parsed ConsolidationOutput) (*store.ExtractionBatch, error) {
	if len(turns) == 0 || len(parsed.AddFacts)+len(parsed.Supersede) == 0 {
		return nil, nil
	}
	var rows []nativeclaim.Row
	lines := make(map[string]bool)
	for _, m := range turns {
		if m.Source != "native" || m.Project.Key != project || len(m.NativeRows) == 0 {
			continue
		}
		switch m.Role {
		case "user":
			rows = append(rows, m.NativeRows...)
			for line := range strings.SplitSeq(m.Text, "\n") {
				lines[strings.TrimSpace(line)] = true
			}
		case "assistant":
			rows = append(rows, m.NativeRows[len(m.NativeRows)-1])
		}
	}
	return c.store.ExtractionInputs(ctx, project, rows, lines)
}
