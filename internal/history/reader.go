package history

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/historymatch"
	"github.com/Zker67/pro-memory/internal/redact"
	"github.com/Zker67/pro-memory/internal/store"
)

func (a *access) describe(row store.HistoryThread) Session {
	id := a.ref(row.Host, row.Session, row.Project)
	key := a.key(row.Project)
	agent := config.SourceBase(row.Host)
	return Session{Ref: id, Agent: agent, Project: key, Reference: "(ref:" + key + "/" + agent + "/" + id + ")",
		Title: shortTitle(row.Title), Count: row.Count, FirstTS: row.FirstTS, LastTS: row.LastTS,
		Archived: row.Archived, Incomplete: row.Incomplete}
}

func shortTitle(s string) string {
	title := redact.Sanitize(s)
	if utf8.RuneCountInString(title) > 80 {
		return string([]rune(title)[:79]) + "…"
	}
	return title
}

func (r *Reader) List(ctx context.Context, in ListInput) (Results, error) {
	return r.sessions(ctx, SearchInput{ListInput: in}, nil)
}

func (r *Reader) Search(ctx context.Context, in SearchInput) (Results, error) {
	if in.PromptsOnly && in.Role != "" && in.Role != "user" {
		return Results{}, errors.New("prompts_only 只能省略 role 或设为 user")
	}
	if in.Role != "" && in.Role != "user" && in.Role != "assistant" {
		return Results{}, errors.New("检索角色仅支持 user 或 assistant")
	}
	m, err := historymatch.New(in.Query, in.Exact)
	if err != nil {
		return Results{}, err
	}
	if in.Session != "" && (!strings.HasPrefix(in.Session, "h1_") || len(in.Session) != 35) {
		return Results{}, errors.New("会话内搜索请使用列表或搜索返回的 session 引用")
	}
	return r.sessions(ctx, in, m)
}

const maxPageItems = 50

// LocalDate keeps the MCP schema optional but non-nullable. An explicit
// empty date must not silently turn a single-day search into an all-time one.
type LocalDate string

func (d *LocalDate) UnmarshalText(text []byte) error {
	if len(text) == 0 {
		return errors.New("on 不能为空")
	}
	*d = LocalDate(text)
	return nil
}

func messageDay(day string, zone *time.Location) (int64, int64, error) {
	civil, err := time.Parse(time.DateOnly, day)
	if err != nil || civil.Year() == 0 {
		return 0, 0, errors.New("on 必须为有效的本地日期，格式为 YYYY-MM-DD")
	}
	start, end := civilStart(civil, zone), civilStart(civil.AddDate(0, 0, 1), zone)
	if !start.Before(end) || start.Format(time.DateOnly) != day {
		return 0, 0, errors.New("该日期在本地时区不存在")
	}
	return start.Unix(), end.Unix(), nil
}

// Resolve each midnight independently. Some zones skip or repeat midnight
// itself. In a gap time.Date can normalize backwards into the previous day.
func civilStart(day time.Time, zone *time.Location) time.Time {
	y, m, d := day.Date()
	t := time.Date(y, m, d, 0, 0, 0, 0, zone)
	_, offset := t.Zone()
	wall := t.Unix() + int64(offset)
	start, end := t.ZoneBounds()
	if wall < day.Unix() && !end.IsZero() {
		return end
	}
	if wall > day.Unix() && !start.IsZero() {
		return start
	}
	if !start.IsZero() && t.Equal(start) {
		_, previous := start.Add(-time.Second).Zone()
		if previous > offset {
			return t.Add(time.Duration(offset-previous) * time.Second)
		}
	}
	return t
}

func bounds(offset, limit int) error {
	if offset < 0 || limit < 0 || limit > maxPageItems {
		return errors.New("分页位置不能为负，每页最多 50 条")
	}
	return nil
}

