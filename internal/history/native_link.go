package history

import (
	"context"

	"github.com/Zker67/pro-memory/internal/store"
)

// ThreadOrigin is private to the local cross-reader, never sent to a tool.
type ThreadOrigin struct{ Ref, Root string }

// MatchNativeThread resolves only an unambiguous, visible thread. A single
// native identifier can occur in several directories, so check uniqueness
// before projecting onto the caller's workspace. Never return the raw ID.
func (r *Reader) MatchNativeThread(ctx context.Context, agent, session string) (ThreadOrigin, error) {
	if agent == "" || session == "" {
		return ThreadOrigin{}, errMissing
	}
	return withAccess(ctx, r, Filter{Agent: agent}, func(st *store.Store, a *access) (ThreadOrigin, error) {
		q := store.HistoryRequest{Host: agent, Session: session, MetadataOnly: true, Limit: 2,
			Accept: func(_, id, _ string) bool { return id == session },
		}
		rows, total, err := st.AgentHistory(ctx, a.roots, q)
		if err != nil {
			return ThreadOrigin{}, err
		}
		if total != 1 || len(rows) != 1 || a.key(rows[0].Project) == "" {
			return ThreadOrigin{}, errMissing
		}
		return ThreadOrigin{Ref: rows[0].HistoryReference(), Root: a.roots[rows[0].Host]}, nil
	})
}
