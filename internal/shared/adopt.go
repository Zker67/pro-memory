package shared

import (
	"context"
	"errors"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/Zker67/pro-memory/internal/nativememory"
	"github.com/Zker67/pro-memory/internal/ops"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/redact"
	"github.com/Zker67/pro-memory/internal/store"
)

type AdoptInput struct {
	Grant    string `json:"grant"`
	Ref      string `json:"ref"`
	Version  string `json:"version"`
	Scope    string `json:"scope,omitempty"`
	Category string `json:"category,omitempty"`
	Content  string `json:"content"`
}

// AdoptNative is for the trusted local UI and CLI only. A broader library
// browsing scope does not extend the current project's citation rights.
func (s *Service) AdoptNative(ctx context.Context, in AdoptInput) (Entry, error) {
	if err := ctx.Err(); err != nil {
		return Entry{}, err
	}
	if s.current.Key == "" {
		return Entry{}, errProject
	}
	if in.Grant == "" || in.Ref == "" || in.Version == "" {
		return Entry{}, errSource
	}
	p := Proposal{ProjectKey: s.current.Key, NativeGrant: in.Grant, NativeRef: in.Ref, Scope: in.Scope, Category: in.Category, Content: strings.TrimSpace(in.Content)}
	if p.Scope == "" {
		p.Scope = store.ScopeProject
	}
	if p.Scope != store.ScopeProject && p.Scope != store.ScopeGlobal {
		return Entry{}, errScope
	}
	if p.Category == "" {
		p.Category = "fact"
	}
	if !store.IsFactCategory(p.Category) {
		return Entry{}, errors.New("请选择有效的记忆类别")
	}
	if p.Content == "" || !utf8.ValidString(p.Content) || utf8.RuneCountInString(p.Content) > store.MaxFactRunes ||
		strings.ContainsAny(p.Content, "\t\n\r\u2028\u2029") || strings.Contains(p.Content, redact.InjectCloseTag) || !nativememory.SafeConclusion(p.Content) {
		return Entry{}, errors.New("请手写一条不超过 240 字的单行结论，避免敏感信息、私有位置和注入内容")
	}
	cfg, err := s.config()
	if err != nil {
		return Entry{}, err
	}
	if err = s.resolveEvidence(ctx, &p); err != nil {
		return Entry{}, err
	}
	if p.SourceVersion != in.Version {
		return Entry{}, errSource
	}
	st, err := s.writer()
	if err != nil {
		return Entry{}, err
	}
	defer st.Close()
	if err = s.writable(st, false); err != nil {
		return Entry{}, errors.New("请先选择已登记且可写的活跃项目以保留来源")
	}
	opts := store.EditOptions{TombstoneDays: cfg.Sync.TombstoneDays, PlannedTTLDays: cfg.Sync.PlannedTTLDays}
	if err = s.pinSource(ctx, st, p.NativeGrant); err != nil {
		return Entry{}, err
	}
	f, err := st.AdoptNative(ctx, s.current, p, opts, adoptionCheck(s.current, in.Ref, in.Version))
	if err != nil {
		if errors.Is(err, errSource) || errors.Is(err, errProject) {
			return Entry{}, err
		}
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			return Entry{}, errors.New("原生记忆复核超时，未采纳，请检查来源后重试")
		}
		return Entry{}, safeError(err)
	}
	entry := Entry{ID: f.ID, Version: store.SharedVersion(f), Scope: f.Scope, ProjectKey: f.ProjectKey, Category: f.Category, Content: f.Content, Origin: origin(f.Source), UpdatedAt: f.UpdatedAt}
	if err = ops.RefreshFactChanges(st, cfg, nil, []store.Fact{f}); err != nil {
		return entry, errors.New("记忆已生效，但档案或项目笔记更新失败，请检查本机写入权限")
	}
	return entry, nil
}

// Never call Service.NativeRead here: it would reopen the memory database
// while the writer is held. Version covers the entire document, not the page.
func adoptionCheck(owner project.Identity, ref, version string) func(context.Context, store.SharedGrant) error {
	return func(ctx context.Context, g store.SharedGrant) error {
		info, err := os.Stat(owner.Root)
		if err != nil || !info.IsDir() || project.Resolve(owner.Root) != owner {
			return errProject
		}
		d, err := nativememory.Read(ctx, Grant(g), ref, 0, 1)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil || d.Version != version || d.Kind != "memory" && d.Kind != "summary" {
			return errSource
		}
		return nil
	}
}