func (r *Reader) sessions(ctx context.Context, in SearchInput, m *historymatch.Matcher) (Results, error) {
	if err := bounds(in.Offset, in.Limit); err != nil {
		return Results{}, err
	}
	if in.Limit == 0 {
		in.Limit = 5
	}
	since, err := sinceTime(in.Since)
	if err != nil {
		return Results{}, err
	}
	var from, before int64
	if in.On != "" {
		if in.Since != "" {
			return Results{}, errors.New("on 和 since 不能同时使用")
		}
		from, before, err = messageDay(string(in.On), localZone())
		if err != nil {
			return Results{}, err
		}
	}
	if in.Archive != "" && in.Archive != "active" && in.Archive != "archived" {
		return Results{}, errors.New("归档筛选仅支持 active 或 archived")
	}
	return withAccess(ctx, r, in.Filter, func(s *store.Store, a *access) (Results, error) {
		rows, total, err := s.AgentHistory(ctx, a.roots, store.HistoryRequest{
			Host: a.filter.Agent, Accept: a.accept(in.Session), Session: in.Session, Within: in.Session != "",
			AllDirectories: a.filter.Scope == "all" && a.filter.Project == "",
			Role:           in.Role, PromptsOnly: in.PromptsOnly, IncludeDuplicates: in.IncludeDuplicates,
			IncludeMirrors: in.IncludeDuplicates,
			Archive:        in.Archive, Since: since, FromTS: from, BeforeTS: before, Starred: in.Starred,
			Matcher: m, MetadataOnly: in.MetadataOnly, Offset: in.Offset, Limit: in.Limit})
		if err != nil {
			return Results{}, err
		}
		result := Results{Scope: a.filter.Scope, Total: total, Offset: min(total, in.Offset), Sessions: make([]Hit, 0, len(rows))}
		// Only suggest narrowing on the first page of a search too broad
		// to fit even the maximum page size.
		if m != nil && in.Session == "" && in.Offset == 0 && total > maxPageItems {
			result.Hint = "可补充关键词，或用 --on YYYY-MM-DD、--role user、--project-key 项目键缩小范围（MCP 字段 on、role、project）。"
		}
		if m != nil && total == 0 && in.Offset == 0 && in.Session == "" && (in.Agent != "" || in.Project != "" || in.On != "" || in.Since != "" || in.Archive != "" || in.Starred) {
			result.Hint = "当前筛选条件下没有匹配的会话。可核对客户端、项目或日期，查询范围保持不变。"
		}
		for _, row := range rows {
			info := a.describe(row.HistoryThread)
			if in.Session != "" {
				result.Conversation = &info
				for _, h := range row.Matches {
					result.Matches = append(result.Matches, Excerpt{MessageID: h.ID, CharOffset: h.CharOffset,
						Snippet: in.excerpt(h.Snippet), MatchRole: h.MatchRole, RelatedID: h.RelatedID, Relaxed: h.Relaxed})
				}
				continue
			}
			snippet := row.Snippet
			if row.TitleMatch && row.HitID == 0 && info.Title != row.Title {
				_, pos := m.Match(row.Title)
				snippet = m.Snippet(row.Title, pos)
			}
			result.Sessions = append(result.Sessions, Hit{
				Session: info, Snippet: in.excerpt(snippet), MessageID: row.HitID,
				MatchRole: row.MatchRole, Collapsed: row.Collapsed, RelatedID: row.RelatedID, Relaxed: row.Relaxed,
				CharOffset: row.MatchOffset, MessageCount: row.Hits, TitleMatch: row.TitleMatch})
		}
		if end := result.Offset + len(result.Sessions) + len(result.Matches); end < total {
			result.NextOffset = end
		}
		return result, nil
	})
}

// Keep match locations usable even when the agent only needs metadata.
func (in ListInput) excerpt(text string) string {
	if in.MetadataOnly {
		return ""
	}
	return redact.Sanitize(text)
}

