package shared

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/redact"
	"github.com/Zker67/pro-memory/internal/store"
)

type Service struct {
	historyScope  string
	nativeScope   string
	discoveryHome string
	home          string
	current       project.Identity
}

// New pins the workspace at startup. Tool arguments cannot select another one.
func New(home, dir string) (*Service, error) {
	if dir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return nil, errProject
		}
		dir = wd
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() || strings.TrimSpace(dir) == "" {
		return nil, errProject
	}
	current := project.Resolve(dir)
	if current.Root == "" || current.Key == "" || current.Key == store.ScopeGlobal {
		return nil, errProject
	}
	return &Service{home: home, current: current}, nil
}

func Global(home string) *Service { return &Service{home: home} }

// ProjectKey lets the local workbench verify an existing registry selection
// before displaying data or granting access on its behalf.
func (s *Service) ProjectKey() string { return s.current.Key }

var (
	errProject  = errors.New("请选择可用的本地项目目录")
	errScope    = errors.New("范围仅支持 global 或当前 project")
	errStore    = errors.New("本地记忆库暂不可用，请检查配置、文件权限或稍后重试")
	errDisabled = errors.New("记忆服务已关闭")
	errPolicy   = errors.New("未开启记忆建议，或当前项目未登记、已归档或只读")
	errSource   = errors.New("来源不可用、已变更或不在当前范围，请重新查询")
	errConflict = errors.New("建议或原记忆已变化，请重新查询后核对")
	errRange    = errors.New("每页最多 50 条，偏移量不能为负")
)

func safeError(err error) error {
	var duplicate store.ErrDuplicate
	var tombstone store.ErrTombstoned
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded), errors.Is(err, store.ErrExactQueryTooShort):
		return err
	case errors.Is(err, store.ErrSharedUnavailable):
		return errPolicy
	case errors.Is(err, sql.ErrNoRows), errors.Is(err, store.ErrSharedConflict), errors.Is(err, store.ErrFactNotActive):
		return errConflict
	case errors.As(err, &duplicate):
		return errors.New("该范围已有相同记忆")
	case errors.As(err, &tombstone):
		return errors.New("该内容在遗忘保护期内，请先核对原记忆")
	default:
		return errStore
	}
}

func (s *Service) config() (config.Config, error) {
	cfg, err := config.Load(s.home)
	if err != nil {
		return config.Config{}, errStore
	}
	if !cfg.Service.Enabled {
		return config.Config{}, errDisabled
	}
	return cfg, nil
}

// An unused home remains entirely untouched on read.
func (s *Service) reader() (*store.Store, error) {
	path := config.StateDBPath(s.home)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	st, err := store.OpenHistoryReader(s.home, path)
	return st, safeError(err)
}

func (s *Service) writer() (*store.Store, error) {
	st, err := store.Open(s.home, config.StateDBPath(s.home))
	return st, safeError(err)
}

// Only a trusted local enable/grant may register a new workspace. A suggestion
// can never restore an archived project or change its role.
func (s *Service) writable(st *store.Store, register bool) error {
	if s.current.Key == "" {
		return errProject
	}
	rec, err := st.GetProjectByKey(s.current.Key)
	if errors.Is(err, sql.ErrNoRows) && register {
		if err = st.UpsertProject(s.current); err != nil {
			return safeError(err)
		}
		rec, err = st.GetProjectByKey(s.current.Key)
	}
	if err != nil || rec.Status != project.StatusActive || (rec.Role != project.RoleProject && rec.Role != project.RoleHub) || project.RootID(rec.Root) != project.RootID(s.current.Root) {
		return errPolicy
	}
	return nil
}

func pageLimit(limit, offset int) (int, error) {
	if limit < 0 || limit > 50 || offset < 0 {
		return 0, errRange
	}
	if limit == 0 {
		return 10, nil
	}
	return limit, nil
}

func origin(source string) string {
	switch source {
	case store.SourceManual, store.SourceManualEdit:
		return "manual"
	case store.SourceReviewed:
		return "reviewed"
	}
	if source == "legacy_ai_memory" || strings.HasPrefix(source, "import") || strings.HasPrefix(source, "repo") {
		return "imported"
	}
	return "extracted"
}

func (s *Service) Search(ctx context.Context, in SearchInput) (FactPage, error) {
	out := FactPage{Items: []Entry{}}
	limit, err := pageLimit(in.Limit, in.Offset)
	if err != nil {
		return out, err
	}
	if in.Query != "" && strings.TrimSpace(in.Query) == "" || in.ID != "" && strings.TrimSpace(in.ID) != in.ID {
		return out, errors.New("关键词或记忆 ID 无效")
	}
	if len(in.Query) > 4096 || len(in.ID) > 256 {
		return out, errors.New("查询内容过长")
	}
	var scopes []string
	switch in.Scope {
	case "":
		scopes = []string{store.ScopeGlobal, s.current.Key}
	case store.ScopeGlobal:
		scopes = []string{store.ScopeGlobal}
	case store.ScopeProject:
		if s.current.Key == "" {
			return out, errProject
		}
		scopes = []string{s.current.Key}
	default:
		return out, errScope
	}
	if _, err = s.config(); err != nil {
		return out, err
	}
	st, err := s.reader()
	if err != nil || st == nil {
		return out, err
	}
	defer st.Close()
	page, err := st.QueryFacts(ctx, store.FactQuery{Projects: scopes, ExactID: in.ID, EffectiveOnly: true, Text: in.Query, Offset: in.Offset, Limit: limit})
	if err != nil {
		return out, safeError(err)
	}
	for _, f := range page.Facts {
		entry := Entry{ID: f.ID, Version: store.SharedVersion(f), Scope: f.Scope, Category: f.Category, Content: redact.Sanitize(f.Content), Origin: origin(f.Source), UpdatedAt: f.UpdatedAt}
		if f.Scope == store.ScopeProject {
			entry.ProjectKey = f.ProjectKey
		}
		out.Items = append(out.Items, entry)
	}
	out.Total = page.Total
	if page.HasMore {
		out.NextOffset = in.Offset + len(out.Items)
	}
	return out, nil
}
