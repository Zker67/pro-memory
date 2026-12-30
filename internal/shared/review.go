package shared

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/Zker67/pro-memory/internal/ops"
	"github.com/Zker67/pro-memory/internal/redact"
	"github.com/Zker67/pro-memory/internal/store"
)

func (s *Service) Suggest(ctx context.Context, in SuggestInput) (Receipt, error) {
	if s.current.Key == "" {
		return Receipt{}, errProject
	}
	settings, err := s.storedSettings(ctx)
	if err != nil {
		return Receipt{}, err
	}
	if !settings.Enabled {
		return Receipt{}, errPolicy
	}
	if _, err = s.config(); err != nil {
		return Receipt{}, err
	}
	st, err := s.writer()
	if err != nil {
		return Receipt{}, err
	}
	defer st.Close()
	if err = s.writable(st, false); err != nil {
		return Receipt{}, err
	}
	p := Proposal{Scope: in.Scope, ProjectKey: s.current.Key, Category: in.Category, Content: strings.TrimSpace(in.Content), TargetID: in.TargetID, TargetVersion: in.TargetVersion}
	if p.Scope == "" {
		p.Scope = store.ScopeProject
	}
	if p.Scope != store.ScopeGlobal && p.Scope != store.ScopeProject {
		return Receipt{}, errScope
	}
	if p.Content == "" || !utf8.ValidString(p.Content) || utf8.RuneCountInString(p.Content) > store.MaxFactRunes || strings.ContainsAny(p.Content, "\x00\r\n") || redact.Sanitize(p.Content) != p.Content {
		return Receipt{}, errors.New("记忆应为不含敏感信息的单行结论，最多 240 字")
	}
	if (p.TargetID == "") != (p.TargetVersion == "") || len(p.TargetID) > 256 || len(p.TargetVersion) > 128 {
		return Receipt{}, errConflict
	}
	if p.Category == "" {
		switch {
		case p.TargetID != "":
			f, err := st.GetFact(p.TargetID)
			if err != nil || f.Scope != p.Scope || f.Scope == store.ScopeProject && f.ProjectKey != s.current.Key {
				return Receipt{}, errConflict
			}
			p.Category = f.Category
		case p.Scope == store.ScopeGlobal:
			p.Category = "preference"
		default:
			p.Category = "fact"
		}
	}
	if !store.IsFactCategory(p.Category) {
		return Receipt{}, errors.New("不支持的记忆类别")
	}
	if err = s.bindEvidence(ctx, &p, in); err != nil {
		return Receipt{}, err
	}
	if err = checkPreference(st, p); err != nil {
		return Receipt{}, err
	}
	if err = s.pinSource(ctx, st, p.NativeGrant); err != nil {
		return Receipt{}, err
	}
	saved, err := st.SubmitShared(ctx, p)
	if err != nil {
		return Receipt{}, safeError(err)
	}
	// A revoked history root or a missing native file cannot be detected
	// inside SQLite. Only recheck if replay actually found a different
	// citation. Retire that exact pending ID, never an intervening decision.
	if saved.Status == store.SharedPending && (saved.Session != p.Session || saved.MessageID != p.MessageID || saved.NativeGrant != p.NativeGrant || saved.NativeRef != p.NativeRef) && s.verifyEvidence(ctx, saved) != nil {
		if err = ctx.Err(); err != nil {
			return Receipt{}, err
		}
		saved, err = st.ReplaceStaleShared(ctx, p, saved.ID)
		if err != nil {
			return Receipt{}, safeError(err)
		}
	}
	return Receipt{ID: saved.ID, Status: saved.Status}, nil
}

func (s *Service) Proposals(ctx context.Context, status string, limit, offset int) (ProposalPage, error) {
	out := ProposalPage{Items: []Proposal{}}
	if s.current.Key == "" {
		return out, errProject
	}
	limit, err := pageLimit(limit, offset)
	if err != nil {
		return out, err
	}
	switch status {
	case "":
		status = store.SharedPending
	case "all", store.SharedAccepted, store.SharedPending, store.SharedRejected:
	default:
		return out, errors.New("无效的审核状态")
	}
	st, err := s.reader()
	if err != nil || st == nil {
		return out, err
	}
	defer st.Close()
	items, total, err := st.ListShared(ctx, status, s.current.Key, limit, offset)
	if err != nil {
		return out, safeError(err)
	}
	out.Total = total
	for _, p := range items {
		// Queue previews should not have to read large or unavailable sources.
		out.Items = append(out.Items, withoutEvidence(p))
	}
	if offset+len(items) < total {
		out.NextOffset = offset + len(items)
	}
	return out, nil
}

func withoutEvidence(p Proposal) Proposal {
	p.Evidence, p.EvidenceHash, p.SourceVersion = "", "", ""
	p.NativeGrant, p.NativeRef, p.Session, p.MessageID = "", "", "", 0
	return p
}

func (s *Service) lookup(ctx context.Context, st *store.Store, id string) (Proposal, error) {
	if s.current.Key == "" {
		return Proposal{}, errProject
	}
	p, err := st.SharedByID(ctx, id)
	if err != nil || p.ProjectKey != s.current.Key {
		return Proposal{}, errConflict
	}
	return p, nil
}

func (s *Service) Proposal(ctx context.Context, id string) (Proposal, error) {
	st, err := s.reader()
	if err != nil {
		return Proposal{}, err
	}
	if st == nil {
		return Proposal{}, errConflict
	}
	defer st.Close()
	p, err := s.lookup(ctx, st, id)
	if err != nil {
		return Proposal{}, err
	}
	if err = s.loadEvidence(ctx, &p); err != nil {
		p = withoutEvidence(p)
		p.Evidence = "[来源已变化或不可见，不能批准]"
	}
	return p, nil
}

// Decide is local only. The store serializes policy/target checks, history
// revalidation, fact mutation and the decision in one writer transaction.
func (s *Service) Decide(ctx context.Context, id string, accept bool) (Proposal, error) {
	st, err := s.writer()
	if err != nil {
		return Proposal{}, err
	}
	defer st.Close()
	p, err := s.lookup(ctx, st, id)
	if err != nil {
		return Proposal{}, err
	}
	if !accept || p.Status != store.SharedPending {
		saved, _, err := st.DecideShared(ctx, p, accept, store.EditOptions{})
		return withoutEvidence(saved), safeError(err)
	}
	cfg, err := s.config()
	if err != nil {
		return Proposal{}, err
	}
	if err = s.writable(st, false); err != nil {
		return Proposal{}, err
	}
	if err = s.verifyEvidence(ctx, p); err != nil {
		return Proposal{}, err
	}
	if err = checkPreference(st, p); err != nil {
		return Proposal{}, err
	}
	saved, result, err := st.DecideShared(ctx, p, true, store.EditOptions{TombstoneDays: cfg.Sync.TombstoneDays, PlannedTTLDays: cfg.Sync.PlannedTTLDays})
	if err != nil {
		return Proposal{}, safeError(err)
	}
	if result.Changed {
		var retired []store.Fact
		if result.Old.ID != "" {
			retired = []store.Fact{result.Old}
		}
		if err := ops.RefreshFactChanges(st, cfg, retired, []store.Fact{result.Fact}); err != nil {
			return withoutEvidence(saved), errors.New("记忆已生效，但档案或项目笔记更新失败，请检查本机写入权限")
		}
	}
	return withoutEvidence(saved), nil
}
