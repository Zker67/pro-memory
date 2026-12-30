package shared

import (
	"context"
	"errors"
	"strings"

	"github.com/Zker67/pro-memory/internal/history"
	"github.com/Zker67/pro-memory/internal/store"
)

// Trace is intentionally confined to the project owning the evidence. A
// globally visible fact does not grant access to the originating conversation.
func (s *Service) Trace(ctx context.Context, in TraceInput) (TracePage, error) {
	out := TracePage{Items: []TraceHit{}}
	if s.current.Key == "" {
		return out, errProject
	}
	if (in.ID == "") == (in.Session == "") || len(in.ID) > 256 || strings.TrimSpace(in.ID) != in.ID ||
		in.MessageID < 0 || in.ID != "" && in.MessageID != 0 || in.Limit < 0 || in.Limit > 20 || in.Offset < 0 ||
		in.Session != "" && (len(in.Session) != 35 || !strings.HasPrefix(in.Session, "h1_") || strings.Trim(in.Session[3:], "0123456789abcdef") != "") {
		return out, errors.New("请指定事实 ID 或当前项目的会话引用，消息号需与会话一起使用，每页最多 20 条")
	}
	if in.Limit == 0 {
		in.Limit = 5
	}
	if _, err := s.config(); err != nil {
		return out, err
	}
	st, err := s.reader()
	if err != nil || st == nil {
		return out, err
	}
	defer st.Close()
	var links []store.FactEvidence
	if in.Session != "" && in.MessageID == 0 {
		links, err = st.SessionFactEvidence(ctx, s.current.Key, in.Session, in.Limit+1, in.Offset)
	} else if in.Session != "" {
		links, err = st.MessageFactEvidence(ctx, s.current.Key, in.Session, in.MessageID, in.Limit+1, in.Offset)
	} else {
		links, err = st.FactEvidence(ctx, s.current.Key, in.ID, in.MessageID, in.Limit+1, in.Offset)
	}
	if err != nil {
		return out, safeError(err)
	}
	if len(links) > in.Limit {
		out.NextOffset = in.Offset + in.Limit
		links = links[:in.Limit]
	}
	var grants []string
	for _, e := range links {
		if ctx.Err() != nil {
			return TracePage{}, ctx.Err()
		}
		if in.Session != "" && in.Session != e.Session {
			continue
		}
		hit, err := s.liveEvidence(ctx, e)
		if err == nil && e.Kind != "native" {
			err = st.CheckHistoryEvidence(ctx, e)
		}
		if err != nil {
			if ctx.Err() != nil {
				return TracePage{}, ctx.Err()
			}
			out.Unavailable++
			continue
		}
		if in.Session != "" {
			facts, err := s.Search(ctx, SearchInput{ID: e.FactID, Limit: 1})
			if err != nil {
				return TracePage{}, err
			}
			if len(facts.Items) == 0 {
				continue
			}
			hit.Snippet, _ = shortMatch(facts.Items[0].Content, "")
		}
		if hit.Grant != "" {
			grants = append(grants, hit.Grant)
		}
		out.Items = append(out.Items, hit)
	}
	// A stale session reference cannot be used to count related facts after
	// revocation, even when no snippets on this page are still available.
	if in.Session != "" && len(links) > 0 {
		r, err := history.NewPinned(s.home, s.current, "project")
		if err != nil {
			return TracePage{}, err
		}
		if _, err = r.Inspect(ctx, history.InspectInput{Filter: history.Filter{Project: s.current.Key}, Session: in.Session}); err != nil {
			return TracePage{Items: []TraceHit{}}, ctx.Err()
		}
	}
	if err := s.checkVisibility(ctx, grants); err != nil {
		return TracePage{}, err
	}
	return out, nil
}

func (s *Service) liveEvidence(ctx context.Context, e store.FactEvidence) (TraceHit, error) {
	hit := TraceHit{CharOffset: e.CharOffset, ID: e.FactID, Kind: e.Kind, Session: e.Session, MessageID: e.MessageID, Grant: e.NativeGrant, Ref: e.NativeRef, Agent: e.Agent}
	if e.Kind == "batch" || e.CharOffset > 0 {
		r, err := history.NewPinned(s.home, s.current, "project")
		if err != nil {
			return TraceHit{}, err
		}
		page, err := r.Context(ctx, history.ContextInput{Filter: history.Filter{Project: s.current.Key}, Session: e.Session, MessageID: e.MessageID, CharOffset: e.CharOffset, ReadBudget: history.ReadBudget{MaxChars: 200, MessageChars: 160}})
		if err != nil || len(page.Messages) != 1 || page.Messages[0].MessageID != e.MessageID {
			return TraceHit{}, errSource
		}
		hit.Snippet = page.Messages[0].Body
		return hit, nil
	}
	p := Proposal{ProjectKey: s.current.Key, Session: e.Session, MessageID: e.MessageID, NativeGrant: e.NativeGrant, NativeRef: e.NativeRef}
	if err := s.resolveEvidence(ctx, &p); err != nil || p.SourceVersion != e.SourceVersion || p.Agent != e.Agent {
		return TraceHit{}, errSource
	}
	if e.Kind == "native" {
		hit.Version = p.SourceVersion
	}
	hit.Snippet, _ = shortMatch(p.Evidence, "")
	return hit, nil
}
