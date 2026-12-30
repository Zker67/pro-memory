package shared

import (
	"context"

	"github.com/Zker67/pro-memory/internal/redact"
	"github.com/Zker67/pro-memory/internal/store"
)

// NativeConclusions is a trusted desktop lookup. Browsing other projects
// never expands citation access. Resolve the exact document again after the
// query so a change or revocation cannot redirect an old reader to new facts.
func (s *Service) NativeConclusions(ctx context.Context, grant, ref, version string, limit, offset int) (FactPage, error) {
	if s.current.Key == "" {
		return FactPage{}, errProject
	}
	n, err := pageLimit(limit, offset)
	if err != nil {
		return FactPage{}, err
	}
	local := s.WithNativeScope("project")
	if _, err := local.config(); err != nil {
		return FactPage{}, err
	}
	if grant == "" || ref == "" || version == "" {
		return FactPage{}, errSource
	}
	st, err := local.reader()
	if err != nil {
		return FactPage{}, err
	}
	var page store.FactPage
	if st != nil {
		page, err = st.NativeConclusions(ctx, local.current.Key, grant, ref, version, n, offset)
		st.Close()
		if err != nil {
			return FactPage{}, safeError(err)
		}
	}
	doc, err := local.NativeRead(ctx, ReadInput{Grant: grant, Ref: ref, Chars: 1})
	if err != nil || doc.Version != version || (doc.Kind != "memory" && doc.Kind != "summary") {
		return FactPage{}, errSource
	}
	out := FactPage{Items: []Entry{}, Total: page.Total}
	for _, f := range page.Facts {
		out.Items = append(out.Items, Entry{ID: f.ID, Version: store.SharedVersion(f), Scope: f.Scope, ProjectKey: f.ProjectKey,
			Category: f.Category, Content: redact.Sanitize(f.Content), Origin: origin(f.Source), UpdatedAt: f.UpdatedAt})
	}
	if page.HasMore {
		out.NextOffset = offset + len(out.Items)
	}
	return out, ctx.Err()
}
