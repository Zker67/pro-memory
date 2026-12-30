package shared

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/nativememory"
	"github.com/Zker67/pro-memory/internal/project"
)

// Project patterns become concrete, individually revocable grants. Registering
// another project later must never expand an existing grant.
func (s *Service) grantPath(g Grant) (string, error) {
	const prefix = "<project>/"
	p := filepath.ToSlash(g.Path)
	if strings.HasPrefix(p, prefix) {
		rel := strings.TrimPrefix(p, prefix)
		if g.ProjectKey == "" || s.current.Root == "" || !filepath.IsLocal(rel) ||
			strings.ContainsAny(rel, "\\:") || slices.Contains(strings.Split(rel, "/"), "..") {
			return "", errSource
		}
		g.Path = filepath.Join(s.current.Root, filepath.FromSlash(rel))
	}
	if s.home != "" {
		if rel, err := filepath.Rel(s.home, g.Path); err == nil && filepath.IsLocal(rel) {
			return "", errSource
		}
	}
	if s.current.Root != "" && project.RootID(g.Path) == project.RootID(s.current.Root) {
		return "", errSource
	}
	return g.Path, nil
}

func checkAgent(id string) error {
	if id != "" && !slices.Contains(config.SourceIDs(), id) {
		return errors.New("未知的客户端 ID")
	}
	return nil
}

func (in NativeInput) query() nativememory.Query {
	return nativememory.Query{AnchorRef: in.AnchorRef, Kind: in.Kind, Sort: in.Sort, Days: in.Days, Query: in.Query, Offset: in.Offset, ScanOffset: in.ScanOffset, Limit: in.Limit}
}

func (in NativeInput) checked(page NativePage) (NativePage, error) {
	if in.Revision != "" && in.Revision != page.Revision {
		return NativePage{}, errors.New("原生资料已变化，请刷新后重新查看")
	}
	return page, nil
}

func (s *Service) NativeList(ctx context.Context, in NativeInput) (NativePage, error) {
	scope, err := s.nativeRange(in.Scope)
	if err != nil {
		return NativePage{}, err
	}
	s = s.WithNativeScope(scope)
	limit, err := pageLimit(in.Limit, in.Offset)
	if err != nil {
		return NativePage{}, err
	}
	if err := checkAgent(in.Agent); err != nil {
		return NativePage{}, err
	}
	q := in.query()
	if !q.ValidFilters() {
		return NativePage{}, errRange
	}
	if in.ScanOffset < 0 || (in.ScanOffset > 0 && in.Grant == "") {
		return NativePage{}, errors.New("继续扫描需要指定原来的来源与有效扫描位置")
	}
	if in.Grant != "" {
		g, err := s.grant(ctx, in.Grant)
		if err != nil {
			return NativePage{}, err
		}
		if in.Agent != "" && g.Agent != in.Agent {
			return NativePage{}, errSource
		}
		q.Limit = limit
		page, err := nativememory.List(ctx, g, q)
		if err != nil {
			return NativePage{}, err
		}
		if live, err := s.grant(ctx, g.ID); err != nil || live != g {
			return NativePage{}, errSource
		}
		for i := range page.Items {
			s.editFlags(g, &page.Items[i])
		}
		return in.checked(page)
	}
	if in.Query != "" && (strings.TrimSpace(in.Query) == "" || !utf8.ValidString(in.Query) || utf8.RuneCountInString(in.Query) > 256 || strings.IndexByte(in.Query, 0) >= 0) {
		return NativePage{}, errRange
	}
	if _, err := s.config(); err != nil {
		return NativePage{}, err
	}
	matches, err := s.nativeMatches(ctx, in.Agent, q)
	if err != nil {
		return NativePage{}, err
	}
	if err = matches.verify(ctx, s); err != nil {
		return NativePage{}, err
	}
	out := matches.NativePage
	if err := out.Paginate(in.Offset, limit, in.AnchorRef); err != nil {
		return NativePage{}, err
	}
	return in.checked(out)
}

// Keep one source snapshot until the caller is ready to send the page. A
// unified search can spend time loading history after reading documents.
type nativeSnapshot struct {
	NativePage
	agent  string
	grants []Grant
}

func (m *nativeSnapshot) verify(ctx context.Context, s *Service) error {
	if len(m.grants) > 0 {
		live, err := s.nativeSettings(ctx, m.agent)
		if err != nil {
			return err
		}
		if !slices.Equal(m.grants, live.Grants) {
			return errSource
		}
	}
	if _, err := s.config(); err != nil {
		return err
	}
	return ctx.Err()
}

// A temporarily missing path must not hide matches from other clients.
func (s *Service) nativeMatches(ctx context.Context, agent string, q nativememory.Query) (nativeSnapshot, error) {
	out := nativeSnapshot{NativePage: NativePage{Items: []NativeItem{}}, agent: agent}
	state, err := s.nativeSettings(ctx, agent)
	if err != nil {
		return out, err
	}
	// Keep source order stable even if the disk finishes out of order.
	out.grants = state.Grants
	out.CodexStatus = state.CodexStatus
	out.GrokStatus = state.GrokStatus
	out.DiscoveryIncomplete = state.DiscoveryIncomplete
	grants := state.Grants
	results := make([]NativePage, len(grants))
	jobs := make(chan int, len(grants))
	for i := range grants {
		jobs <- i
	}
	close(jobs)
	var wg sync.WaitGroup
	for range min(3, len(grants)) {
		wg.Go(func() {
			for i := range jobs {
				if ctx.Err() != nil {
					return
				}
				page, err := nativememory.Scan(ctx, grants[i], q.Query)
				if err != nil {
					results[i].Unavailable = 1
					continue
				}
				results[i] = page
			}
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nativeSnapshot{}, err
	}
	seen := map[string]bool{}
	for i, page := range results {
		// Bound offline diagnostics without discarding continuation cursors
		// for sources later in the configured order.
		if page.NextScanOffset > 0 || (page.Unavailable > 0 || page.Skipped > 0) && len(out.NativeGaps) < 8 {
			g := grants[i]
			out.NativeGaps = append(out.NativeGaps, NativeGap{Agent: g.Agent, Grant: g.ID, NextScanOffset: page.NextScanOffset, Unavailable: page.Unavailable > 0, Skipped: page.Skipped})
		}
		out.Unavailable += page.Unavailable
		out.Skipped += page.Skipped + max(0, page.Total-len(page.Items))
		for _, item := range page.Items {
			key := item.DedupeKey()
			if key != "" && seen[key] {
				continue
			}
			seen[key] = true
			s.editFlags(grants[i], &item)
			out.Items = append(out.Items, item)
		}
	}
	out.Filter(q)
	return out, nil
}
