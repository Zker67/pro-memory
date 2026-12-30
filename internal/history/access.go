package history

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
)

var (
	scopes       = []string{"project", "realm", "all"}
	errScope     = errors.New("查询范围无效或超出本次服务的授权范围")
	errIndex     = errors.New("无法读取历史索引，请检查本地数据和来源授权，使用同版本工作台建立索引后重试")
	errMissing   = errors.New("在当前授权范围找不到该会话或消息，请重新检索")
	errAmbiguous = errors.New("多个会话使用相同 ID，请改用搜索结果中的 session 引用")
	errOffset    = errors.New("消息的字符位置已无效，请重新读取这条消息")
)

type Reader struct {
	home, scope string
	current     project.Identity
}

func New(home, dir, scope string) (*Reader, error) {
	if scope == "" {
		scope = "project"
	}
	if !slices.Contains(scopes, scope) {
		return nil, errScope
	}
	if dir == "" {
		var err error
		dir, err = os.Getwd()
		if err != nil {
			return nil, errors.New("无法确定当前项目目录")
		}
	}
	if strings.TrimSpace(dir) == "" || strings.IndexByte(dir, 0) >= 0 {
		return nil, errors.New("项目目录无效")
	}
	return NewPinned(home, project.Resolve(dir), scope)
}

// NewPinned reuses the identity resolved by the launcher. Resolving a path
// again after a nested Git checkout changes could silently select its parent.
func NewPinned(home string, current project.Identity, scope string) (*Reader, error) {
	if !slices.Contains(scopes, scope) || scope != "all" && (current.Root == "" || current.Key == "") {
		return nil, errScope
	}
	return &Reader{home: home, scope: scope, current: current}, nil
}

type access struct {
	filter     Filter
	roots      map[string]string
	current    project.Identity
	registered map[string]workspace
	keys       map[string]string
}
type workspace struct{ key, role, status, realm string }

func registry(ctx context.Context, s *store.Store) (map[string]workspace, error) {
	records, err := s.HistoryProjects(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]workspace, len(records))
	for _, p := range records {
		if p.Root == "" {
			continue
		}
		root := project.RootID(p.Root)
		if prior, ok := out[root]; ok {
			// Keep the newest identity for explicit all-projects reads. A
			// conflicting legacy grant must never widen a realm boundary.
			if prior.status != p.Status || prior.realm != p.Realm {
				prior.status = ""
				out[root] = prior
			}
			continue
		}
		out[root] = workspace{p.Key, p.Role, p.Status, p.Realm}
	}
	return out, nil
}

// Only resolve subdirectories inside a trusted local workspace. In particular
// a CWD copied out of an old transcript cannot trigger a network path lookup.
func (a *access) key(dir string) string {
	if k, ok := a.keys[dir]; ok {
		return k
	}
	k := ""
	defer func() { a.keys[dir] = k }()
	if dir == store.HistoryUnassigned {
		if a.filter.Scope == "all" {
			k = "unassigned"
		}
		return k
	}
	root := project.RootID(dir)
	current := project.RootID(a.current.Root)
	record, known := a.registered[root]
	if current != "" && root != current && !known && filepath.IsAbs(dir) && !strings.HasPrefix(filepath.ToSlash(dir), "//") {
		if rel, err := filepath.Rel(a.current.Root, dir); err == nil && filepath.IsLocal(rel) {
			// A nested repository has its own project boundary.
			if project.RootID(project.Resolve(dir).Root) == current {
				root = current
			}
		}
	}
	switch {
	case current != "" && root == current:
		k = a.current.Key
	case a.filter.Scope == "all":
		k = project.FromRoot(dir).Key
		if known {
			k = record.key
		}
	case a.filter.Scope == "realm" && known && record.status == project.StatusActive:
		src, ok := a.registered[current]
		if ok && src.status == project.StatusActive && store.AllowsCrossProjectRealm(src.realm, record.realm) {
			k = record.key
		}
	}
	return k
}

// A reference identifies one projection of a native session. It conveys no
// authority. Replacing a client's root invalidates the old reference.
func (a *access) ref(agent, id, dir string) string {
	return store.HistoryRef(agent, a.roots[agent], id, dir)
}

func (a *access) accept(session string) func(string, string, string) bool {
	// Host and root grants are applied by the store. An all-projects page
	// needs workspace identities only for the rows actually returned.
	if a.filter.Scope == "all" && a.filter.Project == "" && session == "" {
		return func(_, _, _ string) bool { return true }
	}
	return func(agent, id, dir string) bool {
		key := a.key(dir)
		if key == "" || a.filter.Project != "" && a.filter.Project != key {
			return false
		}
		if session == "" {
			return true
		}
		if strings.HasPrefix(session, "h1_") {
			return session == a.ref(agent, id, dir)
		}
		return session == id
	}
}

// The server's launch directory and upper scope are immutable. Source grants
// and the registry, on the other hand, are checked for every operation.
func withAccess[T any](ctx context.Context, r *Reader, f Filter, fn func(*store.Store, *access) (T, error)) (T, error) {
	var zero T
	if f.Scope == "" {
		f.Scope = r.scope
	}
	if n := slices.Index(scopes, f.Scope); n < 0 || n > slices.Index(scopes, r.scope) {
		return zero, errScope
	}
	if f.Agent != "" && strings.TrimSpace(f.Agent) == "" {
		return zero, errors.New("未知的客户端 ID")
	}
	f.Agent = strings.ToLower(strings.TrimSpace(f.Agent))
	if f.Agent != "" && !slices.Contains(config.SourceIDs(), f.Agent) {
		return zero, errors.New("未知的客户端 ID")
	}
	if len(f.Project) > 256 || strings.IndexByte(f.Project, 0) >= 0 {
		return zero, errScope
	}
	result, err := ReadIndex(ctx, r.home, func(s *store.Store, roots map[string]string) (T, error) {
		a := &access{filter: f, roots: roots, current: r.current, keys: map[string]string{}}
		var err error
		a.registered, err = registry(ctx, s)
		if err != nil {
			return zero, err
		}
		res, err := fn(s, a)
		if err != nil {
			return zero, err
		}
		if f.Scope != "all" {
			live, err := registry(ctx, s)
			if err != nil {
				return zero, err
			}
			if !maps.Equal(live, a.registered) {
				return zero, errMissing
			}
		}
		return res, nil
	})
	if err == nil {
		return result, nil
	}
	switch {
	case errors.Is(err, errMissing), errors.Is(err, errAmbiguous), errors.Is(err, errOffset), errors.Is(err, errTools):
		return zero, err
	case errors.Is(err, store.ErrHistoryUnavailable):
		return zero, errMissing
	case ctx.Err() != nil:
		return zero, ctx.Err()
	default:
		return zero, errIndex
	}
}
