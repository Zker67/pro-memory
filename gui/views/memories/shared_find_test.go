package memories

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/uitest"
	"github.com/Zker67/pro-memory/pkg/app"
	"github.com/egoist/mygo/ui"
)

func sampleConversation(t *testing.T, f *uitest.Fixture, body string) {
	t.Helper()
	root := filepath.Join(f.Root, ".codex", "sessions")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	meta, _ := json.Marshal(map[string]any{"type": "session_meta", "payload": map[string]string{"id": "research", "cwd": f.Alpha.Root}})
	row, _ := json.Marshal(map[string]any{"type": "event_msg", "timestamp": time.Now().UTC().Format(time.RFC3339), "payload": map[string]string{"type": "user_message", "message": body}})
	if err := os.WriteFile(filepath.Join(root, "study.jsonl"), []byte(string(meta)+"\n"+string(row)+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Svc.SetConfigs([][2]string{{"collector.root.codex", root}}); err != nil {
		t.Fatal(err)
	}
	if err := f.Svc.RescanSource(t.Context(), "codex"); err != nil {
		t.Fatal(err)
	}
	f.Model.Reload()
}

func TestSharedUnifiedFindAndTrace(t *testing.T) {
	f, svc, tt := sharedFixture(t)
	const original = "SQLite 查询先核对来源，保留用户说明"
	sampleConversation(t, f, original)
	ctx := t.Context()
	path := filepath.Join(f.Root, "MEMORY.md")
	if err := os.WriteFile(path, []byte("SQLite 性能核查"+strings.Repeat("样例", 110)+"不在首屏批量交付"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Grant(ctx, "codex", path, "project"); err != nil {
		t.Fatal(err)
	}
	if err := svc.Enable(ctx, true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Svc.SaveNotes(app.GlobalKey, "# 全局档案\n- SQLite 偏好简洁说明\n", "", true); err != nil {
		t.Fatal(err)
	}
	matches, err := svc.Find(ctx, app.SharedFindInput{Query: "SQLite", Source: "history"})
	if err != nil || len(matches.Items) != 1 {
		t.Fatalf("history %d %v", len(matches.Items), err)
	}
	hit := matches.Items[0]
	const content = "SQLite 结果应附带证据"
	suggestion, err := svc.Suggest(ctx, app.SharedSuggestInput{Content: content, Session: hit.Session, MessageID: hit.MessageID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Decide(ctx, suggestion.ID, true); err != nil {
		t.Fatal(err)
	}
	clickOK(t, tt, "统一检索")
	if tt.Focus("统一检索关键词") != nil {
		t.Fatal("no find input")
	}
	tt.Type("SQLite")
	clickOK(t, tt, "检索")
	awaitShared(t, tt, "选择一项查看原文")
	want(t, tt, "生效事实", "开场档案", "原生记忆 · Codex", "历史会话 · Codex", "SQLite 性能核查", "SQLite 偏好简洁说明")
	if tt.HasText("不在首屏批量交付") {
		t.Fatal("native body expanded without selection")
	}
	sharedPreview(t, tt, "search")
	clickOK(t, tt, content)
	awaitShared(t, tt, "查看证据")
	clickOK(t, tt, "查看证据")
	awaitShared(t, tt, "选择一项查看详情")
	clickOK(t, tt, "返回列表")
	awaitShared(t, tt, "查看证据")
	want(t, tt, content, "开场档案")
	clickOK(t, tt, "查看证据")
	awaitShared(t, tt, "选择一项查看详情")
	clickOK(t, tt, original)
	awaitShared(t, tt, "打开原会话")
	sharedPreview(t, tt, "evidence")
	clickOK(t, tt, "打开原会话")
	nav := f.Model.Nav.Peek()
	if nav.Page != model.PageHistory || nav.Item != hit.Session || nav.MessageID != hit.MessageID || nav.MessageID == 0 {
		t.Fatal("wrong message target")
	}
	f.Model.Navigate(model.Target{Page: model.PageMemories, View: "history-evidence", Item: hit.Session, MessageID: hit.MessageID, Project: f.Alpha.Key})
	awaitShared(t, tt, "这条消息关联的记忆")
	awaitShared(t, tt, content)
	clickOK(t, tt, content)
	awaitShared(t, tt, "已审核建议")
	checkReads(t, tt)
}

func TestSharedAllClientsAndMultipleSources(t *testing.T) {
	f, svc, tt := sharedFixture(t)
	for _, doc := range []string{"a.md", "b.md"} {
		path := filepath.Join(f.Root, doc)
		if err := os.WriteFile(path, []byte("自选文档 "+doc), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Grant(t.Context(), "finch", path, "project"); err != nil {
			t.Fatal(err)
		}
	}
	clickOK(t, tt, "原生记忆")
	awaitShared(t, tt, "其他类型有 2 项")
	clickOK(t, tt, "查看自选文档")
	awaitShared(t, tt, "选择一条查看详情")
	want(t, tt, "a.md", "b.md", "自选文档")
	for _, source := range app.Sources() {
		want(t, tt, source.Name)
	}
	clickOK(t, tt, "a.md")
	awaitShared(t, tt, "文档仅供查看")
	if tt.HasText("提交项目建议") {
		t.Fatal("custom document offered for approval")
	}
	if tt.Focus("筛选原生记忆客户端") != nil {
		t.Fatal("missing client filter")
	}
	tt.Type("hermes")
	settle(tt)
	clickOK(t, tt, "Hermes")
	awaitShared(t, tt, "未发现 Hermes")
	if tt.HasText("自选文档 a.md") {
		t.Fatal("other client details still visible")
	}
	checkReads(t, tt)
}

func TestSharedKeyboardRouteAndProjectTemplate(t *testing.T) {
	f := uitest.New(t)
	for _, project := range []app.ProjectRecord{f.Alpha, f.Beta} {
		if err := os.WriteFile(filepath.Join(project.Root, "context.md"), []byte("项目手册 "+project.Name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	tt := mount(t, f)
	f.Model.Navigate(model.Target{Page: model.PageMemories, View: "unified", Project: f.Alpha.Key, Query: "SQLite"})
	awaitShared(t, tt, "选择一项查看原文")
	want(t, tt, "当前项目会话", "生效事实")
	clickOK(t, tt, "原生记忆")
	awaitShared(t, tt, "添加自定义来源")
	clickOK(t, tt, "Codex")
	awaitShared(t, tt, "未发现 Codex")
	clickOK(t, tt, "添加自定义来源")
	awaitShared(t, tt, "使用项目相对路径")
	clickOK(t, tt, "使用项目相对路径")
	if tt.Focus("原生记忆路径") != nil {
		t.Fatal("missing path field")
	}
	tt.Key(0, ui.KeyEnd)
	tt.Type("context.md")
	settle(tt)
	clickOK(t, tt, "beta · "+f.Beta.Root)
	clickOK(t, tt, "添加来源")
	want(t, tt, "仅以下项目可见", "alpha · "+f.Alpha.Root, "beta · "+f.Beta.Root)
	clickOK(t, tt, "确认添加")
	awaitShared(t, tt, "查看自选文档")
	clickOK(t, tt, "查看自选文档")
	awaitShared(t, tt, "context.md")
	// The granted path can appear before the list request has released
	// its database and temporary files.
	awaitShared(t, tt, "选择一条查看详情")
	for _, pr := range []app.ProjectRecord{f.Alpha, f.Beta} {
		svc, err := f.Svc.Shared(pr.Root)
		if err != nil {
			t.Fatal(err)
		}
		page, err := svc.NativeList(t.Context(), app.SharedNativeInput{Agent: "codex"})
		if err != nil || len(page.Items) != 1 || page.Items[0].ProjectKey != pr.Key {
			t.Fatal("wrong template scope", err)
		}
	}
	checkReads(t, tt)
}

func TestSharedNativeContinueAfterEmptyBatch(t *testing.T) {
	f, svc, tt := sharedFixture(t)
	dir := filepath.Join(f.Root, "memories")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	// Exhaust a scan window without any matches. The next match is outside it.
	filler := []byte(strings.Repeat("a", 2<<20))
	for _, name := range []string{"a", "b", "c", "d", "e", "f", "g", "h"} {
		if err := os.WriteFile(filepath.Join(dir, name+".md"), filler, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "z.md"), []byte("后续命中"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Grant(t.Context(), "codex", dir, "project"); err != nil {
		t.Fatal(err)
	}
	clickOK(t, tt, "原生记忆")
	awaitShared(t, tt, "z.md")
	if tt.Focus("搜索原生记忆") != nil {
		t.Fatal("missing input")
	}
	tt.Type("后续命中")
	clickOK(t, tt, "搜索原生记忆并查询")
	awaitShared(t, tt, "继续扫描 Codex · 记忆目录")
	if tt.HasText("z.md") {
		t.Fatal("unfiltered stale results")
	}
	clickOK(t, tt, "继续扫描 Codex · 记忆目录")
	awaitShared(t, tt, "第 2 批 · 本批匹配 1 条")
	want(t, tt, "z.md")
	clickOK(t, tt, "上一批")
	awaitShared(t, tt, "第 1 批 · 本批匹配 0 条")
	clickOK(t, tt, "统一检索")
	if tt.Focus("统一检索关键词") != nil {
		t.Fatal("missing unified search")
	}
	tt.Type("后续命中")
	clickOK(t, tt, "检索")
	awaitShared(t, tt, "继续扫描 Codex")
	clickOK(t, tt, "继续扫描 Codex")
	awaitShared(t, tt, "第 2 批 · 本批匹配 1 条")
	want(t, tt, "按客户端", "查看发现详情", "z.md")
	checkReads(t, tt)
}

func TestSharedFindClearRetryAndReset(t *testing.T) {
	f, svc, tt := sharedFixture(t)
	tt.Resize(920, 600)
	path := filepath.Join(f.Root, "MEMORY.md")
	nativeSample(t, path, "联查标记 初版")
	grant, err := svc.Grant(t.Context(), "codex", path, "project")
	if err != nil {
		t.Fatal(err)
	}
	clickOK(t, tt, "统一检索")
	awaitShared(t, tt, "输入关键词")
	nativeType(t, tt, "统一检索关键词", "联查标记")
	tt.Key(0, ui.KeyEnter)
	awaitShared(t, tt, "联查标记 初版")
	clickOK(t, tt, "联查标记 初版")
	awaitShared(t, tt, "第 1 段")
	// A different source can occupy the same index after a refresh.
	// Never re-open it merely because the previous row was selected.
	if err := svc.Revoke(t.Context(), grant.ID); err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(f.Root, "replacement", "MEMORY.md")
	nativeSample(t, path, "联查标记 已修订内容")
	if _, err := svc.Grant(t.Context(), "codex", path, "project"); err != nil {
		t.Fatal(err)
	}
	clickOK(t, tt, "检索")
	awaitShared(t, tt, "联查标记 已修订内容")
	want(t, tt, "选择一项查看原文")
	if tt.HasText("初版") {
		t.Fatal("same query retained obsolete document")
	}
	nativeType(t, tt, "统一检索关键词", "临时草稿")
	want(t, tt, "恢复关键词")
	clickOK(t, tt, "恢复关键词")
	if tt.HasText("恢复关键词") {
		t.Fatal("draft not restored")
	}
	clickOK(t, tt, "只看我的提问")
	awaitShared(t, tt, "没有匹配项")
	want(t, tt, "重置筛选", "当前项目会话")
	clickOK(t, tt, "只看我的提问")
	awaitShared(t, tt, "联查标记 已修订内容")
	want(t, tt, "全部来源")
	clickOK(t, tt, "会话精确匹配")
	clickOK(t, tt, "重置筛选")
	awaitShared(t, tt, "联查标记 已修订内容")
	if err := tt.Focus("统一检索关键词"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyEscape)
	awaitShared(t, tt, "输入关键词")
	if tt.HasText("已修订内容") || tt.HasText("第 1 段") {
		t.Fatal("clearing left a stale hit or detail")
	}
	checkReads(t, tt)
}

func TestSharedFindReturnsToPageAndSelection(t *testing.T) {
	f, svc, tt := sharedFixture(t)
	dir := filepath.Join(f.Root, "memories")
	for i := 0; i < findLimit+2; i++ {
		nativeSample(t, filepath.Join(dir, fmt.Sprintf("item-%02d.md", i)), fmt.Sprintf("翻页核实 %02d", i))
	}
	if _, err := svc.Grant(t.Context(), "codex", dir, "project"); err != nil {
		t.Fatal(err)
	}
	clickOK(t, tt, "统一检索")
	nativeType(t, tt, "统一检索关键词", "翻页核实")
	clickOK(t, tt, "检索")
	awaitShared(t, tt, "下一页")
	clickOK(t, tt, "下一页")
	awaitShared(t, tt, "第 11–12 条")
	page, err := svc.Find(t.Context(), app.SharedFindInput{Query: "翻页核实", Scope: "project", Limit: findLimit, Offset: findLimit})
	if err != nil || len(page.Items) != 2 {
		t.Fatal("missing second page", err)
	}
	hit := page.Items[1]
	clickOK(t, tt, hit.Snippet)
	awaitShared(t, tt, "第 1 段")
	clickOK(t, tt, "全局记忆")
	awaitShared(t, tt, "查看事实明细")
	clickOK(t, tt, "统一检索")
	awaitShared(t, tt, "第 1 段")
	want(t, tt, "第 11–12 条", hit.Title)
	clickOK(t, tt, "上一页")
	awaitShared(t, tt, "第 1–10 条")
	if tt.HasText(hit.Title) {
		t.Fatal("old detail leaked to a different page")
	}
	checkReads(t, tt)
}

func TestSharedFindGroupingKeepsSelectedEvidence(t *testing.T) {
	f, svc, tt := sharedFixture(t)
	path := filepath.Join(f.Root, "MEMORY.md")
	nativeSample(t, path, "SQLite 关联原生材料")
	if _, err := svc.Grant(t.Context(), "codex", path, "project"); err != nil {
		t.Fatal(err)
	}
	clickOK(t, tt, "统一检索")
	nativeType(t, tt, "统一检索关键词", "SQLite")
	clickOK(t, tt, "检索")
	awaitShared(t, tt, "按来源分组")
	clickOK(t, tt, "SQLite 关联原生材料")
	awaitShared(t, tt, "第 1 段")
	clickOK(t, tt, "按来源分组")
	want(t, tt, "原生记忆 · 1", "记忆 · 1", "生效事实 ·", "第 1 段")
	sharedPreview(t, tt, "find-grouped-wide")
	tt.Resize(920, 600)
	settle(tt)
	sharedPreview(t, tt, "find-grouped-compact")
	clickOK(t, tt, "全局记忆")
	awaitShared(t, tt, "查看事实明细")
	clickOK(t, tt, "统一检索")
	awaitShared(t, tt, "第 1 段")
	want(t, tt, "原生记忆 · 1")
	clickOK(t, tt, "按来源分组")
	want(t, tt, "第 1 段")
	if tt.HasText("原生记忆 · 1") {
		t.Fatal("grouping remained enabled")
	}
	checkReads(t, tt)
}

func TestSharedFindSelectedRowVisibleAfterTrace(t *testing.T) {
	f, svc, tt := sharedFixture(t)
	tt.Resize(920, 600)
	const term = "关联回看"
	for i := 0; i < findLimit; i++ {
		if _, err := f.Svc.AddFact(f.Alpha.Key, "fact", "", fmt.Sprintf("%s 第 %02d 项记录", term, i)); err != nil {
			t.Fatal(err)
		}
	}
	page, err := svc.Find(t.Context(), app.SharedFindInput{Query: term, Scope: "project", Limit: findLimit})
	if err != nil || len(page.Items) != findLimit {
		t.Fatal("missing fixture facts", err)
	}
	clickOK(t, tt, "统一检索")
	nativeType(t, tt, "统一检索关键词", term)
	clickOK(t, tt, "检索")
	awaitShared(t, tt, "第 1–10 条")
	first, ok := tt.Find(page.Items[0].Snippet)
	if !ok {
		t.Fatal("first result missing")
	}
	tt.Scroll(first.Center(), 0, 9000)
	settle(tt)
	hit := page.Items[7]
	clickOK(t, tt, hit.Snippet)
	awaitShared(t, tt, "查看证据")
	clickOK(t, tt, "查看证据")
	awaitShared(t, tt, "返回列表")
	clickOK(t, tt, "返回列表")
	awaitShared(t, tt, "查看证据")
	row, visible := tt.Find(hit.Snippet)
	pager, hasPager := tt.Find("第 1–10 条")
	if !visible || !hasPager || row.X != first.X || row.Y < first.Y || row.Y+row.H > pager.Y {
		t.Fatalf("selected result not visible above pager after evidence navigation: row=%+v pager=%+v", row, pager)
	}
	sharedPreview(t, tt, "find-return-row")
	checkReads(t, tt)
}
