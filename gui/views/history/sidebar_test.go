package history_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/uitest"
	"github.com/Zker67/pro-memory/pkg/app"
)

func checkSidebarCount(t *testing.T, tt *ui.Tester, label, count string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		item, ok := tt.Find(label)
		n, shown := tt.Find(count)
		if ok && shown && n.Y+n.H/2 >= item.Y && n.Y+n.H/2 <= item.Y+item.H {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("count %s is not next to %q: %+v %+v", count, label, item, n)
		}
		uitest.Settle(tt)
	}
}

func TestHistoryScopeGroupsAndCounts(t *testing.T) {
	f := sample(t)
	tt := mount(t, f, 1400, 820)
	check(t, tt, "3 个会话", "全部", "收藏", "Codex", "alpha", "beta")
	// The first occurrences of each distinct count are the total, the
	// favorite count and the two host counts, in the sidebar.
	for label, count := range map[string]string{"全部": "3", "收藏": "0", "Codex": "2", "Claude Code": "1"} {
		checkSidebarCount(t, tt, label, count)
	}
	click(t, tt, "收起客户端")
	check(t, tt, "展开客户端", "alpha", "beta")
	if tt.HasExactText("查看支持的客户端") {
		t.Fatal("client controls still exposed while folded")
	}
	for label, count := range map[string]string{"alpha": "2", "beta": "1"} {
		checkSidebarCount(t, tt, label, count)
	}
	click(t, tt, "alpha")
	check(t, tt, "移除 alpha", "2 个会话")
	click(t, tt, "收起项目")
	click(t, tt, "展开客户端")
	click(t, tt, "Codex")
	check(t, tt, "移除 alpha", "移除 Codex", "2 个会话")
	click(t, tt, "展开项目")
	click(t, tt, "alpha")
	check(t, tt, "移除 Codex", "2 个会话")
	if tt.HasExactText("移除 alpha") {
		t.Fatal("clicking active project failed to deselect")
	}
	click(t, tt, "Codex")
	check(t, tt, "3 个会话")
	click(t, tt, "收藏")
	check(t, tt, "还没有收藏会话")
	click(t, tt, "收藏")
	check(t, tt, "3 个会话")
}

func TestHistoryRowMenuFlags(t *testing.T) {
	f := sample(t)
	tt := mount(t, f, 1400, 820)
	const title = "整理旧版导出脚本"
	check(t, tt, "3 个会话", title)
	menu := func(action string) {
		t.Helper()
		if err := tt.RightClick(title); err != nil {
			t.Fatal(err)
		}
		if err := tt.ChooseMenuItem(action); err != nil {
			t.Fatalf("%s: %v, %q", action, err, tt.Menu())
		}
		uitest.Settle(tt)
	}
	menu("收藏会话")
	checkSidebarCount(t, tt, "收藏", "1")
	menu("置顶会话")
	check(t, tt, "置顶")
	click(t, tt, "Codex")
	click(t, tt, "alpha")
	click(t, tt, "收藏")
	check(t, tt, "移除 Codex", "移除 alpha", "移除 收藏", "1 个会话", title, "取消收藏", "取消置顶")
	click(t, tt, "排序")
	click(t, tt, "消息数量")
	check(t, tt, "1 个会话", title)
	if tt.HasExactText("置顶") {
		t.Fatal("non-calendar order kept calendar heading")
	}
	click(t, tt, "排序")
	click(t, tt, "最近活跃")
	check(t, tt, "置顶")
	menu("取消置顶")
	check(t, tt, "置顶会话", "取消收藏")
	menu("取消收藏")
	check(t, tt, "还没有收藏会话")
	click(t, tt, "全部")
	check(t, tt, "3 个会话")
	for _, label := range []string{"移除 Codex", "移除 alpha", "移除 收藏", "置顶"} {
		if tt.HasExactText(label) {
			t.Fatalf("unexpected %s after clearing selection", label)
		}
	}
}

func TestHistoryTitleAndMessageMatches(t *testing.T) {
	f := sample(t)
	const title = "归档策略与元数据"
	name := filepath.Join(f.Root, ".codex", "session_index.jsonl")
	if err := os.WriteFile(name, []byte("{\"id\":\"studio\",\"thread_name\":\""+title+"\"}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := f.Svc.RescanSource(t.Context(), "codex"); err != nil {
		t.Fatal(err)
	}
	f.Model.Reload()
	tt := mount(t, f, 1400, 820)
	check(t, tt, title, "3 个会话")
	f.Model.Navigate(model.Target{Page: model.PageHistory, Query: "元数据"})
	uitest.Settle(tt)
	check(t, tt, "1 个会话", title, "标题匹配", "仅标题匹配", "40 条消息")
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Type("正文没有这行字")
	uitest.Settle(tt)
	check(t, tt, "无匹配")
	if tt.HasExactText("仅标题匹配") {
		t.Fatal("an independent in-session query inherited the title match")
	}
	f.Model.Navigate(model.Target{Page: model.PageHistory, Query: "归档"})
	uitest.Settle(tt)
	check(t, tt, "1 个会话", title, "命中 2 条", "1 / 2", "只导出归档后的记录。")
	if tt.HasExactText("标题匹配") {
		t.Fatal("a title match obscured the body matches")
	}
}

func TestHistoryIncompleteSourcesOverrideNoMatches(t *testing.T) {
	f := sample(t)
	tt := mount(t, f, 920, 552)
	check(t, tt, "3 个会话")
	click(t, tt, "目录")
	click(t, tt, "Codex")
	click(t, tt, "已归档")
	click(t, tt, "全部时间")
	click(t, tt, "近 24 小时")
	check(t, tt, "没有匹配的会话")
	state := func(value string) {
		ss := f.Model.SyncStatus.Peek()
		ss.Sources = append([]app.SourceStatus(nil), ss.Sources...)
		for i, s := range ss.Sources {
			if s.Host == "codex" {
				ss.Sources[i].State = value
			}
		}
		f.Model.SyncStatus.Set(ss)
		uitest.Settle(tt)
	}
	state("waiting")
	check(t, tt, "正在建立会话索引…")
	if err := tt.Focus("搜索会话原文…"); err != nil {
		t.Fatal(err)
	}
	tt.Type("尚未收录")
	for _, v := range []string{"partial", "unavailable"} {
		state(v)
		check(t, tt, "Codex 的记录可能不完整", "来源读取不完整，暂时无法确认结果", "清除筛选")
		if tt.HasExactText("没有匹配的会话") {
			t.Fatalf("reported a complete index during %s", v)
		}
	}
	click(t, tt, "检查")
	if target := f.Model.SourceSettings.Peek(); target == nil || *target != "codex" {
		t.Fatal("the warning did not open the affected source")
	}
}
