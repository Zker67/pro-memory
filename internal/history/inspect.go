package history

import (
	"context"
	"errors"
	"strings"
	"unicode"

	"github.com/Zker67/pro-memory/internal/historysource"
	"github.com/Zker67/pro-memory/internal/redact"
	"github.com/Zker67/pro-memory/internal/store"
)

var errTools = errors.New("此会话无法核实工具记录，请确认来源格式、项目、授权和采集进度")

func (a *access) resolve(ctx context.Context, s *store.Store, q store.HistoryRequest) (store.HistoryThread, error) {
	q.Host, q.Accept, q.Limit = a.filter.Agent, a.accept(q.Session), 2
	rows, total, err := s.AgentHistory(ctx, a.roots, q)
	if err != nil {
		return store.HistoryThread{}, err
	}
	if total == 0 {
		return store.HistoryThread{}, errMissing
	}
	if total > 1 {
		return store.HistoryThread{}, errAmbiguous
	}
	return rows[0].HistoryThread, nil
}

// A single section per request prevents an index lookup from implicitly
// opening local session files or including a resume command or transcript.
func (r *Reader) Inspect(ctx context.Context, in InspectInput) (Inspection, error) {
	if len(in.Session) != 35 || !strings.HasPrefix(in.Session, "h1_") || strings.Trim(in.Session[3:], "0123456789abcdef") != "" {
		return Inspection{}, errors.New("请使用 list 或 search 返回的完整 session 引用")
	}
	if in.Section == "" {
		in.Section = "info"
	}
	offset, limit := 0, 5
	switch in.Section {
	case "relations":
		if in.Offset != nil {
			offset = *in.Offset
		}
		if in.Limit != nil {
			if *in.Limit == 0 {
				return Inspection{}, errors.New("每页至少 1 条关联")
			}
			limit = *in.Limit
		}
		if err := bounds(offset, limit); err != nil {
			return Inspection{}, err
		}
	case "info", "source", "tools", "resume":
		if in.Offset != nil || in.Limit != nil {
			return Inspection{}, errors.New("只有 relations 支持 offset 和 limit")
		}
	default:
		return Inspection{}, errors.New("section 仅支持 info、relations、source、tools 或 resume")
	}
	if in.Section == "tools" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, historysource.ToolsTimeout)
		defer cancel()
	}
	return withAccess(ctx, r, in.Filter, func(s *store.Store, a *access) (Inspection, error) {
		row, err := a.resolve(ctx, s, store.HistoryRequest{Session: in.Session, MetadataOnly: true, IncludeMirrors: in.IncludeDuplicates})
		if err != nil {
			return Inspection{}, err
		}
		out := Inspection{Scope: a.filter.Scope, Session: in.Session, Section: in.Section}
		switch in.Section {
		case "info":
			info, err := s.InspectHistory(ctx, a.roots, row)
			if err != nil {
				return Inspection{}, err
			}
			session := a.describe(info)
			if unsafeDisplayField(info.Title) {
				session.Title = ""
			}
			out.Info = &Info{Session: session, Model: displayField(info.Model), Origin: displayField(info.Source),
				GitBranch: displayField(info.GitBranch), Tokens: info.Tokens, Starred: info.Favorite, Pinned: info.Pinned, ToolsSupported: historysource.ToolsSupported(info.Host)}
		case "relations":
			links, total, err := s.AgentRelations(ctx, a.roots, row, offset, limit)
			if err != nil {
				return Inspection{}, err
			}
			page := &RelationPage{Total: total, Offset: min(offset, total), Items: make([]Relation, 0, len(links))}
			for _, link := range links {
				page.Items = append(page.Items, Relation{Kind: link.Kind, Parent: link.Parent, Session: a.ref(row.Host, link.Session, row.Project), MessageID: link.Anchor})
			}
			if end := page.Offset + len(links); end < total {
				page.NextOffset = end
			}
			out.Relations = page
		case "tools":
			t, err := historysource.Tools(ctx, s, a.roots, row)
			if err != nil {
				if ctx.Err() != nil {
					return Inspection{}, ctx.Err()
				}
				return Inspection{}, errTools
			}
			summary := &Tools{Calls: t.Calls, Unknown: t.Unknown, Partial: t.Partial, Groups: make([]ToolGroup, 0, len(t.Groups))}
			for _, g := range t.Groups {
				summary.Groups = append(summary.Groups, ToolGroup{Label: g.Label, Calls: g.Calls, Succeeded: g.Succeeded, Failed: g.Failed, Unknown: g.Calls - g.Succeeded - g.Failed})
			}
			out.Tools = summary
		case "source", "resume":
			action, err := historysource.Actions(ctx, s, a.roots, row)
			if err != nil {
				return Inspection{}, err
			}
			// Only an explicit resume request may return the manual command or
			// link. Never serialize file paths or the private launch binding.
			if in.Section == "source" {
				out.Source = &Source{Status: action.SourceStatus, ModifiedAt: action.ModifiedAt, RetentionWarning: action.RetentionWarning}
			} else {
				out.Resume = manualResume(action)
			}
		}
		return out, nil
	})
}

func manualResume(action historysource.HistoryActions) *Resume {
	// IDs and profile names originate outside this program. If one looks like
	// a credential, omit the whole instruction instead of returning a broken one.
	_, sensitive := redact.StripSecretsForQuery(action.ResumeCommand+" "+action.ResumeLink, 1024)
	if sensitive {
		return &Resume{Status: "续聊标识含疑似敏感信息，已隐藏"}
	}
	status := action.SourceStatus
	if action.ResumeCommand == "" && action.ResumeLink == "" && (status == "原始文件可用" || status == "原始数据库可用") {
		status += "，未找到可核实的续聊方式"
	}
	return &Resume{Status: status, Command: action.ResumeCommand, Link: action.ResumeLink}
}

func unsafeDisplayField(s string) bool {
	return strings.ContainsFunc(s, func(c rune) bool { return unicode.IsControl(c) || unicode.Is(unicode.Cf, c) }) ||
		strings.HasPrefix(s, "/") || strings.Contains(s, `\`) || strings.Contains(s, ":/")
}

func displayField(s string) string {
	if unsafeDisplayField(s) {
		return ""
	}
	return shortTitle(s)
}
