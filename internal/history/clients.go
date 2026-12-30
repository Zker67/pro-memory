package history

import (
	"context"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/historysource"
	"github.com/Zker67/pro-memory/internal/store"
)

// Clients exposes only the already visible session projections. Client
// discovery does not probe installations, read files or expose account keys.
func (r *Reader) Clients(ctx context.Context, in ClientsInput) (ClientPage, error) {
	if err := bounds(in.Offset, in.Limit); err != nil {
		return ClientPage{}, err
	}
	if in.Limit == 0 {
		in.Limit = 10
	}
	return withAccess(ctx, r, in.Filter, func(s *store.Store, a *access) (ClientPage, error) {
		counts, err := s.HistoryClientCounts(ctx, a.roots, a.filter.Agent, a.accept(""), in.IncludeDuplicates)
		if err != nil {
			return ClientPage{}, err
		}
		combined := make(map[string]store.HistoryClientCount)
		for grant, part := range counts {
			id := config.SourceBase(grant)
			c := combined[id]
			c.Sessions += part.Sessions
			c.Messages += part.Messages
			c.LastTS = max(c.LastTS, part.LastTS)
			combined[id] = c
		}
		page := ClientPage{Scope: a.filter.Scope, Clients: []Client{}}
		for _, source := range config.Sources() {
			c, ok := combined[source.ID]
			if !ok {
				continue
			}
			page.Total++
			if page.Total <= in.Offset || len(page.Clients) >= in.Limit {
				continue
			}
			page.Clients = append(page.Clients, Client{Agent: source.ID, Name: source.Name, Sessions: c.Sessions, Messages: c.Messages, LastTS: c.LastTS, ToolsSupported: historysource.ToolsSupported(source.ID)})
		}
		page.Offset = min(page.Total, in.Offset)
		if end := page.Offset + len(page.Clients); end < page.Total {
			page.NextOffset = end
		}
		return page, nil
	})
}
