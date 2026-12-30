package projects

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/uitest"
	"github.com/Zker67/pro-memory/pkg/app"
)

func mount(t *testing.T, f *uitest.Fixture) *ui.Tester {
	t.Helper()
	f.Model.Page.Set(model.PageProjects)
	tt := ui.NewTester(func() {
		kit.Install(ui.Current())
		View(f.Model)
	}, 1440, 860)
	uitest.Settle(tt)
	return tt
}

func clickOK(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatalf("click %q: %v\ntexts: %q", label, err, tt.Texts())
	}
	uitest.Settle(tt)
}

func replaceText(t *testing.T, tt *ui.Tester, label, text string) {
	t.Helper()
	if err := tt.Focus(label); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type(text)
	uitest.Settle(tt)
}

func project(t *testing.T, f *uitest.Fixture, name string) app.ProjectInfo {
	t.Helper()
	ps, _ := f.Svc.Projects()
	for _, p := range ps {
		if p.Name == name {
			return p
		}
	}
	t.Fatalf("no project %s", name)
	return app.ProjectInfo{}
}

func TestEditProjectAndHubRealmCascade(t *testing.T) {
	f := uitest.New(t)
	tt := mount(t, f)
	for _, want := range []string{"alpha", "beta", "ws", "3 个活跃 · 1 个 Hub · 1 个跨机"} {
		if !tt.HasText(want) {
			t.Fatalf("missing %q: %q", want, tt.Texts())
		}
	}
	clickOK(t, tt, "alpha")
	if !tt.HasText("查看这个项目的记忆（2）") {
		t.Fatalf("the detail opens: %q", tt.Texts())
	}
	replaceText(t, tt, "项目别名", "al, alpha-app")
	clickOK(t, tt, "保存")
	if got := project(t, f, "alpha").Aliases; !strings.Contains(got, "alpha-app") {
		t.Fatalf("aliases saved: %q", got)
	}

	clickOK(t, tt, "ws")
	replaceText(t, tt, "项目场域", "indieark")
	clickOK(t, tt, "保存")
	if !tt.HasText("将同步更新 2 个继承子项目的场域；单独设过其他场域的子项目保持不变。") {
		t.Fatalf("the cascade is confirmed first: %q", tt.Texts())
	}
	if project(t, f, "alpha").Realm != "personal" {
		t.Fatal("nothing changes before confirming")
	}
	clickOK(t, tt, "保存并更新子项目")
	for _, n := range []string{"ws", "alpha", "beta"} {
		if r := project(t, f, n).Realm; r != "indieark" {
			t.Fatalf("%s realm %q after the cascade", n, r)
		}
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked reads: %v", u)
	}
}

// The navigation narrows by role and status; navigating to a project chooses it.
func TestNavigationAndTarget(t *testing.T) {
	f := uitest.New(t)
	tt := mount(t, f)
	clickOK(t, tt, "Hub")
	if !tt.HasText("Hub · 1 个") || tt.HasText("alpha") {
		t.Fatalf("the hub view: %q", tt.Texts())
	}
	f.Model.Navigate(model.Target{Page: model.PageProjects, Item: f.Beta.Key})
	uitest.Settle(tt)
	if !tt.HasText("全部项目 · 3 个") || f.Model.Nav.Peek().Item != f.Beta.Key {
		t.Fatalf("navigating shows every project: %q", tt.Texts())
	}
	if !tt.HasText("查看这个项目的记忆（1）") {
		t.Fatalf("beta is chosen: %q", tt.Texts())
	}
	clickOK(t, tt, "查看这个项目的记忆（1）")
	if f.Model.Page.Peek() != model.PageMemories || f.Model.Nav.Peek().Project != f.Beta.Key {
		t.Fatalf("the memory page opens on beta: %+v", f.Model.Nav.Peek())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked reads: %v", u)
	}
}

func TestScanPreviewsBeforeRegistering(t *testing.T) {
	f := uitest.New(t)
	other := filepath.Join(f.Root, "other")
	for _, d := range []string{"gamma", "delta"} {
		if err := os.MkdirAll(filepath.Join(other, d, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	tt := mount(t, f)
	defer tt.Close()
	// Both actions finish on a worker. Wait for the UI acknowledgement
	// before inspecting the database, including on a busy machine.
	awaitResult := func(label string) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for !tt.HasText(label) {
			if time.Now().After(deadline) || tt.HasText("扫描失败") {
				t.Fatalf("missing %q after scan: %q", label, tt.Texts())
			}
			uitest.Settle(tt)
		}
	}
	clickOK(t, tt, "扫描目录")
	replaceText(t, tt, "要扫描的目录", other)
	clickOK(t, tt, "预览")
	awaitResult("将登记 2 个仓库")
	if ps, err := f.Svc.Projects(); err != nil || len(ps) != 3 {
		t.Fatalf("preview must leave 3 projects, got %d, err=%v", len(ps), err)
	}
	clickOK(t, tt, "登记 2 个项目")
	awaitResult("已登记 2 个项目")
	if ps, err := f.Svc.Projects(); err != nil || len(ps) != 6 {
		t.Fatalf("2 repositories and their hub are registered, got %d projects, err=%v", len(ps), err)
	}
	if !tt.HasText("gamma") || !tt.HasText("已登记 2 个项目") {
		t.Fatalf("the table shows them: %q", tt.Texts())
	}
}

func TestPruneListsThenCleans(t *testing.T) {
	f := uitest.New(t)
	if err := os.RemoveAll(f.Beta.Root); err != nil {
		t.Fatal(err)
	}
	f.Model.Reload()
	tt := mount(t, f)
	if !tt.HasText("目录不存在") {
		t.Fatalf("a missing root is flagged: %q", tt.Texts())
	}
	clickOK(t, tt, "清理失效")
	if !tt.HasText("归档（1 条记忆）") {
		t.Fatalf("prune previews archiving the project that still holds memory: %q", tt.Texts())
	}
	clickOK(t, tt, "清理这些项目")
	if p := project(t, f, "beta"); p.Status != app.ProjectArchive {
		t.Fatalf("beta archived, got %s", p.Status)
	}
}
