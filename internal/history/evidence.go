package history

import (
	"context"
	"strings"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/redact"
	"github.com/Zker67/pro-memory/internal/store"
)

type PromptEvidence struct {
	Agent, Body, Version string
	Truncated            bool
}

// Evidence is always limited to this workspace. Resolve grants and project
// first, then read just the direct user turn. No title or surrounding messages
// are needed for review, and the caller cannot use a different project's ID.
func (r *Reader) Evidence(ctx context.Context, projectKey, ref string, id int64) (PromptEvidence, error) {
	if projectKey == "" || r.current.Key != projectKey || len(ref) != 35 || !strings.HasPrefix(ref, "h1_") || id <= 0 {
		return PromptEvidence{}, errMissing
	}
	return withAccess(ctx, r, Filter{Scope: "project", Project: projectKey}, func(st *store.Store, a *access) (PromptEvidence, error) {
		t, err := a.resolve(ctx, st, store.HistoryRequest{Session: ref, MessageID: id, MetadataOnly: true})
		if err != nil {
			return PromptEvidence{}, err
		}
		body, version, err := st.AgentPrompt(ctx, a.roots, t, id)
		if err != nil {
			return PromptEvidence{}, errMissing
		}
		excerpt, next := chunk(redact.Sanitize(body), 0, 1000)
		return PromptEvidence{Agent: config.SourceBase(t.Host), Body: excerpt, Version: version, Truncated: next > 0}, nil
	})
}