func (r *Reader) Show(ctx context.Context, in ShowInput) (Page, error) {
	if strings.TrimSpace(in.Session) == "" {
		return Page{}, errors.New("需要 session 会话引用")
	}
	if err := bounds(in.Offset, in.Limit); err != nil {
		return Page{}, err
	}
	if in.Limit == 0 {
		in.Limit = 4
	}
	return r.page(ctx, in, 0, 0, 0)
}

func (r *Reader) Context(ctx context.Context, in ContextInput) (Page, error) {
	before, after := 0, 0
	if in.Before != nil {
		before = *in.Before
	}
	if in.After != nil {
		after = *in.After
	}
	if in.MessageID <= 0 || before < 0 || after < 0 || before > 12 || after > 12 || in.CharOffset < 0 {
		return Page{}, errors.New("需要有效的 message_id 和字符位置，前后文各限 0 至 12 条")
	}
	return r.page(ctx, ShowInput{Filter: in.Filter, ReadBudget: in.ReadBudget, Session: in.Session, Limit: before + 1 + after, IncludeDuplicates: in.IncludeDuplicates}, in.MessageID, before, in.CharOffset)
}

func (r *Reader) page(ctx context.Context, in ShowInput, target int64, before, charOffset int) (Page, error) {
	if in.MaxChars == 0 {
		in.MaxChars = 2000
	}
	if in.MessageChars == 0 {
		in.MessageChars = 1000
	}
	if in.MaxChars < 200 || in.MaxChars > 8192 || in.MessageChars < 100 || in.MessageChars > 4096 {
		return Page{}, errors.New("正文总字数限 200 至 8192，单条限 100 至 4096")
	}
	if len(in.Session) > 8192 || strings.IndexByte(in.Session, 0) >= 0 {
		return Page{}, errMissing
	}
	return withAccess(ctx, r, in.Filter, func(s *store.Store, a *access) (Page, error) {
		row, err := a.resolve(ctx, s, store.HistoryRequest{Session: in.Session, MessageID: target, MetadataOnly: true, IncludeMirrors: in.IncludeDuplicates})
		if err != nil {
			return Page{}, err
		}
		text, title, err := s.AgentWindow(ctx, a.roots, row, target, in.Offset, in.Limit, before, in.PromptsOnly)
		if err != nil {
			return Page{}, err
		}
		row.Title = title
		out := Page{Session: a.describe(row), Scope: a.filter.Scope, PromptsOnly: in.PromptsOnly, Offset: text.Offset, Messages: make([]Message, 0, len(text.Messages))}
		out.Count = text.Total
		if end := text.Offset + len(text.Messages); end < text.Total {
			out.NextOffset = end
		}
		// Reserve at least half of a context page for the target, so that
		// expanding the surroundings never pushes the match out of view.
		focus := min(in.MessageChars, in.MaxChars)
		budget := min(in.MessageChars, in.MaxChars/max(1, len(text.Messages)))
		if target > 0 && len(text.Messages) > 1 {
			focus = min(focus, in.MaxChars/2)
			budget = min(in.MessageChars, (in.MaxChars-focus)/(len(text.Messages)-1))
		}
		for _, msg := range text.Messages {
			m := Message{MessageID: msg.ID, Role: msg.Role, TS: msg.TS, Target: msg.ID == target}
			n := budget
			if m.Target {
				n = focus
				m.CharOffset = charOffset
			}
			body := redact.Sanitize(msg.Body)
			if m.CharOffset > 0 && m.CharOffset >= utf8.RuneCountInString(body) {
				return Page{}, errOffset
			}
			m.Body, m.NextChar = chunk(body, m.CharOffset, n)
			out.Messages = append(out.Messages, m)
		}
		return out, nil
	})
}

func chunk(body string, offset, limit int) (string, int) {
	start := 0
	n := 0
	for i := range body {
		if n == offset {
			start = i
		}
		if n == offset+limit {
			return body[start:i], n
		}
		n++
	}
	return body[start:], 0
}
