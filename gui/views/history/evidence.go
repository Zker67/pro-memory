package history

import (
	"context"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/pkg/app"
	"github.com/egoist/mygo/ui"
)

func (p *page) evidenceProject(t app.HistoryThread) string {
	root := filepath.Clean(t.Project)
	ref := app.HistoryReference(t)
	if ref != "" && filepath.IsAbs(root) {
		for _, pr := range p.m.Projects.Peek() {
			candidate := filepath.Clean(pr.Root)
			if (root == candidate || runtime.GOOS == "windows" && strings.EqualFold(root, candidate)) && !pr.Missing && pr.Status == app.ProjectActive && pr.Role != app.RoleReference {
				return pr.Key
			}
		}
	}
	return ""
}

func (p *page) openTrace(messageID int64) {
	t := p.selected.Peek()
	if project := p.evidenceProject(t); project != "" {
		p.m.Navigate(model.Target{Page: model.PageMemories, View: "history-evidence", Project: project, Item: app.HistoryReference(t), MessageID: messageID})
		return
	}
	kit.Note(p.c, "请先登记对应项目，再查看关联记忆")
}

func (p *page) openNative(t app.HistoryThread) {
	if p.selected.Peek() != t || !p.active() {
		return
	}
	project := p.evidenceProject(t)
	if project == "" {
		kit.Note(p.c, "请先登记对应项目，再查看关联原生记忆")
		return
	}
	ref := app.HistoryReference(t)
	run(&p.nativeTask, p.c, 0, func(ctx context.Context) (app.SharedNativeItem, error) {
		api, err := p.m.Svc.Shared(t.Project)
		if err != nil || api.ProjectKey() != project {
			return app.SharedNativeItem{}, app.ErrHistoryUnavailable
		}
		return api.HistoryNativeItem(ctx, ref, t.Session)
	}, func(item app.SharedNativeItem, err error) {
		if !p.active() || p.selected.Peek() != t || p.evidenceProject(t) != project {
			return
		}
		if err != nil {
			kit.Note(p.c, "当前范围内没有可核实的关联原生记忆")
			return
		}
		p.m.Navigate(model.Target{Page: model.PageMemories, View: "native", Project: project, Item: ref, Native: &item})
	})
}

// Resolve the opaque reference again under live grants before moving the
// list. A native session ID alone can be shared by several accounts.
func (p *page) resolveJump(target model.Target) {
	p.jump = app.HistoryThread{}
	p.jumpTarget = model.Target{}
	p.resetResults(false)
	p.loading.Set(true)
	run(&p.listTask, p.c, 0, func(ctx context.Context) (app.HistoryThread, error) {
		return p.m.Svc.HistoryByRef(ctx, target.Item)
	}, func(thread app.HistoryThread, err error) {
		p.loading.Set(false)
		if err != nil || app.HistoryReference(thread) != target.Item {
			p.listErr.Set(true)
			kit.Note(p.c, "原会话已变化或不再可访问")
			return
		}
		p.jump = thread
		p.jumpTarget = target
		host := app.SourceBase(thread.Host)
		if p.host.Peek() == host && p.project.Peek() == thread.Project && p.includeMirrors.Peek() == thread.IncludeMirrors {
			p.load(ui.Untrack(p.request), 0)
			return
		}
		p.includeMirrors.Set(thread.IncludeMirrors)
		p.host.Set(host)
		p.project.Set(thread.Project)
	})
}
