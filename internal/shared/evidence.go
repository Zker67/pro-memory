package shared

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/Zker67/pro-memory/internal/history"
	"github.com/Zker67/pro-memory/internal/llm"
	"github.com/Zker67/pro-memory/internal/redact"
	"github.com/Zker67/pro-memory/internal/store"
)

var (
	clientLabel = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9 _.-]{0,63}$`)
	errEvidence = errors.New("请提供客户端名与自述、可见的原生记忆或当前项目的本人提问作为依据")
	errGlobal   = errors.New("全局建议需要当前项目中本人明确表达通用沟通偏好的原话，临时要求和项目例外请保留在项目内")
)

// Do not let the caller label self-reported evidence as a user's message.
// Verify the authorization before reading anything other than a reference.
func (s *Service) bindEvidence(ctx context.Context, p *Proposal, in SuggestInput) error {
	native := in.NativeGrant != "" || in.NativeRef != ""
	prompt := in.Session != "" || in.MessageID != 0
	if native && prompt || (native || prompt) && (in.Agent != "" || in.Evidence != "") {
		return errEvidence
	}
	if p.Scope == store.ScopeGlobal && (!prompt || p.Category != "preference") {
		return errGlobal
	}
	switch {
	case native:
		if in.NativeGrant == "" || in.NativeRef == "" {
			return errEvidence
		}
		p.NativeGrant, p.NativeRef = in.NativeGrant, in.NativeRef
	case prompt:
		if !strings.HasPrefix(in.Session, "h1_") || in.MessageID <= 0 {
			return errEvidence
		}
		p.Session, p.MessageID = in.Session, in.MessageID
	default:
		p.Agent, p.Evidence = strings.TrimSpace(in.Agent), strings.TrimSpace(in.Evidence)
		if !clientLabel.MatchString(p.Agent) || p.Evidence == "" || utf8.RuneCountInString(p.Evidence) > 1000 || !utf8.ValidString(p.Evidence) || strings.IndexByte(p.Evidence, 0) >= 0 ||
			redact.Sanitize(p.Evidence) != p.Evidence || redact.ContainsSecret(p.Agent) {
			return errEvidence
		}
	}
	return s.resolveEvidence(ctx, p)
}

// Reused at submission, preview and approval. The caller compares a fresh
// reading with the immutable preview, including the complete source version.
func (s *Service) resolveEvidence(ctx context.Context, p *Proposal) error {
	switch {
	case p.NativeGrant != "":
		d, err := s.WithNativeScope("project").NativeRead(ctx, ReadInput{Grant: p.NativeGrant, Ref: p.NativeRef})
		if err != nil || d.Version == "" {
			return errSource
		}
		if d.Kind != "memory" && d.Kind != "summary" {
			return errors.New("客户端指令文件仅供查看，不能作为记忆建议的依据")
		}
		p.Agent, p.Evidence, p.SourceVersion = d.Agent, d.Body, d.Version
		if d.NextChar > 0 {
			p.Evidence += "…"
		}
	case p.Session != "":
		r, err := history.NewPinned(s.home, s.current, "project")
		if err != nil {
			return errSource
		}
		quote, err := r.Evidence(ctx, s.current.Key, p.Session, p.MessageID)
		if err != nil {
			return errSource
		}
		p.Agent, p.Evidence, p.SourceVersion = quote.Agent, quote.Body, quote.Version
		if quote.Truncated {
			if p.Scope == store.ScopeGlobal {
				return errGlobal
			}
			p.Evidence += "…"
		}
	}
	p.Evidence = strings.TrimSpace(redact.Sanitize(p.Evidence))
	if p.Evidence == "" {
		return errEvidence
	}
	p.EvidenceHash = store.NormalizeContentHash(p.Evidence)
	return nil
}

func (s *Service) verifyEvidence(ctx context.Context, p Proposal) error {
	return s.loadEvidence(ctx, &p)
}

func (s *Service) loadEvidence(ctx context.Context, p *Proposal) error {
	fresh := *p
	if err := s.resolveEvidence(ctx, &fresh); err != nil {
		return errSource
	}
	// Local adoptions store a reference only. Rehydrate the snippet after
	// verifying the current grant, version and evidence hash.
	expected := *p
	if p.Status == store.SharedAccepted && p.NativeGrant != "" && p.Evidence == "" {
		expected.Evidence = fresh.Evidence
	}
	if fresh != expected {
		return errSource
	}
	*p = fresh
	return nil
}

func checkPreference(st *store.Store, p Proposal) error {
	if p.Scope != store.ScopeGlobal {
		return nil
	}
	if p.TargetID != "" {
		f, err := st.GetFact(p.TargetID)
		if err != nil || f.Scope != store.ScopeGlobal || f.Category != "preference" || !llm.SameSharedPreferenceTopic(f.Content, p.Content) {
			return errors.New("全局更正只能替换同一主题的偏好，请核对原值或在工作台手动编辑")
		}
	}
	if p.Session == "" || p.MessageID <= 0 || p.Category != "preference" ||
		!llm.EligibleSharedPreference(st, p.ProjectKey, p.Content, p.Evidence) {
		return errGlobal
	}
	return nil
}
