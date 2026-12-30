package history_test

import (
	"database/sql"
	"fmt"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/shell"
	"github.com/Zker67/pro-memory/gui/uitest"
	"github.com/egoist/mygo/ui"
)

// The same session ID is present in a text transcript and the IDE database.
// Its second answer exists only in the IDE. Exercise actual collector input
// and the public service instead of inserting synthetic rows into the index.
func cursorCopies(t *testing.T) *uitest.Fixture {
	t.Helper()
	f := uitest.New(t)
	primary, ide := filepath.Join(f.Root, "projects"), filepath.Join(f.Root, "User")
	slug := strings.NewReplacer(":/", "-", "/", "-", " ", "-", "_", "-").Replace(strings.TrimLeft(filepath.ToSlash(f.Alpha.Root), "/"))
	write := func(name, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(primary, slug, "agent-transcripts", "pair", "pair.jsonl"), `{"role":"user","message":{"content":[{"type":"text","text":"如何保留导出顺序？"}]}}
{"role":"assistant","message":{"content":[{"type":"text","text":"主会话按日期排序。"}]}}
`)
	uri := url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(f.Alpha.Root), "/")}
	write(filepath.Join(ide, "workspaceStorage", "ws", "workspace.json"), fmt.Sprintf(`{"folder":%q}`, uri.String()))
	if err := os.MkdirAll(filepath.Join(ide, "globalStorage"), 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(ide, "globalStorage", "state.vscdb"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE composerHeaders(composerId TEXT PRIMARY KEY,workspaceId TEXT);
INSERT INTO composerHeaders VALUES('pair','ws');
CREATE TABLE cursorDiskKV(key TEXT PRIMARY KEY,value TEXT);
INSERT INTO cursorDiskKV VALUES('composerData:pair','{"fullConversationHeadersOnly":[{"type":1,"bubbleId":"u"},{"type":2,"bubbleId":"a"}]}'),
('bubbleId:pair:u','{"text":"如何保留导出顺序？"}'),('bubbleId:pair:a','{"text":"仅在副本保留的排序备注。"}');`)
	if closeErr := db.Close(); err != nil || closeErr != nil {
		t.Fatal(err, closeErr)
	}
	if _, err = f.Svc.SetConfigs([][2]string{{"collector.root.cursor", primary}, {"collector.root.cursor_ide", ide}}); err != nil {
		t.Fatal(err)
	}
	for _, host := range []string{"cursor", "cursor_ide"} {
		if err = f.Svc.RescanSource(t.Context(), host); err != nil {
			t.Fatal(err)
		}
	}
	f.Model.Reload()
	return f
}

func TestHistoryClientCopies(t *testing.T) {
	f := cursorCopies(t)
	before := f.Model.SyncStatus.Peek()
	tt := mount(t, f, 920, 600)
	check(t, tt, "1 个会话", "查看副本", "主会话按日期排序。")
	if tt.HasText("仅在副本") {
		t.Fatal("copy leaked into default history")
	}
	if err := tt.Focus("搜索会话原文…"); err != nil {
		t.Fatal(err)
	}
	tt.Type("排序备注")
	check(t, tt, "没有匹配的会话，可查看客户端副本")
	click(t, tt, "查看副本")
	check(t, tt, "含客户端副本", "仅在副本保留的排序备注。", "1 / 1")
	if dir := os.Getenv("PRO_MEMORY_HISTORY_PREVIEW"); dir != "" {
		file, err := os.Create(filepath.Join(dir, "mirror-search.png"))
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		if err := png.Encode(file, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
	click(t, tt, "移除 含客户端副本")
	check(t, tt, "没有匹配的会话，可查看客户端副本", "搜索「排序备注」")
	if tt.HasText("仅在副本") {
		t.Fatal("reader retained a hidden copy")
	}
	click(t, tt, "查看副本")
	check(t, tt, "仅在副本保留的排序备注。")
	click(t, tt, "清除全部筛选")
	check(t, tt, "查看副本", "主会话按日期排序。")
	click(t, tt, "查看副本")
	check(t, tt, "2 个会话", "含客户端副本")
	after, err := f.Svc.SyncStatus()
	if err != nil || after.PendingCaptures != before.PendingCaptures || after.PendingJobs != before.PendingJobs {
		t.Fatal("expanded browsing changed the extraction queue", err)
	}
	if _, err = f.Svc.SetConfig("collector.root.cursor_ide", ""); err != nil {
		t.Fatal(err)
	}
	f.Model.Reload()
	check(t, tt, "1 个会话", "主会话按日期排序。")
	if tt.HasText("含客户端副本") || tt.HasText("查看副本") || tt.HasText("仅在副本") {
		t.Fatal("revoked copy remained accessible")
	}
}

func TestUnifiedClientCopies(t *testing.T) {
	f := cursorCopies(t)
	m := f.Model
	m.Scope.Set(f.Alpha.Key)
	tt := ui.NewTester(func() { shell.View(m) }, 920, 600)
	defer tt.Close()
	uitest.Settle(tt)
	m.Navigate(model.Target{Page: model.PageMemories, View: "unified", Project: f.Alpha.Key, Query: "排序备注"})
	check(t, tt, "没有匹配项，请调整关键词或来源", "含会话副本")
	click(t, tt, "含会话副本")
	const quote = "仅在副本保留的排序备注。"
	check(t, tt, quote)
	click(t, tt, quote)
	check(t, tt, "打开原会话")
	click(t, tt, "打开原会话")
	check(t, tt, "返回检索结果", "含客户端副本", quote)
	click(t, tt, "返回检索结果")
	check(t, tt, "打开原会话", "重置筛选")
	if !tt.Checked("含会话副本") {
		t.Fatal("return lost expanded filter")
	}
	click(t, tt, "重置筛选")
	check(t, tt, "没有匹配项，请调整关键词或来源")
	if tt.HasText(quote) || tt.Checked("含会话副本") {
		t.Fatal("reset retained the copy")
	}
}
